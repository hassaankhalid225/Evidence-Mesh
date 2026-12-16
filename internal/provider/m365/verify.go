package m365

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"

	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// Seed verification (PRD FR-SEED-02) and the stability re-read (FR-SEED-05) for Microsoft Graph
// mail: every seeded message is read back by the immutable ID recorded at seed time with
// GET /users/{id}/messages/{id} (DocGetMessage: "GET /users/{id | userPrincipalName}/messages/{id}",
// "If successful, this method returns a 200 OK response code and message object"). It is a
// different read path from the collector under test, which lists folders.
//
// The campaign verifies with the provider instance it collects with, so the read uses the
// collector's token (Mail.Read): verification adds no identity and no permission (ScopeManifest).

var (
	_ provider.SeedVerifier = (*Provider)(nil)
	_ provider.SeedSettler  = (*Provider)(nil)
)

// SeedReadMethod names the read path of the seed read-back. Only id and parentFolderId are
// selected: the read checks identity (the message exists under its ID, in its folder), not
// content, which reconciliation tests.
const SeedReadMethod = "GET /users/{id}/messages/{id}?$select=id,parentFolderId"

// seedReadSelect is the $select of the seed read-back. Both are documented message properties
// (DocMessage: id, parentFolderId "The unique identifier for the message's parent mailFolder").
const seedReadSelect = "id,parentFolderId"

// SeedSettle is the settle window pre-registered for the Graph seed read-back: unreadable messages
// are re-read for up to 30 s, waiting 1 s, 2 s, 4 s, then 8 s between rounds.
//
// It is an EvidenceMesh choice, NOT a Microsoft statement. No Microsoft Graph page found states how
// soon a message created through Graph can be read back by ID: the get-message and create-message
// pages (read 2026-12-16) say nothing about it, and a search of learn.microsoft.com the same day
// found no such statement for Outlook mail (Microsoft's eventual-consistency guidance found is
// about Entra directory objects, not mail, so it is not used). Whether 30 s is enough on
// a live tenant is UNVERIFIED (docs/providers/m365-mail.md §7a). A message that becomes readable
// only after the window counts as not proven (SEED_INCOMPLETE): the window can make a run
// inconclusive, never PASS or FAIL.
var SeedSettle = provider.SeedSettle{WindowMillis: 30_000, FirstBackoffMillis: 1_000, MaxBackoffMillis: 8_000,
	Source: "EvidenceMesh choice, not a Microsoft statement: no Microsoft Graph page states how soon a created message " +
		"can be read back by ID (" + DocGetMessage + ", " + DocCreateMessage + ", accessed 2026-12-16); " +
		"UNVERIFIED that 30 s suffices (docs/providers/m365-mail.md §7a)"}

// SeedSettleWindow implements provider.SeedSettler with SeedSettle.
func (p *Provider) SeedSettleWindow() *provider.SeedSettle {
	w := SeedSettle
	return &w
}

// VerifySeed implements provider.SeedVerifier. It reads every ground-truth message back by its
// recorded ID, in key order, and records what Graph returned: found (HTTP 200 with the same id),
// the folder it is in (parentFolderId) and its kind. 429, 500, 502, 503 and 504 are retried like
// collection requests (Retry-After, else Backoff). A 404, or any other status once retries are used
// up, is recorded as not found; only a transport error, a Retry-After above MaxRetryAfter or a
// capture-store error stops the verification.
//
// A deleted message is not read: the catalogue declares deleted messages not visible
// (DeletedVisible=false), and where a Graph DELETE puts a message is not documented (DocDeleteMessage
// says only "204 No Content"; UNVERIFIED, docs/providers/m365-mail.md §9 item 7), so no read could
// prove it as planted. reconcile.CheckSeed does not require it (rule set rs-1.6.0).
func (p *Provider) VerifySeed(ctx context.Context, gt *provider.GroundTruth, store capture.Store) (*provider.SeedReadBack, error) {
	items := append([]model.Item(nil), gt.Items...)
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Key != items[j].Key {
			return items[i].Key < items[j].Key
		}
		return items[i].ProviderID < items[j].ProviderID
	})
	// Only identity fields this read path exposes are compared: the folder and the kind. A deleted
	// state is not observable (no Graph property says a message is deleted), and replies are not
	// seeded, so there is no parent to compare.
	rb := &provider.SeedReadBack{Method: SeedReadMethod, Items: []provider.SeedRead{},
		Compared: []string{provider.SeedFieldContainer, provider.SeedFieldKind}}
	for _, it := range items {
		if reconcile.DeletedNotObservable(gt, it) {
			continue
		}
		rd := provider.SeedRead{Key: it.Key, ProviderID: it.ProviderID}
		if it.ProviderID != "" {
			if err := p.readBackByID(ctx, &rd, store); err != nil {
				return nil, err
			}
		}
		rb.Items = append(rb.Items, rd)
	}
	return rb, nil
}

// readBackByID reads one message by ID and fills rd.
func (p *Provider) readBackByID(ctx context.Context, rd *provider.SeedRead, store capture.Store) error {
	u := p.userPath("messages", rd.ProviderID) + "?$select=" + seedReadSelect
	for attempt := 0; ; attempt++ {
		ex, err := p.send(ctx, provider.RoleVerify, http.MethodGet, u, nil)
		if err != nil {
			return fmt.Errorf("m365 seed verification: %w", err)
		}
		rd.Status = ex.status
		if rd.CaptureRef, err = putCapture(store, ex.body); err != nil {
			return err
		}
		retryable := ex.status == http.StatusTooManyRequests || ex.status == http.StatusInternalServerError ||
			ex.status == http.StatusBadGateway || ex.status == http.StatusServiceUnavailable || ex.status == http.StatusGatewayTimeout
		if retryable && attempt < p.MaxRetries {
			d := p.retryDelay(ex.header, attempt+1)
			if p.MaxRetryAfter > 0 && d > p.MaxRetryAfter {
				return fmt.Errorf("m365 seed verification: %s: Retry-After %s exceeds limit %s", ex.endpoint, d, p.MaxRetryAfter)
			}
			if err := p.sleep(ctx, d); err != nil {
				return err
			}
			continue
		}
		if ex.status == http.StatusOK {
			var m struct {
				ID             string `json:"id"`
				ParentFolderID string `json:"parentFolderId"`
			}
			// The same ID must come back: with Prefer IdType="ImmutableId" on every request the
			// ID does not change (DocImmutableID). A different ID is not this message.
			if json.Unmarshal(ex.body, &m) == nil && m.ID == rd.ProviderID {
				rd.Found, rd.Kind, rd.ContainerID = true, "mail.message", m.ParentFolderID
			}
		}
		return nil
	}
}
