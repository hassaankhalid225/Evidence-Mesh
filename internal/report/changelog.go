package report

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"sort"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
	"github.com/hassaankhalid225/evidence-mesh/internal/wording"
)

// Public provider changelog (PRD F-FEED-01, FR-FEED-01): the drift that our known-answer tests
// confirmed and that a named person attributed to the provider, after a publication delay. It is
// computed only from a verified ledger, the link log and the change log, with fixed rules
// (ChangelogRules), so anyone holding the same inputs and the same as-of time recomputes the same
// changelog. Publishing it is a founder decision (docs/legal/OPEN_QUESTIONS.md #12): this code
// only writes files.

// ChangelogSchema identifies the changelog JSON format.
const ChangelogSchema = "https://evidencemesh.io/schemas/provider-changelog/v1"

// ChangelogNote states what the changelog is (wording rules, PRD).
const ChangelogNote = "Test results from repeated known-answer testing of evidence collection by EvidenceMesh. Each entry is drift " +
	"our tests confirmed on more than one run and that a named person linked to a provider change. An entry describes what " +
	"our tests observed with our test data; it is not a statement about any provider's product quality, and not a " +
	"statement that any method or tool is or is not fit for purpose."

// Attribution values: the link types (watch.LinkDocumented, watch.LinkUndocumented) that count as
// attribution to the provider. A "candidate" link and a machine suggestion never do.
const (
	AttributionDocumented   = "documented"
	AttributionUndocumented = "undocumented"
)

// DefaultChangelogDelay is the default publication delay: an entry appears this long after the
// drift was confirmed, which leaves time to review the attribution before it is public.
const DefaultChangelogDelay = 7 * 24 * time.Hour

// ChangelogRules are the inclusion rules; all must hold. They are printed in the changelog.
var ChangelogRules = []string{
	"The drift event moved a signature to confirmed (suspected, flaky and resolved transitions are not entries).",
	"None of EvidenceMesh's own configuration changed between the runs (otherwise the cause may be ours: an internal change is never listed).",
	"A named person recorded a link of type documented (a provider notice describes the change) or undocumented (no notice was found) for the stream and signature, with a reason. Machine suggestions and candidate links do not count.",
	"The confirmation is older than the publication delay at the as-of time, and the link was recorded by the as-of time.",
}

// ChangelogLinkInput is a recorded link (watch.Link), passed as plain fields so this package stays
// independent of the watcher.
type ChangelogLinkInput struct {
	ChangeID, Type, Stream, Signature, Linker, At string
}

// ChangelogNotice is a provider change entry an entry is linked to as documented.
type ChangelogNotice struct {
	ChangeID string `json:"changeId"`
	Title    string `json:"title"`
	Link     string `json:"link,omitempty"` // http(s) only
}

// ChangelogEntry is one confirmed, provider-attributed drift.
type ChangelogEntry struct {
	ID            string            `json:"id"`
	Date          string            `json:"date"` // YYYY-MM-DD (UTC) of the confirmation
	ConfirmedAt   string            `json:"confirmedAt"`
	Provider      string            `json:"provider"`
	EvidenceType  string            `json:"evidenceType"`
	Stream        string            `json:"stream"`
	Description   string            `json:"description"`
	Rule          string            `json:"rule"`
	Severity      string            `json:"severity"`
	Class         string            `json:"class"`
	ErrorCategory string            `json:"errorCategory"`
	Signature     string            `json:"signature"`
	Attribution   string            `json:"attribution"`
	Notices       []ChangelogNotice `json:"providerNotices"` // documented links only; empty for undocumented
	ResolvedAt    string            `json:"resolvedAt,omitempty"`
}

// Changelog is the public changelog as of one time.
type Changelog struct {
	Schema  string           `json:"schema"`
	Note    string           `json:"note"`
	Rules   []string         `json:"rules"`
	AsOf    string           `json:"asOf"`
	Delay   string           `json:"delay"`
	Cutoff  string           `json:"cutoff"` // confirmations at or before this time are eligible
	RuleSet string           `json:"ruleSet"`
	Entries []ChangelogEntry `json:"entries"`
	// Matrix is the provider × evidence-type status as of Cutoff (F-FEED-01), by MatrixRules.
	Matrix      []MatrixCell `json:"matrix"`
	MatrixRules []string     `json:"matrixRules"`
	LedgerLen   int          `json:"ledgerEntries"`
	LedgerTip   string       `json:"ledgerHead,omitempty"`
}

// Matrix statuses (MatrixRules, first match wins).
const (
	MatrixNotTested        = "not-tested"
	MatrixDriftPublished   = "drift-published"
	MatrixDriftUnderReview = "drift-under-review"
	MatrixInconclusive     = "inconclusive"
	MatrixNoConfirmedDrift = "no-confirmed-drift"
)

// MatrixFreshness is how recent a run must be, before the cutoff, for a cell to count as tested.
const MatrixFreshness = 48 * time.Hour

// MatrixRules are the matrix status rules, first match wins. They are printed with the matrix.
var MatrixRules = []string{
	MatrixNotTested + ": no run of the provider and evidence type in the 48 hours before the cutoff.",
	MatrixDriftPublished + ": a drift issue is confirmed or flaky at the cutoff and has an entry in this changelog.",
	MatrixDriftUnderReview + ": a drift issue is confirmed or flaky at the cutoff without an entry here (not attributed to the provider by a person, caused by our own configuration change, or within the publication delay). It is not presented as a provider change.",
	MatrixInconclusive + ": every run in the 48 hours before the cutoff was inconclusive.",
	MatrixNoConfirmedDrift + ": otherwise. Suspected drift (seen once, not yet confirmed) is not shown.",
}

// MatrixCell is the status of one provider and evidence type, over all its streams, at the cutoff.
type MatrixCell struct {
	Provider     string   `json:"provider"`
	EvidenceType string   `json:"evidenceType"`
	Status       string   `json:"status"`
	Streams      int      `json:"streams"`
	LastRun      string   `json:"lastRun,omitempty"` // the latest run at or before the cutoff
	Entries      []string `json:"entries"`           // changelog entry IDs for drift-published
}

// buildMatrix replays the ledger up to cutoff and computes the matrix. entries are the changelog
// entries (all confirmed at or before the cutoff).
func buildMatrix(l *drift.Ledger, cutoff time.Time, entries []ChangelogEntry) ([]MatrixCell, error) {
	policy := drift.DefaultPolicy
	if len(l.Entries) > 0 {
		policy = l.Entries[0].Policy
	}
	tr, err := drift.NewTracker(policy)
	if err != nil {
		return nil, err
	}
	type cellState struct {
		cell                   MatrixCell
		last                   time.Time
		fresh, freshConclusive int
		streams                map[string]bool
	}
	cells := map[string]*cellState{}
	cellOf := map[string]*cellState{}    // stream -> cell
	lastConfirmed := map[string]string{} // stream\x00signature -> time of the latest confirmation
	for _, e := range l.Entries {
		o := e.Observation
		if o.Gap != nil {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, o.At)
		if err != nil {
			return nil, fmt.Errorf("report: ledger entry %d time: %w", e.Seq, err)
		}
		if at.After(cutoff) {
			continue
		}
		prov, et := streamParts(o.Stream)
		k := prov + "\x00" + et
		c := cells[k]
		if c == nil {
			c = &cellState{cell: MatrixCell{Provider: prov, EvidenceType: et, Entries: []string{}}, streams: map[string]bool{}}
			cells[k] = c
		}
		cellOf[o.Stream] = c
		c.streams[o.Stream] = true
		if at.After(c.last) {
			c.last = at
			c.cell.LastRun = at.UTC().Format(time.RFC3339)
		}
		if cutoff.Sub(at) <= MatrixFreshness {
			c.fresh++
			if o.Verdict.Conclusive() {
				c.freshConclusive++
			}
		}
		for _, ev := range tr.Observe(o) {
			if ev.To == drift.Confirmed {
				lastConfirmed[ev.Stream+"\x00"+ev.Signature] = ev.At
			}
		}
	}
	published := map[string]string{} // stream\x00signature\x00confirmedAt -> entry ID
	for _, en := range entries {
		published[en.Stream+"\x00"+en.Signature+"\x00"+en.ConfirmedAt] = en.ID
	}
	open := map[*cellState][2]bool{} // [published, underReview]
	for _, i := range tr.Open() {
		if i.Status != drift.Confirmed && i.Status != drift.Flaky {
			continue
		}
		c := cellOf[i.Stream]
		if c == nil {
			continue
		}
		f := open[c]
		at := lastConfirmed[i.Stream+"\x00"+i.Signature]
		if t, err := time.Parse(time.RFC3339Nano, at); err == nil {
			at = t.UTC().Format(time.RFC3339)
		}
		if id, ok := published[i.Stream+"\x00"+i.Signature+"\x00"+at]; ok {
			f[0] = true
			c.cell.Entries = append(c.cell.Entries, id)
		} else {
			f[1] = true
		}
		open[c] = f
	}
	keys := make([]string, 0, len(cells))
	for k := range cells {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := []MatrixCell{}
	for _, k := range keys {
		c := cells[k]
		c.cell.Streams = len(c.streams)
		sort.Strings(c.cell.Entries)
		f := open[c]
		switch {
		case c.fresh == 0:
			c.cell.Status = MatrixNotTested
		case f[0]:
			c.cell.Status = MatrixDriftPublished
		case f[1]:
			c.cell.Status = MatrixDriftUnderReview
		case c.freshConclusive == 0:
			c.cell.Status = MatrixInconclusive
		default:
			c.cell.Status = MatrixNoConfirmedDrift
		}
		out = append(out, c.cell)
	}
	return out, nil
}

// changelogAnchor is the HTML id of an entry: "e-" and the hash part of its URN ID.
func changelogAnchor(id string) string {
	return "e-" + strings.TrimPrefix(id, "urn:evidencemesh:changelog:")
}

// matrixLabel is the display label of a matrix status.
func matrixLabel(s string) string {
	return map[string]string{MatrixNotTested: "Not tested", MatrixDriftPublished: "Drift detected (attributed)",
		MatrixDriftUnderReview: "Drift detected, not attributed to the provider", MatrixInconclusive: "Inconclusive",
		MatrixNoConfirmedDrift: "No confirmed drift"}[s]
}

// ChangelogWithheld counts confirmed events left out, by reason. It is for the operator (CLI
// output), not part of the published changelog.
type ChangelogWithheld struct {
	InternalChange int `json:"internalChange"`
	NotAttributed  int `json:"notAttributed"`
	Delayed        int `json:"delayed"`
}

// streamParts splits a ledger stream ID (provider/evidenceType/fixture/recipe).
func streamParts(stream string) (provider, evidenceType string) {
	parts := strings.SplitN(stream, "/", 3)
	provider = parts[0]
	if len(parts) > 1 {
		evidenceType = parts[1]
	}
	return provider, evidenceType
}

// timedEvent is a drift event with its parsed time.
type timedEvent struct {
	t  time.Time
	ev drift.Event
}

// internalChange reports whether our own configuration changed anywhere in the episode that ends
// with the confirmation (the last event of events): from the signature's onset (its latest
// transition out of none or resolved) to the confirmation. ConfigChanged is recorded per run, so
// a drift that began with our change carries it on the suspected event, not on the confirmation.
func internalChange(events []timedEvent, last drift.Event) bool {
	for k := len(events) - 1; k >= 0; k-- {
		ev := events[k].ev
		if ev.Stream != last.Stream || ev.Signature != last.Signature {
			continue
		}
		if len(ev.ConfigChanged) > 0 {
			return true
		}
		if ev.From == drift.None || ev.From == drift.Resolved {
			return false
		}
	}
	return false
}

// BuildChangelog computes the changelog as of asOf from a verified ledger. changes are the change
// log entries (for notice titles and links); links are the recorded links.
func BuildChangelog(l *drift.Ledger, changes []WeeklyChangeInput, links []ChangelogLinkInput, asOf time.Time, delay time.Duration) (*Changelog, ChangelogWithheld, error) {
	var held ChangelogWithheld
	if l == nil {
		return nil, held, errors.New("report: no ledger")
	}
	if delay < 0 {
		return nil, held, errors.New("report: negative publication delay")
	}
	asOf = asOf.UTC().Truncate(time.Second)
	cutoff := asOf.Add(-delay)
	c := &Changelog{Schema: ChangelogSchema, Note: ChangelogNote, Rules: ChangelogRules, AsOf: asOf.Format(time.RFC3339),
		Delay: delay.String(), Cutoff: cutoff.Format(time.RFC3339), RuleSet: reconcile.RuleSetVersion,
		Entries: []ChangelogEntry{}, LedgerLen: len(l.Entries)}
	if n := len(l.Entries); n > 0 {
		c.LedgerTip = l.Entries[n-1].Hash
	}
	byID := map[string]WeeklyChangeInput{}
	for _, ch := range changes {
		byID[ch.ID] = ch
	}
	type key struct{ stream, sig string }
	linksOf := map[key][]ChangelogLinkInput{}
	for _, ln := range links {
		t, err := time.Parse(time.RFC3339, ln.At)
		if err != nil {
			return nil, held, fmt.Errorf("report: link time %q: %w", ln.At, err)
		}
		if t.After(asOf) || (ln.Type != AttributionDocumented && ln.Type != AttributionUndocumented) {
			continue
		}
		k := key{ln.Stream, ln.Signature}
		linksOf[k] = append(linksOf[k], ln)
	}
	var all []timedEvent
	for _, e := range l.Entries {
		for _, ev := range e.Events {
			t, err := time.Parse(time.RFC3339Nano, ev.At)
			if err != nil {
				return nil, held, fmt.Errorf("report: event time %q: %w", ev.At, err)
			}
			all = append(all, timedEvent{t, ev})
		}
	}
	for i, a := range all {
		ev := a.ev
		if ev.To != drift.Confirmed || a.t.After(asOf) {
			continue
		}
		if internalChange(all[:i+1], ev) {
			held.InternalChange++
			continue
		}
		ls := linksOf[key{ev.Stream, ev.Signature}]
		if len(ls) == 0 {
			held.NotAttributed++
			continue
		}
		if a.t.After(cutoff) {
			held.Delayed++
			continue
		}
		prov, et := streamParts(ev.Stream)
		r, ok := reconcile.RuleByID(ev.Rule)
		if !ok {
			return nil, held, fmt.Errorf("report: event rule %q is not in rule set %s", ev.Rule, reconcile.RuleSetVersion)
		}
		sum := sha256.Sum256([]byte("changelog\x00" + ev.Stream + "\x00" + ev.Signature + "\x00" + ev.At))
		e := ChangelogEntry{ID: "urn:evidencemesh:changelog:" + hex.EncodeToString(sum[:12]), Date: a.t.UTC().Format("2006-01-02"),
			ConfirmedAt: a.t.UTC().Format(time.RFC3339), Provider: prov, EvidenceType: et, Stream: ev.Stream,
			Description: fmt.Sprintf("%s (%s) confirmed in %s collection from %s by repeated known-answer tests.", r.Name, r.ID, et, prov),
			Rule:        r.ID, Severity: string(r.Severity), Class: string(r.Class), ErrorCategory: string(r.Category),
			Signature: ev.Signature, Attribution: AttributionUndocumented, Notices: []ChangelogNotice{}}
		seen := map[string]bool{}
		for _, ln := range ls {
			if ln.Type != AttributionDocumented || seen[ln.ChangeID] {
				continue
			}
			seen[ln.ChangeID] = true
			e.Attribution = AttributionDocumented
			n := ChangelogNotice{ChangeID: ln.ChangeID}
			if ch, ok := byID[ln.ChangeID]; ok {
				n.Title = ch.Title
				if strings.HasPrefix(ch.Link, "https://") || strings.HasPrefix(ch.Link, "http://") {
					n.Link = ch.Link
				}
			}
			e.Notices = append(e.Notices, n)
		}
		sort.Slice(e.Notices, func(x, y int) bool { return e.Notices[x].ChangeID < e.Notices[y].ChangeID })
		// The first later resolution of the same signature, by the as-of time.
		for _, b := range all[i+1:] {
			if b.ev.Stream == ev.Stream && b.ev.Signature == ev.Signature && !b.t.After(asOf) {
				if b.ev.To == drift.Resolved {
					e.ResolvedAt = b.t.UTC().Format(time.RFC3339)
				}
				if b.ev.To == drift.Resolved || b.ev.To == drift.Confirmed {
					break
				}
			}
		}
		c.Entries = append(c.Entries, e)
	}
	sort.SliceStable(c.Entries, func(x, y int) bool {
		if c.Entries[x].ConfirmedAt != c.Entries[y].ConfirmedAt {
			return c.Entries[x].ConfirmedAt > c.Entries[y].ConfirmedAt
		}
		return c.Entries[x].ID < c.Entries[y].ID
	})
	m, err := buildMatrix(l, cutoff, c.Entries)
	if err != nil {
		return nil, held, err
	}
	c.Matrix, c.MatrixRules = m, MatrixRules
	return c, held, nil
}

// ChangelogJSON is the canonical JSON of the changelog (indented, trailing newline). Like the
// HTML, it refuses output that breaks the wording rules (FR-EVD-12): every string value is linted
// except bare URLs.
func ChangelogJSON(c *Changelog) ([]byte, error) {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := wording.Check("report: changelog JSON", wording.LintJSON(b)); err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// RenderChangelogHTML renders the changelog as a self-contained page (no scripts) and refuses
// output that breaks the wording rules.
func RenderChangelogHTML(c *Changelog) ([]byte, error) {
	t, err := template.New("changelog.html.tmpl").Funcs(template.FuncMap{"day": utcDay, "matrixLabel": matrixLabel, "anchor": changelogAnchor}).
		ParseFS(templates, "templates/changelog.html.tmpl", "templates/style.tmpl")
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, c); err != nil {
		return nil, err
	}
	if v := LintHTML(buf.String()); len(v) > 0 {
		return nil, fmt.Errorf("report: forbidden wording in changelog: %v", v)
	}
	return buf.Bytes(), nil
}
