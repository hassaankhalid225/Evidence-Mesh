package auditlog

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/merkle"
)

// Schemas and the DSSE payload type of a signed tree head.
const (
	SchemaTreeHead      = "https://evidencemesh.io/schemas/audit-tree-head/v1"
	SchemaExport        = "https://evidencemesh.io/schemas/audit-export/v1"
	SchemaHead          = "https://evidencemesh.io/schemas/audit-head/v1"
	SchemaConsistency   = "https://evidencemesh.io/schemas/audit-consistency/v1"
	PayloadTypeTreeHead = "application/vnd.evidencemesh.audit-tree-head+json; version=1"
)

// TreeHead is the signed statement about one organisation's log at one moment: how many entries
// it had and the RFC 6962 Merkle Tree Hash over them. It is the DSSE payload, as RFC 8785
// canonical JSON. IssuedAt is the signer's clock (RFC 3339 UTC, seconds); it is not a trusted
// time (no RFC 3161 token; ADR-0021 "Consequences").
type TreeHead struct {
	Schema       string `json:"schema"`
	Organisation string `json:"organisation"`
	TreeSize     int64  `json:"treeSize"`
	RootHash     string `json:"rootHash"` // lowercase hex SHA-256
	IssuedAt     string `json:"issuedAt"`
}

// Head is a signed tree head on its own (`emctl audit head`): what an auditor keeps to check
// later exports against.
type Head struct {
	Schema       string             `json:"schema"` // SchemaHead
	Organisation string             `json:"organisation"`
	KeyID        string             `json:"keyId"`
	TreeHead     *evidence.Envelope `json:"treeHead"`
}

// Export is a whole log with a signed tree head over exactly its entries
// (GET /api/v1/audit/export, `emctl audit export`). `emverify audit` checks it offline.
type Export struct {
	Schema       string             `json:"schema"` // SchemaExport
	Organisation string             `json:"organisation"`
	KeyID        string             `json:"keyId"` // the key that signed the tree head (also in the envelope)
	TreeHead     *evidence.Envelope `json:"treeHead"`
	Entries      []Entry            `json:"entries"`
}

// MarshalExport renders an export as indented JSON with a final newline. The layout carries no
// meaning: the verifier canonicalises every entry before hashing it.
func MarshalExport(x *Export) ([]byte, error) {
	b, err := json.MarshalIndent(x, "", " ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// MarshalHead renders a head file as indented JSON with a final newline.
func MarshalHead(h *Head) ([]byte, error) {
	b, err := json.MarshalIndent(h, "", " ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// Log is one organisation's audit log over a Store, with the reads, tree heads and exports built
// on it. It is safe for concurrent use when its store is.
type Log struct{ store Store }

// New returns the log kept in store.
func New(store Store) *Log { return &Log{store: store} }

// Org is the log's organisation.
func (l *Log) Org() string { return l.store.Org() }

// Store returns the log's store.
func (l *Log) Store() Store { return l.store }

// Append records e as the log's next entry (see Store.Append).
func (l *Log) Append(ctx context.Context, e Entry) (Entry, error) { return l.store.Append(ctx, e) }

// Size returns the number of entries.
func (l *Log) Size(ctx context.Context) (int64, error) { return l.store.Size(ctx) }

// Filter selects entries for List. Empty fields match everything; From and To bound Time
// (inclusive; zero means open).
type Filter struct {
	Subject string // exact
	Action  string // exact, or a prefix ending in "." ("run." matches run.read, run.pack, ...)
	Outcome string // exact
	From    time.Time
	To      time.Time
}

// Match reports whether e passes f.
func (f Filter) Match(e Entry) bool {
	if f.Subject != "" && e.Subject != f.Subject {
		return false
	}
	// Action matches exactly, or as a prefix when it ends in "." ("run." matches "run.read").
	if f.Action != "" && e.Action != f.Action && (!strings.HasSuffix(f.Action, ".") || !strings.HasPrefix(e.Action, f.Action)) {
		return false
	}
	if f.Outcome != "" && e.Outcome != f.Outcome {
		return false
	}
	if !f.From.IsZero() || !f.To.IsZero() {
		t, err := time.Parse(TimeLayout, e.Time)
		if err != nil || (!f.From.IsZero() && t.Before(f.From)) || (!f.To.IsZero() && t.After(f.To)) {
			return false
		}
	}
	return true
}

// listChunk is how many entries List reads from the store at a time.
const listChunk = 1000

// List returns up to limit entries that match f, newest first, among the entries with seq below
// before (before < 0: from the newest). next is the cursor for the following page (the seq of the
// last entry returned), or -1 when there are no more. size is the log's size when it was read.
func (l *Log) List(ctx context.Context, f Filter, before int64, limit int) (out []Entry, next, size int64, err error) {
	if size, err = l.store.Size(ctx); err != nil {
		return nil, -1, 0, err
	}
	if before < 0 || before > size {
		before = size
	}
	out = []Entry{}
	for end := before; end > 0 && len(out) < limit; {
		start := end - listChunk
		if start < 0 {
			start = 0
		}
		chunk, err := l.store.Entries(ctx, start, int(end-start))
		if err != nil {
			return nil, -1, size, err
		}
		if int64(len(chunk)) != end-start {
			return nil, -1, size, fmt.Errorf("%w: entries %d..%d are missing", ErrCorrupt, start, end-1)
		}
		for i := len(chunk) - 1; i >= 0 && len(out) < limit; i-- {
			if f.Match(chunk[i]) {
				out = append(out, chunk[i])
			}
			end = chunk[i].Seq
		}
		if len(out) >= limit {
			break
		}
	}
	next = -1
	if len(out) == limit && len(out) > 0 {
		last := out[len(out)-1].Seq
		// Only offer a next page when an older entry could still match.
		if last > 0 {
			next = last
		}
	}
	return out, next, size, nil
}

// snapshot reads every entry and checks that they form the log 0..n-1 of this organisation.
func (l *Log) snapshot(ctx context.Context) ([]Entry, []merkle.Hash, error) {
	entries, err := l.store.Entries(ctx, 0, 0)
	if err != nil {
		return nil, nil, err
	}
	hashes, err := LeafHashes(entries, l.Org())
	if err != nil {
		return nil, nil, err
	}
	return entries, hashes, nil
}

// LeafHashes checks that entries are the log 0..n-1 of org and returns their RFC 6962 leaf
// hashes (SHA-256(0x00 || canonical JSON)).
func LeafHashes(entries []Entry, org string) ([]merkle.Hash, error) {
	out := make([]merkle.Hash, len(entries))
	for i, e := range entries {
		if e.Seq != int64(i) || e.Org != org {
			return nil, fmt.Errorf("%w: entry %d has seq %d and org %q", ErrCorrupt, i, e.Seq, e.Org)
		}
		b, err := Encode(e)
		if err != nil {
			return nil, fmt.Errorf("%w: entry %d: %w", ErrCorrupt, i, err)
		}
		out[i] = merkle.LeafHash(b)
	}
	return out, nil
}

// SignTreeHead signs a tree head for org over the given leaf hashes, issued at now.
func SignTreeHead(org string, hashes []merkle.Hash, s evidence.Signer, now time.Time) (TreeHead, *evidence.Envelope, error) {
	if s == nil {
		return TreeHead{}, nil, errors.New("auditlog: no signing key for audit tree heads")
	}
	root := merkle.RootFromLeafHashes(hashes)
	th := TreeHead{Schema: SchemaTreeHead, Organisation: org, TreeSize: int64(len(hashes)),
		RootHash: hex.EncodeToString(root[:]), IssuedAt: now.UTC().Format(time.RFC3339)}
	payload, err := canon.Marshal(th)
	if err != nil {
		return TreeHead{}, nil, err
	}
	env, err := evidence.SignEnvelope(PayloadTypeTreeHead, payload, s)
	if err != nil {
		return TreeHead{}, nil, err
	}
	return th, env, nil
}

// SignedHead signs the log's current tree head (on demand: nothing is signed or stored unless
// someone asks).
func (l *Log) SignedHead(ctx context.Context, s evidence.Signer, now time.Time) (*Head, TreeHead, error) {
	_, hashes, err := l.snapshot(ctx)
	if err != nil {
		return nil, TreeHead{}, err
	}
	th, env, err := SignTreeHead(l.Org(), hashes, s, now)
	if err != nil {
		return nil, TreeHead{}, err
	}
	return &Head{Schema: SchemaHead, Organisation: l.Org(), KeyID: s.KeyID(), TreeHead: env}, th, nil
}

// Export returns every entry of the log with a tree head signed over exactly those entries.
func (l *Log) Export(ctx context.Context, s evidence.Signer, now time.Time) (*Export, TreeHead, error) {
	entries, hashes, err := l.snapshot(ctx)
	if err != nil {
		return nil, TreeHead{}, err
	}
	th, env, err := SignTreeHead(l.Org(), hashes, s, now)
	if err != nil {
		return nil, TreeHead{}, err
	}
	return &Export{Schema: SchemaExport, Organisation: l.Org(), KeyID: s.KeyID(), TreeHead: env, Entries: entries}, th, nil
}
