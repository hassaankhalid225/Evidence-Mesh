# Changelog

All notable changes are documented here. Format: [Keep a Changelog](https://keepachangelog.com/en/1.1.0/);
versioning: [SemVer](https://semver.org/).

## [Unreleased]
### Added
- Project brief, Phase 0 research, product concept and PRD, ADR-0000…0005, GATE log.
- Fixture Definition Language v1 and three simulated fixture sets (mail, chat, files).
- Simulated provider with switchable behaviour regressions.
- Reconciliation rule set `rs-1.0.0` (20 rules); rule table in RULES.md generated from code.
- Seeded defect suite (21 item defects, transport defects, controls).
- Signed evidence packs: pre-registered plan, DSSE/Ed25519 signatures, RFC 3161 time-stamps,
  RFC 6962 Merkle commitments, offline verifier with independent result recomputation.
- `emctl` and `emverify` CLIs; offline demo script used by CI.
- Public methodology and verification procedure.
- Configuration fingerprint in every manifest (verifier V16); drift events name our own
  configuration changes.
- Request telemetry: start time, duration, allow-listed response headers.
- Period Validation Evidence Pack: `emctl demo --store`, `emctl bundle`, `emverify` checks P01–P09
  (completeness: no run in the period can be left out) and P10 (`--previous`, continuity between
  packs). Persisted development TSA for run stores.
- Microsoft 365 mail connector (Graph v1.0), tested against a contract fake.

### Fixed
- Fixture loader: malformed second YAML document accepted; date-like text rewritten as a
  timestamp; lifecycle edits could set server-assigned fields.
- Page-boundary analysis now uses the provider-applied page size.
- Kind-scoped known limitations now match the child kind for child findings.
- Simulator and collectors no longer loop forever on a repeated pagination cursor; a zero-value
  simulator profile pages normally.
- `emctl fixtures validate` uses the catalogue of the provider each fixture names.
