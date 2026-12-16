package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/changeevent"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/watch"
)

func TestChangeEventCommand(t *testing.T) {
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
	keys := filepath.Join(store, "keys")
	trust := []string{"--key", filepath.Join(keys, fileRootPub), "--tsa-root", filepath.Join(keys, "dev-tsa-root.pem"),
		"--key-history", filepath.Join(keys, fileHistory)}
	export := func(out string, extra ...string) (int, string, string) {
		args := append([]string{"changeevent", "--store", store, "--stream", stream, "--signature", sig, "--watch-dir", wdir, "--out", out}, trust...)
		return runCLI(append(args, extra...)...)
	}

	out := filepath.Join(dir, "ce1")
	code, stdout, e := export(out)
	if code != 0 || !strings.Contains(stdout, "status confirmed") || !strings.Contains(stdout, "2 verified run pack(s), 1 linked provider change(s)") {
		t.Fatalf("changeevent: %d %q %q", code, stdout, e)
	}
	stem := filepath.Join(out, "change-event-"+changeevent.IssueID(stream, sig))
	js, err := os.ReadFile(stem + ".json") // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	var ev changeevent.ChangeEvent
	dec := json.NewDecoder(bytes.NewReader(js))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&ev); err != nil {
		t.Fatal(err)
	}
	if ev.Schema != changeevent.SchemaURI || ev.Status.Current != "confirmed" || len(ev.History) != 2 || len(ev.Runs) != 2 ||
		len(ev.ProviderChanges.Links) != 1 || ev.ProviderChanges.Links[0].Linker != "Test Analyst" || changeevent.Validate(&ev) != nil {
		t.Errorf("event: %+v", ev)
	}
	page, err := os.ReadFile(stem + ".html") // #nosec G304 -- test temp dir
	if err != nil || !bytes.Contains(page, []byte("Change Event")) || !bytes.Contains(page, []byte("“Test Analyst”")) {
		t.Fatalf("HTML: %v", err)
	}
	// Deterministic: a second export gives the same bytes.
	if code, _, e := export(filepath.Join(dir, "ce2")); code != 0 {
		t.Fatal(e)
	}
	js2, _ := os.ReadFile(filepath.Join(dir, "ce2", filepath.Base(stem)+".json"))   // #nosec G304 -- test temp dir
	page2, _ := os.ReadFile(filepath.Join(dir, "ce2", filepath.Base(stem)+".html")) // #nosec G304 -- test temp dir
	if !bytes.Equal(js, js2) || !bytes.Equal(page, page2) {
		t.Error("two exports of the same inputs differ")
	}

	// From the ledger file alone: written, and it says the run packs were not checked.
	if code, _, e := runCLI("changeevent", "--ledger", filepath.Join(store, "ledger.jsonl"), "--stream", stream, "--signature", sig,
		"--out", filepath.Join(dir, "ce3")); code != 0 {
		t.Fatal(e)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "ce3", filepath.Base(stem)+".json")) // #nosec G304 -- test temp dir
	if !bytes.Contains(b, []byte(`"verified": false`)) || !bytes.Contains(b, []byte(`"runs": []`)) {
		t.Errorf("ledger only: %s", b)
	}

	// Refusals: a tampered ledger, a tampered run pack, a missing watch directory; nothing written.
	bad := filepath.Join(dir, "bad")
	if err := os.CopyFS(bad, os.DirFS(store)); err != nil {
		t.Fatal(err)
	}
	lb, err := os.ReadFile(filepath.Join(bad, "ledger.jsonl")) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bad, "ledger.jsonl"), bytes.Replace(lb, []byte(`"verdict":"FAIL"`), []byte(`"verdict":"WARN"`), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	refused := filepath.Join(dir, "refused")
	for name, args := range map[string][]string{
		"tampered ledger": append([]string{"changeevent", "--store", bad, "--stream", stream, "--signature", sig, "--out", refused}, trust...),
		"ledger file":     {"changeevent", "--ledger", filepath.Join(bad, "ledger.jsonl"), "--stream", stream, "--signature", sig, "--out", refused},
		"no watch dir": append([]string{"changeevent", "--store", store, "--stream", stream, "--signature", sig, "--out", refused,
			"--watch-dir", filepath.Join(dir, "nope")}, trust...),
		"unknown issue": append([]string{"changeevent", "--store", store, "--stream", stream, "--signature", "MEAN-001|x|y||z", "--out", refused}, trust...),
	} {
		if code, _, e := runCLI(args...); code != 1 {
			t.Errorf("%s: exit %d (%s)", name, code, e)
		}
	}
	tamperedPack := filepath.Join(dir, "badpack")
	if err := os.CopyFS(tamperedPack, os.DirFS(store)); err != nil {
		t.Fatal(err)
	}
	m := filepath.Join(tamperedPack, "runs", ev.History[0].RunID, "manifest.json")
	mb, err := os.ReadFile(m) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m, bytes.Replace(mb, []byte(`"runId"`), []byte(`"runID"`), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, e := runCLI(append([]string{"changeevent", "--store", tamperedPack, "--stream", stream, "--signature", sig, "--out", refused}, trust...)...); code != 1 ||
		!strings.Contains(e, "does not verify") {
		t.Errorf("tampered pack: exit %d (%s)", code, e)
	}
	if _, err := os.Stat(refused); !os.IsNotExist(err) {
		t.Errorf("something was written for a refused export: %v", err)
	}

	// Usage errors.
	for _, args := range [][]string{
		{"changeevent", "--stream", stream, "--signature", sig},
		{"changeevent", "--store", store, "--ledger", "x", "--stream", stream, "--signature", sig},
		{"changeevent", "--store", store, "--stream", stream},
		{"changeevent", "--ledger", "x", "--stream", stream, "--signature", sig, "--key", "k.pem"},
		{"changeevent", "--store", store, "--stream", stream, "--signature", sig, "extra"},
	} {
		if code, _, _ := runCLI(args...); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
}
