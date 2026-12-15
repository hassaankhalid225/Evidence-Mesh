// Package api is the read-only EvidenceMesh HTTP API over one run store (FR-API-01, first slice).
//
// The contract is the hand-written OpenAPI 3.1 document openapi.yaml in this directory (also
// served at GET /api/v1/openapi.yaml). A contract test checks that every path and method in it
// is routed and every route is in it, and that real responses match its schemas.
//
// # Security posture
//
// There is NO authentication yet. The server is meant to listen on loopback (DefaultAddr is
// 127.0.0.1:8080) or to sit behind a reverse proxy that authenticates every request. It has no
// write endpoints and sends no CORS headers. With Options.AllowedHosts set (emserver sets it for
// loopback listeners), requests whose Host header is not listed get 403, which blocks DNS
// rebinding from a web page in the operator's browser. Every response carries
// Content-Security-Policy, X-Content-Type-Options: nosniff, X-Frame-Options: DENY,
// Referrer-Policy: no-referrer and Cache-Control: no-store. A run ID from the URL is matched
// against ^run_[0-9a-f]{32}$ before it is joined into a file path; non-canonical paths ("..",
// "//") are refused, never redirected. Errors are RFC 9457 problem+json and never include the
// store's absolute path.
//
// # Verified data only
//
// Every ledger-backed response is computed from a ledger that verified completely (see
// loadSnapshot for the content-addressed cache). A ledger that does not verify gives 503 and no
// data. A run pack is verified on every request to GET /api/v1/runs/{runId}; a pack that fails is
// reported as data (verification.ok = false), not as a server error. The verifier's trust inputs
// are, in order: material supplied by the operator at start (Options.TrustedKeysPEM, TSARootsPEM,
// KeyHistory), else the store's keys/ directory, else the copies shipped inside the pack. Only the
// first is independent of the store; responses say which was used.
package api
