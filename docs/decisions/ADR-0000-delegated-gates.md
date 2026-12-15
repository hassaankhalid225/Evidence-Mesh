# ADR-0000 — Founder delegated GATE decisions to the agent team

- **Status:** Accepted
- **Date:** 2026-12-15
- **Deciders:** Founder (instruction), agent team (execution)

## Context
The master brief (§2 rule 9) says the agent must stop at every GATE and wait for the founder.
At the start of session 1 the founder wrote (Roman Urdu, paraphrased): *"All details are in the
brief; I don't need to say anything more. Use the best world-class approach, build it step by step
with agents and sub-agents, keep working continuously even if it takes one or two days — I am going
to sleep. Document everything, comment the code, push, raise PRs and merge everything yourself."*

## Decision
- GATEs are **not skipped**: at each GATE the agent writes the same summary, options, trade-offs and
  recommendation the brief requires, records them in `docs/decisions/GATE-LOG.md`, and then proceeds
  with the recommended option.
- Each GATE entry lists what the founder should re-check and how to reverse the decision cheaply.
- Work is delivered through pull requests to `main`, merged only when CI is green.
- Things the agent **still cannot do without the founder**: create or pay for provider test tenants,
  sign contracts or accept terms of service, contact prospects, choose a licence for public release,
  publish anything externally. These are queued as "Founder actions" in `docs/STATUS.md`.

## Consequences
- Faster progress while the founder is away; higher risk of building in a direction the founder
  would not pick. Mitigation: build offline-first, provider-agnostic engine pieces first (they are
  valuable under every product framing), and keep provider-specific and commercial bets reversible.
- Licence defaults to **proprietary, all rights reserved** until the founder decides.
