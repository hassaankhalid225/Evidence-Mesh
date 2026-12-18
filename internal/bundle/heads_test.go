package bundle_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/bundle/bundletest"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

var drifted = func() sim.Profile { p := sim.NamedProfiles()["edit-flag-removed"]; return p }()

// headsEnv runs three runs, publishes a head, then runs a fourth.
func headsEnv(t *testing.T) (*bundletest.Env, string) {
	t.Helper()
	e := bundletest.New(t)
	e.Run(t, bundletest.T0, sim.DefaultProfile())
	e.Run(t, bundletest.T0.Add(time.Hour), drifted)
	e.Run(t, bundletest.T0.Add(2*time.Hour), sim.DefaultProfile())
	heads := e.Head(t, bundletest.T0.Add(150*time.Minute))
	e.Run(t, bundletest.T0.Add(3*time.Hour), sim.DefaultProfile())
	return e, heads
}

func p11(rep *bundle.Report) (evidence.Check, bool) {
	for _, c := range rep.Checks {
		if c.ID == "P11" {
			return c, true
		}
	}
	return evidence.Check{}, false
}

func TestPublishedHeadsConsistent(t *testing.T) {
	e, heads := headsEnv(t)
	e.Head(t, bundletest.T0.Add(5*time.Hour)) // a head after the pack: not applicable
	dir, _ := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(4*time.Hour))
	data, err := os.ReadFile(heads)
	if err != nil {
		t.Fatal(err)
	}
	rep := bundle.Verify(dir, e.Strict())
	rep.CheckPublishedHeads(dir, data, e.Strict())
	c, _ := p11(rep)
	if !rep.OK || !c.OK || c.Warning || !strings.Contains(c.Detail, "1 head(s) published before this pack") ||
		!strings.Contains(c.Detail, "covers 3 of 4 entries") || !strings.Contains(c.Detail, "1 later head(s) not applicable") {
		t.Fatalf("P11 %+v\n%s", c, rep.Text())
	}
}

// The publisher rebuilds its ledger without the failing run after a head was published. The new
// pack passes P01–P09 on its own, but not P11.
func TestRebuiltLedgerFailsPublishedHead(t *testing.T) {
	e, heads := headsEnv(t)
	l, err := drift.LoadFile(e.Store.LedgerPath(), drift.DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	rebuilt, _ := drift.NewLedger(drift.DefaultPolicy)
	for _, en := range l.Entries {
		if en.Observation.Verdict == "FAIL" {
			continue
		}
		if _, err := rebuilt.Append(en.Observation); err != nil {
			t.Fatal(err)
		}
	}
	if len(rebuilt.Entries) != 3 {
		t.Fatalf("rebuilt ledger has %d entries", len(rebuilt.Entries))
	}
	if err := rebuilt.SaveFile(e.Store.LedgerPath()); err != nil {
		t.Fatal(err)
	}
	dir, _ := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(4*time.Hour))
	rep := bundle.Verify(dir, e.Strict())
	// P01–P09 pass on their own; P12 fails, because later runs' signed manifests name the removed
	// runs as their stream's previous run (rs-1.7.0).
	if f := failedChecks(rep); len(f) != 1 || f[0] != "P12" {
		t.Fatalf("rebuilt pack should pass P01–P09 on its own and fail only P12:\n%s", rep.Text())
	}
	data, _ := os.ReadFile(heads)
	rep.CheckPublishedHeads(dir, data, e.Strict())
	if c, _ := p11(rep); rep.OK || c.OK || !strings.Contains(c.Detail, "is not part of this ledger") {
		t.Fatalf("rebuilt ledger accepted: %+v", c)
	}
	// The publisher's own tool refuses to publish a head contradicting the earlier one.
	if _, err := bundle.AppendHead(context.Background(), heads, rebuilt, e.Signer, e.TSA, bundletest.T0.Add(5*time.Hour)); err == nil ||
		!strings.Contains(err.Error(), "does not extend published head 1") {
		t.Errorf("contradicting head published: %v", err)
	}
}

func TestPublishedHeadsRejected(t *testing.T) {
	e, heads := headsEnv(t)
	dir, _ := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(4*time.Hour))
	good, _ := os.ReadFile(heads)
	other, err := evidence.GenerateKey(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(t.TempDir(), "foreign.jsonl")
	l, _ := drift.LoadFile(e.Store.LedgerPath(), drift.DefaultPolicy)
	e.Clock.T = bundletest.T0.Add(150 * time.Minute)
	if _, err := bundle.AppendHead(context.Background(), foreign, l, other, e.TSA, e.Clock.T); err != nil {
		t.Fatal(err)
	}
	foreignData, _ := os.ReadFile(foreign)
	tampered := bytes.Replace(good, []byte(`"payload":"`), []byte(`"payload":"A`), 1)
	cases := map[string][]byte{
		"tampered":         tampered,
		"empty":            []byte("\n"),
		"not json":         []byte("{\n"),
		"untrusted signer": foreignData,
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			rep := bundle.Verify(dir, e.Strict())
			rep.CheckPublishedHeads(dir, data, e.Strict())
			if c, _ := p11(rep); rep.OK || c.OK || !strings.Contains(c.Detail, "published heads do not verify") {
				t.Errorf("accepted: %+v", c)
			}
		})
	}
	// Only heads newer than the pack: a warning, not a failure.
	e2, _ := headsEnv(t)
	dir2, _ := e2.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(time.Hour))
	later, _ := os.ReadFile(filepath.Join(e2.Store.Root, bundle.FileHeads))
	rep := bundle.Verify(dir2, e2.Strict())
	rep.CheckPublishedHeads(dir2, later, e2.Strict())
	if c, _ := p11(rep); !rep.OK || !c.Warning {
		t.Errorf("later-only heads: %+v", c)
	}
}

func TestAppendHeadRefusesEmptyLedger(t *testing.T) {
	l, _ := drift.NewLedger(drift.DefaultPolicy)
	e := bundletest.New(t)
	if _, err := bundle.AppendHead(context.Background(), filepath.Join(t.TempDir(), "h"), l, e.Signer, e.TSA, bundletest.T0); err == nil {
		t.Error("head of an empty ledger published")
	}
}
