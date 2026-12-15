# GO / NO-GO — customer validation (brief §14)

_Created 2026-12-15. Fill this in as interviews and pilots happen. Decision date: day 30 of outreach (set: {YYYY-MM-DD})._

## Criteria (from brief §14, verbatim intent)

**GO** if **both**:
1. **≥ 3 paid pilots or signed letters of intent** at about **$500–$1,500/month**, and
2. **≥ 1 real drift case observed in our own tenants** (a provider-side change that made a collection miss items or change meaning, with evidence).

Supporting target: **≥ 20 interviews** by day 30.

**NO-GO** (or re-think the segment) if any of these is the dominant pattern:
- Buyers say **"our vendor handles it"**.
- Buyers say **"NIST / PDS is enough"** (NIST CFTT reports, UK Police Digital Service or other central validation).
- **Nobody pays more than $500/month.**

## Supporting metrics (not GO criteria, but record them)

| Metric | Target | Actual | Source |
|---|---|---|---|
| Contacts made | 150–200 | | OUTREACH tracking table |
| Reply rate | ≥ 10% (hypothesis) | | |
| Interviews completed | ≥ 20 | | INTERVIEW_GUIDE notes |
| Interviews with own provider-caused incident in last 12 months | ≥ 30% of interviews (hypothesis) | | Rubric: Pain recency = 3 |
| Average interview score (0–15) | ≥ 8 | | |
| Median hours per provider per release spent re-verifying | record | | Q9 |
| Free drift reports sent | record | | |
| LOIs signed | ≥ 3 (with paid) | | |
| Paid pilots | (count toward 3) | | |
| Highest monthly price accepted | > $500 | | Q19–21 |
| Real drift events in our tenants | ≥ 1 | | docs/STATUS.md metrics |
| "Vendor handles it" responses | record % | | |
| "NIST/PDS is enough" responses | record % | | |

## Results table — interviews

| ID | Date | Org (#) | Segment | Role | Score /15 | Own incident ≤12 mo? | Hours/provider/release | Price reaction $500 / $1.5k / $3k | NO-GO phrase heard? | Commitment |
|---|---|---|---|---|---|---|---|---|---|---|
| I-001 | | | | | | | | | | |
| I-002 | | | | | | | | | | |
| I-003 | | | | | | | | | | |
| … | | | | | | | | | | |

## Results table — pilots and LOIs

| # | Org (#) | Option | $/month | LOI date | Paid? (Y/N, date) | Start | Success criteria agreed? | Outcome at month 3 |
|---|---|---|---|---|---|---|---|---|
| P-1 | | | | | | | | |
| P-2 | | | | | | | | |
| P-3 | | | | | | | | |

## Results table — drift cases observed in our tenants

| # | Date detected | Provider | Evidence type | What changed | Provider notice/changelog link (if any) | Reproduced? | Shared with pilots? |
|---|---|---|---|---|---|---|---|
| D-1 | | | | | | | |

## Decision record

| Item | Value |
|---|---|
| Decision date | |
| Paid pilots / LOIs (count, ≥ 3?) | |
| Real drift cases (count, ≥ 1?) | |
| Interviews (count, ≥ 20?) | |
| Dominant NO-GO phrase (if any) and % | |
| Highest price accepted | |
| **Decision** | GO / NO-GO / PIVOT (segment: ___) |
| Rationale (3–5 lines) | |
| Founder sign-off | |

## Notes on interpretation
- **Segments are judged separately.** A NO-GO for tool vendors (they build it themselves) does not kill the UK accredited-lab offer, and the reverse is also true.
- If interest is strong but nobody will pay without a drift case, **extend by 30 days** while the tenants run. Record this as "PIVOT: wait for evidence", not GO.
- "NIST/PDS is enough" is an expected objection. Our counter: CFTT is one-off per tool version and months late, and PDS is police-only. Treat it as a NO-GO only if it comes with no budget and no incident history.
- Log the decision in `docs/decisions/GATE-LOG.md` and update `docs/STATUS.md`.
