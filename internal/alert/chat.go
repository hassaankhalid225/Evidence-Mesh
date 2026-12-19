package alert

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Chat formats.
const (
	// ChatSlack posts to a Slack incoming webhook ({"text": ...}, mrkdwn).
	ChatSlack = "slack"
	// ChatTeams posts an Adaptive Card to a Microsoft Teams Workflows webhook ("When a Teams
	// webhook request is received"). The older Office 365 connector webhooks were retired in
	// May 2026 and are not supported.
	ChatTeams = "teams"
)

// Documented limits (docs/architecture/ALERTS.md §3, sources and access dates there).
const (
	// slackInterval: Slack incoming webhooks allow 1 message per second (short bursts allowed).
	slackInterval = time.Second
	// teamsInterval: Teams Workflows webhooks throttle a client that sends more than four
	// requests in a second. 300 ms keeps us under that.
	teamsInterval = 300 * time.Millisecond
	// teamsMaxBytes is the Teams message size limit (28 KB).
	teamsMaxBytes = 28 * 1024
	// maxField caps each text field so a message stays far below the size limits.
	maxField = 1000
)

// Chat posts human-readable alert messages to a chat tool's incoming webhook. Unlike Webhook it
// is not signed: the chat tool authenticates the sender by the secret in the URL, so the URL
// must be treated as a credential (emctl reads it from an environment variable). Chat tools do
// not deduplicate: after a retried delivery the same alert can appear twice, with the same ID.
type Chat struct {
	format   string
	url      string
	client   *http.Client
	interval time.Duration

	mu   sync.Mutex
	last time.Time
}

// NewChat validates the format and the endpoint (https, or plain http to a loopback host). client
// may be nil: Destinations{}.Client(), public addresses only (destination.go). Redirects are not
// followed.
func NewChat(format, endpoint string, client *http.Client) (*Chat, error) {
	var interval time.Duration
	switch format {
	case ChatSlack:
		interval = slackInterval
	case ChatTeams:
		interval = teamsInterval
	default:
		return nil, fmt.Errorf("alert: unknown chat format %q (use %s or %s)", format, ChatSlack, ChatTeams)
	}
	u, err := checkEndpoint(endpoint, format)
	if err != nil {
		return nil, err
	}
	return &Chat{format: format, url: u.String(), client: noRedirectClient(client), interval: interval}, nil
}

// Name implements Sink. It names the host only: the URL's path is the credential.
func (c *Chat) Name() string {
	u, _ := url.Parse(c.url)
	return c.format + " " + u.Host
}

// Send implements Sink. It spaces messages to stay within the chat tool's documented rate
// limit. A refused or throttled message (for example HTTP 429) is an error; the dispatcher
// retries a throttled one after its Retry-After (delivery.go). An alert whose text breaks the
// wording rules (Lint) is refused before anything is sent.
func (c *Chat) Send(ctx context.Context, a Alert) error {
	if err := checkWording(a, c.format); err != nil {
		return err
	}
	var body []byte
	var err error
	switch c.format {
	case ChatSlack:
		body, err = json.Marshal(SlackMessage(a))
	default:
		body, err = json.Marshal(TeamsMessage(a))
		if err == nil && len(body) > teamsMaxBytes {
			err = Permanent(fmt.Errorf("message is %d bytes, over the Teams limit of %d", len(body), teamsMaxBytes))
		}
	}
	if err != nil {
		return Permanent(err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if wait := c.interval - time.Since(c.last); !c.last.IsZero() && wait > 0 {
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
	err = postJSON(ctx, c.client, c.url, body, nil)
	c.last = time.Now()
	return err
}

// SlackMessage is the Slack incoming-webhook body for an alert: one mrkdwn text with the
// control characters &, < and > escaped as Slack documents.
func SlackMessage(a Alert) map[string]string {
	e := slackEscape
	var b strings.Builder
	fmt.Fprintf(&b, "*EvidenceMesh %s %s alert*: `%s`\n", e(strings.ToUpper(a.Severity)), e(a.Kind), e(clip(a.Stream)))
	b.WriteString(e(clip(a.Summary)) + "\n")
	for _, f := range facts(a) {
		fmt.Fprintf(&b, "• %s: %s\n", e(f[0]), e(f[1]))
	}
	b.WriteString("_" + e(a.Note) + "_")
	return map[string]string{"text": b.String()}
}

// TeamsMessage is the Teams Workflows webhook body for an alert: a message with one Adaptive Card
// (version 1.2) attachment, in the shape the Teams connector's webhook trigger documents.
func TeamsMessage(a Alert) map[string]any {
	color := "default"
	switch a.Level() {
	case High:
		color = "attention"
	case Medium:
		color = "warning"
	}
	var fs []map[string]string
	for _, f := range facts(a) {
		fs = append(fs, map[string]string{"title": f[0], "value": f[1]})
	}
	card := map[string]any{
		"$schema": "http://adaptivecards.io/schemas/adaptive-card.json",
		"type":    "AdaptiveCard",
		"version": "1.2",
		"body": []any{
			map[string]any{"type": "TextBlock", "text": fmt.Sprintf("EvidenceMesh %s %s alert", strings.ToUpper(a.Severity), a.Kind),
				"weight": "bolder", "size": "medium", "color": color, "wrap": true},
			map[string]any{"type": "TextBlock", "text": clip(a.Summary), "wrap": true},
			map[string]any{"type": "FactSet", "facts": fs},
			map[string]any{"type": "TextBlock", "text": a.Note, "isSubtle": true, "size": "small", "wrap": true},
		},
	}
	if a.Link != "" {
		// Action.OpenUrl is part of Adaptive Cards 1.2 (https://adaptivecards.io/explorer/Action.OpenUrl.html).
		card["actions"] = []any{map[string]any{"type": "Action.OpenUrl", "title": "Open in EvidenceMesh", "url": a.Link}}
	}
	return map[string]any{
		"type": "message",
		"attachments": []any{map[string]any{
			"contentType": "application/vnd.microsoft.card.adaptive",
			"contentUrl":  nil,
			"content":     card,
		}},
	}
}

// facts are the alert's details as (title, value) pairs, in a fixed order.
func facts(a Alert) [][2]string {
	out := [][2]string{{"Stream", clip(a.Stream)}}
	if d := a.Drift; d != nil {
		out = append(out, [2]string{"Rule", clip(d.Rule)}, [2]string{"Signature", clip(d.Signature)},
			[2]string{"Change", string(d.From) + " → " + string(d.To)})
		if len(d.ConfigChanged) > 0 {
			out = append(out, [2]string{"Our configuration changed", clip(strings.Join(d.ConfigChanged, ", "))})
		}
	}
	if g := a.Gap; g != nil {
		out = append(out, [2]string{"Gap", clip(fmt.Sprintf("%s to %s, %d slot(s), %s", g.From, g.To, g.Slots, g.Reason))})
		if g.Detail != "" {
			out = append(out, [2]string{"Detail", clip(g.Detail)})
		}
	}
	if sd := a.Seed; sd != nil {
		out = append(out, [2]string{"Run", sd.RunID}, [2]string{"Seeded items not proven present", clip(strings.Join(sd.Items, ", "))})
	}
	if w := a.Watch; w != nil {
		out = append(out, watchFacts(w)...)
	}
	out = append(out, [2]string{"Alert ID", a.ID})
	if a.LedgerSeq >= 0 { // a delivery test and a watch-source alert come from no ledger entry
		out = append(out, [2]string{"Ledger entry", strconv.Itoa(a.LedgerSeq)})
	}
	out = append(out, [2]string{"At", a.At})
	if a.Link != "" {
		out = append(out, [2]string{"Open in EvidenceMesh", a.Link})
	}
	return out
}

// slackEscape replaces Slack's control characters with HTML entities.
func slackEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// clip shortens s to at most maxField runes.
func clip(s string) string {
	if utf8.RuneCountInString(s) <= maxField {
		return s
	}
	r := []rune(s)
	return string(r[:maxField-1]) + "…"
}
