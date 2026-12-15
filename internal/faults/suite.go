package faults

import (
	"fmt"
	"sort"
	"strconv"

	"github.com/hassaankhalid225/evidence-mesh/internal/detrand"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// Trial is one defect applied to one fixture set with one seed.
type Trial struct {
	Set        string            `json:"set"`
	Defect     string            `json:"defect"`
	Trial      int               `json:"trial"`
	Control    bool              `json:"control"`
	Injection  Injection         `json:"injection"`
	Instances  int               `json:"instances"` // subjects injected
	Detected   int               `json:"detected"`  // subjects detected by an expected rule
	FiredRules []string          `json:"firedRules"`
	Verdict    reconcile.Verdict `json:"verdict"`
}

// DefectStat aggregates trials per defect.
type DefectStat struct {
	Defect      string  `json:"defect"`
	Description string  `json:"description"`
	Control     bool    `json:"control"`
	Trials      int     `json:"trials"`
	Instances   int     `json:"instances"`
	Detected    int     `json:"detected"`
	Rate        float64 `json:"rate"`
	FalseAlarms int     `json:"falseAlarms"` // controls only: trials with any finding
}

// Report is the defect-suite outcome.
type Report struct {
	Trials        []Trial      `json:"trials"`
	PerDefect     []DefectStat `json:"perDefect"`
	Instances     int          `json:"instances"`
	Detected      int          `json:"detected"`
	DetectionRate float64      `json:"detectionRate"`
	ControlTrials int          `json:"controlTrials"`
	FalseAlarms   int          `json:"falseAlarms"`
}

// RunItemSuite applies every item defect `trials` times to copies of a clean collection.
func RunItemSuite(set string, gt *provider.GroundTruth, clean *provider.Collection, trials int) []Trial {
	var out []Trial
	for _, d := range ItemDefects() {
		for t := 0; t < trials; t++ {
			col := CloneCollection(clean)
			rng := detrand.NewFromStrings("defect-suite", set, d.ID, strconv.Itoa(t))
			inj, ok := d.Apply(col, gt, rng)
			if !ok {
				break // nothing suitable in this set; further trials would also skip
			}
			inj.Defect = d.ID
			res := reconcile.Reconcile(gt, col, reconcile.Options{})
			out = append(out, Score(set, d.ID, t, d.Control, d.ExpectRules, inj, res))
		}
	}
	return out
}

// Score attributes findings to injected subjects.
func Score(set, defect string, trial int, control bool, expect []string, inj Injection, res *reconcile.Result) Trial {
	tr := Trial{Set: set, Defect: defect, Trial: trial, Control: control, Injection: inj, Verdict: res.Verdict}
	fired := map[string]bool{}
	for _, f := range res.Findings {
		fired[f.Rule] = true
	}
	for r := range fired {
		tr.FiredRules = append(tr.FiredRules, r)
	}
	sort.Strings(tr.FiredRules)
	if control {
		return tr
	}
	want := map[string]bool{}
	for _, r := range expect {
		want[r] = true
	}
	tr.Instances = len(inj.Subjects)
	for _, s := range inj.Subjects {
		for _, f := range res.Findings {
			if !want[f.Rule] || f.Container != s.Container {
				continue
			}
			if s.Key != "" && f.Key != "" && f.Key != s.Key {
				continue
			}
			if s.Key != "" && f.Key == "" && f.Rule != "COMP-005" {
				continue
			}
			if s.ChildKey != "" && f.ChildKey != s.ChildKey {
				continue
			}
			tr.Detected++
			break
		}
	}
	return tr
}

// Summarise builds per-defect statistics and totals.
func Summarise(trials []Trial) Report {
	rep := Report{Trials: trials}
	desc := map[string]string{}
	for _, d := range ItemDefects() {
		desc[d.ID] = d.Description
	}
	for _, d := range TransportDefects() {
		desc[d.ID] = d.Description
	}
	stats := map[string]*DefectStat{}
	for _, t := range trials {
		s, ok := stats[t.Defect]
		if !ok {
			s = &DefectStat{Defect: t.Defect, Description: desc[t.Defect], Control: t.Control}
			stats[t.Defect] = s
		}
		s.Trials++
		if t.Control {
			rep.ControlTrials++
			if len(t.FiredRules) > 0 {
				s.FalseAlarms++
				rep.FalseAlarms++
			}
			continue
		}
		s.Instances += t.Instances
		s.Detected += t.Detected
		rep.Instances += t.Instances
		rep.Detected += t.Detected
	}
	for _, s := range stats {
		if s.Instances > 0 {
			s.Rate = float64(s.Detected) / float64(s.Instances)
		}
		rep.PerDefect = append(rep.PerDefect, *s)
	}
	sort.Slice(rep.PerDefect, func(i, j int) bool { return rep.PerDefect[i].Defect < rep.PerDefect[j].Defect })
	if rep.Instances > 0 {
		rep.DetectionRate = float64(rep.Detected) / float64(rep.Instances)
	}
	return rep
}

// Markdown renders the report as a table for STATUS.md and CI logs.
func (r Report) Markdown() string {
	s := "| Defect | Trials | Instances | Detected | Rate | Control false alarms |\n|---|---|---|---|---|---|\n"
	for _, d := range r.PerDefect {
		rate, fa := "—", "—"
		if d.Control {
			fa = fmt.Sprintf("%d/%d", d.FalseAlarms, d.Trials)
		} else {
			rate = fmt.Sprintf("%.1f%%", 100*d.Rate)
		}
		s += fmt.Sprintf("| %s | %d | %d | %d | %s | %s |\n", d.Defect, d.Trials, d.Instances, d.Detected, rate, fa)
	}
	s += fmt.Sprintf("\n**Detection rate: %.2f%% (%d/%d injected defect instances). Control false alarms: %d/%d.**\n",
		100*r.DetectionRate, r.Detected, r.Instances, r.FalseAlarms, r.ControlTrials)
	return s
}
