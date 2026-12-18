package api

import (
	"net/http"
	"net/url"
)

// Write-request helpers for the pack job routes (ADR-0024). ADR-0023 (the general write API:
// CSRF, Idempotency-Key, If-Match) was being written in parallel; these are deliberately small and
// local, follow the same sources, and should be replaced by ADR-0023's shared helpers when both
// land (ADR-0024 "Idempotency").

// HeaderIdempotencyKey is the request header of draft-ietf-httpapi-idempotency-key-header-09
// (https://datatracker.ietf.org/doc/html/draft-ietf-httpapi-idempotency-key-header, accessed
// 2026-12-18), §2.1: an Item Structured Header Field (RFC 9651) whose value MUST be a String.
const HeaderIdempotencyKey = "Idempotency-Key"

// maxIdempotencyKeyLen bounds the key's characters (the draft sets no limit; 255 is ours).
const maxIdempotencyKeyLen = 255

// idempotencyKey returns the request's Idempotency-Key (the String's characters), "" when there
// is none, or a 400 problem when it is not one RFC 9651 sf-string: a DQUOTE, printable ASCII with
// `\"` and `\\` as the only escapes, a DQUOTE (RFC 9651 §3.3.3). An empty string is refused too.
func idempotencyKey(r *http.Request) (string, *Problem) {
	vals := r.Header.Values(HeaderIdempotencyKey)
	if len(vals) == 0 {
		return "", nil
	}
	bad := badRequest(`Idempotency-Key must be one Structured Field String of 1 to 255 printable ASCII characters, in double quotes, for example Idempotency-Key: "8e03978e-40d5-43e8-bc93-6894a57f9324"`)
	if len(vals) != 1 {
		return "", bad
	}
	v := vals[0]
	// RFC 9651 §4.2: leading and trailing spaces of the field value are discarded.
	for len(v) > 0 && v[0] == ' ' {
		v = v[1:]
	}
	for len(v) > 0 && v[len(v)-1] == ' ' {
		v = v[:len(v)-1]
	}
	if len(v) < 2 || v[0] != '"' || v[len(v)-1] != '"' {
		return "", bad
	}
	var out []byte
	inner := v[1 : len(v)-1]
	for i := 0; i < len(inner); i++ {
		c := inner[i]
		switch {
		case c == '\\':
			if i+1 >= len(inner) || (inner[i+1] != '"' && inner[i+1] != '\\') {
				return "", bad
			}
			i++
			out = append(out, inner[i])
		case c == '"' || c < 0x20 || c > 0x7e:
			return "", bad
		default:
			out = append(out, c)
		}
	}
	if len(out) == 0 || len(out) > maxIdempotencyKeyLen {
		return "", bad
	}
	return string(out), nil
}

// checkWriteOrigin is the cross-site request forgery defence of the write routes for a signed-in
// person (the session cookie is sent by the browser on its own): the Origin header must name one
// of this server's origins, as for POST /auth/logout. API tokens are not sent by a browser on its
// own, so a Bearer request needs no Origin. A server without sign-in admits no write at all
// (pack:generate is never granted to an unauthenticated caller, ADR-0013 §6).
func (s *Server) checkWriteOrigin(r *http.Request) *Problem {
	id, _ := r.Context().Value(identityKey{}).(*identity)
	if id == nil || id.method != "session" || s.auth == nil {
		return nil
	}
	origin := r.Header.Get("Origin")
	u, err := url.Parse(origin)
	if origin == "" || err != nil || u.Host == "" || !s.auth.origins[normOrigin(u.Scheme, u.Host)] {
		s.log.Warn("write refused", "reason", "missing or foreign Origin header", "method", r.Method, "path", r.URL.Path)
		return newProblem(http.StatusForbidden, ProblemOriginNotAllowed, "a change made with a browser session needs an Origin header naming this server")
	}
	return nil
}
