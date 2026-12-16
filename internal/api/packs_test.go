package api

import (
	"bytes"
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/bundle/bundletest"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/limits"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/report"
)

func previewURL(from, to time.Time, streams ...string) string {
	u := "/api/v1/packs/preview?from=" + url.QueryEscape(from.UTC().Format(time.RFC3339)) + "&to=" + url.QueryEscape(to.UTC().Format(time.RFC3339))
	if len(streams) > 0 {
		u += "&streams=" + url.QueryEscape(strings.Join(streams, ","))
	}
	return u
}

// The preview lists exactly what `emctl bundle` (bundle.Build) writes into the pack's signed index
// for the same ledger, period and streams: the same runs in the same order, gaps, drift events,
// open issues at the period end, per-stream counts and covered streams.
func TestPackPreviewMatchesBundle(t *testing.T) {
	ts := newTestStore(t)
	ts.env.Gap(t, bundletest.T0.Add(5*time.Hour), drift.Gap{From: "2026-12-01T13:00:00Z", To: "2026-12-01T13:00:00Z", Slots: 1, Reason: drift.GapSkipped})
	s := newServer(t, ts.root, Options{})
	chat := decode[StreamsResponse](t, get(t, s, "/api/v1/streams")).Streams[0].Stream
	cases := []struct {
		name     string
		from, to time.Time
		streams  []string
	}{
		{"whole day", bundletest.T0.Add(-9 * time.Hour), bundletest.T0.Add(15 * time.Hour), nil},
		{"one stream", bundletest.T0.Add(-9 * time.Hour), bundletest.T0.Add(15 * time.Hour), []string{chat}},
		{"narrowed period", bundletest.T0.Add(90 * time.Minute), bundletest.T0.Add(150 * time.Minute), nil},
		{"after the chat runs", bundletest.T0.Add(210 * time.Minute), bundletest.T0.Add(6 * time.Hour), nil},
	}
	for _, c := range cases {
		pv := decode[PackPreview](t, get(t, s, previewURL(c.from, c.to, c.streams...)))
		idx, err := bundle.Build(context.Background(), bundle.BuildInput{Store: ts.env.Store, From: c.from, To: c.to, Streams: c.streams,
			OutDir: filepath.Join(t.TempDir(), "period"), Signer: ts.env.Signer, TSA: ts.env.TSA, Now: c.to.Add(time.Minute)})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if pv.Period.From != idx.PeriodFrom || pv.Period.To != idx.PeriodTo || !pv.Period.EndInclusive {
			t.Errorf("%s: period %+v, index %s → %s", c.name, pv.Period, idx.PeriodFrom, idx.PeriodTo)
		}
		if strings.Join(pv.Selection.Streams, "|") != strings.Join(idx.Streams, "|") || pv.Selection.StreamsRequested != (c.streams != nil) {
			t.Errorf("%s: streams %+v, index %v", c.name, pv.Selection, idx.Streams)
		}
		if len(pv.Runs) != len(idx.Runs) {
			t.Fatalf("%s: %d runs, index has %d", c.name, len(pv.Runs), len(idx.Runs))
		}
		for i, r := range idx.Runs {
			got := pv.Runs[i]
			if got.RunID != r.RunID || got.Stream != r.Stream || got.At != r.At || got.Verdict != string(r.Verdict) || got.ManifestSHA256 != r.ManifestSHA256 {
				t.Errorf("%s: run %d = %+v, index %+v", c.name, i, got, r)
			}
		}
		if len(pv.Gaps) != len(idx.Gaps) {
			t.Errorf("%s: %d gaps, index has %d", c.name, len(pv.Gaps), len(idx.Gaps))
		}
		for i, g := range idx.Gaps {
			if i < len(pv.Gaps) && (pv.Gaps[i].Stream != g.Stream || pv.Gaps[i].RecordedAt != g.RecordedAt || pv.Gaps[i].From != g.From || pv.Gaps[i].Slots != g.Slots) {
				t.Errorf("%s: gap %d = %+v, index %+v", c.name, i, pv.Gaps[i], g)
			}
		}
		if len(pv.DriftEvents) != len(idx.DriftEvents) {
			t.Errorf("%s: %d drift events, index has %d", c.name, len(pv.DriftEvents), len(idx.DriftEvents))
		}
		for i, e := range idx.DriftEvents {
			if i < len(pv.DriftEvents) {
				g := pv.DriftEvents[i]
				if g.RunID != e.RunID || g.Signature != e.Signature || g.From != string(e.From) || g.To != string(e.To) || g.At != e.At {
					t.Errorf("%s: event %d = %+v, index %+v", c.name, i, g, e)
				}
			}
		}
		if len(pv.OpenIssues) != len(idx.OpenIssues) {
			t.Errorf("%s: %d open issues, index has %d", c.name, len(pv.OpenIssues), len(idx.OpenIssues))
		}
		for i, o := range idx.OpenIssues {
			if i < len(pv.OpenIssues) && (pv.OpenIssues[i].Signature != o.Signature || pv.OpenIssues[i].Status != string(o.Status)) {
				t.Errorf("%s: open issue %d = %+v, index %+v", c.name, i, pv.OpenIssues[i], o)
			}
		}
		if len(pv.Summary) != len(idx.Summary) {
			t.Fatalf("%s: summary %+v, index %+v", c.name, pv.Summary, idx.Summary)
		}
		for i, ss := range idx.Summary {
			g := pv.Summary[i]
			if g.Stream != ss.Stream || g.Runs != ss.Runs || g.Pass != ss.Pass || g.Warn != ss.Warn || g.Fail != ss.Fail ||
				g.Inconclusive != ss.Inconclusive || g.GapSlots != ss.GapSlots || deref(g.FirstRun) != ss.FirstRun || deref(g.LastRun) != ss.LastRun {
				t.Errorf("%s: summary %d = %+v, index %+v", c.name, i, g, ss)
			}
		}
		if len(pv.Blockers) != 0 {
			t.Errorf("%s: blockers %v for a selection emctl bundle builds", c.name, pv.Blockers)
		}
	}
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// What the preview says beside the run list: the statements, the counts that cannot be excluded,
// the streams left out, plan versions, configuration fingerprints, the limitations registry and
// the commands.
func TestPackPreviewContents(t *testing.T) {
	ts := newTestStore(t)
	s := newServer(t, ts.root, Options{})
	from, to := bundletest.T0.Add(-9*time.Hour), bundletest.T0.Add(15*time.Hour)
	streams := decode[StreamsResponse](t, get(t, s, "/api/v1/streams")).Streams
	chat, mail := streams[0].Stream, streams[1].Stream
	pv := decode[PackPreview](t, get(t, s, previewURL(from, to)))
	c := pv.Completeness
	if c.RunsCanBeExcluded || c.Statement != PackCompletenessStatement || c.Narrowing != PackNarrowingStatement ||
		c.Runs != 5 || c.Pass+c.Warn+c.Fail+c.Inconclusive != 5 || c.Fail+c.Warn != 2 {
		t.Fatalf("completeness %+v", c)
	}
	if !strings.Contains(c.Statement, "cannot be excluded") || !strings.Contains(c.Narrowing, "recorded") {
		t.Errorf("statements: %q / %q", c.Statement, c.Narrowing)
	}
	if pv.Selection.StreamsRequested || len(pv.Selection.LeftOut) != 0 || len(pv.Selection.Streams) != 2 {
		t.Errorf("selection %+v", pv.Selection)
	}
	h, err := limits.Hash()
	if err != nil || pv.Limitations != (LimitationsRegistry{Version: limits.Version, Hash: h}) {
		t.Errorf("limitations %+v (%v)", pv.Limitations, err)
	}
	if pv.Wording != bundle.Wording {
		t.Errorf("wording %q", pv.Wording)
	}
	// Plan versions and configuration fingerprints, from manifests that match the ledger.
	nPlanRuns, nConfigRuns := 0, 0
	for _, p := range pv.PlanVersions {
		nPlanRuns += len(p.Runs)
		if p.RuleSet == "" || p.Fixture.Name == "" || p.Recipe == "" || len(p.Streams) != 1 {
			t.Errorf("plan version %+v", p)
		}
	}
	for _, cf := range pv.Configurations {
		nConfigRuns += len(cf.Runs)
		if !cf.Recorded || len(cf.SHA256) != 64 || len(cf.Components) == 0 {
			t.Errorf("configuration %+v", cf)
		}
	}
	if len(pv.PlanVersions) != 2 || nPlanRuns != 5 || nConfigRuns != 5 {
		t.Errorf("plan versions %+v, configurations %+v", pv.PlanVersions, pv.Configurations)
	}
	for _, r := range pv.Runs {
		if r.Plan == nil || r.ConfigurationFingerprint == nil || !r.Pack.Present || !r.Pack.MatchesLedger || r.Flaky {
			t.Errorf("run %+v", r)
		}
	}
	// The run whose manifest the plan came from is pinned by the ledger hash.
	mb, err := os.ReadFile(filepath.Join(ts.root, "runs", ts.chat[1], evidence.FileManifest))
	if err != nil || !bytes.Contains(mb, []byte(pv.Runs[1].Plan.PlanPayloadSHA256)) {
		t.Errorf("plan payload hash %q not in the manifest (%v)", pv.Runs[1].Plan.PlanPayloadSHA256, err)
	}
	wantBundle := `emctl bundle --store "$EM_STORE" --out "$EM_PACK_DIR" --from 2026-12-01T00:00:00Z --to 2026-12-02T00:00:00Z`
	if pv.Commands.Bundle != wantBundle || pv.Commands.Verify != `emverify --key "$EM_PUBLISHER_KEY" --tsa-root "$EM_TSA_ROOT" "$EM_PACK_DIR"` ||
		len(pv.Commands.Variables) != 4 || pv.Commands.Note == "" {
		t.Errorf("commands %+v", pv.Commands)
	}
	// Narrowed to one stream: the other is listed as left out, and the command names the stream.
	one := decode[PackPreview](t, get(t, s, previewURL(from, to, mail)))
	if !one.Selection.StreamsRequested || len(one.Selection.Streams) != 1 || len(one.Selection.LeftOut) != 1 || one.Selection.LeftOut[0] != chat ||
		len(one.Runs) != 1 || one.Commands.Bundle != wantBundle+" --streams "+mail {
		t.Errorf("narrowed: %+v %+v", one.Selection, one.Commands)
	}
	// Offsets are normalised to UTC, as the pack's index records them.
	off := decode[PackPreview](t, get(t, s, "/api/v1/packs/preview?from=2026-12-01T05:00:00%2B05:00&to=2026-12-02T00:00:00Z"))
	if off.Period.From != "2026-12-01T00:00:00Z" || len(off.Runs) != 5 {
		t.Errorf("offset period %+v, %d runs", off.Period, len(off.Runs))
	}
	// A period with no run: emctl bundle refuses it, and the preview says so.
	none := decode[PackPreview](t, get(t, s, previewURL(from.Add(-48*time.Hour), from.Add(-24*time.Hour))))
	if len(none.Runs) != 0 || len(none.Blockers) != 1 || !strings.Contains(none.Blockers[0], "no runs") || len(none.Summary) != 0 {
		t.Errorf("empty period: %+v", none)
	}
	// Deterministic: the same ledger gives the same bytes and tag.
	a, b := get(t, s, previewURL(from, to)), get(t, newServer(t, ts.root, Options{}), previewURL(from, to))
	if !bytes.Equal(a.Body.Bytes(), b.Body.Bytes()) || a.Header().Get(headerETag) == "" || a.Header().Get(headerETag) != b.Header().Get(headerETag) {
		t.Error("preview is not deterministic")
	}
}

// FR-EVD-07: no run can be taken out. Any attempt is a 400 that says why, and the run stays in.
func TestPackPreviewRefusesExclusion(t *testing.T) {
	ts := newTestStore(t)
	s := newServer(t, ts.root, Options{})
	from, to := bundletest.T0.Add(-time.Hour), bundletest.T0.Add(5*time.Hour)
	base := previewURL(from, to)
	pv := decode[PackPreview](t, get(t, s, base))
	var failing string
	for _, r := range pv.Runs {
		if r.Verdict == "FAIL" || r.Verdict == "WARN" {
			failing = r.RunID
			break
		}
	}
	if failing == "" {
		t.Fatal("no failing run in the test store")
	}
	for _, q := range []string{"exclude=" + failing, "exclude=" + failing + "&exclude=" + ts.chat[2], "runs=" + ts.chat[0],
		"without=" + failing, "skip=" + failing, "verdict=PASS", "omit=" + failing} {
		p := problem(t, get(t, s, base+"&"+q), http.StatusBadRequest, ProblemBadRequest)
		if !strings.Contains(p.Detail, "no parameter that excludes a run") || !strings.Contains(p.Detail, "FR-EVD-07") {
			t.Errorf("%s: detail %q", q, p.Detail)
		}
	}
	for name, target := range map[string]string{
		"no period":          "/api/v1/packs/preview",
		"no to":              "/api/v1/packs/preview?from=2026-12-01T00:00:00Z",
		"date only":          "/api/v1/packs/preview?from=2026-12-01&to=2026-12-02",
		"fraction":           "/api/v1/packs/preview?from=2026-12-01T00:00:00.1Z&to=2026-12-02T00:00:00Z",
		"end before start":   "/api/v1/packs/preview?from=2026-12-02T00:00:00Z&to=2026-12-01T00:00:00Z",
		"empty period":       "/api/v1/packs/preview?from=2026-12-01T00:00:00Z&to=2026-12-01T00:00:00Z",
		"unknown stream":     base + "&streams=nope",
		"stream after end":   previewURL(from.Add(-48*time.Hour), from.Add(-24*time.Hour), pv.Runs[0].Stream),
		"duplicate stream":   base + "&streams=" + url.QueryEscape(pv.Runs[0].Stream+","+pv.Runs[0].Stream),
		"empty stream name":  base + "&streams=" + url.QueryEscape(pv.Runs[0].Stream+","),
		"repeated parameter": base + "&from=2026-12-01T00:00:00Z",
	} {
		t.Run(name, func(t *testing.T) { problem(t, get(t, s, target), http.StatusBadRequest, ProblemBadRequest) })
	}
	// Still every run, unchanged.
	if again := decode[PackPreview](t, get(t, s, base)); len(again.Runs) != len(pv.Runs) {
		t.Errorf("runs changed: %d, then %d", len(pv.Runs), len(again.Runs))
	}
}

// Flaky runs are marked, and like failing ones they are in the pack.
func TestPackPreviewMarksFlakyRuns(t *testing.T) {
	ts := newTestStore(t)
	// The chat stream's signature is tracked from its first appearance: present, present, absent,
	// then present, absent is three flips, the default policy's threshold for flaky.
	ts.env.Set = bundletest.LoadSet(t, "sim-chat-core")
	ts.env.Run(t, bundletest.T0.Add(5*time.Hour), sim.NamedProfiles()["edit-flag-removed"])
	ts.env.Run(t, bundletest.T0.Add(6*time.Hour), sim.DefaultProfile())
	flaky := ts.env.Runs[len(ts.env.Runs)-1]
	s := newServer(t, ts.root, Options{})
	pv := decode[PackPreview](t, get(t, s, previewURL(bundletest.T0.Add(-time.Hour), bundletest.T0.Add(7*time.Hour))))
	var marked []string
	for _, r := range pv.Runs {
		if r.Flaky {
			marked = append(marked, r.RunID)
		}
	}
	if len(marked) != 1 || marked[0] != flaky || pv.Completeness.Flaky != 1 {
		t.Fatalf("flaky runs %v (want %s), completeness %+v", marked, flaky, pv.Completeness)
	}
	var open bool
	for _, i := range pv.OpenIssues {
		open = open || i.Status == string(drift.Flaky)
	}
	if !open {
		t.Errorf("no flaky issue open at the period end: %+v", pv.OpenIssues)
	}
}

// A run whose pack is missing or does not match the ledger is still listed (it is in the ledger),
// with a blocker that says what emctl bundle or emverify would do; its plan is not read.
func TestPackPreviewBlockers(t *testing.T) {
	ts := newTestStore(t)
	root := copyStore(t, ts.root)
	if err := os.RemoveAll(filepath.Join(root, "runs", ts.chat[0])); err != nil {
		t.Fatal(err)
	}
	flipByte(t, filepath.Join(root, "runs", ts.chat[1], evidence.FileManifest), `"runId"`)
	s := newServer(t, root, Options{})
	pv := decode[PackPreview](t, get(t, s, previewURL(bundletest.T0.Add(-time.Hour), bundletest.T0.Add(5*time.Hour))))
	if len(pv.Runs) != 5 || pv.Runs[0].Pack.Present || pv.Runs[0].Plan != nil || !pv.Runs[1].Pack.Present || pv.Runs[1].Pack.MatchesLedger || pv.Runs[1].Plan != nil {
		t.Fatalf("runs %+v", pv.Runs[:2])
	}
	if len(pv.Blockers) != 2 || !strings.Contains(pv.Blockers[0], ts.chat[0]) || !strings.Contains(pv.Blockers[1], "P08") {
		t.Errorf("blockers %v", pv.Blockers)
	}
	// A ledger that does not verify serves nothing.
	flipByte(t, filepath.Join(root, "ledger.jsonl"), `"verdict":"P`)
	problem(t, get(t, s, previewURL(bundletest.T0.Add(-time.Hour), bundletest.T0.Add(5*time.Hour))), http.StatusServiceUnavailable, ProblemLedgerUnverified)
}

func TestShellArg(t *testing.T) {
	for in, want := range map[string]string{
		"sim/chat/sim-chat-core/sim-list-all": "sim/chat/sim-chat-core/sim-list-all",
		"2026-12-01T00:00:00Z":                "2026-12-01T00:00:00Z",
		"a b":                                 "'a b'",
		"it's":                                `'it'\''s'`,
		"$(rm)":                               "'$(rm)'",
		"":                                    "''",
	} {
		if got := shellArg(in); got != want {
			t.Errorf("shellArg(%q) = %q, want %q", in, got, want)
		}
	}
}

// The preview's fixed texts follow the wording rules (PRD FR-EVD-12).
func TestPackPreviewWording(t *testing.T) {
	texts := []string{PackCompletenessStatement, PackNarrowingStatement, PackCommandsNote, noExclusion, bundle.Wording}
	for _, v := range packVariables {
		texts = append(texts, v.Meaning)
	}
	for _, s := range texts {
		if v := report.LintText(s); len(v) != 0 {
			t.Errorf("wording: %+v", v)
		}
	}
}
