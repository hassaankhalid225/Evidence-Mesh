package bundle_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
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

func failedChecks(r *bundle.Report) []string {
	var out []string
	for _, c := range r.Checks {
		if !c.OK {
			out = append(out, c.ID)
		}
	}
	return out
}

func copyDir(t *testing.T, src string) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), "copy")
	err := filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		b, err := os.ReadFile(p) // #nosec G304 -- test temp dir
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

func TestBuildAndVerify(t *testing.T) {
	e := bundletest.Standard(t)
	dir, idx := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(4*time.Hour))
	if len(idx.Runs) != 4 {
		t.Fatalf("runs = %d, want 4", len(idx.Runs))
	}
	if len(idx.Summary) != 1 || idx.Summary[0].Pass != 2 || idx.Summary[0].Fail != 2 {
		t.Fatalf("summary = %+v", idx.Summary)
	}
	if len(idx.OpenIssues) != 0 {
		t.Fatalf("open issues at period end = %+v, want none (drift resolved)", idx.OpenIssues)
	}
	var sawConfirmed, sawResolved bool
	for _, ev := range idx.DriftEvents {
		sawConfirmed = sawConfirmed || ev.To == drift.Confirmed
		sawResolved = sawResolved || ev.To == drift.Resolved
	}
	if !sawConfirmed || !sawResolved {
		t.Fatalf("drift events missing confirmed/resolved: %+v", idx.DriftEvents)
	}
	for name, opts := range map[string]evidence.VerifyOptions{"strict": e.Strict(), "shipped": {}} {
		rep := bundle.Verify(dir, opts)
		if !rep.OK {
			t.Fatalf("%s verification failed:\n%s", name, rep.Text())
		}
	}
	if txt := bundle.Verify(dir, e.Strict()).Text(); !strings.Contains(txt, "period pack verified") {
		t.Fatalf("text lacks result line:\n%s", txt)
	}
}

// A period that ends while drift is confirmed reports it as an open issue at period end, even
// though the store later resolved it: the pack describes the period, not the present.
func TestOpenIssuesAtPeriodEnd(t *testing.T) {
	e := bundletest.Standard(t)
	dir, idx := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(2*time.Hour+30*time.Minute))
	if len(idx.Runs) != 3 {
		t.Fatalf("runs = %d, want 3", len(idx.Runs))
	}
	if len(idx.OpenIssues) == 0 {
		t.Fatal("confirmed drift at period end not reported as open")
	}
	for _, i := range idx.OpenIssues {
		if i.Status != drift.Confirmed {
			t.Fatalf("issue status = %s, want confirmed", i.Status)
		}
	}
	if rep := bundle.Verify(dir, e.Strict()); !rep.OK {
		t.Fatalf("verification failed:\n%s", rep.Text())
	}
}

// A stream that stops running during the period is still listed, with zero runs, rather than
// silently disappearing from a bundle built for "all streams".
func TestQuietStreamStaysVisible(t *testing.T) {
	e := bundletest.New(t)
	chat := e.Set
	e.Run(t, bundletest.T0, sim.DefaultProfile())
	e.Set = bundletest.LoadSet(t, "sim-files-core")
	e.Run(t, bundletest.T0.Add(time.Hour), sim.DefaultProfile())
	e.Run(t, bundletest.T0.Add(25*time.Hour), sim.DefaultProfile())
	e.Set = chat
	// Period covers only the second day: the chat stream did not run in it.
	dir, idx := e.Build(t, bundletest.T0.Add(24*time.Hour), bundletest.T0.Add(26*time.Hour))
	if len(idx.Streams) != 2 || len(idx.Runs) != 1 {
		t.Fatalf("streams %v runs %d, want 2 streams and 1 run", idx.Streams, len(idx.Runs))
	}
	var quiet bool
	for _, s := range idx.Summary {
		quiet = quiet || (strings.Contains(s.Stream, "sim-chat-core") && s.Runs == 0)
	}
	if !quiet {
		t.Fatalf("quiet chat stream not listed with zero runs: %+v", idx.Summary)
	}
	if rep := bundle.Verify(dir, e.Strict()); !rep.OK {
		t.Fatalf("verification failed:\n%s", rep.Text())
	}
}

func TestBuildRejectsBadInput(t *testing.T) {
	e := bundletest.Standard(t)
	ctx := context.Background()
	base := bundle.BuildInput{Store: e.Store, Signer: e.Signer, TSA: e.TSA, Now: bundletest.T0.Add(5 * time.Hour)}
	cases := map[string]func(in *bundle.BuildInput){
		"empty period": func(in *bundle.BuildInput) { in.From, in.To = bundletest.T0, bundletest.T0 },
		"no runs": func(in *bundle.BuildInput) {
			in.From, in.To = bundletest.T0.Add(-48*time.Hour), bundletest.T0.Add(-24*time.Hour)
		},
		"unknown stream": func(in *bundle.BuildInput) {
			in.From, in.To, in.Streams = bundletest.T0, bundletest.T0.Add(4*time.Hour), []string{"nope"}
		},
	}
	for name, mod := range cases {
		in := base
		in.OutDir = filepath.Join(t.TempDir(), "out")
		mod(&in)
		if _, err := bundle.Build(ctx, in); err == nil {
			t.Errorf("%s: Build succeeded", name)
		}
	}
	in := base
	in.From, in.To, in.OutDir = bundletest.T0.Add(-time.Hour), bundletest.T0.Add(4*time.Hour), t.TempDir() // exists
	if _, err := bundle.Build(ctx, in); err == nil {
		t.Error("Build overwrote an existing directory")
	}
	// A run listed in the ledger whose pack is missing from the store cannot be bundled.
	if err := os.RemoveAll(e.Store.RunDir(e.Runs[1])); err != nil {
		t.Fatal(err)
	}
	in.OutDir = filepath.Join(t.TempDir(), "out")
	if _, err := bundle.Build(ctx, in); err == nil {
		t.Error("Build succeeded with a run pack missing from the store")
	}
}

func TestTamperDetected(t *testing.T) {
	e := bundletest.Standard(t)
	dir, _ := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(4*time.Hour))
	failRun := e.Runs[1]
	cases := []struct {
		name string
		mod  func(t *testing.T, d string)
		want string
	}{
		{"omit a failing run", func(t *testing.T, d string) {
			must(t, os.RemoveAll(filepath.Join(d, bundle.DirRuns, failRun)))
		}, "P08"},
		{"edit a verdict in the ledger", func(t *testing.T, d string) {
			p := filepath.Join(d, bundle.FileLedger)
			b := read(t, p)
			must(t, os.WriteFile(p, bytes.Replace(b, []byte(`"verdict":"FAIL"`), []byte(`"verdict":"PASS"`), 1), 0o600))
		}, "P04"},
		{"drop the last ledger entries", func(t *testing.T, d string) {
			p := filepath.Join(d, bundle.FileLedger)
			lines := bytes.SplitAfter(read(t, p), []byte("\n"))
			must(t, os.WriteFile(p, bytes.Join(lines[:2], nil), 0o600))
		}, "P04"},
		{"edit the readable index", func(t *testing.T, d string) {
			p := filepath.Join(d, bundle.FileIndex)
			b := read(t, p)
			must(t, os.WriteFile(p, bytes.Replace(b, []byte(`"FAIL"`), []byte(`"PASS"`), 1), 0o600))
		}, "P03"},
		{"corrupt the index signature", func(t *testing.T, d string) {
			p := filepath.Join(d, bundle.FileIndexEnvelope)
			var Env map[string]any
			must(t, json.Unmarshal(read(t, p), &Env))
			sigs := Env["signatures"].([]any)
			sigs[0].(map[string]any)["sig"] = "AAAA"
			b, _ := json.Marshal(Env)
			must(t, os.WriteFile(p, b, 0o600))
		}, "P02"},
		{"tamper a capture inside a run", func(t *testing.T, d string) {
			caps := filepath.Join(d, bundle.DirRuns, e.Runs[0], "captures")
			shard, _ := os.ReadDir(caps)
			files, _ := os.ReadDir(filepath.Join(caps, shard[0].Name()))
			p := filepath.Join(caps, shard[0].Name(), files[0].Name())
			must(t, os.WriteFile(p, append(read(t, p), 'x'), 0o600))
		}, "P08"},
		{"add an unlisted run", func(t *testing.T, d string) {
			src := filepath.Join(d, bundle.DirRuns, e.Runs[0])
			must(t, os.Rename(copyDir(t, src), filepath.Join(d, bundle.DirRuns, "run_00000000000000000000000000000000")))
		}, "P09"},
		{"add a stray file", func(t *testing.T, d string) {
			must(t, os.WriteFile(filepath.Join(d, "notes.txt"), []byte("hi"), 0o600))
		}, "P09"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := copyDir(t, dir)
			tc.mod(t, d)
			rep := bundle.Verify(d, e.Strict())
			if rep.OK {
				t.Fatalf("tampering not detected:\n%s", rep.Text())
			}
			if f := failedChecks(rep); !contains(f, tc.want) {
				t.Fatalf("failed checks %v, want %s among them:\n%s", f, tc.want, rep.Text())
			}
		})
	}
}

// A pack signed by another key fails strict verification even though it is internally consistent.
func TestWrongKeyRejected(t *testing.T) {
	e := bundletest.Standard(t)
	dir, _ := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(4*time.Hour))
	other := sha256.Sum256([]byte("someone else"))
	os2, err := evidence.NewFileSignerFromSeed(other[:])
	if err != nil {
		t.Fatal(err)
	}
	opts := e.Strict()
	opts.TrustedKeys = []ed25519.PublicKey{os2.Public()}
	if rep := bundle.Verify(dir, opts); rep.OK || !contains(failedChecks(rep), "P02") {
		t.Fatalf("pack verified against the wrong key:\n%s", rep.Text())
	}
}

// P10: a later pack whose ledger extends the earlier one passes; a ledger rebuilt without a run
// (re-signed by the key holder, so P01–P09 all pass) is caught against the earlier pack. Since
// rs-1.7.0 the pack alone also fails P13: a later run's signed manifest names the removed run as
// the stream's previous run (manifest.drift.previousRun).
func TestContinuityAcrossPacks(t *testing.T) {
	e := bundletest.Standard(t)
	first, _ := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(4*time.Hour))
	e.Run(t, bundletest.T0.Add(5*time.Hour), sim.DefaultProfile())
	second, _ := e.Build(t, bundletest.T0.Add(4*time.Hour), bundletest.T0.Add(6*time.Hour))
	if rep := bundle.VerifyAfter(second, first, e.Strict()); !rep.OK {
		t.Fatalf("continuing ledger rejected:\n%s", rep.Text())
	}
	// The key holder rebuilds the ledger from scratch without the first failing run.
	l, err := drift.LoadFile(e.Store.LedgerPath(), drift.DefaultPolicy)
	must(t, err)
	rebuilt, err := drift.NewLedger(drift.DefaultPolicy)
	must(t, err)
	for _, en := range l.Entries {
		if en.Observation.RunID == e.Runs[1] {
			continue
		}
		_, err := rebuilt.Append(en.Observation)
		must(t, err)
	}
	must(t, rebuilt.SaveFile(e.Store.LedgerPath()))
	must(t, os.RemoveAll(e.Store.RunDir(e.Runs[1])))
	forged, _ := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(6*time.Hour))
	if rep := bundle.Verify(forged, e.Strict()); rep.OK || strings.Join(failedChecks(rep), ",") != "P13" ||
		!strings.Contains(rep.Text(), e.Runs[1]) {
		t.Fatalf("re-signed pack should pass P01–P09 on its own and fail only P13, naming the removed run:\n%s", rep.Text())
	}
	rep := bundle.VerifyAfter(forged, first, e.Strict())
	if rep.OK || !contains(failedChecks(rep), "P10") {
		t.Fatalf("rebuilt ledger not detected by P10:\n%s", rep.Text())
	}
	if rep := bundle.VerifyAfter(second, filepath.Join(t.TempDir(), "missing"), e.Strict()); rep.OK {
		t.Fatal("P10 passed against a missing earlier pack")
	}
}

// A key revoked as compromised before the bundle was sealed fails P02 when the verifier is given
// the publisher's current key history; without it, the shipped (older) history passes.
func TestRevokedKeyFailsBundle(t *testing.T) {
	e := bundletest.Standard(t)
	dir, _ := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(4*time.Hour))
	if rep := bundle.Verify(dir, e.Strict()); !rep.OK || !strings.Contains(rep.Text(), "shipped key history") {
		t.Fatalf("bundle with shipped history:\n%s", rep.Text())
	}
	hp := filepath.Join(t.TempDir(), "history.jsonl")
	must(t, os.WriteFile(hp, e.History, 0o600))
	e.Clock.T = bundletest.T0.Add(10 * time.Hour)
	must(t, evidence.AppendKeyEvent(context.Background(), hp, evidence.KeyEvent{Type: evidence.KeyRevoke, KeyID: e.Signer.KeyID(),
		CompromisedSince: bundletest.T0.Add(2 * time.Hour).Format(time.RFC3339), Reason: "leaked"}, e.Signer, e.TSA, nil))
	opts := e.Strict()
	opts.KeyHistory = read(t, hp)
	rep := bundle.Verify(dir, opts)
	if rep.OK || !contains(failedChecks(rep), "P02") {
		t.Fatalf("bundle signed by a revoked key verified:\n%s", rep.Text())
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

// limitedSigner declares a KMS-style message limit and refuses larger messages. The test uses a
// limit below the size of a small period index (KMS: 4096 bytes).
type limitedSigner struct {
	evidence.Signer
	limit int
}

func (l limitedSigner) MaxMessageSize() int { return l.limit }

func (l limitedSigner) Sign(msg []byte) ([]byte, error) {
	if len(msg) > l.limit {
		return nil, os.ErrInvalid
	}
	return l.Signer.Sign(msg)
}

// A period index larger than the signer's limit is signed via a digest statement (ADR-0008) and
// still verifies; editing bundle.json then fails P02.
func TestBundleIndexViaDigestStatement(t *testing.T) {
	e := bundletest.Standard(t)
	out := filepath.Join(t.TempDir(), "period")
	from, to := bundletest.T0.Add(-time.Hour), bundletest.T0.Add(4*time.Hour)
	e.Clock.T = to.Add(time.Minute)
	if _, err := bundle.Build(context.Background(), bundle.BuildInput{
		Store: e.Store, From: from, To: to, OutDir: out, Signer: limitedSigner{e.Signer, 1024}, TSA: e.TSA,
		TSARootPEM: e.TSA.RootPEM, Now: e.Clock.T, KeyHistory: e.History,
	}); err != nil {
		t.Fatal(err)
	}
	env, err := evidence.UnmarshalEnvelope(read(t, filepath.Join(out, bundle.FileIndexEnvelope)))
	if err != nil {
		t.Fatal(err)
	}
	if env.PayloadType != evidence.PayloadTypeDigestStatement {
		t.Fatalf("index envelope type %q; the index should exceed the 1024-byte limit", env.PayloadType)
	}
	if rep := bundle.Verify(out, e.Strict()); !rep.OK {
		t.Fatalf("period pack signed via a digest statement does not verify:\n%s", rep.Text())
	}
	idx := read(t, filepath.Join(out, bundle.FileIndex))
	must(t, os.WriteFile(filepath.Join(out, bundle.FileIndex), bytes.Replace(idx, []byte(`"FAIL"`), []byte(`"PASS"`), 1), 0o600))
	if rep := bundle.Verify(out, e.Strict()); rep.OK || !contains(failedChecks(rep), "P02") {
		t.Fatalf("edited bundle.json verified:\n%s", rep.Text())
	}
}

// Recorded gaps are listed in the period pack and counted per stream; a publisher who re-signs an
// index without them fails P05, because the gaps are recomputed from the hash-chained ledger.
func TestGapsInPeriodPack(t *testing.T) {
	e := bundletest.Standard(t)
	e.Gap(t, bundletest.T0.Add(210*time.Minute), drift.Gap{From: "2026-12-02T09:00:00Z", To: "2026-12-03T09:00:00Z", Slots: 2, Reason: drift.GapMissed})
	dir, idx := e.Build(t, bundletest.T0.Add(-time.Hour), bundletest.T0.Add(4*time.Hour))
	if len(idx.Gaps) != 1 || idx.Gaps[0].Slots != 2 || idx.Summary[0].GapSlots != 2 || len(idx.Runs) != 4 {
		t.Fatalf("gaps %+v summary %+v runs %d", idx.Gaps, idx.Summary, len(idx.Runs))
	}
	rep := bundle.Verify(dir, e.Strict())
	if !rep.OK || !strings.Contains(rep.Text(), "1 gap(s) (2 slot(s) without a run)") {
		t.Fatalf("pack with a gap:\n%s", rep.Text())
	}
	// The key holder re-signs an index that leaves the gap out.
	d := copyDir(t, dir)
	idx.Gaps = nil
	idx.Summary[0].GapSlots = 0
	payload, _, err := evidence.CanonicalSHA256(idx)
	must(t, err)
	envJSON, tok, err := evidence.SignAndStampFile(context.Background(), e.Signer, e.TSA, bundle.PayloadType, payload, bundle.FileIndex)
	must(t, err)
	must(t, os.WriteFile(filepath.Join(d, bundle.FileIndex), payload, 0o600))
	must(t, os.WriteFile(filepath.Join(d, bundle.FileIndexEnvelope), envJSON, 0o600))
	must(t, os.WriteFile(filepath.Join(d, bundle.FileIndexTS), tok, 0o600))
	rep = bundle.Verify(d, e.Strict())
	if rep.OK || !contains(failedChecks(rep), "P05") || !contains(failedChecks(rep), "P06") {
		t.Fatalf("index without its gap verified:\n%s", rep.Text())
	}
}

// Select is what Build writes into the index: same runs, summary, drift events, open issues, gaps
// and streams, for every stream selection. Its entries are exactly the index's runs and gaps, in
// ledger order. It applies Build's period and unknown-stream rules, but leaves an empty selection
// to the caller.
func TestSelectMatchesBuild(t *testing.T) {
	e := bundletest.Standard(t)
	e.Gap(t, bundletest.T0.Add(210*time.Minute), drift.Gap{From: "2026-12-02T09:00:00Z", To: "2026-12-02T09:00:00Z", Slots: 1, Reason: drift.GapSkipped})
	l, err := drift.LoadFile(e.Store.LedgerPath(), drift.DefaultPolicy)
	must(t, err)
	stream := l.Entries[0].Observation.Stream
	at := func(i int) time.Time {
		tm, err := time.Parse(time.RFC3339Nano, l.Entries[i].Observation.At)
		must(t, err)
		return tm
	}
	for name, c := range map[string]struct {
		from, to time.Time
		streams  []string
	}{
		"all":          {bundletest.T0.Add(-time.Hour), bundletest.T0.Add(4 * time.Hour), nil},
		"named":        {bundletest.T0.Add(-time.Hour), bundletest.T0.Add(4 * time.Hour), []string{stream}},
		"narrow":       {bundletest.T0.Add(30 * time.Minute), bundletest.T0.Add(2 * time.Hour), nil},
		"ends on runs": {at(1), at(2), nil}, // both ends inclusive
	} {
		sel, err := bundle.Select(l, c.from, c.to, c.streams)
		must(t, err)
		out := filepath.Join(t.TempDir(), "period")
		idx, err := bundle.Build(context.Background(), bundle.BuildInput{Store: e.Store, From: c.from, To: c.to, Streams: c.streams,
			OutDir: out, Signer: e.Signer, TSA: e.TSA, Now: c.to.Add(time.Minute)})
		must(t, err)
		if name == "ends on runs" && len(sel.Runs) != 2 {
			t.Errorf("a period that starts and ends on a run's time holds %d runs, want both (ends inclusive)", len(sel.Runs))
		}
		gaps := sel.Gaps
		if !equalJSON(t, sel.Runs, idx.Runs) || !equalJSON(t, sel.Summary, idx.Summary) || !equalJSON(t, sel.Events, idx.DriftEvents) ||
			!equalJSON(t, sel.Open, idx.OpenIssues) || !equalJSON(t, gaps, idx.Gaps) || !equalJSON(t, sel.Streams, idx.Streams) {
			t.Errorf("%s: selection differs from the built index", name)
		}
		var runs, nGaps int
		for _, en := range sel.Entries {
			if en.Observation.Gap != nil {
				nGaps++
				continue
			}
			if runs >= len(idx.Runs) || en.Observation.RunID != idx.Runs[runs].RunID {
				t.Errorf("%s: entry %d is not the index's run %d", name, en.Seq, runs)
			}
			runs++
		}
		if runs != len(idx.Runs) || nGaps != len(idx.Gaps) {
			t.Errorf("%s: %d run and %d gap entries, index has %d runs and %d gaps", name, runs, nGaps, len(idx.Runs), len(idx.Gaps))
		}
	}
	if _, err := bundle.Select(l, bundletest.T0, bundletest.T0, nil); err == nil {
		t.Error("empty period accepted")
	}
	if _, err := bundle.Select(l, bundletest.T0, bundletest.T0.Add(time.Hour), []string{"nope"}); !errors.Is(err, bundle.ErrUnknownStream) {
		t.Errorf("unknown stream: %v", err)
	}
	sel, err := bundle.Select(l, bundletest.T0.Add(-48*time.Hour), bundletest.T0.Add(-24*time.Hour), nil)
	if err != nil || len(sel.Runs) != 0 || len(sel.Entries) != 0 {
		t.Errorf("period before the first run: %v %+v", err, sel)
	}
}

func equalJSON(t *testing.T, a, b any) bool {
	t.Helper()
	ja, err := json.Marshal(a)
	must(t, err)
	jb, err := json.Marshal(b)
	must(t, err)
	return bytes.Equal(ja, jb)
}

// A fractional period bound is refused before anything is selected or built: the index records the
// period to the second, so the pack would otherwise fail P05 when a run falls in the dropped fraction.
func TestFractionalPeriodRefused(t *testing.T) {
	e := bundletest.Standard(t)
	l, err := drift.LoadFile(e.Store.LedgerPath(), drift.DefaultPolicy)
	must(t, err)
	from, to := bundletest.T0.Add(-time.Hour), bundletest.T0.Add(4*time.Hour)
	for _, c := range [][2]time.Time{{from.Add(time.Millisecond), to}, {from, to.Add(time.Nanosecond)}} {
		if _, err := bundle.Select(l, c[0], c[1], nil); err == nil || !strings.Contains(err.Error(), "whole seconds") {
			t.Errorf("Select %v–%v: %v", c[0], c[1], err)
		}
		_, err := bundle.Build(context.Background(), bundle.BuildInput{Store: e.Store, From: c[0], To: c[1],
			OutDir: filepath.Join(t.TempDir(), "p"), Signer: e.Signer, TSA: e.TSA, Now: to.Add(time.Minute)})
		if err == nil || !strings.Contains(err.Error(), "whole seconds") {
			t.Errorf("Build %v–%v: %v", c[0], c[1], err)
		}
	}
}

// A caller-chosen bundle ID (emserver derives one per generation job, ADR-0024) is the pack's
// bundleId; a malformed one and a cancelled context are refused.
func TestBuildBundleID(t *testing.T) {
	e := bundletest.Standard(t)
	in := bundle.BuildInput{Store: e.Store, Signer: e.Signer, TSA: e.TSA, Now: bundletest.T0.Add(5 * time.Hour),
		From: bundletest.T0.Add(-time.Hour), To: bundletest.T0.Add(4 * time.Hour), BundleID: "bundle_" + strings.Repeat("ab", 16)}
	in.OutDir = filepath.Join(t.TempDir(), "out")
	idx, err := bundle.Build(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if idx.BundleID != in.BundleID {
		t.Fatalf("bundleId %s, want %s", idx.BundleID, in.BundleID)
	}
	if rep := bundle.Verify(in.OutDir, e.Strict()); !rep.OK {
		t.Fatalf("verification failed:\n%s", rep.Text())
	}
	for _, bad := range []string{"bundle_XYZ", "bundle_" + strings.Repeat("AB", 16), "run_" + strings.Repeat("ab", 16)} {
		in.BundleID, in.OutDir = bad, filepath.Join(t.TempDir(), "out")
		if _, err := bundle.Build(context.Background(), in); err == nil {
			t.Errorf("bundle ID %q accepted", bad)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	in.BundleID, in.OutDir = "", filepath.Join(t.TempDir(), "out")
	if _, err := bundle.Build(ctx, in); err == nil {
		t.Error("Build ignored a cancelled context")
	}
}
