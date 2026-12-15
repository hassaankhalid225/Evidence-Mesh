# EvidenceMesh — STATUS

_Last updated: 2026-12-15 (session 1)_

## Current phase
**M1–M3 done, M4 well under way.** Done so far:
- the offline engine: fixture language, simulated provider, reconciliation, defect suite;
- signed evidence packs, the offline verifier and the HTML report;
- drift tracking across runs in a tamper-evident ledger, with configuration fingerprints that
  tell "the provider changed" apart from "we changed";
- the **period Validation Evidence Pack**, the deliverable pilots receive: every run of a period
  in one signed package, with proof that no run was left out;
- the first real connector, **Microsoft 365 mail (Graph)**, tested against a contract fake.

Phase 2 architecture docs are done (GATE 2). Next: the scheduler and a run-history store. Live
Microsoft 365 runs are **blocked until the founder creates a test tenant** (see below).

The founder delegated GATE decisions (ADR-0000). GATEs 0, 1 and 2 are logged in
`docs/decisions/GATE-LOG.md`.

## Done
- **Phase 0 research** (`docs/research/`, summary `00-SYNTHESIS.md`). Main finding: sell
  *objective test evidence* for the customer's own validation, never a "validated" verdict
  (FSR-G-218 §8.2.1). SWGDE 18-Q-001 v2.1 §5.1.2.4 asks for cloud tools to be tested "at time of use".
- **Phase 1** concept exploration and PRD (`docs/product/`). Customer-validation kit
  (`docs/validation/`).
- **Repo foundation**: Go module, Makefile, golangci-lint, CI (gofmt, vet, lint, race tests,
  build, offline demo, govulncheck, gitleaks), ADR-0001…0005.
- **M1 Fixture Definition Language** (`docs/architecture/FIXTURE_LANGUAGE.md`,
  `internal/fixture`): strict YAML, markers, lifecycle operations, generators, Unicode/DST corpora.
  3 simulated fixture sets with 279 top-level items.
- **M1 Simulated provider** (`internal/provider/sim`): REST API with switchable regressions
  (`emctl profiles`).
- **M2 Reconciliation** (`internal/reconcile`): 20 deterministic rules (`rs-1.0.0`). The catalogue
  table in `docs/architecture/RULES.md` is generated from code and checked by a test.
- **M2 Seeded defect suite** (`internal/faults`, `emctl defects`).
- **M3 Signed evidence** (`internal/evidence`, `internal/campaign`): pre-registered plan signed
  (DSSE/Ed25519) and RFC 3161 time-stamped before collection. A manifest commits to ground truth,
  collection, raw captures (RFC 6962 Merkle) and results. The offline verifier runs 16 checks and
  **recomputes the result independently**.
- **Verifier hardening.** The architecture review found 3 gaps, and all are fixed with regression
  tests. The worst let someone holding the signing key make a FAIL pack display PASS.
- **M4 drift tracking** (`internal/drift`): suspected → confirmed → resolved, plus flaky. Runs are
  kept in a hash-chained ledger that is replayed on load. Edited, removed, reordered or backfilled
  entries are rejected.
- **HTML validation report** (`internal/report`, `emctl report`). It is produced only from a verified
  pack, with a clause map (FSR Code 24.12.2, FSR-G-218, ISO/IEC 17025, SWGDE) and the
  forbidden-terms lint (PRD FR-EVD-12).
- **Configuration fingerprint** (manifest `configurationFingerprint`, verifier check V16): hashes of
  engine, rule set, collector, normalisers, fixture, recipe, API, tenant settings and environment.
  A drift event says which of our own components changed since the last run, if any.
- **Request telemetry**: every HTTP exchange records start time, duration and allow-listed response
  headers (never Authorization or cookies).
- **Period Validation Evidence Pack** (`internal/bundle`, PRD FR-EVD-05/07): `emctl demo --store`
  keeps every run; `emctl bundle` packs a period (every run, the full ledger, a signed and
  time-stamped index). `emverify` checks P01–P09: the run list, summary and drift history are
  recomputed from the hash-chained ledger, so **a failing run cannot be left out**, and a test that
  stopped running is shown with zero runs. P10 (`--previous`) proves a later pack continues an
  earlier one, so a ledger rebuilt by the key holder is caught.
- **Microsoft 365 mail connector** (`internal/provider/m365`, `docs/providers/m365-mail.md`): only
  documented Graph v1.0 endpoints, each cited (accessed 2026-12-15); 17 behaviours marked
  UNVERIFIED until a live tenant. Token injected and never recorded, https-only, same-origin
  check, nextLink followed verbatim, attachments hashed by us. Defect suite 85/85 detected
  against the fake.
- **Robustness fixes found by new tests**: the simulator and both collectors stop on a repeated
  pagination cursor instead of looping forever; oversize Graph responses are an error, never
  silently truncated; `emctl fixtures validate` uses each fixture's own provider catalogue.
- **CLIs**: `emctl` (bundle, demo [--ledger | --store], defects, drift, fixtures, keygen, profiles,
  report, rules) and `emverify` (single-run and period packs).
- **Phase 2 docs**: `ARCHITECTURE.md`, `THREAT_MODEL.md`, `EVIDENCE_PACK_SPEC.md`, ADR-0006.
- **Methodology** (`docs/methodology/METHODOLOGY.md`) and a re-implementable verification
  procedure (`docs/methodology/VERIFYING_EVIDENCE.md`).

## Next steps
1. M4: scheduler and run-history store (Postgres job queue per ADR-0002, with an in-memory version
   for offline use); confirmation re-collection on first suspicion.
2. Engine changes proposed by the M365 work (`docs/providers/m365-mail.md`): container-scoped
   known limitations (COMP-006 has no item key), requested vs observed page size in the
   collection, a declared listing order per kind (COMP-005 assumes creation order), a transport
   defect suite that can drive Graph-shaped responses.
3. A client-credentials `TokenSource` for Graph (certificate credential from a secrets manager),
   then the first live M365 run once the tenant exists.
4. Signed public key history in packs (FR-EVD-11), and a KMS signer design that fits the AWS KMS
   Ed25519 4096-byte message limit. Daily published ledger heads (NFR-REL-01).
5. Period pack: PDF/HTML summary report over the whole period.
6. API (OpenAPI) and web app (ADR-0005), alerts, change watcher. Pin GitHub Actions by SHA.

## Founder actions (things only you can do)
1. **Buy test tenants** (about US$82.50/month in total; see `docs/research/00-SYNTHESIS.md`). Start
   with Microsoft 365 Business Basic: the drift ledger can only start once a real tenant runs
   daily, and history cannot be backfilled.
2. **Start customer discovery** with `docs/validation/OUTREACH.md` and `TARGET_LIST.md`
   (goal: 20 interviews, 3 pilots/LOIs in 30 days).
3. Record the Find a Tender notice IDs for the Met Police order (research item marked partially verified).
4. Ask a patent attorney to look at US8510566B1 (time-stamping commitments; flagged medium–high in
   `docs/research/05-ip.md`) before public launch.
5. Review the provider ToS questions in `docs/legal/OPEN_QUESTIONS.md` (items 14–15 are new: Graph
   terms for automated monitoring, test-mailbox content inside packs).
7. For the first live Microsoft 365 run: one licensed test mailbox with no real data, two app
   registrations (seeder Mail.ReadWrite, collector Mail.Read) with certificate credentials kept in
   a secrets manager, and Exchange RBAC for Applications scoped to that mailbox
   (`docs/providers/m365-mail.md` §8).
6. Choose a licence before any public release (currently proprietary placeholder).

## Metrics
| Metric | Value | Target |
|---|---|---|
| Defect-suite detection rate | **100.00%** (670/670 instances) | ≥95% |
| Control false alarms | **0 / 36** | 0 |
| False alarms on clean repeat runs | **0 / 30** (10 per fixture set) | 0 / 10 |
| Simulated provider regressions detected | **9 / 9** | all |
| Test coverage | reconcile 99.1%, fixture 96.6%, drift 86.8%, bundle 85.9%, m365 82.2% | — |
| M365 connector defect suite (against fake) | **85 / 85** detected, 0 / 15 control false alarms | ≥95% |
| Known verifier gaps open | 0 (3 found in review, 3 fixed) | 0 |
| Providers covered (real) | 1 built and fake-tested (M365 mail), 0 run live | 3 |
| Evidence/artefact types with fixtures | 3 simulated sets + M365 mail (folder, message, attachment) | ~40 |
| Unattended run days | 0 | 30 |
| Real drift events found | 0 | ≥1 |
| Customer interviews | 0 | 20 by day 30 |
| Paid pilots / LOIs | 0 | 3 by day 30 |

## How to run
Needs Go 1.24+. No network or credentials.
```
make check          # gofmt, vet, golangci-lint, race tests
make build          # bin/emctl, bin/emverify
make demo           # full offline demo (scripts/demo.sh)
bin/emctl demo --out .em/demo --drift edit-flag-removed   # simulate a provider change
bin/emverify --key .em/demo/keys/signing-key.pub.pem --tsa-root .em/demo/dev-tsa-root.pem .em/demo/sim-chat-core
bin/emctl defects   # seeded defect suite
bin/emctl demo --out .em/demo --ledger .em/ledger.jsonl --drift reactions-dropped  # run twice to confirm drift
bin/emctl drift --ledger .em/ledger.jsonl
bin/emctl report --pack .em/demo/sim-chat-core --out report.html
# period pack: keep runs in a store, then bundle and verify the period
bin/emctl demo --out .em/demo --store .em/store              # repeat with --drift … to create history
bin/emctl bundle --store .em/store --out .em/period          # default period: last 30 days
bin/emverify --key .em/store/keys/signing-key.pub.pem --tsa-root .em/store/keys/dev-tsa-root.pem .em/period
bin/emverify --key … --tsa-root … --previous .em/period-earlier .em/period   # continuity (P10)
```
