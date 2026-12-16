package wording

import (
	"errors"
	"strings"
	"testing"
)

// The sentence rules (quotations, negations, HTML blocks) are tested in internal/report
// (lint_test.go), which calls this package; these tests cover LintJSON and the error type.

func TestLintJSON(t *testing.T) {
	doc := `{"note":"Test results only.","link":"https://example.test/certified-apps",
		"items":[{"title":"Our method is validated."},{"title":"No result is admissible."}],
		"quoted":{"text":"The provider says it is certified.","nested":["guaranteed"]}}`
	v := LintJSON([]byte(doc))
	terms := []string{}
	for _, x := range v {
		terms = append(terms, x.Term)
	}
	if got := strings.Join(terms, ","); got != "certified,guaranteed,validated" {
		t.Errorf("violations %s (%+v)", got, v)
	}
	// A skipped key exempts everything below it; a URL is never prose.
	if v := LintJSON([]byte(doc), "quoted", "items"); len(v) != 0 {
		t.Errorf("skip: %+v", v)
	}
	// Each value is its own paragraph: a negation in one value does not excuse another value.
	if v := LintJSON([]byte(`["Nothing here is not", "The method is validated."]`)); len(v) != 1 {
		t.Errorf("negation leaked across values: %+v", v)
	}
	// Order of keys does not change the result.
	a := LintJSON([]byte(`{"a":"validated","b":"certified"}`))
	b := LintJSON([]byte(`{"b":"certified","a":"validated"}`))
	if len(a) != 2 || a[0] != b[0] || a[1] != b[1] {
		t.Errorf("key order: %+v vs %+v", a, b)
	}
	if v := LintJSON([]byte(`{`)); len(v) != 1 || v[0].Term != "invalid JSON" {
		t.Errorf("invalid JSON: %+v", v)
	}
}

func TestCheck(t *testing.T) {
	if err := Check("x", nil); err != nil {
		t.Errorf("no violations: %v", err)
	}
	err := Check("alert a1 (email)", LintText("This is certified. It is guaranteed."))
	var we *Error
	if !errors.As(err, &we) || len(we.Violations) != 2 {
		t.Fatalf("%v", err)
	}
	for _, want := range []string{"alert a1 (email)", "FR-EVD-12", `"certified" in "This is certified."`, `"guaranteed" in "It is guaranteed."`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
}
