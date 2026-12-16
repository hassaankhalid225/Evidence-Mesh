# ADR-0008 — Signing payloads larger than a KMS message limit: a signed digest statement

- **Status:** Accepted (delegated, see ADR-0000). The digest-statement form is implemented in the
  pack writer and the verifiers (2026-12-15: `SignEnvelopeFile`, `VerifyEnvelopeResolved`,
  `DirResolver`; tests with a signer that refuses messages over its limit). The KMS signer is
  built (ADR-0019, 2026-12-16; tested against a contract fake only).
- **Date:** 2026-12-15
- **Related:** ADR-0004 (DSSE + Ed25519 + RFC 3161), ADR-0006 (production keys never leave the
  KMS; the 4096-byte limit), ADR-0007 (key history); `docs/architecture/EVIDENCE_PACK_SPEC.md`;
  `docs/methodology/VERIFYING_EVIDENCE.md`

## Context

- Every signed object (test plan, run manifest, period index, key event) is a DSSE envelope. The
  Ed25519 signature covers `PAE(payloadType, payload)`, the **whole** payload (ADR-0004).
- ADR-0006 requires production signing keys to stay inside a KMS. AWS KMS documents (all accessed
  2026-12-15):
  - Key spec `ECC_NIST_EDWARDS25519` with two signing algorithms. `ED25519_SHA_512`: "KMS requires
    MessageType:RAW with this algorithm". `ED25519_PH_SHA_512` ("HashEdDSA"): "KMS requires
    MessageType:DIGEST with this algorithm"
    (https://docs.aws.amazon.com/kms/latest/developerguide/symm-asymm-choose-key-spec.html).
  - `Sign`: "Messages can be 0-4096 bytes. To sign a larger message, provide a message digest".
    For `ED25519_PH_SHA_512` with `DIGEST`, "AWS KMS still performs the SHA-512 prehash … the
    input is hashed twice: once by you and once by KMS"
    (https://docs.aws.amazon.com/kms/latest/APIReference/API_Sign.html).
  - **NOT STATED** on those pages: the encoding of an Ed25519 signature in the `Sign` response,
    the expected digest length for `ED25519_PH_SHA_512`, the public-key format from
    `GetPublicKey`, and which regions offer the key spec.
- A manifest with many findings, and a period index with many runs, is far larger than 4096
  bytes. So plain Ed25519 in KMS cannot sign today's envelopes directly.
- Hard requirement (ADR-0004, NFR-LTV-03): a third party must be able to re-implement
  verification from the specification with common tools, for years.

## Options

| Option | How | For | Against |
|---|---|---|---|
| A. Ed25519ph in KMS | `ED25519_PH_SHA_512`, `MessageType: DIGEST` over the PAE | Envelope layout unchanged | A second signature scheme for every verifier (Ed25519ph is RFC 8032 but much less widely implemented than Ed25519). The exact double-hashing KMS applies is not specified precisely enough to re-implement from the page (UNVERIFIED; it needs a live test). Ties the format to one vendor's behaviour. |
| **B. Signed digest statement** | The envelope payload is a small canonical statement naming the real payload's type, SHA-256 and length. The real payload is a file in the pack. Pure Ed25519 (`ED25519_SHA_512`, `RAW`) signs the statement's PAE, always far below 4096 bytes. | Standard Ed25519 and SHA-256 only. Works with any KMS or HSM that has a message limit. Same pattern as in-toto subjects. | Pack format change (versioned). The verifier reads one more file and checks one more hash. |
| C. KMS-certified ephemeral key | The KMS key signs only key-history `add`/`retire` events (small). A per-worker Ed25519 key in memory signs packs. | No pack format change. Reuses ADR-0007. | The key that signs evidence is outside the KMS, which contradicts ADR-0006. One history event per worker start. A memory compromise is only caught if someone revokes the key. |

## Decision

**Option B, used only when the signer has a message limit.**

1. A `Signer` may declare `MaxMessageSize() int` (0 means unlimited). The file signer used
   offline and in tests is unlimited, so its packs keep the current v1 envelopes (payload inline).
2. When `PAE(payloadType, payload)` exceeds the signer's limit, the writer signs a **digest
   statement** instead:
   - Envelope `payloadType`: `application/vnd.evidencemesh.digest-statement+json; version=1`.
   - Envelope payload: canonical JSON (RFC 8785)
     `{"payloadType": <the real type>, "sha256": <hex>, "size": <bytes>, "file": <path in pack>}`.
   - The real payload is stored byte for byte at `file` (for example `manifest.json`). The
     readable copy that V15 compares *is* then the signed payload, by hash.
3. Verifiers accept both forms. For the statement form they check, in order:
   - the statement signature as usual (V02/V03/P02, and V17 against the key history);
   - `payloadType` is the type expected for that envelope;
   - the file exists, its length equals `size`, and its SHA-256 equals `sha256`.

   Only then is the file's content used as the payload. Any mismatch fails the same check that a
   bad signature fails.
4. The RFC 3161 token stays over the SHA-256 of the signature bytes (unchanged).
5. Key events (ADR-0007) are always small and keep the inline form. Even so, the verifier
   accepts the statement form wherever a payload is signed, so a later change cannot strand
   evidence.
6. Option A stays out unless a live test shows exactly what KMS hashes and a second scheme is
   worth its cost to verifiers. Option C is rejected because of ADR-0006.

## Consequences

- No change for packs signed today, or for offline and self-hosted users with a file key.
- The KMS signer (M8) must:
  - declare the 4096-byte limit;
  - call `Sign` with `ED25519_SHA_512` and `MessageType: RAW`;
  - turn the response into the 64-byte RFC 8032 signature, refusing any other length, because the
    response encoding is NOT STATED and must be checked live;
  - verify every signature locally against the public key from `GetPublicKey` before using it.
- `EVIDENCE_PACK_SPEC.md` §4.4 and `VERIFYING_EVIDENCE.md` (V02/V03) describe the statement form.
- Tests when built: a signer limited to 4096 bytes produces statement envelopes for large
  manifests, and those verify. Tampering with the file, the size, the hash, or the statement's
  `payloadType` fails the same check as a bad signature. The two forms can be mixed in one period
  pack.
