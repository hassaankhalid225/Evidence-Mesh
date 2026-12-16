package api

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
	ResultHash        string         `json:"resultHash"`
	FingerprintSHA256 string         `json:"configurationFingerprint"`
	TSA               string         `json:"tsa"`
	Wording           string         `json:"wording"`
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
