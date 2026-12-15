# EvidenceMesh — STATUS

_Last updated: 2026-12-15 (session 1)_

## Current phase
**M1–M3 offline engine done** (fixture language, simulated provider, reconciliation, defect suite,
signed evidence packs, offline verifier, CLIs). **Phase 2 architecture docs in progress.**
Next: M4 (drift tracking across runs, scheduler) and the first real provider (Microsoft 365 mail),
which is **blocked on the founder creating test tenants** (see below).

The founder delegated GATE decisions (ADR-0000). GATE 0 and GATE 1 are logged in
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
  collection, raw captures (RFC 6962 Merkle) and results. The offline verifier runs 15 checks and
  **recomputes the result independently**.
- **CLIs**: `emctl` (demo, defects, fixtures, keygen, profiles, rules) and `emverify`.
- **Methodology** (`docs/methodology/METHODOLOGY.md`) and a re-implementable verification
  procedure (`docs/methodology/VERIFYING_EVIDENCE.md`).

## In progress
- Phase 2: `docs/architecture/ARCHITECTURE.md`, `THREAT_MODEL.md`, `EVIDENCE_PACK_SPEC.md`,
  ADR-0006 (hosting region), then GATE 2.

## Next steps
1. Phase 2 docs → GATE 2 (logged).
2. M4: drift ledger (suspected → confirmed → resolved / flaky) across runs, run history store
   (Postgres per ADR-0002 with an in-memory implementation for offline use), scheduler.
3. HTML/PDF validation report generated from a pack (FSR Code 24.12.2 a–m mapping).
4. Forbidden-terms lint for packs and reports (PRD FR-EVD-12).
5. Microsoft 365 mail connector (Graph) with recorded-response tests. Live runs need tenants.
6. API (OpenAPI) and web app (ADR-0005), alerts, change watcher.

## Founder actions (things only you can do)
1. **Buy test tenants** (about US$82.50/month in total; see `docs/research/00-SYNTHESIS.md`). Start
   with Microsoft 365 Business Basic: the drift ledger can only start once a real tenant runs
   daily, and history cannot be backfilled.
2. **Start customer discovery** with `docs/validation/OUTREACH.md` and `TARGET_LIST.md`
   (goal: 20 interviews, 3 pilots/LOIs in 30 days).
3. Record the Find a Tender notice IDs for the Met Police order (research item marked partially verified).
4. Ask a patent attorney to look at US8510566B1 (time-stamping commitments; flagged medium–high in
   `docs/research/05-ip.md`) before public launch.
5. Review the provider ToS questions in `docs/legal/OPEN_QUESTIONS.md`.
6. Choose a licence before any public release (currently proprietary placeholder).

## Metrics
| Metric | Value | Target |
|---|---|---|
| Defect-suite detection rate | **100.00%** (670/670 instances) | ≥95% |
| Control false alarms | **0 / 36** | 0 |
| False alarms on clean repeat runs | **0 / 30** (10 per fixture set) | 0 / 10 |
| Simulated provider regressions detected | **9 / 9** | all |
| Test coverage | reconcile 99.1%, fixture 96.6% | — |
| Providers covered (real) | 0 (simulated only) | 3 |
| Evidence/artefact types with fixtures | 3 simulated sets (mail, chat, files) | ~40 |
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
```
