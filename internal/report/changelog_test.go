package report

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// changelogLedger: four streams that confirm a drift on 2026-12-08, each testing one inclusion
// rule, plus a later resolution and a later confirmation.
func changelogLedger(t *testing.T) *drift.Ledger {
	t.Helper()
	l, err := drift.NewLedger(drift.DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	run := func(stream, at string, cfg string, v reconcile.Verdict, sigs ...string) {
		t.Helper()
		n++
		rules := map[string]string{}
		for _, s := range sigs {
			rules[s] = "COMP-001"
		}
		o := drift.Observation{Stream: stream, RunID: "run_" + strings.Repeat("0", 30) + string(rune('a'+n/10)) + string(rune('a'+n%10)), At: at,
			Verdict: v, ManifestSHA256: strings.Repeat("a", 64), Signatures: sigs, Rules: rules, Config: map[string]string{"collector": cfg}}
		if _, err := l.Append(o); err != nil {
			t.Fatal(err)
		}
	}
	const doc, undoc, ours, unlinked = "m365/mail/a/x", "slack/chat/b/x", "gmail/mail/c/x", "m365/files/d/x"
	for _, s := range []string{doc, undoc, ours, unlinked} {
		run(s, "2026-12-01T09:00:00Z", "v1", reconcile.Pass)
	}
	// Documented and undocumented attribution: provider side only (same configuration).
	run(doc, "2026-12-08T09:00:00Z", "v1", reconcile.Fail, "s1")
	run(doc, "2026-12-08T09:15:00Z", "v1", reconcile.Fail, "s1")
	run(undoc, "2026-12-08T10:00:00Z", "v1", reconcile.Fail, "s2")
	run(undoc, "2026-12-08T10:15:00Z", "v1", reconcile.Fail, "s2")
	// Our collector changed at the onset: the confirmation itself carries no config change.
	run(ours, "2026-12-08T11:00:00Z", "v2", reconcile.Fail, "s3")
	run(ours, "2026-12-08T11:15:00Z", "v2", reconcile.Fail, "s3")
	// Confirmed, provider side, but nobody recorded a link.
	run(unlinked, "2026-12-08T12:00:00Z", "v1", reconcile.Fail, "s4")
	run(unlinked, "2026-12-08T12:15:00Z", "v1", reconcile.Fail, "s4")
	// The documented drift resolves; the undocumented one is confirmed too recently for a second one.
	for _, at := range []string{"2026-12-09T09:00:00Z", "2026-12-10T09:00:00Z", "2026-12-11T09:00:00Z"} {
		run(doc, at, "v1", reconcile.Pass)
	}
	return l
}

func changelogLinks() []ChangelogLinkInput {
	return []ChangelogLinkInput{
		{ChangeID: "c1", Type: AttributionDocumented, Stream: "m365/mail/a/x", Signature: "s1", Linker: "A. Analyst", At: "2026-12-08T12:00:00Z"},
		{ChangeID: "c2", Type: AttributionDocumented, Stream: "m365/mail/a/x", Signature: "s1", Linker: "A. Analyst", At: "2026-12-08T12:00:00Z"},
		{ChangeID: "c1", Type: AttributionDocumented, Stream: "m365/mail/a/x", Signature: "s1", Linker: "B. Reviewer", At: "2026-12-08T13:00:00Z"}, // duplicate notice
		{ChangeID: "u1", Type: AttributionUndocumented, Stream: "slack/chat/b/x", Signature: "s2", Linker: "A. Analyst", At: "2026-12-08T12:00:00Z"},
		{ChangeID: "c3", Type: AttributionDocumented, Stream: "gmail/mail/c/x", Signature: "s3", Linker: "A. Analyst", At: "2026-12-08T12:00:00Z"},
		{ChangeID: "c4", Type: "candidate", Stream: "m365/files/d/x", Signature: "s4", Linker: "A. Analyst", At: "2026-12-08T12:00:00Z"},
	}
}

func changelogChanges() []WeeklyChangeInput {
	return []WeeklyChangeInput{
		{ID: "c1", Title: "Export path deprecated", Link: "https://example.test/c1"},
		{ID: "c2", Title: "Odd link", Link: "javascript:alert(1)"},
	}
}

func TestBuildChangelog(t *testing.T) {
	l := changelogLedger(t)
	asOf := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	c, held, err := BuildChangelog(l, changelogChanges(), changelogLinks(), asOf, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if c.Cutoff != "2026-12-09T00:00:00Z" || c.AsOf != "2026-12-16T00:00:00Z" || c.Delay != "168h0m0s" {
		t.Errorf("header %s %s %s", c.AsOf, c.Cutoff, c.Delay)
	}
	if len(c.Entries) != 2 {
		t.Fatalf("entries %+v", c.Entries)
	}
	undoc, doc := c.Entries[0], c.Entries[1] // newest first
	if doc.Stream != "m365/mail/a/x" || doc.Attribution != AttributionDocumented || doc.Provider != "m365" || doc.EvidenceType != "mail" ||
		doc.Date != "2026-12-08" || doc.Rule != "COMP-001" || doc.Severity != "critical" || doc.ErrorCategory != "incompleteness" ||
		doc.Class != "completeness" || doc.ResolvedAt == "" || !strings.HasPrefix(doc.ID, "urn:evidencemesh:changelog:") {
		t.Errorf("documented entry %+v", doc)
	}
	if len(doc.Notices) != 2 || doc.Notices[0] != (ChangelogNotice{"c1", "Export path deprecated", "https://example.test/c1"}) ||
		doc.Notices[1] != (ChangelogNotice{"c2", "Odd link", ""}) {
		t.Errorf("notices %+v (deduplicated, sorted, web links only)", doc.Notices)
	}
	if undoc.Stream != "slack/chat/b/x" || undoc.Attribution != AttributionUndocumented || len(undoc.Notices) != 0 || undoc.ResolvedAt != "" {
		t.Errorf("undocumented entry %+v", undoc)
	}
	// Our own change and the unlinked (or candidate-only) drift are withheld, never listed.
	if held != (ChangelogWithheld{InternalChange: 1, NotAttributed: 1}) {
		t.Errorf("withheld %+v", held)
	}
	for _, e := range c.Entries {
		if e.Stream == "gmail/mail/c/x" || e.Stream == "m365/files/d/x" {
			t.Errorf("listed %s", e.Stream)
		}
	}

	// The publication delay: nothing confirmed after the cutoff is listed yet.
	early, held, err := BuildChangelog(l, nil, changelogLinks(), time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC), 7*24*time.Hour)
	if err != nil || len(early.Entries) != 0 || held.Delayed != 2 {
		t.Errorf("delay: %v %+v %+v", err, early.Entries, held)
	}
	// As of a time before the links were recorded, the drift is not attributed.
	before, held, _ := BuildChangelog(l, nil, changelogLinks(), time.Date(2026, 12, 8, 11, 30, 0, 0, time.UTC), 0)
	if len(before.Entries) != 0 || held.NotAttributed != 2 {
		t.Errorf("links after as-of counted: %+v %+v", before.Entries, held)
	}
	// As of a time before the resolution, it is not shown as resolved.
	mid, _, _ := BuildChangelog(l, changelogChanges(), changelogLinks(), time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC), 0)
	for _, e := range mid.Entries {
		if e.ResolvedAt != "" {
			t.Errorf("resolution after as-of shown: %+v", e)
		}
	}

	// Deterministic, and the HTML passes the wording lint.
	c2, _, _ := BuildChangelog(l, changelogChanges(), changelogLinks(), asOf, 7*24*time.Hour)
	j1, _ := ChangelogJSON(c)
	j2, _ := ChangelogJSON(c2)
	if !bytes.Equal(j1, j2) {
		t.Error("changelog not deterministic")
	}
	h, err := RenderChangelogHTML(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Provider changelog", `href="https://example.test/c1"`, "No provider notice found (undocumented)", "Odd link (c2)", "Inclusion rules", "168h0m0s"} {
		if !strings.Contains(string(h), want) {
			t.Errorf("html lacks %q", want)
		}
	}
	if strings.Contains(string(h), "javascript:") || strings.Contains(string(h), "<script") {
		t.Error("unsafe html")
	}
	empty, _, _ := BuildChangelog(l, nil, nil, asOf, 0)
	if h, _ := RenderChangelogHTML(empty); !strings.Contains(string(h), "No entries") {
		t.Error("empty changelog")
	}
	if j, _ := ChangelogJSON(empty); !strings.Contains(string(j), `"entries": []`) {
		t.Error("empty entries must be [] not null")
	}

	// Bad inputs.
	if _, _, err := BuildChangelog(nil, nil, nil, asOf, 0); err == nil {
		t.Error("nil ledger accepted")
	}
	if _, _, err := BuildChangelog(l, nil, nil, asOf, -time.Hour); err == nil {
		t.Error("negative delay accepted")
	}
	if _, _, err := BuildChangelog(l, nil, []ChangelogLinkInput{{Type: AttributionDocumented, At: "yesterday"}}, asOf, 0); err == nil {
		t.Error("bad link time accepted")
	}
}

func TestChangelogWording(t *testing.T) {
	for _, s := range append([]string{ChangelogNote}, ChangelogRules...) {
		if v := LintHTML(s); len(v) > 0 {
			t.Errorf("%q: %v", s, v)
		}
	}
}

func TestChangelogMatrix(t *testing.T) {
	l := changelogLedger(t)
	cell := func(c *Changelog, prov, et string) MatrixCell {
		t.Helper()
		for _, m := range c.Matrix {
			if m.Provider == prov && m.EvidenceType == et {
				return m
			}
		}
		t.Fatalf("no cell %s/%s in %+v", prov, et, c.Matrix)
		return MatrixCell{}
	}
	// Cutoff 2026-12-09T00:00Z: every stream ran on 12-08, so all are fresh.
	c, _, err := BuildChangelog(l, changelogChanges(), changelogLinks(), time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC), 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Matrix) != 4 || len(c.MatrixRules) != 5 {
		t.Fatalf("matrix %+v", c.Matrix)
	}
	// m365/mail: confirmed, attributed and published (its resolution comes after the cutoff).
	if m := cell(c, "m365", "mail"); m.Status != MatrixDriftPublished || len(m.Entries) != 1 || m.Entries[0] != c.Entries[1].ID ||
		m.LastRun != "2026-12-08T09:15:00Z" || m.Streams != 1 {
		t.Errorf("m365/mail %+v", m)
	}
	if m := cell(c, "slack", "chat"); m.Status != MatrixDriftPublished {
		t.Errorf("slack/chat %+v", m)
	}
	// Our own change, and drift nobody attributed: detected, never shown as the provider's.
	if m := cell(c, "gmail", "mail"); m.Status != MatrixDriftUnderReview || len(m.Entries) != 0 {
		t.Errorf("gmail/mail %+v", m)
	}
	if m := cell(c, "m365", "files"); m.Status != MatrixDriftUnderReview {
		t.Errorf("m365/files %+v", m)
	}
	// Later cutoff (2026-12-12): the m365 mail drift has resolved; the others last ran over 48h ago.
	late, _, _ := BuildChangelog(l, changelogChanges(), changelogLinks(), time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC), 0)
	if m := cell(late, "m365", "mail"); m.Status != MatrixNoConfirmedDrift || m.LastRun != "2026-12-11T09:00:00Z" {
		t.Errorf("m365/mail later %+v", m)
	}
	for _, pe := range [][2]string{{"slack", "chat"}, {"gmail", "mail"}, {"m365", "files"}} {
		if m := cell(late, pe[0], pe[1]); m.Status != MatrixNotTested {
			t.Errorf("%v later %+v", pe, m)
		}
	}
	// Before any drift (cutoff 2026-12-02): every cell ran on 12-01 with no drift.
	early, _, _ := BuildChangelog(l, nil, nil, time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC), 0)
	for _, m := range early.Matrix {
		if m.Status != MatrixNoConfirmedDrift {
			t.Errorf("early %+v", m)
		}
	}
	// Suspected drift is not shown: cutoff between the two failing runs of m365/mail.
	mid, _, _ := BuildChangelog(l, nil, nil, time.Date(2026, 12, 8, 9, 5, 0, 0, time.UTC), 0)
	if m := cell(mid, "m365", "mail"); m.Status != MatrixNoConfirmedDrift {
		t.Errorf("suspected shown: %+v", m)
	}
	// Before the first run: no cells.
	none, _, _ := BuildChangelog(l, nil, nil, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), 0)
	if len(none.Matrix) != 0 {
		t.Errorf("cells before any run: %+v", none.Matrix)
	}
	if j, _ := ChangelogJSON(none); !strings.Contains(string(j), `"matrix": []`) {
		t.Error("empty matrix must be [] not null")
	}
	h, err := RenderChangelogHTML(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Provider × evidence type", "Drift detected, not attributed to the provider", `href="#` + changelogAnchor(c.Entries[1].ID) + `"`, `<tr id="` + changelogAnchor(c.Entries[1].ID) + `">`} {
		if !strings.Contains(string(h), want) {
			t.Errorf("html lacks %q", want)
		}
	}
	for _, r := range MatrixRules {
		if v := LintHTML(r); len(v) > 0 {
			t.Errorf("%q: %v", r, v)
		}
	}
}
