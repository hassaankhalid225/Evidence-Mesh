package watch

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
)

// Chain is an append-only, hash-chained JSON-lines log (the change log and the link log). Each
// line is {seq, prevHash, body, hash} with hash = SHA-256 of the canonical JSON of the line
// without its hash. Loading verifies the whole chain, so an edited or removed line is detected.
type Chain struct {
	Records []Record
}

// Record is one line of a Chain.
type Record struct {
	Seq      int             `json:"seq"`
	PrevHash string          `json:"prevHash"`
	Body     json.RawMessage `json:"body"`
	Hash     string          `json:"hash"`
}

func (r Record) computeHash() (string, error) {
	b, err := canon.Marshal(struct {
		Seq      int             `json:"seq"`
		PrevHash string          `json:"prevHash"`
		Body     json.RawMessage `json:"body"`
	}{r.Seq, r.PrevHash, r.Body})
	if err != nil {
		return "", err
	}
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:]), nil
}

// Append adds body (marshalled canonically) and returns the new record.
func (c *Chain) Append(body any) (Record, error) {
	b, err := canon.Marshal(body)
	if err != nil {
		return Record{}, err
	}
	r := Record{Seq: len(c.Records), Body: b}
	if n := len(c.Records); n > 0 {
		r.PrevHash = c.Records[n-1].Hash
	}
	if r.Hash, err = r.computeHash(); err != nil {
		return Record{}, err
	}
	c.Records = append(c.Records, r)
	return r, nil
}

// LoadChain reads and verifies a chain; a missing file is an empty chain.
func LoadChain(path string) (*Chain, error) {
	f, err := os.Open(path) // #nosec G304 -- operator-chosen store
	if errors.Is(err, os.ErrNotExist) {
		return &Chain{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	c := &Chain{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for n := 1; sc.Scan(); n++ {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var r Record
		if err := json.Unmarshal(line, &r); err != nil {
			return nil, fmt.Errorf("watch: %s line %d: %w", path, n, err)
		}
		prev := ""
		if k := len(c.Records); k > 0 {
			prev = c.Records[k-1].Hash
		}
		h, err := r.computeHash()
		if err != nil || r.Seq != len(c.Records) || r.PrevHash != prev || h != r.Hash {
			return nil, fmt.Errorf("watch: %s line %d: the hash chain is broken (edited, removed or reordered line)", path, n)
		}
		c.Records = append(c.Records, r)
	}
	return c, sc.Err()
}

// Save writes the chain atomically.
func (c *Chain) Save(path string) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false) // keep feed text readable; hashes are over canonical JSON anyway
	for _, r := range c.Records {
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
