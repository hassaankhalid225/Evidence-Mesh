package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
)

// F-EVD-10: the key history page shows the history this server verifies packs with, checked on
// the request against the independently obtained root key and TSA root, and serves its bytes.
func TestKeyHistory(t *testing.T) {
	ts := newTestStore(t)
	s := newServer(t, ts.root, Options{})
	file, err := os.ReadFile(filepath.Join(ts.root, DirStoreKeys, FileStoreHistory))
	if err != nil {
		t.Fatal(err)
	}
	kh := decode[KeyHistoryResponse](t, get(t, s, "/api/v1/keys/history"))
	sum := sha256.Sum256(file)
	if kh.State != keyHistVerified || kh.Source != "store" || kh.Trust.PublisherKey != "store" || kh.Trust.TSARoot != "store" ||
		kh.SHA256 != hex.EncodeToString(sum[:]) || kh.Bytes != len(file) {
		t.Fatalf("history %+v", kh)
	}
	// The same outcome as the verifier's own evaluation of the same bytes.
	want, log, err := evidence.EvaluateKeyHistoryLog(file, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if kh.Root != want.Root || kh.Head != want.Head || kh.Events != want.Events || len(kh.Keys) != len(want.Keys) || len(kh.Log) != len(log) {
		t.Fatalf("history %+v, verifier %+v", kh, want)
	}
	if kh.Keys[0].KeyID != want.Root || !kh.Keys[0].Root || kh.Keys[0].Status == "" {
		t.Fatalf("first key %+v", kh.Keys[0])
	}
	if pub, err := base64.StdEncoding.DecodeString(kh.Keys[0].PublicKey); err != nil || evidence.KeyID(pub) != kh.Keys[0].KeyID {
		t.Fatalf("public key of %s does not give its ID", kh.Keys[0].KeyID)
	}
	for i, l := range kh.Log {
		if l.Seq != i || l.Type != string(log[i].Event.Type) || l.Signer != log[i].Signer || l.PayloadSHA256 != log[i].PayloadSHA256 || !l.Counted {
			t.Fatalf("log %d = %+v", i, l)
		}
	}
	if kh.Log[0].Type != "add" || kh.Log[len(kh.Log)-1].PayloadSHA256 != kh.Head {
		t.Fatalf("log %+v head %s", kh.Log, kh.Head)
	}

	// The raw file: exact bytes, attachment, ETag and Repr-Digest.
	rec := get(t, s, "/api/v1/keys/history.jsonl")
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), file) || rec.Header().Get("Content-Type") != mediaOctetStream ||
		rec.Header().Get("Content-Disposition") != `attachment; filename="history.jsonl"` ||
		rec.Header().Get(headerReprDigest) != "sha-256=:"+base64.StdEncoding.EncodeToString(sum[:])+":" {
		t.Fatalf("download %d %v", rec.Code, rec.Header())
	}

	// Trust read from the store is named as the same trust domain as the history, never as independent.
	if !strings.Contains(kh.Detail, "same trust domain") || strings.Contains(kh.Detail, "independent of the store") {
		t.Errorf("store trust detail: %q", kh.Detail)
	}

	// Supplied by the operator: that history, named as such.
	op := newServer(t, ts.root, Options{KeyHistory: file})
	if kh := decode[KeyHistoryResponse](t, get(t, op, "/api/v1/keys/history")); kh.Source != "operator" || kh.State != keyHistVerified {
		t.Fatalf("operator history %+v", kh)
	}
	// Operator-supplied root key and TSA root: the detail says they are independent of the store.
	keys := filepath.Join(ts.root, DirStoreKeys)
	rootPEM, err := os.ReadFile(filepath.Join(keys, FileStoreRootKey))
	if err != nil {
		t.Fatal(err)
	}
	tsaPEM, err := os.ReadFile(filepath.Join(keys, FileStoreTSARoot))
	if err != nil {
		t.Fatal(err)
	}
	ind := newServer(t, ts.root, Options{TrustedKeysPEM: [][]byte{rootPEM}, TSARootsPEM: [][]byte{tsaPEM}})
	if kh := decode[KeyHistoryResponse](t, get(t, ind, "/api/v1/keys/history")); kh.State != keyHistVerified ||
		kh.Trust.PublisherKey != "operator" || kh.Trust.TSARoot != "operator" || !strings.Contains(kh.Detail, "independent of the store") {
		t.Fatalf("operator trust %+v", kh)
	}
}

func TestKeyHistoryStates(t *testing.T) {
	ts := newTestStore(t)
	keys := func(root string) string { return filepath.Join(root, DirStoreKeys) }

	noRoot := copyStore(t, ts.root)
	if err := os.Remove(filepath.Join(keys(noRoot), FileStoreRootKey)); err != nil {
		t.Fatal(err)
	}
	kh := decode[KeyHistoryResponse](t, get(t, newServer(t, noRoot, Options{}), "/api/v1/keys/history"))
	if kh.State != keyHistIntegrityOnly || !strings.Contains(kh.Detail, "root key") || len(kh.Keys) == 0 {
		t.Fatalf("no root key: %+v", kh)
	}

	noTSA := copyStore(t, ts.root)
	if err := os.Remove(filepath.Join(keys(noTSA), FileStoreTSARoot)); err != nil {
		t.Fatal(err)
	}
	kh = decode[KeyHistoryResponse](t, get(t, newServer(t, noTSA, Options{}), "/api/v1/keys/history"))
	if kh.State != keyHistIntegrityOnly || !strings.Contains(kh.Detail, "TSA root") {
		t.Fatalf("no TSA root: %+v", kh)
	}

	none := copyStore(t, ts.root)
	if err := os.Remove(filepath.Join(keys(none), FileStoreHistory)); err != nil {
		t.Fatal(err)
	}
	sNone := newServer(t, none, Options{})
	kh = decode[KeyHistoryResponse](t, get(t, sNone, "/api/v1/keys/history"))
	if kh.State != keyHistNotConfigured || kh.Source != "none" || len(kh.Keys) != 0 || len(kh.Log) != 0 || kh.SHA256 != "" {
		t.Fatalf("no history: %+v", kh)
	}
	problem(t, get(t, sNone, "/api/v1/keys/history.jsonl"), http.StatusNotFound, ProblemNotFound)

	broken := copyStore(t, ts.root)
	flipByte(t, filepath.Join(keys(broken), FileStoreHistory), `"payload":"`)
	sBroken := newServer(t, broken, Options{})
	kh = decode[KeyHistoryResponse](t, get(t, sBroken, "/api/v1/keys/history"))
	if kh.State != keyHistUnverified || len(kh.Keys) != 0 || len(kh.Log) != 0 || !strings.Contains(kh.Detail, "does not verify") ||
		strings.Contains(kh.Detail, broken) {
		t.Fatalf("broken history: %+v", kh)
	}
	problem(t, get(t, sBroken, "/api/v1/keys/history.jsonl"), http.StatusServiceUnavailable, ProblemTrustUnavailable)

	// A root key that is not the history's root: not authorship, so not shown as verified.
	other := copyStore(t, ts.root)
	_, pub := newKey(t)
	if err := os.WriteFile(filepath.Join(keys(other), FileStoreRootKey), pub, 0o600); err != nil {
		t.Fatal(err)
	}
	kh = decode[KeyHistoryResponse](t, get(t, newServer(t, other, Options{}), "/api/v1/keys/history"))
	if kh.State != keyHistUnverified || !strings.Contains(kh.Detail, "not an independently supplied key") {
		t.Fatalf("foreign root key: %+v", kh)
	}
}

// newKey returns a fresh key pair's signer and public key PEM.
func newKey(t *testing.T) (*evidence.FileSigner, []byte) {
	t.Helper()
	s, err := evidence.GenerateKey(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pub, err := evidence.PublicKeyPEM(s.Public())
	if err != nil {
		t.Fatal(err)
	}
	return s, pub
}
