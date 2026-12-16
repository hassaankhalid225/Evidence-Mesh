package bundle

// Published ledger heads (NFR-REL-01, ADR-0009).
//
// A head is a signed, RFC 3161 time-stamped statement "at time T the publisher's drift ledger had
// N entries and its last entry hash was H". The publisher appends one to a heads file every day and
// publishes that file somewhere it cannot quietly rewrite. Anyone holding a published head can
// later check a period pack (P11): its ledger must extend every head time-stamped before the pack
// was signed. A ledger rebuilt without an awkward run after a head was published then fails,
// even for a customer who never received an earlier period pack (P10 needs one).

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
)

const (
	// PayloadTypeHead is the DSSE payload type of a ledger head statement.
	PayloadTypeHead = "application/vnd.evidencemesh.ledger-head+json; version=1"
	// HeadSchema identifies the head statement format.
	HeadSchema = "https://evidencemesh.io/schemas/ledger-head/v1"
	// FileHeads is the heads file inside a run store.
	FileHeads = "heads.jsonl"
)

// Head is the signed content of one published ledger head.
type Head struct {
	Schema   string `json:"schema"`
	Entries  int    `json:"entries"`  // number of ledger entries
	HeadHash string `json:"headHash"` // hash of the last entry
	IssuedAt string `json:"issuedAt"` // publisher clock, informational; the trusted time is the token's
}

// headLine is one line of a heads file.
type headLine struct {
	Envelope  *evidence.Envelope `json:"envelope"`
	Timestamp []byte             `json:"timestamp"`
}

// VerifiedHead is a head whose signature and time-stamp verified.
type VerifiedHead struct {
	Head
	Line  int       // 1-based line in the heads file
	Time  time.Time // RFC 3161 time
	KeyID string
}

// AppendHead signs the current head of l, time-stamps it and appends it to the heads file at
// path (created if missing). It first checks that l extends every head already in the file, so a
// publisher whose ledger lost entries finds out before publishing a contradicting head.
func AppendHead(ctx context.Context, path string, l *drift.Ledger, s evidence.Signer, tsa evidence.Timestamper, now time.Time) (Head, error) {
	if len(l.Entries) == 0 {
		return Head{}, errors.New("bundle: the ledger is empty; there is no head to publish")
	}
	data, err := os.ReadFile(path) // #nosec G304 -- operator-chosen store
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Head{}, err
	}
	prior, err := parseHeads(data)
	if err != nil {
		return Head{}, err
	}
	for i, h := range prior {
		if ok, why := extends(l, h); !ok {
			return Head{}, fmt.Errorf("bundle: the ledger does not extend published head %d: %s", i+1, why)
		}
	}
	h := Head{Schema: HeadSchema, Entries: len(l.Entries), HeadHash: l.Entries[len(l.Entries)-1].Hash,
		IssuedAt: now.UTC().Format(time.RFC3339)}
	payload, err := canon.Marshal(h)
	if err != nil {
		return Head{}, err
	}
	envJSON, tok, err := evidence.SignAndStamp(ctx, s, tsa, PayloadTypeHead, payload)
	if err != nil {
		return Head{}, err
	}
	env, err := evidence.UnmarshalEnvelope(envJSON)
	if err != nil {
		return Head{}, err
	}
	line, err := json.Marshal(headLine{Envelope: env, Timestamp: tok})
	if err != nil {
		return Head{}, err
	}
	out := append(append(bytes.Clone(data), line...), '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return Head{}, err
	}
	return h, os.Rename(tmp, path)
}

// parseHeads decodes a heads file without verifying signatures (the publisher's own copy).
func parseHeads(data []byte) ([]Head, error) {
	var out []Head
	for i, raw := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(raw)) == 0 {
			continue
		}
		var hl headLine
		if err := json.Unmarshal(raw, &hl); err != nil || hl.Envelope == nil {
			return nil, fmt.Errorf("bundle: heads line %d is malformed", i+1)
		}
		var h Head
		payload, err := base64.StdEncoding.DecodeString(hl.Envelope.Payload)
		if err != nil || json.Unmarshal(payload, &h) != nil || h.Schema != HeadSchema {
			return nil, fmt.Errorf("bundle: heads line %d is not a ledger head", i+1)
		}
		out = append(out, h)
	}
	return out, nil
}

// VerifyHeads verifies every line of a heads file: DSSE signature by a trusted key, canonical
// payload, RFC 3161 token from a trusted TSA, and (when a key history is known) a signing key
// valid at the token time. Any bad line fails the whole file: a published heads file is either
// trustworthy or not.
func VerifyHeads(data []byte, trust evidence.Trust) ([]VerifiedHead, error) {
	var out []VerifiedHead
	for i, raw := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(raw)) == 0 {
			continue
		}
		fail := func(format string, args ...any) ([]VerifiedHead, error) {
			return nil, fmt.Errorf("heads line %d: %s", i+1, fmt.Sprintf(format, args...))
		}
		var hl struct {
			Envelope  json.RawMessage `json:"envelope"`
			Timestamp []byte          `json:"timestamp"`
		}
		if err := json.Unmarshal(raw, &hl); err != nil || len(hl.Envelope) == 0 {
			return fail("malformed")
		}
		payload, at, err := evidence.VerifySigned(hl.Envelope, hl.Timestamp, PayloadTypeHead, trust.Keys, trust.Roots, nil)
		if err != nil {
			return fail("%v", err)
		}
		env, _ := evidence.UnmarshalEnvelope(hl.Envelope)
		keyID := env.Signatures[0].KeyID
		if err := trust.SignerValidAt(keyID, at); err != nil {
			return fail("signing key not valid at %s: %v", at.UTC().Format(time.RFC3339), err)
		}
		var h Head
		if err := json.Unmarshal(payload, &h); err != nil || h.Schema != HeadSchema || h.Entries < 1 || len(h.HeadHash) != 64 {
			return fail("not a ledger head")
		}
		out = append(out, VerifiedHead{Head: h, Line: i + 1, Time: at, KeyID: keyID})
	}
	if len(out) == 0 {
		return nil, errors.New("the heads file holds no head")
	}
	return out, nil
}

// InLedger reports whether ledger l contains head h as a prefix: l has at least h.Entries entries
// and entry h.Entries has hash h.HeadHash. When it does not, the reason says why.
func (h Head) InLedger(l *drift.Ledger) (bool, string) { return extends(l, h) }

// extends reports whether ledger l contains head h as a prefix.
func extends(l *drift.Ledger, h Head) (bool, string) {
	if h.Entries > len(l.Entries) {
		return false, fmt.Sprintf("the head has %d entries, the ledger only %d", h.Entries, len(l.Entries))
	}
	if got := l.Entries[h.Entries-1].Hash; got != h.HeadHash {
		return false, fmt.Sprintf("entry %d has hash %s, the head says %s", h.Entries, short(got), short(h.HeadHash))
	}
	return true, ""
}

// CheckPublishedHeads adds check P11 to a verified period pack report: the pack's ledger must
// extend every published head time-stamped before the pack's index. Heads time-stamped later are
// not applicable to this pack (they are reported, not checked). Heads are verified with the same
// trust as the pack (supplied keys, TSA roots and key history).
func (r *Report) CheckPublishedHeads(dir string, heads []byte, opts evidence.VerifyOptions) {
	r.CheckPublishedHeadsFS(os.DirFS(dir), heads, opts)
}

// CheckPublishedHeadsFS is CheckPublishedHeads for a period pack held by fsys (a directory or the
// in-memory copy of a ZIP archive).
func (r *Report) CheckPublishedHeadsFS(fsys fs.FS, heads []byte, opts evidence.VerifyOptions) {
	defer r.finish()
	const id, title = "P11", "Ledger extends every published head"
	if r.ledger == nil {
		r.add(id, title, false, "this period pack's ledger did not verify")
		return
	}
	vh, err := VerifyHeads(heads, evidence.ResolveTrustFS(fsys, opts))
	if err != nil {
		r.add(id, title, false, "published heads do not verify: "+err.Error())
		return
	}
	checked, later := 0, 0
	var newest *VerifiedHead
	for i := range vh {
		h := &vh[i]
		if h.Time.After(r.Time) {
			later++
			continue
		}
		if ok, why := extends(r.ledger, h.Head); !ok {
			r.add(id, title, false, fmt.Sprintf("head published %s (line %d) is not part of this ledger: %s",
				h.Time.UTC().Format(time.RFC3339), h.Line, why))
			return
		}
		checked++
		if newest == nil || h.Entries > newest.Entries {
			newest = h
		}
	}
	if checked == 0 {
		r.warn(id, title, fmt.Sprintf("none of the %d published head(s) is older than this pack (%s); nothing could be checked",
			len(vh), r.Time.UTC().Format(time.RFC3339)))
		return
	}
	detail := fmt.Sprintf("%d head(s) published before this pack are prefixes of its ledger; the latest (%s) covers %d of %d entries",
		checked, newest.Time.UTC().Format(time.RFC3339), newest.Entries, len(r.ledger.Entries))
	if later > 0 {
		detail += fmt.Sprintf("; %d later head(s) not applicable", later)
	}
	r.add(id, title, true, detail)
}
