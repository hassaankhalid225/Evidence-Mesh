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
