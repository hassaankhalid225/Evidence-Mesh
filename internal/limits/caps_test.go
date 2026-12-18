package limits

import (
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// PRD FR-FIX-05: every registry entry of type cap has a probe fixture with item counts at cap-1,
// cap and cap+1. This is the coverage report CI runs.
func TestEveryCapHasAProbeThatCrossesIt(t *testing.T) {
	caps := Caps()
	if len(caps) == 0 {
		t.Fatal("no caps")
	}
	cov, err := Coverage("../..")
	if err != nil {
		t.Fatal(err)
	}
	if len(cov) != len(caps) {
		t.Fatalf("%d coverage lines for %d caps", len(cov), len(caps))
	}
	for i, c := range caps {
		got := map[int]bool{}
		for _, n := range cov[i].Containers {
			got[n] = true
		}
		if cov[i].Cap != c.ID || !got[c.Items-1] || !got[c.Items] || !got[c.Items+1] {
			t.Errorf("%s: coverage %+v", c.ID, cov[i])
		}
		if cov[i].Runnable != (c.Recipe != "") {
			t.Errorf("%s: runnable %v with recipe %q", c.ID, cov[i].Runnable, c.Recipe)
		}
	}
}

// Every provider cap cites https documentation with an access date; the simulator's cites the
// repository file that implements it, and that file exists.
func TestCapSources(t *testing.T) {
	for _, c := range Caps() {
		if c.Provider == simName {
			if _, err := os.Stat("../../" + c.Source); err != nil {
				t.Errorf("%s: %v", c.ID, err)
			}
			continue
		}
		if !strings.HasPrefix(c.Source, "https://") || c.AccessDate == "" {
			t.Errorf("%s: source %q accessed %q", c.ID, c.Source, c.AccessDate)
		}
	}
}

func TestCheckCapsRefusesBadEntries(t *testing.T) {
	var good model.CountCap
	for _, c := range Caps() {
		if c.ID == "m365-mail-delta-filter" {
			good = c
		}
	}
	if good.ID == "" {
		t.Fatal("m365-mail-delta-filter missing")
	}
	cats := catalogues()
	if err := checkCaps([]model.CountCap{good}, cats, nil); err != nil {
		t.Fatalf("good entry refused: %v", err)
	}
	for name, mut := range map[string]func(*model.CountCap){
		"id prefix":          func(c *model.CountCap) { c.ID = "gmail-x-y" },
		"id format":          func(c *model.CountCap) { c.ID = "m365 Bad" },
		"unknown prov":       func(c *model.CountCap) { c.Provider, c.ID = "teams", "teams-x" },
		"unknown kind":       func(c *model.CountCap) { c.Kind = "mail.nothing" },
		"unknown cont":       func(c *model.CountCap) { c.ContainerKind = "mail.nothing" },
		"zero items":         func(c *model.CountCap) { c.Items = 0 },
		"no first observed":  func(c *model.CountCap) { c.FirstObserved = "" },
		"bad first observed": func(c *model.CountCap) { c.FirstObserved = "2026-13-40" },
		"too many":           func(c *model.CountCap) { c.Items = 10000 },
		"behaviour":          func(c *model.CountCap) { c.Behaviour = "sometimes" },
		"no api":             func(c *model.CountCap) { c.API = " " },
		"no description":     func(c *model.CountCap) { c.Description = "" },
		"probe elsewhere":    func(c *model.CountCap) { c.Probe = "fixtures/m365/x.yaml" },
		"probe escapes":      func(c *model.CountCap) { c.Probe = "fixtures/probes/m365/../../x.yaml" },
		"probe not yaml":     func(c *model.CountCap) { c.Probe = "fixtures/probes/m365/x.json" },
		"http source":        func(c *model.CountCap) { c.Source = "http://learn.microsoft.com/x" },
		"our source":         func(c *model.CountCap) { c.Source = "https://docs.evidencemesh.io/x" },
		"repo source":        func(c *model.CountCap) { c.Source = "docs/research/02-provider-apis.md" },
		"no access date":     func(c *model.CountCap) { c.AccessDate = "" },
		"bad access date":    func(c *model.CountCap) { c.AccessDate = "15/12/2026" },
	} {
		c := good
		mut(&c)
		if err := checkCaps([]model.CountCap{c}, cats, nil); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := checkCaps([]model.CountCap{good, good}, cats, nil); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Errorf("duplicate: %v", err)
	}
	if err := checkCaps([]model.CountCap{good}, cats, map[string]bool{good.ID: true}); err == nil {
		t.Error("an ID already used by a limitation was accepted")
	}
	simCap := Caps()[0]
	for _, c := range Caps() {
		if c.Provider == simName {
			simCap = c
		}
	}
	simCap.Source = "https://example.test/sim"
	if err := checkCaps([]model.CountCap{simCap}, cats, nil); err == nil {
		t.Error("a simulator cap with a URL source was accepted")
	}
}

func probeSet(t *testing.T, cap string, items int, kind, containerKind, provider string) *fixture.Set {
	t.Helper()
	s, err := fixture.Parse([]byte(`apiVersion: evidencemesh.io/v1
kind: FixtureSet
metadata: {name: probe-unit, version: 1.0.0, provider: ` + provider + `, evidenceType: chat}
spec:
  seed: 1
  generators:
    - key: cap
      kind: ` + kind + `
      containerKind: ` + containerKind + `
      caps: {cap: ` + cap + `, items: ` + strconv.Itoa(items) + `, offsets: [-1, 0, 1]}
      template: {text: "Probe {{index}}", author: bulk}
`))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCheckProbeSet(t *testing.T) {
	if err := CheckProbeSet(probeSet(t, "sim-chat-listing-cap", 25, "chat.message", "chat.channel", "sim")); err != nil {
		t.Fatalf("good probe refused: %v", err)
	}
	for name, s := range map[string]*fixture.Set{
		"unknown cap":    probeSet(t, "sim-chat-nothing", 25, "chat.message", "chat.channel", "sim"),
		"wrong number":   probeSet(t, "sim-chat-listing-cap", 24, "chat.message", "chat.channel", "sim"),
		"wrong kind":     probeSet(t, "sim-chat-listing-cap", 25, "mail.message", "chat.channel", "sim"),
		"wrong cont":     probeSet(t, "sim-chat-listing-cap", 25, "chat.message", "mail.folder", "sim"),
		"wrong provider": probeSet(t, "slack-history-non-marketplace", 15, "chat.message", "chat.channel", "sim"),
	} {
		if err := CheckProbeSet(s); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// probeInputs builds a ground truth with containers of the given sizes (keys cap-n<size>) and a
// collection that returns got[i] of them (the oldest first), with a COMP-001 finding per item
// not returned plus extra findings.
func probeInputs(sizes, got []int, extra ...reconcile.Finding) (*fixture.Set, *provider.GroundTruth, *provider.Collection, *reconcile.Result) {
	s := &fixture.Set{Spec: fixture.Spec{Generators: []fixture.Generator{{Key: "cap", Caps: &fixture.CapEdges{Cap: "sim-chat-listing-cap", Items: sizes[1], Offsets: []int{sizes[0] - sizes[1], 0, sizes[2] - sizes[1]}}}}}}
	gt, col, res := &provider.GroundTruth{}, &provider.Collection{}, &reconcile.Result{Verdict: reconcile.Pass}
	for i, n := range sizes {
		ck := "cap-n" + strconv.Itoa(n)
		for k := 0; k < n; k++ {
			gt.Items = append(gt.Items, model.Item{Key: ck + "-" + strconv.Itoa(k), Container: ck})
			if k < got[i] {
				col.Items = append(col.Items, model.Item{Container: ck})
			} else {
				res.Findings = append(res.Findings, reconcile.Finding{Rule: "COMP-001", Container: ck})
				res.Verdict = reconcile.Fail
			}
		}
	}
	res.Findings = append(res.Findings, extra...)
	return s, gt, col, res
}

func TestEvaluateProbe(t *testing.T) {
	listing := model.CountCap{ID: "sim-chat-listing-cap", Items: 5, Behaviour: model.CapListing}
	page := model.CountCap{ID: "sim-chat-listing-cap", Items: 5, Behaviour: model.CapPage}
	sizes := []int{4, 5, 6}
	for _, tc := range []struct {
		name  string
		cap   model.CountCap
		got   []int
		extra []reconcile.Finding
		want  []bool
	}{
		{"listing cap holds", listing, []int{4, 5, 5}, nil, []bool{true, true, true}},
		{"listing cap not observed", listing, []int{4, 5, 6}, nil, []bool{true, true, false}},
		{"listing cap moved lower", listing, []int{4, 4, 4}, nil, []bool{true, false, false}},
		{"page cap holds", page, []int{4, 5, 6}, nil, []bool{true, true, true}},
		{"page cap truncates silently", page, []int{4, 5, 5}, nil, []bool{true, true, false}},
		{"other finding in container", page, []int{4, 5, 6}, []reconcile.Finding{{Rule: "MEAN-001", Container: "cap-n4"}}, []bool{false, true, true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, gt, col, res := probeInputs(sizes, tc.got, tc.extra...)
			r := EvaluateProbe(tc.cap, s, gt, col, res)
			all := true
			for i, pc := range r.Containers {
				if pc.AsDocumented != tc.want[i] {
					t.Errorf("%s: as documented %v, want %v (%s)", pc.Container, pc.AsDocumented, tc.want[i], pc.Outcome)
				}
				all = all && tc.want[i]
			}
			if len(r.Containers) != 3 || r.AsDocumented != all || r.Verdict != res.Verdict {
				t.Errorf("result %+v", r)
			}
		})
	}
	// No probe container at all is never "as documented".
	_, gt, col, res := probeInputs(sizes, sizes)
	if r := EvaluateProbe(listing, &fixture.Set{}, gt, col, res); r.AsDocumented {
		t.Error("a set without the cap's generator counted as documented")
	}
}

func TestExpectedCount(t *testing.T) {
	l := model.CountCap{Items: 10, Behaviour: model.CapListing}
	p := model.CountCap{Items: 10, Behaviour: model.CapPage}
	for _, n := range []int{0, 9, 10, 11, 25} {
		if p.ExpectedCount(n) != n {
			t.Errorf("page cap: %d -> %d", n, p.ExpectedCount(n))
		}
		want := n
		if n > 10 {
			want = 10
		}
		if l.ExpectedCount(n) != want {
			t.Errorf("listing cap: %d -> %d", n, l.ExpectedCount(n))
		}
	}
	if p.ProbePageSize() != 10 || l.ProbePageSize() != 0 {
		t.Error("probe page size")
	}
}
