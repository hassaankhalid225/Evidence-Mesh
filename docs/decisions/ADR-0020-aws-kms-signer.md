# ADR-0020 — AWS KMS signer: Ed25519 (`ECC_NIST_EDWARDS25519`, `ED25519_SHA_512`, `RAW`), no pack-format change

- **Status:** Accepted (delegated, see ADR-0000; not a GATE, so no GATE-LOG entry). Implemented
  2026-12-16 and tested **only against a local contract fake**: there is no AWS account yet
  (STATUS "Next steps" 2). The first live test is listed under "Not verified" below.
  Amended 2026-12-18 by ADR-0024: `emserver --kms-key` signs server-generated period packs,
  `emctl schedule --kms-key` signs scheduled runs, and `emctl keys retire-file-key` retires the
  file key with a KMS-signed event (the §8 follow-ups are done).
- **Date:** 2026-12-16
- **Milestone:** M8 (KMS signer).
- **Requirements:** PRD FR-EVD-10 (keys in a KMS), FR-EVD-11 (key history; packs of retired keys
  still verify), NFR-LTV-03 (re-implementable verification); THREAT_MODEL §3.2, R5, R6.
- **Related:** ADR-0004 (DSSE + Ed25519 + RFC 3161), ADR-0006 (production keys in a KMS),
  ADR-0007 (key history), ADR-0008 (digest statement for signers with a message limit),
  ADR-0012 (slice 2: server-side signing needs this signer).

## Context

Every EvidenceMesh signature is pure Ed25519 (RFC 8032) over a DSSE PAE (ADR-0004). ADR-0006 puts
production keys in a KMS. ADR-0008 made the pack format ready for a signer that accepts at most
4096 bytes. What was missing: the KMS client itself, a decision on the KMS key type, the AWS
credential and permission model, and how a KMS key enters the signed key history.

The brief for M8 said: if KMS has no Ed25519, decide whether to add an ECDSA P-256 signature type
to the pack format. So the first question is what AWS KMS offers.

### What AWS documents (all pages accessed 2026-12-16)

| Claim | Source |
|---|---|
| Key spec `ECC_NIST_EDWARDS25519` ("ed25519 – signing and verification only") exists. | https://docs.aws.amazon.com/kms/latest/developerguide/symm-asymm-choose-key-spec.html |
| Its algorithms: `ED25519_SHA_512` = "NIST FIPS 186-5, Section 7.6, EdDSA signature using the curve specified by the key and SHA-512 for the message digest. KMS requires MessageType:RAW with this algorithm." `ED25519_PH_SHA_512` = "Section 7.8, HashEdDSA … KMS requires MessageType:DIGEST"; with it "the input is hashed twice: once by you and once by KMS". | same page |
| "For ECC_NIST_EDWARDS25519 KMS keys, the ED25519_SHA_512 signing algorithm requires MessageType:RAW, while ED25519_PH_SHA_512 requires MessageType:DIGEST. These message types cannot be used interchangeably." | same page |
| `Sign`: "Messages can be 0-4096 bytes. To sign a larger message, provide a message digest." `Message` length constraints: minimum 1, maximum 4096. | https://docs.aws.amazon.com/kms/latest/APIReference/API_Sign.html |
| `Sign` `MessageType`: "When the value of MessageType is RAW, AWS KMS uses the standard signing algorithm, which begins with a hash function. When the value is DIGEST, AWS KMS skips the hashing step." Omitting it means `RAW`. | same page |
| `Sign` response: `KeyId` ("The Amazon Resource Name (key ARN) of the asymmetric KMS key that was used"), `Signature`, `SigningAlgorithm`. The page defines the signature encoding for RSA and ECDSA only. | same page |
| `KeyId` may be a key ID, key ARN, alias name (`alias/…`) or alias ARN; 1–2048 characters. | same page; https://docs.aws.amazon.com/kms/latest/APIReference/API_GetPublicKey.html |
| `GetPublicKey` returns "a DER-encoded X.509 public key, also known as SubjectPublicKeyInfo (SPKI), as defined in RFC 5280", plus `KeySpec`, `KeyUsage`, `SigningAlgorithms` and the key ARN. | API_GetPublicKey |
| Required permissions: `kms:Sign` and `kms:GetPublicKey`, both key-policy permissions on a KMS key resource; `Sign` supports the condition keys `kms:MessageType`, `kms:RequestAlias`, `kms:SigningAlgorithm`. | https://docs.aws.amazon.com/kms/latest/developerguide/kms-api-permissions-reference.html, https://docs.aws.amazon.com/kms/latest/developerguide/conditions-kms.html |
| `ThrottlingException` (HTTP 400): "The AWS SDKs automatically retry requests that receive this exception." `AccessDeniedException` is HTTP 403. | https://docs.aws.amazon.com/kms/latest/APIReference/CommonErrors.html, https://docs.aws.amazon.com/kms/latest/developerguide/throttling.html |
| AWS SDK for Go v2: default credential chain = environment variables, web identity token, shared config/credentials files, ECS task role, EC2 instance role. The SDK has no default region. | https://docs.aws.amazon.com/sdk-for-go/v2/developer-guide/configure-gosdk.html |
| Standard retryer: "Max Number of Attempts 3", "Max Back Off Delay 20 seconds"; `retry.AddWithMaxAttempts` with zero "will allow the SDK to retry all retryable errors until the request succeeds". | https://docs.aws.amazon.com/sdk-for-go/v2/developer-guide/configure-retries-timeouts.html |
| AWS JSON 1.1 protocol: `POST /`, `Content-Type: application/x-amz-json-1.1`, `X-Amz-Target: {service}.{operation}`, errors named in a `__type` body field. | https://smithy.io/2.0/aws/protocols/aws-json-1_1-protocol.html |

**Not stated by AWS** (so `UNVERIFIED` until a live test, and handled fail-closed):
- the encoding of an Ed25519 signature in the `Sign` response (the page defines RSA and ECDSA
  encodings only);
- the SPKI algorithm identifier of an Ed25519 public key from `GetPublicKey` (we expect the
  RFC 8410 identifier);
- which regions offer `ECC_NIST_EDWARDS25519` (in particular `eu-west-2` London, ADR-0006);
- the error name KMS returns for a `DIGEST` message with `ED25519_SHA_512` or for an oversized
  message;
- that the KMS EdDSA implementation is deterministic. RFC 8032 Ed25519 and FIPS 186-5 §7.6
  define a deterministic signature, but no AWS page says so. Nothing in EvidenceMesh depends on it:
  signatures are not part of any hash the verifier recomputes, apart from the RFC 3161 imprint,
  which is taken over the signature that was actually produced.
- the KMS service name `TrentService` in `X-Amz-Target` is taken from the official SDK
  (aws-sdk-go-v2 `service/kms` v1.65.1, `api_client.go`: `awsjson.New11(schemas.TrentService)`),
  not from a documentation page.

## Decision

1. **KMS has Ed25519; use it. No pack-format change.** The key spec is `ECC_NIST_EDWARDS25519`,
   the algorithm `ED25519_SHA_512`, the message type `RAW`. This is the same pure Ed25519 that
   file keys produce, so:
   - envelopes, key IDs (`SHA-256(raw public key)`), the key history, `emverify`, the in-repo
     verifier (`evidence.Verify`, `bundle.Verify`), `EVIDENCE_PACK_SPEC.md` and
     `VERIFYING_EVIDENCE.md` stay as they are; a reader cannot tell a KMS signature from a file-key
     signature and does not need to;
   - **no ECDSA P-256 signature type is added.** It would be a second scheme for every verifier
     (against NFR-LTV-03) with no gain, since KMS signs Ed25519. A P-256 KMS key is refused.
   - `ED25519_PH_SHA_512` (HashEdDSA, `DIGEST`) stays out, as ADR-0008 option A decided.
2. **Large payloads use the digest statement of ADR-0008.** The signer declares
   `MaxMessageSize() = 4096`; `evidence.SignEnvelopeFile` signs a statement when
   `PAE(type, payload)` is larger. The signer itself refuses an empty message or one over 4096
   bytes before any request.
3. **Every KMS answer is checked before use** (`internal/kmssign`):
   - `Open` calls `GetPublicKey` once and refuses the key unless `KeySpec` is
     `ECC_NIST_EDWARDS25519`, `KeyUsage` is `SIGN_VERIFY`, `SigningAlgorithms` contains
     `ED25519_SHA_512`, the public key parses as SPKI and is a 32-byte Ed25519 key, and the
     response names a key ARN (equal to the reference when the reference is a key ARN, ending in
     `:key/<id>` when it is a key ID).
   - The **key ARN is pinned**: every `Sign` names the ARN, not the alias, so re-pointing an alias
     while a pack is being signed cannot switch keys.
   - `Sign` returns a signature only if the response names the pinned ARN and `ED25519_SHA_512`,
     the signature is exactly 64 bytes, and it **verifies locally** against the public key from
     `Open`. Anything else is an error; nothing is written.
4. **The KMS key is trusted only through the key history (FR-EVD-11).** `emctl keys add-kms
   --dir DIR --kms-key REF` appends an ordinary `add` event with the KMS key's public key, signed by
   the directory's current key and time-stamped (ADR-0007). Commands that sign (`emctl demo`,
   `bundle`, `heads`) take `--kms-key REF`, require the directory to have a history, and refuse
   to sign unless the history says the KMS key's key ID may sign now (the existing
   `openSigningPublisher` check). A KMS key that is not in the history, or an alias now pointing at
   another key, gives a key ID the history does not hold, and the command fails before `Sign` is
   called. Rotation, retirement and revocation work on KMS keys like on file keys; a KMS key can
   also be a history's root (tested), although ADR-0007 recommends an offline root.
5. **Credentials only from the AWS SDK's default chain.** `kmssign.NewClient` calls
   `config.LoadDefaultConfig`; EvidenceMesh has no flag, file or setting for an AWS credential and
   never logs one (wire logging is off: `ClientLogMode = 0`, a no-op logger). The region is the
   one in the key ARN when the reference is an ARN, otherwise the one the AWS configuration names;
   with neither, the command fails. `AWS_ENDPOINT_URL_KMS` (an SDK feature) is honoured; the tests
   use it to reach the fake. A wrong endpoint cannot make a pack verify: it can only produce a key
   ID that the history does not hold, or signatures that fail the local check.
6. **Retries are bounded; throttling is an error.** The client's retryer is the SDK's standard
   retryer with `MaxAttempts = 3` (the documented default, set explicitly so `AWS_MAX_ATTEMPTS`
   or a config file cannot raise it or set "retry forever") and a 5-second back-off cap; each call
   has a 30-second timeout. A throttled or failing KMS fails the command with the KMS error name
   (`ThrottlingException`, `KMSInternalException`, …). Client errors (`AccessDeniedException`,
   `NotFoundException`, `DisabledException`, `KMSInvalidStateException`) are not retried.
7. **Dependency.** The official AWS SDK for Go v2, pinned in `go.mod`: `aws-sdk-go-v2 v1.51.0`,
   `config v1.34.1`, `service/kms v1.65.1`, `smithy-go v1.31.0` (all declare `go 1.24`, matching
   the repository's toolchain). `emctl` and (since ADR-0021's `--audit-kms-key` and ADR-0024's
   `--kms-key`) `emserver` link it; `emverify` does not import `internal/kmssign`, so the
   verifier's dependency set is unchanged.
8. **Scope of this ADR: `emctl` only.** `emserver` holds no signing key and has no write endpoint
   (ADR-0012 slice 2 is not built), so it gets no `--kms-key` flag now. Slice 2's question 5
   ("signer custody") is answered in part: when the server signs, it uses this signer, the same
   history check and the IAM policy below. Follow-ups (all done 2026-12-18, ADR-0024: `emserver
   --kms-key`, `emctl schedule --kms-key`, `emctl keys retire-file-key`; `keys revoke` and
   `keys rotate` still sign with the file key while it is valid):
   - `emctl schedule` still signs with the store's file key; it needs `--kms-key` (or a key
     reference in the schedule spec);
   - `emctl keys revoke` and `keys rotate` sign only with the file key, and no command yet
     retires the file key with an event signed by the KMS key. Until then the file key stays
     valid after `keys add-kms`, and should be kept offline.

### Least-privilege IAM policy

The identity that signs needs exactly two actions on exactly one key. Condition keys pin the
algorithm and message type, so the credentials cannot be used for `DIGEST` or pre-hash signing
even if the client were changed. (Sources: the permissions reference and condition-key pages
above. Whether the key policy must also allow IAM policies for this key, as the default key policy
does, depends on the account's key policy; see the key-policy page,
https://docs.aws.amazon.com/kms/latest/developerguide/key-policy-overview.html.)

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "EvidenceMeshSignEd25519Raw",
      "Effect": "Allow",
      "Action": "kms:Sign",
      "Resource": "arn:aws:kms:REGION:ACCOUNT:key/KEY-ID",
      "Condition": {
        "StringEquals": {
          "kms:SigningAlgorithm": "ED25519_SHA_512",
          "kms:MessageType": "RAW"
        }
      }
    },
    {
      "Sid": "EvidenceMeshReadPublicKey",
      "Effect": "Allow",
      "Action": "kms:GetPublicKey",
      "Resource": "arn:aws:kms:REGION:ACCOUNT:key/KEY-ID"
    }
  ]
}
```

No `kms:Verify` (verification is local and offline), no `kms:DescribeKey`, no key-management
action, no wildcard resource. `docs/user-guide/KMS_SIGNING.md` has the operator steps.

## Options considered

| Option | For | Against |
|---|---|---|
| **A. `ECC_NIST_EDWARDS25519` + `ED25519_SHA_512` + `RAW`, digest statement above 4096 bytes** | No format change; one signature scheme; reuses ADR-0008 | Encoding of the response not documented (checked at run time) |
| B. Add an ECDSA P-256 signature type (`ECC_NIST_P256`, `ECDSA_SHA_256`) | Documented signature encoding (DER, RFC 3279); P-256 is in every KMS/HSM | A pack-format version, a second scheme in every verifier, mixed-scheme key histories; not needed because A exists |
| C. `ED25519_PH_SHA_512` + `DIGEST` | No digest statement | Rejected in ADR-0008 (HashEdDSA, double hashing not re-implementable from the docs) |

## Consequences

- **The verifier and the pack format are unchanged.** Packs signed by a KMS key verify with any
  earlier `emverify` build that knows digest statements, against the same root key.
- A KMS key is usable only after `emctl keys add-kms`; the history records when it was added, by
  which key, and (like any key) when it was retired or revoked.
- A KMS outage, throttling or a permission error stops the command; a pack is never written with
  a missing or unchecked signature.
- `emctl` binaries grow by the AWS SDK; `make release-check` keeps them reproducible, and the SBOM
  lists the new modules.
- THREAT_MODEL §3.2 and §3.2a, R5 and R6 are updated.

## Tests (all against the contract fake, `internal/kmssign/kmsfake`)

The fake is an `httptest` server speaking AWS JSON 1.1 for `Sign` and `GetPublicKey` with a
locally generated Ed25519 key; it checks the SigV4 `Authorization` header shape, the target, the
content type and the key reference forms, and records each request. The real SDK client runs
against it.
- `internal/kmssign`: sign and verify through the SDK with all four key reference forms; RAW,
  `ED25519_SHA_512` and the pinned ARN on every request; the secret key never sent; digest
  statements for large payloads and inline signing for small ones; a key history rooted in the KMS
  key; refusal of P-256, RSA, keys without `ED25519_SHA_512`, a non-Ed25519 public key under the
  Edwards key spec, non-DER keys, unknown keys, bad references, access denied; refusal of an
  answer for another key; refusal of a flipped signature, a signature by another key, a
  DER-wrapped signature, a wrong algorithm label (`ED25519_PH_SHA_512`, `ECDSA_SHA_256`), a
  response for another ARN, disabled and pending-deletion keys; messages of 0 and 4097 bytes
  never sent; bounded retries (throttled throughout: 3 attempts then `ThrottlingException`;
  internal error: 3; throttled once: succeeds on the second; access denied and not found: 1);
  timeout; the standard credential chain and `AWS_ENDPOINT_URL_KMS`; `AWS_MAX_ATTEMPTS=50`
  cannot raise the bound; region from an ARN.
- `cmd/emverify`: a run store and period pack signed entirely by the KMS key verify with
  `emverify`; negative: another root key, a changed manifest, a changed statement size or
  payload type, an ECDSA P-256 signature in place of the Ed25519 one, a changed period index.
- `cmd/emctl`: `--kms-key` refused without a history and for a key outside it (KMS never asked
  to sign), `--key` with `--kms-key` refused, `keys add-kms` (twice refused), run packs and a
  period pack mixing file-key and KMS-key signatures verify against the root key, `heads
  --kms-key`, an alias re-pointed to another key refused, access denied surfaces.

## Not verified (needs an AWS account)

1. A live `GetPublicKey` and `Sign` on an `ECC_NIST_EDWARDS25519` key in the chosen region: the
   SPKI form, the 64-byte signature encoding, and that the signature verifies with Go's
   `crypto/ed25519`.
2. That `ECC_NIST_EDWARDS25519` is offered in `eu-west-2` (ADR-0006).
3. The IAM policy above, in particular the two condition keys on `kms:Sign`, with a role that has
   nothing else.
4. Throttling behaviour under load (the request quota for asymmetric `Sign` was not checked).

Until then the claim is: the signer implements the documented API, refuses everything it cannot
check, and is tested against a fake built from the documentation, not against AWS.
