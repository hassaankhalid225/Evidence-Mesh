package gmail

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// Seed verification (PRD FR-SEED-02) and the stability re-read (FR-SEED-05) for Gmail: every
// seeded message is read back by the message ID insert returned, with users.messages.get
// (DocGet: "GET https://gmail.googleapis.com/gmail/v1/users/{userId}/messages/{id}", accessed
// 2026-12-16) and format=minimal ("Returns only email message ID and labels; does not return the
// email headers, body, or payload", Format enum on DocGet, accessed 2026-12-16). It is a different
// read path from the collector under test, which lists a label page by page.
//
// The campaign verifies with the provider instance it collects with, so the read uses the
// collection identity and its gmail.readonly scope, which messages.get accepts (DocGet
// "Authorization scopes"): verification adds no identity and no scope (ScopeManifest).

var (
	_ provider.SeedVerifier = (*Provider)(nil)
	_ provider.SeedSettler  = (*Provider)(nil)
)

// SeedReadMethod names the read path of the seed read-back.
const SeedReadMethod = "GET /gmail/v1/users/{userId}/messages/{id}?format=minimal"

// SeedSettle is the settle window pre-registered for the Gmail seed read-back: unreadable messages
// are re-read for up to 30 s, waiting 1 s, 2 s, 4 s, then 8 s between rounds.
//
// It is an EvidenceMesh choice, NOT a Google statement. The messages.get and messages.insert
// reference pages (read 2026-12-16) say nothing about how soon an inserted message can be read
// back. Whether 30 s is enough on a live mailbox is UNVERIFIED (docs/providers/gmail-messages.md
// §7a). A message that becomes readable only after the window counts as not proven
// (SEED_INCOMPLETE): the window can make a run inconclusive, never PASS or FAIL.
var SeedSettle = provider.SeedSettle{WindowMillis: 30_000, FirstBackoffMillis: 1_000, MaxBackoffMillis: 8_000,
	Source: "EvidenceMesh choice, not a Google statement: no Gmail API page states how soon an inserted message can be read back (" +
		DocGet + ", " + DocInsert + ", accessed 2026-12-16); UNVERIFIED that 30 s suffices (docs/providers/gmail-messages.md §7a)"}

// SeedSettleWindow implements provider.SeedSettler with SeedSettle.
func (p *Provider) SeedSettleWindow() *provider.SeedSettle {
	w := SeedSettle
	return &w
}

// VerifySeed implements provider.SeedVerifier. It reads every ground-truth message back by its
// recorded ID, in key order, and records what Gmail returned: found (HTTP 200 with the same id),
// its label container, whether it is in the trash and its kind. Rate-limited responses (429, or
// 403 rateLimitExceeded / userRateLimitExceeded) and 500, 502, 503, 504 are retried like
// collection requests (DocErrors: retry with exponential backoff). Any other status, or a retry
// budget used up, is recorded as not found (the status messages.get returns for an unknown ID is
// not documented: UNVERIFIED, docs/providers/gmail-messages.md §9); only a transport error, a
// retry delay above MaxRetryAfter or a capture-store error stops the verification.
//
// Trashed messages are read like any other: the catalogue declares deleted (trashed) messages
// visible (DeletedVisible=true; a trashed message keeps its ID and is returned with the TRASH
// label, docs/providers/gmail-messages.md §1), so their deleted state is compared.
func (p *Provider) VerifySeed(ctx context.Context, gt *provider.GroundTruth, store capture.Store) (*provider.SeedReadBack, error) {
	items := append([]model.Item(nil), gt.Items...)
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Key != items[j].Key {
			return items[i].Key < items[j].Key
		}
		return items[i].ProviderID < items[j].ProviderID
	})
	// The thread parent is not compared: format=minimal returns no headers, and the parent link
	// is In-Reply-To (collect.go linkReplies), not a property of the message resource.
	rb := &provider.SeedReadBack{Method: SeedReadMethod, Items: []provider.SeedRead{},
		Compared: []string{provider.SeedFieldContainer, provider.SeedFieldDeleted, provider.SeedFieldKind}}
	seeded := seededLabels(gt)
	for _, it := range items {
		if reconcile.DeletedNotObservable(gt, it) { // never true for Gmail's catalogue; kept for symmetry
			continue
		}
		rd := provider.SeedRead{Key: it.Key, ProviderID: it.ProviderID}
		if it.ProviderID != "" {
			if err := p.readBackByID(ctx, &rd, seeded, store); err != nil {
				return nil, err
			}
		}
		rb.Items = append(rb.Items, rd)
	}
	return rb, nil
}

// seededLabels is the set of label IDs the seeder created for the fixture's containers.
func seededLabels(gt *provider.GroundTruth) map[string]bool {
	out := map[string]bool{}
	for _, id := range gt.ContainerIDs {
		out[id] = true
	}
	return out
}

// readBackByID reads one message by ID and fills rd.
func (p *Provider) readBackByID(ctx context.Context, rd *provider.SeedRead, seeded map[string]bool, store capture.Store) error {
	u := p.apiPath("messages", rd.ProviderID) + "?format=minimal"
	for attempt := 0; ; attempt++ {
		ex, err := p.send(ctx, provider.RoleVerify, http.MethodGet, u, nil, "")
		if err != nil {
			return fmt.Errorf("gmail seed verification: %w", err)
		}
		rd.Status = ex.status
		if rd.CaptureRef, err = putCapture(store, ex.body); err != nil {
			return err
		}
		if (rateLimited(ex) || serverError(ex.status)) && attempt < p.MaxRetries {
			if err := p.waitRetry(ctx, ex, attempt+1); err != nil {
				return fmt.Errorf("gmail seed verification: %w", err)
			}
			continue
		}
		if ex.status != http.StatusOK {
			return nil
		}
		// The same ID must come back; a response for another message is not this one. An
		// undecodable body leaves m empty and is recorded as not found, not as an error.
		var m gMessage
		_ = json.Unmarshal(ex.body, &m)
		if m.ID != rd.ProviderID {
			return nil
		}
		rd.Found, rd.Kind = true, "mail.message"
		rd.ContainerID, rd.Deleted = labelContainer(m.LabelIDs, seeded)
		return nil
	}
}

// labelContainer derives the container and trashed state from a message's labelIds. The
// container is the fixture label the message carries: the seeder created one user label per
// container and inserted each message with exactly that label. System labels (INBOX, SENT, TRASH,
// …) are not containers. A message carrying several fixture labels yields them sorted and
// comma-joined, which matches no single container and so is reported as a mismatch; one carrying
// none yields "". Deleted is true when the TRASH label is present (labelTrash). Whether trashing
// keeps a message's user labels is not documented (DocTrash says only "Moves the specified
// message to the trash"; UNVERIFIED): if it does not, a trashed seed reads back without its
// container and the run is SEED_INCOMPLETE, never PASS.
func labelContainer(labels []string, seeded map[string]bool) (container string, trashed bool) {
	var found []string
	for _, l := range labels {
		if l == labelTrash {
			trashed = true
		}
		if seeded[l] {
			found = append(found, l)
		}
	}
	sort.Strings(found)
	return strings.Join(found, ","), trashed
}
