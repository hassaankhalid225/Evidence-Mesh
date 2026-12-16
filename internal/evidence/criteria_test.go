package evidence_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/campaign"
	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
	"github.com/hassaankhalid225/evidence-mesh/internal/wording"
)

func readPlan(t *testing.T, dir string) *evidence.Plan {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, evidence.FilePlan))
	if err != nil {
		t.Fatal(err)
	}
	var p evidence.Plan
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	return &p
}

func criterionStatus(a *evidence.CriteriaAssessment, id string) evidence.CriterionResult {
	for _, c := range a.Criteria {
		if c.ID == id {
			return c
		}
	}
	return evidence.CriterionResult{}
}

// A clean run: every criterion is pre-registered in the signed plan and met; the populations are
// the numbers the reconciliation then compares; V20 recomputes the assessment.
func TestCriteriaAllMetOnCleanRun(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	plan := readPlan(t, b.dir)
	m := readManifest(t, b.dir)
	ac, a := plan.AssertionCriteria, m.CriteriaAssessment
	if ac == nil || a == nil {
		t.Fatalf("plan criteria %v, manifest assessment %v", ac != nil, a != nil)
	}
	if a.Outcome != evidence.OutcomeAllMet || a.Met != len(ac.Criteria) || a.NotMet != 0 || a.Unassigned != 0 {
		t.Fatalf("assessment %+v", a)
	}
	if b.out.Result.Verdict != reconcile.Pass || m.Results.Verdict != reconcile.Pass {
		t.Fatalf("verdict %s", m.Results.Verdict)
	}
	st := m.Results.Stats
	fields := 0
	ids := map[string]evidence.Criterion{}
	for _, c := range ac.Criteria {
		ids[c.ID] = c
		if c.Field != "" {
			fields += *c.Population
		}
		if !c.PurposeBuilt || c.MaxFindings != 0 || c.Text == "" || c.Source == "" {
			t.Errorf("criterion %s: %+v", c.ID, c)
		}
	}
	if got := *ids["AC-COMP-001"].Population; got != st.ExpectedItems {
		t.Errorf("AC-COMP-001 population %d, results expected items %d", got, st.ExpectedItems)
	}
	if got := *ids["AC-COMP-004"].Population; got != st.ExpectedChildren {
		t.Errorf("AC-COMP-004 population %d, results expected children %d", got, st.ExpectedChildren)
	}
	if fields != st.FieldsCompared {
		t.Errorf("field criteria cover %d values, results compared %d", fields, st.FieldsCompared)
	}
	if _, ok := ids["AC-XPORT-001"]; ok {
		t.Error("transport has a criterion")
	}
	if _, ok := ids["AC-STRUCT-001"]; ok {
		t.Error("STRUCT-001 has a criterion although no baseline is pre-registered")
	}
	if ac.Note != evidence.PurposeBuiltNote || !strings.Contains(ac.Note, "FSR-G-218 §7.3.3") {
		t.Errorf("note %q", ac.Note)
	}
	rep := evidence.Verify(b.dir, b.strict())
	if c := checkOf(rep, "V20"); !rep.OK || !c.OK || !strings.Contains(c.Detail, "all-met") {
		t.Fatalf("V20 %+v; failed %v", c, failed(rep))
	}
}

// With a pre-registered schema baseline, STRUCT-001 becomes an assertion.
func TestCriteriaIncludeStructureWithBaseline(t *testing.T) {
	first := buildPack(t, sim.DefaultProfile(), nil)
	b := buildPack(t, sim.DefaultProfile(), first.out.Schema)
	found := false
	for _, c := range readPlan(t, b.dir).AssertionCriteria.Criteria {
		found = found || c.ID == "AC-STRUCT-001"
	}
	if !found {
		t.Error("no AC-STRUCT-001 with a baseline")
	}
	if rep := evidence.Verify(b.dir, b.strict()); !rep.OK {
		t.Fatal(failed(rep))
	}
}

// Provider drift: the criteria of the drifting assertion are not met, the others are met, and
// the verdict is the one the rule set gives (FAIL), unchanged by the assessment.
func TestCriteriaNotMetOnDrift(t *testing.T) {
	p := sim.DefaultProfile()
	p.ExposeEditFlag = false
	b := buildPack(t, p, nil)
	m := readManifest(t, b.dir)
	a := m.CriteriaAssessment
	if m.Results.Verdict != reconcile.Fail || a.Outcome != evidence.OutcomeNotAllMet {
		t.Fatalf("verdict %s, outcome %s", m.Results.Verdict, a.Outcome)
	}
	c := criterionStatus(a, "AC-MEAN-002")
	if c.Status != evidence.CriterionNotMet || c.Findings != m.Results.Stats.FindingsByRule["MEAN-002"] || c.Findings == 0 {
		t.Errorf("AC-MEAN-002 %+v, MEAN-002 findings %d", c, m.Results.Stats.FindingsByRule["MEAN-002"])
	}
	if a.NotMet != 1 || a.Met != len(a.Criteria)-1 {
		t.Errorf("met %d, not met %d of %d", a.Met, a.NotMet, len(a.Criteria))
	}
	// The assessment is outside the results: the result hash is that of the results alone.
	if h, _ := evidence.ResultHash(&m.Results); h != m.ResultHash || a.ResultHash != m.ResultHash {
		t.Errorf("result hash %s, assessed %s, recorded %s", h, a.ResultHash, m.ResultHash)
	}
	if rep := evidence.Verify(b.dir, b.strict()); !rep.OK || !checkOf(rep, "V20").OK {
		t.Fatal(failed(rep))
	}
}

// SEED_INCOMPLETE: the ground truth is not proven intact, so no criterion is assessed.
func TestCriteriaNotAssessedWhenSeedIncomplete(t *testing.T) {
	b := lostPack(t)
	a := readManifest(t, b.dir).CriteriaAssessment
	if a.Outcome != evidence.OutcomeNotAssessed || a.NotAssessed != len(a.Criteria) || a.Met+a.NotMet != 0 {
		t.Fatalf("assessment %+v", a)
	}
	for _, c := range a.Criteria {
		if c.Status != evidence.CriterionNotAssessed {
			t.Errorf("%s: %s", c.ID, c.Status)
		}
	}
	if rep := evidence.Verify(b.dir, b.strict()); !rep.OK {
		t.Fatal(failed(rep))
	}
}

// The committed packs sealed before per-assertion criteria (rule sets up to rs-1.3.0) keep
// verifying; V20 says explicitly that it does not apply to them. Packs of later rule sets were
// sealed with criteria, and V20 assesses them.
func TestCriteriaNotApplicableToOlderPacks(t *testing.T) {
	for _, rs := range reconcile.ReleasedRuleSets() {
		dir, opts := committedPack(t, rs.ID)
		rep := evidence.Verify(dir, opts)
		c := checkOf(rep, "V20")
		if before := !rs.ListingCaps; !rep.OK || !c.OK || strings.HasPrefix(c.Detail, "not applicable") != before {
			t.Errorf("%s: V20 %+v; failed %v", rs.ID, c, failed(rep))
		}
	}
}

// Someone holding the signing key changes the assessment (or removes it) and re-signs a
// consistent manifest. The results and their hash are untouched, so only V20 can catch it.
func TestResignedAlteredAssessmentIsCaught(t *testing.T) {
	p := sim.DefaultProfile()
	p.ExposeEditFlag = false
	b := buildPack(t, p, nil)
	cases := map[string]func(*evidence.CriteriaAssessment) *evidence.CriteriaAssessment{
		"not-met shown as met": func(a *evidence.CriteriaAssessment) *evidence.CriteriaAssessment {
			for i := range a.Criteria {
				if a.Criteria[i].Status == evidence.CriterionNotMet {
					a.Criteria[i].Status, a.Criteria[i].Findings = evidence.CriterionMet, 0
				}
			}
			a.Outcome, a.Met, a.NotMet = evidence.OutcomeAllMet, a.Met+a.NotMet, 0
			return a
		},
		"criterion dropped": func(a *evidence.CriteriaAssessment) *evidence.CriteriaAssessment {
			a.Criteria = a.Criteria[1:]
			a.Met--
			return a
		},
		"other criteria hash": func(a *evidence.CriteriaAssessment) *evidence.CriteriaAssessment {
			a.CriteriaSHA256 = strings.Repeat("0", 64)
			return a
		},
		"assessment removed": func(*evidence.CriteriaAssessment) *evidence.CriteriaAssessment { return nil },
	}
	for name, alter := range cases {
		t.Run(name, func(t *testing.T) {
			dir := copyDir(t, b.dir)
			m := readManifest(t, dir)
			m.CriteriaAssessment = alter(m.CriteriaAssessment)
			resign(t, dir, b, m)
			rep := evidence.Verify(dir, b.strict())
			if rep.OK {
				t.Fatal("altered assessment accepted")
			}
			if f := failed(rep); len(f) != 1 || !strings.HasPrefix(f[0], "V20") {
				t.Errorf("want exactly V20 to fail, got %v", f)
			}
		})
	}
}

// An assessment without pre-registered criteria (a plan re-signed without them is caught by V07
// and V08; here the plan is untouched and the manifest gains an assessment) fails V20.
func TestAssessmentWithoutCriteriaIsCaught(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	dir := copyDir(t, b.dir)
	plan := readPlan(t, dir)
	plan.AssertionCriteria = nil
	w := &evidence.Writer{Dir: dir, Signer: b.signer, TSA: b.tsa}
	if _, err := w.CommitPlan(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	rep := evidence.Verify(dir, b.strict())
	if c := checkOf(rep, "V20"); rep.OK || c.OK {
		t.Fatalf("V20 %+v", c)
	}
}

// Determinism: the same ground truth and recipe give byte-identical criteria, whatever the map
// iteration order, and two identical runs give byte-identical assessments.
func TestCriteriaDeterministic(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	var gt provider.GroundTruth
	raw, _ := os.ReadFile(filepath.Join(b.dir, evidence.FileGroundTruth))
	if err := json.Unmarshal(raw, &gt); err != nil {
		t.Fatal(err)
	}
	plan := readPlan(t, b.dir)
	want, _ := canon.Marshal(plan.AssertionCriteria)
	for i := 0; i < 20; i++ {
		ac, err := evidence.DeriveCriteria(&gt, plan.Recipe, reconcile.CurrentRuleSet(), evidence.CriteriaOptions{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := canon.Marshal(ac); string(got) != string(want) {
			t.Fatalf("derivation %d differs", i)
		}
	}
	b2 := buildPack(t, sim.DefaultProfile(), nil)
	a1, _ := canon.Marshal(readManifest(t, b.dir).CriteriaAssessment)
	a2, _ := canon.Marshal(readManifest(t, b2.dir).CriteriaAssessment)
	if string(a1) != string(a2) {
		t.Errorf("identical runs gave different assessments:\n%s\n%s", a1, a2)
	}
}

// runFixture seeds one sim fixture set, switches the provider to profile p and runs a campaign.
func runFixture(t *testing.T, name string, p sim.Profile, profile *evidence.RequirementProfile) *campaign.Outcome {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	set, err := fixture.LoadFile(filepath.Join(filepath.Dir(file), "..", "..", "fixtures", "sim", name+".yaml"))
	if err != nil {
		t.Fatal(err)
	}
	srv := sim.NewServer("tenant-ac", sim.DefaultProfile(), t0)
	hs := httptest.NewServer(srv)
	t.Cleanup(hs.Close)
	prov := &sim.Provider{BaseURL: hs.URL, Client: hs.Client(), Tenant: "tenant-ac", MaxRetries: 3}
	store := capture.NewMemory()
	now := clock()
	_, gt, err := campaign.Seed(context.Background(), prov, set, store, now)
	if err != nil {
		t.Fatal(err)
	}
	srv.SetProfile(p)
	tsa, err := evidence.NewLocalTSA(now)
	if err != nil {
		t.Fatal(err)
	}
	out, err := campaign.Run(context.Background(), campaign.Config{
		Provider: prov, GroundTruth: gt, Store: store, Signer: fixedSigner(t), TSA: tsa, TSARootPEM: tsa.RootPEM,
		PackDir: t.TempDir(), Now: now, RequirementProfile: profile,
		Sleep: func(context.Context, time.Duration) error { return nil },
		Recipe: provider.Recipe{Name: "sim-list-all", Provider: "sim", EvidenceType: set.Metadata.EvidenceType, Method: "list",
			PageSize: 10, IncludeDeleted: true, IncludeHistory: true, DownloadContent: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Every finding of every drift profile on every sim fixture falls under exactly one
// pre-registered criterion, and the outcome agrees with the verdict policy: PASS ⇔ all met,
// SEED_INCOMPLETE ⇔ not assessed, any other verdict ⇒ some criterion not met.
func TestCriteriaCoverEveryFindingOfEveryDriftProfile(t *testing.T) {
	names := sim.ProfileNames()
	sort.Strings(names)
	for _, fx := range []string{"sim-mail-core", "sim-chat-core", "sim-files-core"} {
		for _, pn := range names {
			t.Run(fx+"/"+pn, func(t *testing.T) {
				out := runFixture(t, fx, sim.NamedProfiles()[pn], nil)
				a, res := out.Manifest.CriteriaAssessment, out.Result
				if a.Unassigned != 0 {
					t.Errorf("%d findings fall under no criterion", a.Unassigned)
				}
				sum := 0
				for _, c := range a.Criteria {
					sum += c.Findings + c.Covered
				}
				if want := len(res.Findings) - res.Stats.FindingsByRule["XPORT-001"]; sum != want {
					t.Errorf("criteria count %d findings, results have %d (excluding transport)", sum, want)
				}
				switch res.Verdict {
				case reconcile.Pass:
					if a.Outcome != evidence.OutcomeAllMet {
						t.Errorf("PASS with outcome %s", a.Outcome)
					}
				case reconcile.SeedIncomplete:
					if a.Outcome != evidence.OutcomeNotAssessed {
						t.Errorf("SEED_INCOMPLETE with outcome %s", a.Outcome)
					}
				default:
					if a.Outcome != evidence.OutcomeNotAllMet {
						t.Errorf("%s with outcome %s", res.Verdict, a.Outcome)
					}
				}
			})
		}
	}
}

// A customer requirement profile sets requirement references and, where the customer chooses, a
// different threshold; the plan records the profile's ID and hash.
func TestRequirementProfile(t *testing.T) {
	two := 1 << 20
	prof := &evidence.RequirementProfile{Schema: evidence.RequirementProfileSchema, ProfileID: "rp-test-1",
		Criteria: []evidence.ProfileRequirement{
			{ID: "AC-MEAN-002", Requirement: "UR-07", MaxFindings: &two},
			{ID: "AC-COMP-001", Requirement: "UR-01"},
		}}
	p := sim.NamedProfiles()["edit-flag-removed"]
	out := runFixture(t, "sim-chat-core", p, prof)
	var plan evidence.Plan
	raw, _ := os.ReadFile(filepath.Join(out.PackDir, evidence.FilePlan))
	if err := json.Unmarshal(raw, &plan); err != nil {
		t.Fatal(err)
	}
	ac := plan.AssertionCriteria
	_, h, _ := evidence.CanonicalSHA256(prof)
	if ac.Profile == nil || ac.Profile.ID != "rp-test-1" || ac.Profile.SHA256 != h {
		t.Fatalf("profile ref %+v", ac.Profile)
	}
	for _, c := range ac.Criteria {
		switch c.ID {
		case "AC-MEAN-002":
			if c.Source != evidence.SourceRequirementProfile || c.MaxFindings != two || c.PurposeBuilt || c.Requirement != "UR-07" ||
				!strings.Contains(c.Text, "at most") {
				t.Errorf("AC-MEAN-002 %+v", c)
			}
		case "AC-COMP-001":
			if c.Source != evidence.SourceRuleCatalogue || c.MaxFindings != 0 || !c.PurposeBuilt || c.Requirement != "UR-01" {
				t.Errorf("AC-COMP-001 %+v", c)
			}
		}
	}
	a := out.Manifest.CriteriaAssessment
	if c := criterionStatus(a, "AC-MEAN-002"); c.Status != evidence.CriterionMet || c.Findings == 0 {
		t.Errorf("AC-MEAN-002 with relaxed threshold: %+v", c)
	}
	// The verdict is the rule set's, whatever the customer's thresholds.
	if out.Result.Verdict != reconcile.Fail || a.Outcome != evidence.OutcomeAllMet {
		t.Errorf("verdict %s, outcome %s", out.Result.Verdict, a.Outcome)
	}
	if rep := evidence.Verify(out.PackDir, evidence.VerifyOptions{}); !rep.OK {
		t.Fatal(failed(rep))
	}
}

func TestRequirementProfileRejectsUnknownCriterionAndBadInput(t *testing.T) {
	var gt provider.GroundTruth
	bad := &evidence.RequirementProfile{Schema: evidence.RequirementProfileSchema, ProfileID: "rp",
		Criteria: []evidence.ProfileRequirement{{ID: "AC-NOPE"}}}
	if _, err := evidence.DeriveCriteria(&gt, provider.Recipe{}, reconcile.CurrentRuleSet(), evidence.CriteriaOptions{}, bad); err == nil {
		t.Error("unknown criterion accepted")
	}
	for name, doc := range map[string]string{
		"wrong schema":  `{"schema":"x","profileId":"rp","criteria":[]}`,
		"no id":         `{"schema":"` + evidence.RequirementProfileSchema + `","profileId":" ","criteria":[]}`,
		"unknown field": `{"schema":"` + evidence.RequirementProfileSchema + `","profileId":"rp","criteria":[],"x":1}`,
		"negative":      `{"schema":"` + evidence.RequirementProfileSchema + `","profileId":"rp","criteria":[{"id":"AC-COMP-001","maxFindings":-1}]}`,
		"duplicate":     `{"schema":"` + evidence.RequirementProfileSchema + `","profileId":"rp","criteria":[{"id":"A"},{"id":"A"}]}`,
	} {
		if _, err := evidence.ParseRequirementProfile([]byte(doc)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	ok := `{"schema":"` + evidence.RequirementProfileSchema + `","profileId":"rp","criteria":[{"id":"AC-COMP-001","requirement":"UR-1","maxFindings":0}]}`
	if _, err := evidence.ParseRequirementProfile([]byte(ok)); err != nil {
		t.Error(err)
	}
}

// The criteria and the fixed texts follow the wording rules (no claim of approval or
// admissibility).
func TestCriteriaWording(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	ac := readPlan(t, b.dir).AssertionCriteria
	texts := []string{ac.Note}
	for _, c := range ac.Criteria {
		texts = append(texts, c.Assertion, c.Text)
	}
	for _, s := range texts {
		if v := wording.LintText(s); len(v) > 0 {
			t.Errorf("wording violation %v in %q", v, s)
		}
	}
}
