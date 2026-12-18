// Command emtestidp is a SAML 2.0 identity provider for the browser end-to-end tests
// (scripts/e2e.sh) only. It is NOT for production and is not a release binary: it lives under
// internal/ (not cmd/), so `make build`, `make release` and scripts/release.sh never build it.
//
//	emtestidp --sp-cert SP.crt --metadata-out IDP.xml [--listen 127.0.0.1:0] [--host localhost]
//	          [--name-id alice@example.com] [--email alice@example.com] [--display-name NAME]
//
// It listens on a loopback address only, writes its metadata (entity ID, signing certificate,
// SSO URL) to --metadata-out, and prints "emtestidp listening on URL". GET /sso takes an
// HTTP-Redirect AuthnRequest, checks its signature with --sp-cert and that its ACS URL is a
// loopback http(s) URL ending in /auth/saml/acs, and answers a page with two forms that POST to
// that ACS: "Sign in as NAME" (a valid signed assertion) and, for negative tests, "Send an
// unsigned assertion". The IdP key is made fresh at each start and never written.
package main

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/samlsp/samltest"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

type config struct {
	idp                        *samltest.IdP
	spCert                     *x509.Certificate
	nameID, email, displayName string
	errLog                     io.Writer
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("emtestidp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	listen := fs.String("listen", "127.0.0.1:0", "loopback address to listen on")
	host := fs.String("host", "localhost", "host name in the IdP's URLs (a loopback name; another site than the SP's 127.0.0.1)")
	spCertFile := fs.String("sp-cert", "", "PEM certificate of the SP's AuthnRequest signing key (required)")
	mdOut := fs.String("metadata-out", "", "file to write the IdP metadata to (required)")
	nameID := fs.String("name-id", "alice@example.com", "NameID of the signed-in person")
	email := fs.String("email", "alice@example.com", "value of the email attribute (urn:oid:0.9.2342.19200300.100.1.3)")
	displayName := fs.String("display-name", "Alice Example", "value of the displayName attribute (urn:oid:2.16.840.1.113730.3.1.241)")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *spCertFile == "" || *mdOut == "" {
		fmt.Fprintln(stderr, "usage: emtestidp --sp-cert SP.crt --metadata-out IDP.xml [--listen 127.0.0.1:0] [--host localhost] [--name-id ID] [--email E] [--display-name N]")
		return 2
	}
	spCert, err := readCert(*spCertFile)
	if err != nil {
		fmt.Fprintln(stderr, "emtestidp:", err)
		return 2
	}
	if !loopbackHost(*host) {
		fmt.Fprintln(stderr, "emtestidp: --host must be a loopback name (this IdP is for tests only)")
		return 2
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		fmt.Fprintln(stderr, "emtestidp:", err)
		return 1
	}
	if a, ok := ln.Addr().(*net.TCPAddr); !ok || !a.IP.IsLoopback() {
		_ = ln.Close()
		fmt.Fprintln(stderr, "emtestidp: --listen must be a loopback address (this IdP is for tests only)")
		return 2
	}
	port := ln.Addr().(*net.TCPAddr).Port
	base := fmt.Sprintf("http://%s:%d", *host, port)
	idp, err := samltest.New(base+"/metadata", base+"/sso")
	if err != nil {
		_ = ln.Close()
		fmt.Fprintln(stderr, "emtestidp:", err)
		return 1
	}
	if err := os.WriteFile(filepath.Clean(*mdOut), idp.Metadata(), 0o600); err != nil {
		_ = ln.Close()
		fmt.Fprintln(stderr, "emtestidp:", err)
		return 1
	}
	c := &config{idp: idp, spCert: spCert, nameID: *nameID, email: *email, displayName: *displayName, errLog: stderr}
	srv := &http.Server{Handler: c.routes(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	fmt.Fprintf(stdout, "emtestidp listening on %s (test IdP, not for production)\n", base)
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintln(stderr, "emtestidp:", err)
		return 1
	}
	return 0
}

func (c *config) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /metadata", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/samlmetadata+xml")
		_, _ = w.Write(c.idp.Metadata())
	})
	mux.HandleFunc("GET /sso", c.handleSSO)
	return mux
}

var page = template.Must(template.New("sso").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>EvidenceMesh test IdP</title></head>
<body>
<h1>EvidenceMesh test IdP</h1>
<p>For end-to-end tests only. Not an identity provider for production.</p>
<p>Request {{.RequestID}} from {{.SP}}</p>
<form method="post" action="{{.ACS}}">
<input type="hidden" name="SAMLResponse" value="{{.Valid}}">
{{if .RelayState}}<input type="hidden" name="RelayState" value="{{.RelayState}}">{{end}}
<button type="submit">Sign in as {{.NameID}}</button>
</form>
<form method="post" action="{{.ACS}}">
<input type="hidden" name="SAMLResponse" value="{{.Unsigned}}">
{{if .RelayState}}<input type="hidden" name="RelayState" value="{{.RelayState}}">{{end}}
<button type="submit">Send an unsigned assertion</button>
</form>
</body></html>
`))

func (c *config) handleSSO(w http.ResponseWriter, r *http.Request) {
	req, err := samltest.ReadRequestQuery(r.URL.RawQuery, c.spCert)
	if err != nil {
		c.fail(w, "AuthnRequest refused: "+err.Error())
		return
	}
	acs, err := url.Parse(req.ACSURL)
	if err != nil || (acs.Scheme != "http" && acs.Scheme != "https") || !loopbackHost(acs.Hostname()) ||
		acs.Path != "/auth/saml/acs" || acs.RawQuery != "" {
		c.fail(w, "AuthnRequest refused: the ACS URL is not a loopback /auth/saml/acs URL")
		return
	}
	if req.ID == "" || req.Issuer == "" {
		c.fail(w, "AuthnRequest refused: no ID or Issuer")
		return
	}
	spec := c.idp.Valid(req.Issuer, req.ACSURL, req.ID, c.nameID, time.Now().UTC())
	spec.Attributes = []samltest.Attribute{
		{Name: "urn:oid:0.9.2342.19200300.100.1.3", Values: []string{c.email}},
		{Name: "urn:oid:2.16.840.1.113730.3.1.241", Values: []string{c.displayName}},
	}
	spec.SessionNotOnOrAfter = time.Now().UTC().Add(8 * time.Hour)
	valid, err := c.idp.Response(spec)
	if err != nil {
		c.fail(w, "building the response: "+err.Error())
		return
	}
	unsignedSpec := c.idp.Valid(req.Issuer, req.ACSURL, req.ID, c.nameID, time.Now().UTC())
	unsignedSpec.SignAssertion = false
	unsigned, err := c.idp.Response(unsignedSpec)
	if err != nil {
		c.fail(w, "building the response: "+err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = page.Execute(w, map[string]string{"RequestID": req.ID, "SP": req.Issuer, "ACS": req.ACSURL, "Valid": valid,
		"Unsigned": unsigned, "RelayState": r.URL.Query().Get("RelayState"), "NameID": c.nameID})
}

func (c *config) fail(w http.ResponseWriter, msg string) {
	fmt.Fprintln(c.errLog, "emtestidp:", msg)
	http.Error(w, msg, http.StatusBadRequest)
}

func loopbackHost(h string) bool {
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func readCert(path string) (*x509.Certificate, error) {
	b, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return nil, fmt.Errorf("--sp-cert: %w", err)
	}
	blk, _ := pem.Decode(b)
	if blk == nil || blk.Type != "CERTIFICATE" {
		return nil, errors.New("--sp-cert: not a PEM CERTIFICATE file")
	}
	return x509.ParseCertificate(blk.Bytes)
}
