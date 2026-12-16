package api

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
	"github.com/hassaankhalid225/evidence-mesh/internal/watch"
)

func detailURL(stream, sig string) string {
	return "/api/v1/drift/issues/detail?stream=" + url.QueryEscape(stream) + "&signature=" + url.QueryEscape(sig)
}

// The standard store: chat runs 0 (PASS), 1 and 2 (edit flag removed: MEAN-002 suspected, then
// confirmed), 3 (PASS again: resolved).
func TestDriftIssueDetail(t *testing.T) {
	ts := newTestStore(t)
	s := newServer(t, ts.root, Options{})
	all := decode[DriftIssuesResponse](t, get(t, s, "/api/v1/drift/issues?status=all"))
	if len(all.Issues) == 0 {
		t.Fatal("no issues in the standard store")
	}
	at := map[string]string{}
	for _, r := range decode[RunsResponse](t, get(t, s, "/api/v1/runs")).Runs {
		at[r.RunID] = r.At
	}
	for _, issue := range all.Issues {
		d := decode[DriftIssueDetail](t, get(t, s, detailURL(issue.Stream, issue.Signature)))
		if !d.Ledger.Verified || d.Ledger != all.Ledger {
			t.Fatalf("ledger %+v", d.Ledger)
		}
		if fmt.Sprint(d.Issue) != fmt.Sprint(issue) {
			t.Fatalf("issue %+v, want %+v (as listed)", d.Issue, issue)
		}
		// The rule's description is the catalogue's own text, not new prose.
		want, _ := reconcile.RuleByID(issue.Rule)
		if d.Rule == nil || d.Rule.ID != want.ID || d.Rule.FiresWhen != want.FiresWhen || d.Rule.Name != want.Name ||
			d.Rule.Severity != string(want.Severity) || d.Rule.Category != string(want.Category) || d.Rule.RuleSet != reconcile.RuleSetVersion {
			t.Fatalf("rule %+v, want %+v", d.Rule, want)
		}
		// Since when: the run that first saw it; resolved by run 3, so not open.
		if d.FirstSeenAt != at[ts.chat[1]] || d.OpenSince != nil || d.ResolvedAt == nil || *d.ResolvedAt != at[ts.chat[3]] {
			t.Fatalf("firstSeenAt %s openSince %v resolvedAt %v", d.FirstSeenAt, d.OpenSince, d.ResolvedAt)
		}
		var trans []string
		for _, e := range d.Events {
			if e.Stream != issue.Stream || e.Signature != issue.Signature || e.ConfigChanged == nil {
				t.Fatalf("event %+v", e)
			}
			trans = append(trans, e.From+">"+e.To+"@"+e.RunID)
		}
		wantTrans := []string{">suspected@" + ts.chat[1], "suspected>confirmed@" + ts.chat[2], "confirmed>resolved@" + ts.chat[3]}
		if strings.Join(trans, " ") != strings.Join(wantTrans, " ") {
			t.Fatalf("events %v, want %v", trans, wantTrans)
		}
		// Runs: baseline = last PASS before the first sighting; findings only for this signature.
		if d.Baseline == nil || d.Baseline.RunID != ts.chat[0] || d.Baseline.Verdict != "PASS" || len(d.Baseline.Findings) != 0 {
			t.Fatalf("baseline %+v", d.Baseline)
		}
		for _, ir := range []IssueRun{*d.Baseline, d.FirstSeenRun, d.LastSeenRun} {
			if ir.Pack.State != packVerified || ir.At != at[ir.RunID] {
				t.Fatalf("run %+v", ir)
			}
		}
		if d.FirstSeenRun.RunID != ts.chat[1] || d.LastSeenRun.RunID != ts.chat[2] {
			t.Fatalf("first %s last %s", d.FirstSeenRun.RunID, d.LastSeenRun.RunID)
		}
		for _, ir := range []IssueRun{d.FirstSeenRun, d.LastSeenRun} {
			if len(ir.Findings) == 0 {
				t.Fatalf("%s: no findings for %s", ir.RunID, issue.Signature)
			}
			for _, f := range ir.Findings {
				sig := strings.Join([]string{f.Rule, f.Container, f.Key, f.ChildKey, f.Field}, "|")
				if sig != issue.Signature || f.Explanation == "" || f.Annotations == nil {
					t.Fatalf("finding %+v does not belong to %s", f, issue.Signature)
				}
				// Contract (PRD FR-ENG-06, NFR-AUD-01): every finding carries all five links:
				// rule ID, error category, fixture key, request rows and raw capture.
				r, _ := reconcile.RuleByID(f.Rule)
				if f.Rule == "" || f.Category == "" || f.Category != string(r.Category) || f.Key == "" || f.RawRef == "" || len(f.Requests) == 0 {
					t.Fatalf("finding %+v lacks a link", f)
				}
			}
		}
		// Before / after: the canonical records of the edited item. The baseline collection shows
		// it as edited; the first drifted run does not (the profile removes the edit flag).
		if len(d.Items) != 1 || d.ItemsOmitted != 0 {
			t.Fatalf("items %+v", d.Items)
		}
		it := d.Items[0]
		if it.Key != signatureKey(issue.Signature) || it.Kind == "" || it.Marker == "" || it.Container == "" {
			t.Fatalf("item %+v", it)
		}
		if it.Before == nil || it.After == nil || it.Before.Record == nil || it.After.Record == nil ||
			it.Before.RunID != ts.chat[0] || it.After.RunID != ts.chat[1] || it.Before.Matches != 1 || it.After.Matches != 1 {
			t.Fatalf("before %+v after %+v", it.Before, it.After)
		}
		if issue.Rule == "MEAN-002" && strings.HasSuffix(issue.Signature, "|edited") && (!it.Before.Record.Edited || it.After.Record.Edited) {
			t.Fatalf("edit flag before %v after %v", it.Before.Record.Edited, it.After.Record.Edited)
		}
		if it.Before.Record.Marker != it.Marker || it.After.Request == nil || it.After.Request.Status != http.StatusOK ||
			it.After.Request.Method != http.MethodGet || it.After.Record.RawRef == "" {
			t.Fatalf("record or request %+v %+v", it.After.Record, it.After.Request)
		}
		// The finding's request rows include the request that returned the drifted record.
		if f := d.FirstSeenRun.Findings[0]; f.RawRef != it.After.Record.RawRef || !slices.Contains(f.Requests, it.After.Request.Seq) {
			t.Fatalf("finding links %v / %s, record request %d / %s", f.Requests, f.RawRef, it.After.Request.Seq, it.After.Record.RawRef)
		}
		for k := range it.After.Request.Headers {
			if k == "authorization" || k == "set-cookie" || k == "cookie" {
				t.Fatalf("credential header %s", k)
			}
		}
		// Configuration: both fingerprints recorded and equal (same build), and the hash is the
		// manifest's configurationFingerprint. Every component but pathB (single-path runs).
		c := d.Config
		if c.Baseline == nil || !c.Compared || len(c.Changed) != 0 || !c.Baseline.Recorded || !c.FirstSeen.Recorded ||
			c.Baseline.RunID != ts.chat[0] || c.FirstSeen.RunID != ts.chat[1] || len(c.FirstSeen.Components) != len(evidence.FingerprintComponents)-1 {
			t.Fatalf("configuration %+v", c)
		}
		rd := decode[RunDetail](t, get(t, s, "/api/v1/runs/"+ts.chat[1]))
		if rd.Manifest == nil || rd.Manifest.FingerprintSHA256 != c.FirstSeen.SHA256 {
			t.Fatalf("fingerprint %s, manifest %v", c.FirstSeen.SHA256, rd.Manifest)
		}
	}
	// Same request, same bytes.
	i := all.Issues[0]
	if a, b := get(t, s, detailURL(i.Stream, i.Signature)).Body.String(), get(t, s, detailURL(i.Stream, i.Signature)).Body.String(); a != b {
		t.Fatal("detail is not deterministic")
	}
}

func TestDriftIssueDetailOpen(t *testing.T) {
	ts := newTestStore(t)
	// Drop the run that resolved the drift: the issue stays confirmed.
	root := copyStore(t, ts.root)
	lp := filepath.Join(root, "ledger.jsonl")
	b, err := os.ReadFile(lp)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lp, []byte(strings.Join(strings.SplitAfter(string(b), "\n")[:3], "")), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newServer(t, root, Options{})
	open := decode[DriftIssuesResponse](t, get(t, s, "/api/v1/drift/issues"))
	if len(open.Issues) == 0 {
		t.Fatal("no open issue")
	}
	runs := decode[RunsResponse](t, get(t, s, "/api/v1/runs")).Runs
	firstAt := ""
	for _, r := range runs {
		if r.RunID == ts.chat[1] {
			firstAt = r.At
		}
	}
	d := decode[DriftIssueDetail](t, get(t, s, detailURL(open.Issues[0].Stream, open.Issues[0].Signature)))
	if d.Issue.Status != "confirmed" || d.OpenSince == nil || *d.OpenSince != firstAt || d.ResolvedAt != nil || d.FirstSeenAt != firstAt {
		t.Fatalf("status %s openSince %v resolvedAt %v", d.Issue.Status, d.OpenSince, d.ResolvedAt)
	}
}

func TestDriftIssueDetailRequests(t *testing.T) {
	ts := newTestStore(t)
	s := newServer(t, ts.root, Options{})
	i := decode[DriftIssuesResponse](t, get(t, s, "/api/v1/drift/issues?status=all")).Issues[0]
	st, sig := url.QueryEscape(i.Stream), url.QueryEscape(i.Signature)
	for _, target := range []string{
		"/api/v1/drift/issues/detail",
		"/api/v1/drift/issues/detail?stream=" + st,
		"/api/v1/drift/issues/detail?signature=" + sig,
		"/api/v1/drift/issues/detail?stream=&signature=" + sig,
		"/api/v1/drift/issues/detail?stream=" + st + "&signature=",
		"/api/v1/drift/issues/detail?stream=" + st + "&signature=" + sig + "&status=all",
		"/api/v1/drift/issues/detail?stream=" + st + "&stream=" + st + "&signature=" + sig,
		"/api/v1/drift/issues/detail?stream=" + st + "&signature=" + strings.Repeat("x", 600),
	} {
		t.Run(target, func(t *testing.T) {
			problem(t, get(t, s, target), http.StatusBadRequest, ProblemBadRequest)
		})
	}
	p := problem(t, get(t, s, detailURL("no/such/stream/here", i.Signature)), http.StatusNotFound, ProblemNotFound)
	if !strings.Contains(p.Detail, "no stream") {
		t.Fatalf("detail %q", p.Detail)
	}
	p = problem(t, get(t, s, detailURL(i.Stream, "MEAN-001|nowhere|nothing||text")), http.StatusNotFound, ProblemNotFound)
	if !strings.Contains(p.Detail, "no drift issue") {
		t.Fatalf("detail %q", p.Detail)
	}
	// The mail stream exists but has no issues.
	problem(t, get(t, s, detailURL(strings.ReplaceAll(i.Stream, "chat", "mail"), i.Signature)), http.StatusNotFound, ProblemNotFound)
	if rec := do(t, s, http.MethodPost, detailURL(i.Stream, i.Signature)); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST: %d", rec.Code)
	}

	// ETag: same tag for the same answer, 304 on a match, and a ledger that stops verifying is
	// a 503 whatever the client sends.
	root := copyStore(t, ts.root)
	s2 := newServer(t, root, Options{})
	rec := get(t, s2, detailURL(i.Stream, i.Signature))
	tag := rec.Header().Get(headerETag)
	if rec.Code != http.StatusOK || tag != etagOf(rec.Body.Bytes()) {
		t.Fatalf("status %d ETag %q", rec.Code, tag)
	}
	for _, inm := range []string{tag, "W/" + tag, "*"} {
		if nm := do(t, s2, http.MethodGet, detailURL(i.Stream, i.Signature), "If-None-Match", inm); nm.Code != http.StatusNotModified || nm.Body.Len() != 0 {
			t.Fatalf("If-None-Match %s: %d", inm, nm.Code)
		}
	}
	// A new ledger entry changes the tag.
	env := *ts.env
	env.Store.Root = root
	env.Gap(t, ts.env.Clock.T.Add(time.Hour), drift.Gap{From: "2026-12-01T20:00:00Z", To: "2026-12-01T20:00:00Z", Slots: 1, Reason: drift.GapSkipped})
	if rec := do(t, s2, http.MethodGet, detailURL(i.Stream, i.Signature), "If-None-Match", tag); rec.Code != http.StatusOK {
		t.Fatalf("after a new ledger entry: %d", rec.Code)
	}
	flipByte(t, filepath.Join(root, "ledger.jsonl"), `"verdict":"P`)
	for _, inm := range []string{tag, "*"} {
		rec := do(t, s2, http.MethodGet, detailURL(i.Stream, i.Signature), "If-None-Match", inm)
		problem(t, rec, http.StatusServiceUnavailable, ProblemLedgerUnverified)
	}
}

// A pack that is missing, swapped or tampered with contributes nothing; the answer says why.
func TestDriftIssueDetailPackProblems(t *testing.T) {
	ts := newTestStore(t)
	root := copyStore(t, ts.root)
	s := newServer(t, root, Options{})
	i := decode[DriftIssuesResponse](t, get(t, s, "/api/v1/drift/issues?status=all")).Issues[0]
	runs := filepath.Join(root, "runs")
	// Baseline pack missing; first-seen pack tampered; last-seen pack replaced by another run's.
	if err := os.Rename(filepath.Join(runs, ts.chat[0]), filepath.Join(root, "moved-away")); err != nil {
		t.Fatal(err)
	}
	flipByte(t, filepath.Join(runs, ts.chat[1], evidence.FileCollection), `"items":[{`)
	if err := os.RemoveAll(filepath.Join(runs, ts.chat[2])); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(runs, ts.chat[3]), filepath.Join(runs, ts.chat[2])); err != nil {
		t.Fatal(err)
	}
	d := decode[DriftIssueDetail](t, get(t, s, detailURL(i.Stream, i.Signature)))
	if d.Baseline == nil || d.Baseline.Pack.State != packMissing || len(d.Baseline.Findings) != 0 {
		t.Fatalf("baseline %+v", d.Baseline)
	}
	if d.FirstSeenRun.Pack.State != packUnverified || !strings.Contains(d.FirstSeenRun.Pack.Detail, "V12") || len(d.FirstSeenRun.Findings) != 0 {
		t.Fatalf("first seen %+v", d.FirstSeenRun)
	}
	if strings.Contains(d.FirstSeenRun.Pack.Detail, root) {
		t.Fatalf("detail leaks the store path: %q", d.FirstSeenRun.Pack.Detail)
	}
	if d.LastSeenRun.Pack.State != packMismatch || len(d.LastSeenRun.Findings) != 0 {
		t.Fatalf("last seen %+v", d.LastSeenRun)
	}
	// The item is still named by the signature, with no records.
	if len(d.Items) != 1 || d.Items[0].Key != signatureKey(i.Signature) || d.Items[0].Before != nil || d.Items[0].After != nil || d.Items[0].Kind != "" {
		t.Fatalf("items %+v", d.Items)
	}
	// The ledger-side parts do not depend on the packs.
	if len(d.Events) != 3 || !d.Config.Compared {
		t.Fatalf("events %d configuration %+v", len(d.Events), d.Config)
	}
}

// Synthetic ledgers (no packs): baseline selection, configuration differences, fingerprints
// missing from older entries, issues that reappear and issues with no item key.
func TestDriftIssueDetailLedgerOnly(t *testing.T) {
	l, err := drift.NewLedger(drift.DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	const stream = "sim/chat/fixture/recipe"
	sigItem := "MEAN-001|general|m1||text"
	sigCont := "COMP-006|general|||"
	cfg := func(collector string) map[string]string {
		m := map[string]string{}
		for _, c := range evidence.FingerprintComponents {
			m[c] = strings.Repeat("a", 64)
		}
		m["collector"] = collector
		return m
	}
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	add := func(k int, verdict reconcile.Verdict, config map[string]string, sigs ...string) {
		o := drift.Observation{Stream: stream, RunID: fmt.Sprintf("run_%032x", k), At: t0.Add(time.Duration(k) * time.Hour).Format(time.RFC3339),
			Verdict: verdict, ManifestSHA256: strings.Repeat("0", 64), Rules: map[string]string{}, Config: config}
		for _, s := range sigs {
			o.Signatures = append(o.Signatures, s)
			o.Rules[s] = strings.SplitN(s, "|", 2)[0]
		}
		if _, err := l.Append(o); err != nil {
			t.Fatal(err)
		}
	}
	add(0, reconcile.Pass, nil)                          // before fingerprints were recorded
	add(1, reconcile.Pass, cfg(strings.Repeat("b", 64))) // baseline
	add(2, reconcile.Warn, cfg(strings.Repeat("b", 64))) // not a PASS: never a baseline
	add(3, reconcile.Fail, cfg(strings.Repeat("c", 64)), sigItem, sigCont)
	add(4, reconcile.Pass, cfg(strings.Repeat("c", 64)))          // resolves both
	add(5, reconcile.Fail, cfg(strings.Repeat("c", 64)), sigItem) // reappears
	s := newServer(t, synthStore(t, l), Options{})
	run := func(k int) string { return fmt.Sprintf("run_%032x", k) }

	d := decode[DriftIssueDetail](t, get(t, s, detailURL(stream, sigItem)))
	if d.Baseline == nil || d.Baseline.RunID != run(1) || d.FirstSeenRun.RunID != run(3) || d.LastSeenRun.RunID != run(5) {
		t.Fatalf("runs %+v %s %s", d.Baseline, d.FirstSeenRun.RunID, d.LastSeenRun.RunID)
	}
	for _, ir := range []IssueRun{*d.Baseline, d.FirstSeenRun, d.LastSeenRun} {
		if ir.Pack.State != packMissing || len(ir.Findings) != 0 {
			t.Fatalf("run %+v", ir)
		}
	}
	// Our collector changed between the baseline and the first failing run.
	if !d.Config.Compared || strings.Join(d.Config.Changed, ",") != "collector" || d.Config.Baseline.SHA256 == d.Config.FirstSeen.SHA256 {
		t.Fatalf("configuration %+v", d.Config)
	}
	// Reappeared: open since the run that reopened it, first seen long before.
	if d.Issue.Status != "suspected" || d.OpenSince == nil || *d.OpenSince != t0.Add(5*time.Hour).Format(time.RFC3339) ||
		d.FirstSeenAt != t0.Add(3*time.Hour).Format(time.RFC3339) || d.ResolvedAt != nil || len(d.Events) != 3 {
		t.Fatalf("since %v first %s resolved %v events %d", d.OpenSince, d.FirstSeenAt, d.ResolvedAt, len(d.Events))
	}
	if d.Rule == nil || d.Rule.ID != "MEAN-001" {
		t.Fatalf("rule %+v", d.Rule)
	}

	// A container-level issue names no item.
	d = decode[DriftIssueDetail](t, get(t, s, detailURL(stream, sigCont)))
	if len(d.Items) != 0 || d.Issue.Status != "resolved" || d.ResolvedAt == nil || d.OpenSince != nil {
		t.Fatalf("container issue %+v", d)
	}

	// No baseline: the stream's first runs already show the issue, and fingerprints are missing.
	l2, err := drift.NewLedger(drift.DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	l = l2
	add(0, reconcile.Fail, nil, "NOPE-001|general|m1||text")
	s = newServer(t, synthStore(t, l), Options{})
	d = decode[DriftIssueDetail](t, get(t, s, detailURL(stream, "NOPE-001|general|m1||text")))
	if d.Baseline != nil || d.Config.Baseline != nil || d.Config.Compared || d.Config.FirstSeen.Recorded || d.Config.FirstSeen.SHA256 != "" ||
		d.Config.Changed == nil || d.Config.FirstSeen.Components == nil || d.Rule != nil {
		t.Fatalf("no baseline %+v rule %+v", d.Config, d.Rule)
	}
	if len(d.Items) != 1 || d.Items[0].Key != "m1" || d.Items[0].Before != nil || d.Items[0].After != nil {
		t.Fatalf("items %+v", d.Items)
	}
}

func TestReadPinned(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.json")
	if err := os.WriteFile(p, []byte(`{"a":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var v map[string]int
	if err := readPinned(p, strings.Repeat("0", 64), &v); err == nil {
		t.Fatal("a file that does not match its pinned hash was read")
	}
	if err := readPinned(p, "015abd7f5cc57a2dd94b7590f04ad8084273905ee33ec5cebeae62276a97f862", &v); err != nil || v["a"] != 1 {
		t.Fatalf("pinned read: %v %v", err, v)
	}
}

func TestSignatureKey(t *testing.T) {
	for sig, want := range map[string]string{
		"MEAN-002|general|m-edited||edited": "m-edited",
		"COMP-004|general|m1|r1|":           "m1",
		"COMP-006|general|||":               "",
		"COMP-002|general|||":               "",
		"not-a-signature":                   "",
		"a|b|c|d|e|f":                       "",
	} {
		if got := signatureKey(sig); got != want {
			t.Errorf("signatureKey(%q) = %q, want %q", sig, got, want)
		}
	}
}

// An issue without a fixture key (unexpected items in a container) names the collected items by
// provider ID: no "before" (they match no fixture item), and at most maxIssueItems of them.
func TestAffectedItemsWithoutKey(t *testing.T) {
	col := &provider.Collection{Telemetry: provider.Telemetry{Requests: []provider.RequestRecord{
		{Seq: 3, Method: "GET", Endpoint: "/items?page=2", Status: 200, Page: 2, CaptureRef: "cap2", Headers: map[string]string{"content-type": "application/json"}},
	}}}
	var findings []IssueFinding
	for k := 0; k < maxIssueItems+3; k++ {
		pid := fmt.Sprintf("p%02d", k)
		col.Items = append(col.Items, model.Item{Kind: "chat.message", Container: "general", ProviderID: pid, Marker: "m" + pid, RawRef: "cap2", Fields: map[string]string{}})
		findings = append(findings, IssueFinding{Rule: "COMP-002", Container: "general", ProviderID: pid}, IssueFinding{Rule: "COMP-002", Container: "general", ProviderID: pid})
	}
	findings = append(findings, IssueFinding{Rule: "COMP-002", Container: "general"}) // no provider ID: names nothing
	first := &issuePack{state: IssuePack{State: packVerified}, gt: &provider.GroundTruth{}, col: col}
	items, omitted := affectedItems("COMP-002|general|||", nil, nil, "run_1", first, findings)
	if len(items) != maxIssueItems || omitted != 3 {
		t.Fatalf("%d items, %d omitted", len(items), omitted)
	}
	it := items[0]
	if it.Key != "" || it.Kind != "chat.message" || it.Marker != "mp00" || it.Before != nil || it.After == nil ||
		it.After.Record == nil || it.After.Record.ProviderID != "p00" || it.After.Matches != 1 || it.After.Request == nil || it.After.Request.Page != 2 {
		t.Fatalf("item %+v after %+v", it, it.After)
	}
	// An unverified first pack names nothing.
	items, omitted = affectedItems("COMP-002|general|||", nil, nil, "run_1", &issuePack{state: IssuePack{State: packUnverified}}, findings)
	if len(items) != 0 || omitted != 0 {
		t.Fatalf("unverified: %d items", len(items))
	}
}

func TestDriftIssueDetailChangeLinks(t *testing.T) {
	ts := newTestStore(t)
	issues := decode[DriftIssuesResponse](t, get(t, newServer(t, ts.root, Options{}), "/api/v1/drift/issues?status=all")).Issues
	if len(issues) == 0 {
		t.Fatal("no issues")
	}
	iss := issues[0]
	// Without a watcher: stated, no links.
	d := decode[DriftIssueDetail](t, get(t, newServer(t, ts.root, Options{}), detailURL(iss.Stream, iss.Signature)))
	if d.ChangeLinks.State != ChangeLinksNotConfigured || len(d.ChangeLinks.Links) != 0 {
		t.Fatalf("no watcher: %+v", d.ChangeLinks)
	}

	dir := newWatchDir(t)
	cs, err := watch.LoadChanges(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range []watch.Link{
		{ChangeID: "000000000000000000000002", Stream: iss.Stream, Signature: iss.Signature, Type: watch.LinkCandidate,
			Linker: "A. Analyst", Rationale: "enum change in the same week as the drift", At: "2026-12-02T10:00:00Z", FromSuggestion: true},
		{ChangeID: "000000000000000000000003", Stream: iss.Stream, Signature: "OTHER|x", Type: watch.LinkDocumented,
			Linker: "A. Analyst", Rationale: "not this issue at all, another signature", At: "2026-12-02T11:00:00Z"},
	} {
		if err := watch.RecordLink(dir, l, cs); err != nil {
			t.Fatal(err)
		}
	}
	s := newServer(t, ts.root, Options{WatchDir: dir})
	d = decode[DriftIssueDetail](t, get(t, s, detailURL(iss.Stream, iss.Signature)))
	if d.ChangeLinks.State != ChangeLinksVerified || len(d.ChangeLinks.Links) != 1 {
		t.Fatalf("links: %+v", d.ChangeLinks)
	}
	l := d.ChangeLinks.Links[0]
	if l.Type != watch.LinkCandidate || l.Linker != "A. Analyst" || !l.FromSuggestion || l.Change == nil ||
		l.Change.Seq != 1 || l.Change.Title != "example-spec: 1 change(s)" {
		t.Errorf("link %+v change %+v", l, l.Change)
	}

	// A link log that does not verify: the issue is still served, the links are not.
	b, err := os.ReadFile(watch.LinkLogPath(dir)) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(watch.LinkLogPath(dir), []byte(strings.Replace(string(b), "A. Analyst", "B. Analyst", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	d = decode[DriftIssueDetail](t, get(t, newServer(t, ts.root, Options{WatchDir: dir}), detailURL(iss.Stream, iss.Signature)))
	if d.ChangeLinks.State != ChangeLinksUnverified || len(d.ChangeLinks.Links) != 0 || !strings.Contains(d.ChangeLinks.Detail, "link log") {
		t.Errorf("tampered link log: %+v", d.ChangeLinks)
	}
}
