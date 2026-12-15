# Interview guide — behavioural, Mom-Test style

_Created 2026-12-15. Based on Rob Fitzpatrick's "The Mom Test" (https://www.momtestbook.com/): ask about specific past behaviour, not opinions about the future. Do not pitch until the last 5 minutes._

**Length:** 30 minutes (20 of questions, 5 of pricing, 5 to close).
**Goal of each interview:** facts about the last real incident, the current validation cost in hours and money, who decides, and a concrete next step (pilot, LOI, intro, or a clear "no").
**Never** describe the product as making evidence "admissible" or "court-approved". Say "validation evidence" and "drift detected".

## Before the call (5 min prep)
- Which segment are they: AL / eD / DFIR / TV (see TARGET_LIST.md)? Check their UKAS schedule (if any) in a browser and note whether cloud acquisition is on their scope.
- Pick one relevant public signal (06-buyers-workflows.md table) to use only if the conversation stalls.
- Ask for permission to take notes. Do not record unless they agree explicitly.

## Opening (2 min)
> "Thanks. I'm researching how teams keep cloud collections trustworthy when Microsoft, Google and Slack change things. I'm not selling today. I want to understand what actually happens. Nothing you say will be attributed to you or {Company} without permission. Is it OK if I take notes?"

## Core questions

Ask **in order**. Follow up with "tell me more", "what happened next?", "how did you know?". Do **not** ask "would you…?" or "do you think…?"

### A. The last incident (most important)
1. "Think about the **last time** a cloud collection (M365, Google Workspace or Slack) came back incomplete, odd, or different from what you expected. What happened?"
   - If none: "When did you last *check* for that? How?" (Absence of checking is data.)
2. "How did you **find out**? A count mismatch, the client, opposing counsel, a second tool, luck?"
3. "How long did it take to **diagnose** whether it was the tool, the provider, permissions or retention?" Get hours or days.
4. "Did you have to **re-collect**? What did that cost (hours, licences, client goodwill)?"
5. "Did it affect a **deadline** (disclosure date, court date, regulator)? What happened?"
6. "Who else got involved (SAI, quality manager, client, vendor support)?"

### B. Current validation method
7. "Walk me through what you do **today** to validate or verify a cloud collection method." Probe for:
   - seed / known-message tests (which artefacts? edits? deletions? reactions? linked files?)
   - count reconciliation (Purview Items.csv/Locations.csv, Vault reports, Slack export counts)
   - second-tool comparison
   - relying on vendor validation or NIST CFTT reports
   - hash or manifest checks
8. "When the **tool** updates, what do you redo? When the **provider** changes something (say EWS shutting down, or Slack's 2025 rate limits), what do you redo?" Note whether provider changes are tracked at all.
9. "Roughly how many **hours per provider per release** does that take? Who does it?" Get a number. If they hesitate, ask about the last time.
10. "Where does the evidence of that validation live? Who has asked to see it: UKAS assessor, client, opposing expert, court?"
11. (AL only) "How did your last UKAS assessment treat cloud methods? Is cloud acquisition on your scope?"
12. (TV only) "How does your team learn about Graph/Vault/Slack changes today? Changelogs, customer tickets, test tenants? How many people-hours a month?"

### C. Ownership and money
13. "Who **owns** method validation for cloud collections? Who signs it off?" (Expect SAI / Quality Manager / Technical Manager / Collections Director.)
14. "If you wanted to spend, say, £/$500–£/$1,500 a month on something like this, what would the approval process be? Who signs? How long does it take? Is there a security questionnaire?"
15. "What have you **paid for** in the last year to reduce validation work? Tools, training, external testing, proficiency tests?" Past spending is the strongest signal.

### D. Value of independent signed evidence
16. "Imagine you had a **signed record** from an independent test of your cloud collection method against known ground truth, refreshed weekly. Where, if anywhere, would you file it? Who would read it?"
17. "Would your assessor, client or a court-facing expert treat third-party test evidence as something you can **adopt and verify** (FSR §24.3.1 / §97.4.7), or would you still have to redo the testing yourself?"
18. "What would make you **distrust** it?" (Independence, test coverage, test tenant ≠ customer tenant, our size.)

### E. Pricing reaction (last 5 minutes; only after A–D)
Show the one-line offer: _"Weekly drift report for M365, Workspace and Slack, plus a signed monthly validation pack you can attach to your method validation records. Built on our synthetic tenants; we never touch your data."_

19. "If this were **$500/month**, what would you say?" → note their words, not a yes/no.
20. "**$1,500/month**?"
21. "**$3,000/month**?"
22. "At what price would it be so cheap you'd doubt the quality? At what price would it be too expensive to consider?" (light Van Westendorp)
23. "What would it have to include for the higher price to be fine?"

### F. Close: ask for a commitment (always)
24. Pick the strongest commitment that fits:
   - "Would you sign a **non-binding LOI** for a 3-month pilot at {price} if we start {date}?" (PILOT_OFFER.md)
   - "Can I send you the free drift report and come back in 2 weeks to look at it together?"
   - "Who else should I talk to: at {Company}, or a peer who's had this problem?"
25. "Can I mention that I spoke to {Company} (no quotes) to other people I interview?" (Only with explicit yes.)

## Things to avoid
- Pitching early, or explaining the architecture.
- Hypotheticals ("Would you use…?"). Compliments ("Sounds great!") count as zero.
- Leading with the FSR clause before they mention validation pain.
- Asking for or accepting case data, client names, or confidential details. If they offer, stop them politely.

## Note-taking template (one per interview)

```
Interview ID: I-___   Date: ____   Duration: __ min   Interviewer: ____
Org (# in TARGET_LIST): ____   Segment: AL / eD / DFIR / TV   Country: ____
Role/title: ____   Decision role: decides / influences / user / none

A. Last incident
- When: ____  Provider: M365 / Workspace / Slack / other ____
- What went wrong (their words): "____"
- How found: ____   Time to diagnose: ____ h/d
- Re-collection? Y/N  Cost: ____   Deadline impact: ____

B. Current method
- Methods used: seed tests [ ] counts [ ] second tool [ ] vendor/CFTT [ ] hashes [ ] none [ ]
- Re-test on tool change? Y/N   On provider change? Y/N
- Hours per provider per release: ____   Who: ____
- Who asks for the evidence: UKAS / client / opposing expert / court / nobody

C. Money and process
- Owner/signer: ____   Approval steps and time: ____
- Past spend on validation (last 12 months): ____
- Security / procurement hurdles: ____

D. Signed independent evidence
- Where would it be filed: ____
- Adopt-and-verify acceptable? Y / N / unsure   Distrust factors: ____

E. Price reaction
- $500: "____"   $1,500: "____"   $3,000: "____"
- Too cheap / too expensive: ____ / ____

F. Commitment obtained
[ ] LOI signed  [ ] paid pilot  [ ] pilot agreed in principle with date  [ ] intro to ____  [ ] follow-up date ____  [ ] none

Best quote (verbatim, permission to use? Y/N): "____"
Surprises / new hypotheses: ____
Score (rubric below): __ / 15
```

## Scoring rubric (0–15)

| Dimension | 0 | 1 | 2 | 3 |
|---|---|---|---|---|
| **Pain recency** | No incident ever | Heard of one elsewhere | Own incident > 12 months ago | Own incident in last 12 months |
| **Pain cost** | No measurable cost | < 1 day | 1–5 days or a re-collection | > 5 days, deadline hit, or sanctions risk |
| **Current spend/effort** | None | Ad hoc, < 4 h per release | Regular, 4–20 h per provider per release | > 20 h per release, or pays an external party |
| **Authority & process** | No idea who decides | Influencer only | Decision-maker, slow process (> 60 days) | Decision-maker, can approve ≤ $1,500/mo in < 30 days |
| **Commitment** | Polite interest | Agreed to read the free report | Intro to a decision-maker or a dated follow-up | Signed LOI or paid pilot |

**Interpretation:** 12–15 = hot (push for LOI this week). 8–11 = warm (send report, follow up in 2 weeks). ≤ 7 = record the learning and move on.

## GO / NO-GO signals to watch for (feed GO_NO_GO.md)

**Positive signals**
- They describe a **specific** provider-caused incident in the last 12 months without prompting.
- They track **hours** spent re-verifying cloud methods, or an assessor or expert has **asked** for cloud validation evidence.
- They say third-party evidence could be **adopted and verified** under §24.3.1 / §97.4.7 (or the civil equivalent).
- They name a budget owner and a path to ≤ $1,500/month within 30 days.
- They sign an LOI or pay.

**Negative signals (brief §3.6 / §14 NO-GO triggers)**
- "Our vendor handles it" / "We rely on {Magnet/Cellebrite/Relativity}'s validation."
- "NIST CFTT / PDS / national validation is enough for us."
- "Provider changes don't matter. We validate the tool version, full stop."
- "Cloud acquisition isn't on our scope, so we don't validate it."
- Only accept the free report; nobody above $500/month.
- Tool vendors see it as a threat and refuse to talk (that is a risk signal for the feed offer, not for the lab offer).

Record exact quotes. Two or more negative signals from the same segment across 5+ interviews = re-think that segment.
