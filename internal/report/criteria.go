package report

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// Per-assertion acceptance criteria (PRD FR-EVD-03) as the reports show them: the criteria
// pre-registered in the plan, each with the manifest's met / not-met assessment (check V19
// recomputed it before any report is built).

// CriterionRow is one pre-registered acceptance criterion with its assessment.
type CriterionRow struct {
	evidence.Criterion
	Status   string // met, not-met or not-assessed
	Findings int    // findings outside documented known limitations
	Covered  int    // findings covered by documented known limitations
	// Threshold is the largest number of findings with which the criterion is met, e.g.
	// "0 (100%)" or "at most 2".
	Threshold string
	// Population is e.g. "209 expected items", or "–" when the assertion has no pre-registered
	// number of objects.
	Population string
	// Subjects name the findings outside limitations (container / key / child key / field),
	// at most maxSubjects of them, then a count.
	Subjects []string
}

const maxSubjects = 5

// NoCriteriaText is what the reports say for a pack whose plan pre-registers no per-assertion
// criteria.
const NoCriteriaText = "Not applicable: this pack's plan pre-registers no per-assertion acceptance criteria " +
	"(packs sealed before criteria version " + evidence.CriteriaVersion + "); the verdict policy above applies."

// StatusLabel is a criterion status as the reports print it.
func StatusLabel(s string) string {
	switch s {
	case evidence.CriterionMet:
		return "MET"
	case evidence.CriterionNotMet:
		return "NOT MET"
	case evidence.CriterionNotAssessed:
		return "NOT ASSESSED"
	}
	return strings.ToUpper(s)
}

// criteriaRows pairs every criterion of the plan with its assessment in the manifest, in the
// plan's order. Nil when the plan has no criteria.
func criteriaRows(plan *evidence.Plan, man *evidence.Manifest, gt *provider.GroundTruth) []CriterionRow {
	ac, a := plan.AssertionCriteria, man.CriteriaAssessment
	if ac == nil || a == nil {
		return nil
	}
	byID := map[string]evidence.CriterionResult{}
	for _, c := range a.Criteria {
		byID[c.ID] = c
	}
	subjects := map[string][]string{}
	for _, f := range man.Results.Findings {
		if id := evidence.CriterionOf(ac, gt, f); id != "" && f.Class != reconcile.Expected {
			subjects[id] = append(subjects[id], subject(f))
		}
	}
	rows := make([]CriterionRow, 0, len(ac.Criteria))
	for _, c := range ac.Criteria {
		r := byID[c.ID]
		row := CriterionRow{Criterion: c, Status: r.Status, Findings: r.Findings, Covered: r.Covered,
			Threshold: thresholdText(c.MaxFindings), Population: "–"}
		if c.Population != nil {
			row.Population = strconv.Itoa(*c.Population) + " " + c.Unit
		}
		s := subjects[c.ID]
		if len(s) > maxSubjects {
			s = append(append([]string{}, s[:maxSubjects]...), fmt.Sprintf("… (%d in all)", len(subjects[c.ID])))
		}
		row.Subjects = s
		rows = append(rows, row)
	}
	return rows
}

func thresholdText(max int) string {
	if max == 0 {
		return "0 (100%)"
	}
	return "at most " + strconv.Itoa(max)
}

// profileText names the customer requirement profile applied to the criteria.
func profileText(ac *evidence.AssertionCriteria) string {
	if ac == nil || ac.Profile == nil {
		return "None: the criteria are derived from the fixture and the rule catalogue only."
	}
	return fmt.Sprintf("%s (SHA-256 %s)", ac.Profile.ID, ac.Profile.SHA256)
}
