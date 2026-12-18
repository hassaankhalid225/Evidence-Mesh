# Verifying an EvidenceMesh Validation Evidence Pack

_Status: normative for pack format v1 (`run-manifest/v1`, `test-plan/v1`, released rule sets
`rs-1.0.0`, `rs-1.1.0`, `rs-1.2.0`, `rs-1.3.0`, `rs-1.4.0`, `rs-1.5.0` and `rs-1.6.0`; archive
timestamp statements `archive-timestamp/v1`).
Reference implementation: `internal/evidence/verify.go`, CLI `emverify`._

This document lets anyone check a pack **without EvidenceMesh software, without network access
and without trusting EvidenceMesh's servers**. FSR Code 24.10 asks that validation records be kept
for 30 years after last use. So the procedure uses only published, stable standards that any
competent engineer can re-implement:

| Building block | Standard |
|---|---|
| Canonical JSON | RFC 8785 (JCS), restricted to integers (no floating-point numbers appear in packs) |
| Signature | Ed25519 (RFC 8032) inside a DSSE v1 envelope |
| Hash | SHA-256 (FIPS 180-4) |
| Merkle tree | RFC 6962 §2.1 (leaf hash `SHA-256(0x00 ‖ leaf)`, node hash `SHA-256(0x01 ‖ left ‖ right)`) |
| Trusted time | RFC 3161 time-stamp token (CMS SignedData, RFC 5652) |

The exact field-by-field format is in `docs/architecture/EVIDENCE_PACK_SPEC.md`.

## What verification proves — and what it does not

A pack that verifies proves:

1. The plan (expectations, method, acceptance criteria) was **signed and time-stamped before**
   the results were signed (pre-registration, FSR Code 24.8.1).
2. Nothing in the pack changed after signing: ground truth, collected records, every raw
   provider response, and the results.
3. The recorded test result is **exactly what the published rules produce** from the recorded
   ground truth and collection. The verifier recomputes it and does not trust the publisher's own claim.
4. When the plan pre-registers per-assertion acceptance criteria, the recorded met / not-met
   assessment of each criterion is exactly what the published assessment rules give for those
   criteria and the recomputed results (V20).
5. Under rule set `rs-1.8.0` and later: the test definition, including the expected ground truth
   and the rules results are judged by, was **signed and time-stamped before the first seed
   request**, and the seeded ground truth is the one it expected (V23, ADR-0026). The first seed
   request time is the publisher's own clock; see the V23 limits below.

It does **not** prove that a method is valid or fit for a particular case. That judgement belongs
to the recipient's own validation or verification process. FSR-G-218 §8.2.1 says: "A statement
from a third party that the method is valid is not an acceptable alternative." It also does not
prove that the publisher seeded the tenant honestly beyond what the raw captures show. The
mitigations are a public methodology, independent time-stamping and the raw seeding responses
(`ground-truth.json` → `log`, plus `captures/`).

## Inputs you need

- The pack directory, or a ZIP archive of it (for example `<runId>.zip` downloaded from the web
  app). See "Verifying a ZIP archive" below.
- **The publisher's public key, obtained independently** (for example from the publisher's
  website, contract, or a key published out of band). A pack ships its own key in `keys/`, but a
  key taken from inside the pack proves integrity only, not authorship. If the publisher rotates
  keys, obtain its **root key** (the first key of its key history); the history shipped in the
  pack then links the root key to the key that signed the pack.
- **Optional, recommended: the publisher's current key history** (`history.jsonl`), obtained
  independently. It takes precedence over the copy in the pack, so a revocation published after
  the pack was made is taken into account.
- **A trusted RFC 3161 TSA root certificate.** Packs made in development use a local TSA whose
  root is shipped as `tsa/tsa-root.pem`. That root proves nothing about time to a third party.

## Procedure

Run every check. Do not stop at the first failure, and report each check's outcome. The check IDs
match `emverify` output: V01–V20, V21 (archive timestamp chain, only for a renewed pack), V22
(run record, rule set `rs-1.7.0` and later; earlier packs show it as "not applicable") and V23 (plan
precedes seed, rule set `rs-1.8.0` and later).

**V01 Publisher key.** Each file `keys/<id>.pub.pem` must be a PEM `PUBLIC KEY` (PKIX) holding
an Ed25519 key, and `<id>` must equal the lowercase hex SHA-256 of the raw 32-byte public key. If
you have no independent key, you may use these keys, but record a warning.

**V02 / V03 Signatures.** Parse `plan.dsse.json` and `manifest.dsse.json`:
`{"payloadType", "payload" (base64), "signatures": [{"keyid", "sig" (base64)}]}`.
- `payloadType` must be exactly
  - plan: `application/vnd.evidencemesh.test-plan+json; version=1`
  - manifest: `application/vnd.evidencemesh.run-manifest+json; version=1`
- Compute `PAE = "DSSEv1 " + len(type) + " " + type + " " + len(payload) + " " + payload`, where lengths are ASCII
  decimal byte counts and `payload` is the base64-decoded bytes.
- A signature is valid if its `keyid` names a trusted key and `Ed25519.Verify(key, PAE, sig)`
  holds.
- **Digest statement form.** A key held in a KMS may only sign small messages, so a large plan or
  manifest can be signed this way. (A key in AWS KMS signs plain Ed25519, ADR-0020: you verify
  its signatures exactly like any other; nothing in this procedure depends on AWS.) The envelope's `payloadType` is then
  `application/vnd.evidencemesh.digest-statement+json; version=1`, and its payload is the canonical
  JSON `{"file","payloadType","sha256","size"}`. Verify that signature exactly as above. Then:
  - the statement's `payloadType` must be the expected type;
  - `file` must be a plain relative path inside the pack (`plan.json` or `manifest.json`);
  - that file's byte length and SHA-256 must equal `size` and `sha256`.

  The file's bytes are then the payload. See `EVIDENCE_PACK_SPEC.md` §4.4.
- The payload must be canonical: re-canonicalising it with RFC 8785 must give identical bytes.

**V04 TSA trust.** Decide which TSA roots you trust. If `tsa/tsa-root.pem` is present it must
parse. Using it is acceptable only with a recorded warning.

**V05 / V06 Time-stamps.** For `plan.tsr` and `manifest.tsr` (DER RFC 3161 `TimeStampToken`):
- The CMS SignedData signature must verify, with exactly one signer whose certificate is embedded.
- `messageImprint` must use SHA-256, and its value must equal `SHA-256(sig)`, where `sig` is the raw
  bytes of the **first** signature in the matching envelope.
- The signer certificate (the one identified by the SignerInfo, not just any certificate in the
  token) must carry the time-stamping extended key usage. It must also chain to a trusted root, checked at `genTime`.

**V07 Order.** `genTime(plan) ≤ genTime(manifest)`. Equality is allowed because TSA times can
have one-second resolution and a short run can finish within that second. The ordering this proves
is "plan no later than results", not "plan before collection started". See the limitations below.

**V08 Plan reference.** `manifest.planPayloadSha256` = hex SHA-256 of the plan payload bytes.

**V09 Method unchanged.** In plan and manifest, `fixture`, `groundTruthRoot`,
`groundTruthSha256` and `recipe` must be equal, and `plan.ruleSet` must equal
`manifest.versions.ruleSet`. The full ground-truth file hash matters. Besides the items, it covers
the comparison catalogue (what the provider is declared to expose) and the seeding log, and none of
these may change after the plan. In a dual-path run (`rs-1.5.0`), `plan.pathB` must also be present
and equal `manifest.pathB.recipe`: the second path is the one pre-registered.

**V10 Rule set.** Results are always recomputed (V14) under the rule set the pack names in
`plan.ruleSet`, never under a newer one. A verifier keeps every released rule set; the reference
verifier lists its own with `emverify --rule-sets` (registry: `internal/reconcile/rulesets.go`).
Check that:
- `plan.ruleSet` is a released rule set you have. If it is not, verification **fails** with the
  reason: either the rule set is newer than your verifier (use a verifier release that lists it),
  or it is not a released rule set at all. Do not recompute under another rule set instead.
- `plan.ruleCatalogueHash` equals that rule set's catalogue hash: SHA-256 of the canonical JSON of
  its rule catalogue. A re-implementer publishes the catalogues they implemented.
- nothing in the pack contradicts the rule set: the shown verdict is one the rule set can give,
  `results.ruleSet` equals `plan.ruleSet`; under a rule set without seed verification there is
  no `plan.seedVerification`, no `results.seedCheck` and no `collection.json` → `seedReadBack`;
  under a rule set without the settle window there is no `plan.seedSettle` and no settle record
  in the read-back (`seedReadBack.settle`, per-read `round`, `readAt`, `earlierCaptureRefs`);
  under a rule set without the stability re-read there is no `plan.stabilityReRead`, no
  `results.stabilityCheck` and no `collection.json` → `stabilityReadBack`; under a rule set
  without finding evidence links no finding in `results.findings` has a `category` or `requests`;
  under a rule set without listing caps (before `rs-1.4.0`) no `plan.limitations` entry has a
  `beyondListingPosition` or an `accessDate`; under a rule set without dual-path reconciliation
  (before `rs-1.5.0`) there is no `plan.pathB`, no `manifest.pathB`, no `collection.json` →
  `pathB`, no `results.paths` or `results.crossPath`, and no finding has a `path`. Under any rule
  set, a `beyondListingPosition` is never negative, and a listing cap names rule `COMP-001` and no
  field. Under `rs-1.5.0`, `plan.pathB`, `manifest.pathB`, `collection.json` → `pathB`,
  `results.paths` and `results.crossPath` are all present or all absent; when present, path B uses
  the same provider, evidence type, containers and `includeDeleted` as `plan.recipe` with another
  method and name, the plan registers no listing cap, path B's collection carries no seed
  read-back, stability re-read or nested `pathB`, and every finding's `path` is `A` or `B`, or empty
  for an XPATH finding (and only for it). Under a rule set without `DeletedNotObservable` (before
  `rs-1.6.0`) neither `results.seedCheck` nor `results.stabilityCheck` has a `notObservable` list.
  Under a rule set without the run record (before `rs-1.7.0`) there is no
  `plan.limitationsRegistry`, `manifest.versions.limitationsRegistry`, `manifest.seedSettle`,
  `manifest.countsByContainer` (top level or in `manifest.pathB`) or `manifest.drift`, and no recipe
  (`plan.recipe`, `plan.pathB`, `manifest.recipe`) has an `endpoint`, `idType`, `query`,
  `dateRange` or `settleMillis`. A request row's `pageTokenHash` or `apiVersion`, and a
  limitation's `apiPath` or `firstObserved`, are allowed under any rule set: they are collector
  telemetry and registry metadata and change no result.
  Under a rule set without plan-before-seed (before `rs-1.8.0`) there are no `preregistration.*`
  files, no `plan.seedRecord` and no `manifest.planVersion`.

| Rule set | Catalogue hash (`plan.ruleCatalogueHash`) | Verdicts | Semantics |
|---|---|---|---|
| `rs-1.0.0` | `36431f61edcd9ad511b896fa8ad06652af0da68e29ed58615a94cdc7b03f226d` | PASS, WARN, FAIL, INCONCLUSIVE | The 20 rules in `docs/architecture/RULES.md`; the verdict follows from the findings only. A seed read-back, if present, is not part of the method (and makes V10 fail). |
| `rs-1.1.0` | same as `rs-1.0.0` | as `rs-1.0.0`, plus SEED_INCOMPLETE | `rs-1.0.0` plus seed verification (`results.seedCheck`), whose SEED_INCOMPLETE takes precedence over every other verdict (V14 below). The read-back is checked without a settle window. |
| `rs-1.2.0` | same as `rs-1.0.0` | as `rs-1.1.0` | `rs-1.1.0` plus the pre-registered settle window of the seed read-back (`plan.seedSettle`) and the stability re-read of the items the collection missed (`results.stabilityCheck`; absent there: SEED_INCOMPLETE, `tenant-instability-suspected`). |
| `rs-1.3.0` | same as `rs-1.0.0` | as `rs-1.1.0` | `rs-1.2.0` plus evidence links on every finding: its rule's `category` and the request rows (`requests`) and raw capture (`rawRef`) behind it, checked by V18. Verdicts are computed exactly as under `rs-1.2.0`. |
| `rs-1.4.0` | same as `rs-1.0.0` | as `rs-1.1.0` | `rs-1.3.0` plus documented listing caps (PRD FR-ENG-04): a plan limitation with `beyondListingPosition` N classes as `expected` the COMP-001 finding of an item the cap documents as not returned (V14 below), so it does not fail the run; an item missing before the cap still does. |
| `rs-1.5.0` | `72b00a14ef93b72e5e97d33c61a9569c41dd43676019461abd9b0df0cd75f7a1` | as `rs-1.1.0` | `rs-1.4.0` plus dual official-path reconciliation (PRD F-REC-04, FR-REC-05; ADR-0017): when the plan pre-registers a second path (`plan.pathB`), both collections are reconciled against the same ground truth by the same rules (findings tagged `path` `A` or `B`), then compared with each other by the new rules XPATH-001 (presence) and XPATH-002 (values). The verdict is the worst, in the order FAIL, INCONCLUSIVE, WARN, PASS, of path A's, path B's and the cross-path verdict; SEED_INCOMPLETE still takes precedence. A single-path run is computed exactly as under `rs-1.4.0`. |
| `rs-1.6.0` | same as `rs-1.5.0` | as `rs-1.1.0` | `rs-1.5.0` plus seed verification of providers that do not show deleted items: a seeded item that is deleted and of a kind whose catalogue entry (in `ground-truth.json` → `catalogue`) declares deleted items not visible (`observability.deletedVisible: false`) is not required by the seed check or the stability check; it is listed in `notObservable` instead of `missing`. Every other item is checked exactly as under `rs-1.5.0`. |
| `rs-1.7.0` | same as `rs-1.5.0` | as `rs-1.1.0` | `rs-1.6.0` plus the run record (PRD FR-EVD-01 #7, #8, #10, #17; FR-REC-01; FR-ENG-05): the known-limitations registry version, the recipe's declared endpoint, ID type and settle window, the seed settle record and counts per container in the manifest, and the run's drift transitions, checked by V22. Findings, verdicts and `resultHash` are computed exactly as under `rs-1.6.0`. |
| `rs-1.8.0` | same as `rs-1.5.0` | as `rs-1.1.0` | `rs-1.7.0` plus the plan pre-registered before seeding (PRD FR-EVD-02; ADR-0026): the pack carries `preregistration.json`, `.dsse.json` and `.tsr`, `plan.seedRecord` and `manifest.planVersion`, checked by V23. Results and verdicts are computed exactly as under `rs-1.6.0`; the run record is kept (V22). |

The catalogue (the list in `docs/architecture/RULES.md`, generated from
`internal/reconcile/rules.go`) is the same 20 rules for the first five; `rs-1.5.0` adds XPATH-001
and XPATH-002 (22 rules), so its catalogue hash differs; `rs-1.6.0`, `rs-1.7.0` and `rs-1.8.0` keep the `rs-1.5.0` catalogue.

**V11 Ground truth.** `ground-truth.json` must be canonical JSON. Its SHA-256 must equal
`manifest.groundTruthSha256`. The RFC 6962 root over `items` (leaf = canonical JSON of each item,
in file order) must equal `manifest.groundTruthRoot`, and the number of items must equal
`plan.groundTruthItems`.

**V12 Collection.** Same for `collection.json` against `manifest.evidence.collectionSha256`,
`manifest.evidence.collectionRoot` and `manifest.evidence.collectionItems`. In a dual-path run,
`collection.json` → `pathB` and `manifest.pathB` must both be present; the RFC 6962 root of
`pathB.items` must equal `manifest.pathB.collectionRoot`, their number
`manifest.pathB.collectionItems`, the number of `pathB.telemetry.requests` rows
`manifest.pathB.requests`, and `pathB.recipe` must equal `manifest.pathB.recipe`.

**V13 Raw captures.** Every file under `captures/` must sit at `captures/<d[0:2]>/<d>`, where
`<d>` is 64 lowercase hex characters, and its SHA-256 must equal `<d>`. The set of digests must include every `captureRef` in
`ground-truth.json` → `log`, every `captureRef` in `collection.json` → `telemetry.requests`, and
every `rawRef` of collected items and their children, every `captureRef` and
`earlierCaptureRefs` entry in `collection.json` → `seedReadBack.items` (raw seed read-back
responses, every settle round), and every `captureRef` in `stabilityReadBack.items` (raw stability
re-read responses), and, in a dual-path run, every `captureRef` in `pathB.telemetry.requests` and
every `rawRef` of `pathB.items` and their children. The RFC 6962 root over the sorted digests
(leaf = the 32 raw digest bytes) must equal `manifest.evidence.capturesRoot`, and the count must
equal `captureCount`. **No other files may exist in the pack** except the documented ones
(`VERIFY.md` is an unsigned convenience file; `archive-timestamps/NNNN.json` and `.tsr` are
renewals, checked by V21).

**V14 Recompute the results.** Apply the reconciliation rules of the pack's rule set (V10;
`docs/architecture/RULES.md`) to the ground truth and collection, with `plan.limitations`. If V10
found no released rule set, V14 fails: the results are not recomputed. If `plan.baselineSchema` is present,
first compute the current raw-response schema fingerprint from the JSON captures of successful
requests, then pass both to the rules. Under a rule set with seed verification (`rs-1.1.0` and later): if `plan.seedVerification` is present or `collection.json` has a
`seedReadBack`, compute the seed check as specified in `docs/architecture/RULES.md` ("Seed
verification"; a pre-registered check without a read-back leaves every item missing) and put it
in the result as `seedCheck`; under `rs-1.2.0` and later, with `plan.seedSettle`, apply its settle-window
rules too (the read-back's `settle` record must match the plan; a read from a round after the
deadline does not count). Then, under `rs-1.2.0` and later, if `plan.stabilityReRead` is present and there is a COMP-001 finding not covered by a
limitation, or `collection.json` has a `stabilityReadBack`, compute the stability check ("Stability
re-read" in RULES.md) as `stabilityCheck`. If either check is not complete, the verdict is
`SEED_INCOMPLETE` whatever the findings are. Canonicalise the result. Its SHA-256 must equal
`manifest.resultHash`. The SHA-256 of the canonical `manifest.results` (the results a reader sees)
must also equal `manifest.resultHash`, and the recomputed verdict must equal the shown verdict.
Under `rs-1.3.0` and later, give every finding its evidence links as `EVIDENCE_PACK_SPEC.md` §6.1
specifies (`category`, `requests`; for a new STRUCT-001 path, the first successful request whose
response shows it); under earlier rule sets findings have none.
Under `rs-1.4.0` and later, a `plan.limitations` entry with `beyondListingPosition` N (a documented
listing cap) covers a COMP-001 finding of its provider and kind only for an item the cap documents
as not returned: if the kind's catalogue entry in `ground-truth.json` declares a listing order
(`creation`, or none given; `creation-desc`), order the container's items expected present by
their creation order in the seed log (reversed for `creation-desc`); the item is covered when its
0-based position is N or later. If the order is `unspecified`, the items not returned are covered
only when exactly N of the container's n > N expected items were returned. A covered finding gets
class `expected`, severity `info`, the limitation's ID, and the annotations
`known-limitation: <reason> (<source> (accessed <date>))` and `listing-cap: …`
(`EVIDENCE_PACK_SPEC.md` §6.1); COMP-005 page-boundary analysis leaves covered items out. Under
earlier rule sets such an entry covers nothing.
Under `rs-1.5.0`, when the plan pre-registers a second path (`plan.pathB`), reconcile
`collection.json` (path A) and `collection.json` → `pathB` (path B) separately against the same
ground truth with the same rules (path B without the raw-schema baseline), tag each path's
findings with `path` `A` or `B`, then compare the two paths with XPATH-001 and XPATH-002 ("Dual
official-path runs" in RULES.md). The result carries `paths` (each path's recipe, method, verdict
and statistics), `crossPath` (the comparison counts and its own verdict) and every finding of both
paths and the comparison; its top-level `stats` are path A's except `findingsByRule`, which counts
all findings. The verdict is the worst of path A's, path B's and the cross-path verdict (FAIL,
then INCONCLUSIVE, WARN, PASS); one seed check and one stability check (over the COMP-001 items of
either path) serve both paths, and an incomplete one makes the run, both paths and the comparison
`SEED_INCOMPLETE`.
This is the check that catches a validly signed but **false** result.

**V15 Readable copies.** `plan.json` and `manifest.json` must be byte-identical to the signed
payloads.

**V16 Configuration fingerprint.** Recompute `configurationFingerprint` from the manifest fields as
defined in `docs/architecture/EVIDENCE_PACK_SPEC.md` §6. It must equal the recorded value exactly.
The components `scopes`, `build`, `dependencies` and `tsa` are hashed only when the manifest
records `configuration.scopes`, `configuration.build` or `configuration.tsaIdentity`; a pack
without them is checked exactly as before. Then:
1. If `configuration.build` is present, check it is well formed: `goVersion`, `path` and
   `module.path` are set; every `settings[].key` is one of the keys the spec lists and keys are
   in ascending order without repeats; `dependencies` are in ascending `path` order without
   repeats and each has a `version`; `executableSha256` is 64 lowercase hex characters, or empty
   with an `executableNote`. You cannot check from the pack that the binary that ran had this
   digest; to tie the run to a release, compare `executableSha256` with that release's
   `SHA256SUMS` (and rebuild the release if you want to check the binary itself,
   `docs/RELEASING.md`).
2. If `configuration.tsaIdentity` is present, check that its `name` equals the manifest's `tsa`,
   then parse `plan.tsr` (for example `openssl ts -reply -in plan.tsr -token_in -text` for the
   policy, and `openssl pkcs7 -inform DER -in plan.tsr -print_certs` for the certificates), take
   the certificate the token's single SignerInfo identifies, and compare its subject, issuer,
   serial number, the SHA-256 of its DER encoding, and the token's policy OID with the recorded
   values (`openssl x509 -noout -serial -fingerprint -sha256` prints the serial and the SHA-256 in
   upper case, the SHA-256 with colons and the serial with a leading zero where its byte needs
   one; the pack records both in lower case, without colons or leading zeros). Any difference fails the check. If `manifest.tsr` was signed by a
   different certificate, the check passes with a warning: the TSA changed its signing
   certificate between the two stamps.

**V17 Signing key valid at signing time.** Take the key history: the independently obtained one
if you have it, else `keys/history.jsonl` from the pack. Then check it:
1. Each line holds a DSSE envelope (payload type
   `application/vnd.evidencemesh.key-event+json; version=1`, exactly one signature) and an RFC 3161
   token over that signature's bytes from a trusted TSA.
2. Payload *n* has `seq` = *n* and `prevHash` = SHA-256 of payload *n−1* (empty for *n* = 0), and is
   canonical JSON.
3. Event 0 adds the root key, signed by that key, and the root key must be one you supplied.
4. Every other event is signed by a key added earlier, and token times never go backwards.

Then compute each key's validity:
- An event counts only if its signer was valid at the event's token time. A key may always revoke
  itself.
- A key is valid from its `add` event until its `retire` event, and never at or after its
  `compromisedSince`.
- Apply revocations repeatedly until nothing changes, because a revoked key's later events
  (including keys it added) no longer count.

The keys that signed the plan and the manifest must each be valid at the time of their own token
(V05, V06). Specification: `docs/decisions/ADR-0007-publisher-key-history.md`. With no key
history at all, V17 is a warning: rotation and revocation could not be checked.

**V18 Finding evidence links** (rule set `rs-1.3.0` and later; for an earlier rule set V18 passes
as "not applicable", and V10 already failed if any finding carries links). For every finding in `manifest.results.findings`: its `category`
must equal the `category` of its `rule` in the rule catalogue you use (V10); every number in its
`requests` must be the `seq` of a row in `collection.json` → `telemetry.requests`, and that row's
`captureRef`, if it has one, must be a capture in the pack; its `rawRef`, if it has one, must be a
capture in the pack. Which rows a finding links is fixed per rule
(`docs/architecture/EVIDENCE_PACK_SPEC.md` §6.1, `requests`), so your recomputation in V14 already
reproduces the links; V18 states that each one resolves inside the pack, so a reader can go from
any finding to the exact request and raw response behind it (PRD FR-ENG-06). In a dual-path run a
finding with `path` `B` links rows of `collection.json` → `pathB` → `telemetry.requests`; every
other finding links rows of `collection.json` → `telemetry.requests`.

**V19 Scope manifest and SCOPE_EXCESS warnings** (PRD FR-SEED-04). If the manifest has no
`configuration.scopes`, V19 passes as "not recorded". Otherwise: the scope manifest
(`configuration.scopes.manifest`) must list exactly the roles `seed`, `collect`, `verify` in that
order, each role's scopes sorted and unique, each with a reason and a documentation reference
(and an access date for a URL); `granted` must list known roles once each, in that order, with
sorted, unique scopes; and `warnings` must equal what you compute: for each granted role, the
granted scopes that the role does not declare, sorted, as one `SCOPE_EXCESS` entry when there is
at least one. A role granted fewer scopes than declared, or not observed, gives no warning. If the
record is consistent and holds a `SCOPE_EXCESS`, V19 passes **with a warning** that names the role
and the extra scopes: the identities held more than least privilege needs. It is a configuration
warning; it does not change findings or the verdict.

**V20 Acceptance criteria assessed** (PRD FR-EVD-03). If neither `plan.assertionCriteria` nor
`manifest.criteriaAssessment` is present, V20 passes as "not applicable" (packs sealed before
criteria version `ac-1.0.0`, including the committed test packs of `rs-1.0.0` to `rs-1.4.0`). If exactly one of them
is present, V20 fails. Otherwise:
1. The criteria must be well formed: `version` is a criteria version you implement (`ac-1.0.0`,
   `ac-1.1.0`; a cross-path rule XPATH-001 or XPATH-002 may appear only in `ac-1.1.0` criteria of a
   plan with `pathB`); `note` is the fixed purpose-built dataset note; criterion IDs are non-empty and
   unique; each names at least one rule, and every rule is in the catalogue of the pack's rule set
   (V10); `maxFindings` is not negative; `purposeBuilt` is true exactly when `maxFindings` is 0;
   `population` and `unit` are both present or both absent.
2. Recompute the assessment from the criteria and the results you recomputed in V14 (`ac-1.0.0`
   and `ac-1.1.0` assess alike; in a dual-path run the findings of both paths and the cross-path
   findings are assigned the same way;
   when V14 could not recompute because the rule set is unknown, V20 is not run and the pack has
   already failed):
   - Assign each finding to a criterion. A finding of `XPORT-001` (transport) is assigned to none
     and not counted. A finding of a field rule (`MEAN-001`, `MEAN-004`, `TIME-001`, `TIME-002`,
     `CAPT-001`, `FIELD-001`) goes to `AC-FIELD-<kind>.<field>`, where `<kind>` is the kind of the
     ground-truth item whose `key` equals the finding's `key` (or, when the finding has a
     `childKey`, of that item's child with that key) and `<field>` is the finding's `field`. Any
     other finding goes to `AC-<rule>`. The assignment holds only if the criterion exists and lists
     the finding's rule; otherwise the finding is unassigned.
   - Per criterion, `findings` counts its assigned findings whose `class` is not `expected`, and
     `covered` those whose `class` is `expected` (covered by a documented known limitation).
   - If the verdict is `SEED_INCOMPLETE`, every criterion is `not-assessed` and the outcome is
     `not-assessed`. Otherwise a criterion is `met` when `findings` ≤ `maxFindings`, else `not-met`;
     the outcome is `all-met` when no criterion is `not-met` and no finding is unassigned, else
     `not-all-met`.
   - The assessment is `{version, criteriaSha256: SHA-256 of the canonical JSON of
     plan.assertionCriteria, resultHash: manifest.resultHash, outcome, met, notMet, notAssessed,
     unassignedFindings, criteria: [{id, status, findings, covered}] in plan order}`.
3. The canonical JSON of your assessment must equal the canonical JSON of
   `manifest.criteriaAssessment`, byte for byte.

The assessment lies outside `results`, so it changes neither `resultHash` nor the verdict; a
re-signed manifest whose assessment was changed fails only V20. How the criteria are derived (one
per rule, one per compared field, populations from the ground truth and recipe, the optional
customer requirement profile) is described in `docs/architecture/EVIDENCE_PACK_SPEC.md` §5.1; you
need not repeat the derivation, because the criteria themselves are pre-registered in the signed
plan.

**V21 Archive timestamp chain** (only for a pack with an `archive-timestamps/` directory; packs
without one have no V21; ADR-0022, EVIDENCE_PACK_SPEC.md §15). A pack keeper renews a sealed pack
before its TSA certificate expires or an algorithm weakens (`emctl archive renew`). A renewal adds
`archive-timestamps/NNNN.json` (a statement) and `NNNN.tsr` (an RFC 3161 token over it) and
changes nothing else. This follows the Evidence Record idea of RFC 4998 (§1.2, §5.3), not its
ASN.1 syntax. Check:
1. **Layout.** The directory holds only `NNNN.json` and `NNNN.tsr` (four digits), numbered from
   `0001` without gaps, each number with both files.
2. **Pack digest.** List every regular file of the pack outside `archive-timestamps/` as
   `<hex SHA-256 of the file>  <path>` (two spaces, path relative and `/`-separated), one line
   each ending in a newline, sorted by path in byte order; the pack digest is the hex SHA-256 of
   that text and `packFiles` the number of lines. With standard tools, in the pack directory:
   `find . -type f ! -path './archive-timestamps/*' | sed 's|^\./||' | LC_ALL=C sort | xargs sha256sum | sha256sum`.
3. **Covered tokens.** The sealed tokens are the `*.tsr` files of step 2's listing, in its order
   (a run pack: `manifest.tsr`, `plan.tsr`).
4. For each renewal *i*, in order:
   - `NNNN.json` is canonical JSON with exactly the fields `schema`
     (`https://evidencemesh.io/schemas/archive-timestamp/v1`), `seq` (= *i*), `hashAlgorithm`,
     `packDigest`, `packFiles` and `coveredTokens`. `hashAlgorithm` must be `SHA-256`; any other
     value fails ("not known to this verifier": use a verifier release that lists it);
   - `packDigest` and `packFiles` equal step 2;
   - `coveredTokens` is exactly `[{path, sha256}]` of the sealed tokens followed by
     `archive-timestamps/0001.tsr` … the renewal before *i*, each with the SHA-256 of its bytes;
   - `NNNN.tsr` is a valid RFC 3161 token (as V05) whose imprint is SHA-256 of the bytes of
     `NNNN.json`, and whose signer certificate chains to a trusted TSA root at the token's time;
   - its time is not before the time of any token it covers;
   - **it was made in time:** every timestamp it must preserve was still valid at its time: for
     renewal 1 every sealed token, for a later renewal the renewal before it (RFC 4998 §5.3:
     "Each Archive Timestamp MUST be valid relative to the time of the following Archive
     Timestamp"). With trusted roots, valid means the token's signer certificate chains to a
     trusted root at the renewal's time with the time-stamping key usage; without roots, only
     the signer certificate's own validity period is compared.

TSA roots are used as in V04: give the root of **every** TSA used, original and renewals (repeat
`--tsa-root`). A renewal by a TSA whose root you did not supply fails. With only the development
root shipped in the pack, or with no root, V21 passes with a warning when everything else holds.
`emverify` also compares the newest renewal with the current time and **warns** when its TSA
certificate has expired: the chain can no longer be extended, and it shows that the pack existed
by the newest renewal's time. This is the only clock-dependent line of any report.

V21 does **not** check: revocation of any TSA certificate (no CRL or OCSP response is in the pack;
a TSA whose key was compromised makes its tokens untrustworthy, RFC 3161 §4: check the TSA's
published revocation status yourself); whether an algorithm was already weak when a renewal was
made (that judgement is yours; no algorithm-suitability policy is built); the timestamps inside
`keys/history.jsonl` beyond what step 2 covers.


**V22 Run record** (rule set `rs-1.7.0` and later; PRD FR-EVD-01 #7, #8, #10, #17, FR-REC-01,
FR-REC-03, FR-ENG-05). Under an earlier rule set, V22 passes as "run record not applicable" (V10
already failed if the pack carries any of it), but still checks the form of the page-token hashes
(step 4). Otherwise:
1. **Registry version.** If `plan.limitationsRegistry` is present it is `{version, hash}` with
   `version` of the form `lr-x.y.z` and `hash` `sha256:` plus 64 lowercase hex characters, and
   `manifest.versions.limitationsRegistry` equals its `version`; if absent, so is the manifest's.
   Every `plan.limitations[].firstObserved` that is present is a date `YYYY-MM-DD` or the text
   `not-observed`. (The registry itself is published as `docs/methodology/LIMITATIONS.md`; the
   pack does not ship it, so V22 cannot recompute the hash.)
2. **Settle window.** `manifest.seedSettle` must equal `collection.json` → `seedReadBack.settle`
   (both absent, or deep-equal), and when present its `window` must equal `plan.seedSettle`. A
   recipe's `settleMillis` (`plan.recipe`, `plan.pathB`), when present, must equal
   `plan.seedSettle.windowMillis`.
3. **Counts per container.** Recompute, for every container key in `ground-truth.json` →
   `containerIds` that is in the recipe's scope (`collection.json` → `recipe.containers`, all when
   absent) and every container that `collection.json` → `items` names: `expected`, the number of
   ground-truth `items` in that container that are not deleted, or deleted where the kind's
   catalogue entry has `observability.deletedVisible` and the recipe has `includeDeleted`;
   `retrieved`, the number of collected `items` in that container; `kind`, from
   `ground-truth.json` → `containerKinds` (omitted when absent). Sort by container key. The
   canonical JSON must equal `manifest.countsByContainer` (omitted when there are none); in a
   dual-path run, the same for path B's collection and `manifest.pathB.countsByContainer`.
4. **Page tokens.** Every `pageTokenHash` of a request row (`collection.json` →
   `telemetry.requests`, and `pathB.telemetry.requests`) is 64 lowercase hex characters: the
   SHA-256 of the opaque page token or cursor that request sent, never the token itself. You can
   check a hash against the previous page's raw response (in `captures/`): the token is in it
   (Graph: the whole `@odata.nextLink`; Gmail: `nextPageToken`; Slack:
   `response_metadata.next_cursor`; simulator: `nextCursor`).
5. **Drift transitions.** If `manifest.drift` is present: `stream` must equal
   `provider/evidenceType/fixture.name/recipe.name` of the manifest; `policy` must have
   `confirmations` ≥ 1, `flakyWindow` ≥ 2 and 2 ≤ `flakyFlips` < `flakyWindow`; `previousRun`, if
   present, is `run_` plus 32 hex characters, not this run's ID, and `ledgerEntries` ≥ 1;
   `transitions` is present (an empty list when nothing changed), sorted by `signature` with no
   repeats; each `from` is `""`, `suspected`, `confirmed`, `resolved` or `flaky`, each `to` one of
   the last four, and `from` ≠ `to`. Compute this run's drift signatures from the recomputed
   results: the signature of every finding whose `class` is neither `expected` nor `transport`
   (`rule|container|key|childKey|field`, plus `|A` or `|B` for a finding with a `path`), each with
   its rule. A transition to `suspected` or `confirmed` must name one of them with that rule; a
   transition to `resolved` must name a signature the run does not show. With no `previousRun`,
   every `from` must be `""`. An `INCONCLUSIVE` or `SEED_INCOMPLETE` run has no transitions.
   Whether the transitions follow from the ledger's history cannot be checked from one run pack:
   a period pack checks it against the ledger (P13). If `manifest.drift.planChanged` is present
   (rule set `rs-1.8.0` and later; V10 fails it under an earlier rule set), its `from` and `to`
   differ, `to` equals `manifest.planVersion.version` (empty when the manifest has none),
   `previousRun` is present and the verdict is neither `INCONCLUSIVE` nor `SEED_INCOMPLETE`: the
   run is the first one compared under a new plan version. P13 checks it against the ledger.
**V23 Plan precedes seed** (rule set `rs-1.8.0` and later; packs under an older rule set have no
V23; ADR-0026, EVIDENCE_PACK_SPEC.md §5.2, §5.3). The test plan is in two signed, time-stamped
documents: the **pre-registration** (`preregistration.json`), made before seeding, and `plan.json`,
made after seeding, which is its **seed record**. Check that:

1. `preregistration.json`, `preregistration.dsse.json` and `preregistration.tsr` are present.
   The envelope has payload type
   `application/vnd.evidencemesh.pre-registration+json; version=1`, is signed by the same key as
   `plan.dsse.json` (as V02), and its payload is canonical and byte-identical to
   `preregistration.json`. `preregistration.tsr` verifies against its signature (as V05); call its
   time T_pre.
2. `schema` is `https://evidencemesh.io/schemas/pre-registration/v1`. Recompute
   `planVersion.definitionSha256` = SHA-256(JCS(`definition`)), `planVersion.subjectSha256` =
   SHA-256(JCS(`definition.subject`)) and `planVersion.stream` =
   `provider/evidenceType/fixture.name/recipe.name` of the subject. `planVersion.version` is
   `MAJOR.MINOR.PATCH`, and `supersedes` (when present) is 64 hex characters.
3. `plan.seedRecord.preRegistrationSha256` is the SHA-256 of `preregistration.json`, and its
   `preRegistrationId` and `planVersion` equal the pre-registration's; `logEntries` equals the
   number of entries in `ground-truth.json` → `log`.
4. The plan's method and judgement are the pre-registered ones: `provider`, `evidenceType`,
   `fixture`, `recipe`, `pathB`, `ruleSet`, `ruleCatalogueHash`, `limitations`,
   `acceptanceCriteria`, `seedVerification`, `seedSettle`, `stabilityReRead`, `baselineSchema`,
   `limitationsRegistry` (when pre-registered),
   and `assertionCriteria.version` and `.profile` (against `criteriaVersion` and
   `requirementProfile`).
5. The seeded ground truth is the expected one: its catalogue hashes to `catalogueSha256`, it has
   `expectedItems` items, and `expectedGroundTruthSha256` recomputes from its items: for each
   item, drop `providerId`, `rawRef`, `position` and every field the catalogue marks `captured` or
   does not declare; sort by key then marker; SHA-256 of the canonical JSON of the list.
6. `manifest.planVersion` equals the pre-registered `planVersion`.
7. **Order:** T_pre ≤ `seedRecord.firstRequestAt` ≤ `seedRecord.endedAt`, and T_pre ≤ the time of
   `plan.tsr`. If not, the plan was not pre-registered before seeding (`emverify` says
   `PLAN AFTER SEED`).

What V23 proves: the definition (expected ground truth, method, rule set, limitations, criteria
rules) existed before T_pre (RFC 3161 §1: a time-stamp supports "proof that a datum existed before
a particular time"), T_pre is not after the seed record's time-stamp, which was made after
seeding ended, and the seeded ground truth is what was expected. What it does **not** prove with a
trusted time: that no seed request was sent before T_pre. `firstRequestAt` is the publisher's
clock, so a publisher could have seeded, discarded the result and seeded again; because the
expectations were fixed in advance, this cannot change what the run is judged against. Provider
creation times in the raw seeding responses (`captures/`) are independent corroboration where a
provider records them.

**Plan versions across runs.** `planVersion` identifies the plan within its stream. The same
definition keeps its version; a changed subject is the next MAJOR, a changed judgement alone the
next MINOR, and `supersedes` names the definition it replaces. One pack cannot show that its
predecessor exists; the drift ledger and period packs do (P06, P08 below).

The pack **verifies** if and only if no check failed. Warnings (V01, V04, V17, V19, V21) must be
shown to the reader.

## Period Validation Evidence Packs

A **period pack** (FR-EVD-05/07) bundles every run of a reporting period: each run's own pack in
`runs/<runId>/`, the complete drift ledger (`ledger.jsonl`), and a signed, time-stamped index
(`bundle.json`, `bundle.dsse.json`, `bundle.tsr`). It is what a forensic team attaches to its
method-validation record for a quarter or a year. Format: `docs/architecture/EVIDENCE_PACK_SPEC.md` §12.

`emverify` recognises a period pack by its `bundle.json`:

```
emverify --key publisher.pub.pem --tsa-root tsa-root.pem path/to/period-pack
emverify --key publisher.pub.pem --tsa-root tsa-root.pem --previous path/to/earlier-period-pack path/to/period-pack
```

The checks, in order (a check that cannot run because an earlier one failed is not shown):

**P01 Publisher key / P01b TSA trust.** As V01 and V04, applied to the whole period pack. The same
independently obtained key and TSA root are used for the index and for every run pack.

**P02 Index signature and time-stamp.** `bundle.dsse.json` is a DSSE envelope with payload type
`application/vnd.evidencemesh.period-pack+json; version=1`, signed by a trusted key. `bundle.tsr`
is an RFC 3161 token over SHA-256 of that signature's bytes, from a trusted TSA. If a key history
is available (as for V17), the signing key must be valid at the token time.

**P03 Index format.** The signed payload has the period-pack schema, a valid period (end after
start), and `bundle.json` is byte-for-byte the signed payload.

**P04 Ledger integrity.** `ledger.jsonl` hashes to `ledger.sha256` in the signed index, has the
recorded number of entries, ends at the recorded head hash, and passes the ledger's own checks:
every entry's hash matches its content, every entry links to the previous one, and replaying all
observations through the drift state machine reproduces every recorded transition.

**P05 Completeness.** Recompute, from the ledger alone, the list of runs whose verified manifest
time falls inside the period for the covered streams, and the list of covered streams. Both must
equal the index exactly. This is the FR-EVD-07 rule: **a run the ledger records cannot be left
out of the pack**, whatever its verdict. When the pack covers all streams, every stream the ledger
knows by the period end is covered, including streams that did not run in the period; they are
shown with zero runs, so a test that was quietly stopped stays visible. The same applies to **gap
entries**: scheduled slots the publisher's scheduler recorded as having no run (missed while the
scheduler was down, skipped because the previous run had not finished, or failed for good; format:
EVIDENCE_PACK_SPEC §12.5). The list of gaps recorded in the period must equal the index's `gaps`,
and the per-stream count of their slots its `gapSlots`.

**P06 Derived content.** Recompute the per-stream summary (runs and verdict counts), the drift
events in the period, the open drift issues at the period end (by replaying the ledger up to
the period end), and the plan changes in the period (runs whose plan version differs from the
stream's previous run, gaps skipped; ADR-0026). All four must equal the index. Replaying the
ledger also checks each stream's plan-version chain: a run's plan either repeats the previous
plan's record exactly or supersedes it with the exact next MAJOR or MINOR version. Gap entries change no drift state: the runs on
either side of a gap still count as consecutive.

**P07 Order.** The index time-stamp is not earlier than the last run in the period.

**P08 Run packs.** Every run listed in the index is present in `runs/<runId>/` and passes
V01–V20 on its own, V21 if that run pack was renewed before bundling, V22, and V23 under
`rs-1.8.0` and later. Its `manifest.json` hashes to the value recorded in the ledger, its verified
manifest time equals the ledger time, its run ID and verdict equal the ledger's, and its
`manifest.planVersion` equals the plan version the ledger records for the run (both absent for runs
without one).

**P09 Nothing unlisted.** No file or run directory exists in the pack beyond those the format
defines and the index lists.

**P10 Continuity (optional, `--previous`).** Given an earlier period pack from the same
publisher, which must itself verify with the same key and TSA root, every entry of its ledger
must appear unchanged and in the same position at the start of this pack's ledger.

```
emverify --key publisher.pub.pem --tsa-root tsa-root.pem --previous path/to/Q3-pack path/to/Q4-pack
```

**P11 Published ledger heads (optional, `--heads`).** The publisher signs and time-stamps the
head of its ledger every day (`{entries, headHash}`, ADR-0009) and publishes the file of heads.
Obtain that file independently, as you obtain the root key. Every line must verify: a trusted
key that was valid at the line's time-stamp (per the key history), a trusted TSA, canonical
payload. For every head time-stamped no later than this pack's index, this pack's ledger must
contain it: at least `entries` entries, entry number `entries` having hash `headHash`. Heads
time-stamped after the pack are not applicable. If none is older than the pack, the check passes
with a warning.

```
emverify --key publisher.pub.pem --tsa-root tsa-root.pem --heads heads.jsonl path/to/period-pack
```

A ledger rebuilt without a run fails P11 for anyone holding a head published after that run was
recorded, even without an earlier period pack. A head that nobody saved before the publisher
withdrew it protects nobody: save the heads file each time you fetch it.

**P12 Archive timestamp chain** (only for a period pack with `archive-timestamps/` at its root).
Exactly as V21, over the whole period pack: the pack digest lists every file of the period pack
(every run pack included) outside the top-level `archive-timestamps/`, and the sealed tokens are
`bundle.tsr` and every run's `manifest.tsr` and `plan.tsr`, sorted by path. A renewal must have
been made while all of them were still valid. P09 accepts `archive-timestamps/NNNN.json` and
`.tsr` at the root.

**P13 Drift transitions match the ledger** (run packs of rule set `rs-1.7.0` and later; `emverify`
shows it right after P08, whose verified run packs it uses). A run
records in its signed manifest the drift transitions it causes (`manifest.drift`, V22), computed
against the ledger before the manifest was sealed. For every run pack that P08 verified and that
has `manifest.drift`, find the run's ledger entry (by run ID) and check: `drift.stream` is the
entry's stream; `drift.policy` is the entry's policy; `drift.ledgerEntries` is not more than the
number of entries before it; `drift.previousRun`, when present, is a run of the same stream
recorded before the entry. Then find the stream's run recorded right before the entry (gap entries
are not runs). If it is `drift.previousRun` (or both are none), `drift.transitions` must equal the
entry's `events` exactly (signature, rule, from, to, in order), and `drift.planChanged` must equal
the plan change the ledger shows for that entry when it is replayed (rule set `rs-1.8.0`: the
stream's last conclusive run, gaps excluded, had another plan version; both absent otherwise);
otherwise another run of the
stream was recorded between the preview and this run's entry, and P13 passes **with a warning**
naming the run: its manifest describes the state it was previewed against, and the ledger's events
are the ones that count. Run packs without a drift record are not checked; if none has one, P13
passes as not applicable.

### What a period pack does and does not prove

It proves that the pack is exactly what the key holder signed, that every run the publisher's
ledger recorded in the period is included and independently verifiable, and that the summary and
drift history are recomputed from that ledger rather than written by hand.

On its own it does **not** prove that the ledger was never rebuilt. A key holder could rebuild the
whole ledger without an awkward run and sign a new pack that passes P01–P09. (With run packs of
rule set `rs-1.7.0` and later, P13 fails such a pack when a later run of the same stream recorded the removed
run as its previous run in its signed manifest; a key holder who also removes every later run of
that stream escapes P13, so it narrows the attack rather than closing it.) Keep every period
pack you receive and verify each new one with `--previous`: P10 then fails if any run recorded in
an earlier pack has disappeared or changed. Runs recorded only *after* your last pack, and never
shown to anyone, cannot be checked this way; published ledger heads (P11, below) narrow that window
to about a day. See `docs/architecture/THREAT_MODEL.md` §4 item 4.

Gap entries are written by the publisher's own scheduler. A recorded gap shows that a slot had no
run; the absence of gap entries does **not** prove that every slot ran, because a publisher who
never recorded gaps (or whose scheduler did not run at all) leaves none. Compare the runs with the
schedule you were told about: a stream with fewer runs than its schedule implies and no gap entries
for the difference is a question to ask the publisher.

## Verifying an item inclusion proof

An item proof (`*.proof.json`, schema `item-proof/v1`) shows that **one item record**, for
example one collected message, was part of a sealed run, without the rest of the pack. The
publisher (or anyone holding the pack) exports it with `emctl proof`; the recipient checks it
offline:

```
emctl proof --pack run_<id> --item bulk-0001 --key root.pub.pem --tsa-root tsa-root.pem --out bulk-0001.proof.json
emverify --proof bulk-0001.proof.json --item bulk-0001 --run run_<id> --key root.pub.pem --tsa-root tsa-root.pem
```

`--item` is the fixture key of the item. `emctl proof --tree ground-truth` proves the expected
record (from the pre-registered plan) instead of the collected one; `--provider-id` and `--index`
select an item by provider ID or position. The format is `EVIDENCE_PACK_SPEC.md` §14.

**What a proof shows.** The item record in the proof is exactly leaf `leafIndex` of the
collection (or ground-truth) Merkle tree whose root and size the run's signed, time-stamped
manifest (and plan) carry. It is the same check V12 (or V11) makes for every item of a full pack,
for one item.

**What it does not show.** Anything about the other items, the verdict being right (that needs
the full pack: V14 recomputes it), or that any method is valid. The manifest inside the proof
states the recorded verdict and findings, but only full-pack verification checks them. A proof
discloses the signed plan and manifest, including findings about other items (§14.3 of the
specification).

**Procedure.** Use the inputs listed under "Inputs you need" (the publisher's key and a trusted TSA
root, obtained independently). Run every check:

**I01 Proof file format.** The file is JSON with exactly the members `schema`, `runId`, `tree`,
`leafIndex`, `treeSize`, `item`, `auditPath`, `files`, `wording` and nothing after it. `schema` is
`https://evidencemesh.io/schemas/item-proof/v1`; `tree` is `collection` or `ground-truth`;
`0 ≤ leafIndex < treeSize`; each `auditPath` entry is 64 lowercase hex characters; `item` is a JSON
object that canonicalises under RFC 8785 (integers only, as in all packs). `files` maps pack paths
to standard base64: only `plan.dsse.json`, `plan.tsr`, `manifest.dsse.json`, `manifest.tsr` (all
four required), `plan.json`, `manifest.json`, `keys/<id>.pub.pem`, `keys/history.jsonl` and
`tsa/tsa-root.pem` are allowed. If I01 fails, stop: nothing in the file can be relied on.

**I02–I09.** Decode `files` and apply V01 (I02), V02 (I03), V03 (I04), V04 (I05), V05 (I06), V06
(I07), V07 (I08) and V17 (I09) exactly as for a pack, treating `files` as the pack's files. A
digest-statement envelope is resolved against `plan.json` / `manifest.json` in `files`.

**I10 Plan and run.** The plan and manifest payloads have the v1 schemas,
`manifest.planPayloadSha256` = SHA-256 of the plan payload, `plan.groundTruthRoot` =
`manifest.groundTruthRoot`, and `manifest.runId` = the proof's `runId`.

**I11 Inclusion.** Take root and size from the signed payloads: for `collection`,
`manifest.evidence.collectionRoot` and `manifest.evidence.collectionItems`; for `ground-truth`,
`manifest.groundTruthRoot` and `plan.groundTruthItems`. `treeSize` must equal the size. Compute
`leaf = RFC 8785 canonical bytes of item` and `r = SHA-256(0x00 ‖ leaf)`, then apply RFC 9162
§2.1.3.2:

```
fn = leafIndex; sn = treeSize − 1
for each p in auditPath:
    if sn == 0: fail
    if fn is odd or fn == sn:
        r = SHA-256(0x01 ‖ p ‖ r)
        if fn is even: while fn is even and fn ≠ 0: fn >>= 1; sn >>= 1
    else:
        r = SHA-256(0x01 ‖ r ‖ p)
    fn >>= 1; sn >>= 1
pass if sn == 0 and r == root
```

**I12 Expected item and run** (only if you were told which item and run to expect). The item's
fixture key must be the one you expect: its `key`, or for a collected item (which has none) the
part of its `marker` after `EM1-<first 8 characters of plan.fixture.sourceHash>-`. The run ID must
be the one you expect. Without this check, a valid proof of a *different* item or run would pass.

The proof **verifies** if and only if no check failed and I11 was performed. Show warnings (I02,
I05, I09) to the reader. Exit status of `emverify --proof`: `0` verified, `1` verification failed,
`2` usage or I/O error.

## Verifying a ZIP archive

`emverify` accepts a ZIP archive wherever it accepts a pack directory, for run packs and period
packs, and for `--previous`:

```
emverify --key root.pub.pem --tsa-root tsa-root.pem --key-history history.jsonl run_<id>.zip
emverify --key root.pub.pem --tsa-root tsa-root.pem period-pack.zip
emverify --key root.pub.pem --tsa-root tsa-root.pem --previous Q3-pack.zip Q4-pack.zip
```

An archive is recognised by its ZIP signature (`PK\x03\x04`, or `PK\x05\x06` for an empty
archive, which is then refused) at the start of the file, not by its name. Each file is decompressed once into memory
and the checks run on those bytes. Nothing is extracted to disk, so the bytes verified are exactly
the bytes in the archive. Reference implementation: `internal/packzip`.

**Layout.** Every entry must sit under one top-level directory: `<runId>/…` in the archives the
server writes (`GET /api/v1/runs/{runId}/pack`), or any name of ASCII letters, digits, `.`, `_`
and `-` (at most 128 bytes, not starting with `.`). An archive with `bundle.json` directly under
that directory is a period pack. Every file must be a file of that pack's layout (V13 for a run
pack; P09 for a period pack, with each `runs/<runId>/` holding a run pack). These rules are the
same functions the server uses when it writes the archive, so the two cannot drift apart.

**Archive rules.** The archive is refused before anything is verified, with exit status `2` and
the reason, if:

- an entry is a symbolic link, device, pipe or anything else that is not a regular file. A
  directory entry is accepted only if it is empty and is the top-level directory or a directory
  of a file in the archive (`zip -r` writes these);
- a name is empty, absolute (`/…`), contains a `..`, `.` or empty segment, a backslash, a colon
  or a control character, is not valid UTF-8, or is longer than 512 bytes;
- two names are equal, or equal when letter case is ignored (Unicode simple case folding). They
  would overwrite each other when unzipped on Windows or macOS;
- an entry is encrypted, or compressed with anything other than Store or Deflate;
- an entry is outside the pack layout, or the entries are not all under one top-level directory;
- a limit below is exceeded, whether the header says so or the data decompresses to more than
  its header declares (a zip bomb).

**Limits** (constants in `internal/packzip`):

| Limit | Value | Why |
|---|---|---|
| Entries (files and directory entries) | 100,000 | The server writes at most 65,535 files per run pack; a period pack holds many run packs |
| One file, uncompressed | 256 MiB | The server's limit for one pack file and for a whole run pack download |
| All files, uncompressed | 1 GiB | Everything is held in memory |
| Central directory (the archive's list of entries) | 64 MiB | Read from the end records and checked before the list is parsed |

A pack over a limit is not wrong. Unzip it (below) and verify the directory.

**Check Z01.** For an archive, the report ends with `Z01 ZIP archive read safely; entries match
their CRC-32`. It names the pack kind, the top-level directory and the number of files and bytes.
If an entry's bytes do not match the CRC-32 recorded in the archive, Z01 fails and verification
fails. The evidence checks still run on the bytes as read, so the report also names the check
the changed file breaks (for example V12 for `collection.json`).

**Zipping a period pack.** Zip the pack's folder, not its contents, so that every entry is under
one top-level directory:

```
cd path/to          # the folder that holds period-pack/
zip -r -X period-pack.zip period-pack
```

(`-X` leaves out extra file attributes. They are not needed, and the archive is accepted either way.)

**Manual alternative.** You can unzip the archive yourself and verify the directory, for example
when it is over a limit, or to use your own re-implementation of this procedure:

```
zipinfo run_<id>.zip                 # list every entry first
mkdir fresh-empty-dir
unzip -d fresh-empty-dir run_<id>.zip
emverify --key root.pub.pem --tsa-root tsa-root.pem fresh-empty-dir/run_<id>
```

Unzip tools differ in how they treat unsafe entries. Some restore symbolic links, and on a
case-insensitive file system two names that differ only in case overwrite each other. So list
the archive first: every line of `zipinfo` should start with `-` (a regular file) or `d` (a
directory), never `l` (a symbolic link). Every name should be under the one top-level folder,
without `..` or a leading `/`. Unzip into a new, empty directory. The checks still hold for the
unzipped directory: V13 and P09 refuse files outside the layout, and every file is hashed. But
`emverify` reads a symbolic link in a directory as the file it points to.

## Verifying an audit log export

`emserver` keeps a tamper-evident audit log of who did what in the service (ADR-0021). It is not
validation evidence about a provider; it shows how the service and its evidence were used. An
export (`GET /api/v1/audit/export`, `emctl audit export`) is a JSON file with the schema
`https://evidencemesh.io/schemas/audit-export/v1`: the organisation, the key ID, a DSSE tree head
(payload type `application/vnd.evidencemesh.audit-tree-head+json; version=1`: organisation,
`treeSize`, `rootHash`, `issuedAt`) and every entry. A head alone (`emctl audit head`) has the
schema `…/audit-head/v1`.

To check one independently:

1. Check the DSSE signature over the tree head with the audit public key (as for a pack's plan).
2. Encode each entry as RFC 8785 canonical JSON. Its leaf hash is `SHA-256(0x00 ‖ bytes)`.
3. Check that the entries' `seq` are 0, 1, 2, … and that every entry names the export's
   organisation.
4. Compute the RFC 6962 Merkle Tree Hash of the leaves (interior nodes
   `SHA-256(0x01 ‖ left ‖ right)`) and compare it with `rootHash`; `treeSize` must equal the
   number of entries.
5. With an earlier head of the same organisation, check that the later export extends it: an
   RFC 6962 consistency proof (RFC 9162 §2.1.4.2 gives the verification algorithm) from the
   earlier size and root to the later ones.

```
emverify audit --key audit.pub.pem audit-default-42.json
emverify audit --key audit.pub.pem --previous head-earlier.json audit-default-42.json
emctl audit consistency --key audit.pub.pem head-earlier.json audit-default-42.json
```

Checks: A01 format, A02 entries well formed and in order, A03 tree head signature, A04 key valid
at the issue time (with `--key-history`), A05 entries hash to the signed root, A06 every
entry's inclusion proof, A07 consistency with `--previous`. Exit status as for packs.

What it does not prove: that the log is complete. Whoever runs the server holds the store and the
key, so they could rewrite the log and sign a new head; only an earlier head kept elsewhere and
checked with `--previous` shows that. The head's `issuedAt` is the signer's clock: there is no
RFC 3161 time stamp on it.

## Using the reference tool

```
emverify --key publisher.pub.pem --tsa-root tsa-root.pem path/to/pack
emverify --key root.pub.pem --tsa-root tsa-root.pem --key-history history.jsonl path/to/pack
emverify --key root.pub.pem --tsa-root tsa-root.pem --key-history history.jsonl run_<id>.zip
emverify --json path/to/pack > report.json
emverify --key publisher.pub.pem --tsa-root tsa-root.pem path/to/period-pack
emverify --key root.pub.pem --tsa-root tsa-root.pem --proof item.proof.json --item KEY --run run_<id>
emverify --key publisher.pub.pem --tsa-root original-tsa-root.pem --tsa-root renewal-tsa-root.pem path/to/renewed-pack
emverify --rule-sets
```

`--rule-sets` lists the released rule sets this `emverify` recomputes results under. A pack
sealed under any of them verifies with this binary; a pack naming another fails V10 with the
reason (newer than this verifier, or not a released rule set) and is not recomputed (V14 fails).
The tests of `emverify` itself run it on the committed test pack of every released rule set
(`internal/evidence/testdata/rulesets/`, including the extra listing-cap and dual-path packs):
each verifies, recomputed under its own rule set, and each fails when a collected record, the
displayed verdict or the plan timestamp is changed (PRD F-ENG-07).

Exit status: `0` verified, `1` verification failed, `2` usage or I/O error, or a ZIP archive
refused under the rules above (nothing was verified).

## Known limitations of format v1

- Only the first envelope signature is time-stamped. v1 packs carry exactly one signature.
- The development TSA (`local-development-tsa`) is for demos and tests. Production packs use an
  external RFC 3161 TSA (`emctl demo --tsa-url …`), whose root the verifier obtains independently.
- V07 bounds the plan against the signed results, not against the start of collection. A plan
  time-stamped during collection would pass V07. The manifest's `collectionStarted` is the
  publisher's own clock, so it is not independent evidence. Under `rs-1.8.0` and later V23 bounds
  the pre-registration against the seed record's time-stamp, and against the first seed request
  by the publisher's clock (see V23).
- Long-term renewal (V21, P12) covers TSA certificate expiry and a weakening TSA algorithm. It
  cannot yet carry a migration away from SHA-256 (only `hashAlgorithm` `SHA-256` is known), and
  it does not check revocation (ADR-0022).
- Truncating the newest key-history events (for example, dropping a recent revocation) is not
  detectable from one copy. Use the publisher's current history (`--key-history`) and keep the
  copies you receive. Daily publication of the history head is planned (NFR-REL-01).
