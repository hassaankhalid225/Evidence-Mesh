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

### Fixed
- Fixture loader: malformed second YAML document accepted; date-like text rewritten as a
  timestamp; lifecycle edits could set server-assigned fields.
- Page-boundary analysis now uses the provider-applied page size.
- Kind-scoped known limitations now match the child kind for child findings.
