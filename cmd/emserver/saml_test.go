package main

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/samlsp/samltest"
)

// samlFiles writes a test IdP's metadata, an SP key (PKCS #8) and certificate and a roles file.
func samlFiles(t *testing.T) (dir, metadata, key, cert, roles string, idp *samltest.IdP) {
	t.Helper()
	dir = t.TempDir()
	idp, err := samltest.New("https://idp.example/saml", "https://idp.example/saml/sso")
	if err != nil {
		t.Fatal(err)
	}
	sp, err := samltest.NewKeyPair("em test SP")
	if err != nil {
		t.Fatal(err)
	}
	keyPEM, certPEM, err := sp.PEM()
	if err != nil {
		t.Fatal(err)
	}
	metadata, key, cert, roles = filepath.Join(dir, "idp.xml"), filepath.Join(dir, "sp.key"), filepath.Join(dir, "sp.crt"), filepath.Join(dir, "roles.json")
	for f, b := range map[string][]byte{metadata: idp.Metadata(), key: keyPEM, cert: certPEM,
		roles: []byte(`{"version":1,"people":[{"subject":"saml:alice@example.com","role":"Owner"}]}`)} {
		if err := os.WriteFile(f, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir, metadata, key, cert, roles, idp
}

func TestSAMLFlagErrors(t *testing.T) {
	dir, metadata, key, cert, roles, _ := samlFiles(t)
	notPEM := filepath.Join(dir, "x.pem")
	if err := os.WriteFile(notPEM, []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	ecKey := filepath.Join(dir, "ec.key")
	if err := os.WriteFile(ecKey, []byte("-----BEGIN EC PRIVATE KEY-----\nAAAA\n-----END EC PRIVATE KEY-----\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	acs := "http://127.0.0.1:8080/auth/saml/acs"
	base := func(extra ...string) []string {
		return append([]string{"--store", dir, "--addr", "127.0.0.1:0", "--saml-idp-metadata", metadata, "--saml-acs-url", acs,
			"--saml-sp-key", key, "--saml-sp-cert", cert}, extra...)
	}
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"stray flag":       {[]string{"--store", dir, "--saml-acs-url", acs}, "--saml-acs-url given without --saml-idp-metadata"},
		"no key":           {[]string{"--store", dir, "--saml-idp-metadata", metadata, "--saml-acs-url", acs}, "needs --saml-acs-url, --saml-sp-key and --saml-sp-cert"},
		"acs path":         {append(base("--roles", roles), "--saml-acs-url", "http://127.0.0.1:8080/acs"), "must end in /auth/saml/acs"},
		"no roles":         {base(), "--saml-idp-metadata needs --roles"},
		"metadata missing": {append(base("--roles", roles), "--saml-idp-metadata", filepath.Join(dir, "nope.xml")), "--saml-idp-metadata"},
		"metadata http":    {append(base("--roles", roles), "--saml-idp-metadata", "http://idp.example/md"), "--saml-idp-metadata"},
		"metadata bad":     {append(base("--roles", roles), "--saml-idp-metadata", notPEM), "IdP metadata"},
		"key not pem":      {append(base("--roles", roles), "--saml-sp-key", notPEM), "not a PEM file"},
		"key not rsa":      {append(base("--roles", roles), "--saml-sp-key", ecKey), "is not a private key"},
		"key missing":      {append(base("--roles", roles), "--saml-sp-key", filepath.Join(dir, "nope")), "--saml-sp-key"},
		"cert not pem":     {append(base("--roles", roles), "--saml-sp-cert", notPEM), "not a PEM CERTIFICATE"},
		"cert is the key":  {append(base("--roles", roles), "--saml-sp-cert", key), "not a PEM CERTIFICATE"},
		"proxy and saml":   {base("--roles", roles, "--no-auth-behind-proxy"), "cannot be combined"},
	} {
		var stderr bytes.Buffer
		code := run(context.Background(), c.args, io.Discard, &stderr, nil)
		if code != 2 || !strings.Contains(stderr.String(), c.want) {
			t.Errorf("%s: exit %d, stderr %q (want %q)", name, code, stderr.String(), c.want)
		}
		if strings.Contains(stderr.String(), "-----BEGIN") {
			t.Errorf("%s: key printed", name)
		}
	}
}

func TestServeWithSAML(t *testing.T) {
	dir, metadata, key, cert, roles, idp := samlFiles(t)
	// A PKCS #1 key works too, and a key file others can read is reported.
	keyPEM, err := os.ReadFile(key)
	if err != nil {
		t.Fatal(err)
	}
	blk, _ := pem.Decode(keyPEM)
	k8, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	pkcs1 := filepath.Join(dir, "sp1.key")
	if err := os.WriteFile(pkcs1, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k8.(*rsa.PrivateKey))}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(pkcs1, 0o644); err != nil { //nolint:gosec // the test checks that a readable key file is reported
		t.Fatal(err)
	}
	// The metadata is fetched from a loopback URL.
	mdSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(idp.Metadata()) }))
	defer mdSrv.Close()
	for _, c := range []struct{ md, key string }{{metadata, key}, {mdSrv.URL + "/md", pkcs1}} {
		addr, stop, logs := start(t, "--store", dir, "--addr", "127.0.0.1:0", "--roles", roles, "--saml-idp-metadata", c.md,
			"--saml-acs-url", "http://127.0.0.1:8080/auth/saml/acs", "--saml-sp-key", c.key, "--saml-sp-cert", cert)
		client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		for path, want := range map[string]int{"/api/v1/health": 200, "/api/v1/streams": 401, "/auth/saml/metadata": 200,
			"/auth/saml/login": 302, "/api/v1/auth/methods": 200, "/auth/login": 404} {
			resp, err := client.Get("http://" + addr + path)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != want {
				t.Errorf("%s: %d, want %d", path, resp.StatusCode, want)
			}
			if path == "/auth/saml/login" && !strings.HasPrefix(resp.Header.Get("Location"), "https://idp.example/saml/sso?SAMLRequest=") {
				t.Errorf("login redirect: %s", resp.Header.Get("Location"))
			}
		}
		if code := stop(); code != 0 {
			t.Fatalf("exit %d", code)
		}
		l := logs.String()
		if !strings.Contains(l, "auth=saml") || !strings.Contains(l, "SAML sign-in enabled") ||
			!strings.Contains(l, "http://127.0.0.1:8080/auth/saml/metadata") || strings.Contains(l, "PRIVATE KEY") {
			t.Fatalf("log: %s", l)
		}
		if c.key == pkcs1 && !strings.Contains(l, "can be read by other users") {
			t.Fatalf("no key permission warning: %s", l)
		}
	}
}

func TestTrustedProxyFlag(t *testing.T) {
	dir := t.TempDir()
	for _, bad := range []string{"nonsense", "10.0.0.0/33", "10.0.0.1:80"} {
		var stderr bytes.Buffer
		if code := run(context.Background(), []string{"--store", dir, "--trusted-proxy", bad}, io.Discard, &stderr, nil); code != 2 ||
			!strings.Contains(stderr.String(), "--trusted-proxy") {
			t.Errorf("%s: exit %d: %s", bad, code, stderr.String())
		}
	}
	for v, want := range map[string]string{"10.1.2.3": "10.1.2.3/32", "10.1.2.3/8": "10.0.0.0/8", "::ffff:10.0.0.1": "10.0.0.1/32", "fd00::/8": "fd00::/8"} {
		p, err := parseTrustedProxy(v)
		if err != nil || p.String() != want {
			t.Errorf("%s: %v %v", v, p, err)
		}
	}
	_, stop, _ := start(t, "--store", dir, "--addr", "127.0.0.1:0", "--trusted-proxy", "127.0.0.1", "--trusted-proxy", "10.0.0.0/8")
	if code := stop(); code != 0 {
		t.Fatalf("exit %d", code)
	}
}
