package api

import (
	"encoding/json"
	"net/http"
)

// Problem is an RFC 9457 problem details object (media type application/problem+json).
//
// Type URIs follow the convention of the existing schema identifiers (https://evidencemesh.io/...).
// RFC 9457 §3.1.1 lets them be identifiers only; they are not published pages yet.
type Problem struct {
	Type   string `json:"type"`
	Title  string `json:"title"`
	Status int    `json:"status"`
	Detail string `json:"detail"`
	// RequestID is the X-Request-Id of the response (requestid.go), an RFC 9457 §3.2 extension
	// member, so a problem copied out of its response still names the request in the server log.
	// writeProblem fills it in; it is empty only for a problem never sent.
	RequestID string `json:"requestId,omitempty"`
}

const problemBase = "https://evidencemesh.io/problems/"

// Problem types. Every problem the server sends has one of these types.
const (
	ProblemNotFound         = problemBase + "not-found"
	ProblemMethodNotAllowed = problemBase + "method-not-allowed"
	ProblemBadRequest       = problemBase + "bad-request"
	ProblemHostNotAllowed   = problemBase + "host-not-allowed"
	ProblemLedgerUnverified = problemBase + "ledger-unverified"
	ProblemTrustUnavailable = problemBase + "trust-unavailable"
	ProblemPackNotVerified  = problemBase + "pack-not-verified"
	ProblemBusy             = problemBase + "busy"
	ProblemInternal         = problemBase + "internal"
	ProblemWatchUnverified  = problemBase + "watch-log-unverified"
	ProblemHeadsUnverified  = problemBase + "heads-unverified"
	ProblemUnauthenticated  = problemBase + "unauthenticated"
	ProblemOriginNotAllowed = problemBase + "origin-not-allowed"
	ProblemIdPUnavailable   = problemBase + "idp-unavailable"
	// ProblemForbidden: the caller is authenticated but lacks the permission the route needs
	// (ADR-0013): a token without the scope, a person whose role does not grant it, or a person
	// with no role in the roles file.
	ProblemForbidden = problemBase + "forbidden"
	// ProblemLedgerChanged: a page cursor refers to a ledger state the served ledger no longer
	// matches (replaced, rebuilt or truncated; for drift issues, also grown). Start again.
	ProblemLedgerChanged = problemBase + "ledger-changed"
	// ProblemPackTooLarge: the run's pack is larger than the server's download limit. It says
	// nothing about whether the pack verifies.
	ProblemPackTooLarge = problemBase + "pack-too-large"
	// ProblemFixtureRegistryUnverified: the store's fixture registry (fixtures.jsonl) does not
	// read as valid entries with unique (name, version). Nothing of it is served.
	ProblemFixtureRegistryUnverified = problemBase + "fixture-registry-unverified"
)

func newProblem(status int, typ, detail string) *Problem {
	return &Problem{Type: typ, Title: http.StatusText(status), Status: status, Detail: detail}
}

func badRequest(detail string) *Problem {
	return newProblem(http.StatusBadRequest, ProblemBadRequest, detail)
}

func notFound(detail string) *Problem {
	return newProblem(http.StatusNotFound, ProblemNotFound, detail)
}

func internalError() *Problem {
	return newProblem(http.StatusInternalServerError, ProblemInternal, "internal error; see the server log")
}

// writeProblem sends p as application/problem+json. The request ID comes from the response's own
// X-Request-Id header, which the server sets before any handler runs, so every problem names its
// request without each caller passing the request along. p itself is not modified.
func writeProblem(w http.ResponseWriter, p *Problem) {
	out := *p
	out.RequestID = w.Header().Get(headerRequestID)
	b, err := json.Marshal(&out)
	if err != nil { // cannot happen: Problem has only strings and an int
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/problem+json")
	h.Del("Content-Length")
	w.WriteHeader(p.Status)
	_, _ = w.Write(append(b, '\n'))
}
