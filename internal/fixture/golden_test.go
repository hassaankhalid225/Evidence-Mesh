package fixture_test

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/gmail"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/m365"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/slack"
)

// fixturesRoot is the repository's fixtures/ directory.
var fixturesRoot = filepath.Join("..", "..", "fixtures")

// shippedFixtureFiles returns every fixture set file under fixtures/ (recursively, probes
// included), sorted: every *.yaml or *.yml whose top-level kind is FixtureSet. Other documents
// there (schedules, watch sources) are skipped by their kind, never by their directory, so a new
// fixture directory is covered without editing a list.
func shippedFixtureFiles(t *testing.T) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(fixturesRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || (!strings.HasSuffix(p, ".yaml") && !strings.HasSuffix(p, ".yml")) {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		var head struct {
			Kind string `yaml:"kind"`
		}
		if err := yaml.Unmarshal(b, &head); err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		if head.Kind == "FixtureSet" {
			out = append(out, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	if len(out) < 13 {
		t.Fatalf("only %d fixture sets found under %s", len(out), fixturesRoot)
	}
	return out
}

// catalogues maps metadata.provider to the provider's kind catalogue.
var catalogues = map[string]func() model.Catalogue{
	"sim": sim.Catalogue, m365.Name: m365.Catalogue, slack.Name: slack.Catalogue, gmail.Name: gmail.Catalogue,
}

func expandShipped(t *testing.T, s *fixture.Set) *fixture.Expanded {
	t.Helper()
	cat, ok := catalogues[s.Metadata.Provider]
	if !ok {
		t.Fatalf("%s: no catalogue for provider %q", s.Metadata.Name, s.Metadata.Provider)
	}
	x, err := fixture.Expand(s, cat())
	if err != nil {
		t.Fatalf("%s: %v", s.Metadata.Name, err)
	}
	return x
}

// golden pins one shipped fixture set version (PRD FR-FIX-01, FR-FIX-03).
type golden struct {
	version      string
	sourceHash   string // SHA-256 of the canonical JSON of the parsed set: its content
	expectedHash string // SHA-256 of the expanded expected state
	items, steps int
}

// Golden hashes of every shipped fixture set, simulator, provider and probe sets alike. They pin
// the content of each version (sourceHash) and the expansion algorithm (expectedHash:
// generators, markers, lifecycle folding, catalogue defaults, canonical JSON). If you
// intentionally change a fixture file you MUST bump its metadata.version and add the new pin
// here; if this fails without a fixture change, expansion is no longer deterministic or
// backwards compatible. CI runs this test on several operating systems and architectures
// (.github/workflows/ci.yml, job fixture-golden), so the same version expands byte-identically
// everywhere.
var goldenSets = map[string]golden{
	// Simulator sets (fixtures/sim).
	"sim-chat-core":  {"1.0.0", "ae843708e55c82a12ab6a19b797172c381fe6ccbeab5e913df6c9e6eb0bb9258", "1b70f8fa9b420ec560afbc4af8867c59125354a28262345e08b7dc3e8c87b233", 65, 75},
	"sim-files-core": {"1.0.0", "faf778c7844697cf6f8d4280252288bae3caeed374cda5b4307f447e00bd0602", "6e8305cec0d31387d53955fb1afad467840e39024c6a26e91ad7565503df6dcf", 5, 13},
	"sim-mail-core":  {"1.0.0", "443e47cbb836a4e5e63d8fc5f8094f9c58e575c775e3ac388df4a5fe219caa83", "0f2877c2abd43e3afa95f2707d817052f73770a14f94b6668de1c8ebfdcfb1b2", 209, 219},
	// Canary sets (fixtures/canary, PRD F-DRF-06): small sets run more often than the full ones.
	"sim-chat-canary": {"1.0.0", "1e6820c142fa087f487e52a97705bbfd9cef775f4b1b3b91264491e1490467de", "77709fee4438b97cb1631e9d37ba36decfc8293f80eb59cf166c4c7dccdf1f79", 5, 11},
	"sim-mail-canary": {"1.0.0", "e49b11507dc1a2d2191e217f504507a422ac810d0b15cea2a89b0e155b48939e", "8e341df1e88dcdfc245ed12cedaed5e49d5ed25f859eda4edbd523d7fe23ca29", 13, 18},
	// Provider sets (fixtures/m365, fixtures/slack, fixtures/gmail).
	"m365-mail-core":      {"1.0.0", "5742715aee4de012005b712d24c4b39af324d84fc2d5cfeafd2c1c61fe7d1e6a", "0d25a54080f6c3fa0afdaf50477fe806c0354434067b2972cb612251c530d272", 22, 31},
	"slack-messages-core": {"1.0.0", "d1aa93fb90f66c390111ec57dca8b31f9b8e85e3b3858e0261fc9d7555f8a050", "c574d486fb5514d81e4c5f3589584fb8d57bbd583ab8c8e6f992f48567949254", 27, 37},
	"gmail-messages-core": {"1.0.0", "d9f14cbc5e5e044690c04f56c6965ba584b471943d75fa303302243c6725f440", "1436efb6f2bb560ffe4c436e096f43172e81b947770d68f891adfa66189eb069", 24, 34},
	// Silent-cap probe sets (fixtures/probes).
	"sim-chat-listing-cap":               {"1.0.0", "c811a8b8fcb38a65380126f613e52f5241e21ad32f9fa1b2b8019a9572155d2b", "8218062c266313b12f1e705b949856d775bb9516004bafa3b0a5d06f7ee04742", 75, 78},
	"m365-mail-cap-delta-filter":         {"1.0.0", "f49577de5fd27948547c05ff41477c6f720b358a9ad879bb8609f79b95cf08ad", "5166f039f42498ee26048aed91f474439836813a2c67b9012fc6369431c854c3", 15000, 15003},
	"m365-mail-cap-list-top":             {"1.0.0", "bc61ebfa6106f948ee88bb031b540c13b4178e07c7c544e5a8f54f137c40430a", "bcf79f8385227456db990672716c2f1dbb564bea83d6db3c9be75011f2cbbcb6", 3000, 3003},
	"m365-mail-cap-search":               {"1.0.0", "7882a40a35ecdbcb3f0b6a91353dcc686fe6371a0b9fcb90c564704abe8912dc", "7b4a28af4a89abe4494c0bda27dfac1b103640d7a841fda4702105af24b4e2c4", 3000, 3003},
	"slack-messages-cap-history-limit":   {"1.0.0", "a56684df49d9052854d29f9438e368b1901c0ebe8e1be5b6246736e574649440", "97b64deae6cc798994c35eef6dceb9a247c6d2bc8bd464e894c745679de7f40f", 2997, 3000},
	"slack-messages-cap-non-marketplace": {"1.0.0", "bc0aa06bff3be9f8f261622560645771e2f30dfe520f4896aabfff8a8ff3b1de", "c9fbdfbe8b285388be1b788b203d87959125b628f33377666ef3f2817c4d5ced", 45, 48},
	"gmail-messages-cap-list":            {"1.0.0", "5e8a0116dec06f14a433ff10de16b3c53e8bfb56f9fc69062f2a0737438cad24", "f133c72eecfc7ea24ad7fd5ab3507fdc46ffc468b8f76dccb9c62b9eb26a9078", 1500, 1503},
}

// checkGolden compares one expanded set with its pin. A set whose content changed without a new
// metadata.version fails here (FR-FIX-03), and so does a set that expands differently (FR-FIX-01).
func checkGolden(s *fixture.Set, x *fixture.Expanded) error {
	g, ok := goldenSets[s.Metadata.Name]
	switch {
	case !ok:
		return fmt.Errorf("%s: no golden pin; add one", s.Metadata.Name)
	case s.Metadata.Version != g.version:
		return fmt.Errorf("%s: version %s, pinned %s: add a pin for the new version", s.Metadata.Name, s.Metadata.Version, g.version)
	case x.SourceHash != g.sourceHash:
		return fmt.Errorf("%s %s: content hash %s, pinned %s: a changed fixture needs a new metadata.version",
			s.Metadata.Name, s.Metadata.Version, x.SourceHash, g.sourceHash)
	case x.ExpectedHash != g.expectedHash || len(x.Items) != g.items || len(x.Steps) != g.steps:
		return fmt.Errorf("%s %s: expected hash %s items %d steps %d; pinned %s %d %d (expansion is not deterministic or not backwards compatible)",
			s.Metadata.Name, s.Metadata.Version, x.ExpectedHash, len(x.Items), len(x.Steps), g.expectedHash, g.items, g.steps)
	}
	return nil
}

func TestGoldenExpectedHashes(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range shippedFixtureFiles(t) {
		s, err := fixture.LoadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if seen[s.Metadata.Name] {
			t.Errorf("%s: two shipped files name fixture set %s", p, s.Metadata.Name)
		}
		seen[s.Metadata.Name] = true
		if err := checkGolden(s, expandShipped(t, s)); err != nil {
			t.Error(err)
		}
	}
	for name := range goldenSets {
		if !seen[name] {
			t.Errorf("golden pin for %s, but no shipped file defines it", name)
		}
	}
}

// Negative: a one-character content change that keeps the version is caught, and so is a version
// bump without a new pin. A comment-only change is not a content change.
func TestGoldenDetectsUnversionedChange(t *testing.T) {
	for _, name := range []string{"m365-mail-core", "slack-messages-core", "gmail-messages-core"} {
		t.Run(name, func(t *testing.T) {
			var path string
			for _, p := range shippedFixtureFiles(t) {
				if strings.HasPrefix(filepath.Base(p), name+".") {
					path = p
				}
			}
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			load := func(src string) *fixture.Set {
				t.Helper()
				s, err := fixture.Parse([]byte(src))
				if err != nil {
					t.Fatal(err)
				}
				return s
			}
			orig := string(b)
			if s := load("# a comment\n" + orig); checkGolden(s, expandShipped(t, s)) != nil {
				t.Error("a comment changed the content hash")
			}
			i := strings.Index(orig, "subject: ")
			if i < 0 {
				i = strings.Index(orig, "text: ")
			}
			if i < 0 {
				t.Fatal("no subject or text field to change")
			}
			nl := strings.IndexByte(orig[i:], '\n')
			line := orig[i : i+nl]
			changed := strings.Replace(orig, line, line[:len(line)-1]+"X"+line[len(line)-1:], 1)
			if s := load(changed); checkGolden(s, expandShipped(t, s)) == nil {
				t.Error("an item change without a version bump passed the golden check")
			} else if err := checkGolden(s, expandShipped(t, s)); !strings.Contains(err.Error(), "needs a new metadata.version") {
				t.Errorf("error %v", err)
			}
			bumped := strings.Replace(orig, "version: 1.0.0", "version: 1.0.1", 1)
			if s := load(bumped); checkGolden(s, expandShipped(t, s)) == nil {
				t.Error("a version without a pin passed the golden check")
			}
		})
	}
}
