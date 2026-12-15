package api

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/apitoken"
)

func testSPA() fstest.MapFS {
	return fstest.MapFS{
		"index.html":           {Data: []byte("<!doctype html><title>EvidenceMesh</title><div id=root></div>")},
		"assets/app-1a2b3c.js": {Data: []byte("console.log(1)")},
		"favicon.svg":          {Data: []byte("<svg/>")},
		"theme-init.js":        {Data: []byte("void 0")},
	}
}

func TestSPA(t *testing.T) {
	ts := newTestStore(t)
	tokens := filepath.Join(t.TempDir(), "tokens.jsonl")
	tok, err := apitoken.Add(tokens, "ci", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for name, opts := range map[string]Options{
		"no auth": {SPA: testSPA()},
		"auth":    {SPA: testSPA(), APITokensFile: tokens},
	} {
		t.Run(name, func(t *testing.T) {
			s := newServer(t, ts.root, opts)
			// The shell for "/" and for the app's own routes, without authentication.
			for _, p := range []string{"/", "/runs", "/runs/run_0123456789abcdef0123456789abcdef", "/weekly", "/index.html"} {
				rec := get(t, s, p)
				if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "id=root") {
					t.Errorf("%s: %d %q", p, rec.Code, rec.Body.String())
				}
				if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
					t.Errorf("%s: Content-Type %q", p, ct)
				}
				if csp := rec.Header().Get(headerContentSecurityPolicy); csp != cspSPA {
					t.Errorf("%s: CSP %q", p, csp)
				}
				if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
					t.Errorf("%s: Cache-Control %q", p, cc)
				}
			}
			// Hashed assets are cached for good; other files are not.
			rec := get(t, s, "/assets/app-1a2b3c.js")
			if rec.Code != http.StatusOK || rec.Body.String() != "console.log(1)" ||
				!strings.Contains(rec.Header().Get("Cache-Control"), "immutable") || !strings.Contains(rec.Header().Get("Content-Type"), "javascript") {
				t.Errorf("asset: %d %s %q", rec.Code, rec.Header(), rec.Body.String())
			}
			if rec := get(t, s, "/favicon.svg"); rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("favicon: %d %s", rec.Code, rec.Header())
			}
			// A missing file is a 404 problem, never the HTML shell.
			if rec := get(t, s, "/assets/old-9z.js"); rec.Code != http.StatusNotFound || !strings.Contains(rec.Header().Get("Content-Type"), "problem+json") {
				t.Errorf("missing asset: %d %s", rec.Code, rec.Header())
			}
			if rec := do(t, s, http.MethodPost, "/runs"); rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
				t.Errorf("POST: %d %s", rec.Code, rec.Header())
			}
			if rec := do(t, s, http.MethodHead, "/weekly"); rec.Code != http.StatusOK || rec.Body.Len() != 0 {
				t.Errorf("HEAD: %d %d bytes", rec.Code, rec.Body.Len())
			}
			// The API and the sign-in routes are not the app's: unknown API paths stay problems,
			// and with authentication the API still needs credentials.
			if rec := get(t, s, "/api/v1/nope"); rec.Code == http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "problem+json") {
				t.Errorf("unknown API path: %d %s", rec.Code, rec.Header())
			}
			if rec := get(t, s, "/api"); rec.Code == http.StatusOK {
				t.Errorf("/api: %d", rec.Code)
			}
			rec = get(t, s, "/api/v1/streams")
			if name == "auth" {
				if rec.Code != http.StatusUnauthorized {
					t.Errorf("streams without a token: %d", rec.Code)
				}
				if rec := do(t, s, http.MethodGet, "/api/v1/streams", "Authorization", "Bearer "+tok); rec.Code != http.StatusOK {
					t.Errorf("streams with a token: %d", rec.Code)
				}
			} else if rec.Code != http.StatusOK || rec.Header().Get(headerContentSecurityPolicy) != cspJSON {
				t.Errorf("streams: %d %s", rec.Code, rec.Header())
			}
		})
	}
	// Without a web app nothing changes: "/" is not a resource.
	if rec := get(t, newServer(t, ts.root, Options{}), "/"); rec.Code != http.StatusNotFound {
		t.Errorf("no SPA: %d", rec.Code)
	}
	if _, err := New(ts.root, Options{SPA: fstest.MapFS{"x.js": {Data: []byte("x")}}}); err == nil {
		t.Error("a web app without index.html was accepted")
	}
}
