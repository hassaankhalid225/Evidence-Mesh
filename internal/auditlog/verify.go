package auditlog

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/merkle"
)

// Offline verification of audit exports and heads (`emverify audit`, `emctl audit verify` and
// `emctl audit consistency`). Every check is a fixed rule over the export's bytes and the trust
// material the verifier brings; nothing is taken from the server.

// MaxExportBytes caps the size of an export or head file read for verification (1 GiB).
const MaxExportBytes = 1 << 30

// Check is one verification result.
type Check struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// Report is the result of verifying an export (or a head file).
type Report struct {
	Kind         string  `json:"kind"` // "export" or "head"
	Organisation string  `json:"organisation"`
	TreeSize     int64   `json:"treeSize"`
	RootHash     string  `json:"rootHash"`
	KeyID        string  `json:"keyId"`
	IssuedAt     string  `json:"issuedAt"`
	Checks       []Check `json:"checks"`
	OK           bool    `json:"ok"`
}

func (r *Report) add(id, name string, err error, okDetail string) bool {
	c := Check{ID: id, Name: name, OK: err == nil, Detail: okDetail}
	if err != nil {
		c.Detail = err.Error()
	}
	r.Checks = append(r.Checks, c)
	return err == nil
}

func (r *Report) finish() *Report {
	r.OK = len(r.Checks) > 0
	for _, c := range r.Checks {
		r.OK = r.OK && c.OK
	}
	return r
}

// Trust is what a verifier brings: the public keys it trusts (by key ID), and optionally the
// publisher key history, which then decides whether the signing key was valid at the head's
// issue time.
type Trust struct {
	Keys    map[string]ed25519.PublicKey
	History *evidence.KeyHistory
}

// TrustKeys returns a Trust of the given public keys and no key history.
func TrustKeys(pubs ...ed25519.PublicKey) Trust {
	t := Trust{Keys: map[string]ed25519.PublicKey{}}
	for _, p := range pubs {
		t.Keys[evidence.KeyID(p)] = p
	}
	return t
}

// Verified is a parsed and checked export or head: its signed tree head and, for an export, the
// leaf hashes of its entries.
type Verified struct {
	Kind    string
	Head    TreeHead
	KeyID   string
	Entries []Entry
	Hashes  []merkle.Hash // nil for a head file
}

// strictDecode decodes JSON b into v with unknown fields refused and nothing after the value.
func strictDecode(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing data after the JSON value")
	}
	return nil
}

// rawExport is Export with its entries kept as raw JSON, so each can be checked for duplicate keys
// and canonicalised before it is decoded.
type rawExport struct {
	Schema       string             `json:"schema"`
	Organisation string             `json:"organisation"`
	KeyID        string             `json:"keyId"`
	TreeHead     *evidence.Envelope `json:"treeHead"`
	Entries      []json.RawMessage  `json:"entries"`
}

// Verify checks an export or a head file (told apart by its schema). A head file gets the
// format, signature and key checks (A01, A03, A04); an export gets every check A01-A06. With
// previous (an earlier export or head of the same organisation), A07 checks that this one extends
// it: an RFC 6962 consistency proof from the earlier tree head to this one. The returned Verified
// is nil when the file cannot be parsed at all.
func Verify(data []byte, trust Trust, previous []byte) (*Report, *Verified) {
	r := &Report{}
	v, ok := parseAndCheck(r, data, trust)
	if ok && previous != nil {
		pr := &Report{}
		pv, pok := parseAndCheck(pr, previous, trust)
		var err error
		switch {
		case !pok:
			err = fmt.Errorf("the earlier %s does not verify: %s", kindOr(pv, "file"), firstFailure(pr))
		case v.Kind != "export":
			err = errors.New("a consistency check needs this file to be an export (with entries)")
		default:
			var proof *ConsistencyProof
			if proof, err = Consistency(pv, v); err == nil {
				r.add("A07", "append-only: extends the earlier tree head", nil, fmt.Sprintf(
					"the earlier %s (%d entries, issued %s) is a prefix of this log: RFC 6962 consistency proof with %d hashes verifies",
					pv.Kind, pv.Head.TreeSize, pv.Head.IssuedAt, len(proof.Proof)))
				return r.finish(), v
			}
		}
		r.add("A07", "append-only: extends the earlier tree head", err, "")
	}
	return r.finish(), v
}

func kindOr(v *Verified, def string) string {
	if v == nil {
		return def
	}
	return v.Kind
}

func firstFailure(r *Report) string {
	for _, c := range r.Checks {
		if !c.OK {
			return c.ID + " " + c.Detail
		}
	}
	return "no checks ran"
}

// parseAndCheck runs A01-A06 on data. ok is true when every check that ran passed.
func parseAndCheck(r *Report, data []byte, trust Trust) (*Verified, bool) {
	const a01 = "format"
	if len(data) > MaxExportBytes {
		r.add("A01", a01, fmt.Errorf("file is larger than %d bytes", MaxExportBytes), "")
		return nil, false
	}
	var probe struct {
		Schema string `json:"schema"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		r.add("A01", a01, fmt.Errorf("not JSON: %w", err), "")
		return nil, false
	}
	v := &Verified{}
	var env *evidence.Envelope
	var org, keyID string
	var raws []json.RawMessage
	switch probe.Schema {
	case SchemaExport:
		var x rawExport
		if err := strictDecode(data, &x); err != nil {
			r.add("A01", a01, fmt.Errorf("export: %w", err), "")
			return nil, false
		}
		if x.Entries == nil {
			r.add("A01", a01, errors.New("export: entries is missing"), "")
			return nil, false
		}
		v.Kind, env, org, keyID, raws = "export", x.TreeHead, x.Organisation, x.KeyID, x.Entries
	case SchemaHead:
		var h Head
		if err := strictDecode(data, &h); err != nil {
			r.add("A01", a01, fmt.Errorf("head: %w", err), "")
			return nil, false
		}
		v.Kind, env, org, keyID = "head", h.TreeHead, h.Organisation, h.KeyID
	default:
		r.add("A01", a01, fmt.Errorf("schema %q is neither %s nor %s", probe.Schema, SchemaExport, SchemaHead), "")
		return nil, false
	}
	r.Kind, r.Organisation, r.KeyID = v.Kind, org, keyID
	switch {
	case !ValidOrg(org):
		r.add("A01", a01, fmt.Errorf("organisation %q is not an organisation ID", org), "")
		return v, false
	case env == nil || len(env.Signatures) != 1:
		r.add("A01", a01, errors.New("treeHead must be a DSSE envelope with exactly one signature"), "")
		return v, false
	case env.Signatures[0].KeyID != keyID:
		r.add("A01", a01, fmt.Errorf("keyId %.16s… is not the key ID in the tree head's signature", keyID), "")
		return v, false
	}
	r.add("A01", a01, nil, fmt.Sprintf("%s of organisation %q", v.Kind, org))

	ok := true
	if v.Kind == "export" {
		ok = checkEntries(r, v, org, raws)
	}

	// A03: the tree head's signature, by a trusted key, over a well-formed head of this organisation.
	payload, kid, err := evidence.VerifyEnvelope(env, PayloadTypeTreeHead, trust.Keys)
	if err == nil {
		err = parseTreeHead(payload, &v.Head)
	}
	if err == nil && v.Head.Organisation != org {
		err = fmt.Errorf("the signed head is for organisation %q, the file says %q", v.Head.Organisation, org)
	}
	v.KeyID = kid
	if !r.add("A03", "tree head signature", err, fmt.Sprintf("signed by trusted key %.16s…: %d entries, root %.16s…, issued %s",
		kid, v.Head.TreeSize, v.Head.RootHash, v.Head.IssuedAt)) {
		return v, false
	}
	r.TreeSize, r.RootHash, r.IssuedAt = v.Head.TreeSize, v.Head.RootHash, v.Head.IssuedAt

	// A04: the key's validity at the head's issue time, per the key history (when given).
	if trust.History != nil {
		at, _ := time.Parse(time.RFC3339, v.Head.IssuedAt)
		err := trust.History.ValidAt(kid, at)
		ok = r.add("A04", "signing key valid at the issue time (key history)", err,
			"the key history lists the key as valid at the head's issue time (the signer's clock, not a trusted time)") && ok
	} else {
		r.add("A04", "signing key valid at the issue time (key history)", nil, "skipped: no key history given (--key-history)")
	}
	if v.Kind != "export" || !ok {
		return v, ok
	}

	// A05: the tree recomputed from the entries is the signed one.
	root := merkle.RootFromLeafHashes(v.Hashes)
	var rerr error
	switch {
	case int64(len(v.Hashes)) != v.Head.TreeSize:
		rerr = fmt.Errorf("the export has %d entries; the signed head says %d (entries were removed or added)", len(v.Hashes), v.Head.TreeSize)
	case hex.EncodeToString(root[:]) != v.Head.RootHash:
		rerr = fmt.Errorf("the Merkle root over the entries is %x…, the signed head says %.16s… (an entry was edited, removed, added or reordered)", root[:8], v.Head.RootHash)
	}
	if !r.add("A05", "entries match the signed tree head (RFC 6962 root)", rerr, fmt.Sprintf("%d entries hash to the signed root", len(v.Hashes))) {
		return v, false
	}

	// A06: every entry's inclusion proof against the signed root (RFC 9162 §2.1.3.2). Implied by
	// A05; checked separately so a verifier sees the per-entry proofs work.
	var ierr error
	for i := range v.Hashes {
		p, err := merkle.InclusionProof(v.Hashes, i)
		if err == nil {
			err = merkle.VerifyInclusion(v.Hashes[i], i, len(v.Hashes), p, root)
		}
		if err != nil {
			ierr = fmt.Errorf("entry %d: %w", i, err)
			break
		}
	}
	ok = r.add("A06", "every entry included at its position", ierr, fmt.Sprintf("%d inclusion proofs verify", len(v.Hashes))) && ok
	return v, ok
}

// checkEntries runs A02: every entry canonical (no duplicate keys), valid, at its seq, of org.
func checkEntries(r *Report, v *Verified, org string, raws []json.RawMessage) bool {
	v.Entries = make([]Entry, 0, len(raws))
	v.Hashes = make([]merkle.Hash, 0, len(raws))
	var err error
	for i, raw := range raws {
		var c []byte
		if c, err = canon.Canonicalize(raw); err != nil {
			err = fmt.Errorf("entry %d: %w", i, err)
			break
		}
		var e Entry
		if e, err = Decode(c); err != nil {
			err = fmt.Errorf("entry %d: %w", i, err)
			break
		}
		if e.Seq != int64(i) {
			err = fmt.Errorf("entry %d has seq %d (an entry was removed, added or moved)", i, e.Seq)
			break
		}
		if e.Org != org {
			err = fmt.Errorf("entry %d belongs to organisation %q, not %q", i, e.Org, org)
			break
		}
		v.Entries = append(v.Entries, e)
		v.Hashes = append(v.Hashes, merkle.LeafHash(c))
	}
	return r.add("A02", "entries well formed, in order, of this organisation", err, fmt.Sprintf("%d entries", len(raws)))
}

func parseTreeHead(payload []byte, th *TreeHead) error {
	c, err := canon.Canonicalize(payload)
	if err != nil || !bytes.Equal(c, payload) {
		return errors.New("the tree head is not RFC 8785 canonical JSON")
	}
	if err := strictDecode(payload, th); err != nil {
		return fmt.Errorf("tree head: %w", err)
	}
	t, err := time.Parse(time.RFC3339, th.IssuedAt)
	switch {
	case th.Schema != SchemaTreeHead:
		return fmt.Errorf("tree head schema %q, want %s", th.Schema, SchemaTreeHead)
	case !ValidOrg(th.Organisation):
		return fmt.Errorf("tree head organisation %q is not an organisation ID", th.Organisation)
	case th.TreeSize < 0:
		return errors.New("tree head size is negative")
	case len(th.RootHash) != 64 || hexErr(th.RootHash) != nil:
		return errors.New("tree head root is not 64 lowercase hex digits")
	case err != nil || t.UTC().Format(time.RFC3339) != th.IssuedAt:
		return errors.New("tree head issuedAt is not an RFC 3339 UTC time")
	}
	return nil
}

func hexErr(s string) error {
	b, err := hex.DecodeString(s)
	if err == nil && hex.EncodeToString(b) != s {
		return errors.New("not lowercase")
	}
	return err
}

// ConsistencyProof shows that the log of an earlier tree head is a prefix of a later one (RFC
// 6962 §2.1.2). `emctl audit consistency OLD NEW` writes it.
type ConsistencyProof struct {
	Schema       string   `json:"schema"` // SchemaConsistency
	Organisation string   `json:"organisation"`
	FirstSize    int64    `json:"firstSize"`
	FirstRoot    string   `json:"firstRoot"`
	SecondSize   int64    `json:"secondSize"`
	SecondRoot   string   `json:"secondRoot"`
	Proof        []string `json:"proof"` // hex hashes, in RFC 6962 order
}

// Consistency builds the RFC 6962 consistency proof from older's signed tree head to newer's
// (an export: its entries are needed to build the proof) and verifies it against both signed
// roots. older and newer must have passed Verify.
func Consistency(older, newer *Verified) (*ConsistencyProof, error) {
	if older == nil || newer == nil {
		return nil, errors.New("auditlog: consistency needs two verified files")
	}
	if newer.Hashes == nil {
		return nil, errors.New("auditlog: the later file must be an export (with entries)")
	}
	m, n := older.Head.TreeSize, newer.Head.TreeSize
	switch {
	case older.Head.Organisation != newer.Head.Organisation:
		return nil, fmt.Errorf("auditlog: the heads are of different organisations (%q, %q)", older.Head.Organisation, newer.Head.Organisation)
	case m > n:
		return nil, fmt.Errorf("auditlog: the earlier head has %d entries, the later only %d: entries were removed (the log was truncated or rebuilt)", m, n)
	}
	cp := &ConsistencyProof{Schema: SchemaConsistency, Organisation: newer.Head.Organisation, FirstSize: m, FirstRoot: older.Head.RootHash,
		SecondSize: n, SecondRoot: newer.Head.RootHash, Proof: []string{}}
	oldRoot, err1 := decodeHash(older.Head.RootHash)
	newRoot, err2 := decodeHash(newer.Head.RootHash)
	if err := errors.Join(err1, err2); err != nil {
		return nil, err
	}
	if m == 0 {
		// Every log extends the empty one; its root must be the empty tree's.
		if oldRoot != merkle.RootFromLeafHashes(nil) {
			return nil, errors.New("auditlog: the earlier head has 0 entries but not the empty tree's root")
		}
		return cp, nil
	}
	proof, err := merkle.ConsistencyProof(newer.Hashes, int(m))
	if err != nil {
		return nil, err
	}
	if err := merkle.VerifyConsistency(int(m), int(n), proof, oldRoot, newRoot); err != nil {
		return nil, fmt.Errorf("auditlog: the later log does not extend the earlier tree head (an entry the earlier head covers was edited, removed or reordered): %w", err)
	}
	for _, h := range proof {
		cp.Proof = append(cp.Proof, hex.EncodeToString(h[:]))
	}
	return cp, nil
}

// VerifyConsistencyProof checks a ConsistencyProof on its own (no entries needed).
func VerifyConsistencyProof(cp *ConsistencyProof) error {
	oldRoot, err1 := decodeHash(cp.FirstRoot)
	newRoot, err2 := decodeHash(cp.SecondRoot)
	if err := errors.Join(err1, err2); err != nil {
		return err
	}
	if cp.FirstSize == 0 {
		if oldRoot != merkle.RootFromLeafHashes(nil) || len(cp.Proof) != 0 {
			return merkle.ErrConsistencyInvalid
		}
		return nil
	}
	proof := make([]merkle.Hash, len(cp.Proof))
	for i, s := range cp.Proof {
		h, err := decodeHash(s)
		if err != nil {
			return err
		}
		proof[i] = h
	}
	return merkle.VerifyConsistency(int(cp.FirstSize), int(cp.SecondSize), proof, oldRoot, newRoot)
}

func decodeHash(s string) (merkle.Hash, error) {
	var h merkle.Hash
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != len(h) {
		return h, fmt.Errorf("auditlog: %q is not a SHA-256 hash in hex", s)
	}
	copy(h[:], b)
	return h, nil
}
