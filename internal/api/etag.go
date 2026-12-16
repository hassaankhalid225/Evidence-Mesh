package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
)

// Entity tags (RFC 9110 §8.8.3) for the JSON responses computed from the ledger or the change log.
//
// The tag is the SHA-256 of the exact response body, as a strong entity tag. The body already
// names everything it was computed from: the ledger's head hash and file SHA-256, and, where they
// apply, the page and its filters, the published heads, the change log and the ISO week. Hashing
// the body therefore covers every input, including ones added later, and two responses share a tag
// exactly when their bytes are equal.
//
// The response is always computed first, from a ledger that verified on this request. Only then is
// If-None-Match compared with its tag, so an error (for example 503 ledger-unverified) is never
// turned into 304 Not Modified, whatever tag the client sends.
//
// Responses keep Cache-Control: no-store, so browsers do not store them and will not send
// If-None-Match by themselves; a client that keeps the body itself (a script, a sync job) can send
// the tag back and get 304 with no body when nothing changed.

const headerETag = "ETag"

// etagOf returns the strong entity tag of a response body.
func etagOf(body []byte) string {
	sum := sha256.Sum256(body)
	return `"` + hex.EncodeToString(sum[:]) + `"`
}

// noneMatchHits reports whether an If-None-Match header matches etag. RFC 9110 §13.1.2: the
// header is "*" or a comma-separated list of entity tags, compared with the weak comparison
// function (a W/ prefix is ignored). "*" matches any current representation.
func noneMatchHits(r *http.Request, etag string) bool {
	for _, line := range r.Header.Values("If-None-Match") {
		for _, t := range strings.Split(line, ",") {
			t = strings.TrimSpace(t)
			if t == "*" || strings.TrimPrefix(t, "W/") == etag {
				return true
			}
		}
	}
	return false
}

// writeJSONTagged writes v like writeJSON and adds a strong ETag. When the request's
// If-None-Match matches that tag, the answer is 304 Not Modified with the ETag and no body.
func writeJSONTagged(w http.ResponseWriter, r *http.Request, v any) *Problem {
	b, err := json.Marshal(v)
	if err != nil {
		return internalError()
	}
	b = append(b, '\n')
	etag := etagOf(b)
	h := w.Header()
	h.Set(headerETag, etag)
	if noneMatchHits(r, etag) {
		w.WriteHeader(http.StatusNotModified)
		return nil
	}
	h.Set("Content-Type", mediaJSON)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b)
	return nil
}
