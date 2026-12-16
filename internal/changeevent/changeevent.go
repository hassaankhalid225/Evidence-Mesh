// Package changeevent builds the Change Event (PRD F-DRF-07, FR-DRF-08, UJ-2 steps 7–8): one drift
// issue exported as canonical JSON (schema change-event/v1, change-event-v1.schema.json) and as
// an HTML page in the report style, for the customer to attach to their own change impact
// assessment (FSR Code of Practice v2, 24.9.18–24.9.19).
//
// What it holds, and where each part comes from:
//
//   - what changed (rule ID, name and "fires when" text) and the classification: the rule
//     catalogue of this build (internal/reconcile);
//   - the affected stream, evidence type, recipe and assertion: the stream and signature;
//   - the status, open since, age and the full state history with ledger entry numbers and run
//     IDs: the verified drift ledger (hash chain and replay);
//   - "did our configuration change?": the configuration fingerprints the ledger records;
//   - the run packs of every run that recorded a transition: each verified (evidence.Verify) and
//     matched to the manifest hash in the ledger, when a run store is given;
//   - linked provider change entries, with the linker's name and rationale verbatim: the change
//     watcher's verified change log and link log, when given;
//   - one recommended action per rule ID: a fixed, non-prescriptive sentence (RecommendedActions).
//
// Customer-decision fields (potential to influence results, the impact decision, and so on) are
// always present and always null, and are marked as supplied by the customer. Validate refuses an
// event in which any of them has a value, and every renderer calls Validate first.
//
// Determinism: the output depends only on its inputs. No clock is read; the only times are those
// the ledger and the change watcher's logs record, and the age is measured against the newest run
// time-stamp in the ledger. Field order is fixed by the structs, lists are in ledger order or
// sorted, and map keys are sorted by encoding/json, so the same inputs give the same bytes.
package changeevent

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
	"github.com/hassaankhalid225/evidence-mesh/internal/templates"
)

// SchemaURI identifies the format (the "schema" field). Bump it with any incompatible change, and
// update change-event-v1.schema.json with any change at all.
const SchemaURI = "https://evidencemesh.io/schemas/change-event/v1"

// SuppliedByCustomer marks a field only the customer fills in.
const SuppliedByCustomer = "customer"

// Notice states what a Change Event is (product wording rules, PRD §6).
const Notice = "Test results from EvidenceMesh's repeated known-answer testing of evidence collection, for the " +
	"recipient's own method validation or verification. This Change Event records drift detected by fixed rules; it " +
	"does not state that any method is valid or fit for purpose, and it is not a statement about any provider's " +
	"product quality. The fields under customerDecisions are supplied by the customer and are always empty here. " +
	"This export is unsigned: anyone holding the same verified ledger, run packs and change watcher logs can produce " +
	"the same bytes with emctl changeevent."

// Configuration answers.
const (
	ConfigUnchanged   = "no"
	ConfigChanged     = "yes"
	ConfigNotCompared = "not-compared"
)

// Provider change states.
const (
	ChangesVerified    = "verified"
	ChangesNotSupplied = "not-supplied"
)

// Age end points.
const (
	AgeToLedgerTime = "ledger-time"
	AgeToResolvedAt = "resolved-at"
)

// ChangeEvent is the change-event/v1 document. Field order is the JSON order.
type ChangeEvent struct {
	Schema            string            `json:"schema"`
	ID                string            `json:"id"`
	Notice            string            `json:"notice"`
	Source            Source            `json:"source"`
	WhatChanged       WhatChanged       `json:"whatChanged"`
	Affected          Affected          `json:"affected"`
	Classification    Classification    `json:"classification"`
	Status            Status            `json:"status"`
	History           []Transition      `json:"history"`
	Configuration     Configuration     `json:"configuration"`
	Runs              []Run             `json:"runs"`
	ProviderChanges   ProviderChanges   `json:"providerChanges"`
	RecommendedAction RecommendedAction `json:"recommendedAction"`
	CustomerDecisions CustomerDecisions `json:"customerDecisions"`
}

// Source names the verified records the event was built from.
type Source struct {
	Ledger   LedgerSource  `json:"ledger"`
	RunPacks RunPackSource `json:"runPacks"`
	// RuleSet is the rule catalogue version of this build (whatChanged.rule comes from it).
	RuleSet string `json:"ruleSet"`
}

// LedgerSource is the drift ledger state the event was computed from.
type LedgerSource struct {
	Entries  int    `json:"entries"`
	HeadHash string `json:"headHash"`
	// SHA256 is the SHA-256 of the ledger file bytes that verified.
	SHA256 string       `json:"sha256"`
	Policy drift.Policy `json:"policy"`
	// Time is the newest run time-stamp in the ledger (RFC 3339 UTC): the "now" of the export.
	Time         string `json:"time"`
	Verification string `json:"verification"`
}

// RunPackSource says whether the run packs were verified.
type RunPackSource struct {
	Verified bool   `json:"verified"`
	Detail   string `json:"detail"`
}

// WhatChanged is the rule that fired, from the rule catalogue.
type WhatChanged struct {
	Signature string `json:"signature"`
	Rule      Rule   `json:"rule"`
}

// Rule is one rule of the catalogue. InCatalogue is false when the ledger names a rule ID this
// build's catalogue does not hold (a ledger written by another rule set); name and text are then
// empty rather than guessed.
type Rule struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	FiresWhen   string `json:"firesWhen"`
	InCatalogue bool   `json:"inCatalogue"`
}

// Affected is what the issue concerns.
type Affected struct {
	Stream       string      `json:"stream"`
	Provider     string      `json:"provider"`
	EvidenceType string      `json:"evidenceType"`
	Fixture      string      `json:"fixture"`
	Recipe       string      `json:"recipe"`
	Assertions   []Assertion `json:"assertions"`
}

// Assertion is a rule applied to one scope of the fixture: the signature, split into its parts.
type Assertion struct {
	ID        string `json:"id"` // the signature
	Rule      string `json:"rule"`
	Container string `json:"container"`
	ItemKey   string `json:"itemKey"`
	ChildKey  string `json:"childKey"`
	Field     string `json:"field"`
}

// Classification comes from the rule catalogue.
type Classification struct {
	Severity      string `json:"severity"`
	Class         string `json:"class"`
	ErrorCategory string `json:"errorCategory"`
}

// Status is the issue's state at the end of the ledger, and how long it has been open.
type Status struct {
	Current        string `json:"current"`
	Meaning        string `json:"meaning"`
	FirstSeenRun   string `json:"firstSeenRun"`
	LastSeenRun    string `json:"lastSeenRun"`
	ConfirmedInRun string `json:"confirmedInRun"`
	// OpenSince is the time of the transition that opened the current (or, when resolved, the
	// last) episode: from "none" or from "resolved".
	OpenSince  string  `json:"openSince"`
	ResolvedAt *string `json:"resolvedAt"`
	// AgeSeconds runs from OpenSince to ResolvedAt when resolved, else to the ledger time.
	AgeSeconds int64  `json:"ageSeconds"`
	Age        string `json:"age"`
	AgeTo      string `json:"ageTo"`
}

// Transition is one recorded status change.
type Transition struct {
	LedgerEntry    int      `json:"ledgerEntry"`
	At             string   `json:"at"`
	From           string   `json:"from"`
	To             string   `json:"to"`
	RunID          string   `json:"runId"`
	ManifestSHA256 string   `json:"manifestSha256"`
	ConfigChanged  []string `json:"configChanged"`
}

// Configuration answers "did our configuration change?": the configuration fingerprint of the
// stream's last PASS run before the issue first appeared, against the run that first saw it.
type Configuration struct {
	Question  string      `json:"question"`
	Answer    string      `json:"answer"`
	Detail    string      `json:"detail"`
	Baseline  *ConfigSide `json:"baseline"`
	FirstSeen ConfigSide  `json:"firstSeen"`
	Changed   []string    `json:"changed"`
}

// ConfigSide is one run's configuration fingerprint as the ledger records it.
type ConfigSide struct {
	RunID      string            `json:"runId"`
	Recorded   bool              `json:"recorded"`
	SHA256     string            `json:"sha256"`
	Components map[string]string `json:"components"`
}

// Run is the verified run pack of a run that recorded a transition of the issue.
type Run struct {
	RunID             string   `json:"runId"`
	LedgerEntry       int      `json:"ledgerEntry"`
	Verdict           string   `json:"verdict"`
	ManifestTime      string   `json:"manifestTime"`
	ManifestSHA256    string   `json:"manifestSha256"`
	FingerprintSHA256 string   `json:"fingerprintSha256"`
	TrustWarnings     []string `json:"trustWarnings"`
}

// ProviderChanges are the change entries a person linked to the issue.
type ProviderChanges struct {
	State  string `json:"state"`
	Detail string `json:"detail"`
	Links  []Link `json:"links"`
}

// Link is one recorded link; Linker and Rationale are verbatim.
type Link struct {
	ChangeID       string `json:"changeId"`
	Type           string `json:"type"`
	Linker         string `json:"linker"`
	Rationale      string `json:"rationale"`
	At             string `json:"at"`
	FromSuggestion bool   `json:"fromSuggestion"`
	Change         Change `json:"change"`
}

// Change is a change watcher entry; Title is verbatim from the provider's changelog.
type Change struct {
	ID         string   `json:"id"`
	Source     string   `json:"source"`
	Providers  []string `json:"providers"`
	Kind       string   `json:"kind"`
	Title      string   `json:"title"`
	Link       string   `json:"link"`
	Published  string   `json:"published"`
	ObservedAt string   `json:"observedAt"`
}

// RecommendedAction is the fixed suggestion for the rule (RecommendedActions).
type RecommendedAction struct {
	Rule string `json:"rule"`
	Text string `json:"text"`
	Note string `json:"note"`
}

// CustomerField is a field only the customer fills in. Value is always null in a Change Event.
type CustomerField struct {
	Label      string  `json:"label"`
	Reference  string  `json:"reference"`
	SuppliedBy string  `json:"suppliedBy"`
	Value      *string `json:"value"`
}

// CustomerDecisions are the customer's assessment, decision and authorisation (FSR Code of
// Practice v2, 24.9.18–24.9.19), mirroring sections 6–8 of the impact-assessment template. Every
// field of type CustomerField here is checked by Validate.
type CustomerDecisions struct {
	Note                                  string        `json:"note"`
	PotentialToInfluenceResults           CustomerField `json:"potentialToInfluenceResults"`
	ImpactDecision                        CustomerField `json:"impactDecision"`
	RiskAssessment                        CustomerField `json:"riskAssessment"`
	VerificationAgainstOriginalValidation CustomerField `json:"verificationAgainstOriginalValidation"`
	RevalidationOrReverification          CustomerField `json:"revalidationOrReverification"`
	Actions                               CustomerField `json:"actions"`
	AssessedBy                            CustomerField `json:"assessedBy"`
	AuthorisedBy                          CustomerField `json:"authorisedBy"`
}

func customer(label, ref string) CustomerField {
	return CustomerField{Label: label, Reference: ref, SuppliedBy: SuppliedByCustomer}
}

// NewCustomerDecisions returns the customer-decision fields, all empty.
func NewCustomerDecisions() CustomerDecisions {
	const c24918, c24919 = "FSR Code of Practice v2, 24.9.18", "FSR Code of Practice v2, 24.9.19"
	return CustomerDecisions{
		Note: "Supplied by the customer. EvidenceMesh leaves every field here empty (null): the assessment, the decision " +
			"and the authorisation are the forensic unit's own.",
		PotentialToInfluenceResults:           customer("Potential to influence the results obtained?", c24919),
		ImpactDecision:                        customer("Impact decision, with reasons", c24918),
		RiskAssessment:                        customer("Risk assessment of the change", c24918),
		VerificationAgainstOriginalValidation: customer("Verification against the original validation", c24918),
		RevalidationOrReverification:          customer("Revalidation or re-verification: needed or not, scope, by when", c24919),
		Actions:                               customer("Actions, owners and due dates", ""),
		AssessedBy:                            customer("Assessed by: name, role and date", ""),
		AuthorisedBy:                          customer("Authorised by: name, role and date", ""),
	}
}

// ErrCustomerField is returned by Validate when a customer-decision field carries a value.
var ErrCustomerField = errors.New("changeevent: a customer-decision field has a value; only the customer fills these in")

// Validate checks the structural rules: the schema and notice are this package's, and every
// customer-decision field is empty and marked as supplied by the customer. It walks the struct
// by reflection, so a field added later is checked too.
func Validate(ev *ChangeEvent) error {
	var errs []error
	if ev.Schema != SchemaURI {
		errs = append(errs, fmt.Errorf("changeevent: schema %q, want %q", ev.Schema, SchemaURI))
	}
	if ev.Notice != Notice {
		errs = append(errs, errors.New("changeevent: the notice is missing or changed"))
	}
	v := reflect.ValueOf(ev.CustomerDecisions)
	n := 0
	for i := 0; i < v.NumField(); i++ {
		f, ok := v.Field(i).Interface().(CustomerField)
		if !ok {
			continue
		}
		n++
		name := v.Type().Field(i).Tag.Get("json")
		if f.Value != nil {
			errs = append(errs, fmt.Errorf("%w: %s", ErrCustomerField, name))
		}
		if f.SuppliedBy != SuppliedByCustomer || strings.TrimSpace(f.Label) == "" {
			errs = append(errs, fmt.Errorf("changeevent: customer field %s is not labelled and marked as supplied by the customer", name))
		}
	}
	if n == 0 {
		errs = append(errs, errors.New("changeevent: no customer-decision fields"))
	}
	return errors.Join(errs...)
}

// Input is what a Change Event is built from. Every part must already be verified.
type Input struct {
	// Ledger is a drift ledger that verified (drift.ReadJSONL: hash chain, sequence, policy and
	// replay); LedgerSHA256 is the SHA-256 of the bytes that verified.
	Ledger       *drift.Ledger
	LedgerSHA256 string
	Stream       string
	Signature    string
	// Runs are the verified run packs (templates.RunFromPack) of every run that recorded a
	// transition of the issue. RunPacksVerified says they were given; when false (a ledger file
	// without its run store), Runs must be empty and the event says so.
	Runs             []templates.RunFacts
	RunPacksVerified bool
	// Watch holds the verified change watcher facts (templates.FromWatch); nil when no change
	// watcher directory was given.
	Watch *WatchFacts
}

// WatchFacts are the change entries linked to the issue and the issue's links.
type WatchFacts struct {
	Changes []templates.ChangeFacts
	Links   []templates.LinkFacts
}

// ErrNoIssue is returned when the ledger tracks no issue with this stream and signature.
var ErrNoIssue = errors.New("changeevent: the ledger tracks no drift issue with this stream and signature")

// IssueID identifies a drift issue (stream and signature): the same for every export of it.
func IssueID(stream, sig string) string {
	s := sha256.Sum256([]byte(stream + "\n" + sig))
	return "ce_" + hex.EncodeToString(s[:16])
}

// statusMeaning explains each status with the ledger's policy (docs/architecture/RULES.md, "Drift").
func statusMeaning(s drift.Status, p drift.Policy) string {
	switch s {
	case drift.Suspected:
		return fmt.Sprintf("Suspected: the signature appeared in a conclusive run of the stream and is waiting for "+
			"confirmation (%d consecutive conclusive runs).", p.Confirmations)
	case drift.Confirmed:
		return fmt.Sprintf("Confirmed: the signature was present in %d or more consecutive conclusive runs of the stream.", p.Confirmations)
	case drift.Resolved:
		return "Resolved: the signature was absent from a later conclusive run of the stream. The history is kept."
	case drift.Flaky:
		return fmt.Sprintf("Flaky: the signature appeared and disappeared at least %d times within the last %d conclusive "+
			"runs of the stream. It stays tracked.", p.FlakyFlips, p.FlakyWindow)
	}
	return "Status " + string(s) + "."
}

var configDetail = map[string]string{
	ConfigUnchanged: "No component of EvidenceMesh's own configuration fingerprint (engine, rule set, collector, normalisers, " +
		"fixture, recipe, API, tenant settings, environment, and where recorded scopes, build digest and dependency modules) " +
		"differs between the baseline run and the run that first saw the issue. The time-stamp authority's identity is not " +
		"compared: it cannot change what a run collects.",
	ConfigChanged: "Components of EvidenceMesh's own configuration fingerprint differ between the baseline run and the run " +
		"that first saw the issue (listed in changed), so the drift may come from our side as well as from the provider. " +
		"The time-stamp authority's identity is not counted: it cannot change what a run collects.",
	ConfigNotCompared: "Not compared: the stream has no PASS run before the issue first appeared, or one of the two runs " +
		"has no configuration fingerprint in the ledger.",
}

// Build assembles the Change Event of one issue. It fails when the ledger does not track the
// issue, when RunPacksVerified is set but a run that recorded a transition has no matching
// verified pack, or when the result fails Validate.
func Build(in Input) (*ChangeEvent, error) {
	l := in.Ledger
	if l == nil || l.Tracker == nil {
		return nil, errors.New("changeevent: no verified ledger")
	}
	iss := l.Tracker.Issues[in.Stream][in.Signature]
	if iss == nil {
		return nil, fmt.Errorf("%w (stream %q, signature %q)", ErrNoIssue, in.Stream, in.Signature)
	}
	if !in.RunPacksVerified && len(in.Runs) > 0 {
		return nil, errors.New("changeevent: run facts given without RunPacksVerified")
	}
	ev := &ChangeEvent{Schema: SchemaURI, ID: IssueID(in.Stream, in.Signature), Notice: Notice,
		History: []Transition{}, Runs: []Run{}, CustomerDecisions: NewCustomerDecisions()}

	// Source and the ledger's time: the newest run time-stamp (gap entries carry a scheduler
	// clock, not a time-stamp, and are not used).
	var ledgerTime time.Time
	entryOfRun := map[string]drift.Entry{}
	for _, e := range l.Entries {
		o := e.Observation
		if o.Gap != nil {
			continue
		}
		entryOfRun[o.RunID] = e
		if t, err := time.Parse(time.RFC3339Nano, o.At); err == nil && t.After(ledgerTime) {
			ledgerTime = t
		}
	}
	ev.Source = Source{RuleSet: reconcile.RuleSetVersion, Ledger: LedgerSource{Entries: len(l.Entries), SHA256: in.LedgerSHA256,
		Policy: l.Tracker.Policy, Time: ledgerTime.UTC().Format(time.RFC3339),
		Verification: "hash chain, sequence, policy and replay of every entry verified before use"}}
	if n := len(l.Entries); n > 0 {
		ev.Source.Ledger.HeadHash = l.Entries[n-1].Hash
	}
	if in.RunPacksVerified {
		ev.Source.RunPacks = RunPackSource{Verified: true, Detail: "the run pack of every run that recorded a transition of " +
			"this issue verified (offline verifier checks) and matches the manifest hash in the ledger"}
	} else {
		ev.Source.RunPacks = RunPackSource{Detail: "only the ledger was given: run packs were not checked, and runs is empty"}
	}

	// What changed and the classification, from the rule catalogue.
	ev.WhatChanged = WhatChanged{Signature: in.Signature, Rule: Rule{ID: iss.Rule}}
	if r, ok := reconcile.RuleByID(iss.Rule); ok {
		ev.WhatChanged.Rule = Rule{ID: r.ID, Name: r.Name, FiresWhen: r.FiresWhen, InCatalogue: true}
		ev.Classification = Classification{Severity: string(r.Severity), Class: string(r.Class), ErrorCategory: string(r.Category)}
	}
	ev.Affected = affected(in.Stream, in.Signature, iss.Rule)

	// History, open since and age.
	var openSince, resolvedAt string
	for _, e := range l.Entries {
		for _, x := range e.Events {
			if x.Stream != in.Stream || x.Signature != in.Signature {
				continue
			}
			sum := ""
			if e.Observation.RunID == x.RunID {
				sum = e.Observation.ManifestSHA256
			}
			ev.History = append(ev.History, Transition{LedgerEntry: e.Seq, At: x.At, From: statusName(x.From), To: statusName(x.To),
				RunID: x.RunID, ManifestSHA256: sum, ConfigChanged: nonNil(x.ConfigChanged)})
			if x.From == drift.None || x.From == drift.Resolved {
				openSince = x.At
			}
			if x.To == drift.Resolved {
				resolvedAt = x.At
			}
		}
	}
	if len(ev.History) == 0 {
		return nil, fmt.Errorf("changeevent: the ledger records no transition of the issue (stream %q, signature %q)", in.Stream, in.Signature)
	}
	if openSince == "" {
		openSince = ev.History[0].At
	}
	ev.Status = Status{Current: string(iss.Status), Meaning: statusMeaning(iss.Status, l.Tracker.Policy), FirstSeenRun: iss.FirstSeen,
		LastSeenRun: iss.LastSeen, ConfirmedInRun: iss.ConfirmedIn, OpenSince: openSince, AgeTo: AgeToLedgerTime}
	end := ledgerTime
	if iss.Status == drift.Resolved && resolvedAt != "" {
		r := resolvedAt
		ev.Status.ResolvedAt, ev.Status.AgeTo = &r, AgeToResolvedAt
		end, _ = time.Parse(time.RFC3339Nano, resolvedAt)
	}
	if start, err := time.Parse(time.RFC3339Nano, openSince); err == nil && end.After(start) {
		ev.Status.AgeSeconds = int64(end.Sub(start) / time.Second)
	}
	ev.Status.Age = FormatAge(ev.Status.AgeSeconds)

	ev.Configuration = configuration(l, in.Stream, iss.FirstSeen)

	// Run packs: every run that recorded a transition, in ledger order.
	if in.RunPacksVerified {
		facts := map[string]templates.RunFacts{}
		for _, r := range in.Runs {
			facts[r.RunID] = r
		}
		seen := map[string]bool{}
		for _, h := range ev.History {
			if seen[h.RunID] {
				continue
			}
			seen[h.RunID] = true
			rf, ok := facts[h.RunID]
			if !ok {
				return nil, fmt.Errorf("changeevent: run %s recorded a transition but its verified pack was not given", h.RunID)
			}
			e := entryOfRun[h.RunID]
			if e.Observation.ManifestSHA256 != "" && rf.ManifestSHA256 != e.Observation.ManifestSHA256 {
				return nil, fmt.Errorf("%w: run pack %s does not match its ledger entry (manifest SHA-256)", templates.ErrNotVerified, h.RunID)
			}
			ev.Runs = append(ev.Runs, Run{RunID: rf.RunID, LedgerEntry: e.Seq, Verdict: rf.Verdict, ManifestTime: rf.ManifestTime,
				ManifestSHA256: rf.ManifestSHA256, FingerprintSHA256: rf.FingerprintSHA256, TrustWarnings: nonNil(rf.TrustWarnings)})
		}
	}

	ev.ProviderChanges = providerChanges(in.Watch)
	ev.RecommendedAction = RecommendedAction{Rule: iss.Rule, Text: RecommendedActionFor(iss.Rule), Note: RecommendedActionNote}
	if err := Validate(ev); err != nil {
		return nil, err
	}
	return ev, nil
}

func affected(stream, sig, rule string) Affected {
	a := Affected{Stream: stream, Assertions: []Assertion{{ID: sig, Rule: rule}}}
	if p := strings.Split(stream, "/"); len(p) == 4 {
		a.Provider, a.EvidenceType, a.Fixture, a.Recipe = p[0], p[1], p[2], p[3]
	}
	// rule|container|key|childKey|field, with |A or |B for one path of a dual-path run (ADR-0017);
	// the path stays visible in the assertion ID.
	if rule, container, key, childKey, field, _, ok := reconcile.SignatureParts(sig); ok {
		a.Assertions[0] = Assertion{ID: sig, Rule: rule, Container: container, ItemKey: key, ChildKey: childKey, Field: field}
	}
	return a
}

// configuration compares the configuration fingerprint of the stream's last PASS run before the
// issue first appeared with that of the run that first saw it (the same comparison as
// GET /api/v1/drift/issues/detail). Within a stream, ledger order is time order.
func configuration(l *drift.Ledger, stream, firstSeen string) Configuration {
	baseline := ""
	configs := map[string]map[string]string{}
	for _, e := range l.Entries {
		o := e.Observation
		if o.Stream != stream || o.Gap != nil {
			continue
		}
		configs[o.RunID] = o.Config
		if o.RunID == firstSeen {
			break
		}
		if o.Verdict == reconcile.Pass {
			baseline = o.RunID
		}
	}
	c := Configuration{Question: "Did our configuration change?", Answer: ConfigNotCompared,
		FirstSeen: configSide(firstSeen, configs[firstSeen]), Changed: []string{}}
	if baseline != "" {
		b := configSide(baseline, configs[baseline])
		c.Baseline = &b
		if b.Recorded && c.FirstSeen.Recorded {
			c.Changed = nonNil(evidence.AttributableChanges(b.Components, c.FirstSeen.Components))
			c.Answer = ConfigUnchanged
			if len(c.Changed) > 0 {
				c.Answer = ConfigChanged
			}
		}
	}
	c.Detail = configDetail[c.Answer]
	return c
}

func configSide(runID string, components map[string]string) ConfigSide {
	side := ConfigSide{RunID: runID, Components: map[string]string{}}
	if components == nil {
		return side
	}
	side.Recorded = true
	for k, v := range components {
		side.Components[k] = v
	}
	// The same hash as the manifest's configurationFingerprint (evidence.ComputeFingerprint).
	if _, h, err := evidence.CanonicalSHA256(side.Components); err == nil {
		side.SHA256 = h
	}
	return side
}

func providerChanges(w *WatchFacts) ProviderChanges {
	if w == nil {
		return ProviderChanges{State: ChangesNotSupplied, Links: []Link{},
			Detail: "No change watcher directory was given, so linked provider change entries are not shown. This does " +
				"not mean that none exist."}
	}
	byID := map[string]templates.ChangeFacts{}
	for _, c := range w.Changes {
		byID[c.ID] = c
	}
	out := ProviderChanges{State: ChangesVerified, Links: []Link{},
		Detail: "Links recorded by people in the change watcher's verified link log. The linker's name and rationale are " +
			"verbatim; a link is a person's statement and decides nothing."}
	for _, l := range w.Links {
		c := byID[l.ChangeID]
		out.Links = append(out.Links, Link{ChangeID: l.ChangeID, Type: l.Type, Linker: l.Linker, Rationale: l.Rationale, At: l.At,
			FromSuggestion: l.FromSuggestion, Change: Change{ID: c.ID, Source: c.Source, Providers: nonNil(c.Providers), Kind: c.Kind,
				Title: c.Title, Link: c.Link, Published: c.Published, ObservedAt: c.ObservedAt}})
	}
	sort.SliceStable(out.Links, func(i, j int) bool {
		if out.Links[i].At != out.Links[j].At {
			return out.Links[i].At < out.Links[j].At
		}
		return out.Links[i].ChangeID < out.Links[j].ChangeID
	})
	return out
}

func statusName(s drift.Status) string {
	if s == drift.None {
		return "none"
	}
	return string(s)
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return append([]string{}, s...)
}

// FormatAge writes a duration in seconds in words, to the minute ("2 days 3 hours 4 minutes").
func FormatAge(sec int64) string {
	if sec < 60 {
		return "less than a minute"
	}
	d, h, m := sec/86400, sec%86400/3600, sec%3600/60
	var parts []string
	add := func(n int64, unit string) {
		if n == 0 {
			return
		}
		if n != 1 {
			unit += "s"
		}
		parts = append(parts, fmt.Sprintf("%d %s", n, unit))
	}
	add(d, "day")
	add(h, "hour")
	add(m, "minute")
	return strings.Join(parts, " ")
}
