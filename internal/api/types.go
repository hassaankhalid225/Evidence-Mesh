package api

import "github.com/hassaankhalid225/evidence-mesh/internal/model"

// Response bodies. Field order here is the field order on the wire; keep it in step with
// openapi.yaml (the contract test checks both directions).

// HealthResponse is GET /api/v1/health. It does not read the store.
type HealthResponse struct {
	Status  string `json:"status"`
	Version string `json:"version"`
	API     string `json:"api"`
}

// MeResponse is GET /api/v1/me: who the caller is. Method "none" means the server has no
// authentication configured (loopback, or behind an authenticating proxy).
type MeResponse struct {
	Method    string `json:"method"`
	Subject   string `json:"subject,omitempty"`
	Email     string `json:"email,omitempty"`
	Name      string `json:"name,omitempty"`
	TokenName string `json:"tokenName,omitempty"`
	ExpiresAt string `json:"expiresAt,omitempty"`
	// Role is a signed-in person's role from the roles file (ADR-0013); empty when the server has
	// no roles file or the file does not name the person.
	Role string `json:"role,omitempty"`
	// Scopes are an API token's scopes (ADR-0013).
	Scopes []string `json:"scopes,omitempty"`
	// CSRFToken is a signed-in person's CSRF token (ADR-0023 §1): the web app sends it in
	// X-CSRF-Token on every write. Only for method "session"; it is not a credential by itself
	// (the session cookie is), and it is never recorded in the audit log.
	CSRFToken string `json:"csrfToken,omitempty"`
	// Permissions are what the caller may do, in canonical order; empty means nothing but /me.
	// With no authentication configured, ["read"].
	Permissions []string `json:"permissions"`
	// GrantName is the name of the External Auditor grant whose token the caller presented
	// (method "grant").
	GrantName string `json:"grantName,omitempty"`
	// Grants are the caller's active External Auditor grants (ADR-0013 §4): for a grant token its
	// grant; for a signed-in External Auditor every active grant naming them (possibly none).
	// Absent for every other caller.
	Grants *[]MeGrant `json:"grants,omitempty"`
	// Organisation is the organisation the caller's credential belongs to, on a server with
	// several organisations (ADR-0018). Absent on a single-store server.
	Organisation *MeOrganisation `json:"organisation,omitempty"`
	// Organisations are, for a signed-in person on a server with several organisations, the
	// organisations whose roles files name them (configuration order, the current one included):
	// the ones they may switch to by signing in with /auth/login?org=<id>. Absent otherwise.
	Organisations *[]MeOrganisation `json:"organisations,omitempty"`
}

// MeOrganisation is one organisation: its ID (used in /auth/login?org=) and display name.
type MeOrganisation struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// MeGrant is one active External Auditor grant of the caller: the runs it may read (detail,
// report, PDF and evidence pack) and when the grant expires.
type MeGrant struct {
	Name string   `json:"name"`
	Runs []string `json:"runs"`
	// AuditLog: the grant also opens the organisation's audit log (ADR-0021).
	AuditLog  bool   `json:"auditLog,omitempty"`
	ExpiresAt string `json:"expiresAt"`
}

// LedgerPolicy is the drift policy recorded in the ledger.
type LedgerPolicy struct {
	Confirmations int `json:"confirmations"`
	FlakyWindow   int `json:"flakyWindow"`
	FlakyFlips    int `json:"flakyFlips"`
}

// LedgerState identifies the verified ledger a response was computed from.
type LedgerState struct {
	// Verified is always true in a 200 response: an unverified ledger gives 503 instead.
	Verified bool         `json:"verified"`
	Entries  int          `json:"entries"`
	HeadHash string       `json:"headHash"` // hash of the last entry; "" for an empty ledger
	SHA256   string       `json:"sha256"`   // SHA-256 of the ledger file bytes
	Policy   LedgerPolicy `json:"policy"`
}

// LastRun is the latest run of a stream.
type LastRun struct {
	RunID   string `json:"runId"`
	At      string `json:"at"`
	Verdict string `json:"verdict"`
}

// StreamSummary is one test stream.
type StreamSummary struct {
	Stream       string   `json:"stream"`
	Runs         int      `json:"runs"`
	Pass         int      `json:"pass"`
	Warn         int      `json:"warn"`
	Fail         int      `json:"fail"`
	Inconclusive int      `json:"inconclusive"`
	FirstRunAt   *string  `json:"firstRunAt"` // null when the stream has no run
	LastRun      *LastRun `json:"lastRun"`    // null when the stream has no run
	LastPass     *LastRun `json:"lastPass"`   // the latest PASS run; null when the stream never passed
	OpenIssues   int      `json:"openIssues"`
	GapSlots     int      `json:"gapSlots"` // scheduled slots recorded as having no run
}

// StreamsResponse is GET /api/v1/streams.
type StreamsResponse struct {
	Ledger  LedgerState     `json:"ledger"`
	Streams []StreamSummary `json:"streams"`
}

// RunSummary is one run as recorded in the ledger.
type RunSummary struct {
	RunID           string `json:"runId"`
	Seq             int    `json:"seq"`
	Stream          string `json:"stream"`
	At              string `json:"at"`
	Verdict         string `json:"verdict"`
	ManifestSHA256  string `json:"manifestSha256"`
	DriftSignatures int    `json:"driftSignatures"`
	DriftEvents     int    `json:"driftEvents"`
}

// RunsResponse is GET /api/v1/runs.
type RunsResponse struct {
	Ledger     LedgerState  `json:"ledger"`
	Runs       []RunSummary `json:"runs"`
	NextCursor *string      `json:"nextCursor"`
}

// FixtureSummary names the fixture set of a run.
type FixtureSummary struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// CountsSummary is the manifest's run counts.
type CountsSummary struct {
	ExpectedItems  int `json:"expectedItems"`
	CollectedItems int `json:"collectedItems"`
	MatchedItems   int `json:"matchedItems"`
	Requests       int `json:"requests"`
	Captures       int `json:"captures"`
}

// RuleCount is the number of findings of one rule.
type RuleCount struct {
	Rule  string `json:"rule"`
	Count int    `json:"count"`
}

// ManifestSummary is the part of a signed manifest the API shows.
type ManifestSummary struct {
	Schema            string         `json:"schema"`
	RunID             string         `json:"runId"`
	Provider          string         `json:"provider"`
	EvidenceType      string         `json:"evidenceType"`
	Tenant            string         `json:"tenant"`
	Fixture           FixtureSummary `json:"fixture"`
	Recipe            string         `json:"recipe"`
	RuleSet           string         `json:"ruleSet"`
	EngineVersion     string         `json:"engineVersion"`
	CollectorVersion  string         `json:"collectorVersion"`
	CollectionStarted string         `json:"collectionStarted"`
	CollectionEnded   string         `json:"collectionEnded"`
	Counts            CountsSummary  `json:"counts"`
	Verdict           string         `json:"verdict"`
	Findings          int            `json:"findings"`
	FindingsByRule    []RuleCount    `json:"findingsByRule"`
	SeedCheck         *SeedSummary   `json:"seedCheck"`
	// CriteriaAssessment is the manifest's assessment of compliance with the plan's
	// per-assertion acceptance criteria (PRD FR-EVD-03, check V20); nil when none were
	// pre-registered.
	CriteriaAssessment *CriteriaSummary `json:"criteriaAssessment"`
	// DualPath is the per-path and cross-path outcome of a dual-path run (ADR-0017, rule sets
	// from rs-1.5.0; PRD FR-REC-05); nil for a single-path run.
	DualPath          *DualPathSummary `json:"dualPath"`
	ResultHash        string           `json:"resultHash"`
	FingerprintSHA256 string           `json:"configurationFingerprint"`
	// FingerprintComponents are the fingerprint's components with their hashes and, where this
	// server can show it, the value each one hashes (see FingerprintComponent).
	FingerprintComponents []FingerprintComponent `json:"configurationComponents"`
	// Build is the sealing program's build (configuration.build, PRD FR-EVD-04); nil when the
	// pack records none.
	Build *BuildSummary `json:"build"`
	TSA   string        `json:"tsa"`
	// TSAIdentity is the TSA as observed in plan.tsr (configuration.tsaIdentity, PRD
	// FR-EVD-04); nil when the pack records none.
	TSAIdentity *TSAIdentity `json:"tsaIdentity"`
	Wording     string       `json:"wording"`
}

// DualPathSummary is the outcome of a dual-path run (reconcile.Result.Paths and CrossPath): each
// path reconciled against the same ground truth, and the two paths compared with each other.
type DualPathSummary struct {
	Paths     []PathSummary    `json:"paths"`
	CrossPath CrossPathSummary `json:"crossPath"`
}

// PathSummary is one path's reconciliation against the ground truth (reconcile.PathResult).
type PathSummary struct {
	Path           string      `json:"path"`
	Recipe         string      `json:"recipe"`
	Method         string      `json:"method"`
	Verdict        string      `json:"verdict"`
	ExpectedItems  int         `json:"expectedItems"`
	CollectedItems int         `json:"collectedItems"`
	MatchedItems   int         `json:"matchedItems"`
	Findings       int         `json:"findings"`
	FindingsByRule []RuleCount `json:"findingsByRule"`
	// Signatures are the drift signatures of the path's findings outside documented known
	// limitations, sorted and unique.
	Signatures []string `json:"signatures"`
}

// CrossPathSummary is the comparison of the two paths with each other (reconcile.CrossPathSummary).
type CrossPathSummary struct {
	ItemsCompared    int    `json:"itemsCompared"`
	InBoth           int    `json:"inBoth"`
	OnlyA            int    `json:"onlyA"`
	OnlyB            int    `json:"onlyB"`
	ChildrenCompared int    `json:"childrenCompared"`
	ValuesCompared   int    `json:"valuesCompared"`
	Disagreements    int    `json:"disagreements"`
	Verdict          string `json:"verdict"`
	// Signatures are the drift signatures of the cross-path findings (XPATH-*) outside documented
	// known limitations, sorted and unique.
	Signatures []string `json:"signatures"`
}

// BuildSummary is a manifest's build record (evidence.BuildRecord).
type BuildSummary struct {
	Path             string            `json:"path"`
	Module           string            `json:"module"`
	Version          string            `json:"version"`
	GoVersion        string            `json:"goVersion"`
	Settings         []BuildSetting    `json:"settings"`
	ExecutableSHA256 string            `json:"executableSha256"`
	ExecutableNote   string            `json:"executableNote"`
	Dependencies     []BuildDependency `json:"dependencies"`
}

// BuildSetting is one allow-listed Go build setting.
type BuildSetting struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// BuildDependency is one module linked into the binary; Replace is path@version of its
// replacement, nil when not replaced.
type BuildDependency struct {
	Path    string  `json:"path"`
	Version string  `json:"version"`
	Replace *string `json:"replace"`
}

// TSAIdentity is the time-stamp authority's signing certificate as observed in plan.tsr
// (evidence.TSAIdentity).
type TSAIdentity struct {
	Name       string `json:"name"`
	Subject    string `json:"subject"`
	Issuer     string `json:"issuer"`
	Serial     string `json:"serial"`
	CertSHA256 string `json:"certSha256"`
	Policy     string `json:"policy"`
}

// CriteriaSummary is a run's criteria assessment (evidence.CriteriaAssessment): the outcome,
// the counts and the IDs of the criteria not met.
type CriteriaSummary struct {
	Version     string   `json:"version"`
	Outcome     string   `json:"outcome"`
	Criteria    int      `json:"criteria"`
	Met         int      `json:"met"`
	NotMet      int      `json:"notMet"`
	NotAssessed int      `json:"notAssessed"`
	NotMetIDs   []string `json:"notMetIds"`
}

// SeedSummary is the run's seed verification outcome (reconcile.SeedCheck): how many seeded
// items were read back as planted and the keys of those that were not.
type SeedSummary struct {
	Method     string   `json:"method"`
	Items      int      `json:"items"`
	Verified   int      `json:"verified"`
	Complete   bool     `json:"complete"`
	Missing    []string `json:"missing"`
	Mismatched []string `json:"mismatched"`
}

// Check is one verifier check (evidence.Check).
type Check struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	OK      bool   `json:"ok"`
	Warning bool   `json:"warning"`
	Detail  string `json:"detail"`
}

// Verification is the offline verifier's result for the run pack, computed on this request.
type Verification struct {
	OK                bool    `json:"ok"`
	PlanTime          *string `json:"planTime"`
	ManifestTime      *string `json:"manifestTime"`
	RecomputedVerdict *string `json:"recomputedVerdict"`
	Checks            []Check `json:"checks"`
}

// PackState relates the pack on disk to the ledger entry that records it.
type PackState struct {
	Present        bool   `json:"present"`
	ManifestSHA256 string `json:"manifestSha256"` // SHA-256 of manifest.json on disk; "" when absent
	MatchesLedger  bool   `json:"matchesLedger"`  // equals the manifestSha256 the ledger recorded
}

// TrustSources says where the verifier's trust inputs came from: "operator" (supplied to the
// server at start, independent of the store), "store" (the store's keys/ directory) or "pack"
// (nothing supplied; the verifier fell back to the copy shipped in the pack and warns).
type TrustSources struct {
	PublisherKey string `json:"publisherKey"`
	TSARoot      string `json:"tsaRoot"`
	KeyHistory   string `json:"keyHistory"`
}

// RunDetail is GET /api/v1/runs/{runId}.
type RunDetail struct {
	Ledger       LedgerState      `json:"ledger"`
	Run          RunSummary       `json:"run"`
	Pack         PackState        `json:"pack"`
	Manifest     *ManifestSummary `json:"manifest"`
	Verification Verification     `json:"verification"`
	Trust        TrustSources     `json:"trust"`
	// Drift is what this run's own ledger entry recorded about drift: every finding signature it
	// observed and every transition it made, by signature (sorted). Nothing from other runs.
	Drift []RunDrift `json:"drift"`
	// Plan is the run's test plan as pre-registered before seeding (ADR-0026); null for a pack
	// sealed under a rule set without plan-before-seed that records no plan version.
	Plan *RunPlan `json:"plan"`
	// PlanChanged is set when this run's plan version differs from that of the stream's previous
	// run in the ledger (ADR-0026): drift states restart there and runs are not compared across it.
	PlanChanged *PlanChange `json:"planChanged"`
}

// RunPlan is a run's pre-registered test plan and the result of check V23 "Plan precedes seed".
type RunPlan struct {
	// Version is the plan version the pack records (pre-registration, else manifest); null when
	// the pack records none.
	Version *PlanVersionRef `json:"version"`
	// PreRegisteredAt is the pre-registration's RFC 3161 time; null when not established.
	PreRegisteredAt *string `json:"preRegisteredAt"`
	// FirstSeedRequestAt is the seed record's first seed request (publisher clock); null when absent.
	FirstSeedRequestAt *string `json:"firstSeedRequestAt"`
	// PlanPrecedesSeed is V23's outcome: pass, fail, or not-checked (no V23 in the report).
	PlanPrecedesSeed PlanCheck `json:"planPrecedesSeed"`
}

// PlanVersionRef identifies a version of a stream's test plan (evidence.PlanVersion).
type PlanVersionRef struct {
	Version          string  `json:"version"`
	Stream           string  `json:"stream"`
	DefinitionSHA256 string  `json:"definitionSha256"`
	SubjectSHA256    string  `json:"subjectSha256"`
	Supersedes       *string `json:"supersedes"`
}

// PlanCheck is the outcome of V23.
type PlanCheck struct {
	Status string `json:"status"` // pass | fail | not-checked
	Detail string `json:"detail"`
}

// PlanChange is a change of a stream's plan version between two runs ("" from or to: that run
// recorded no plan version).
type PlanChange struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// RunDrift is one signature in a run's ledger entry.
type RunDrift struct {
	Signature string `json:"signature"`
	Rule      string `json:"rule"`
	// Seen: the run's findings have this signature (false for an issue the run resolved).
	Seen bool `json:"seen"`
	// Transition is the status change this run's entry recorded; null when it made none.
	Transition *RunTransition `json:"transition"`
}

// RunTransition is one drift status change ("" from: the signature was not tracked before).
type RunTransition struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// DriftEvent is one drift status transition, with the ledger entry that recorded it.
type DriftEvent struct {
	Seq           int      `json:"seq"`
	Stream        string   `json:"stream"`
	Signature     string   `json:"signature"`
	Rule          string   `json:"rule"`
	From          string   `json:"from"`
	To            string   `json:"to"`
	RunID         string   `json:"runId"`
	At            string   `json:"at"`
	ConfigChanged []string `json:"configChanged"`
	// PlanChanged is set when the run that recorded the event ran a different test plan version
	// from the stream's previous conclusive run (ADR-0026): the transition crosses a plan change.
	PlanChanged *PlanChange `json:"planChanged"`
}

// DriftEventsResponse is GET /api/v1/drift/events.
type DriftEventsResponse struct {
	Ledger LedgerState  `json:"ledger"`
	Events []DriftEvent `json:"events"`
	// NextCursor is the cursor of the next page; null on the last page (see paging.go).
	NextCursor *string `json:"nextCursor"`
}

// DriftIssue is the tracked state of one finding signature in one stream.
type DriftIssue struct {
	Stream      string `json:"stream"`
	Signature   string `json:"signature"`
	Rule        string `json:"rule"`
	Status      string `json:"status"`
	FirstSeen   string `json:"firstSeen"`
	LastSeen    string `json:"lastSeen"`
	ConfirmedIn string `json:"confirmedIn"`
	Consecutive int    `json:"consecutive"`
	Window      []bool `json:"window"`
}

// DriftIssuesResponse is GET /api/v1/drift/issues.
type DriftIssuesResponse struct {
	Ledger LedgerState  `json:"ledger"`
	Issues []DriftIssue `json:"issues"`
	// NextCursor is the cursor of the next page; null on the last page (see paging.go).
	NextCursor *string `json:"nextCursor"`
}

// GapEntry is a ledger record of scheduled slots of one stream for which no run happened.
type GapEntry struct {
	Seq        int    `json:"seq"`
	Stream     string `json:"stream"`
	RecordedAt string `json:"recordedAt"`
	From       string `json:"from"`
	To         string `json:"to"`
	Slots      int    `json:"slots"`
	Reason     string `json:"reason"`
	Detail     string `json:"detail"`
}

// GapsResponse is GET /api/v1/gaps.
type GapsResponse struct {
	Ledger LedgerState `json:"ledger"`
	Gaps   []GapEntry  `json:"gaps"`
	// NextCursor is the cursor of the next page; null on the last page (see paging.go).
	NextCursor *string `json:"nextCursor"`
}

// RuleInfo is one rule of this server's reconciliation rule catalogue (reconcile.Rules, the same
// source as the generated table in docs/architecture/RULES.md and `emctl rules`).
type RuleInfo struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	FiresWhen string `json:"firesWhen"`
	Class     string `json:"class"`
	Severity  string `json:"severity"`
	Category  string `json:"category"` // SWGDE / FSR-G-218 error category
	RuleSet   string `json:"ruleSet"`  // the catalogue version this description comes from
}

// IssueFinding is one finding of a run whose signature is the issue's (reconcile.Finding).
// Empty strings stand for fields the finding does not set.
type IssueFinding struct {
	Rule        string   `json:"rule"`
	Class       string   `json:"class"`
	Severity    string   `json:"severity"`
	Category    string   `json:"category"`
	Container   string   `json:"container"`
	Key         string   `json:"key"`
	ChildKey    string   `json:"childKey"`
	Field       string   `json:"field"`
	ProviderID  string   `json:"providerId"`
	Expected    string   `json:"expected"`
	Observed    string   `json:"observed"`
	RawRef      string   `json:"rawRef"`
	Requests    []int    `json:"requests"` // request rows of collection.json (seq), ascending
	Explanation string   `json:"explanation"`
	Annotations []string `json:"annotations"`
	Limitation  string   `json:"limitation"`
}

// IssuePack says whether a run's pack could be used for the issue detail. Only a pack in state
// "verified" contributes findings and item records.
type IssuePack struct {
	State  string `json:"state"` // verified, missing, mismatch, unverified, unreadable
	Detail string `json:"detail"`
}

// IssueRun is one run the issue detail refers to, with the findings of the issue's signature
// read from its verified pack.
type IssueRun struct {
	RunID    string         `json:"runId"`
	Seq      int            `json:"seq"`
	At       string         `json:"at"`
	Verdict  string         `json:"verdict"`
	Pack     IssuePack      `json:"pack"`
	Findings []IssueFinding `json:"findings"`
}

// ItemRequest is the recorded HTTP exchange whose raw capture produced a collected item
// (provider.RequestRecord; only allow-listed response headers are ever recorded).
type ItemRequest struct {
	Seq            int               `json:"seq"`
	Method         string            `json:"method"`
	Endpoint       string            `json:"endpoint"`
	Status         int               `json:"status"`
	Page           int               `json:"page"`
	StartedAt      string            `json:"startedAt"`
	DurationMillis int64             `json:"durationMillis"`
	Headers        map[string]string `json:"headers"`
}

// ItemSnapshot is the canonical record of one item as one run collected it.
type ItemSnapshot struct {
	RunID string `json:"runId"`
	// Record is the collected item in canonical form, exactly as the pack's collection.json holds
	// it; null when the collection returned no item matching the expected one.
	Record *model.Item `json:"record"`
	// Matches is the number of collected items that matched (more than 1 is a duplicate).
	Matches int          `json:"matches"`
	Request *ItemRequest `json:"request"` // null when no recorded request carries the item's capture
}

// AffectedItem is an item named by the issue, with its record before and after the issue appeared.
type AffectedItem struct {
	Key       string `json:"key"` // fixture key; empty for a collected item that matches no fixture item
	Kind      string `json:"kind"`
	Container string `json:"container"`
	Marker    string `json:"marker"`
	// Before is the item in the baseline run (the last PASS run before the issue first appeared);
	// null when there is no baseline, its pack is not verified, or the item has no counterpart there.
	Before *ItemSnapshot `json:"before"`
	// After is the item in the run that first saw the issue; null when that pack is not verified.
	After *ItemSnapshot `json:"after"`
}

// ConfigSide is the configuration fingerprint of one run as the ledger recorded it.
type ConfigSide struct {
	RunID      string            `json:"runId"`
	Recorded   bool              `json:"recorded"`   // false for ledger entries written before fingerprints existed
	SHA256     string            `json:"sha256"`     // SHA-256 of the canonical components; "" when not recorded
	Components map[string]string `json:"components"` // component name → SHA-256; {} when not recorded
}

// IssueConfiguration compares our own configuration between the baseline and the first run that
// saw the issue.
type IssueConfiguration struct {
	Baseline  *ConfigSide `json:"baseline"`
	FirstSeen ConfigSide  `json:"firstSeen"`
	// Compared is true when both sides have a recorded fingerprint; Changed is then the list of
	// components that differ (empty: nothing on our side changed), without the components that
	// cannot change a result (evidence.NotAttributableComponents: the TSA identity).
	Compared bool     `json:"compared"`
	Changed  []string `json:"changed"`
}

// DriftIssueDetail is GET /api/v1/drift/issues/detail.
type DriftIssueDetail struct {
	Ledger      LedgerState `json:"ledger"`
	Issue       DriftIssue  `json:"issue"`
	Rule        *RuleInfo   `json:"rule"`        // null when this server's rule catalogue has no such rule
	FirstSeenAt string      `json:"firstSeenAt"` // time of the run that first saw the signature
	// OpenSince is the time of the run that opened the current episode (the latest transition out
	// of "not tracked" or "resolved"); null while the issue is resolved.
	OpenSince  *string      `json:"openSince"`
	ResolvedAt *string      `json:"resolvedAt"` // time of the resolving run; null unless resolved
	Events     []DriftEvent `json:"events"`     // this issue's transitions, ledger order
	// Baseline is the stream's last PASS run before the issue first appeared; null when none.
	Baseline     *IssueRun          `json:"baseline"`
	FirstSeenRun IssueRun           `json:"firstSeenRun"`
	LastSeenRun  IssueRun           `json:"lastSeenRun"`
	Items        []AffectedItem     `json:"items"`
	ItemsOmitted int                `json:"itemsOmitted"` // items beyond the response's limit
	Config       IssueConfiguration `json:"configuration"`
	// ChangeLinks are the provider change entries a person linked to this issue with
	// `emctl watch link` (FR-WAT-04).
	ChangeLinks IssueChangeLinks `json:"changeLinks"`
}

// Change-link states of an issue detail.
const (
	ChangeLinksNotConfigured = "not-configured" // the server has no change watcher
	ChangeLinksVerified      = "verified"       // links read from a link log that verifies
	ChangeLinksUnverified    = "unverified"     // the link log or change log does not verify: no links shown
)

// IssueChangeLinks are the recorded links between provider change entries and one drift issue.
type IssueChangeLinks struct {
	State  string            `json:"state"`
	Detail string            `json:"detail,omitempty"` // why the links are not shown
	Links  []IssueChangeLink `json:"links"`
}

// IssueChangeLink is one link, in link-log order: who linked which change entry, how and why.
type IssueChangeLink struct {
	Type           string       `json:"type"` // documented, undocumented or candidate
	Linker         string       `json:"linker"`
	Rationale      string       `json:"rationale"`
	At             string       `json:"at"`
	FromSuggestion bool         `json:"fromSuggestion"`
	ChangeID       string       `json:"changeId"`
	Change         *ChangeEntry `json:"change"` // null when the change log has no such entry
}

// RawItem is GET /api/v1/drift/issues/raw: the raw provider JSON of one affected item in one run
// (PRD F-WEB-02, FR-WEB-02). See rawitem.go.
type RawItem struct {
	Ledger    LedgerState `json:"ledger"`
	Stream    string      `json:"stream"`
	Signature string      `json:"signature"`
	Side      string      `json:"side"` // before (baseline run) or after (first run that saw the issue)
	// State says whether raw holds the item and, if not, why (see the raw* constants).
	State  string `json:"state"`
	Detail string `json:"detail"`
	// Run is the run read; null when there is none (no baseline) or none was needed.
	Run        *RawRun `json:"run"`
	Key        string  `json:"key"`        // fixture key of the item; empty when the signature names none
	ProviderID string  `json:"providerId"` // the collected item's provider ID, once known
	Matches    int     `json:"matches"`    // collected items that matched (more than 1 is a duplicate)
	// Request is the metadata row of the recorded request whose response is the capture.
	Request  *RawRequest  `json:"request"`
	Capture  *RawCapture  `json:"capture"`
	Location *RawLocation `json:"location"`
	// Raw is the exact bytes of the item's JSON object in the captured page, as a string; null
	// unless state is "located". It is data to show as text, never markup.
	Raw       *string   `json:"raw"`
	RawBytes  int       `json:"rawBytes"`
	RawSHA256 string    `json:"rawSha256"`
	Limits    RawLimits `json:"limits"`
}

// RawRun is the run a raw item is read from, with the state of its pack on this request.
type RawRun struct {
	RunID   string    `json:"runId"`
	Seq     int       `json:"seq"`
	At      string    `json:"at"`
	Verdict string    `json:"verdict"`
	Pack    IssuePack `json:"pack"`
}

// RawRequest is the metadata row of one recorded request. The page token itself is never
// returned: only the query parameter that carried it and the SHA-256 of its value.
type RawRequest struct {
	Seq    int    `json:"seq"`
	Method string `json:"method"`
	// PathTemplate is the provider allow-list entry the request matches (FR-REC-02); null when
	// this build's allow-list has none for it.
	PathTemplate    *string `json:"pathTemplate"`
	Origin          *string `json:"origin"`
	Status          int     `json:"status"`
	Page            int     `json:"page"`
	PageTokenParam  *string `json:"pageTokenParam"`
	PageTokenSHA256 *string `json:"pageTokenSha256"`
	StartedAt       string  `json:"startedAt"`
	DurationMillis  int64   `json:"durationMillis"`
	Retry           bool    `json:"retry"`
}

// RawCapture names the captured page (content-addressed: its file name is its SHA-256).
type RawCapture struct {
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
}

// RawLocation is where the item sits in the captured page (internal/rawjson).
type RawLocation struct {
	Pointer   string `json:"pointer"`   // RFC 6901 JSON Pointer; "" is the whole page
	MatchedBy string `json:"matchedBy"` // the member that identified the object: id or ts
	Matches   int    `json:"matches"`   // objects in the page with the same ID
}

// RawLimits are the server's size limits for this route.
type RawLimits struct {
	PageBytes int64 `json:"pageBytes"`
	ItemBytes int   `json:"itemBytes"`
}

// KeyHistoryResponse is GET /api/v1/keys/history: the publisher key history this server verifies
// packs with, and the outcome of checking it on this request (PRD F-EVD-10, ADR-0007).
type KeyHistoryResponse struct {
	// State: verified, integrity-only, unverified or not-configured (see keyhistory.go).
	State  string          `json:"state"`
	Detail string          `json:"detail"`
	Source string          `json:"source"` // operator, store or none
	Trust  KeyHistoryTrust `json:"trust"`
	SHA256 string          `json:"sha256"` // of the history file's bytes ("" when none)
	Bytes  int             `json:"bytes"`
	Root   string          `json:"root"`   // key ID of the root (first) key
	Head   string          `json:"head"`   // SHA-256 of the last event's signed payload
	Events int             `json:"events"` // events in the chain
	Keys   []KeyInfo       `json:"keys"`   // in the order they were added
	Log    []KeyLogItem    `json:"log"`    // every event, chain order
}

// KeyHistoryTrust names where the anchors the history was checked against came from.
type KeyHistoryTrust struct {
	PublisherKey string `json:"publisherKey"` // operator, store or pack (pack: no independent root key)
	TSARoot      string `json:"tsaRoot"`
}

// KeyInfo is one key as the history establishes it, as of the history's last event.
type KeyInfo struct {
	KeyID            string  `json:"keyId"`
	PublicKey        string  `json:"publicKey"` // base64 raw Ed25519 public key
	Root             bool    `json:"root"`
	Status           string  `json:"status"` // active, retired or revoked
	AddedAt          string  `json:"addedAt"`
	AddedBy          string  `json:"addedBy"`
	RetiredAt        *string `json:"retiredAt"`
	CompromisedSince *string `json:"compromisedSince"`
}

// KeyLogItem is one signed, time-stamped event of the history.
type KeyLogItem struct {
	Seq              int     `json:"seq"`
	Type             string  `json:"type"` // add, retire or revoke
	KeyID            string  `json:"keyId"`
	Signer           string  `json:"signer"`
	At               string  `json:"at"` // RFC 3161 time of the event's signature
	Reason           string  `json:"reason"`
	CompromisedSince *string `json:"compromisedSince"`
	PayloadSHA256    string  `json:"payloadSha256"`
	// Counted is false for an event whose signer was not valid at its time (it changes nothing).
	Counted bool `json:"counted"`
}
