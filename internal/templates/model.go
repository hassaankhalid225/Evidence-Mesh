// Package templates generates the customer templates of PRD FR-EVD-10 and F-DRF-07: end-user
// requirements, the statement of validation/verification completion (FSR Code 24.13), the change
// impact assessment (FSR Code 24.9.18) and the reviewer attestation.
//
// Templates are separate, editable (DOCX and Markdown), unsigned documents marked "To be completed
// and signed by the customer". EvidenceMesh pre-fills facts only, taken from verified evidence
// packs, verified drift ledgers and the verified change-watcher log. Every assessment, conclusion,
// decision and authorisation field is left empty for the customer.
//
// The rule is structural, not textual: every field and table column has an Origin (an
// EvidenceMesh fact, a pre-printed guide label, or a customer entry) and every section has a Kind.
// Validate refuses a document in which a customer entry carries text, or in which a conclusion,
// decision or authorisation section carries anything but empty customer entries. The renderers
// call Validate and Lint first, so an invalid template is never written.
package templates

import (
	"errors"
	"fmt"
	"strings"
)

// Origin says who supplies the content of a field or table column.
type Origin int

const (
	// Entry is content the customer writes. Generated templates leave it empty.
	Entry Origin = iota + 1
	// Fact is a value EvidenceMesh copies from verified input (a pack, a ledger, the change log).
	Fact
	// Guide is a pre-printed EvidenceMesh label, such as the name of a check a reviewer may perform.
	Guide
)

func (o Origin) String() string {
	switch o {
	case Entry:
		return "customer entry"
	case Fact:
		return "fact"
	case Guide:
		return "guide"
	}
	return fmt.Sprintf("origin(%d)", int(o))
}

// Kind classifies a section.
type Kind string

// Section kinds. Assessment, Conclusion, Decision and Authorisation sections are restricted: they
// may hold only empty customer entries (and pre-printed guide labels and guidance text).
const (
	KindGuidance      Kind = "guidance"
	KindFacts         Kind = "facts"
	KindEntry         Kind = "customer-entry"
	KindAssessment    Kind = "assessment"
	KindConclusion    Kind = "conclusion"
	KindDecision      Kind = "decision"
	KindAuthorisation Kind = "authorisation"
	KindSources       Kind = "sources"
)

// Restricted reports whether a section kind may hold only empty customer entries.
func (k Kind) Restricted() bool {
	switch k {
	case KindAssessment, KindConclusion, KindDecision, KindAuthorisation:
		return true
	}
	return false
}

// Notice is printed at the top of every template, in its page header and in templates.json.
const Notice = "To be completed and signed by the customer. EvidenceMesh does not state that any method is valid " +
	"or fit for purpose. This template is unsigned and is not part of any signed EvidenceMesh evidence pack."

// HeaderNotice is the short marking repeated in the page header of every DOCX page.
const HeaderNotice = "To be completed and signed by the customer. Unsigned template."

// ExamplePrefix starts the first cell of every example row.
const ExamplePrefix = "EXAMPLE"

// Document is one template.
type Document struct {
	ID       string // file stem, e.g. "impact-assessment"
	Title    string
	Subtitle string
	Notice   string // must equal Notice
	// ThirdParty is the FSR-G-218 §8.2.1 quotation shown under the notice.
	ThirdParty Quote
	Sections   []Section
}

// Section is a numbered part of a template.
type Section struct {
	Heading string
	Kind    Kind
	Blocks  []Block
}

// Block is one element of a section: Para, Sub, Bullets, Quote, Fields or Table.
type Block interface{ block() }

// Para is EvidenceMesh-authored guidance text.
type Para struct{ Text string }

// Sub is a sub-heading.
type Sub struct{ Text string }

// Bullets is a list of EvidenceMesh-authored guidance items.
type Bullets struct{ Items []string }

// Quote is a verbatim quotation of a standard or guidance document, with its citation. Quotes are
// not EvidenceMesh-authored text: the wording lint does not apply to them.
type Quote struct {
	Text string
	Cite string
}

// Fields is a two-column table of labelled fields.
type Fields struct{ Rows []Field }

// Field is one labelled value.
type Field struct {
	Label  string
	Hint   string // guidance shown with the label (never in the entry cell)
	Origin Origin // Entry or Fact
	Value  string // Fact only; an Entry value must be empty
	// Verbatim marks a Fact value that is third-party text copied verbatim (for example a provider
	// changelog title or a person's recorded rationale). It is shown in quotation marks and is not
	// EvidenceMesh-authored.
	Verbatim bool
	// Lines is the suggested height of an empty entry cell, in lines (DOCX only).
	Lines int
}

// Table is a table with typed columns.
type Table struct {
	Columns []Column
	Rows    []Row
}

// Column is one table column.
type Column struct {
	Header string
	Origin Origin
	Width  int // relative width
}

// Row is one table row. Example rows are allowed only in customer-entry sections and must start
// with ExamplePrefix.
type Row struct {
	Cells   []string
	Example bool
}

func (Para) block()    {}
func (Sub) block()     {}
func (Bullets) block() {}
func (Quote) block()   {}
func (Fields) block()  {}
func (Table) block()   {}

// ErrPrefilled is returned by Validate when a customer entry or a restricted section carries
// content that only the customer may write.
var ErrPrefilled = errors.New("templates: pre-filled customer field")

// Validate checks the structural rules of FR-EVD-10:
//
//   - the document carries the notice and the FSR-G-218 §8.2.1 quotation;
//   - every customer entry is empty (example rows of customer-entry sections excepted);
//   - facts appear only in fact sections, and every fact has a value;
//   - restricted sections (assessment, conclusion, decision, authorisation) hold no facts, no
//     examples and no customer text.
func Validate(d *Document) error {
	var errs []error
	bad := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	prefilled := func(format string, a ...any) {
		errs = append(errs, fmt.Errorf("%w: "+format, append([]any{ErrPrefilled}, a...)...))
	}
	if d.ID == "" || d.Title == "" {
		bad("templates: document without ID or title")
	}
	if d.Notice != Notice {
		bad("templates: %s: the notice %q is missing or changed", d.ID, Notice)
	}
	if d.ThirdParty != ThirdPartyQuote {
		bad("templates: %s: the FSR-G-218 §8.2.1 quotation is missing or changed", d.ID)
	}
	if len(d.Sections) == 0 {
		bad("templates: %s: no sections", d.ID)
	}
	for _, s := range d.Sections {
		where := d.ID + " / " + s.Heading
		switch s.Kind {
		case KindGuidance, KindFacts, KindEntry, KindAssessment, KindConclusion, KindDecision, KindAuthorisation, KindSources:
		default:
			bad("templates: %s: unknown section kind %q", where, s.Kind)
		}
		for _, b := range s.Blocks {
			switch b := b.(type) {
			case Fields:
				for _, f := range b.Rows {
					if strings.TrimSpace(f.Label) == "" {
						bad("templates: %s: field without a label", where)
					}
					switch f.Origin {
					case Entry:
						if f.Value != "" {
							prefilled("%s: customer field %q has text %q", where, f.Label, f.Value)
						}
						if f.Verbatim {
							bad("templates: %s: customer field %q is marked verbatim", where, f.Label)
						}
					case Fact:
						if s.Kind != KindFacts {
							prefilled("%s: fact field %q in a %s section", where, f.Label, s.Kind)
						}
						if strings.TrimSpace(f.Value) == "" {
							bad("templates: %s: fact field %q has no value", where, f.Label)
						}
					default:
						bad("templates: %s: field %q has origin %s", where, f.Label, f.Origin)
					}
				}
			case Table:
				validateTable(b, s.Kind, where, bad, prefilled)
			case Para, Sub, Bullets, Quote:
			default:
				bad("templates: %s: unknown block %T", where, b)
			}
		}
	}
	return errors.Join(errs...)
}

func validateTable(t Table, k Kind, where string, bad, prefilled func(string, ...any)) {
	if len(t.Columns) == 0 {
		bad("templates: %s: table without columns", where)
	}
	for _, c := range t.Columns {
		switch c.Origin {
		case Entry, Guide:
		case Fact:
			if k != KindFacts {
				prefilled("%s: fact column %q in a %s section", where, c.Header, k)
			}
		default:
			bad("templates: %s: column %q has origin %s", where, c.Header, c.Origin)
		}
	}
	for i, r := range t.Rows {
		if len(r.Cells) != len(t.Columns) {
			bad("templates: %s: row %d has %d cells for %d columns", where, i+1, len(r.Cells), len(t.Columns))
			continue
		}
		if r.Example {
			if k != KindEntry {
				prefilled("%s: example row %d in a %s section", where, i+1, k)
			}
			if !strings.HasPrefix(r.Cells[0], ExamplePrefix) {
				bad("templates: %s: example row %d does not start with %q", where, i+1, ExamplePrefix)
			}
			continue
		}
		for j, c := range t.Columns {
			cell := r.Cells[j]
			switch {
			case c.Origin == Entry && cell != "":
				prefilled("%s: row %d, customer column %q has text %q", where, i+1, c.Header, cell)
			case c.Origin == Fact && strings.TrimSpace(cell) == "":
				bad("templates: %s: row %d, fact column %q is empty", where, i+1, c.Header)
			}
		}
	}
}
