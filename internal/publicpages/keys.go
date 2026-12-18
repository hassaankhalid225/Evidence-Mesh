package publicpages

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"html/template"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
)

// The publisher key history page (PRD F-EVD-10): keys.html, published with a byte-for-byte copy of
// the signed history it shows (history.jsonl), so a reader can check the file offline instead of
// trusting the page. Like the other public pages it is static, deterministic and script-free
// (ADR-0016); unlike them it is generated only when emctl public is given the history.

// File names of the key history page and of the copy of the history published next to it.
const (
	KeysFile       = "keys.html"
	KeyHistoryFile = "history.jsonl"
)

// KeyHistoryInput is what the key history page is generated from. The root key and the TSA root
// must be obtained independently of the history (the publisher's pinned root key, the TSA's root
// certificate): the page is refused unless the history verifies against both, so a page is never
// generated for a history that only checks against itself.
type KeyHistoryInput struct {
	History    []byte            // history.jsonl, exactly as published
	RootKey    ed25519.PublicKey // the independently obtained root (first) key
	TSARootPEM []byte            // the TSA root certificate(s), PEM
}

type keyRow struct {
	KeyID, PublicKey, Status, AddedAt, AddedBy, RetiredAt, CompromisedSince string
	Root                                                                    bool
}

type eventRow struct {
	Seq                                                              int
	Type, KeyID, Signer, At, Reason, CompromisedSince, PayloadSHA256 string
	Counted                                                          bool
}

type keysData struct {
	File, Root, Head, HistorySHA256, TSARootSHA256 string
	Bytes, Events                                  int
	Keys                                           []keyRow
	Log                                            []eventRow
	Command                                        string
}

// keysCommand is the offline check a reader runs on a pack with the published history.
const keysCommand = "emverify --key root.pub.pem --tsa-root tsa-root.pem --key-history " + KeyHistoryFile + " <pack directory or ZIP>"

func utc(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func optUTC(t *time.Time) string {
	if t == nil {
		return ""
	}
	return utc(*t)
}

// Keys renders the key history page. The history is checked with the offline verifier's own code
// (evidence.EvaluateKeyHistoryLog: hash chain, every signature, every RFC 3161 time-stamp and its
// certificate chain, each signer valid at its time) against in.RootKey and in.TSARootPEM; any
// failure refuses the page. Key status is as of the history's last event (no clock).
func Keys(in KeyHistoryInput) (*Page, error) {
	return keysPage(in, true)
}

func keysPage(in KeyHistoryInput, withKeysNav bool) (*Page, error) {
	if len(in.History) == 0 {
		return nil, errors.New("publicpages: the key history is empty")
	}
	if len(in.RootKey) != ed25519.PublicKeySize {
		return nil, errors.New("publicpages: the key history page needs the independently obtained root key (emctl public --key)")
	}
	if len(in.TSARootPEM) == 0 {
		return nil, errors.New("publicpages: the key history page needs the TSA root certificate (emctl public --tsa-root)")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(in.TSARootPEM) {
		return nil, errors.New("publicpages: the TSA root is not a PEM certificate")
	}
	anchors := map[string]ed25519.PublicKey{evidence.KeyID(in.RootKey): in.RootKey}
	hist, log, err := evidence.EvaluateKeyHistoryLog(in.History, anchors, roots)
	if err != nil {
		return nil, fmt.Errorf("publicpages: the key history does not verify, so no page is generated: %w", err)
	}
	d := keysData{File: KeyHistoryFile, Root: hist.Root, Head: hist.Head, HistorySHA256: sha256Hex(in.History),
		TSARootSHA256: sha256Hex(in.TSARootPEM), Bytes: len(in.History), Events: hist.Events, Command: keysCommand}
	for _, id := range hist.SortedKeyIDs() {
		k := hist.Keys[id]
		d.Keys = append(d.Keys, keyRow{KeyID: id, PublicKey: base64.StdEncoding.EncodeToString(k.Public), Status: k.Status(),
			AddedAt: utc(k.AddedAt), AddedBy: k.AddedBy, RetiredAt: optUTC(k.RetiredAt), CompromisedSince: optUTC(k.CompromisedSince),
			Root: id == hist.Root})
	}
	for _, l := range log {
		d.Log = append(d.Log, eventRow{Seq: l.Seq, Type: string(l.Event.Type), KeyID: l.Event.KeyID, Signer: l.Signer, At: utc(l.At),
			Reason: l.Event.Reason, CompromisedSince: l.Event.CompromisedSince, PayloadSHA256: l.PayloadSHA256, Counted: !l.Ignored})
	}
	t, err := parseTemplate()
	if err != nil {
		return nil, err
	}
	var body bytes.Buffer
	if err := t.ExecuteTemplate(&body, "keys", d); err != nil {
		return nil, err
	}
	return render(KeysFile, pageData{Title: "Publisher key history", Body: template.HTML(body.String()), //nolint:gosec // escaped by html/template
		Sources: []sourceRef{{KeyHistoryFile, d.HistorySHA256}}}, withKeysNav)
}
