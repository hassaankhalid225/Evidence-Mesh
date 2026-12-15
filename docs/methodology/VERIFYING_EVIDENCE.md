# Verifying an EvidenceMesh Validation Evidence Pack

_Status: normative for pack format v1 (`run-manifest/v1`, `test-plan/v1`, rule set `rs-1.0.0`).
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

It does **not** prove that a method is valid or fit for a particular case. That judgement belongs
to the recipient's own validation or verification process. FSR-G-218 §8.2.1 says: "A statement
from a third party that the method is valid is not an acceptable alternative." It also does not
prove that the publisher seeded the tenant honestly beyond what the raw captures show. The
mitigations are a public methodology, independent time-stamping and the raw seeding responses
(`ground-truth.json` → `log`, plus `captures/`).

## Inputs you need

- The pack directory.
- **The publisher's public key, obtained independently** (for example from the publisher's
  website, contract, or a key published out of band). A pack ships its own key in `keys/`, but a
  key taken from inside the pack proves integrity only, not authorship.
- **A trusted RFC 3161 TSA root certificate.** Packs made in development use a local TSA whose
  root is shipped as `tsa/tsa-root.pem`. That root proves nothing about time to a third party.

## Procedure

Run every check. Do not stop at the first failure, and report each check's outcome. The check IDs
match `emverify` output (V01–V16).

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
these may change after the plan.

**V10 Rule catalogue.** `plan.ruleCatalogueHash` must equal SHA-256 of the canonical JSON of the
rule catalogue of the rule set you use to recompute (V14). A re-implementer publishes the
catalogue they implemented. For `rs-1.0.0` it is the list in `docs/architecture/RULES.md`, generated
from `internal/reconcile/rules.go`.

**V11 Ground truth.** `ground-truth.json` must be canonical JSON. Its SHA-256 must equal
`manifest.groundTruthSha256`. The RFC 6962 root over `items` (leaf = canonical JSON of each item,
in file order) must equal `manifest.groundTruthRoot`.

**V12 Collection.** Same for `collection.json` against `manifest.evidence.collectionSha256` and
`manifest.evidence.collectionRoot`.

**V13 Raw captures.** Every file under `captures/` must sit at `captures/<d[0:2]>/<d>`, where
`<d>` is 64 lowercase hex characters, and its SHA-256 must equal `<d>`. The set of digests must include every `captureRef` in
`ground-truth.json` → `log`, every `captureRef` in `collection.json` → `telemetry.requests`, and
every `rawRef` of collected items and their children. The RFC 6962 root over the sorted digests
(leaf = the 32 raw digest bytes) must equal `manifest.evidence.capturesRoot`, and the count must
equal `captureCount`. **No other files may exist in the pack** except the documented ones
(`VERIFY.md` is an unsigned convenience file).

**V14 Recompute the results.** Apply the reconciliation rules (`docs/architecture/RULES.md`) to
the ground truth and collection, with `plan.limitations`. If `plan.baselineSchema` is present,
first compute the current raw-response schema fingerprint from the JSON captures of successful
requests, then pass both to the rules. Canonicalise the result. Its SHA-256 must equal
`manifest.resultHash`. The SHA-256 of the canonical `manifest.results` (the results a reader sees)
must also equal `manifest.resultHash`, and the recomputed verdict must equal the shown verdict.
This is the check that catches a validly signed but **false** result.

**V15 Readable copies.** `plan.json` and `manifest.json` must be byte-identical to the signed
payloads.

**V16 Configuration fingerprint.** Recompute `configurationFingerprint` from the manifest fields as
defined in `docs/architecture/EVIDENCE_PACK_SPEC.md`. It must equal the recorded value exactly.

The pack **verifies** if and only if no check failed. Warnings (V01, V04) must be shown to the
reader.

## Using the reference tool

```
emverify --key publisher.pub.pem --tsa-root tsa-root.pem path/to/pack
emverify --json path/to/pack > report.json
```

Exit status: `0` verified, `1` verification failed, `2` usage or I/O error.

## Known limitations of format v1

- Only the first envelope signature is time-stamped. v1 packs carry exactly one signature.
- The development TSA (`local-development-tsa`) is for demos and tests. Production packs use an
  external RFC 3161 TSA (`emctl demo --tsa-url …`), whose root the verifier obtains independently.
- V07 bounds the plan against the signed results, not against the start of collection. A plan
  time-stamped during collection would pass V07. The manifest's `collectionStarted` is the
  publisher's own clock, so it is not independent evidence.
- Key rotation and revocation are not yet in the format. Publishers will list retired keys and
  their validity periods in a signed key history (planned).
