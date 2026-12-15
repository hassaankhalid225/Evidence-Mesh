# CLAUDE.md — EvidenceMesh

Read this first, then `docs/STATUS.md`, then continue from "Next steps".

## What this is
**EvidenceMesh — Cloud Evidence Drift Monitor.** Continuously proves whether cloud evidence
collection (Microsoft 365, Google Workspace, Slack) is still complete and correct after providers
change APIs, limits or data meaning, and issues **signed, independently verifiable validation
evidence** that forensic / eDiscovery teams attach to their method-validation records.

Full brief: `EVIDENCEMESH_MASTER_PROMPT.md`. Founder: solo developer (Pakistan), selling internationally.

## Ground rules (from brief §2 — non-negotiable)
1. Research before code; spikes only in `spikes/` and labelled.
2. **Never fabricate.** Unverified claims are marked `UNVERIFIED`. Cite URL + access date.
3. Verify every claim in the brief.
4. Official APIs and authorised test tenants only. ToS questions → `docs/legal/OPEN_QUESTIONS.md`.
5. **Deterministic verdicts.** Pass/fail only from explicit rules + ground truth. ML/LLM never decides.
6. Say "validation evidence", "drift detected", "test results". Never "court-approved"/"admissible".
7. Security first: no secrets in code/logs; least-privilege scopes; isolated tenants; protected keys.
8. Small reviewable steps; Conventional Commits; never commit secrets.
9. GATEs: founder delegated GATE decisions (ADR-0000). Record each in `docs/decisions/GATE-LOG.md`.
10. Keep memory on disk: this file, `docs/STATUS.md`, `docs/decisions/`.

## Repo map
```
EVIDENCEMESH_MASTER_PROMPT.md  original brief (+ founder override note)
CLAUDE.md                      this file
docs/STATUS.md                 current phase, done / next, metrics
docs/research/                 Phase 0 research (00-SYNTHESIS.md is the summary)
docs/product/                  concept exploration, PRD, design system
docs/architecture/             ARCHITECTURE.md, THREAT_MODEL.md, manifest spec
docs/decisions/                ADR-NNNN-*.md, GATE-LOG.md
docs/methodology/METHODOLOGY.md  core sales asset: what a test proves and does not
docs/validation/               customer discovery: targets, outreach, interviews, pilot offer
docs/legal/                    ToS + legal open questions (not legal advice)
```
Code layout (Go monorepo + TS web app) is defined in ADR-0003 once written; see `docs/STATUS.md`.

## How to build / test
See `docs/STATUS.md` → "How to run" (kept current as code lands). Short version once code exists:
```
make check     # fmt + vet + lint + unit/property/golden tests
make demo      # end-to-end offline demo: seed → collect → reconcile → sign → verify
```

## Workflow conventions
- Branch: work on the session branch, open a PR to `main`, merge when CI is green.
- Commit style: Conventional Commits (`feat:`, `fix:`, `docs:`, `test:`, `chore:`, `ci:`).
- Every reconciliation/drift rule: spec + examples + positive and negative tests.
- Determinism: stable ordering, no hidden randomness, versioned rule sets; result hash in manifest.
- End of session: update `docs/STATUS.md`, commit, push, summarise in simple English.
