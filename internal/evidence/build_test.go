package evidence_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"reflect"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// fixedBuild is a build record with fixed values, so fingerprints compare across test runs.
func fixedBuild(exe string, deps ...evidence.BuildModule) *evidence.BuildRecord {
	if deps == nil {
		deps = []evidence.BuildModule{{Path: "example.test/a", Version: "v1.0.0", Sum: "h1:a"}, {Path: "example.test/b", Version: "v0.2.0"}}
	}
	return &evidence.BuildRecord{Path: "example.test/cmd/emctl", Module: evidence.BuildModule{Path: "example.test", Version: "(devel)"},
		GoVersion: "go1.24.7", Settings: []evidence.BuildSetting{{Key: "-trimpath", Value: "true"}, {Key: "GOARCH", Value: "amd64"}},
		ExecutableSHA256: exe, Dependencies: deps}
}

func hash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// NewBuildRecord keeps only allow-listed settings (never -ldflags or CGO_*FLAGS, which can carry
// local paths), sorts settings and dependencies, keeps replacements, and notes a missing digest.
func TestNewBuildRecordFromBuildInfo(t *testing.T) {
	info := &debug.BuildInfo{GoVersion: "go1.24.7", Path: "example.test/cmd/emctl",
		Main: debug.Module{Path: "example.test", Version: "(devel)"},
		Deps: []*debug.Module{
			{Path: "example.test/z", Version: "v1.0.0", Sum: "h1:z"},
			{Path: "example.test/a", Version: "v0.1.0", Sum: "h1:a", Replace: &debug.Module{Path: "../a", Version: ""}},
			nil,
		},
		Settings: []debug.BuildSetting{{Key: "GOOS", Value: "linux"}, {Key: "-ldflags", Value: "-X main.v=/home/someone/x"},
			{Key: "CGO_CFLAGS", Value: "-I/home/someone"}, {Key: "-trimpath", Value: "true"}, {Key: "vcs.revision", Value: "abc"},
			{Key: "vcs.modified", Value: "true"}, {Key: "CGO_ENABLED", Value: "0"}}}
	r := evidence.NewBuildRecord(info, hash("exe"))
	wantSettings := []evidence.BuildSetting{{Key: "-trimpath", Value: "true"}, {Key: "CGO_ENABLED", Value: "0"}, {Key: "GOOS", Value: "linux"},
		{Key: "vcs.modified", Value: "true"}, {Key: "vcs.revision", Value: "abc"}}
	if !reflect.DeepEqual(r.Settings, wantSettings) {
		t.Errorf("settings %+v, want %+v", r.Settings, wantSettings)
	}
	if len(r.Dependencies) != 2 || r.Dependencies[0].Path != "example.test/a" || r.Dependencies[0].Replace == nil ||
		r.Dependencies[0].String() != "example.test/a@v0.1.0 => ../a@" {
		t.Errorf("dependencies %+v", r.Dependencies)
	}
	if p := r.Problems(); len(p) != 0 {
		t.Errorf("problems %v", p)
	}
	if s := r.Summary(); !strings.Contains(s, "revision abc (modified)") || !strings.Contains(s, hash("exe")) {
		t.Errorf("summary %q", s)
	}
	if n := evidence.NewBuildRecord(info, ""); n.ExecutableNote != evidence.ExecutableNoteUnreadable || len(n.Problems()) != 0 {
		t.Errorf("record without a digest: note %q, problems %v", n.ExecutableNote, n.Problems())
	}
}

func TestBuildRecordProblems(t *testing.T) {
	cases := map[string]func(*evidence.BuildRecord){
		"setting not kept": func(r *evidence.BuildRecord) {
			r.Settings = append(r.Settings, evidence.BuildSetting{Key: "-ldflags", Value: "x"})
		},
		"settings unsorted":    func(r *evidence.BuildRecord) { r.Settings[0], r.Settings[1] = r.Settings[1], r.Settings[0] },
		"dependency repeated":  func(r *evidence.BuildRecord) { r.Dependencies[1] = r.Dependencies[0] },
		"dependency unversion": func(r *evidence.BuildRecord) { r.Dependencies[0].Version = "" },
		"digest not hex":       func(r *evidence.BuildRecord) { r.ExecutableSHA256 = strings.ToUpper(r.ExecutableSHA256) },
		"digest without note":  func(r *evidence.BuildRecord) { r.ExecutableSHA256 = "" },
		"no go version":        func(r *evidence.BuildRecord) { r.GoVersion = "" },
	}
	if p := fixedBuild(hash("exe")).Problems(); len(p) != 0 {
		t.Fatalf("well-formed record: %v", p)
	}
	for name, mutate := range cases {
		r := fixedBuild(hash("exe"))
		mutate(r)
		if len(r.Problems()) == 0 {
			t.Errorf("%s: no problem reported", name)
		}
	}
}

// The test binary's own build is recorded by default: build and dependencies components present,
// an executable digest, and V16 passes with the build summary in its detail. The TSA identity
// read from plan.tsr is recorded and V16 derives it again.
func TestBuildAndTSARecordedAndVerified(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	m := b.out.Manifest
	bd, id := m.Configuration.Build, m.Configuration.TSAIdentity
	if bd == nil || len(bd.ExecutableSHA256) != 64 || bd.GoVersion == "" || len(bd.Problems()) != 0 {
		t.Fatalf("build record %+v", bd)
	}
	if id == nil || id.Name != m.TSA || id.Subject != "CN=EvidenceMesh DEVELOPMENT TSA (untrusted)" || id.Issuer != "CN=EvidenceMesh DEVELOPMENT TSA Root (untrusted)" ||
		id.Serial != "2" || id.Policy != "1.3.6.1.4.1.99999.1" || len(id.CertSHA256) != 64 {
		t.Fatalf("TSA identity %+v", id)
	}
	for _, c := range []string{"build", "dependencies", "tsa"} {
		if _, ok := m.Fingerprint.Components[c]; !ok {
			t.Errorf("no %s fingerprint component", c)
		}
	}
	rep := evidence.Verify(b.dir, b.strict())
	c := checkOf(rep, "V16")
	if !rep.OK || !c.OK || c.Warning || !strings.Contains(c.Detail, bd.ExecutableSHA256) || !strings.Contains(c.Detail, id.CertSHA256) {
		t.Fatalf("V16 %+v; failed %v", c, failed(rep))
	}
	if txt := rep.Text(); !strings.Contains(txt, "Sealed by build: ") || !strings.Contains(txt, "Time-stamp authority (as in plan.tsr): ") {
		t.Errorf("verifier text lacks the build or TSA:\n%s", txt)
	}
}

// Same build, same TSA → identical build, dependencies and tsa components. A changed executable
// digest changes only "build", a changed dependency version only "dependencies"; both are our
// change. A different TSA changes only "tsa", which is not attributable. Results are unchanged.
func TestBuildAndTSAComponentsDeterministic(t *testing.T) {
	// One TSA stamps every pack here, so its clock stays at t0: never ahead of a run's own clock,
	// whose first seed request must not precede the pre-registration's time-stamp (V23).
	tsa, err := evidence.NewLocalTSA(func() time.Time { return t0 })
	if err != nil {
		t.Fatal(err)
	}
	signer := fixedSigner(t)
	pack := func(bd *evidence.BuildRecord, tsa *evidence.LocalTSA) map[string]string {
		b := buildPackAfterSeed(t, sim.DefaultProfile(), nil, nil, signer, withBuild(bd), withTSA(tsa))
		if rep := evidence.Verify(b.dir, b.strict()); !rep.OK {
			t.Fatalf("does not verify: %v", failed(rep))
		}
		return b.out.Manifest.Fingerprint.Components
	}
	base := pack(fixedBuild(hash("exe1")), tsa)
	if again := pack(fixedBuild(hash("exe1")), tsa); !reflect.DeepEqual(again, base) {
		t.Fatalf("components differ for the same configuration: %v", evidence.DiffFingerprints(base, again))
	}
	exe := pack(fixedBuild(hash("exe2")), tsa)
	if d := evidence.DiffFingerprints(base, exe); !reflect.DeepEqual(d, []string{"build"}) || !reflect.DeepEqual(evidence.AttributableChanges(base, exe), d) {
		t.Errorf("executable digest changed: diff %v", d)
	}
	deps := pack(fixedBuild(hash("exe1"), evidence.BuildModule{Path: "example.test/a", Version: "v1.0.1"}), tsa)
	if d := evidence.DiffFingerprints(base, deps); !reflect.DeepEqual(d, []string{"dependencies"}) || !reflect.DeepEqual(evidence.AttributableChanges(base, deps), d) {
		t.Errorf("dependency changed: diff %v", d)
	}
	other := pack(fixedBuild(hash("exe1")), nil) // a new development TSA
	if d := evidence.DiffFingerprints(base, other); !reflect.DeepEqual(d, []string{"tsa"}) || len(evidence.AttributableChanges(base, other)) != 0 {
		t.Errorf("TSA changed: diff %v, attributable %v", d, evidence.AttributableChanges(base, other))
	}

	// The drift tracker, fed these real components, names the build and dependency changes on
	// the event of a finding that appears with them, and nothing for the TSA change.
	for _, c := range []struct {
		cfg  map[string]string
		want []string
	}{{exe, []string{"build"}}, {deps, []string{"dependencies"}}, {other, nil}} {
		tr, err := drift.NewTracker(drift.DefaultPolicy)
		if err != nil {
			t.Fatal(err)
		}
		tr.Observe(drift.Observation{Stream: "s", RunID: "run_1", Verdict: reconcile.Pass, Config: base, Rules: map[string]string{}})
		ev := tr.Observe(drift.Observation{Stream: "s", RunID: "run_2", Verdict: reconcile.Fail, Config: c.cfg,
			Signatures: []string{"COMP-001|c|k||"}, Rules: map[string]string{"COMP-001|c|k||": "COMP-001"}})
		if len(ev) != 1 || !reflect.DeepEqual(ev[0].ConfigChanged, c.want) {
			t.Errorf("drift events %+v, want configChanged %v", ev, c.want)
		}
	}
}

// A pack without build and TSA records (sealed before they existed) has none of the three
// components and its fingerprint is the older formula; V16 passes exactly as before.
func TestPackWithoutBuildAndTSAVerifiesAsBefore(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	dir := copyDir(t, b.dir)
	m := readManifest(t, dir)
	m.Configuration.Build, m.Configuration.TSAIdentity = nil, nil
	fp, err := evidence.ComputeFingerprint(m)
	if err != nil {
		t.Fatal(err)
	}
	m.Fingerprint = fp
	resign(t, dir, b, m)
	for _, c := range []string{"build", "dependencies", "tsa"} {
		if _, ok := fp.Components[c]; ok {
			t.Errorf("component %s present without its record", c)
		}
	}
	rep := evidence.Verify(dir, b.strict())
	c := checkOf(rep, "V16")
	if !rep.OK || !c.OK || strings.Contains(c.Detail, ";") {
		t.Fatalf("V16 %+v; failed %v", c, failed(rep))
	}
}

// Tampering with the build or TSA record is detected by V16: an edit re-signed without
// recomputing the fingerprint, a malformed build record re-signed with a consistent fingerprint,
// and a TSA identity that is not the one plan.tsr shows (re-signed with a consistent fingerprint).
func TestTamperedBuildAndTSADetectedByV16(t *testing.T) {
	b := buildPackAfterSeed(t, sim.DefaultProfile(), nil, nil, fixedSigner(t), withBuild(fixedBuild(hash("exe"))))
	cases := map[string]struct {
		mutate      func(*evidence.Manifest)
		recompute   bool
		wantInV16   string
		onlyFailure bool
	}{
		"executable digest swapped": {func(m *evidence.Manifest) { m.Configuration.Build.ExecutableSHA256 = hash("other") }, false, "components build", true},
		"dependency downgraded":     {func(m *evidence.Manifest) { m.Configuration.Build.Dependencies[0].Version = "v0.9.0" }, false, "components dependencies", true},
		"TSA serial edited":         {func(m *evidence.Manifest) { m.Configuration.TSAIdentity.Serial = "3" }, false, "components tsa", false},
		"build record removed":      {func(m *evidence.Manifest) { m.Configuration.Build = nil }, false, "components build, dependencies", true},
		"setting smuggled in": {func(m *evidence.Manifest) {
			m.Configuration.Build.Settings = append(m.Configuration.Build.Settings, evidence.BuildSetting{Key: "vcs.time", Value: "x"},
				evidence.BuildSetting{Key: "CGO_LDFLAGS", Value: "-L/x"})
		}, true, `"CGO_LDFLAGS" is not one a build record keeps`, true},
		"TSA certificate hash replaced": {func(m *evidence.Manifest) { m.Configuration.TSAIdentity.CertSHA256 = hash("cert") }, true,
			"not the identity plan.tsr shows", true},
		"TSA name changed": {func(m *evidence.Manifest) { m.Configuration.TSAIdentity.Name = "https://tsa.example.test/" }, true,
			"is not the manifest's tsa", true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir := copyDir(t, b.dir)
			m := readManifest(t, dir)
			c.mutate(m)
			if c.recompute {
				fp, err := evidence.ComputeFingerprint(m)
				if err != nil {
					t.Fatal(err)
				}
				m.Fingerprint = fp
			}
			resign(t, dir, b, m)
			rep := evidence.Verify(dir, b.strict())
			v16 := checkOf(rep, "V16")
			if rep.OK || v16.OK || !strings.Contains(v16.Detail, c.wantInV16) {
				t.Fatalf("V16 %+v; failed %v", v16, failed(rep))
			}
			if f := failed(rep); c.onlyFailure && len(f) != 1 {
				t.Errorf("failures beyond V16: %v", f)
			}
		})
	}
}

// plan.tsr replaced by a token of another TSA over the same signature, with both roots trusted:
// the token itself verifies, but the recorded TSA identity no longer matches it, so V16 fails.
func TestPlanTokenFromAnotherTSAFailsV16(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	dir := copyDir(t, b.dir)
	other, err := evidence.NewLocalTSA(clock())
	if err != nil {
		t.Fatal(err)
	}
	env, err := os.ReadFile(filepath.Join(dir, evidence.FilePlanEnvelope))
	if err != nil {
		t.Fatal(err)
	}
	e, err := evidence.UnmarshalEnvelope(env)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := evidence.SignatureBytes(e)
	if err != nil {
		t.Fatal(err)
	}
	d := sha256.Sum256(sig)
	tok, err := other.Timestamp(t.Context(), d[:])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, evidence.FilePlanTimestamp), tok, 0o600); err != nil {
		t.Fatal(err)
	}
	pool, err := evidence.PoolFromPEM(append(append([]byte(nil), b.tsa.RootPEM...), other.RootPEM...))
	if err != nil {
		t.Fatal(err)
	}
	opts := b.strict()
	opts.TSARoots = pool
	rep := evidence.Verify(dir, opts)
	v16 := checkOf(rep, "V16")
	if rep.OK || v16.OK || !strings.Contains(v16.Detail, "not the identity plan.tsr shows") {
		t.Fatalf("V16 %+v; failed %v", v16, failed(rep))
	}
	// The other TSA's token time is also checked against the key history (V17); what matters
	// here is that V16 names the identity mismatch.
	if f := failed(rep); !slices.ContainsFunc(f, func(s string) bool { return strings.HasPrefix(s, "V16") }) {
		t.Errorf("V16 not among the failures %v", f)
	}
}

// manifest.tsr stamped by another TSA certificate than plan.tsr (the TSA renewed its signing
// certificate between the two stamps): V16 passes with a warning that names it.
func TestManifestTokenFromAnotherCertificateWarnsV16(t *testing.T) {
	b := buildPack(t, sim.DefaultProfile(), nil)
	dir := copyDir(t, b.dir)
	other, err := evidence.NewLocalTSA(func() time.Time { return t0.Add(time.Hour) })
	if err != nil {
		t.Fatal(err)
	}
	b2 := b
	b2.tsa = other
	resign(t, dir, b2, readManifest(t, dir))
	pool, err := evidence.PoolFromPEM(append(append([]byte(nil), b.tsa.RootPEM...), other.RootPEM...))
	if err != nil {
		t.Fatal(err)
	}
	opts := b.strict()
	opts.TSARoots = pool
	rep := evidence.Verify(dir, opts)
	v16 := checkOf(rep, "V16")
	if !rep.OK || !v16.OK || !v16.Warning || !strings.Contains(v16.Detail, "manifest.tsr was signed by another TSA certificate") {
		t.Fatalf("V16 %+v; failed %v", v16, failed(rep))
	}
}
