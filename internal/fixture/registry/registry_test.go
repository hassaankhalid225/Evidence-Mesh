package registry_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/filelock"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture/registry"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture/registry/registrytest"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

var ctx = context.Background()

func TestMemoryConformance(t *testing.T) {
	registrytest.Run(t, func(*testing.T) registry.Registry { return registry.NewMemory() })
}

func TestFileConformance(t *testing.T) {
	if !filelock.Supported {
		t.Skip("no file lock on this platform")
	}
	registrytest.Run(t, func(t *testing.T) registry.Registry { return registry.InStore(t.TempDir()) })
}

// Two File values on one path (two processes on one store) see each other's entries, and the
// immutability rule holds across them.
func TestFilePersistsAcrossInstances(t *testing.T) {
	if !filelock.Supported {
		t.Skip("no file lock on this platform")
	}
	dir := t.TempDir()
	a, b := registry.InStore(dir), registry.InStore(dir)
	e := registrytest.Entry("sim-chat-core", "1.0.0", "a")
	if _, created, err := a.Register(ctx, e); err != nil || !created {
		t.Fatal(created, err)
	}
	if got, err := b.Get(ctx, e.Name, e.Version); err != nil || got != e {
		t.Fatalf("second instance: %+v %v", got, err)
	}
	if _, _, err := b.Register(ctx, registrytest.Entry("sim-chat-core", "1.0.0", "b")); !errors.Is(err, registry.ErrImmutable) {
		t.Fatalf("second instance accepted other content: %v", err)
	}
	// Concurrent writers through separate instances lose nothing.
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r := registry.InStore(dir)
			if _, _, err := r.Register(ctx, registrytest.Entry("set-"+string(rune('a'+i)), "1.0.0", "x")); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	if list, err := a.List(ctx); err != nil || len(list) != 17 {
		t.Fatalf("%d entries, want 17: %v", len(list), err)
	}
	info, err := os.Stat(a.Path())
	// Windows has no Unix permission bits: Go uses only the owner-writable bit there (the
	// read-only attribute; `go doc os.Chmod`, Go 1.24.7), so a writable file reads as 0666.
	// Only the mode check is limited to Unix; the concurrency checks above run everywhere.
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Errorf("registry file mode: %v %v", info, err)
	}
}

// A registry file that does not read as valid, unique entries is refused by every operation.
func TestFileFailsClosed(t *testing.T) {
	good := registrytest.Entry("sim-chat-core", "1.0.0", "a")
	line := `{"name":"sim-chat-core","version":"1.0.0","provider":"sim","evidenceType":"mail","sourceHash":"` + good.SourceHash + `","expectedHash":"` + good.ExpectedHash + `"}`
	for name, content := range map[string]string{
		"not JSON":           "hello\n",
		"unknown field":      strings.Replace(line, `"name"`, `"colour":"red","name"`, 1) + "\n",
		"invalid entry":      strings.Replace(line, good.SourceHash, "abc", 1) + "\n",
		"duplicate version":  line + "\n" + strings.Replace(line, good.SourceHash, registrytest.Hash("x"), 1) + "\n",
		"incomplete line":    line,
		"empty line":         line + "\n\n",
		"two values":         line + " {}\n",
		"array":              "[" + line + "]\n",
		"truncated mid-line": line[:40] + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			r := registry.InStore(dir)
			if err := os.WriteFile(r.Path(), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := r.List(ctx); !errors.Is(err, registry.ErrCorrupt) {
				t.Errorf("List: %v, want ErrCorrupt", err)
			}
			if _, err := r.Get(ctx, good.Name, good.Version); !errors.Is(err, registry.ErrCorrupt) {
				t.Errorf("Get: %v", err)
			}
			if filelock.Supported {
				if _, _, err := r.Register(ctx, registrytest.Entry("other", "1.0.0", "b")); err == nil {
					t.Error("Register accepted it")
				}
				if b, _ := os.ReadFile(r.Path()); string(b) != content {
					t.Error("a refused Register rewrote the file")
				}
			}
		})
	}
	// The good line alone reads.
	dir := t.TempDir()
	r := registry.InStore(dir)
	if err := os.WriteFile(r.Path(), []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := r.Get(ctx, good.Name, good.Version); err != nil || got != good {
		t.Fatalf("%+v %v", got, err)
	}
	// A missing file is an empty registry.
	if list, err := registry.InStore(t.TempDir()).List(ctx); err != nil || len(list) != 0 {
		t.Fatalf("missing file: %v %v", list, err)
	}
}

// For takes the registry entry from an expansion: a comment does not change it, a content
// change does.
func TestFor(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "..", "fixtures", "sim", "sim-files-core.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	entry := func(b []byte) registry.Entry {
		t.Helper()
		s, err := fixture.Parse(b)
		if err != nil {
			t.Fatal(err)
		}
		x, err := fixture.Expand(s, sim.Catalogue())
		if err != nil {
			t.Fatal(err)
		}
		return registry.For(x)
	}
	e := entry(src)
	if e.Name != "sim-files-core" || e.Version != "1.0.0" || e.Provider != "sim" || e.EvidenceType == "" || registry.Validate(e) != nil {
		t.Fatalf("%+v", e)
	}
	if entry(append([]byte("# comment\n"), src...)) != e {
		t.Error("a comment changed the entry")
	}
	changed := entry([]byte(strings.Replace(string(src), "seed:", "seed: 1\n  # was:\n  #seed:", 1)))
	if changed.SourceHash == e.SourceHash || changed.Name != e.Name || changed.Version != e.Version {
		t.Errorf("a changed seed kept the source hash: %+v", changed)
	}
	r := registry.NewMemory()
	if _, _, err := r.Register(ctx, e); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.Register(ctx, changed); !errors.Is(err, registry.ErrImmutable) {
		t.Errorf("changed content under the same version: %v", err)
	}
}
