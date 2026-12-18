package alert

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
	"github.com/hassaankhalid225/evidence-mesh/internal/wording"
)

// Channels whose rendering of an alert Lint checks. ChatSlack and ChatTeams are channels too.
const (
	// ChannelJSON is the canonical JSON alert: the webhook body and the JSONL sink's line.
	ChannelJSON = "json"
	// ChannelEmail is the email subject and plain-text body.
	ChannelEmail = "email"
	// ChannelText is the text sink's line.
	ChannelText = "text"
)

// Channels lists every channel Lint knows, in a fixed order.
var Channels = []string{ChannelJSON, ChatSlack, ChatTeams, ChannelEmail, ChannelText}

// verbatimPlaceholder replaces verbatim third-party text before the lint.
const verbatimPlaceholder = "(verbatim detail)"

// lintProbe returns a copy of a with the text that is not EvidenceMesh's own replaced by a
// placeholder: a gap's detail and a watch-source alert's error and source URL, which are recorded verbatim (for example the last error of a failed
// run, as the provider or the system worded it). The wording rules allow verbatim quotation
// (PRD "Wording rules"); everything else in an alert is EvidenceMesh-authored or an identifier.
func lintProbe(a Alert) Alert {
	p := a
	if g := a.Gap; g != nil && g.Detail != "" {
		gc := *g
		gc.Detail = verbatimPlaceholder
		p.Gap = &gc
		p.Summary = strings.ReplaceAll(a.Summary, g.Detail, verbatimPlaceholder)
	}
	// A watch-source alert's error is the fetch or parse error as the HTTP client or the source
	// worded it, and its URL is the provider's: verbatim too.
	if w := a.Watch; w != nil {
		wc := *w
		if w.Error != "" {
			wc.Error = verbatimPlaceholder
			p.Summary = strings.ReplaceAll(p.Summary, w.Error, verbatimPlaceholder)
		}
		wc.URL = verbatimPlaceholder
		p.Watch = &wc
	}
	return p
}

// lines makes every line its own paragraph, so a negation on one line (one fact) never excuses a
// term on another.
func lines(s string) string { return strings.ReplaceAll(s, "\n", "\n\n") }

// Lint applies the product wording rules (PRD FR-EVD-12, wording.LintText) to the text channel
// would send for a, with verbatim third-party text set aside (lintProbe). It returns the
// violations, or an error for an unknown channel.
func Lint(a Alert, channel string) ([]wording.Violation, error) {
	p := lintProbe(a)
	switch channel {
	case ChannelJSON:
		b, err := canon.Marshal(p)
		if err != nil {
			return nil, err
		}
		return wording.LintJSON(b), nil
	case ChatSlack:
		return wording.LintText(lines(slackUnescape(SlackMessage(p)["text"]))), nil
	case ChatTeams:
		b, err := json.Marshal(TeamsMessage(p))
		if err != nil {
			return nil, err
		}
		return wording.LintJSON(b), nil
	case ChannelEmail:
		subject, body := emailText(p)
		return wording.LintText(lines(subject + "\n" + body)), nil
	case ChannelText:
		return wording.LintText(textLine(p)), nil
	}
	return nil, fmt.Errorf("alert: unknown channel %q", channel)
}

// checkWording is the render-time guard every sink applies before it sends: an alert whose text
// breaks the wording rules is refused as a permanent failure (class "rejected", not retried; it
// shows in the delivery history and can be redelivered once the text is fixed).
func checkWording(a Alert, channel string) error {
	v, err := Lint(a, channel)
	if err == nil {
		err = wording.Check(fmt.Sprintf("alert %s (%s)", a.ID, channel), v)
	}
	if err != nil {
		return Permanent(err)
	}
	return nil
}

// slackUnescape reverses slackEscape.
func slackUnescape(s string) string {
	return strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">").Replace(s)
}
