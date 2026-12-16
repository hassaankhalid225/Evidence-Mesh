package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/templates"
	"github.com/hassaankhalid225/evidence-mesh/internal/watch"
)

func TestTemplatesCommand(t *testing.T) {
	dir := t.TempDir()
	store := filepath.Join(dir, "store")
	spec := writeSpec(t, dir, "drifted", chatDrifted)
	for _, now := range []string{"2026-12-15T09:00:00Z", "2026-12-15T09:15:00Z"} {
		if code, _, e := runCLI("schedule", "--spec", spec, "--store", store, "--once", "--now", now); code != 0 {
			t.Fatal(e)
		}
	}
	l, err := drift.LoadFile(filepath.Join(store, "ledger.jsonl"), drift.DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	open := l.Tracker.Open()
	if len(open) == 0 || open[0].Status != drift.Confirmed {
		t.Fatalf("no confirmed drift: %+v", open)
	}
	stream, sig := open[0].Stream, open[0].Signature
	period := filepath.Join(dir, "period")
	if code, _, e := runCLI("bundle", "--store", store, "--out", period); code != 0 {
		t.Fatal(e)
	}
	// A provider change entry, linked to the drift by a person.
	wdir := filepath.Join(dir, "watch")
	if err := os.MkdirAll(wdir, 0o750); err != nil {
		t.Fatal(err)
	}
	c, err := watch.LoadChain(watch.ChangeLogPath(wdir))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Append(watch.Change{ID: "0a1b2c", Source: "sim-notes", Providers: []string{"sim"}, Kind: "feed",
		Title: "Chat reactions are no longer returned by the history endpoint", ObservedAt: "2026-12-14T10:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Save(watch.ChangeLogPath(wdir)); err != nil {
		t.Fatal(err)
	}
	if code, _, e := runCLI("watch", "link", "--dir", wdir, "--change", "0a1b2c", "--stream", stream, "--signature", sig,
		"--type", "documented", "--linker", "Test Analyst", "--rationale", "The note describes the dropped reactions."); code != 0 {
		t.Fatal(e)
	}
	runs := runDirs(t, store)
	keys := filepath.Join(store, "keys")
	trust := []string{"--key", filepath.Join(keys, fileRootPub), "--tsa-root", filepath.Join(keys, "dev-tsa-root.pem"),
		"--key-history", filepath.Join(keys, fileHistory)}
	full := func(out string, packs ...string) []string {
		args := []string{"templates", "--out", out, "--period", period, "--stream", stream, "--signature", sig, "--store", store, "--watch-dir", wdir}
		for _, p := range packs {
			args = append(args, "--pack", p)
		}
		return append(args, trust...)
	}

	out := filepath.Join(dir, "t1")
	code, stdout, e := runCLI(full(out, runs[0], runs[1])...)
	if code != 0 || !strings.Contains(stdout, "wrote 9 files") || !strings.Contains(stdout, "2 run pack(s), period pack bundle_") ||
		!strings.Contains(stdout, "2 recorded transition(s), provider change entries: 1") {
		t.Fatalf("templates: %d %q %q", code, stdout, e)
	}
	var idx templates.Index
	b, err := os.ReadFile(filepath.Join(out, templates.IndexFileName)) // #nosec G304 -- test temp dir
	if err != nil || json.Unmarshal(b, &idx) != nil || len(idx.Files) != 8 || idx.Notice != templates.Notice {
		t.Fatalf("index: %v %s", err, b)
	}
	for _, f := range idx.Files {
		data, err := os.ReadFile(filepath.Join(out, f.Name)) // #nosec G304 -- test temp dir
		s := sha256.Sum256(data)
		if err != nil || hex.EncodeToString(s[:]) != f.SHA256 {
			t.Errorf("%s: SHA-256 does not match the index (%v)", f.Name, err)
		}
		if f.Format == "md" && !strings.Contains(string(data), templates.Notice) {
			t.Errorf("%s: no notice", f.Name)
		}
	}
	impact, _ := os.ReadFile(filepath.Join(out, "impact-assessment.md")) // #nosec G304 -- test temp dir
	for _, s := range []string{"sim/chat/sim-chat-core/sim-list-all", "| none | suspected |", "| suspected | confirmed |",
		"Change entry 0a1b2c", "| **Link type** | documented |", `"The note describes the dropped reactions."`, "none recorded"} {
		if !strings.Contains(string(impact), s) {
			t.Errorf("impact assessment lacks %q", s)
		}
	}

	// Deterministic: the same inputs, in another order, give the same bytes.
	out2 := filepath.Join(dir, "t2")
	if code, _, e := runCLI(full(out2, runs[1], runs[0])...); code != 0 {
		t.Fatal(e)
	}
	for _, f := range append(idx.Files, templates.IndexFile{Name: templates.IndexFileName}) {
		a, _ := os.ReadFile(filepath.Join(out, f.Name))  // #nosec G304 -- test temp dir
		b, _ := os.ReadFile(filepath.Join(out2, f.Name)) // #nosec G304 -- test temp dir
		if len(a) == 0 || !bytes.Equal(a, b) {
			t.Errorf("%s differs between two runs", f.Name)
		}
	}

	// Other sources of the issue: the period pack and the ledger alone.
	if code, stdout, e := runCLI("templates", "--out", filepath.Join(dir, "t3"), "--period", period, "--stream", stream, "--signature", sig); code != 0 ||
		!strings.Contains(stdout, "2 recorded transition(s)") {
		t.Fatalf("from period: %d %q %q", code, stdout, e)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "t3", "impact-assessment.md")); !strings.Contains(string(b), "(verified)") { // #nosec G304 -- test temp dir
		t.Error("period source not named")
	}
	if code, _, e := runCLI("templates", "--out", filepath.Join(dir, "t4"), "--ledger", filepath.Join(store, "ledger.jsonl"), "--stream", stream, "--signature", sig); code != 0 {
		t.Fatalf("from ledger: %s", e)
	}
	// Blank templates need no input at all.
	if code, _, e := runCLI("templates", "--out", filepath.Join(dir, "blank")); code != 0 {
		t.Fatalf("blank: %s", e)
	}

	// Existing output is never overwritten.
	if code, _, e := runCLI(full(out, runs[0])...); code != 1 || !strings.Contains(e, "already exists") {
		t.Errorf("overwrite: %d %q", code, e)
	}

	// Refusals: unknown issue or change entry, and a pack that does not verify (nothing written).
	for _, args := range [][]string{
		{"templates", "--out", filepath.Join(dir, "x1"), "--store", store, "--stream", stream, "--signature", "COMP-999|a|b||"},
		{"templates", "--out", filepath.Join(dir, "x2"), "--watch-dir", wdir, "--change-id", "nope"},
		{"templates", "--out", filepath.Join(dir, "x3"), "--pack", filepath.Join(dir, "missing")},
	} {
		if code, _, _ := runCLI(args...); code != 1 {
			t.Errorf("%v: code %d, want 1", args[1:], code)
		}
	}
	col := filepath.Join(runs[0], "collection.json")
	cb, err := os.ReadFile(col) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(col, bytes.Replace(cb, []byte(`"`), []byte(`'`), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(dir, "bad")
	if code, _, e := runCLI("templates", "--out", bad, "--pack", runs[0]); code != 1 || !strings.Contains(e, "does not verify") {
		t.Errorf("tampered pack: %d %q", code, e)
	}
	if code, _, e := runCLI("templates", "--out", bad, "--store", store, "--stream", stream, "--signature", sig); code != 1 || !strings.Contains(e, "does not verify") {
		t.Errorf("store with a tampered run pack: %d %q", code, e)
	}
	if _, err := os.Stat(bad); err == nil {
		t.Error("templates were written from a pack that does not verify")
	}

	// Usage errors.
	for _, args := range [][]string{
		{"templates"},
		{"templates", "--out", bad, "extra"},
		{"templates", "--out", bad, "--stream", stream},
		{"templates", "--out", bad, "--stream", stream, "--signature", sig},
		{"templates", "--out", bad, "--store", store},
		{"templates", "--out", bad, "--store", store, "--ledger", "x", "--stream", stream, "--signature", sig},
		{"templates", "--out", bad, "--change-id", "0a1b2c"},
		{"templates", "--out", bad, "--watch-dir", wdir},
	} {
		if code, _, _ := runCLI(args...); code != 2 {
			t.Errorf("%v: code %d, want 2", args[1:], code)
		}
	}
}
