# GATE log (delegated decisions — see ADR-0000)

Each entry: date, gate, summary, options, recommendation taken, what the founder should re-check,
and how to reverse.

---

## GATE 0 — Research direction · 2026-12-15

**Summary:** see `docs/research/00-SYNTHESIS.md`. Problem confirmed by regulator guidance, SWGDE,
Interpol review and public failures; no direct competitor; positioning must shift from "validation
verdict" to "objective test evidence for the customer's own validation".

**Options**
| Option | Pros | Cons |
|---|---|---|
| A. Continue as briefed (drift monitor, signed evidence) with the positioning correction | Research supports it; nothing blocks | Substitutes are free; sales is the risk |
| B. Pivot to pure "drift intelligence feed" for tool vendors | Fewer customers needed; higher price | Few buyers; vendors may see us as a threat |
| C. Pivot to "at-time-of-collection check" per case | Usage revenue tied to real cases | Needs customer integration; harder v1 |

**Decision taken:** **A**, with B as the vendor tier and C as a v1.x feature. First provider:
Microsoft 365 (mail first, then Teams/OneDrive), then Slack, then Google.

**Founder should re-check:** willingness to pay ≈US$82.50/month for tenants; whether to start
outreach this week with `docs/validation/OUTREACH.md`.

**How to reverse:** the engine is provider- and positioning-agnostic; only docs/product wording change.

---

## GATE 1 — Product concept and PRD · 2026-12-15

**Summary:** `docs/product/01-concept-exploration.md` compares nine framings;
`docs/product/02-PRD.md` defines v1. Recommended shape: an independent **known-answer test
service** on our own synthetic tenants, with a signed drift ledger that cannot be backfilled.
Outputs: Validation Evidence Packs (headline), a drift feed (free changelog + paid vendor feed),
and a per-case Collection-Time Test Record in v1.x.

**Options**
| Option | Pros | Cons |
|---|---|---|
| A. Known-answer test service + packs + feed (as PRD) | Matches research; no customer data in v1; ledger history is a moat | Needs paid tenants early to start the ledger clock |
| B. Self-hosted tool customers run on their own tenants | Customer controls data | Weak independence story; support load; no shared ledger |
| C. Feed-only for tool vendors | Small buyer list | Narrow; vendors may resist |

**Decision taken:** **A**. Concierge pilots start at M4 with the CLI and emailed packs, before the
web app. Prices beyond the pilot stay marked ASSUMPTION until interviews.

**Founder should re-check:** pilot pricing in `docs/validation/PILOT_OFFER.md` and the PRD's
ASSUMPTION prices; buy the M365 tenant at M2 so the ledger starts early.

**How to reverse:** B reuses the same engine and packs; only deployment and onboarding change.

---

## GATE 2 — Architecture · 2026-12-15

**Summary:** `docs/architecture/ARCHITECTURE.md` (built vs planned, data flow, determinism),
`THREAT_MODEL.md` (STRIDE per trust boundary, residual risks), `EVIDENCE_PACK_SPEC.md` (normative
pack format), ADR-0001…0006. Writing the spec surfaced three verifier gaps, two of them high
severity (a key holder could make a FAIL pack display PASS, or relax expectations after the plan).
All three were fixed the same day with regression tests, before any pack left the repository.

**Options**
| Option | Pros | Cons |
|---|---|---|
| A. Offline-first engine in one Go binary; Postgres queue later; DSSE/Ed25519 + RFC 3161 + RFC 6962 packs; UK region | Verifiable for decades with standard tools; one deployable; no customer data in v1 | Single-founder ops; KMS Ed25519 message-size limit needs a signing design before M8 |
| B. Sigstore/Rekor transparency log instead of own ledger | Public, third-party log | Online dependency; data residency questions; less control over wording |
| C. Microservices + message broker | Scales teams | Unneeded complexity for one founder |

**Decision taken:** **A**. Revisit B as an *addition* (publish daily ledger heads to a public log)
before the first customer pack.

**Founder should re-check:** ADR-0006 hosting region (UK London, EU fallback); the residual risk
that the publisher controls both ground truth and collection (THREAT_MODEL §4). The planned
mitigations are an external TSA, a public key history and published ledger heads.

**How to reverse:** the pack format is versioned (`run-manifest/v1`); signer and timestamper are
interfaces, so a KMS or transparency-log backend can be added without changing packs.

---

## Delegated decision — Audit log mechanism and IP posture (ADR-0021) · 2026-12-18

**Summary:** PRD FR-ADM-03 (tamper-evident audit log of every user and API action) said its
mechanism needs patent-attorney input because of US8510566B1 (05-ip.md, medium–high, fee status
unverified). No attorney has been consulted yet. Under the founder's delegation (ADR-0000) the log
was built now, with the mechanism 05-ip.md design-around 1 points to, marked **provisional**.

**Options**
| Option | Pros | Cons |
|---|---|---|
| A. RFC 6962 Merkle tree over canonical entries; tree heads signed **on demand only** (export, `emctl audit head`, auditor view); RFC 6962/9162 inclusion and consistency proofs; no interval commitments, no chain, no blockchain | Published standard and prior art (RFC 6962 2013, RFC 9162 2021, Haber–Stornetta 1991, Bayer–Haber–Stornetta 1993); detects edited/removed/reordered entries offline; reuses `internal/merkle` | Residual risk that a court reads US8510566B1's verification claims on signed heads (if the patent is in force) |
| B. Plain append-only log (DB triggers, file permissions), no cryptography, until the attorney answers | Lowest IP exposure | FR-ADM-03 acceptance ("deleting or editing an entry is detectable") not met against an operator or DB owner |
| C. Commit a digest every N minutes, chained to a genesis head | Detects gaps in time too | The pattern 05-ip.md says to avoid (interval commitments, genesis-anchored chains) |
| D. Submit roots to an external transparency log (Sigstore Rekor) | Third-party witness | Online dependency; data residency; not needed to meet FR-ADM-03 |

**Decision taken:** **A**, provisional. Entries never hold request bodies, query strings, cookies,
tokens or secrets. Fail-closed (503) for write endpoints and the audit routes; reads are served and
a failed write is logged. `audit:read` for Owner, Admin, Quality Reviewer and auditor grants made
with `--audit-log`. Details: `docs/decisions/ADR-0021-audit-log.md`.

**Founder should re-check:** **with the patent attorney, before public launch**: the status of
US8510566B1 and Guardtime's KSI family and whether option A reads on any live claim (ADR-0021
"Founder must re-check"; `docs/legal/OPEN_QUESTIONS.md` items 30–31). Also: the default in-memory
log must not be used in production (`--audit-log` or `--audit-dsn-env`).

**How to reverse:** to B — remove the signed heads, the export and `emverify audit`; keep the
stores, middleware and list API (ADR-0021 "How to reverse"). To D — submit each export's root to a
public log instead of signing locally; the leaf format is unchanged, so existing exports still
verify. Stored entries stay readable either way.

## Delegated decision — SAML 2.0 SSO library and profile (ADR-0025) · 2026-12-18

**Summary:** PRD F-ADM-02 / FR-ADM-01 asks for SAML SSO next to OIDC. The usual Go SP library,
`crewjam/saml`, has a known vulnerability in `ServiceProvider.ParseResponse` (GO-2026-6909) in the
last version our Go 1.24 toolchain can build (v0.5.1); every fixed version needs Go ≥ 1.25.
`gosaml2` is in the same position. Under the founder's delegation (ADR-0000) a small SP was
written on the XML-DSig library `goxmldsig` (whose own advisories are fixed in the pinned v1.6.1).

**Options**
| Option | Pros | Cons |
|---|---|---|
| A. `crewjam/saml` v0.5.1 now | Most used Go SP | GO-2026-6909 (NameID spoofing, panic) in the function we would call; CI's govulncheck fails |
| B. Move the module to Go 1.25 and use `crewjam/saml` ≥ v0.5.2 | Maintained library | A toolchain change for the whole product, decided elsewhere (precedent: ADR-0002 kept Go 1.24) |
| C. Own SP (`internal/samlsp`) on `goxmldsig` v1.6.1 + `etree` v1.8.1, strict profile | Builds today; no known advisory; every rule tested; small surface (SP-initiated, signed assertion required, no encryption) | Our own XML-security code to maintain; fewer eyes than crewjam |
| D. Defer SAML | Nothing to maintain | "Should" requirement unmet |

**Decision taken:** **C**. SP-initiated only (IdP-initiated off, no switch), signed assertion always
required, RSA ≥ 2048 with SHA-256 or better, audience / recipient / destination / time checks with
2 min skew, InResponseTo bound to a single-use cookie, replay cache, roles file required, org
binding as ADR-0018, audit entries with a reason category. Details: ADR-0025.

**Founder should re-check:** before a customer relies on it, a sign-in against a real Entra ID,
Okta or Google Workspace test tenant (the operator guide marks their behaviour UNVERIFIED), and an
external review of `internal/samlsp` as part of the first penetration test.

**How to reverse:** when the module moves to Go ≥ 1.25, swap `internal/samlsp` for `crewjam/saml`
behind the same `internal/api` handlers (flags, routes, cookies, audit reasons unchanged); or
remove SAML entirely (ADR-0025 "How to reverse").

## Delegated decision — Write API protections and permissions (ADR-0023) · 2026-12-18

**Summary:** the first write endpoints (alert routes, auditor grants, fixture registration, a
read-only roles view) for the web app's Settings and Administration (F-WEB-05, F-WEB-06,
F-ADM-08, FR-FIX-04), with CSRF protection, idempotency keys (FR-API-03) and fail-closed audit
entries carrying before/after hashes.

**Options**
| Option | Pros | Cons |
|---|---|---|
| A. Synchronizer CSRF token in `/me` + Origin check; reuse the PRD matrix's permissions | No PRD change; server-side sessions already exist; two CSRF layers (OWASP) | One extra header for the web client |
| B. Signed double-submit cookie | Stateless | We are not stateless; another cookie and key |
| C. New fine-grained permissions (`alerts:write`, …) | Finer control | Splits PRD matrix rows; needs a PRD change first |

**Decision taken:** **A**. `alerts:admin` for routes, `auditors:grant` for grants,
`scenarios:request` for fixture registration (ADR-0013 §7b), `users:admin` for the roles view.
Idempotency keys in memory for 24 h (draft-ietf-httpapi-idempotency-key-header-09). The audit
mechanism of ADR-0021 is unchanged and still provisional.

**Founder should re-check:** whether "Manage subscriptions" should also cover reading routes
(chosen: yes); whether routes-file webhooks to an internal SIEM need an opt-in now that every
non-public destination is refused (ADR-0023 §5a, THREAT_MODEL R26; today the operator's own
`--webhook` is the way). Idempotency keys of pack-generation jobs are durable (ADR-0024, kept
when the two ADRs were unified); every other write keeps them in memory for 24 h.

**How to reverse:** remove a route from the route table, the OpenAPI document and ADR-0013 §7;
the files keep working with `emctl` (ADR-0023 "How to reverse").
