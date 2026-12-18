package api

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
)

// Publisher key history page (PRD F-EVD-10, ADR-0007): GET /api/v1/keys/history and the raw file
// GET /api/v1/keys/history.jsonl.
//
// The history shown is the one this server verifies packs with (the same resolution as the run
// detail's trust sources: emserver --key-history, else <store>/keys/history.jsonl). It is checked
// on every request by the existing verifier code (evidence.EvaluateKeyHistoryLog, the checks of
// emverify's V17 / P02) against the root key and TSA root this server uses: the operator's
// (emserver --key, --tsa-root), else the store's keys/ files, which are in the same trust domain
// as the history; the detail names which. The page shows the outcome; it decides nothing else. The raw file is served for offline
// checking with emverify --key-history.

// Key history states (KeyHistoryResponse.State).
const (
	keyHistVerified      = "verified"       // chain, signatures and time-stamps check against this server's root key and TSA root
	keyHistIntegrityOnly = "integrity-only" // chain and signatures check, but no independent root key or no TSA root to anchor it
	keyHistUnverified    = "unverified"     // the history does not verify; nothing of it is shown
	keyHistNotConfigured = "not-configured" // the server has no history: each pack's own copy is used
)

const fileKeyHistoryDownload = "history.jsonl"

func (s *orgServer) handleKeyHistory(w http.ResponseWriter, r *http.Request) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	opts, src, p := s.verifyOptions()
	if p != nil {
		return p
	}
	out := KeyHistoryResponse{Source: src.KeyHistory, Trust: KeyHistoryTrust{PublisherKey: src.PublisherKey, TSARoot: src.TSARoot},
		Keys: []KeyInfo{}, Log: []KeyLogItem{}}
	if src.KeyHistory == "pack" || opts.KeyHistory == nil {
		out.Source = "none"
		out.State = keyHistNotConfigured
		out.Detail = "this server has no publisher key history (emserver --key-history or the store's keys/" + FileStoreHistory +
			"); each pack is checked against the copy it ships, which only shows integrity, not authorship"
		return writeJSONTagged(w, r, out)
	}
	data := opts.KeyHistory
	sum := sha256.Sum256(data)
	out.SHA256, out.Bytes = hex.EncodeToString(sum[:]), len(data)
	anchors := map[string]ed25519.PublicKey{}
	for _, k := range opts.TrustedKeys {
		anchors[evidence.KeyID(k)] = k
	}
	hist, log, err := evidence.EvaluateKeyHistoryLog(data, anchors, opts.TSARoots)
	if err != nil {
		out.State, out.Detail = keyHistUnverified, "the key history does not verify: "+s.redact(err.Error())
		return writeJSONTagged(w, r, out)
	}
	var missing []string
	if len(anchors) == 0 {
		missing = append(missing, "no publisher root key to check it against (emserver --key or the store's keys/"+FileStoreRootKey+"), so the root key is accepted as the history states it")
	}
	if opts.TSARoots == nil {
		missing = append(missing, "no TSA root (emserver --tsa-root or the store's keys/"+FileStoreTSARoot+"), so the time-stamps' certificate chains are not checked")
	}
	if len(missing) > 0 {
		out.State, out.Detail = keyHistIntegrityOnly, "the chain, signatures and time-stamps check, but there is "+strings.Join(missing, "; and ")
	} else {
		out.State, out.Detail = keyHistVerified, "the chain, every signature and every RFC 3161 time-stamp check against "+trustWhere(src)
	}
	out.Root, out.Head, out.Events = hist.Root, hist.Head, hist.Events
	for _, id := range hist.SortedKeyIDs() {
		k := hist.Keys[id]
		ki := KeyInfo{KeyID: id, PublicKey: base64.StdEncoding.EncodeToString(k.Public), Root: id == hist.Root,
			AddedAt: rfc3339(k.AddedAt), AddedBy: k.AddedBy, RetiredAt: optTime(k.RetiredAt), CompromisedSince: optTime(k.CompromisedSince),
			Status: k.Status()} // as of the history's last event (no server clock: the same file always reads the same)
		out.Keys = append(out.Keys, ki)
	}
	for _, l := range log {
		li := KeyLogItem{Seq: l.Seq, Type: string(l.Event.Type), KeyID: l.Event.KeyID, Signer: l.Signer, At: rfc3339(l.At),
			Reason: l.Event.Reason, PayloadSHA256: l.PayloadSHA256, Counted: !l.Ignored}
		if l.Event.CompromisedSince != "" {
			c := l.Event.CompromisedSince
			li.CompromisedSince = &c
		}
		out.Log = append(out.Log, li)
	}
	return writeJSONTagged(w, r, out)
}

// handleKeyHistoryFile serves the history file's exact bytes for offline checking. A history that
// does not verify is not handed out (503 trust-unavailable, as for any invalid store trust file).
func (s *orgServer) handleKeyHistoryFile(w http.ResponseWriter, r *http.Request) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	opts, src, p := s.verifyOptions()
	if p != nil {
		return p
	}
	if src.KeyHistory == "pack" || opts.KeyHistory == nil {
		return notFound("this server has no publisher key history (emserver --key-history or the store's keys/" + FileStoreHistory + ")")
	}
	anchors := map[string]ed25519.PublicKey{}
	for _, k := range opts.TrustedKeys {
		anchors[evidence.KeyID(k)] = k
	}
	if _, err := evidence.EvaluateKeyHistory(opts.KeyHistory, anchors, opts.TSARoots); err != nil {
		s.log.Warn("publisher key history does not verify", "err", err)
		return newProblem(http.StatusServiceUnavailable, ProblemTrustUnavailable, "the publisher key history does not verify, so it is not served; GET /api/v1/keys/history says why")
	}
	return writeDownload(w, r, mediaOctetStream, fileKeyHistoryDownload, opts.KeyHistory)
}

const mediaOctetStream = "application/octet-stream"

// trustWhere says where the root key and TSA root a verified history was checked against came
// from. Only operator-supplied trust is independent of the store: someone who can write the store
// can replace its keys/ files and its history together.
func trustWhere(src TrustSources) string {
	if src.PublisherKey == "operator" && src.TSARoot == "operator" {
		return "the root key and TSA root the operator supplied to this server (independent of the store)"
	}
	return "the root key and TSA root read from the store's keys/ directory, the same trust domain as the history " +
		"(someone who can write the store can replace both): check the file with emverify and trust you obtained yourself"
}

func rfc3339(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func optTime(t *time.Time) *string {
	if t == nil {
		return nil
	}
	v := rfc3339(*t)
	return &v
}
