// Package provider defines the plugin interfaces every evidence provider implements.
//
// A provider (Microsoft 365, Google Workspace, Slack, or the offline simulator) supplies:
//   - a Catalogue of evidence kinds with field types, expectation modes and observability;
//   - a Seeder that executes a fixture seeding plan in an isolated test tenant through official APIs
//     and returns ground truth (provider IDs and server-assigned values captured at seed time);
//   - a Collector that runs a collection Recipe through official APIs and returns canonical items
//     plus transport telemetry, storing every raw response in the capture store.
//
// The reconciliation engine depends only on this package and internal/model, never on a provider.
package provider

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
)

// Recipe describes one collection method under test.
type Recipe struct {
	Name           string   `json:"name"`
	Provider       string   `json:"provider"`
	EvidenceType   string   `json:"evidenceType"`
	Method         string   `json:"method"`               // provider-specific method, e.g. "list", "delta", "export"
	Containers     []string `json:"containers,omitempty"` // container keys; empty = all containers of the fixture set
	PageSize       int      `json:"pageSize"`
	IncludeDeleted bool     `json:"includeDeleted"`
	IncludeHistory bool     `json:"includeHistory"`
	// DownloadContent makes the collector fetch child content (attachments, versions) and hash it itself.
	DownloadContent bool `json:"downloadContent"`
}

// SeedLogEntry records one seeding call (for the ground-truth manifest).
type SeedLogEntry struct {
	Seq        int    `json:"seq"`
	Action     string `json:"action"`
	Key        string `json:"key,omitempty"`
	ProviderID string `json:"providerId,omitempty"`
	Status     int    `json:"status"`
	CaptureRef string `json:"captureRef,omitempty"`
}

// GroundTruth is what a correct collection must return, established at seed time.
type GroundTruth struct {
	Tenant       string            `json:"tenant"`
	Provider     string            `json:"provider"`
	FixtureSet   fixture.Metadata  `json:"fixtureSet"`
	SourceHash   string            `json:"sourceHash"`
	ExpectedHash string            `json:"expectedHash"`
	SeededAt     string            `json:"seededAt"`
	ContainerIDs map[string]string `json:"containerIds"`
	// ContainerKinds maps container key → kind, from the fixture. Container-level findings (such
	// as COMP-006) use it so a known limitation can be scoped to a container kind.
	ContainerKinds map[string]string `json:"containerKinds,omitempty"`
	// Items are the expected final items with ProviderID and captured fields filled in.
	Items []model.Item      `json:"items"`
	Log   []SeedLogEntry    `json:"log"`
	Cat   model.Catalogue   `json:"catalogue"`
	Meta  map[string]string `json:"meta,omitempty"` // provider/API metadata (API version, endpoints)
}

// RequestRecord is one HTTP exchange made by a collector.
type RequestRecord struct {
	Seq        int    `json:"seq"`
	Method     string `json:"method"`
	Endpoint   string `json:"endpoint"` // path + query, never credentials
	Status     int    `json:"status"`
	Container  string `json:"container,omitempty"`
	Page       int    `json:"page"`
	Items      int    `json:"items"`
	CaptureRef string `json:"captureRef,omitempty"`
	Retry      bool   `json:"retry,omitempty"`
	// StartedAt / DurationMillis record request timing (brief §6.1 item 4). They are evidence
	// metadata only: no rule reads them, so results stay deterministic.
	StartedAt      string `json:"startedAt,omitempty"`
	DurationMillis int64  `json:"durationMillis"`
	// Headers holds allow-listed response headers (SafeResponseHeaders). Request headers are
	// never recorded, so credentials cannot leak into a pack.
	Headers map[string]string `json:"headers,omitempty"`
}

// safeHeaderPrefixes are response headers worth keeping as evidence: content metadata, request
// correlation IDs, API version and deprecation signals, and throttling information.
var safeHeaders = map[string]bool{
	"content-type": true, "content-length": true, "content-encoding": true, "date": true, "etag": true,
	"last-modified": true, "retry-after": true, "deprecation": true, "sunset": true, "warning": true,
	"request-id": true, "client-request-id": true, "x-request-id": true, "x-ms-ags-diagnostic": true,
	"x-slack-req-id": true, "x-sim-api-version": true, "api-version": true,
	// Graph echoes honoured Prefer headers here (e.g. outlook.body-content-type); it carries no secrets.
	"preference-applied": true,
}

var safeHeaderPrefixes = []string{"x-ratelimit-", "ratelimit-", "x-ms-throttle-", "x-ms-resource-unit"}

// SafeResponseHeaders returns the allow-listed response headers, lower-cased, multiple values
// joined with ", ". Anything not on the allow list (cookies, auth challenges, unknown vendor
// headers) is dropped.
func SafeResponseHeaders(h http.Header) map[string]string {
	out := map[string]string{}
	for k, vs := range h {
		lk := strings.ToLower(k)
		ok := safeHeaders[lk]
		for _, p := range safeHeaderPrefixes {
			if strings.HasPrefix(lk, p) {
				ok = true
			}
		}
		if ok {
			out[lk] = strings.Join(vs, ", ")
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// Telemetry summarises transport behaviour during a collection.
type Telemetry struct {
	Requests       []RequestRecord   `json:"requests"`
	Throttled      int               `json:"throttled"`    // 429 responses
	ServerErrors   int               `json:"serverErrors"` // 5xx responses
	Retries        int               `json:"retries"`
	ReportedTotals map[string]int    `json:"reportedTotals,omitempty"` // container key → provider-reported total
	APIMeta        map[string]string `json:"apiMeta,omitempty"`        // e.g. API version header values
}

// Collection is the canonical result of running a recipe.
type Collection struct {
	Recipe    Recipe       `json:"recipe"`
	Items     []model.Item `json:"items"`
	Telemetry Telemetry    `json:"telemetry"`
	// PageSize actually used (providers may cap the requested size).
	PageSize int `json:"pageSize"`
	// SeedReadBack is the seed verification done before this collection (PRD FR-SEED-02): every
	// seeded item read back by the provider ID recorded at seed time. Absent when the provider
	// has no SeedVerifier. The campaign fills it in, never the collector under test.
	SeedReadBack *SeedReadBack `json:"seedReadBack,omitempty"`
	// StabilityReadBack is the stability re-read done after this collection (PRD FR-SEED-05):
	// every seeded item the collection missed (a COMP-001 finding) read back again by its
	// recorded provider ID, so an item the tenant lost is not confirmed as provider drift.
	// Absent when the provider has no SeedVerifier or the collection missed nothing. The campaign
	// fills it in, never the collector under test.
	StabilityReadBack *SeedReadBack `json:"stabilityReadBack,omitempty"`
	// PathB is the collection made through the plan's second official path (plan.pathB) in a
	// dual-path run (rule set rs-1.5.0, ADR-0017): the same container scope collected by another
	// method. Same shape, but never with a seed read-back, a stability re-read or a further PathB:
	// those check the tenant, not a path, and are recorded once on the top-level collection.
	// Absent in single-path runs. The campaign fills it in, never the collector under test.
	PathB *Collection `json:"pathB,omitempty"`
}

// CheckPathPair reports why the recipes a (path A, the plan's recipe) and b (path B, plan.pathB)
// cannot be compared as two official paths to the same evidence in one dual-path run (ADR-0017),
// or nil: both must name the same provider and evidence type, collect the same containers (the
// same scope) with the same includeDeleted setting, and differ in method and name.
func CheckPathPair(a, b Recipe) error {
	var why []string
	if a.Provider != b.Provider {
		why = append(why, fmt.Sprintf("provider %q vs %q", a.Provider, b.Provider))
	}
	if a.EvidenceType != b.EvidenceType {
		why = append(why, fmt.Sprintf("evidence type %q vs %q", a.EvidenceType, b.EvidenceType))
	}
	if !sameSet(a.Containers, b.Containers) {
		why = append(why, fmt.Sprintf("containers %v vs %v", a.Containers, b.Containers))
	}
	if a.IncludeDeleted != b.IncludeDeleted {
		why = append(why, fmt.Sprintf("includeDeleted %v vs %v", a.IncludeDeleted, b.IncludeDeleted))
	}
	if a.Method == b.Method {
		why = append(why, fmt.Sprintf("both use method %q (a second path must be another method)", a.Method))
	}
	if a.Name == b.Name {
		why = append(why, fmt.Sprintf("both are named %q", a.Name))
	}
	if len(why) > 0 {
		return fmt.Errorf("provider: recipes %q and %q are not two comparable paths: %s", a.Name, b.Name, strings.Join(why, "; "))
	}
	return nil
}

// sameSet reports whether a and b hold the same strings, ignoring order and repeats.
func sameSet(a, b []string) bool {
	in := func(xs []string) map[string]bool {
		m := make(map[string]bool, len(xs))
		for _, x := range xs {
			m[x] = true
		}
		return m
	}
	ma, mb := in(a), in(b)
	if len(ma) != len(mb) {
		return false
	}
	for x := range ma {
		if !mb[x] {
			return false
		}
	}
	return true
}

// SeedVerificationReadBack is the seed verification method a plan pre-registers: every seeded
// item read back by the provider ID recorded at seed time (SeedVerifier).
const SeedVerificationReadBack = "read-back-by-provider-id"

// StabilityReReadByID is the stability re-read method a plan pre-registers (PRD FR-SEED-05):
// after collection, every seeded item the collection missed (COMP-001) is read back again by the
// provider ID recorded at seed time (SeedVerifier).
const StabilityReReadByID = "re-read-missed-by-provider-id"

// SeedSettle is a provider-specific settle window for seed verification (PRD FR-SEED-02): how
// long, from the start of the read-back, items that cannot yet be read back as planted are
// polled again before they count as not proven, so eventual consistency is not mistaken for a
// lost item. A plan pre-registers it (plan.seedSettle), so it cannot be changed after the fact.
// Durations are whole milliseconds (canonical JSON has no floats).
type SeedSettle struct {
	// WindowMillis is the settle window. Re-read rounds start no later than the read-back start
	// plus this window.
	WindowMillis int64 `json:"windowMillis"`
	// FirstBackoffMillis is the wait before the second round; each further wait doubles, capped
	// at MaxBackoffMillis and at the time left in the window.
	FirstBackoffMillis int64 `json:"firstBackoffMillis"`
	MaxBackoffMillis   int64 `json:"maxBackoffMillis"`
	// Source names the documentation the window comes from. A real provider's window is set only
	// from its official documentation (URL and access date); none is configured without one.
	Source string `json:"source"`
}

// Validate checks the settle parameters are usable.
func (s SeedSettle) Validate() error {
	if s.WindowMillis <= 0 || s.FirstBackoffMillis <= 0 || s.MaxBackoffMillis < s.FirstBackoffMillis || s.Source == "" {
		return fmt.Errorf("provider: invalid seed settle window %+v", s)
	}
	return nil
}

// SeedSettleRecord records how a seed read-back followed its settle window. The rounds' timing is
// self-asserted wall-clock time, like collectionStarted; it is evidence metadata that
// reconcile.CheckSeed checks for consistency with the pre-registered window.
type SeedSettleRecord struct {
	// Window is the settle window followed; it must equal the plan's seedSettle.
	Window SeedSettle `json:"window"`
	// StartedAt is when the first read round started, RFC 3339 UTC with nanoseconds.
	StartedAt string `json:"startedAt"`
	// Deadline is StartedAt plus the window: no re-read round starts after it.
	Deadline string `json:"deadline"`
	// Rounds is the number of read rounds made (1: every item read back as planted at once, or
	// the window had no time left).
	Rounds int `json:"rounds"`
}

// Identity fields a seed read-back can report (SeedReadBack.Compared).
const (
	SeedFieldKind      = "kind"      // the item's evidence kind
	SeedFieldContainer = "container" // the provider ID of the container the item is in
	SeedFieldParent    = "parent"    // the provider ID of the item's parent (replies)
	SeedFieldDeleted   = "deleted"   // whether the item is (soft-)deleted
)

// SeedReadBack records reading every seeded item back by the provider ID recorded at seed time,
// through a read path that is not the collector under test (PRD FR-SEED-02). It holds
// observations only; reconcile.CheckSeed turns them into a deterministic SeedCheck.
type SeedReadBack struct {
	// Method names the read path, e.g. "GET /api/items/{id}".
	Method string `json:"method"`
	// Compared lists the identity fields (SeedField*) this read path exposes, sorted. Only these
	// are compared with ground truth; the item's content is left to reconciliation.
	Compared []string `json:"compared"`
	// Items holds one read per ground-truth item, sorted by key then provider ID.
	Items []SeedRead `json:"items"`
	// Settle records the settle window the read-back followed (PRD FR-SEED-02); absent when the
	// plan pre-registered none.
	Settle *SeedSettleRecord `json:"settle,omitempty"`
}

// SeedRead is the read-back of one seeded item.
type SeedRead struct {
	Key        string `json:"key"`
	ProviderID string `json:"providerId"`
	// Status is the HTTP status of the last attempt (0 when no request was made, for example
	// because no provider ID was recorded at seed time).
	Status int  `json:"status"`
	Found  bool `json:"found"`
	// Observed identity fields (meaningful only when Found).
	Kind        string `json:"kind,omitempty"`
	ContainerID string `json:"containerId,omitempty"`
	ParentID    string `json:"parentId,omitempty"`
	Deleted     bool   `json:"deleted"`
	// CaptureRef is the capture digest of the raw response of the last attempt.
	CaptureRef string `json:"captureRef,omitempty"`
	// Round is the settle round (1-based) of this read when it is not the first (omitted: 1),
	// and ReadAt is when that round started (RFC 3339 UTC with nanoseconds; set from round 2 on).
	// A read in a later round counts only if its round started by the settle deadline.
	Round  int    `json:"round,omitempty"`
	ReadAt string `json:"readAt,omitempty"`
	// EarlierCaptureRefs are the capture digests of this item's reads in earlier settle rounds,
	// unique, in round order, so every raw response of the read-back ships in the pack.
	EarlierCaptureRefs []string `json:"earlierCaptureRefs,omitempty"`
}

// Seeder creates fixtures in a test tenant.
type Seeder interface {
	Seed(ctx context.Context, exp *fixture.Expanded, store capture.Store) (*GroundTruth, error)
}

// Collector runs a recipe against a tenant.
type Collector interface {
	Collect(ctx context.Context, gt *GroundTruth, r Recipe, store capture.Store) (*Collection, error)
}

// SeedVerifier reads every seeded item of a ground truth back by its recorded provider ID, so a
// run can prove its ground truth still exists as planted before it is scored (PRD FR-SEED-02).
// A missing item is reported in the read-back (Found=false), not as an error; an error means the
// verification itself could not be carried out.
type SeedVerifier interface {
	VerifySeed(ctx context.Context, gt *GroundTruth, store capture.Store) (*SeedReadBack, error)
}

// SeedSettler is implemented by a SeedVerifier whose provider documents a settle window for its
// read path. SeedSettleWindow returns nil when no window is documented; then none is used.
type SeedSettler interface {
	SeedSettleWindow() *SeedSettle
}

// Provider bundles the parts of one provider integration.
type Provider interface {
	Name() string
	Catalogue() model.Catalogue
	Seeder
	Collector
}

// TransportWrapper lets callers (fault injection, recording) wrap the provider's HTTP transport.
type TransportWrapper func(http.RoundTripper) http.RoundTripper

// ContainerKinds returns container key → kind for an expanded fixture set.
func ContainerKinds(exp *fixture.Expanded) map[string]string {
	out := make(map[string]string, len(exp.Containers))
	for _, c := range exp.Containers {
		out[c.Key] = c.Kind
	}
	return out
}
