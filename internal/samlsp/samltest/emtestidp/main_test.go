package main

import (
	"bytes"
	"context"
	"errors"
	"html"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/samlsp"
	"github.com/hassaankhalid225/evidence-mesh/internal/samlsp/samltest"
)

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

// The test IdP answers a signed AuthnRequest with a response the SP accepts, and an unsigned one
// the SP refuses; it refuses unsigned requests and non-loopback ACS URLs.
func TestTestIdP(t *testing.T) {
	dir := t.TempDir()
	spKeys, err := samltest.NewKeyPair("sp")
	if err != nil {
		t.Fatal(err)
	}
	_, certPEM, err := spKeys.PEM()
	if err != nil {
		t.Fatal(err)
	}
	certFile, mdFile := filepath.Join(dir, "sp.crt"), filepath.Join(dir, "idp.xml")
	if err := os.WriteFile(certFile, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	out, errOut := &syncBuf{}, &syncBuf{}
	done := make(chan int, 1)
	go func() { done <- run(ctx, []string{"--sp-cert", certFile, "--metadata-out", mdFile}, out, errOut) }()
	var base string
	for i := 0; i < 100 && base == ""; i++ {
		if m := regexp.MustCompile(`listening on (\S+)`).FindStringSubmatch(out.String()); m != nil {
			base = m[1]
		}
		time.Sleep(50 * time.Millisecond)
	}
	if base == "" {
		t.Fatalf("not listening: %s", errOut.String())
	}
	md, err := os.ReadFile(mdFile)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	idp, err := samlsp.ParseIdPMetadata(md, now)
	if err != nil {
		t.Fatal(err)
	}
	newSP := func(acs string) *samlsp.SP {
		sp, err := samlsp.New(samlsp.Config{EntityID: "http://127.0.0.1:9/auth/saml/metadata", ACSURL: acs, Key: spKeys.Key, Cert: spKeys.Cert, IdP: idp})
		if err != nil {
			t.Fatal(err)
		}
		return sp
	}
	sp := newSP("http://127.0.0.1:9/auth/saml/acs")
	target, reqID, err := sp.AuthnRequestURL(now)
	if err != nil {
		t.Fatal(err)
	}
	get := func(u string) (int, string) {
		resp, err := http.Get(u) //nolint:gosec,noctx // a loopback test server
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	code, body := get(target)
	if code != 200 {
		t.Fatalf("sso: %d %s", code, body)
	}
	vals := regexp.MustCompile(`name="SAMLResponse" value="([^"]+)"`).FindAllStringSubmatch(body, -1)
	if len(vals) != 2 || !strings.Contains(body, "Sign in as alice@example.com") {
		t.Fatalf("page: %s", body)
	}
	as, err := sp.ParseResponse(html.UnescapeString(vals[0][1]), samlsp.Expect{RequestID: reqID, RequestIssued: now}, time.Now())
	if err != nil || as.NameID != "alice@example.com" || as.Attribute("urn:oid:0.9.2342.19200300.100.1.3") != "alice@example.com" {
		t.Fatalf("valid response: %v %+v", err, as)
	}
	_, err = sp.ParseResponse(html.UnescapeString(vals[1][1]), samlsp.Expect{RequestID: reqID, RequestIssued: now}, time.Now())
	var se *samlsp.Error
	if !errors.As(err, &se) || se.Reason != samlsp.ReasonUnsigned {
		t.Fatalf("unsigned response: %v", err)
	}
	// An unsigned or tampered request, and a non-loopback ACS, are refused.
	if code, _ := get(strings.Replace(target, "&Signature=", "&Signature=AAAA", 1)); code != 400 {
		t.Errorf("tampered request: %d", code)
	}
	other, _, err := newSP("https://em.example/auth/saml/acs").AuthnRequestURL(now)
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := get(other); code != 400 {
		t.Errorf("foreign ACS: %d", code)
	}
	if code, _ := get(base + "/metadata"); code != 200 {
		t.Errorf("metadata: %d", code)
	}
	cancel()
	if c := <-done; c != 0 {
		t.Fatalf("exit %d: %s", c, errOut.String())
	}
}

func TestTestIdPUsage(t *testing.T) {
	for _, args := range [][]string{{}, {"--sp-cert", "x"}, {"--sp-cert", "/nope", "--metadata-out", "y"}} {
		if c := run(context.Background(), args, io.Discard, io.Discard); c != 2 {
			t.Errorf("%v: exit %d", args, c)
		}
	}
}
