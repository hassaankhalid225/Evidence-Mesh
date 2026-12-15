# ADR-0004 — Evidence format: canonical JSON (RFC 8785), Ed25519 signatures in DSSE envelopes, Merkle trees, RFC 3161 timestamps

- **Status:** Accepted (delegated, see ADR-0000)
- **Date:** 2026-12-15

## Context
Every run produces a manifest that an independent expert (possibly an opposing expert) must be able
to verify **offline, years later**, without trusting EvidenceMesh's servers. Requirements:
deterministic bytes, tamper evidence for the manifest and every captured raw response, a trusted
time, and a verification procedure simple enough to re-implement.

## Options considered
| Concern | Options | Choice | Why |
|---|---|---|---|
| Canonical bytes | ad-hoc sorted JSON; **RFC 8785 JCS**; CBOR (RFC 8949 deterministic) | **RFC 8785 (JCS)** | Human-readable, standardised, re-implementable; we restrict numbers to integers and strings to avoid float edge cases. |
| Signature algorithm | RSA-PSS; ECDSA P-256; **Ed25519** | **Ed25519** (RFC 8032) | Deterministic signatures (no nonce misuse), small keys, in Go stdlib, supported by KMS (AWS KMS added Ed25519 — UNVERIFIED for every region; fallback ECDSA P-256 kept pluggable). |
| Envelope | JWS; COSE; **DSSE** (in-toto/Sigstore) | **DSSE** | Signs `PAE(payloadType, payload)` so the type is bound; used by in-toto/SLSA attestations — familiar to supply-chain auditors; simple spec. |
| Large datasets | flat hash list; **Merkle tree (RFC 6962-style)** | **RFC 6962-style Merkle** (leaf prefix 0x00, node prefix 0x01) | Enables inclusion proofs per item ("this exact message was in run X") without shipping the whole corpus; second-preimage safe. |
| Trusted time | none; **RFC 3161 TSA**; transparency log (Rekor) | **RFC 3161** (pluggable TSA), optional Rekor later | RFC 3161 is widely understood in legal/forensic settings; tokens verifiable offline with the TSA certificate. |
| Key custody | file; **KMS/HSM**; PKCS#11 | Pluggable `Signer` interface: file key (dev/self-hosted), cloud KMS (SaaS), PKCS#11 later | Keys never in code; key ID + public key fingerprint published in every manifest and on a public key page. |

## Decision
- Manifest = JCS-canonical JSON, `payloadType = application/vnd.evidencemesh.run-manifest+json; version=1`.
- Signed as DSSE envelope with Ed25519; `keyid` = SHA-256 of the raw public key.
- Every raw capture and every normalised item is hashed (SHA-256); item hashes form a Merkle tree
  whose root is in the manifest. `result_hash` = SHA-256 of the canonical results section.
- RFC 3161 timestamp token over SHA-256 of the DSSE envelope signature, stored next to it.
- An offline verifier (`emverify`) checks: envelope signature → payload canonical form → Merkle root
  from shipped leaves → per-file hashes → timestamp token imprint. Documented step by step in
  `docs/methodology/VERIFYING_EVIDENCE.md` so it can be re-implemented with OpenSSL + a script.

## Consequences
- We must forbid floats and non-canonical number forms in manifests (schema-enforced).
- Key rotation needs a published key history; old manifests remain verifiable with old public keys.
