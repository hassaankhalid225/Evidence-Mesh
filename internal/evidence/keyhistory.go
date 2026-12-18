package evidence

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
)

// Publisher key history (PRD FR-EVD-11, ADR-0007).
//
// The history is an append-only JSON Lines file. Each line is one key event (add, retire or
// revoke) wrapped in a DSSE envelope, signed by a key that is valid at that moment, and
// RFC 3161 time-stamped over the signature. The signed payload carries the event's sequence
// number and the SHA-256 of the previous payload, so events cannot be dropped, reordered or
// rewritten without breaking a signature. Event times are the TSA times; nothing the publisher
// asserts about time is trusted except a revocation's compromisedSince.
//
// The first event adds the root key and is signed by it; a verifier must obtain that root key
// independently. A key may sign packs from the TSA time of its add event until it is retired.
// A revoked key is invalid for every signature time-stamped at or after compromisedSince — and
// so is everything it signed from then on, including keys it added. Packs signed before that
// time remain verifiable, which is what makes rotation and revocation safe for old evidence.

// FileKeyHistory is the path of the key history inside a pack or a key directory.
const FileKeyHistory = DirKeys + "/history.jsonl"

// PayloadTypeKeyEvent is the DSSE payload type of one key-history event.
const PayloadTypeKeyEvent = "application/vnd.evidencemesh.key-event+json; version=1"

// KeyEventType names what a key event does.
type KeyEventType string

// Key event types.
const (
	KeyAdd    KeyEventType = "add"    // introduce a key; it may sign from this event's time
	KeyRetire KeyEventType = "retire" // the key stops signing from this event's time
	KeyRevoke KeyEventType = "revoke" // the key is compromised since CompromisedSince
)

// KeyEvent is one change to the publisher's set of signing keys.
type KeyEvent struct {
	Type  KeyEventType `json:"type"`
	KeyID string       `json:"keyId"`
	// PublicKey is the base64 raw Ed25519 public key (add events only).
	PublicKey string `json:"publicKey,omitempty"`
	// CompromisedSince is RFC 3339 UTC (revoke events only); it must not be after the event.
	CompromisedSince string `json:"compromisedSince,omitempty"`
	Reason           string `json:"reason,omitempty"`
}

// keyEventPayload is what is signed: the event bound to its position in the chain.
type keyEventPayload struct {
	Seq      int      `json:"seq"`
	PrevHash string   `json:"prevHash"`
	Event    KeyEvent `json:"event"`
}

// keyHistoryLine is one line of history.jsonl.
type keyHistoryLine struct {
	Envelope  *Envelope `json:"envelope"`
	Timestamp []byte    `json:"timestamp"` // RFC 3161 TimeStampToken over the signature bytes
}

// KeyStatus is what the history says about one key.
type KeyStatus struct {
	KeyID            string            `json:"keyId"`
	Public           ed25519.PublicKey `json:"-"`
	AddedAt          time.Time         `json:"addedAt"`
	AddedBy          string            `json:"addedBy"`
	RetiredAt        *time.Time        `json:"retiredAt,omitempty"`
	CompromisedSince *time.Time        `json:"compromisedSince,omitempty"`
}

// Key states as of a history's last event (KeyStatus.Status).
const (
	KeyStatusActive  = "active"
	KeyStatusRetired = "retired"
	KeyStatusRevoked = "revoked"
)

// Status is the key's state as of the history's last event: revoked (compromised since a time),
// retired, or active. It reads no clock, so the same history always gives the same status.
func (k *KeyStatus) Status() string {
	switch {
	case k.CompromisedSince != nil:
		return KeyStatusRevoked
	case k.RetiredAt != nil:
		return KeyStatusRetired
	}
	return KeyStatusActive
}

// KeyHistory is a verified and evaluated key history.
type KeyHistory struct {
	Root    string                `json:"root"` // key ID of the root (first) key
	Keys    map[string]*KeyStatus `json:"keys"`
	Events  int                   `json:"events"`
	Ignored []int                 `json:"ignored,omitempty"` // seq of events signed by a key not valid at that time
	Head    string                `json:"head"`              // SHA-256 of the last payload
}

// ValidAt reports whether keyID may sign at time t: added at or before t, not retired at or
// before t, and not compromised at or before t.
func (h *KeyHistory) ValidAt(keyID string, t time.Time) error {
	k, ok := h.Keys[keyID]
	switch {
	case !ok:
		return fmt.Errorf("key %s is not in the key history", short(keyID))
	case t.Before(k.AddedAt):
		return fmt.Errorf("key %s was used at %s, before it was added at %s", short(keyID), rfc(t), rfc(k.AddedAt))
	case k.RetiredAt != nil && !t.Before(*k.RetiredAt):
		return fmt.Errorf("key %s was used at %s, after it was retired at %s", short(keyID), rfc(t), rfc(*k.RetiredAt))
	case k.CompromisedSince != nil && !t.Before(*k.CompromisedSince):
		return fmt.Errorf("key %s was used at %s; it is revoked as compromised since %s", short(keyID), rfc(t), rfc(*k.CompromisedSince))
	}
	return nil
}

// PublicKeys returns every key the history has added (valid or not at any given time).
func (h *KeyHistory) PublicKeys() map[string]ed25519.PublicKey {
	out := map[string]ed25519.PublicKey{}
	for id, k := range h.Keys {
		out[id] = k.Public
	}
	return out
}

// record is one cryptographically checked event.
type record struct {
	seq    int
	signer string
	at     time.Time
	ev     KeyEvent
	since  time.Time // parsed CompromisedSince
	// payloadSHA256 is the SHA-256 of the signed payload (what the next event's prevHash names).
	payloadSHA256 string
}

// EvaluateKeyHistory verifies a history file and computes each key's validity.
//
// anchors are independently obtained publisher keys; the root (first) key must be one of them.
// If anchors is empty the root is accepted as is (integrity only, not authorship — the caller
// must say so). roots are the trusted TSA roots (nil skips chain validation, as VerifyToken).
func EvaluateKeyHistory(data []byte, anchors map[string]ed25519.PublicKey, roots *x509.CertPool) (*KeyHistory, error) {
	recs, head, err := checkKeyChain(data, roots)
	if err != nil {
		return nil, err
	}
	root := recs[0].signer
	if len(anchors) > 0 {
		if _, ok := anchors[root]; !ok {
			return nil, fmt.Errorf("evidence: key history root %s is not an independently supplied key", short(root))
		}
	}
	h := evaluate(recs)
	h.Root, h.Events, h.Head = root, len(recs), head
	return h, nil
}

// KeyLogEntry is one event of a verified key history, as the publisher recorded it: its position
// in the chain, the event, the key that signed it, its RFC 3161 time and the SHA-256 of its signed
// payload (the chain link the next event names). Ignored is true when the event does not count
// because its signer was not valid at that time (KeyHistory.Ignored).
type KeyLogEntry struct {
	Seq           int       `json:"seq"`
	Event         KeyEvent  `json:"event"`
	Signer        string    `json:"signer"`
	At            time.Time `json:"at"`
	PayloadSHA256 string    `json:"payloadSha256"`
	Ignored       bool      `json:"ignored"`
}

// EvaluateKeyHistoryLog is EvaluateKeyHistory that also returns every event in chain order, for
// a reader who wants to see the history rather than only its outcome (the key history page, PRD
// F-EVD-10). The checks and the outcome are exactly EvaluateKeyHistory's: it calls the same
// functions on the same bytes.
func EvaluateKeyHistoryLog(data []byte, anchors map[string]ed25519.PublicKey, roots *x509.CertPool) (*KeyHistory, []KeyLogEntry, error) {
	h, err := EvaluateKeyHistory(data, anchors, roots)
	if err != nil {
		return nil, nil, err
	}
	recs, _, err := checkKeyChain(data, roots)
	if err != nil { // cannot happen: EvaluateKeyHistory ran the same check on the same bytes
		return nil, nil, err
	}
	ignored := map[int]bool{}
	for _, n := range h.Ignored {
		ignored[n] = true
	}
	log := make([]KeyLogEntry, 0, len(recs))
	for _, r := range recs {
		log = append(log, KeyLogEntry{Seq: r.seq, Event: r.ev, Signer: r.signer, At: r.at, PayloadSHA256: r.payloadSHA256, Ignored: ignored[r.seq]})
	}
	return h, log, nil
}

// checkKeyChain parses the history and checks structure, chain links, signatures (each by a key
// introduced earlier in the history), canonical payloads and time-stamps.
func checkKeyChain(data []byte, roots *x509.CertPool) ([]record, string, error) {
	var recs []record
	known := map[string]ed25519.PublicKey{}
	prev := ""
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for n := 0; sc.Scan(); n++ {
		fail := func(format string, a ...any) error {
			return fmt.Errorf("evidence: key history line %d: %s", n+1, fmt.Sprintf(format, a...))
		}
		var line keyHistoryLine
		if err := json.Unmarshal(sc.Bytes(), &line); err != nil || line.Envelope == nil {
			return nil, "", fail("not a key event line")
		}
		if len(line.Envelope.Signatures) != 1 {
			return nil, "", fail("want exactly one signature, got %d", len(line.Envelope.Signatures))
		}
		raw, err := base64.StdEncoding.DecodeString(line.Envelope.Payload)
		if err != nil {
			return nil, "", fail("payload is not base64")
		}
		var p keyEventPayload
		if err := json.Unmarshal(raw, &p); err != nil || !isCanonical(raw) {
			return nil, "", fail("payload is not canonical key-event JSON")
		}
		if p.Seq != n || p.PrevHash != prev {
			return nil, "", fail("chain broken (seq %d, want %d; or previous hash differs)", p.Seq, n)
		}
		signer := line.Envelope.Signatures[0].KeyID
		ev := p.Event
		if ev.Type == KeyAdd {
			pub, err := decodeEventKey(ev)
			if err != nil {
				return nil, "", fail("%v", err)
			}
			if _, dup := known[ev.KeyID]; dup && n > 0 {
				return nil, "", fail("key %s added twice", short(ev.KeyID))
			}
			if n == 0 {
				if signer != ev.KeyID {
					return nil, "", fail("the first event must add the root key, signed by itself")
				}
				known[ev.KeyID] = pub
			}
		} else if n == 0 {
			return nil, "", fail("the first event must add the root key")
		}
		pub, ok := known[signer]
		if !ok {
			return nil, "", fail("signed by unknown key %s", short(signer))
		}
		if _, _, err := VerifyEnvelope(line.Envelope, PayloadTypeKeyEvent, map[string]ed25519.PublicKey{signer: pub}); err != nil {
			return nil, "", fail("%v", err)
		}
		sig, err := SignatureBytes(line.Envelope)
		if err != nil {
			return nil, "", fail("%v", err)
		}
		info, err := VerifyToken(line.Timestamp, sig, roots)
		if err != nil {
			return nil, "", fail("time-stamp: %v", err)
		}
		r := record{seq: n, signer: signer, at: info.Time.UTC(), ev: ev}
		if len(recs) > 0 && r.at.Before(recs[len(recs)-1].at) {
			return nil, "", fail("time-stamp %s is earlier than the previous event's", rfc(r.at))
		}
		switch ev.Type {
		case KeyAdd:
		case KeyRetire, KeyRevoke:
			if _, ok := known[ev.KeyID]; !ok {
				return nil, "", fail("%s of a key that was never added", ev.Type)
			}
			if ev.Type == KeyRevoke {
				if r.since, err = time.Parse(time.RFC3339Nano, ev.CompromisedSince); err != nil || r.since.After(r.at) {
					return nil, "", fail("compromisedSince must be an RFC 3339 time not after the event")
				}
			}
		default:
			return nil, "", fail("unknown event type %q", ev.Type)
		}
		sum := sha256.Sum256(raw)
		prev = hex.EncodeToString(sum[:])
		r.payloadSHA256 = prev
		recs = append(recs, r)
		// A key added by this event can sign from the next event on.
		if ev.Type == KeyAdd {
			pubAdded, _ := decodeEventKey(ev)
			known[ev.KeyID] = pubAdded
		}
	}
	if err := sc.Err(); err != nil {
		return nil, "", fmt.Errorf("evidence: key history: %w", err)
	}
	if len(recs) == 0 {
		return nil, "", errors.New("evidence: key history is empty")
	}
	return recs, prev, nil
}

func decodeEventKey(ev KeyEvent) (ed25519.PublicKey, error) {
	b, err := base64.StdEncoding.DecodeString(ev.PublicKey)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, errors.New("add event without a valid Ed25519 public key")
	}
	pub := ed25519.PublicKey(b)
	if KeyID(pub) != ev.KeyID {
		return nil, errors.New("add event key ID does not match its public key")
	}
	return pub, nil
}

// evaluate computes key validity. An event counts only if its signer was valid at the event time
// (a key may always revoke itself). Revocations are applied as a monotone fixpoint: revoking a
// key voids every later event it signed, which may void keys it added, and so on. Revocations
// only ever grow, so the loop terminates.
func evaluate(recs []record) *KeyHistory {
	revoked := map[string]time.Time{}
	for iter := 0; ; iter++ {
		keys := map[string]*KeyStatus{}
		var ignored []int
		next := map[string]time.Time{}
		for k, v := range revoked {
			next[k] = v
		}
		active := func(id string, t time.Time) bool {
			k, ok := keys[id]
			if !ok || t.Before(k.AddedAt) || (k.RetiredAt != nil && !t.Before(*k.RetiredAt)) {
				return false
			}
			c, rev := revoked[id]
			return !rev || t.Before(c)
		}
		for _, r := range recs {
			selfRevoke := r.ev.Type == KeyRevoke && r.ev.KeyID == r.signer && keys[r.signer] != nil
			if r.seq > 0 && !selfRevoke && !active(r.signer, r.at) {
				ignored = append(ignored, r.seq)
				continue
			}
			switch r.ev.Type {
			case KeyAdd:
				pub, _ := decodeEventKey(r.ev)
				keys[r.ev.KeyID] = &KeyStatus{KeyID: r.ev.KeyID, Public: pub, AddedAt: r.at, AddedBy: r.signer}
			case KeyRetire:
				if k := keys[r.ev.KeyID]; k != nil && k.RetiredAt == nil {
					t := r.at
					k.RetiredAt = &t
				}
			case KeyRevoke:
				if c, ok := next[r.ev.KeyID]; !ok || r.since.Before(c) {
					next[r.ev.KeyID] = r.since
				}
			}
		}
		if equalTimes(next, revoked) || iter > 2*len(recs) {
			for id, c := range revoked {
				if k := keys[id]; k != nil {
					t := c
					k.CompromisedSince = &t
				}
			}
			return &KeyHistory{Keys: keys, Ignored: ignored}
		}
		revoked = next
	}
}

func equalTimes(a, b map[string]time.Time) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || !w.Equal(v) {
			return false
		}
	}
	return true
}

// AppendKeyEvent signs ev with s, time-stamps it and appends it to the history at path (created
// if missing). It refuses events the history would not accept from s at this moment, so a
// publisher cannot accidentally write an event that verifiers will ignore.
func AppendKeyEvent(ctx context.Context, path string, ev KeyEvent, s Signer, tsa Timestamper, roots *x509.CertPool) error {
	data, err := os.ReadFile(path) // #nosec G304 -- operator-chosen key directory
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var recs []record
	prev := ""
	if len(data) > 0 {
		if recs, prev, err = checkKeyChain(data, roots); err != nil {
			return err
		}
	}
	if len(recs) == 0 && (ev.Type != KeyAdd || ev.KeyID != s.KeyID()) {
		return errors.New("evidence: the first key event must add the signing key itself (the root key)")
	}
	payload, err := canon.Marshal(keyEventPayload{Seq: len(recs), PrevHash: prev, Event: ev})
	if err != nil {
		return err
	}
	envJSON, tok, err := SignAndStamp(ctx, s, tsa, PayloadTypeKeyEvent, payload)
	if err != nil {
		return err
	}
	env, err := UnmarshalEnvelope(envJSON)
	if err != nil {
		return err
	}
	line, err := json.Marshal(keyHistoryLine{Envelope: env, Timestamp: tok})
	if err != nil {
		return err
	}
	out := append(append(bytes.Clone(data), line...), '\n')
	// Check the result before writing: the new event must be accepted, not ignored.
	newRecs, _, err := checkKeyChain(out, roots)
	if err != nil {
		return err
	}
	if h := evaluate(newRecs); len(h.Ignored) > 0 && h.Ignored[len(h.Ignored)-1] == len(newRecs)-1 {
		return fmt.Errorf("evidence: key %s is not valid to sign key events now (retired or revoked)", short(s.KeyID()))
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// AddKeyEvent is a convenience constructor for an add event.
func AddKeyEvent(pub ed25519.PublicKey, reason string) KeyEvent {
	return KeyEvent{Type: KeyAdd, KeyID: KeyID(pub), PublicKey: base64.StdEncoding.EncodeToString(pub), Reason: reason}
}

// SortedKeyIDs returns the history's key IDs in the order they were added.
func (h *KeyHistory) SortedKeyIDs() []string {
	ids := make([]string, 0, len(h.Keys))
	for id := range h.Keys {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := h.Keys[ids[i]], h.Keys[ids[j]]
		if !a.AddedAt.Equal(b.AddedAt) {
			return a.AddedAt.Before(b.AddedAt)
		}
		return ids[i] < ids[j]
	})
	return ids
}

func rfc(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// resolveKeyHistory loads the key history to use for a pack or bundle: the independently
// supplied one (opts.KeyHistory) if any, else the shipped keys/history.jsonl, else none. source
// says which ("supplied", "shipped" or "").
func resolveKeyHistory(fsys fs.FS, opts VerifyOptions, anchors map[string]ed25519.PublicKey, roots *x509.CertPool) (*KeyHistory, string, error) {
	data, source := opts.KeyHistory, "supplied"
	if data == nil {
		b, err := fs.ReadFile(fsys, FileKeyHistory)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, "", nil
		}
		if err != nil {
			return nil, "shipped", err
		}
		data, source = b, "shipped"
	}
	h, err := EvaluateKeyHistory(data, anchors, roots)
	return h, source, err
}

// earlyRoots returns the TSA roots the verifier will use (as V04 decides), for checks that must
// run before V04 is reported. A corrupt shipped root yields nil; V04 reports it.
func earlyRoots(fsys fs.FS, opts VerifyOptions) *x509.CertPool {
	if opts.TSARoots != nil {
		return opts.TSARoots
	}
	b, err := fs.ReadFile(fsys, FileTSARoot)
	if err != nil {
		return nil
	}
	pool, err := PoolFromPEM(b)
	if err != nil {
		return nil
	}
	return pool
}

// checkSignerValidity adds V17: each signing key was valid, per the key history, at the RFC 3161
// time of what it signed.
func checkSignerValidity(rep *Report, hist *KeyHistory, source string, histErr error, planEnv, manEnv *Envelope) {
	const id, title = "V17", "Signing key valid at signing time (key history)"
	switch {
	case histErr != nil:
		rep.add(id, title, false, source+" key history rejected: "+histErr.Error())
		return
	case hist == nil:
		rep.warn(id, title, "No key history supplied or shipped: key rotation and revocation cannot be checked.")
		return
	}
	var problems []string
	for _, s := range []struct {
		name string
		env  *Envelope
		at   time.Time
	}{{"plan", planEnv, rep.PlanTime}, {"manifest", manEnv, rep.ManifestTime}} {
		if s.env == nil || len(s.env.Signatures) == 0 || s.at.IsZero() {
			continue // V02/V03/V05/V06 already failed
		}
		if err := hist.ValidAt(s.env.Signatures[0].KeyID, s.at); err != nil {
			problems = append(problems, s.name+": "+err.Error())
		}
	}
	if len(problems) > 0 {
		rep.add(id, title, false, strings.Join(problems, "; "))
		return
	}
	detail := fmt.Sprintf("%s history: %d events, %d keys, root %s", source, hist.Events, len(hist.Keys), short(hist.Root))
	if len(hist.Ignored) > 0 {
		detail += fmt.Sprintf("; %d event(s) ignored (signed by a key not valid at the time)", len(hist.Ignored))
	}
	if source == "shipped" && rep.hasWarning("V01") {
		rep.warn(id, title, detail+". The history's root was not independently supplied.")
		return
	}
	rep.add(id, title, true, detail)
}
