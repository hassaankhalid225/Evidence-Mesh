// Package model defines EvidenceMesh's provider-neutral canonical evidence model.
//
// Every provider maps what it seeds and what it collects onto these types, so the reconciliation
// engine never needs to know which provider produced the data. Field values are stored in a single
// canonical textual form (see FieldType) so that comparison, hashing and signing are deterministic.
package model

import (
	"fmt"
	"sort"
	"time"
)

// FieldType is the declared type of a canonical field. Values are always strings in canonical form:
//
//	String     – UTF-8 text as-is
//	Int        – base-10 integer, no leading zeros, optional leading '-'
//	Bool       – "true" or "false"
//	Time       – RFC 3339 in UTC with 'Z' and only as many fractional digits as the value has
//	StringList – RFC 8785 canonical JSON array of strings, e.g. ["a@x.test","b@x.test"]
type FieldType string

const (
	String     FieldType = "string"
	Int        FieldType = "int"
	Bool       FieldType = "bool"
	Time       FieldType = "time"
	StringList FieldType = "stringList"
)

// ExpectMode says how a collected field is compared to ground truth (docs/architecture/FIXTURE_LANGUAGE.md §3).
type ExpectMode string

const (
	Exact      ExpectMode = "exact"
	Normalized ExpectMode = "normalized"
	Captured   ExpectMode = "captured"
	Tolerance  ExpectMode = "tolerance"
	Presence   ExpectMode = "presence"
	Ignore     ExpectMode = "ignore"
)

// FieldSpec declares one canonical field of a kind.
type FieldSpec struct {
	Name       string     `json:"name"`
	Type       FieldType  `json:"type"`
	Mode       ExpectMode `json:"mode"`
	Normalizer string     `json:"normalizer,omitempty"` // for Normalized: name from the normaliser registry
	// ToleranceSeconds is the allowed absolute difference for Tolerance-mode time fields.
	ToleranceSeconds int64 `json:"toleranceSeconds,omitempty"`
	// PrecisionMillis is the minimum precision the collection must preserve (1000 = seconds).
	PrecisionMillis int64 `json:"precisionMillis,omitempty"`
	// Marker marks the field that carries the EvidenceMesh marker used for matching.
	Marker bool `json:"marker,omitempty"`
	// Settable is true when a fixture may set the value (false for purely server-assigned fields).
	Settable bool `json:"settable"`
}

// Observability declares which lifecycle facts a provider exposes for a kind through the
// collection method. Reconciliation only asserts what is declared observable; if a provider stops
// exposing something it used to, that is drift (MEAN-002 / MEAN-003).
type Observability struct {
	EditFlag       bool `json:"editFlag"`       // collection shows that an item was edited
	EditHistory    bool `json:"editHistory"`    // collection includes prior content versions
	DeletedVisible bool `json:"deletedVisible"` // deleted items are returned with a deleted marker (else: absent)
}

// KindSpec is the catalogue entry for one evidence kind of one provider.
type KindSpec struct {
	Kind          string        `json:"kind"`
	Fields        []FieldSpec   `json:"fields"`
	ChildKinds    []string      `json:"childKinds,omitempty"`
	Lifecycle     []string      `json:"lifecycle,omitempty"` // allowed lifecycle ops
	Observability Observability `json:"observability"`
	// Ordered is true when the collection method guarantees an order the engine should assert.
	Ordered bool `json:"ordered,omitempty"`
	// ListOrder is the order in which the collection method returns items of this kind, used by
	// page-boundary analysis (COMP-005). Empty means ListOrderCreation.
	ListOrder ListOrder `json:"listOrder,omitempty"`
	// SizeThresholds are content sizes at which the provider documents a change of behaviour for
	// this kind (for example the largest attachment a single request may carry). The fixture
	// "sizes" generator creates items just below, at and above them. Only kinds with content
	// (a sha256 field) declare them, and each one cites its source.
	SizeThresholds []SizeThreshold `json:"sizeThresholds,omitempty"`
}

// SizeThreshold is one documented content-size boundary of a kind, in bytes of content.
type SizeThreshold struct {
	// Name identifies the threshold within the kind, e.g. "single-request-upload".
	Name string `json:"name"`
	// Bytes is the first content size on the far side of the boundary.
	Bytes int `json:"bytes"`
	// Source is the documentation the threshold is taken from.
	Source string `json:"source"`
	// Note quotes or explains the source, including anything UNVERIFIED about the number.
	Note string `json:"note,omitempty"`
}

// SizeThreshold returns the threshold called name.
func (k KindSpec) SizeThreshold(name string) (SizeThreshold, bool) {
	for _, t := range k.SizeThresholds {
		if t.Name == name {
			return t, true
		}
	}
	return SizeThreshold{}, false
}

// CapBehaviour is what a provider documents for the items beyond a count cap.
type CapBehaviour string

const (
	// CapPage: at most N items per page; the remaining items follow on later pages behind a
	// continuation (next link, page token, cursor). A correct collection returns every item.
	CapPage CapBehaviour = "page"
	// CapListing: at most N items per listing; the items beyond are not returned. A correct
	// collection returns the first N items and no more.
	CapListing CapBehaviour = "listing"
)

// CountCap is a registry entry of type cap (PRD F-FIX-04, FR-FIX-05): a documented limit on how
// many items of a kind one page or one listing of a container returns. A cap that cuts a listing
// short without signalling it (no continuation, no error, a total that agrees) is a silent cap:
// only a count against ground truth shows it. Each cap has a probe fixture that seeds Items-1,
// Items and Items+1 items into separate containers (the fixture "caps" generator) and a
// deterministic count check (ExpectedCount). Caps are listed in the known-limitations registry
// (internal/limits). A cap is not itself a reconciliation limitation; a listing cap generates one
// (limits.CapLimitation) that covers only the items beyond it, under rule set rs-1.4.0 and later.
type CountCap struct {
	// ID is unique in the registry and starts with the provider name, e.g. "m365-mail-delta-filter".
	ID       string `json:"id"`
	Provider string `json:"provider"`
	// Kind is the item kind the listing returns; ContainerKind the kind of the listed container.
	Kind          string `json:"kind"`
	ContainerKind string `json:"containerKind"`
	// API is the documented request the cap applies to (method and path, with the parameter).
	API string `json:"api"`
	// Items is the documented number.
	Items     int          `json:"items"`
	Behaviour CapBehaviour `json:"behaviour"`
	// Recipe is the collection method of this build that sends the API request ("list",
	// "history"); empty when no collector does yet, so the probe is defined but cannot run.
	Recipe string `json:"recipe,omitempty"`
	// Description quotes or paraphrases the source.
	Description string `json:"description"`
	// Source is the documentation the number comes from; AccessDate is when it was read
	// (YYYY-MM-DD).
	Source     string `json:"source"`
	AccessDate string `json:"accessDate,omitempty"`
	// Unverified says what about the entry is not confirmed by the source (empty: nothing).
	Unverified string `json:"unverified,omitempty"`
	// Probe is the repository path of the fixture set that crosses the cap.
	Probe string `json:"probe"`
	// FirstObserved is when EvidenceMesh first observed the cap in a live test tenant (YYYY-MM-DD),
	// or NotObserved (PRD FR-ENG-05). Since registry lr-1.2.0.
	FirstObserved string `json:"firstObserved,omitempty"`
}

// NotObserved is the first-observed date of a known-limitations registry entry that EvidenceMesh
// has not observed in a live test tenant (PRD FR-ENG-05): the entry rests on the provider's
// documentation only. Every entry is NotObserved until live tenants exist (docs/STATUS.md).
const NotObserved = "not-observed"

// ExpectedCount is how many of n items in one container a collection returns if the provider
// behaves exactly as the cap documents: all n for a page cap, at most Items for a listing cap.
func (c CountCap) ExpectedCount(n int) int {
	if c.Behaviour == CapListing && n > c.Items {
		return c.Items
	}
	return n
}

// ProbePageSize is the page size a probe collection must request: the cap itself for a page cap
// (so that a full page sits exactly at the cap), 0 (the recipe's own) for a listing cap.
func (c CountCap) ProbePageSize() int {
	if c.Behaviour == CapPage {
		return c.Items
	}
	return 0
}

// ListOrder declares the listing order a provider's collection method returns.
type ListOrder string

const (
	// ListOrderCreation: oldest first, in creation order (the default).
	ListOrderCreation ListOrder = "creation"
	// ListOrderCreationDesc: newest first.
	ListOrderCreationDesc ListOrder = "creation-desc"
	// ListOrderUnspecified: the provider does not document a stable order, so positions in the
	// listing say nothing about page boundaries and COMP-005 is not evaluated. Missing items are
	// still reported individually (COMP-001).
	ListOrderUnspecified ListOrder = "unspecified"
)

// Field returns the spec for name.
func (k KindSpec) Field(name string) (FieldSpec, bool) {
	for _, f := range k.Fields {
		if f.Name == name {
			return f, true
		}
	}
	return FieldSpec{}, false
}

// MarkerField returns the name of the marker-bearing field ("" if the kind has none).
func (k KindSpec) MarkerField() string {
	for _, f := range k.Fields {
		if f.Marker {
			return f.Name
		}
	}
	return ""
}

// AllowsOp reports whether the lifecycle operation is supported for the kind.
func (k KindSpec) AllowsOp(op string) bool {
	for _, o := range k.Lifecycle {
		if o == op {
			return true
		}
	}
	return false
}

// Catalogue maps kind name to its spec.
type Catalogue map[string]KindSpec

// Item is one evidence item (message, file, reaction, attachment, version …) in canonical form.
type Item struct {
	Key        string            `json:"key,omitempty"` // fixture key; empty for unmatched collected items
	Kind       string            `json:"kind"`
	Container  string            `json:"container,omitempty"`
	Parent     string            `json:"parent,omitempty"` // key of parent item (replies)
	ProviderID string            `json:"providerId,omitempty"`
	Marker     string            `json:"marker,omitempty"`
	Fields     map[string]string `json:"fields"`
	// Expect holds per-item expectation-mode overrides (field → mode) declared by the fixture.
	Expect  map[string]ExpectMode `json:"expect,omitempty"`
	Deleted bool                  `json:"deleted"`
	Edited  bool                  `json:"edited"`
	// History holds prior field states, oldest first (edit history / versions as observed).
	History  []map[string]string `json:"history,omitempty"`
	Children []Item              `json:"children,omitempty"`
	// RawRef is the content-address (sha256 hex) of the raw provider response that produced the item.
	RawRef string `json:"rawRef,omitempty"`
	// Position is the zero-based position in collection order within its container (-1 if unknown).
	Position int `json:"position"`
}

// SortItems orders items deterministically: by key, then provider ID, then marker.
func SortItems(items []Item) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.Key != b.Key {
			return a.Key < b.Key
		}
		if a.ProviderID != b.ProviderID {
			return a.ProviderID < b.ProviderID
		}
		return a.Marker < b.Marker
	})
	for i := range items {
		SortItems(items[i].Children)
	}
}

// FormatTime renders t in the canonical Time form: UTC, RFC 3339, minimal fractional digits.
func FormatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

// ParseTime parses a canonical or any RFC 3339 timestamp and reports its precision in milliseconds
// (1000 for whole seconds, 1 for milliseconds or finer).
func ParseTime(s string) (time.Time, int64, error) {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, 0, fmt.Errorf("model: bad timestamp %q: %w", s, err)
	}
	prec := int64(1000)
	if t.Nanosecond() != 0 {
		ms := t.Nanosecond() / int(time.Millisecond)
		switch {
		case t.Nanosecond()%int(time.Millisecond) != 0:
			prec = 1 // sub-millisecond
		case ms%100 == 0:
			prec = 100
		case ms%10 == 0:
			prec = 10
		default:
			prec = 1
		}
	}
	return t, prec, nil
}
