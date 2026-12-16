package api

import (
	"crypto/ed25519"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
)

// Published ledger heads (ADR-0009). GET /api/v1/heads verifies <store>/heads.jsonl with trust
// obtained independently of that file (operator keys and TSA roots, else the store's keys/
// files), then checks that the ledger the server serves still contains every head. A head that
// verifies but is not in the ledger is data (consistent: false), not an error: it is exactly what
// the heads exist to reveal (a rebuilt or truncated ledger).

// PublishedHead is one verified head.
type PublishedHead struct {
	Line          int    `json:"line"`
	Entries       int    `json:"entries"`
	HeadHash      string `json:"headHash"`
	IssuedAt      string `json:"issuedAt"`
	TimestampedAt string `json:"timestampedAt"`
	KeyID         string `json:"keyId"`
	InLedger      bool   `json:"inLedger"`
	Detail        string `json:"detail"`
}

// HeadsResponse is GET /api/v1/heads.
type HeadsResponse struct {
	Ledger LedgerState `json:"ledger"`
	// Published is false when the store has no heads file; heads is then empty.
	Published bool `json:"published"`
	// Consistent is true when every published head is part of the served ledger.
	Consistent bool            `json:"consistent"`
	Heads      []PublishedHead `json:"heads"`
	// Trust says where the keys and TSA roots used for the heads came from; absent when there
	// is no heads file.
	Trust *TrustSources `json:"trust,omitempty"`
}

func (s *orgServer) handleHeads(w http.ResponseWriter, r *http.Request) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	snap, p := s.loadSnapshot()
	if p != nil {
		return p
	}
	resp := HeadsResponse{Ledger: snap.state, Consistent: true, Heads: []PublishedHead{}}
	data, err := os.ReadFile(filepath.Join(s.store.Root, bundle.FileHeads))
	if errors.Is(err, os.ErrNotExist) {
		return writeJSONTagged(w, r, resp)
	}
	if err != nil {
		s.log.Error("reading heads file", "err", err)
		return internalError()
	}
	opts, src, p := s.verifyOptions()
	if p != nil {
		return p
	}
	resp.Trust = &src
	if len(opts.TrustedKeys) == 0 || opts.TSARoots == nil {
		return newProblem(http.StatusServiceUnavailable, ProblemTrustUnavailable,
			"published heads can only be checked with a publisher key and a TSA root obtained independently of the heads file (emserver --key and --tsa-root, or the store's keys/ files)")
	}
	trust := evidence.Trust{Keys: map[string]ed25519.PublicKey{}, Roots: opts.TSARoots}
	for _, k := range opts.TrustedKeys {
		trust.Keys[evidence.KeyID(k)] = k
	}
	if opts.KeyHistory != nil {
		trust.HistorySource = src.KeyHistory
		trust.History, trust.HistoryErr = evidence.EvaluateKeyHistory(opts.KeyHistory, trust.Keys, opts.TSARoots)
		if trust.History != nil {
			for id, k := range trust.History.PublicKeys() {
				trust.Keys[id] = k
			}
		}
	}
	heads, err := bundle.VerifyHeads(data, trust)
	if err != nil {
		s.log.Warn("published heads do not verify", "err", err)
		return newProblem(http.StatusServiceUnavailable, ProblemHeadsUnverified, "the published heads file does not verify: "+err.Error())
	}
	resp.Published = true
	for _, h := range heads {
		in, why := h.InLedger(snap.ledger)
		resp.Consistent = resp.Consistent && in
		resp.Heads = append(resp.Heads, PublishedHead{Line: h.Line, Entries: h.Entries, HeadHash: h.HeadHash, IssuedAt: h.IssuedAt,
			TimestampedAt: h.Time.UTC().Format(time.RFC3339), KeyID: h.KeyID, InLedger: in, Detail: why})
	}
	return writeJSONTagged(w, r, resp)
}
