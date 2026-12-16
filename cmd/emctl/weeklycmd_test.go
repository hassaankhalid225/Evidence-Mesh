package main

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/report"
	"github.com/hassaankhalid225/evidence-mesh/internal/report/pdf"
)

func TestWeeklyCommand(t *testing.T) {
	dir := t.TempDir()
	store := filepath.Join(dir, "store")
	spec := writeSpec(t, dir, "drifted", chatDrifted)
	// A failing run and its confirmation: the drift is confirmed in the week the runs happened.
	for _, now := range []string{"2026-12-08T09:00:00Z", "2026-12-08T09:15:00Z"} {
		if code, _, e := runCLI("schedule", "--spec", spec, "--store", store, "--once", "--now", now); code != 0 {
			t.Fatal(e)
		}
	}
	// Observations carry the time-stamp of the run (not the simulated scheduler clock), so the
	// week under test is the one the ledger's first run is in.
	l, err := drift.LoadFile(filepath.Join(store, "ledger.jsonl"), drift.DefaultPolicy)
	if err != nil || len(l.Entries) != 2 {
		t.Fatalf("ledger: %v", err)
	}
	at, err := time.Parse(time.RFC3339, l.Entries[0].Observation.At)
	if err != nil {
		t.Fatal(err)
	}
	week, next := report.ISOWeek(at), report.ISOWeek(at.AddDate(0, 0, 7))
	if last, _ := time.Parse(time.RFC3339, l.Entries[1].Observation.At); report.ISOWeek(last) != week {
		t.Skip("the two runs straddle a week boundary")
	}
	out := filepath.Join(dir, "reports")
	code, stdout, e := runCLI("weekly", "--store", store, "--week", week, "--out", out)
	if code != 0 || !strings.Contains(stdout, "weekly drift report "+week+": 1 stream(s): 1 drift detected") {
		t.Fatalf("weekly: %d %q %q", code, stdout, e)
	}
	j, err := os.ReadFile(filepath.Join(out, "weekly-"+week+".json")) // #nosec G304 -- test temp dir
	if err != nil || !strings.Contains(string(j), `"status": "drift-detected"`) || !strings.Contains(string(j), `"changeWatcher": false`) {
		t.Fatalf("json: %v %s", err, j)
	}
	h, err := os.ReadFile(filepath.Join(out, "weekly-"+week+".html")) // #nosec G304 -- test temp dir
	if err != nil || !strings.Contains(string(h), "sim/chat/sim-chat-core/sim-list-all") {
		t.Fatalf("html: %v", err)
	}
	p, err := os.ReadFile(filepath.Join(out, "weekly-"+week+".pdf")) // #nosec G304 -- test temp dir
	if err != nil || !strings.HasPrefix(string(p), "%PDF-") || !strings.Contains(stdout, "weekly-"+week+".pdf") {
		t.Fatalf("pdf: %v %q", err, stdout)
	}
	if err := pdf.Validate(p); err != nil {
		t.Fatal(err)
	}
	if pages, err := pdf.ExtractText(p); err != nil || !strings.Contains(strings.Join(pages, "\n"), "sim/chat/sim-chat-core/sim-list-all") {
		t.Fatalf("pdf text: %v", err)
	}

	// The same report from --ledger is byte-identical.
	out2 := filepath.Join(dir, "reports2")
	if code, _, e := runCLI("weekly", "--ledger", filepath.Join(store, "ledger.jsonl"), "--week", week, "--out", out2); code != 0 {
		t.Fatal(e)
	}
	j2, _ := os.ReadFile(filepath.Join(out2, "weekly-"+week+".json")) // #nosec G304 -- test temp dir
	if string(j) != string(j2) {
		t.Error("--ledger and --store reports differ")
	}
	if p2, _ := os.ReadFile(filepath.Join(out2, "weekly-"+week+".pdf")); string(p) != string(p2) { // #nosec G304 -- test temp dir
		t.Error("--ledger and --store PDFs differ")
	}

	// The following week has no runs.
	if code, stdout, _ := runCLI("weekly", "--store", store, "--week", next, "--out", out); code != 0 || !strings.Contains(stdout, "1 not tested") {
		t.Fatalf("next week: %d %q", code, stdout)
	}

	// Errors: bad week, missing ledger, bad change log, extra args.
	if code, _, _ := runCLI("weekly", "--store", store, "--week", "2026-W99", "--out", out); code != 1 {
		t.Errorf("bad week: %d", code)
	}
	if code, _, _ := runCLI("weekly", "--store", filepath.Join(dir, "none"), "--out", out); code != 1 {
		t.Errorf("missing ledger: %d", code)
	}
	wdir := filepath.Join(dir, "watch")
	if err := os.MkdirAll(wdir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wdir, "changes.jsonl"), []byte("{not json\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, e := runCLI("weekly", "--store", store, "--week", week, "--watch-dir", wdir, "--out", out); code != 1 || !strings.Contains(e, "change log") {
		t.Errorf("bad change log: %d %q", code, e)
	}
	if code, _, _ := runCLI("weekly", "extra"); code != 2 {
		t.Errorf("extra arg: %d", code)
	}
}

func TestScheduleWritesWeekly(t *testing.T) {
	dir := t.TempDir()
	store := filepath.Join(dir, "store")
	spec := writeSpec(t, dir, "drifted", chatDrifted)
	reports := filepath.Join(dir, "weekly")
	run := func(now, out string) string {
		t.Helper()
		code, stdout, e := runCLI("schedule", "--spec", spec, "--store", store, "--once", "--now", now, "--weekly-out", out)
		if code != 0 {
			t.Fatalf("schedule: %d %s %s", code, stdout, e)
		}
		return stdout
	}
	// The scheduler clock decides which week is complete: on 2026-12-15 that is 2026-W50.
	if out := run("2026-12-15T09:00:00Z", reports); !strings.Contains(out, "weekly   2026-W50:") {
		t.Fatalf("first job: %q", out)
	}
	for _, f := range []string{"weekly-2026-W50.json", "weekly-2026-W50.html", "weekly-2026-W50.pdf"} {
		if _, err := os.Stat(filepath.Join(reports, f)); err != nil {
			t.Fatal(err)
		}
	}
	// Written once per week.
	if out := run("2026-12-15T09:15:00Z", reports); strings.Contains(out, "weekly ") {
		t.Fatalf("second job wrote again: %q", out)
	}
	// A missing PDF (interrupted write, or a report from before PDF output) is rendered from the
	// JSON already there, and it is the same file the report command wrote.
	pdfPath := filepath.Join(reports, "weekly-2026-W50.pdf")
	orig, err := os.ReadFile(pdfPath) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(pdfPath); err != nil {
		t.Fatal(err)
	}
	if out := run("2026-12-15T09:30:00Z", reports); !strings.Contains(out, "PDF written from the existing JSON") {
		t.Fatalf("PDF backfill: %q", out)
	}
	if again, err := os.ReadFile(pdfPath); err != nil || string(again) != string(orig) { // #nosec G304 -- test temp dir
		t.Fatalf("PDF from the JSON differs from the PDF from the ledger: %v", err)
	}
	if err := os.Remove(pdfPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(reports, "weekly-2026-W50.json"), []byte(`{"schema":"other"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := run("2026-12-15T09:45:00Z", reports); !strings.Contains(out, "weekly   2026-W50 PDF not written (will retry)") {
		t.Fatalf("bad JSON: %q", out)
	}
	// A failure is reported and does not stop collection.
	blocked := filepath.Join(dir, "blocked")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if out := run("2026-12-22T09:00:00Z", blocked); !strings.Contains(out, "weekly   2026-W51 not written (will retry)") {
		t.Fatalf("blocked: %q", out)
	}
}

func TestWeeklyEmail(t *testing.T) {
	srv := startPlainSMTP(t)
	dir := t.TempDir()
	store := filepath.Join(dir, "store")
	spec := writeSpec(t, dir, "drifted", chatDrifted)
	reports := filepath.Join(dir, "weekly")
	mailFlags := []string{"--alert-email-from", "reports@lab.example", "--alert-smtp-addr", srv.addr}
	run := func(now string, extra ...string) string {
		t.Helper()
		args := append([]string{"schedule", "--spec", spec, "--store", store, "--once", "--now", now, "--weekly-out", reports,
			"--weekly-email-to", "dfir@lab.example, qa@lab.example"}, mailFlags...)
		code, stdout, e := runCLI(append(args, extra...)...)
		if code != 0 {
			t.Fatalf("schedule: %d %s %s", code, stdout, e)
		}
		return stdout
	}
	if out := run("2026-12-15T09:00:00Z"); !strings.Contains(out, "weekly   2026-W50: emailed to 2 recipient(s)") {
		t.Fatalf("first job: %q", out)
	}
	msgs, rcpts := srv.received()
	if len(msgs) != 1 || rcpts != 2 {
		t.Fatalf("%d messages, %d recipients", len(msgs), rcpts)
	}
	base := filepath.Join(reports, "weekly-2026-W50")
	j, _ := os.ReadFile(base + ".json") // #nosec G304 -- test temp dir
	p, _ := os.ReadFile(base + ".pdf")  // #nosec G304 -- test temp dir
	m, err := mail.ReadMessage(strings.NewReader(strings.ReplaceAll(msgs[0], "\r\n..", "\r\n.")))
	if err != nil {
		t.Fatal(err)
	}
	if subj, _ := new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject")); !strings.HasPrefix(subj, "[EvidenceMesh] Weekly Drift Report 2026-W50: ") {
		t.Errorf("subject %q", subj)
	}
	_, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	mr := multipart.NewReader(m.Body, params["boundary"])
	part, err := mr.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	text, _ := io.ReadAll(part)
	for _, want := range []string{"ISO week 2026-W50", "weekly-2026-W50.pdf", "weekly-2026-W50.json", "Test results"} {
		if !strings.Contains(string(text), want) {
			t.Errorf("text lacks %q:\n%s", want, text)
		}
	}
	for _, want := range [][]byte{p, j} {
		part, err := mr.NextPart()
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, part))
		if err != nil || string(got) != string(want) {
			t.Errorf("attachment %s differs from the file on disk (%v)", part.FileName(), err)
		}
	}
	var rec weeklySent
	b, err := os.ReadFile(sentPath(base)) // #nosec G304 -- test temp dir
	if err != nil || json.Unmarshal(b, &rec) != nil || rec.Week != "2026-W50" || rec.Recipients != 2 || len(rec.Attachments) != 2 ||
		"<"+rec.MessageID+"@lab.example>" != m.Header.Get("Message-Id") || strings.Contains(string(b), "dfir@") {
		t.Fatalf("sent record: %v %s", err, b)
	}

	// Sent once per week.
	if out := run("2026-12-15T09:15:00Z"); strings.Contains(out, "weekly ") {
		t.Fatalf("second job: %q", out)
	}
	if msgs, _ := srv.received(); len(msgs) != 1 {
		t.Fatalf("%d messages after the second job", len(msgs))
	}

	// A PDF that is not the JSON's is never sent; the scheduler retries later.
	if err := os.Remove(sentPath(base)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(base+".pdf", append(p, ' '), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := run("2026-12-15T09:30:00Z"); !strings.Contains(out, "weekly   2026-W50 email not sent (will retry)") || !strings.Contains(out, "is not the PDF of") {
		t.Fatalf("tampered PDF: %q", out)
	}
	if err := os.WriteFile(base+".pdf", p, 0o600); err != nil {
		t.Fatal(err)
	}
	// The server is down: reported, collection goes on, the next job sends.
	down := []string{"--alert-smtp-addr", "127.0.0.1:1"}
	if out := run("2026-12-15T09:45:00Z", down...); !strings.Contains(out, "email not sent (will retry)") {
		t.Fatalf("server down: %q", out)
	}
	if out := run("2026-12-15T10:00:00Z"); !strings.Contains(out, "emailed to 2 recipient(s)") {
		t.Fatalf("retry: %q", out)
	}

	// emctl weekly --email-to sends every time it is run.
	out := filepath.Join(dir, "manual")
	args := []string{"weekly", "--store", store, "--week", "2026-W50", "--out", out, "--email-to", "dfir@lab.example",
		"--email-from", "reports@lab.example", "--smtp-addr", srv.addr}
	for i := 0; i < 2; i++ {
		if code, stdout, e := runCLI(args...); code != 0 || !strings.Contains(stdout, "emailed to 1 recipient(s)") {
			t.Fatalf("weekly --email-to: %d %q %q", code, stdout, e)
		}
	}
	if msgs, _ := srv.received(); len(msgs) != 4 {
		t.Fatalf("%d messages", len(msgs))
	}
	// Errors: the report is written, the mail is not; bad configuration is refused up front.
	bad := append(append([]string(nil), args[:len(args)-1]...), "127.0.0.1:1")
	if code, _, e := runCLI(bad...); code != 1 || !strings.Contains(e, "report written, email not sent") {
		t.Errorf("server down: %d %q", code, e)
	}
	if code, _, e := runCLI("weekly", "--store", store, "--out", out, "--email-to", "dfir@lab.example", "--smtp-addr", srv.addr); code != 1 || !strings.Contains(e, "sender") {
		t.Errorf("no sender: %d %q", code, e)
	}
	if code, _, e := runCLI("weekly", "--store", store, "--out", out, "--email-to", "x@lab.example", "--email-from", "r@lab.example",
		"--smtp-addr", srv.addr, "--smtp-user", "u", "--smtp-password-env", "EM_TEST_UNSET_PASSWORD"); code != 1 || !strings.Contains(e, "EM_TEST_UNSET_PASSWORD") {
		t.Errorf("no password: %d %q", code, e)
	}
	if code, _, e := runCLI("schedule", "--spec", spec, "--store", store, "--once", "--weekly-email-to", "x@lab.example"); code != 1 || !strings.Contains(e, "needs --weekly-out") {
		t.Errorf("no --weekly-out: %d %q", code, e)
	}
	if code, _, e := runCLI("schedule", "--spec", spec, "--store", store, "--once", "--weekly-out", reports, "--weekly-email-to", "x@lab.example"); code != 1 || !strings.Contains(e, "weekly email") {
		t.Errorf("no sender for the scheduler: %d %q", code, e)
	}
}
