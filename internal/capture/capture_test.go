package capture

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func testStore(t *testing.T, s Store) {
	t.Helper()
	d, err := s.Put([]byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	if d != "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824" {
		t.Fatalf("digest %s", d)
	}
	if d2, _ := s.Put([]byte("hello")); d2 != d {
		t.Fatal("idempotent put")
	}
	b, err := s.Get(d)
	if err != nil || string(b) != "hello" {
		t.Fatalf("get: %v %q", err, b)
	}
	if _, err := s.Get(Digest([]byte("missing"))); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	l, _ := s.List()
	if len(l) != 1 || l[0] != d {
		t.Fatalf("list %v", l)
	}
}

func TestMemory(t *testing.T) { testStore(t, NewMemory()) }

func TestDir(t *testing.T) {
	dir := Dir{Root: t.TempDir()}
	testStore(t, dir)
	// Tamper detection: overwrite stored bytes.
	d := Digest([]byte("hello"))
	p := filepath.Join(dir.Root, d[:2], d)
	_ = os.Chmod(p, 0o600)
	if err := os.WriteFile(p, []byte("HELLO"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := dir.Get(d); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("want ErrCorrupt, got %v", err)
	}
	if _, err := dir.Get("../../etc/passwd"); err == nil {
		t.Fatal("path traversal must be rejected")
	}
}
