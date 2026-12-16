// Package report renders human-readable validation reports from verified evidence packs and
// enforces the product's wording rules (PRD FR-EVD-12).
package report

import "github.com/hassaankhalid225/evidence-mesh/internal/wording"

// ForbiddenTerms are words EvidenceMesh output must not use about itself or a customer's method
// (docs/product/02-PRD.md, "Wording rules"). Verbatim quotations and explicit negations are
// allowed. The lint lives in package wording, shared by every renderer of outward text.
var ForbiddenTerms = wording.ForbiddenTerms

// Violation is one forbidden term used affirmatively.
type Violation = wording.Violation

// LintText checks plain text (or Markdown); see wording.LintText.
func LintText(text string) []Violation { return wording.LintText(text) }

// LintHTML strips tags and entities, then applies LintText; see wording.LintHTML.
func LintHTML(doc string) []Violation { return wording.LintHTML(doc) }
