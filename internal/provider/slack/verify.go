package slack

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// Seed verification (PRD FR-SEED-02) and the stability re-read (FR-SEED-05) for Slack messages.
//
// Slack has no "get one message by ID" method. The documented way to fetch one message is the
// "Retrieving a single message" recipe of conversations.history (DocHistory, accessed 2026-12-16):
// the example request is
//
//	GET /api/conversations.history?channel=C123ABC456&latest=1476909142.000007&inclusive=true&limit=1
//
// The read-back sets both oldest and latest to the message ts with inclusive=true and limit=1, so
// that exactly that message is selected whichever bound the recipe means (the same reasoning as
// the seeder's read-back, seed.go readBack). conversations.history does not return thread replies
// ("To retrieve a message from a thread, check out conversations.replies", DocHistory), so a reply
// is read with conversations.replies, whose ts is the "Unique identifier of either a thread's
// parent message or a message in the thread" (DocReplies, accessed 2026-12-16). The reply's own ts
// is passed, so the read needs no other ground-truth item (a stability re-read covers only the
// items the collection missed), with oldest=ts and inclusive=true to skip earlier replies, and the
// cursor is followed until the reply is found.
//
// The campaign verifies with the provider instance it collects with: the read uses the collection
// bot token (channels:history) and adds no token and no scope (ScopeManifest). It is a different
// read from the collector under test, which lists whole channel histories page by page.

var (
	_ provider.SeedVerifier = (*Provider)(nil)
	_ provider.SeedSettler  = (*Provider)(nil)
)

// SeedReadMethod names the read paths of the seed read-back.
const SeedReadMethod = "conversations.history?channel={channel}&oldest={ts}&latest={ts}&inclusive=true&limit=1; " +
	"replies: conversations.replies?channel={channel}&ts={ts}&oldest={ts}&inclusive=true"

// SeedSettle is the settle window pre-registered for the Slack seed read-back: unreadable messages
// are re-read for up to 30 s, waiting 1 s, 2 s, 4 s, then 8 s between rounds.
//
// It is an EvidenceMesh choice, NOT a Slack statement. The conversations.history and
// conversations.replies reference pages and the retrieving-messages guide (read 2026-12-16) say
// nothing about how soon a posted message can be read back. Whether 30 s is enough on a live
// workspace is UNVERIFIED (docs/providers/slack-messages.md §7a). A message that becomes readable
// only after the window counts as not proven (SEED_INCOMPLETE): the window can make a run
// inconclusive, never PASS or FAIL. Each round's reads are Tier 3 calls (DocHistory, DocReplies);
// the backoff keeps a 25-message fixture far below that tier.
var SeedSettle = provider.SeedSettle{WindowMillis: 30_000, FirstBackoffMillis: 1_000, MaxBackoffMillis: 8_000,
	Source: "EvidenceMesh choice, not a Slack statement: no Slack page states how soon a posted message can be read back (" +
		DocHistory + ", " + DocReplies + ", " + DocRetrievingMessage + ", accessed 2026-12-16); " +
		"UNVERIFIED that 30 s suffices (docs/providers/slack-messages.md §7a)"}

// SeedSettleWindow implements provider.SeedSettler with SeedSettle.
func (p *Provider) SeedSettleWindow() *provider.SeedSettle {
	w := SeedSettle
	return &w
}

// VerifySeed implements provider.SeedVerifier. It reads every ground-truth message back by its
// recorded provider ID ("<channel>/<ts>", messageID), in key order, and records what Slack
// returned: found (a returned message has that ts), the channel it was read from, its kind and,
// for a reply, its thread parent (thread_ts). Rate-limited and unavailable responses are retried
// like collection requests (Retry-After, else Backoff). Any other ok=false response (for example
// thread_not_found, channel_not_found, not_in_channel) or a retry budget used up is recorded as
// not found with the HTTP status; only a transport error, a Retry-After above MaxRetryAfter or a
// capture-store error stops the verification.
//
// A deleted message is not read: "The message will no longer return in history calls"
// (DocMessageDeleted) and the catalogue declares deleted messages not visible, so no read could
// prove it as planted. reconcile.CheckSeed does not require it (rule set rs-1.6.0). Reactions and
// files are children of a message, not ground-truth items, so they are not read here; their
// presence is what reconciliation tests.
func (p *Provider) VerifySeed(ctx context.Context, gt *provider.GroundTruth, store capture.Store) (*provider.SeedReadBack, error) {
	items := append([]model.Item(nil), gt.Items...)
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Key != items[j].Key {
			return items[i].Key < items[j].Key
		}
		return items[i].ProviderID < items[j].ProviderID
	})
	// The deleted state is not compared: a deleted message is not returned at all, so a read can
	// only ever observe deleted=false; the deleted items are exempt above instead.
	rb := &provider.SeedReadBack{Method: SeedReadMethod, Items: []provider.SeedRead{},
		Compared: []string{provider.SeedFieldContainer, provider.SeedFieldKind, provider.SeedFieldParent}}
	for _, it := range items {
		if reconcile.DeletedNotObservable(gt, it) {
			continue
		}
		rd := provider.SeedRead{Key: it.Key, ProviderID: it.ProviderID}
		if ch, ts, ok := splitMessageID(it.ProviderID); ok {
			if err := p.readMessage(ctx, &rd, ch, ts, it.Parent != "", store); err != nil {
				return nil, err
			}
		}
		rb.Items = append(rb.Items, rd)
	}
	return rb, nil
}

// splitMessageID splits a provider ID "<channel>/<ts>" (messageID). An ID without both parts was
// not recorded at seed time: no request is made and the item is reported with status 0.
func splitMessageID(id string) (channel, ts string, ok bool) {
	channel, ts, ok = strings.Cut(id, "/")
	return channel, ts, ok && channel != "" && ts != ""
}

// maxVerifyPages bounds the thread pages read to find one reply (the same bound as the seeder's).
const maxVerifyPages = maxReadBackPages

// readMessage reads one message by channel and ts and fills rd. reply selects
// conversations.replies (a threaded reply in the ground truth) over conversations.history.
func (p *Provider) readMessage(ctx context.Context, rd *provider.SeedRead, ch, ts string, reply bool, store capture.Store) error {
	method := "conversations.history"
	args := url.Values{"channel": {ch}, "oldest": {ts}, "latest": {ts}, "inclusive": {"true"}, "limit": {"1"}}
	if reply {
		method = "conversations.replies"
		args = url.Values{"channel": {ch}, "ts": {ts}, "oldest": {ts}, "inclusive": {"true"}, "limit": {"100"}}
	}
	seen := map[string]bool{}
	for page := 0; page < maxVerifyPages; page++ {
		ex, err := p.verifyCall(ctx, rd, method, args, store)
		if err != nil {
			return err
		}
		if !ex.env.OK {
			return nil // documented error code, recorded in the capture: not found
		}
		// A body that is not a page leaves pg empty: not found (the body is in the capture store).
		var pg wPage
		_ = json.Unmarshal(ex.body, &pg)
		for _, m := range pg.Messages {
			if m.TS != ts {
				continue
			}
			rd.Found, rd.Kind, rd.ContainerID = true, "chat.message", ch
			// "If they are equal, the message is a parent message" (DocRetrievingMessage): only a
			// thread_ts different from ts names a parent.
			if m.ThreadTS != "" && m.ThreadTS != ts {
				rd.ParentID = messageID(ch, m.ThreadTS)
			}
			return nil
		}
		next := pg.ResponseMetadata.NextCursor
		if !reply || next == "" || seen[next] {
			return nil // history with limit=1 has no further page to look at; a repeated cursor stops
		}
		seen[next] = true
		args.Set("cursor", next)
	}
	return nil
}

// verifyCall sends one read-back request on the verify role with the collection token, retrying
// rate-limited and unavailable responses, and records the status and capture of the last attempt.
func (p *Provider) verifyCall(ctx context.Context, rd *provider.SeedRead, method string, args url.Values, store capture.Store) (*exchange, error) {
	for attempt := 0; ; attempt++ {
		ex, err := p.callAPI(ctx, provider.RoleVerify, p.CollectTokens, http.MethodGet, method, args)
		if err != nil {
			return nil, fmt.Errorf("slack seed verification: %w", err)
		}
		rd.Status = ex.status
		if rd.CaptureRef, err = putCapture(store, ex.body); err != nil {
			return nil, err
		}
		if (rateLimited(ex) || unavailable(ex)) && attempt < p.MaxRetries {
			if err := p.waitRetry(ctx, ex, attempt+1); err != nil {
				return nil, fmt.Errorf("slack seed verification: %w", err)
			}
			continue
		}
		return ex, nil
	}
}
