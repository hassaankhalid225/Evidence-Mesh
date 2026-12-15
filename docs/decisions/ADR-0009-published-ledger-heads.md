# ADR-0009 — Published ledger heads: signed, time-stamped commitments to the drift ledger

- **Status:** Accepted (delegated, see ADR-0000). Implemented: `bundle.AppendHead`,
  `emctl heads`, `emverify --heads` (check P11), `emctl report --heads`. Publishing the heads
  file somewhere public is a founder action (see "Consequences").
- **Date:** 2026-12-15
- **Requirements:** PRD NFR-REL-01 ("missed runs recorded as gaps, never back-filled"),
  FR-EVD-07 (no run left out of a period pack); THREAT_MODEL §4 item 4 (selective publication).

## Context
A period pack proves that every run **in the publisher's ledger** is included (P05, P08). It
does not prove that the ledger was never rebuilt. P10 catches a rebuild, but only for a customer
who kept an earlier period pack, and only for runs that the earlier pack contained. A run recorded
after the customer's last pack can still be dropped by rebuilding the ledger and signing again.

## Options
| Option | Pros | Cons |
|---|---|---|
| Rely on P10 only | Nothing new | Leaves the window between packs open; customers without an earlier pack get nothing |
| Public transparency log (e.g. Sigstore Rekor) for every ledger entry | Externally witnessed, append-only | External dependency and terms; offline verification needs log keys and inclusion proofs; per-entry publication reveals activity volume. Kept as a later addition |
| **Daily signed head: `{entries, headHash}` with an RFC 3161 token, appended to a heads file the publisher makes public** | Offline; reuses DSSE + Ed25519 + RFC 3161 and the key history; one line a day; reveals only the entry count | Only as strong as the publication: a head nobody saved can be withdrawn |

## Decision
- **Head statement.** Canonical JSON `{schema, entries, headHash, issuedAt}`, schema
  `https://evidencemesh.io/schemas/ledger-head/v1`, DSSE payload type
  `application/vnd.evidencemesh.ledger-head+json; version=1`, signed by the current signing key
  and time-stamped (RFC 3161 over SHA-256 of the signature bytes, as everywhere else). `issuedAt`
  is informational; the trusted time is the token's.
- **Heads file.** `heads.jsonl` in the run store, one `{"envelope": DSSE, "timestamp": token}` per
  line, appended by `emctl heads` (run daily from cron). Before signing, the tool checks that the
  ledger extends every head already in the file, so a publisher whose ledger lost entries finds
  out before publishing a head that contradicts an earlier one.
- **Check P11** (`emverify --heads FILE`, period packs only). Every line must verify (trusted key,
  valid at its token time per the key history, trusted TSA); one bad line fails the check. For
  every head time-stamped no later than the pack's index, the pack's ledger must contain it: at
  least `entries` entries, and entry `entries` has hash `headHash`. Heads time-stamped after the
  pack are not applicable and are counted in the detail. If no head is older than the pack, P11
  passes with a warning.
- Heads are **not** shipped inside period packs (P09 would reject them anyway). Their value comes
  from being obtained independently, like the root key.

## Consequences
- A ledger rebuilt without a run fails P11 for anyone holding a head published after that run
  was recorded, whether or not they hold an earlier period pack. The window narrows to the time
  between a run and the next published head (one day with a daily cron).
- **Founder action:** choose where to publish `heads.jsonl` (for example a public Git repository,
  whose history third parties can mirror, and an Internet Archive snapshot). Until it is
  published, P11 protects only customers who were sent heads directly. Recorded in STATUS.
- Heads reveal the ledger's entry count over time (roughly, how many runs a day). Acceptable: it
  shows test cadence, not customer data.
- Residual risk, stated in VERIFYING_EVIDENCE.md: a head that nobody copied before the publisher
  withdrew it protects nobody. A head that is signed but contradicts the ledger shows that the
  ledger was rebuilt, or that the publisher signed two histories; either way it is a failure.
