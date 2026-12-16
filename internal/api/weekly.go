package api

import (
	"net/http"

	"github.com/hassaankhalid225/evidence-mesh/internal/report"
	"github.com/hassaankhalid225/evidence-mesh/internal/watch"
)

// Weekly Drift Report endpoints (docs/architecture/WEEKLY_REPORT.md). The report is computed on
// each request from the verified ledger (and the verified change log, when the server has a watch
// directory), exactly as `emctl weekly` computes it, so both give the same content.

// weekly builds the report for the week in the query (default: the last complete week).
func (s *orgServer) weekly(r *http.Request) (*report.Weekly, *Problem) {
	q, p := query(r, "week")
	if p != nil {
		return nil, p
	}
	week := q.Get("week")
	if week == "" {
		week = report.LastCompleteWeek(s.opts.Now())
	} else if _, err := report.ParseISOWeek(week); err != nil {
		return nil, badRequest("week must be an ISO 8601 week such as 2026-W50")
	}
	snap, p := s.loadSnapshot()
	if p != nil {
		return nil, p
	}
	var changes []report.WeeklyChangeInput
	if s.opts.WatchDir != "" {
		cs, err := watch.LoadChanges(s.opts.WatchDir)
		if err != nil {
			s.log.Warn("change log does not verify", "err", err)
			return nil, watchUnverified(err)
		}
		for _, c := range cs {
			changes = append(changes, report.WeeklyChangeInput{ID: c.ID, Source: c.Source, Title: c.Title, Link: c.Link,
				Published: c.Published, ObservedAt: c.ObservedAt, Providers: c.Providers, Candidate: c.Candidate})
		}
	}
	wk, err := report.BuildWeekly(snap.ledger, week, changes, s.opts.WatchDir != "")
	if err != nil {
		s.log.Error("building weekly report", "week", week, "err", err)
		return nil, internalError()
	}
	return wk, nil
}

func (s *orgServer) handleWeekly(w http.ResponseWriter, r *http.Request) *Problem {
	wk, p := s.weekly(r)
	if p != nil {
		return p
	}
	return writeJSONTagged(w, r, wk)
}

func (s *orgServer) handleWeeklyReport(w http.ResponseWriter, r *http.Request) *Problem {
	wk, p := s.weekly(r)
	if p != nil {
		return p
	}
	html, err := report.RenderWeeklyHTML(wk)
	if err != nil {
		s.log.Error("rendering weekly report", "week", wk.Week, "err", err)
		return internalError()
	}
	h := w.Header()
	h.Set("Content-Type", mediaHTML)
	h.Set(headerContentSecurityPolicy, cspReport) // inline styles only, no scripts
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(html)
	return nil
}
