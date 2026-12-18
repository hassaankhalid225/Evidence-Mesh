package evidence_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/limits"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// prevRunID is the run a run-record test pack's drift preview names as the stream's previous run.
const prevRunID = "run_00000000000000000000000000000001"

// withRunRecord seals the run record's registry reference and a drift preview. With previous,
// the ledger first records a run of the same stream that showed the same signatures, so the
// preview moves them from suspected to confirmed; without, from untracked to suspected.
func withRunRecord(t *testing.T, previous bool) packOption {
	t.Helper()
	h, err := limits.Hash()
	if err != nil {
		t.Fatal(err)
	}
	return func(s *packSetup) {
		s.registry = &evidence.RegistryRef{Version: limits.Version, Hash: h}
		s.drift = func(stream string, pv *evidence.PlanVersion, res *reconcile.Result) (*evidence.DriftRecord, error) {
			l, err := drift.NewLedger(drift.DefaultPolicy)
			if err != nil {
				return nil, err
			}
			if previous {
				o := drift.ObservationFromResult(stream, prevRunID, "2026-12-01T00:00:00Z", strings.Repeat("0", 64), res)
				o.Plan = pv // the same test plan as this run (ADR-0026)
				if _, err := l.Append(o); err != nil {
					return nil, err
				}
			}
			o := drift.ObservationFromResult(stream, "run_preview", "", "", res)
			o.Plan = pv
			return l.Preview(o).Record(stream, drift.DefaultPolicy), nil
		}
	}
}

// editFlagDrift is a provider that stops exposing the edit flag: a conclusive FAIL with findings.
func editFlagDrift() sim.Profile {
	p := sim.DefaultProfile()
	p.ExposeEditFlag = false
	return p
}

// A run sealed under rs-1.7.0 and later records the settle window, counts per container, the registry
// version, page-token hashes and drift transitions, and V22 checks every one of them.
func TestRunRecordIsSealedAndVerified(t *testing.T) {
	for _, previous := range []bool{false, true} {
		b := buildPackAfterSeed(t, editFlagDrift(), nil, nil, fixedSigner(t), withRunRecord(t, previous))
		rep := evidence.Verify(b.dir, b.strict())
		if !rep.OK {
			t.Fatalf("does not verify:\n%s", strings.Join(failed(rep), "\n"))
		}
		m := readManifest(t, b.dir)
		if m.Results.RuleSet != reconcile.RuleSetVersion || m.Results.Verdict != reconcile.Fail {
			t.Fatalf("rule set %s verdict %s", m.Results.RuleSet, m.Results.Verdict)
		}
		if m.Versions.LimitationsRegistry != limits.Version {
			t.Errorf("registry version %q", m.Versions.LimitationsRegistry)
		}
		if m.SeedSettle == nil || m.SeedSettle.Rounds < 1 || m.SeedSettle.Window.WindowMillis != sim.SeedSettle.WindowMillis {
			t.Errorf("seed settle %+v", m.SeedSettle)
		}
		if len(m.CountsByContainer) == 0 {
			t.Error("no counts per container")
		}
		for _, c := range m.CountsByContainer {
			if c.Expected != c.Retrieved || c.Kind == "" {
				t.Errorf("count %+v", c)
			}
		}
		d := m.Drift
		if d == nil || d.Stream != "sim/chat/sim-chat-core/sim-list-all" || len(d.Transitions) == 0 {
			t.Fatalf("drift record %+v", d)
		}
		sigs, _ := evidence.DriftSignatures(&m.Results)
		if len(d.Transitions) != len(sigs) {
			t.Errorf("%d transitions for %d drift signatures", len(d.Transitions), len(sigs))
		}
		for _, tr := range d.Transitions {
			from, to := "", "suspected"
			if previous {
				from, to = "suspected", "confirmed"
			}
			if tr.From != from || tr.To != to {
				t.Errorf("previous run %v: transition %+v", previous, tr)
			}
		}
		if previous != (d.PreviousRun == prevRunID) {
			t.Errorf("previous run %q", d.PreviousRun)
		}
		v21 := checkOf(rep, "V22")
		for _, want := range []string{"registry " + limits.Version, "settle window", "container count", "page-token hash", "drift transition"} {
			if !strings.Contains(v21.Detail, want) {
				t.Errorf("V22 detail %q lacks %q", v21.Detail, want)
			}
		}
		// Every list request after the first page of a container carries a token hash, never the
		// token: no request row holds a 64-hex value that is not a hash field.
		var col provider.Collection
		raw, err := os.ReadFile(filepath.Join(b.dir, evidence.FileCollection))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &col); err != nil {
			t.Fatal(err)
		}
		hashed := 0
		for _, r := range col.Telemetry.Requests {
			if r.PageTokenHash != "" {
				hashed++
			}
			if r.APIVersion == "" {
				t.Errorf("request row %d has no API version", r.Seq)
			}
		}
		if hashed == 0 {
			t.Error("no request row carries a page-token hash (the 50-item chat set pages at 10)")
		}
	}
}

// A pack with no ledger and no registry still records the rest of the run record.
func TestRunRecordWithoutLedger(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	rep := evidence.Verify(b.dir, b.strict())
	if !rep.OK {
		t.Fatalf("does not verify:\n%s", strings.Join(failed(rep), "\n"))
	}
	m := readManifest(t, b.dir)
	if m.Drift != nil || m.Versions.LimitationsRegistry != "" || m.SeedSettle == nil || len(m.CountsByContainer) == 0 {
		t.Errorf("drift %v registry %q settle %v counts %v", m.Drift, m.Versions.LimitationsRegistry, m.SeedSettle, m.CountsByContainer)
	}
	if c := checkOf(rep, "V22"); !c.OK || !strings.Contains(c.Detail, "no drift transitions recorded") {
		t.Errorf("V22 %+v", c)
	}
}

// Every part of the run record that is altered and re-signed fails V22.
func TestResignedRunRecordFailsV22(t *testing.T) {
	b := buildPackAfterSeed(t, editFlagDrift(), nil, nil, fixedSigner(t), withRunRecord(t, true))
	m0 := readManifest(t, b.dir)
	sig0 := m0.Drift.Transitions[0].Signature
	for name, mutate := range map[string]func(m *evidence.Manifest){
		"count changed":            func(m *evidence.Manifest) { m.CountsByContainer[0].Retrieved++ },
		"container dropped":        func(m *evidence.Manifest) { m.CountsByContainer = m.CountsByContainer[1:] },
		"settle rounds changed":    func(m *evidence.Manifest) { m.SeedSettle.Rounds += 3 },
		"settle record dropped":    func(m *evidence.Manifest) { m.SeedSettle = nil },
		"registry version":         func(m *evidence.Manifest) { m.Versions.LimitationsRegistry = "lr-9.9.9" },
		"drift stream":             func(m *evidence.Manifest) { m.Drift.Stream = "sim/chat/other/sim-list-all" },
		"drift policy":             func(m *evidence.Manifest) { m.Drift.Policy.FlakyFlips = 99 },
		"previous run is this run": func(m *evidence.Manifest) { m.Drift.PreviousRun = m.RunID },
		"first run moves tracked":  func(m *evidence.Manifest) { m.Drift.PreviousRun = "" },
		"transitions missing":      func(m *evidence.Manifest) { m.Drift.Transitions = nil },
		"transition repeated": func(m *evidence.Manifest) {
			m.Drift.Transitions = append(m.Drift.Transitions, m.Drift.Transitions[len(m.Drift.Transitions)-1])
		},
		"confirmed signature not in run": func(m *evidence.Manifest) {
			m.Drift.Transitions[0].Signature = sig0 + "-not-in-run"
		},
		"wrong rule": func(m *evidence.Manifest) { m.Drift.Transitions[0].Rule = "COMP-999" },
		"resolved although present": func(m *evidence.Manifest) {
			m.Drift.Transitions[0].To = "resolved"
		},
		"unknown status": func(m *evidence.Manifest) { m.Drift.Transitions[0].To = "fixed" },
		"no change":      func(m *evidence.Manifest) { m.Drift.Transitions[0].To = m.Drift.Transitions[0].From },
	} {
		t.Run(name, func(t *testing.T) {
			dir := copyDir(t, b.dir)
			m := readManifest(t, dir)
			mutate(m)
			resign(t, dir, b, m)
			rep := evidence.Verify(dir, b.strict())
			if c := checkOf(rep, "V22"); rep.OK || c.OK {
				t.Errorf("V22 %+v; failed %v", c, failed(rep))
			}
		})
	}
}

// Under a rule set before rs-1.7.0 the run record does not exist: V22 is not applicable, and V10
// rejects a pack that carries any part of it.
func TestRunRecordUnderOlderRuleSet(t *testing.T) {
	b := sealUnder(t, sealSpec{semantics: "rs-1.1.0", seed: true})
	rep := evidence.Verify(b.dir, b.strict())
	if c := checkOf(rep, "V22"); !rep.OK || !c.OK || !strings.Contains(c.Detail, "not applicable") {
		t.Fatalf("V22 %+v; failed %v", c, failed(rep))
	}
	for name, mutate := range map[string]func(m *evidence.Manifest){
		"counts": func(m *evidence.Manifest) {
			m.CountsByContainer = []evidence.ContainerCount{{Container: "general", Expected: 1, Retrieved: 1}}
		},
		"settle":   func(m *evidence.Manifest) { m.SeedSettle = &provider.SeedSettleRecord{Rounds: 1} },
		"registry": func(m *evidence.Manifest) { m.Versions.LimitationsRegistry = "lr-1.2.0" },
		"drift":    func(m *evidence.Manifest) { m.Drift = &evidence.DriftRecord{Transitions: []evidence.DriftTransition{}} },
		"recipe":   func(m *evidence.Manifest) { m.Recipe.Endpoint = "GET /api/containers/{containerId}/items" },
	} {
		t.Run(name, func(t *testing.T) {
			dir := copyDir(t, b.dir)
			m := readManifest(t, dir)
			mutate(m)
			resign(t, dir, b, m)
			rep := evidence.Verify(dir, b.strict())
			if c := checkOf(rep, "V10"); c.OK || !strings.Contains(c.Detail, "run record is not part of rs-1.1.0") {
				t.Errorf("V10 %+v", c)
			}
		})
	}
}

// ContainerCounts counts, per container in scope, the items the ground truth expects (deleted
// items only when the method shows them and the recipe asks for them) and the items collected.
func TestContainerCounts(t *testing.T) {
	cat := model.Catalogue{
		"k.shown":  {Kind: "k.shown", Observability: model.Observability{DeletedVisible: true}},
		"k.hidden": {Kind: "k.hidden"},
	}
	gt := &provider.GroundTruth{
		ContainerIDs:   map[string]string{"a": "1", "b": "2", "c": "3"},
		ContainerKinds: map[string]string{"a": "folder", "b": "folder", "c": "folder"},
		Cat:            cat,
		Items: []model.Item{
			{Key: "1", Kind: "k.shown", Container: "a"},
			{Key: "2", Kind: "k.shown", Container: "a", Deleted: true},
			{Key: "3", Kind: "k.hidden", Container: "a", Deleted: true},
			{Key: "4", Kind: "k.hidden", Container: "b"},
			{Key: "5", Kind: "k.hidden", Container: "c"},
		},
	}
	col := &provider.Collection{
		Recipe: provider.Recipe{Containers: []string{"a", "b"}, IncludeDeleted: true},
		Items:  []model.Item{{Kind: "k.shown", Container: "a"}, {Kind: "k.shown", Container: "z"}},
	}
	got := evidence.ContainerCounts(gt, col)
	want := []evidence.ContainerCount{
		{Container: "a", Kind: "folder", Expected: 2, Retrieved: 1},
		{Container: "b", Kind: "folder", Expected: 1, Retrieved: 0},
		{Container: "z", Expected: 0, Retrieved: 1},
	}
	if !jsonEqual(t, got, want) {
		t.Errorf("counts %+v, want %+v", got, want)
	}
	col.Recipe.IncludeDeleted = false
	if got := evidence.ContainerCounts(gt, col); got[0].Expected != 1 {
		t.Errorf("without deleted items: %+v", got[0])
	}
	if got := evidence.ContainerCounts(&provider.GroundTruth{}, &provider.Collection{}); got != nil {
		t.Errorf("empty: %+v", got)
	}
}

func jsonEqual(t *testing.T, a, b any) bool {
	t.Helper()
	x, err1 := json.Marshal(a)
	y, err2 := json.Marshal(b)
	if err1 != nil || err2 != nil {
		t.Fatal(err1, err2)
	}
	return string(x) == string(y)
}

// The committed rs-1.7.0 test packs carry the run record: the main pack (no ledger) its registry
// version, settle record and counts per container; the drift-record pack, the second run of its
// stream, a COMP-001 finding moving from suspected to confirmed after the first run.
func TestCommittedRunRecordPacks(t *testing.T) {
	dir, opts := committedPack(t, "rs-1.7.0")
	rep := evidence.Verify(dir, opts)
	m := rep.Manifest
	if !rep.OK || m == nil || m.Versions.LimitationsRegistry != "lr-1.2.0" || m.SeedSettle == nil || len(m.CountsByContainer) != 2 || m.Drift != nil {
		t.Fatalf("main pack: %v %+v", failed(rep), m)
	}
	dir, opts = committedPack(t, "rs-1.7.0", "drift-record")
	rep = evidence.Verify(dir, opts)
	m = rep.Manifest
	if !rep.OK || m == nil || m.Results.Verdict != reconcile.Fail || m.Drift == nil {
		t.Fatalf("drift-record pack: %v", failed(rep))
	}
	d := m.Drift
	if d.PreviousRun == "" || d.LedgerEntries != 1 || len(d.Transitions) != 1 ||
		d.Transitions[0] != (evidence.DriftTransition{Signature: "COMP-001|shared|f-deleted||", Rule: "COMP-001", From: "suspected", To: "confirmed"}) {
		t.Errorf("drift record %+v", d)
	}
	if c := checkOf(rep, "V22"); !c.OK || !strings.Contains(c.Detail, "1 drift transition(s) against 1 ledger entries") {
		t.Errorf("V22 %+v", c)
	}
}

// The drift record's plan change (rs-1.8.0, ADR-0026): V22 accepts a consistent one, and fails one
// that changes nothing, names another plan version, or belongs to a run without an earlier run.
func TestDriftPlanChangeV22(t *testing.T) {
	b := buildPackAfterSeed(t, editFlagDrift(), nil, nil, fixedSigner(t), withRunRecord(t, true))
	m0 := readManifest(t, b.dir)
	if m0.PlanVersion == nil || m0.Drift == nil || m0.Drift.PlanChanged != nil {
		t.Fatalf("plan version %+v drift %+v", m0.PlanVersion, m0.Drift)
	}
	v := m0.PlanVersion.Version
	for name, tc := range map[string]struct {
		change *evidence.DriftPlanChange
		first  bool
		ok     bool
	}{
		"consistent":        {&evidence.DriftPlanChange{From: "0.9.0", To: v}, false, true},
		"same version":      {&evidence.DriftPlanChange{From: v, To: v}, false, false},
		"other plan":        {&evidence.DriftPlanChange{From: v, To: "9.0.0"}, false, false},
		"no earlier run":    {&evidence.DriftPlanChange{From: "0.9.0", To: v}, true, false},
		"from a plan to no": {&evidence.DriftPlanChange{From: v, To: ""}, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := copyDir(t, b.dir)
			m := readManifest(t, dir)
			m.Drift.PlanChanged = tc.change
			if tc.first {
				m.Drift.PreviousRun, m.Drift.LedgerEntries = "", 0
				for i := range m.Drift.Transitions {
					m.Drift.Transitions[i].From = ""
				}
			}
			resign(t, dir, b, m)
			rep := evidence.Verify(dir, b.strict())
			c := checkOf(rep, "V22")
			if rep.OK != tc.ok || c.OK != tc.ok || (!tc.ok && !strings.Contains(c.Detail, "planChanged")) {
				t.Errorf("V22 %+v; failed %v", c, failed(rep))
			}
		})
	}
}

// The seed-then-plan flow seals under rs-1.7.0 (reconcile.SealingRuleSet(false)) with the run
// record, which V22 checks; a plan change in its drift record fails V10, because plan versions
// exist only with a pre-registration.
func TestLegacyOrderKeepsRunRecord(t *testing.T) {
	b := buildPackAfterSeed(t, editFlagDrift(), nil, nil, fixedSigner(t), withLegacyOrder(), withRunRecord(t, true))
	rep := evidence.Verify(b.dir, b.strict())
	m := readManifest(t, b.dir)
	legacy := reconcile.SealingRuleSet(false)
	if !rep.OK || m.Results.RuleSet != legacy.ID || !legacy.RunRecord || m.Drift == nil || m.CountsByContainer == nil {
		t.Fatalf("rule set %s drift %+v; failed %v", m.Results.RuleSet, m.Drift, failed(rep))
	}
	if c := checkOf(rep, "V22"); !c.OK || strings.Contains(c.Detail, "not applicable") {
		t.Fatalf("V22 %+v", c)
	}
	dir := copyDir(t, b.dir)
	m.Drift.PlanChanged = &evidence.DriftPlanChange{From: "1.0.0", To: ""}
	resign(t, dir, b, m)
	rep = evidence.Verify(dir, b.strict())
	if c := checkOf(rep, "V10"); rep.OK || c.OK || !strings.Contains(c.Detail, "manifest.drift.planChanged is present") {
		t.Errorf("V10 %+v", c)
	}
}
