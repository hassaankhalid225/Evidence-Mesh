package report

import (
	"strings"
	"testing"
)

// PRD FR-EVD-06 lint: 100% of the fields of plan.json and manifest.json carry at least one clause
// tag or an explicit none with a reason.
func TestFieldClausesCoverEveryField(t *testing.T) {
	if err := checkFieldClauses(); err != nil {
		t.Fatal(err)
	}
	paths := PackFieldPaths()
	got := FieldClauses()
	if len(got) != len(paths) || len(paths) < 100 {
		t.Fatalf("%d tagged of %d fields", len(got), len(paths))
	}
	for i, f := range got {
		if f.Path != paths[i] {
			t.Fatalf("entry %d is %s, want %s", i, f.Path, paths[i])
		}
		cl := f.Clauses()
		if len(cl) == 0 || (f.None != "" && !strings.HasPrefix(cl[0], ClauseNone)) {
			t.Errorf("%s: clauses %v", f.Path, cl)
		}
	}
	// Spot checks: a nested field inherits; an own entry wins over the parent's.
	for path, want := range map[string]string{
		"manifest.drift.transitions":            "drift",
		"manifest.versions.limitationsRegistry": "limitations",
		"manifest.versions.engine":              "configuration",
		"plan.assertionCriteria.profile":        "requirements",
		"plan.assertionCriteria.criteria":       "plans",
	} {
		found := false
		for _, f := range got {
			if f.Path == path {
				found = true
				if f.Section != want {
					t.Errorf("%s: section %q, want %q", path, f.Section, want)
				}
			}
		}
		if !found {
			t.Errorf("%s: not listed", path)
		}
	}
}

func TestFieldClausesCheckRefusesGaps(t *testing.T) {
	saved := fieldClauses
	defer func() { fieldClauses = saved }()
	for name, mutate := range map[string]func(){
		"missing top-level": func() { fieldClauses = fieldClauses[1:] },
		"both":              func() { fieldClauses = append(fieldClauses[:0:0], saved...); fieldClauses[1].None = "x" },
		"unknown section":   func() { fieldClauses = append(fieldClauses[:0:0], saved...); fieldClauses[1].Section = "nope" },
		"not a field": func() {
			fieldClauses = append(append(fieldClauses[:0:0], saved...), FieldClause{Path: "plan.nope", Section: "plans"})
		},
		"twice": func() { fieldClauses = append(append(fieldClauses[:0:0], saved...), saved[1]) },
	} {
		mutate()
		if err := checkFieldClauses(); err == nil {
			t.Errorf("%s: accepted", name)
		}
		fieldClauses = saved
	}
}
