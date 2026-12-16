// Package registrytest is the conformance suite every fixture registry implementation passes
// (registry.Memory, registry.File, pgregistry), so they behave identically.
package registrytest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/fixture/registry"
)

// Factory returns a new, empty registry for one test case.
type Factory func(t *testing.T) registry.Registry

// Hash returns a deterministic SHA-256 hex for test entries.
func Hash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// Entry returns a valid entry whose hashes derive from content.
func Entry(name, version, content string) registry.Entry {
	return registry.Entry{Name: name, Version: version, Provider: "sim", EvidenceType: "mail",
		SourceHash: Hash("source " + content), ExpectedHash: Hash("expected " + content)}
}

var ctx = context.Background()

// Run runs every conformance case against registries made by f.
func Run(t *testing.T, f Factory) {
	t.Run("RegisterNewAndIdempotent", func(t *testing.T) { registerNewAndIdempotent(t, f(t)) })
	t.Run("ImmutableOnOtherContent", func(t *testing.T) { immutable(t, f(t)) })
	t.Run("GetAndNotFound", func(t *testing.T) { getAndNotFound(t, f(t)) })
	t.Run("ListOrder", func(t *testing.T) { listOrder(t, f(t)) })
	t.Run("RefusesInvalid", func(t *testing.T) { refusesInvalid(t, f(t)) })
	t.Run("ConcurrentRegistration", func(t *testing.T) { concurrent(t, f(t)) })
}

func registerNewAndIdempotent(t *testing.T, r registry.Registry) {
	e := Entry("sim-mail-core", "1.0.0", "a")
	got, created, err := r.Register(ctx, e)
	if err != nil || !created || got != e {
		t.Fatalf("first registration: %+v %v %v", got, created, err)
	}
	for i := 0; i < 2; i++ {
		got, created, err = r.Register(ctx, e)
		if err != nil || created || got != e {
			t.Fatalf("same content again: %+v %v %v", got, created, err)
		}
	}
	other := Entry("sim-mail-core", "1.0.1", "b")
	if _, created, err := r.Register(ctx, other); err != nil || !created {
		t.Fatalf("a new version: %v %v", created, err)
	}
	list, err := r.List(ctx)
	if err != nil || !reflect.DeepEqual(list, []registry.Entry{e, other}) {
		t.Fatalf("list %+v %v", list, err)
	}
}

func immutable(t *testing.T, r registry.Registry) {
	e := Entry("slack-messages-core", "1.0.0", "a")
	if _, _, err := r.Register(ctx, e); err != nil {
		t.Fatal(err)
	}
	changes := map[string]func(registry.Entry) registry.Entry{
		"content":       func(x registry.Entry) registry.Entry { x.SourceHash = Hash("other"); return x },
		"expectation":   func(x registry.Entry) registry.Entry { x.ExpectedHash = Hash("other"); return x },
		"provider":      func(x registry.Entry) registry.Entry { x.Provider = "slack"; return x },
		"evidence type": func(x registry.Entry) registry.Entry { x.EvidenceType = "chat"; return x },
	}
	for name, change := range changes {
		offered := change(e)
		got, created, err := r.Register(ctx, offered)
		var ie *registry.ImmutableError
		if created || !errors.Is(err, registry.ErrImmutable) || !errors.As(err, &ie) {
			t.Fatalf("%s changed: created %v err %v", name, created, err)
		}
		if got != e || ie.Registered != e || ie.Offered != offered {
			t.Errorf("%s changed: returned %+v, error %+v", name, got, ie)
		}
		if !strings.HasPrefix(err.Error(), "immutable: fixture set slack-messages-core@1.0.0 ") || !strings.Contains(err.Error(), "new metadata.version") {
			t.Errorf("%s changed: message %q", name, err)
		}
	}
	if got, err := r.Get(ctx, e.Name, e.Version); err != nil || got != e {
		t.Errorf("a refused registration changed the entry: %+v %v", got, err)
	}
	if list, err := r.List(ctx); err != nil || len(list) != 1 {
		t.Errorf("a refused registration added an entry: %+v %v", list, err)
	}
}

func getAndNotFound(t *testing.T, r registry.Registry) {
	e := Entry("gmail-messages-core", "2.3.4", "a")
	if _, err := r.Get(ctx, e.Name, e.Version); !errors.Is(err, registry.ErrNotFound) {
		t.Fatalf("empty registry: %v", err)
	}
	if _, _, err := r.Register(ctx, e); err != nil {
		t.Fatal(err)
	}
	if got, err := r.Get(ctx, e.Name, e.Version); err != nil || got != e {
		t.Fatalf("get: %+v %v", got, err)
	}
	for _, nv := range [][2]string{{e.Name, "2.3.5"}, {"gmail-messages", e.Version}, {"", ""}, {e.Name + "@2", "3.4"}} {
		if _, err := r.Get(ctx, nv[0], nv[1]); !errors.Is(err, registry.ErrNotFound) {
			t.Errorf("get %v: %v", nv, err)
		}
	}
}

func listOrder(t *testing.T, r registry.Registry) {
	if list, err := r.List(ctx); err != nil || len(list) != 0 {
		t.Fatalf("empty list: %+v %v", list, err)
	}
	// Registered out of order; listed by name, then version number.
	for _, nv := range [][2]string{{"b-set", "1.10.0"}, {"a-set", "2.0.0"}, {"b-set", "1.9.0"}, {"b-set", "1.9.10"}, {"b-set", "1.9.2"}, {"a-set", "10.0.0"}} {
		if _, _, err := r.Register(ctx, Entry(nv[0], nv[1], nv[0]+nv[1])); err != nil {
			t.Fatal(err)
		}
	}
	list, err := r.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, e := range list {
		ids = append(ids, e.ID())
	}
	want := "a-set@2.0.0 a-set@10.0.0 b-set@1.9.0 b-set@1.9.2 b-set@1.9.10 b-set@1.10.0"
	if strings.Join(ids, " ") != want {
		t.Errorf("order %v, want %s", ids, want)
	}
}

func refusesInvalid(t *testing.T, r registry.Registry) {
	good := Entry("valid-set", "1.0.0", "a")
	for name, e := range map[string]registry.Entry{
		"empty name":        func() registry.Entry { x := good; x.Name = ""; return x }(),
		"upper-case name":   func() registry.Entry { x := good; x.Name = "Valid"; return x }(),
		"name with @":       func() registry.Entry { x := good; x.Name = "a@b"; return x }(),
		"version v1":        func() registry.Entry { x := good; x.Version = "v1"; return x }(),
		"two-part version":  func() registry.Entry { x := good; x.Version = "1.0"; return x }(),
		"short hash":        func() registry.Entry { x := good; x.SourceHash = "abc"; return x }(),
		"upper-case hash":   func() registry.Entry { x := good; x.ExpectedHash = strings.ToUpper(x.ExpectedHash); return x }(),
		"no provider":       func() registry.Entry { x := good; x.Provider = ""; return x }(),
		"control character": func() registry.Entry { x := good; x.EvidenceType = "mail\n"; return x }(),
	} {
		if _, created, err := r.Register(ctx, e); created || !errors.Is(err, registry.ErrInvalid) {
			t.Errorf("%s: created %v err %v", name, created, err)
		}
	}
	if list, err := r.List(ctx); err != nil || len(list) != 0 {
		t.Errorf("invalid entries were stored: %+v %v", list, err)
	}
}

// Many writers race to register one version with different content: exactly one content wins,
// every other writer is refused as immutable or (same content) told it exists.
func concurrent(t *testing.T, r registry.Registry) {
	const writers = 12
	var wg sync.WaitGroup
	results := make([]struct {
		created bool
		err     error
	}, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, results[i].created, results[i].err = r.Register(ctx, Entry("race-set", "1.0.0", fmt.Sprint(i%3)))
		}(i)
	}
	wg.Wait()
	stored, err := r.Get(ctx, "race-set", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	created := 0
	for i, res := range results {
		mine := Entry("race-set", "1.0.0", fmt.Sprint(i%3))
		switch {
		case res.created:
			created++
			if mine != stored {
				t.Errorf("writer %d created, but %+v is stored", i, stored)
			}
		case mine == stored:
			if res.err != nil {
				t.Errorf("writer %d with the stored content: %v", i, res.err)
			}
		default:
			if !errors.Is(res.err, registry.ErrImmutable) {
				t.Errorf("writer %d with other content: %v", i, res.err)
			}
		}
	}
	if created != 1 {
		t.Errorf("%d writers created the entry, want 1", created)
	}
}
