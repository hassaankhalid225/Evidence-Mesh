package drift

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// Plan versions in the drift ledger (ADR-0026): a plan change is recorded in the stream, flagged on
// every transition it causes, never compared silently, and its supersedes chain is checked on
// every append and replay.

const planStream = "sim/chat/sim-chat-core/list"

func planDef(fixtureVersion string, limitation bool) evidence.PlanDefinition {
	d := evidence.PlanDefinition{
		Subject: evidence.PlanSubject{Provider: "sim", EvidenceType: "chat", Fixture: evidence.FixtureRef{Name: "sim-chat-core", Version: fixtureVersion},
			Recipe: provider.Recipe{Name: "list"}},
		Judgement: evidence.PlanJudgement{RuleSet: "rs-1.8.0"},
	}
	if limitation {
		d.Judgement.Acceptance = []string{"covered"}
	}
	return d
}

func planVersions(t *testing.T) (v1, v11, v2 evidence.PlanVersion) {
	t.Helper()
	var err error
	if v1, err = evidence.NextPlanVersion(nil, planDef("1.0.0", false)); err != nil {
		t.Fatal(err)
	}
	if v11, err = evidence.NextPlanVersion(&v1, planDef("1.0.0", true)); err != nil {
		t.Fatal(err)
	}
	if v2, err = evidence.NextPlanVersion(&v11, planDef("2.0.0", true)); err != nil {
		t.Fatal(err)
	}
	return v1, v11, v2
}

func withPlan(o Observation, v evidence.PlanVersion) Observation {
	o.Plan = &v
	return o
}

// A signature confirmed under plan 1.0.0 is not carried over as confirmed into plan 1.1.0: seen
// again in the first run of the new plan it goes back to suspected (flagged with the change) and
// must be confirmed again under the new plan; one not seen resolves, also flagged.
func TestPlanChangeIsFlaggedNotSilentlyCompared(t *testing.T) {
	v1, v11, _ := planVersions(t)
	l, _ := NewLedger(DefaultPolicy)
	for n, o := range []Observation{withPlan(obs(1, a, b), v1), withPlan(obs(2, a, b), v1)} {
		e, err := l.Append(o)
		if err != nil {
			t.Fatal(err)
		}
		if n == 1 && transitions(e.Events) != b+":suspected>confirmed,"+a+":suspected>confirmed" {
			t.Fatalf("run 2: %s", transitions(e.Events))
		}
	}
	e, err := l.Append(withPlan(obs(3, a), v11))
	if err != nil {
		t.Fatal(err)
	}
	if got := transitions(e.Events); got != b+":confirmed>resolved,"+a+":confirmed>suspected" {
		t.Fatalf("plan change run: %s", got)
	}
	for _, ev := range e.Events {
		if ev.PlanChanged == nil || ev.PlanChanged.From != "1.0.0" || ev.PlanChanged.To != "1.1.0" || ev.PlanChanged.Supersedes != v1.DefinitionSHA256 {
			t.Errorf("event %s not flagged with the plan change: %+v", ev.Signature, ev.PlanChanged)
		}
	}
	// The next run of the same plan confirms again, without a flag.
	e, err = l.Append(withPlan(obs(4, a), v11))
	if err != nil {
		t.Fatal(err)
	}
	if got := transitions(e.Events); got != a+":suspected>confirmed" || e.Events[0].PlanChanged != nil {
		t.Fatalf("run 4: %s %+v", got, e.Events)
	}
	// A run whose plan was not pre-registered (an older rule set) is also a plan change.
	e, err = l.Append(obs(5, a))
	if err != nil {
		t.Fatal(err)
	}
	if len(e.Events) != 1 || e.Events[0].PlanChanged == nil || e.Events[0].PlanChanged.To != "" {
		t.Fatalf("run without a plan version: %+v", e.Events)
	}
	if p := l.LatestPlan(planStream); p == nil || *p != v11 {
		t.Errorf("latest plan %+v", p)
	}
}

// Ledgers without plan versions replay exactly as before: no event carries a plan change.
func TestNoPlanVersionsNoFlags(t *testing.T) {
	l, _ := NewLedger(DefaultPolicy)
	for i, sigs := range [][]string{{a}, {a}, {}, {a}} {
		e, err := l.Append(obs(i+1, sigs...))
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range e.Events {
			if ev.PlanChanged != nil {
				t.Fatalf("run %d: %+v", i+1, ev)
			}
		}
	}
}

// The supersedes chain is checked when a run is appended and when the ledger is replayed: a run
// whose plan supersedes another definition, skips a version or relabels a known definition is
// refused, and so is a ledger whose last entry's chain was edited and re-hashed.
func TestTamperedSupersedesChainRejected(t *testing.T) {
	v1, v11, v2 := planVersions(t)
	l, _ := NewLedger(DefaultPolicy)
	if _, err := l.Append(withPlan(obs(1), v1)); err != nil {
		t.Fatal(err)
	}
	bad := v11
	bad.Supersedes = v2.DefinitionSHA256
	skipped := v2 // 2.0.0 does not supersede 1.0.0
	for name, o := range map[string]Observation{
		"supersedes another definition": withPlan(obs(2), bad),
		"skips a version":               withPlan(obs(2), skipped),
		"names another stream":          withPlan(func() Observation { o := obs(2); o.Stream = "sim/chat/other/list"; return o }(), v11),
	} {
		if _, err := l.Append(o); err == nil {
			t.Errorf("%s: appended", name)
		}
	}
	if _, err := l.Append(withPlan(obs(2), v11)); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := l.WriteJSONL(&buf); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadJSONL(bytes.NewReader(buf.Bytes())); err != nil {
		t.Fatalf("honest ledger: %v", err)
	}
	// Edit the last entry's supersedes link and recompute its hash (the key holder could).
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	var e Entry
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &e); err != nil {
		t.Fatal(err)
	}
	e.Observation.Plan.Supersedes = v2.DefinitionSHA256
	if e.Hash, _ = e.computeHash(); e.Hash == "" {
		t.Fatal("hash")
	}
	b, err := canon.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	lines[len(lines)-1] = string(b)
	_, err = ReadJSONL(strings.NewReader(strings.Join(lines, "\n") + "\n"))
	if err == nil || !strings.Contains(err.Error(), "supersedes chain is broken") {
		t.Fatalf("tampered chain replayed: %v", err)
	}
}

// A gap carries no plan.
func TestGapCarriesNoPlan(t *testing.T) {
	v1, _, _ := planVersions(t)
	g := GapObservation(planStream, "2026-12-01T05:00:00Z", Gap{From: "2026-12-01T05:00:00Z", To: "2026-12-01T05:00:00Z", Slots: 1, Reason: GapMissed})
	g.Plan = &v1
	l, _ := NewLedger(DefaultPolicy)
	if _, err := l.Append(g); err == nil {
		t.Fatal("a gap with a plan version was appended")
	}
}
