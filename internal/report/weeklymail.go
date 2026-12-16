package report

import (
	"fmt"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/wording"
)

// WeeklyMailText renders the plain-text email that accompanies a Weekly Drift Report: a subject
// line with the status counts and a body that lists the streams needing attention. The report
// itself travels as attachments (PDF for people, JSON for tools); this text is a summary of the
// same report and states nothing the report does not. Like the report, it refuses a subject or text
// that breaks the wording rules (FR-EVD-12).
func WeeklyMailText(w *Weekly) (subject, text string, err error) {
	s := w.Summary
	subject = fmt.Sprintf("[EvidenceMesh] Weekly Drift Report %s: %d drift detected, %d under confirmation, %d not tested",
		w.Week, s.DriftDetected, s.UnderConfirmation, s.NotTested)

	var b strings.Builder
	fmt.Fprintf(&b, "EvidenceMesh Weekly Drift Report, ISO week %s (%s to %s, UTC)\n\n", w.Week, dateOnly(w.From, 0), dateOnly(w.To, -1))
	fmt.Fprintf(&b, "%d stream(s): %d drift detected, %d under confirmation, %d pass, %d inconclusive, %d not tested.\n",
		s.Streams, s.DriftDetected, s.UnderConfirmation, s.Pass, s.Inconclusive, s.NotTested)
	if w.Watching {
		fmt.Fprintf(&b, "%d provider change(s) flagged as drift candidates this week.\n", len(w.Changes))
	} else {
		b.WriteString("Provider changes: the change watcher was not configured.\n")
	}

	var attention []string
	for _, st := range w.Streams {
		if st.Status == WeeklyPass {
			continue
		}
		line := fmt.Sprintf("  %-18s %s", strings.ToUpper(strings.ReplaceAll(st.Status, "-", " ")), st.Stream)
		if n := len(st.OpenIssues); n > 0 {
			line += fmt.Sprintf(" (%d open drift issue(s))", n)
		}
		if st.GapSlots > 0 {
			line += fmt.Sprintf(" (%d missed slot(s))", st.GapSlots)
		}
		attention = append(attention, line)
	}
	if len(attention) == 0 {
		b.WriteString("\nNo stream needs attention this week.\n")
	} else {
		b.WriteString("\nStreams needing attention:\n" + strings.Join(attention, "\n") + "\n")
	}

	head := w.Ledger.HeadHash
	if head == "" {
		head = "(empty ledger)"
	}
	fmt.Fprintf(&b, "\nComputed from the drift ledger: %d entries, head hash %s.\n", w.Ledger.Entries, head)
	b.WriteString("\n" + w.Note + "\n")
	if err := wording.Check("report: weekly report email", wording.LintText(subject+"\n\n"+b.String())); err != nil {
		return "", "", err
	}
	return subject, b.String(), nil
}

// dateOnly returns the date of an RFC 3339 time, moved by days (the report's To is the exclusive
// end, so the last day of the week is To minus one day).
func dateOnly(ts string, days int) string {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return ts
	}
	return t.UTC().AddDate(0, 0, days).Format(time.DateOnly)
}
