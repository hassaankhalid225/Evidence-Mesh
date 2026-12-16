package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/alert"
	"github.com/hassaankhalid225/evidence-mesh/internal/report"
)

// weeklySentSchema identifies the record written after a weekly report was emailed.
const weeklySentSchema = "https://evidencemesh.io/schemas/weekly-drift-report-sent/v1"

// weeklySent is <out>/weekly-<week>.sent.json: proof of what was emailed, and the marker that
// stops `emctl schedule --weekly-email-to` from sending the same week twice. It records how many
// recipients there were, not who: the report directory may be shared more widely than the
// mailing list.
type weeklySent struct {
	Schema      string           `json:"schema"`
	Week        string           `json:"week"`
	SentAt      string           `json:"sentAt"`
	MessageID   string           `json:"messageId"`
	Recipients  int              `json:"recipients"`
	Attachments []weeklySentFile `json:"attachments"`
}

type weeklySentFile struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
}

// sentPath is the record of a weekly report that was emailed.
func sentPath(base string) string { return base + ".sent.json" }

// sendWeekly emails the report in <base>.json and <base>.pdf to the recipients of em, then
// writes <base>.sent.json. The mail is built from the files on disk, so it carries exactly what
// was written; the PDF must be the one the JSON renders to, or nothing is sent. The Message-ID
// is derived from the JSON, so a retried send of the same report can be recognised as a
// duplicate. It returns the Message-ID.
func sendWeekly(ctx context.Context, em *alert.Email, base string, now time.Time) (string, error) {
	j, err := os.ReadFile(base + ".json") // #nosec G304 -- the operator's report directory
	if err != nil {
		return "", err
	}
	var w report.Weekly
	if err := json.Unmarshal(j, &w); err != nil {
		return "", fmt.Errorf("%s.json: %w", base, err)
	}
	if w.Schema != report.WeeklySchema {
		return "", fmt.Errorf("%s.json: schema %q, want %q", base, w.Schema, report.WeeklySchema)
	}
	p, err := os.ReadFile(base + ".pdf") // #nosec G304 -- the operator's report directory
	if err != nil {
		return "", err
	}
	want, err := report.RenderWeeklyPDF(&w)
	if err != nil {
		return "", err
	}
	if !bytes.Equal(p, want) {
		return "", fmt.Errorf("%s.pdf is not the PDF of %s.json; write the report again (emctl weekly)", base, base)
	}

	name := filepath.Base(base)
	files := []alert.Attachment{
		{Name: name + ".pdf", ContentType: "application/pdf", Data: p},
		{Name: name + ".json", ContentType: "application/json", Data: j},
	}
	subject, text, err := report.WeeklyMailText(&w)
	if err != nil {
		return "", err
	}
	text += "\nAttached (SHA-256):\n"
	rec := weeklySent{Schema: weeklySentSchema, Week: w.Week, SentAt: now.UTC().Format(time.RFC3339), Recipients: em.Recipients()}
	for _, f := range files {
		sum := sha256.Sum256(f.Data)
		h := hex.EncodeToString(sum[:])
		text += fmt.Sprintf("  %s  %s\n", h, f.Name)
		rec.Attachments = append(rec.Attachments, weeklySentFile{Name: f.Name, SHA256: h})
	}
	text += "The JSON is the machine-readable report; the PDF shows the same report for people.\n"
	sum := sha256.Sum256(j)
	id := "weekly-" + w.Week + "-" + hex.EncodeToString(sum[:8])
	err = em.SendMail(ctx, alert.Mail{Subject: subject, Text: text, ID: id, Attachments: files,
		Headers: [][2]string{{"X-EvidenceMesh-Weekly-Report", w.Week}}})
	if err != nil {
		return "", err
	}
	rec.MessageID = id
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return "", err
	}
	// The mail is out; if this write fails the next attempt sends again with the same
	// Message-ID (at least once, like alerts).
	return id, os.WriteFile(sentPath(base), append(b, '\n'), 0o600)
}
