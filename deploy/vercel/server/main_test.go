package main

import (
	"bytes"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
)

// ledgerFor returns a verified one-entry ledger for stream.
func ledgerFor(t *testing.T, stream string) []byte {
	t.Helper()
	l, err := drift.NewLedger(drift.DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Append(drift.Observation{Stream: stream, RunID: "run_1", At: "2026-12-16T09:00:00Z", Verdict: "PASS"}); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := l.WriteJSONL(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestCheckSimulatedOnly(t *testing.T) {
	ok := fstest.MapFS{
		"ledger.jsonl":          {Data: ledgerFor(t, "sim/chat/sim-chat-core/sim-list-all")},
		"keys/root-key.pub.pem": {Data: []byte("-----BEGIN PUBLIC KEY-----\nx\n-----END PUBLIC KEY-----\n")},
	}
	if err := checkSimulatedOnly(ok); err != nil {
		t.Fatalf("simulated store refused: %v", err)
	}
	for name, fsys := range map[string]fstest.MapFS{
		"real stream": {"ledger.jsonl": {Data: ledgerFor(t, "m365/mail/m365-mail-core/graph-list-all")}},
		"private key": {
			"ledger.jsonl":     {Data: ledgerFor(t, "sim/chat/sim-chat-core/sim-list-all")},
			"keys/signing.pem": {Data: []byte("-----BEGIN PRIVATE KEY-----\nx\n-----END PRIVATE KEY-----\n")},
		},
		"no ledger":     {},
		"edited ledger": {"ledger.jsonl": {Data: bytes.Replace(ledgerFor(t, "sim/chat/sim-chat-core/sim-list-all"), []byte("PASS"), []byte("FAIL"), 1)}},
		"empty ledger":  {"ledger.jsonl": {Data: nil}},
	} {
		if err := checkSimulatedOnly(fsys); err == nil {
			t.Errorf("%s: store accepted", name)
		}
	}
}

func TestWithBanner(t *testing.T) {
	web := fstest.MapFS{
		"index.html":    {Data: []byte("<html><body><div id=root></div></body></html>")},
		"assets/app.js": {Data: []byte("console.log(1)")},
	}
	got, err := withBanner(web)
	if err != nil {
		t.Fatal(err)
	}
	idx := got.(fstest.MapFS)["index.html"]
	if !strings.Contains(string(idx.Data), "<body>"+banner+"<div id=root>") {
		t.Errorf("banner not inserted after <body>: %s", idx.Data)
	}
	if a := got.(fstest.MapFS)["assets/app.js"]; a == nil || string(a.Data) != "console.log(1)" {
		t.Error("assets not carried over")
	}
	if _, err := withBanner(fstest.MapFS{"index.html": {Data: []byte("<html></html>")}}); err == nil {
		t.Error("index.html without <body> accepted")
	}
}
