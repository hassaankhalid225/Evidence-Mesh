package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"regexp"
	"time"
)

// Request IDs.
//
// Every request the server answers gets a fresh request ID: 128 bits from crypto/rand, written as
// 32 lowercase hex digits. It is sent back in the X-Request-Id response header on every response
// (data, problem documents, the web app's files, 304s, the Host check's 403 and a recovered
// panic's 500), copied into the "requestId" member of every problem document, and logged on the
// one request log line the server writes per request. An operator can then find the log line of a
// request a user reports from the web app's error panel.
//
// A client-supplied X-Request-Id is ignored, never echoed and never logged. Accepting one would
// let a caller choose what appears in the server log (log forging, or making one request look like
// another) and collide IDs on purpose; a reverse proxy that assigns its own IDs keeps them in its
// own log. The ID is random, so it reveals nothing about the server, the caller or other requests.

const headerRequestID = "X-Request-Id"

// requestIDRE is the form of every request ID this server issues (also declared in openapi.yaml).
var requestIDRE = regexp.MustCompile(`^[0-9a-f]{32}$`)

// requestIDKey is the context key of the request ID.
type requestIDKey struct{}

// newRequestID returns 128 random bits as 32 lowercase hex digits. crypto/rand.Read never fails
// on the platforms Go supports (since Go 1.24 it crashes the program rather than return an error),
// so there is no fallback to a weaker source.
func newRequestID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// requestIDFrom returns the request ID of a request served by this server ("" outside one).
func requestIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// loggingWriter records the status and body size a handler wrote, for the request log line. It
// forwards everything else to the real writer; Unwrap lets http.ResponseController reach it.
type loggingWriter struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (w *loggingWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *loggingWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK // net/http's implicit 200 on the first Write
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += int64(n)
	return n, err
}

func (w *loggingWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// withRequestID assigns the request its ID, sets X-Request-Id before any handler runs (so every
// response carries it, errors included), and returns the wrapped writer and request plus a
// function that writes the request log line. Call the function when the response is complete.
//
// The log line holds the method, the path without the query string (the sign-in callback's query
// carries the authorisation code and state, and no query is needed to find a request), the
// status, the body size, the duration and the request ID. It never holds a header, a cookie, a
// token or a body.
func (s *Server) withRequestID(w http.ResponseWriter, r *http.Request) (*loggingWriter, *http.Request, func()) {
	id := newRequestID()
	w.Header().Set(headerRequestID, id)
	lw := &loggingWriter{ResponseWriter: w}
	r = r.WithContext(context.WithValue(r.Context(), requestIDKey{}, id))
	start := time.Now() // wall clock: Options.Now is for report times and is fixed in tests
	method, path := r.Method, r.URL.Path
	return lw, r, func() {
		status := lw.status
		if status == 0 {
			status = http.StatusOK // nothing written: net/http sends an empty 200
		}
		s.log.LogAttrs(r.Context(), slog.LevelInfo, "request",
			slog.String("request_id", id),
			slog.String("method", method),
			slog.String("path", path),
			slog.Int("status", status),
			slog.Int64("bytes", lw.bytes),
			slog.Duration("duration", time.Since(start).Round(time.Microsecond)))
	}
}
