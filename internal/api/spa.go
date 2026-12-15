package api

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// The web app (web/, ADR-0005) is served from Options.SPA when emserver was built with it
// (internal/webui, build tag webui). Its files hold no data, so they are served without
// authentication: every API call the app makes is authenticated as usual, and a 401 sends the
// browser to /auth/login. Everything under /api/ and /auth/ stays with the API.

// cspSPA allows the app's own scripts, styles and fetches only: no inline script or style, no
// framing, no form posts, no plugins. JSON and report responses keep their stricter policies.
const cspSPA = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self'; font-src 'self'; " +
	"connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// isSPAPath reports whether p belongs to the web app rather than the API or the sign-in flow.
func isSPAPath(p string) bool {
	for _, prefix := range []string{"/api", "/auth"} {
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			return false
		}
	}
	return true
}

// serveSPA serves a file of the app, or index.html for the app's own routes (/runs, /weekly …).
// A missing path that looks like a file (it has an extension) is a 404, so a stale bundle never
// receives HTML in place of a script.
func (s *Server) serveSPA(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeProblem(w, newProblem(http.StatusMethodNotAllowed, ProblemMethodNotAllowed, "the web app is read-only: GET or HEAD"))
		return
	}
	h := w.Header()
	h.Set(headerContentSecurityPolicy, cspSPA)
	name := strings.TrimPrefix(r.URL.Path, "/")
	if st, err := fs.Stat(s.opts.SPA, name); name != "" && name != "index.html" && err == nil && !st.IsDir() {
		if strings.HasPrefix(name, "assets/") {
			h.Set("Cache-Control", "public, max-age=31536000, immutable") // content-hashed file names
		}
		http.ServeFileFS(w, r, s.opts.SPA, name)
		return
	}
	if path.Ext(name) != "" && name != "index.html" {
		writeProblem(w, notFound("no such file in the web app"))
		return
	}
	b, err := fs.ReadFile(s.opts.SPA, "index.html")
	if err != nil {
		s.log.Error("web app has no index.html", "err", err)
		writeProblem(w, internalError())
		return
	}
	h.Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write(b)
	}
}
