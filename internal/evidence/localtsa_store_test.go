package evidence

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadOrCreateLocalTSAPersists(t *testing.T) {
	dir := t.TempDir()
	a, err := LoadOrCreateLocalTSA(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := LoadOrCreateLocalTSA(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.RootPEM, b.RootPEM) {
		t.Fatal("reloaded TSA has a different root")
	}
	digest := sha256.Sum256([]byte("x"))
	tok, err := b.Timestamp(context.Background(), digest[:])
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(a.RootPEM)
	if _, err := VerifyToken(tok, []byte("x"), pool); err != nil {
		t.Fatalf("token from reloaded TSA does not chain to original root: %v", err)
	}
	// An incomplete store is refused rather than silently replaced.
	if err := os.Remove(filepath.Join(dir, localTSAKeyFile)); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateLocalTSA(dir, nil); err == nil {
		t.Fatal("incomplete TSA store accepted")
	}
	if st, err := os.Stat(filepath.Join(dir, localTSACertFile)); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("cert perms: %v %v", st, err)
	}
}
