# EvidenceMesh test methodology (v1)

_Status: public, versioned with the rule set (`rs-1.8.0`: `rs-1.0.0` plus the SEED_INCOMPLETE
verdict, its settle window, the stability re-read, evidence links on every finding, documented
listing caps classed `expected` (§3c), dual official-path runs (§3d) with the two new rules
XPATH-001 and XPATH-002, deleted items a provider does not show listed as not observable by
the seed check (§3a), the run record: the known-limitations registry version, the recipe's
declared endpoint, ID type and settle window, the settle record, counts per container and the
run's drift transitions in the signed manifest, with no change to any result or verdict, and the
plan pre-registered before seeding (§3e); scope manifests and `SCOPE_EXCESS` are configuration
records outside the rule set). Last reviewed
2026-12-18.
This is the document a quality manager, examiner, opposing expert or court-appointed reviewer
reads to understand exactly what an EvidenceMesh test proves and what it does not._

> **What we supply:** objective test results (known-answer tests) for use in **your own** method
> validation or verification. **What we do not supply:** a statement that any method is valid, a
> certificate, or any claim about admissibility. FSR-G-218 §8.2.1: "A statement from a third
> party that the method is valid is not an acceptable alternative."

## 1. The question a test answers

> *On date D, when this collection method (provider API + collection recipe + configuration C)
> was used against a tenant holding a known dataset, did it return every item, and did each item
> keep its meaning?*

A test answers this for **one method, one configuration, one dataset and one point in time**.
SWGDE 18-Q-001 v2.1 §5.1.2.4 ("Cloud Imagers") recommends testing with "a combination of known
dataset (when practical) and empirical observation", at the frequency "At time of use", because
"cloud services change often". EvidenceMesh runs these tests on a schedule so that a result exists
close to any date on which you collected.

## 2. How one test works

```
fixture (YAML, versioned)  ──expand──▶  expected dataset (expectations, hashed)
                                                  │
       pre-registration (test definition, plan version) ──sign + RFC 3161 time-stamp──▶ (before seeding)
                                                  │
        seed via official API ──▶ test tenant ──▶ seeded ground truth (provider IDs, hashed)
                                                  │
            seed record (plan.json) ──sign + RFC 3161 time-stamp──▶ (before collection)
                                                  │
         seed verification: read every seeded item back by ID, ──▶ SEED_INCOMPLETE if any is not
         re-reading within the pre-registered settle window          proven present as planted
                                                  │
         collect with the method under test ──▶ collected records + every raw response
                                                  │
              deterministic reconciliation rules (rs-1.8.0) ──▶ findings + verdict
                                                  │
         stability re-read: every item the collection missed ──▶ SEED_INCOMPLETE
         read back by ID again (absent = tenant instability)      if any is absent
                                                  │
               signed, time-stamped manifest ──▶ Validation Evidence Pack ──▶ emverify (offline)
```

1. **Known dataset.** A fixture written in the Fixture Definition Language
   (`docs/architecture/FIXTURE_LANGUAGE.md`) declares every item, field, lifecycle event (edit,
   delete, restore, move, reaction, version), and how each field must be compared. Fixtures
   include edge cases: Unicode (combining marks, right-to-left text, emoji, zero-width characters),
   daylight-saving boundaries, empty and large content, content just below, at and above a
   documented size threshold (the threshold and its source are declared in the provider's kind
   catalogue), and items placed exactly on page boundaries.
   Every item carries a unique marker (`EM1-<hash>-<key>`) so it can be matched even if the
   provider changes its IDs. The fixture loader refuses YAML features that would make the file
   read differently from what is expanded (anchors and aliases, custom tags, floats, unknown or
   duplicate keys, several documents), each with a stable error code (FIXTURE_LANGUAGE.md §1.1).
2. **Seeding** uses only the provider's official, documented API in a tenant that holds only
   synthetic data. Every seeding response is captured and hashed. Values that only the server
   decides (IDs, server timestamps) are recorded as *captured* values. Seeder, seed verifier and
   collector may call only the endpoints on the provider's allow-list, each entry taken from the
   provider's official documentation and tied to one role (PRD FR-REC-02). A request off the list,
   or on it for another role (for example a write from the collector), is refused before it is
   sent, and a static test fails the build if the source builds a path that is not on the list.
3. **Pre-registration** (rule set `rs-1.8.0` and later; §3e). **Before the first seed request**,
   the test definition is signed and time-stamped: the fixture and its seed plan, the expected
   dataset without the values only the provider assigns, the collection recipe, the rule set
   (with its hash), the known limitations, the verdict policy, the acceptance-criteria rules and
   the plan version. After seeding, a **seed record** (`plan.json`) is signed and time-stamped
   before collection; it fixes the seeded dataset (Merkle root, with provider IDs) and the
   criteria derived from it, and names the pre-registration. FSR Code 24.8.1 says acceptance
   criteria "shall be established in advance". Nobody, including us, can change the expectations
   after seeing the seeding or the results without the change showing. (Under older rule sets
   only the second document exists: the plan is fixed after seeding, before collection.)
4. **Seed verification** (PRD FR-SEED-02). Before collection, every seeded item is read back by
   the provider ID recorded when it was planted, through a read path that is not the collector
   under test (§3a). Items not yet readable are read again, with backoff, until the provider's
   documented **settle window** (fixed in the signed plan) ends, so eventual consistency is not
   mistaken for a lost item. If any item still cannot be read back as planted, the run is
   **SEED_INCOMPLETE**: it still collects and records its findings, but gives no PASS, WARN or FAIL.
5. **Collection** runs the method under test. Every raw response is stored, addressed by its own
   SHA-256.
6. **Reconciliation** compares the collected records with the expected dataset using explicit
   rules (§3). **No machine learning or language model decides any result.**
6a. **Stability re-read** (PRD FR-SEED-05, §3b). Every item the collection missed (a COMP-001
   finding) is read back again by its provider ID. If the tenant no longer holds it, the miss is
   *tenant instability suspected*, not provider drift, and the run is SEED_INCOMPLETE.
7. **Sealing.** A manifest records hashes of everything (ground truth, collection, raw responses),
   the configuration fingerprint (API version headers, tenant settings such as retention and holds,
   software versions, the provider identities' declared and granted API scopes, the build that
   sealed the run with the SHA-256 of its executable and the versions of the modules linked into
   it, and the time-stamp authority's certificate as seen in the plan's time-stamp), the findings
   and the verdict. It is signed and time-stamped. The verifier recomputes the fingerprint (V16)
   and reads the time-stamp authority's certificate again from the plan's time-stamp. The
   executable digest of a release binary equals its line in the published `SHA256SUMS`; it is
   the sealing program's own statement, which the publisher's signature covers, not something the
   verifier can check.
7a. **Least privilege** (PRD FR-SEED-04). Each provider declares a scope manifest: the API
   permissions each role (seed, collect, verify) needs, each cited to the provider's documentation
   with its access date. The run records the scopes the identities were actually granted where the
   provider makes them observable (Gmail: the token response; Slack: a response header; the
   simulator: its token endpoint). If a role holds a scope it does not declare, the pack carries a
   `SCOPE_EXCESS` warning naming the role and the extra scopes, and the verifier recomputes it
   (V19). It is a configuration warning: it does not change findings or the verdict, because
   extra permissions do not change what the collection returned. **Microsoft 365 grants are not
   observable** (the token response carries none, and Microsoft says not to read the token), so for
   M365 the pack records the declared permissions only, and the grant must be checked by the
   tenant administrator.
8. **Verification.** Anyone can check the pack offline (`docs/methodology/VERIFYING_EVIDENCE.md`).
   The verifier **recomputes the result** from the recorded data, so a signed but false result
   is detected.
9. **One item without the whole pack.** An item inclusion proof (`emctl proof`, checked with
   `emverify --proof`) shows that one collected or expected record, for example one message, is
   part of a sealed run's signed Merkle commitment, without disclosing the other records. It proves
   inclusion only. It does not re-check the run's result (that needs the full pack, step 8), and
   it says nothing about the other items or about whether a method is valid
   (`docs/methodology/VERIFYING_EVIDENCE.md`, "Verifying an item inclusion proof").
10. **Keeping a pack verifiable for decades** (ADR-0022). Each time-stamp is checked against
   its TSA certificate at its own time, but certificates expire and algorithms weaken. Whoever keeps
   a pack renews it before then (`emctl archive renew`): a new RFC 3161 time-stamp over a digest of
   every file of the pack and over every earlier time-stamp, added in `archive-timestamps/` without
   changing the sealed files (the Evidence Record idea of RFC 4998). The verifier checks that each
   renewal covers the unchanged pack and was made while the time-stamps it preserves were still
   valid (V21; P12 for a period pack). It does not check revocation, and it cannot know when an
   algorithm became weak: that remains the reader's judgement.

## 3. Rules and verdicts

The rule catalogue is in `docs/architecture/RULES.md`. It is generated from the code, and a test
keeps the two in step. Each rule has an ID, a class (completeness, meaning, structure, identity,
cosmetic, transport), a severity, and an error category based on the SWGDE/FSR error taxonomy
(incompleteness, inaccuracy, misinterpretation).

| Verdict | Meaning |
|---|---|
| **SEED_INCOMPLETE** | Seed verification could not prove, within the pre-registered settle window, that every seeded item still exists as planted; or an item the collection missed was also absent on the stability re-read after collection (*tenant-instability-suspected*). The ground truth is not proven intact, so no PASS, WARN or FAIL is given. Takes precedence over every other verdict. |
| **FAIL** | At least one completeness or meaning finding of severity major or above, not covered by a documented known limitation. |
| **INCONCLUSIVE** | FAIL conditions coincided with degraded transport (throttling/server errors); the run is repeated. |
| **WARN** | Only structure/identity findings, minor findings, or cosmetic findings such as reduced timestamp precision. |
| **PASS** | Every expected item was returned and kept its meaning under the declared comparison modes. |

INCONCLUSIVE and SEED_INCOMPLETE runs neither advance nor reset drift state (PRD FR-DRF-03), and
summaries (period packs, the API, the weekly report) count both as *inconclusive*; each run keeps
its own verdict in the run list. A SEED_INCOMPLETE run also raises an ops alert
(`seed-incomplete`) naming the items, because the fixture has to be re-seeded.

The acceptance criterion is **100% agreement**. The dataset is purpose-built with known ground
truth, so any disagreement is reported. Nothing is averaged away.

**Per-assertion acceptance criteria** (criteria version `ac-1.0.0`, PRD FR-EVD-03). The signed plan
pre-registers one explicit criterion per assertion, before collection, for example
`AC-COMP-001` in the demo mail run: "Every expected item in scope is collected. Met when there
is no COMP-001 finding outside documented known limitations (100% of 209 expected items)." There is one criterion per rule of
the catalogue (except transport, which describes the run rather than the records) and one per
compared field of each kind (body, timestamps, captured values), with the number of items,
containers or values it covers counted from the ground truth. The criteria are derived by a
fixed rule from the fixture and the rule catalogue; a customer requirement profile can attach the
customer's own requirement reference and set a different threshold, and the plan records which
profile was used (its SHA-256). Every 100% criterion carries the note that it is used only because
the dataset is purpose-built (FSR-G-218 §7.3.3: "Acceptance criteria that demand 100 per cent in
anything other than a data set designed for evaluating a method should not be agreed to.").

After the run, the manifest records for each criterion whether it was **met** or **not met**:
a criterion is met when the findings of its rules that are not covered by a documented known
limitation do not exceed its threshold. When the verdict is SEED_INCOMPLETE every criterion is
**not assessed**, because the ground truth is not proven intact. The assessment is computed by
that explicit rule only, never by a model, and the verifier recomputes it (check V20). It does
not change the verdict, which still follows the table above; with the derived thresholds a PASS
is exactly the case where every criterion is met. Packs sealed before criteria existed show
"not applicable" and the verdict policy above is their acceptance criterion.

**Drift.** A finding that was not present in the previous run is a *suspected* drift. It becomes
*confirmed* when it repeats (default: in 2 consecutive runs, or on an immediate re-collection).
Findings that come and go are tracked as *flaky*, never silently dropped. Before a missed item
(COMP-001) can count towards a suspicion or a confirmation, the run's stability re-read must have
found that item still present in the tenant (§3b); the ledger records this for every run
(`stabilityVerified`, `tenantInstability`) and each COMP-001 transition says whether it was
checked (`stabilityVerified`). Cross-run tracking is in `internal/drift` (`docs/architecture/RULES.md`,
"Drift").

**Our change or the provider's.** Each drift transition names the components of our own
configuration fingerprint that changed since the stream's previous conclusive run (PRD
FR-DRF-06). A new build of our software (a different executable digest) or a different version of
a module linked into it counts as our change, like a new rule set or recipe, so the drift is not
blamed on the provider until that is ruled out. A different time-stamp authority certificate does
not count: the time-stamp is applied to signatures after collection and cannot change what was
collected. The comparison is by fixed rule (`evidence.AttributableChanges`), never by judgement.

## 3a. Seed verification: what it proves and what it does not

A FAIL must mean "the collection method lost or changed something", not "our test data was
damaged". So before a run is scored, the engine proves its ground truth is still there.

**What is done.** After the plan is signed and before collection, the provider's seed verifier
reads every ground-truth item back by the provider ID recorded at seed time, in key order. On
the simulated provider this is `GET /api/items/{id}` (a direct read by ID, not the paged listing
the collector uses). On the real connectors it is the provider's documented single-item read:
Microsoft 365 `GET /users/{u}/messages/{id}?$select=id,parentFolderId`, Gmail
`GET …/messages/{id}?format=minimal`, and Slack, which has no get-by-ID method, the
single-message recipe of `conversations.history` (`oldest=latest=ts`, `inclusive=true`,
`limit=1`) or, for a threaded reply, `conversations.replies` with the reply's own `ts` (each
cited in the provider's doc, §7a). They verify with the collection identity on their own
allow-listed `verify` role and add no permission. 429 and 5xx responses are retried like collection requests. Every raw
response is captured and shipped in the pack; the observations are recorded in
`collection.json` (`seedReadBack`). A pure function (`reconcile.CheckSeed`) then compares them
with the ground truth and records `results.seedCheck`; the offline verifier recomputes it (V14).

**Settle window** (PRD FR-SEED-02). A provider may need time after a write before a direct read
returns the item (eventual consistency). When the provider declares a window, the plan
pre-registers it (`plan.seedSettle`: window, first and maximum backoff, source), so it is fixed
before collection and cannot be changed after the results are known. The read-back then reads
again, in rounds, every item not yet read back as planted, waiting 100 ms, 200 ms, 400 ms, … (as
pre-registered) between rounds, until every item is proven or the window, counted from the
start of the first round, ends. No round starts after that deadline. Each later read records its
round and start time, every round's raw response stays in the pack, and the read-back records
the window it followed (`seedReadBack.settle`). `reconcile.CheckSeed` proves nothing when that
record does not match the plan, and ignores a read from a round that started after the deadline.
The waiting is done by the engine; whether an item counts is decided only by these rules.

| Provider | Settle window | Source |
|---|---|---|
| Simulated provider | 2 s; backoff 100, 200, 400, then 500 ms | Our own simulator (`sim.SeedSettle`, knob `Profile.VisibilityDelay`). Not a statement about any real provider. |
| Microsoft 365 mail (`m365.SeedSettle`) | 30 s; backoff 1, 2, 4, then 8 s | **EvidenceMesh choice, not a Microsoft statement.** No Microsoft Graph page found states how soon a created message can be read back by ID (pages read 2026-12-16, cited in docs/providers/m365-mail.md §7a). UNVERIFIED that 30 s suffices. |
| Gmail (`gmail.SeedSettle`) | 30 s; backoff 1, 2, 4, then 8 s | **EvidenceMesh choice, not a Google statement.** The messages.get and messages.insert pages (read 2026-12-16) state no read-after-insert delay. UNVERIFIED that 30 s suffices. |
| Slack (`slack.SeedSettle`) | 30 s; backoff 1, 2, 4, then 8 s | **EvidenceMesh choice, not a Slack statement.** The conversations.history, conversations.replies and retrieving-messages pages (read 2026-12-16) state no read-after-post delay. UNVERIFIED that 30 s suffices. |

A window that is our own choice is recorded as such in its `source`, which ships in the signed
plan. It cannot make a run PASS or FAIL by itself: a longer window only gives an item more time
to be proven, and an item still unreadable at the deadline makes the run SEED_INCOMPLETE.

**What it proves**, for each seeded item, at the time of the read:

- the item exists under the provider ID recorded when it was planted;
- its identity fields declared by the read path (`compared`) match the ground truth. On the
  simulator: kind, container, parent (for replies) and deletion state. Microsoft 365: folder and
  kind. Gmail: fixture label, trashed state and kind (no parent: the minimal read has no headers).
  Slack: channel, kind and thread parent.

**Deleted items a provider does not show** (rule set `rs-1.6.0`). Some providers do not return a
deleted item through any read: Slack documents that a deleted message "will no longer return in
history calls", and where a Microsoft Graph `DELETE` puts a message is not documented. Their
catalogues declare deleted items not visible (`deletedVisible: false`), which reconciliation
already uses (a deleted item is expected absent). No read could prove such an item as planted, so
from `rs-1.6.0` the seed check does not require it: it is listed in `seedCheck.notObservable`
(and `stabilityCheck.notObservable`) with that reason instead of counting as not proven. Only
items that are deleted *and* of a kind the catalogue declares not visible are exempt; every other
item must still be read back. Under earlier rule sets such a run would be SEED_INCOMPLETE, and a
pack sealed under an earlier rule set that lists `notObservable` is rejected by the verifier.

**What it does not prove:**

1. **Content.** Field values, attachments, reactions and versions are not compared here. That is
   what reconciliation tests; a content difference is a finding, not SEED_INCOMPLETE.
2. **Child objects.** Attachments, versions and reactions are not read back one by one.
3. **That the read path is independent of every provider change.** A direct read by ID and a
   listing are different paths, but a provider change could affect both. Seed verification
   tells "the data is gone" apart from "the listing misses it" only as far as the two paths differ.
4. **State between the read-back and the collection.** The read-back happens just before
   collection; a change in the seconds between the two is not covered.
5. **Settle windows beyond the documented one.** An item that becomes readable only after the
   pre-registered window is reported as not proven (SEED_INCOMPLETE), even if the provider would
   have returned it later. A window is only as good as its source: for the simulator it is our own
   design, and for Microsoft 365, Gmail and Slack it is our own choice too, because none of them
   documents a read-after-write delay (UNVERIFIED until checked against live tenants). Round times are the engine's own clock,
   recorded like the collection start and end times, not time-stamped by a third party.
6. **Real providers.** Microsoft 365 mail, Gmail and Slack implement seed verification since
   2026-12-16, tested only against contract fakes so far, not against live tenants. Packs made
   before that carry no `seedCheck` and their plans do not pre-register one.
7. **Deleted items a provider does not show.** They are listed as `notObservable`, not proven
   (see above): the run shows that they were not read, never that they are still deleted.

**Conservative choices** (where the PRD leaves the detail open):

- The window is counted from the start of the read-back, not from the seeding time, so an item
  always gets the full window; a really lost item costs one window of waiting per run.
- Items with no provider ID recorded are never re-read (no round could change them).

- Anything short of a successful read is *not proven*: a 404, a 5xx after retries, a malformed
  response, a read of a different ID, or no provider ID recorded at seed time.
- When the plan pre-registers seed verification (`plan.seedVerification`) and no read-back is
  recorded, every seeded item counts as not proven. Removing the read-back from a pack therefore
  cannot turn a SEED_INCOMPLETE run into a FAIL or PASS (test `TestStrippedReadBackIsCaught`).
- The run still collects and reconciles. Its findings are kept in the pack (never dropped), but
  the verdict is SEED_INCOMPLETE whatever they say.
- A transport error that stops the read-back altogether (no HTTP response) fails the run with an
  error instead of producing a verdict; the scheduler records it as a `failed` gap.

## 3b. Stability re-read: what it proves and what it does not

PRD FR-SEED-05: "before a drift is confirmed, the seeded item MUST be re-read via a second path
(e.g. direct GET by captured ID)", and an item the collection missed that is "also absent on direct
read" is labelled `tenant-instability-suspected` and "not confirmed as provider drift until
resolved by re-seed".

**What is done.** After collection and reconciliation, the engine takes every COMP-001 finding
(missing item) that is not covered by a documented limitation and reads those items back again
through the seed verifier's direct read by ID (`collection.stabilityReadBack`; pre-registered as
`plan.stabilityReRead`). `reconcile.CheckStability` compares the reads with the ground truth like
the seed check (identity fields only) and records `results.stabilityCheck`. The set of items to
re-read comes from the deterministic findings, so the verifier derives the same set (V14).

- Every missed item still present as planted: the collection, not the tenant, lost it. The
  verdict is unchanged (normally FAIL), and the run's ledger entry lists the items
  (`stabilityVerified`); COMP-001 drift events on them carry `stabilityVerified`.
- Any missed item absent or changed on the re-read: `stabilityCheck.label` is
  `tenant-instability-suspected` and the verdict is **SEED_INCOMPLETE**. Like any SEED_INCOMPLETE
  run, it neither advances nor resets drift state, and the `seed-incomplete` ops alert names the
  items as tenant instability. The issue cannot be confirmed by that run; a later run (on the
  simulator every scheduled run re-seeds) must read the item back first.
- A pre-registered re-read that is not recorded leaves the missed items unproven (SEED_INCOMPLETE),
  so removing the re-read from a pack cannot turn a SEED_INCOMPLETE run into a FAIL
  (`TestStrippedStabilityReReadIsCaught`).

**What it does not prove:**

1. **Other rules.** Only COMP-001 (a missing item) triggers a re-read, as the PRD says. Missing
   children (COMP-004), wrong content and the other rules are not re-read.
2. **Independence of the two paths.** As for seed verification (§3a, point 3).
3. **The moment of collection.** The re-read happens after collection. An item that was absent
   during collection and back again by the re-read reads as present, so the miss is attributed
   to the collection.
4. **Providers without seed verification.** Their plans pre-register no re-read; their COMP-001
   drift is confirmed without one and their events carry no `stabilityVerified`. Every provider
   EvidenceMesh ships implements it since 2026-12-16; this applies to packs made before that.
5. **Re-seeding.** The engine does not re-seed by itself. The scheduled simulator runs seed a
   fresh tenant every run; for a long-lived tenant the operator re-seeds after the alert.

## 3c. Silent-cap probes: what they show and what they do not

PRD F-FIX-04 / FR-FIX-05: "Every documented silent cap in the known-limitations registry MUST
have a probe fixture that crosses it", with "item counts at cap−1, cap, cap+1".

**What is done.** Each documented count cap (at most N items per page or per listing) is a
registry entry of type `cap` with its source, access date and anything `UNVERIFIED`
(`LIMITATIONS.md`). Its probe fixture seeds cap−1, cap and cap+1 items into three containers.
The probe collects them like any other fixture set and applies one deterministic count check per
container: the collection must return exactly what the cap documents — every item for a `page`
cap (the rest behind a continuation), the first N for a `listing` cap — and every item not
returned must be a COMP-001 finding, with no other finding about the container. A silent cap is
the case where items are missing and nothing in the response says so; only this count against
ground truth shows it. On the simulator (`emctl probe caps`), under the behaviour whose 25-item
cap the registry documents, the 24- and 25-item channels return everything and the 26-item
channel returns 25 with one COMP-001 finding, classed `expected` (below), so the probe run is
PASS; with the cap absent the probe reports that the cap+1 channel returned more than documented;
with the cap moved to 24 it reports a shortfall at the cap itself, which fails the run.

**Expected classification (PRD FR-ENG-04, rule set `rs-1.4.0`).** "A finding matching a
known-limitations registry entry MUST be classed `expected`, MUST NOT fail the run, and MUST be
listed in the pack's limitations section with the source link." A `listing` cap generates one
known limitation (rule COMP-001, the cap's kind, source and access date, and the cap's number N as
`beyondListingPosition`). The plan registers it, before collection, when the run's collector
sends the capped request (on the simulator: when the run is under the behaviour that has the
cap); a `page` cap generates none, because the rest must come on later pages. The engine then
classes a COMP-001 finding `expected` only for an item the cap documents as not returned:

- where the provider documents the listing order, an item at position N or later in that order
  (for a 25-item cap, the 26th item and after). An item missing before the cap is **never**
  covered and still fails the run, even when the number returned equals the cap;
- where the order is not documented (M365 mail), which N items come back is unknown, so the items
  not returned are covered only when the collection returned exactly N; if it returned fewer,
  none is covered.

The covered finding stays in the signed results with its annotations (the limitation's reason and
source, and where the item sits in the listing). It is listed under "Findings covered by documented
limitations" in the run report, and the plan's limitation is listed with its scope and source in
the limitations section of the run and period reports. It does not count against an acceptance
criterion and is not re-read by the stability re-read. Under rule sets before `rs-1.4.0` a cap
reclassifies nothing, and a pack of those rule sets that carries one fails verification (V10).
Under `rs-1.4.0` the probe check also requires every item not returned to be classed `expected`
under the cap, so the right count with the wrong item missing is reported as a difference.

**What it does not show:**

1. **Live behaviour.** No provider probe has run against a live tenant yet. Every provider cap
   is as documented on the access date, not as observed.
2. **Caps without a collector.** The Graph delta `$filter` (5,000) and `$search` (1,000) probes
   are defined but cannot run: no collector of this build sends those requests.
3. **That the cap is still the documented number.** An `expected` finding means the item sits
   beyond the cap *as documented on the access date*. If a provider raises its cap, the plan
   still registers the old number until the registry changes; items then simply come back. If it
   lowers the cap, the items below the documented number are findings and the run fails.
4. **Which item is cut, where the order is undocumented.** Where the provider documents its
   listing order, the rule names which items are beyond the cap. Where it does not (M365 mail),
   only the count is checked: any N returned items satisfy the cap, and COMP-001 names the ones
   not returned. Missing data behind a documented cap is still missing data: an `expected` finding
   tells the reader that the collection method, used this way, does not return those items.
5. **Caps not in the registry.** Caps on kinds without a catalogue yet (Teams, OneDrive, Drive,
   Vault) and size caps on text are listed in the provider documents and not probed.

## 3d. Dual official-path runs: what they show and what they do not

Comparing two independent ways of reading the same data is an established check in forensics:
FSNView runs several file-system parsers on one image and diffs their output, and differences
"immediately note bugs in at least one of the tools" (Nelson, Steggall and Long 2014,
`docs/research/03-prior-art.md` [S22]). Examiners also re-collect with a second tool; its weakness
is that two tools on the same API inherit the same provider limits (`docs/research/04-competition.md`
§ "Dual-tool verification", Metaspike documentation [S4]). What a known-answer test adds is the
ground truth: both paths are checked against it, not only against each other. A dual-path run does
this inside one known-answer test (PRD F-REC-04, FR-REC-05; ADR-0017; rule set `rs-1.5.0`):

1. The signed plan pre-registers a **second official path** (`plan.pathB`) to the same containers,
   before collection: same provider, evidence type, containers and deleted-item setting, another
   method (simulator: listing and export; Gmail: `format=full` and `format=raw`).
2. Both paths are collected in the same run. **Each is reconciled against the same ground truth**
   by the same rules; each finding names its path (`A` or `B`), and each path has its own verdict.
3. The two paths are then **compared with each other**: XPATH-001 when an item or child object in
   scope is returned by one path and not the other (unless the miss is covered by a documented
   limitation), XPATH-002 when an item both return has a different value for a compared field.
4. The run's verdict is the worst of path A's, path B's and the comparison's (FAIL, then
   INCONCLUSIVE, WARN, PASS); SEED_INCOMPLETE still takes precedence. The report, `emverify` and
   the API show every path's result and the comparison separately.

**What it shows:** which of two documented paths lost or changed what, measured against the same
seeded truth, in one signed and time-stamped run. A loss on one path is a finding on that path
*and* a cross-path disagreement; a value both paths get wrong in the same way is a finding on
each path but no disagreement.

**What it does not show:**

1. **Paths that need licences or tenants we do not have.** Purview eDiscovery export (E5), Google
   Vault export and Slack workspace export are not built: they need licensed live tenants
   (`docs/product/GAP_AUDIT.md` §5).
2. **Live agreement.** The Gmail pair is tested only against the contract fake; whether the live
   service returns the same messages and values through both formats is UNVERIFIED
   (`docs/providers/gmail-messages.md` §9).
3. **Which path is right when both are wrong.** The comparison says only that the paths differ;
   the ground truth decides which one is wrong.
4. **Listing caps per path.** A dual-path plan registers no listing cap (a limitation names no
   collection method), so a dual-path run is not combined with a cap probe.

## 3e. Plan before seed and plan versions: what they prove and what they do not

From rule set `rs-1.8.0` (ADR-0026) the plan is pre-registered before any write to the tenant,
and each stream's plan carries a version.

**What it proves (check V23).**
- The test definition existed before the time in its RFC 3161 token (RFC 3161 §1: a time-stamp
  supports "proof that a datum existed before a particular time",
  https://www.rfc-editor.org/rfc/rfc3161.txt, accessed 2026-12-18). The definition covers the
  expected items (without provider IDs or server-assigned values), the seed plan, the recipe,
  the rule set, the limitations, the verdict policy and the acceptance-criteria rules.
- That time is not after the seed record's time-stamp, which was made after seeding ended.
- The seeded dataset is the one the pre-registration expected, item by item (the
  expected-ground-truth commitment), and the seed record changed nothing that the
  pre-registration fixed.

**What it does not prove.**
- That no seed request was sent before the pre-registration. The time of the first seed request
  is the publisher's own clock. A publisher could seed, discard the result and seed again; the
  expectations would still be the pre-registered ones, so this cannot move the goalposts, but it
  is not excluded cryptographically. Provider creation times in the raw seeding responses are
  independent corroboration where the provider records them; using provider audit logs is an open
  question (OPEN_QUESTIONS 39).
- That the pre-registered criteria are adequate for your purpose, or that a pre-registration
  made by the tool's publisher counts as your own "established in advance" for your accreditation
  (OPEN_QUESTIONS 38). That judgement is yours.

**Plan versions.** A stream's first plan is `1.0.0`. A changed subject (fixture, seed plan,
expected items, recipe, second path) is the next MAJOR version; a changed judgement alone (rule
set, limitations, criteria rules or requirement profile, seed verification) the next MINOR. Each
new version names the definition it supersedes, and the drift ledger refuses a broken chain.
FSR Code 24.3.7 says "If a method is amended during validation, then the validation is invalid"
(quoted in `docs/research/01-standards-validation.md`, accessed 2026-12-15). So a plan change is a
boundary for drift: confirmation counts restart, an issue confirmed under the old plan must be
confirmed again under the new one, every drift event of that run is flagged with the change, and
period packs list every plan change. The run record's drift transitions in the signed manifest
name the plan change too (`manifest.drift.planChanged`), and a period pack checks them against the
ledger (P13). Runs under different plans are never compared silently. Packs from the older
seed-then-plan flow (`emctl probe`, the defect library) name `rs-1.7.0`: they carry the run record
but no pre-registration, so V23 does not apply to them.

## 4. How we test the tester (error rates)

A test that never fails proves nothing. We measure the detection ability of the engine itself,
using two suites that run on every code change:

- **Seeded defect suite** (`emctl defects`). It applies 21 item-level defects (dropped items,
  truncated bodies, flattened edit history, lost attachments, shifted timestamps, wrong deletion
  state, broken threads, changed IDs, duplicated items, …) and transport-level defects (truncated
  pagination, the first item of each page dropped, a pagination loop that the collector must
  refuse with an error rather than loop or double-count). Each defect is applied repeatedly, with
  deterministic random choices, to correct collections. It also applies **control** changes that
  must *not* raise findings (line-ending changes in normalised text, re-ordering of unordered items, an unrelated new field, throttling bursts with and without a `Retry-After` header, a transient server error).
- **Provider-change suite.** The simulated provider is switched, after seeding, to behaviours a
  real provider might ship: the edit flag removed, edit history removed, reactions dropped, deleted
  items hidden, an off-by-one error at page boundaries, truncated bodies, a time-zone offset bug,
  reduced timestamp precision, and a page-size cap.

Seed verification has its own tests: items readable only 1 s after they were written
(`--drift visibility-lag-within-settle`) are waited for inside the 2 s settle window and scored
as usual, while items readable later than the window (`visibility-lag-beyond-settle`) give
SEED_INCOMPLETE, with an exact boundary test on a fake clock; seeded items lost during collection
(`seed-item-lost-during-collection`) are labelled tenant-instability-suspected by the stability
re-read (SEED_INCOMPLETE), while items a provider regression drops from the listing
(`page-off-by-one`) are found present on the re-read and stay FAIL; a seeded item lost from the
simulated tenant after seeding
(`emctl demo --drift seed-item-lost`) gives SEED_INCOMPLETE naming that item, never FAIL; with
every item present, seed verification is complete under each provider-change profile tested
(baseline, edit flag removed, reactions dropped, deleted items hidden, body truncated, time-zone
shift), so provider changes stay FAIL and are not mistaken for lost seed data.

Current results (rule set rs-1.0.0, simulated provider, 3 fixture sets, 279 top-level items):

| Measure | Result |
|---|---|
| Injected defect instances detected | **672 / 672 (100.00%)** |
| Control false alarms | **0 / 39** |
| Clean repeated runs with any finding | **0 / 30** |
| Provider behaviour changes detected with the expected rule and verdict | **9 / 9** (page-size cap correctly PASSes) |

These figures describe the **engine against a simulated provider**. They are not a claim about
any real provider. Results against real provider test tenants will be published per provider
once those tenants run (`docs/STATUS.md`).

## 5. What a PASS does **not** show

Read these limits alongside any result:

1. **Scope.** Only the evidence types, fields, lifecycle events and comparison modes declared in
   the fixture were tested. Anything not declared was not tested.
2. **Configuration.** The result applies to the recorded configuration (API version, recipe,
   tenant settings, licence tier, collector version and build). FSR Code 97.4.10: methods "are
   validated to a specific configuration". Tenant licence SKUs and region are not yet read from
   the tenant: until live tenants exist they are only what the operator records in the tenant
   settings.
3. **Synthetic tenants.** Our tenants hold only synthetic data, at a smaller scale than real
   tenants. Behaviour that depends on volume, age of data, licence tier or tenant-specific policy
   may differ.
4. **Time.** A result describes the period of the run. Providers can change behaviour at any
   time, which is why tests repeat. The plan and manifest time-stamps bound when the test ran.
5. **Known limitations.** Documented provider limits are listed in each plan and classed as
   `expected`, not hidden. The versioned registry and its rules are in `LIMITATIONS.md`, with
   the documented count caps and their probes (§3c). An item beyond a documented listing cap is
   such a finding: it was not collected, and the PASS does not say otherwise. A PASS with known limitations is still a PASS *only within them*.
6. **Seeding honesty.** The publisher seeds the tenant. Raw seeding responses are in the pack, and
   so are the raw seed read-back responses taken just before collection (§3a) and the stability
   re-read responses taken after it (§3b), so a reviewer can
   check that the tenant held what the ground truth says. The methodology and rules
   are public.
7. **Least privilege is shown, not enforced, by a test.** A pack without `SCOPE_EXCESS` shows
   that the observed grants matched the declaration; it says nothing about roles whose grants were
   not observable (all of M365, and any Slack role that made no call during the run).
8. **Not legal advice.** Whether a result supports a particular use in a particular case is for
   the recipient and, where relevant, the court.

## 6. Mapping to common validation records

| Requirement | Where it is met |
|---|---|
| Acceptance criteria fixed in advance (FSR Code 24.8.1) | Signed, time-stamped plan (V05, V07), with one explicit criterion per assertion (`plan.assertionCriteria`); from `rs-1.8.0` the definition and criteria rules are pre-registered before seeding (V23, §3e) |
| Method not amended during validation (FSR Code 24.3.7) | Plan versions with a supersedes chain; drift is not compared across a plan change (§3e) |
| Assessment of compliance with acceptance criteria (FSR Code 24.3.8 h; PRD clause map FSR Code 24.12.2 i) | Manifest `criteriaAssessment`, met / not met per criterion, recomputed by V20; run report sections C and E |
| Raw data available for inspection (FSR Code 24.12.1–24.12.2) | `captures/`, `ground-truth.json`, `collection.json` |
| Specific configuration (FSR Code 97.4.10) | Manifest `configuration`, `versions`, `recipe` |
| Testing at time of use for cloud tools (SWGDE 18-Q-001 v2.1 §5.1.2.4) | Scheduled runs; pack time-stamps |
| Records kept 30 years after last use (FSR Code 24.10) | Offline-verifiable format built on published standards; archive time-stamp renewals before TSA certificates expire (ADR-0022, V21/P12) |
| Performance characteristics of the method (ISO/IEC 17025 7.2.2.4 c) | Period Validation Evidence Report, section I; formulas in §8 |

## 7. Change control

The rule set, fixture language and pack format are versioned. Any change that could alter a
verdict gets a new rule-set version; a change to the rule catalogue text also gets a new
rule-catalogue hash (`rs-1.1.0` and `rs-1.2.0` changed the verdict policy, `rs-1.3.0` the finding content and `rs-1.4.0` the
classification under documented listing caps, not the catalogue, so they kept the `rs-1.0.0` hash;
`rs-1.5.0` added the rules XPATH-001 and XPATH-002, so it has a new catalogue hash; `rs-1.6.0`
changed only which seeded items the seed check requires, so it keeps the `rs-1.5.0` hash;
`rs-1.7.0` adds the run record to the manifest and changes no finding or verdict, and `rs-1.8.0`
changes only when the plan is fixed, so both keep it too). Every released rule set stays in the verifier: a pack's results are recomputed
under the rule set the pack names, never a newer one, so older packs remain verifiable
(`emverify --rule-sets` lists the rule sets a verifier has; EVIDENCE_PACK_SPEC §10). A pack naming
a rule set the verifier does not have fails verification with that reason; it never passes.
The derivation and assessment of per-assertion acceptance criteria are versioned separately
(`ac-1.0.0`; `ac-1.1.0` adds the cross-path criteria of dual-path plans); adding them changed no
rule set, result or verdict.
Changes are listed in `CHANGELOG.md`.

## 8. Performance characteristics over a period

The period Validation Evidence Report (`emctl report --period`, section I) gives each test stream
two kinds of **descriptive test statistics** over the runs of the period (PRD FR-ENG-08;
ISO/IEC 17025 7.2.2.4 c lists "determination of the performance characteristics of the method"
among the validation records). They describe what the tests observed. They are **not** a
statement that any method is fit for a purpose, and EvidenceMesh sets no threshold for them.

Every input comes from the verified period pack: the index (P02–P06) and the run manifests
(P08), whose results the verifier recomputed (V14). The computation uses integers only, visits
runs in ledger order and has no randomness, so the same pack always gives the same figures.

**Definitions** for one stream *S* and the pack's period [*from*, *to*]:

| Symbol | Definition |
|---|---|
| *R* | The runs of *S* in the period pack (manifest time-stamp in [*from*, *to*]). |
| *C*, *N* | *C* = the runs in *R* whose verdict is PASS, WARN or FAIL (not INCONCLUSIVE or SEED_INCOMPLETE); *N* = \|*C*\|. An INCONCLUSIVE run had degraded transport and a SEED_INCOMPLETE run's ground truth was not proven intact (§3a), so neither result says anything about the provider; both are listed under anomalies instead. |
| *E*(r), *M*(r) | `results.stats.expectedItems` and `matchedItems` of run r: expected items, and expected items that were returned and identified (by provider ID or marker). Whether an item kept its meaning is measured by the findings, not here. |
| *Ec*(r), *Mc*(r) | `expectedChildren` and `matchedChildren`: child objects (attachments, reactions, …) of the items that were returned, and those of them that were returned. |
| *F*(r) | The set of finding signatures (`rule\|container\|key\|childKey\|field`) of run r, leaving out findings classed `expected` (documented limitations) or `transport`. This is the set the drift tracker uses. |

**Formulas**

- Item completeness = Σ<sub>r∈C</sub> *M*(r) / Σ<sub>r∈C</sub> *E*(r).
- Child-object completeness = Σ<sub>r∈C</sub> *Mc*(r) / Σ<sub>r∈C</sub> *Ec*(r).
- For each distinct set *X* among {*F*(r) : r ∈ *C*}: count(*X*) = \|{r ∈ *C* : *F*(r) = *X*}\|.
  The **reference set** *X\** is the set with the largest count; when several sets share the
  largest count, it is the one whose first run comes earliest in ledger order.
- Repeatability = count(*X\**) / *N*.

**Display.** A ratio *a*/*b* is shown as the percentage ⌊10000·*a*/*b*⌋ / 100 with two decimals,
next to *a* and *b*. It is truncated, never rounded up, so a rate below 100% is never shown as
100.00%. A ratio with *b* = 0 is shown as "–". When *N* = 0 the stream's figures are "not
computed". *N*, the number of runs and the period are always stated.

**Worked example** (also a unit test, `internal/report/periodsections_test.go`): a stream has four
runs. Runs 1 and 4 PASS with no findings and 10 of 10 items; run 2 FAILs with 9 of 10 items and
the finding `COMP-001|c|a||`; run 3 is INCONCLUSIVE. Child objects: 4 of 4, 3 of 4, 3 of 3.
Then *N* = 3; item completeness = 29/30 = **96.66%**; child-object completeness = 10/11 =
**90.90%**; the sets are {} twice and {`COMP-001|c|a||`} once, so *X\** = {} and repeatability =
2/3 = **66.66%**.

**How to read them.**

1. Repeatability measures how consistent the results were, not whether they were correct. A
   stream that misses the same item in every run has 100% repeatability and less than 100%
   completeness.
2. A small *N* says little. The figures cover only the period, the configurations and the
   synthetic tenant of these runs (§5).
3. Completeness is a recall-style figure for presence only. The findings and verdicts (§3) show
   whether returned items kept their meaning.

The same report lists **flaky signatures** with their presence pattern: one character per
conclusive run of the stream in the period, oldest first, `X` when the signature was present and
`-` when it was absent, with the number of changes between neighbouring runs ("flips").
