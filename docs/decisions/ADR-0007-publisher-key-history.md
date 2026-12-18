# ADR-0007 — Publisher key history: signed, time-stamped, hash-chained key events

- **Status:** Accepted (delegated, see ADR-0000)
- **Date:** 2026-12-15
- **Requirements:** PRD FR-EVD-08 ("key ID matches published key history"), FR-EVD-11 ("packs
  signed with a retired key still verify offline"), NFR-LTV-01/03; ADR-0004 ("key rotation needs a
  published key history").

## Context
Packs must stay verifiable for decades, offline, after the publisher rotates its signing key and
even after a key is compromised. Until now a pack shipped only `keys/<keyid>.pub.pem`, and the
verifier trusted exactly the keys it was given. That breaks rotation (customers would need every
key ever used) and cannot express revocation at all.

The history itself must not become a new weak point. A key holder must not be able to back-date
events, and a stolen key must not be able to add keys that then look legitimate.

## Options
| Option | Pros | Cons |
|---|---|---|
| Plain list of keys with validity dates, signed by the current key | Simple | Dates are self-asserted; a stolen key can rewrite the whole list. |
| X.509 PKI (CA certificate per signing key, CRLs) | Standard | A CA to operate; CRL/OCSP availability for decades; heavy for a solo founder; still needs time-stamps for validity at signing time. |
| Transparency log (e.g. Sigstore Rekor) | Public, append-only, externally witnessed | External dependency and terms; offline verification needs inclusion proofs and log keys; overkill for v1. Kept as a later addition. |
| **Hash-chained key events, each signed by a then-valid key and RFC 3161 time-stamped** | Offline; reuses DSSE + Ed25519 + RFC 3161 already in every pack; event times come from the TSA, not the publisher | Truncating the newest events is only detectable against an earlier copy (same property as the drift ledger, see P10). |

## Decision
`keys/history.jsonl`: one line per event, `{"envelope": DSSE, "timestamp": RFC 3161 token}`.
- The signed payload is the canonical JSON `{seq, prevHash, event}`, with payload type
  `application/vnd.evidencemesh.key-event+json; version=1`. `prevHash` is the SHA-256 of the
  previous payload.
- Events:
  - `add` introduces a key with its raw public key.
  - `retire` stops a key from signing.
  - `revoke` declares a key compromised since a stated time, which must not be later than the event.
- Event 0 adds the **root key**, signed by itself. Verifiers obtain the root key independently
  (website, contract, escrow, NFR-LTV-03).
- Every later event is signed by a key that is valid at the event's TSA time. A key may always
  revoke itself.
- A key may sign from the TSA time of its add event, until it is retired. If it is revoked, it may
  sign only until `compromisedSince`.
- Revocation voids everything the revoked key signed at or after `compromisedSince`, including keys
  it added. This is computed as a monotone fixpoint, so it terminates and errs on the side of
  invalidity.
- Verifier check **V17** (packs) and the P02 extension (period packs) require the signing key to
  be valid at the RFC 3161 time of the signature.
- An independently obtained history (`emverify --key-history`) overrides the shipped copy, so an
  outdated shipped copy cannot hide a revocation.
- With no history at all, V17 is a warning: rotation and revocation cannot be checked.

## Consequences
- Rotation is an `add` of the new key (signed by the old one) followed by a `retire` of the old key
  (signed by the new one). Old packs keep verifying against the root key and the current history.
- The production signer (KMS, ADR-0006) signs key events exactly like manifests. The payload is
  small, so the AWS KMS 4096-byte raw-message limit for Ed25519 is not reached (limit re-checked
  on the `Sign` page, 2026-12-16; the KMS signer, ADR-0020, refuses longer messages and
  `emctl keys add-kms` adds a KMS key to the history).
- Residual risk: a stolen *root* key can rewrite the history from event 0. Mitigations:
  - keep the root key offline and use it only to add or revoke operational keys;
  - publish the history head daily (NFR-REL-01, planned);
  - customers keep the copy they received.
- Revisit for a transparency log once there are customers who want third-party witnessing.
- Time-stamp resolution: the development TSA (and many real TSAs) stamps whole seconds. A signature
  stamped in the same second as its key's retirement or `compromisedSince` counts as after it, so
  the verifier errs towards failure. Do not rotate while a run is being signed.

## Operations (implemented 2026-12-15)
A key directory (for a run store: `<store>/keys`) holds `signing-key.pem` (current key, 0600),
`signing-key.pub.pem`, `root-key.pub.pem` (the key verifiers pin), `history.jsonl`, and
`retired/` (replaced private keys; destroy them when no longer needed).
- `emctl keygen --out DIR` creates the root key and the history's event 0. `emctl demo`,
  `emctl schedule` and `emctl bundle` do the same when the directory has no key, ship
  `history.jsonl` in every pack, and refuse to sign with a key the history no longer allows.
- `emctl keys rotate --dir DIR` writes the add and retire events. It does all signing before it
  moves any key file, and an unfinished rotation (`.next-key/` left behind) blocks the next one.
- `emctl keys revoke --dir DIR --key-id ID --since T --reason R` and `emctl keys show --dir DIR`.
- `emctl keys init --dir DIR` starts a history for a key that had none. Packs signed before that
  moment predate the history and fail V17 if they are verified against it.
- `scripts/demo.sh` step 7 rotates the store key between two period packs and verifies the second
  pack, which holds runs signed by both keys, against the root key alone.
- Key history page (PRD F-EVD-10, added 2026-12-18): `emserver` serves the history it verifies
  packs with, checked on each request by the same code as the verifier, at
  `GET /api/v1/keys/history` (keys, events, outcome) and `GET /api/v1/keys/history.jsonl` (the exact
  bytes; the web app's "Signing keys" page shows both). `emctl public --key-history --key --tsa-root`
  writes a static `keys.html` with the history next to it, only for a history that verifies against
  that root key and TSA root (ADR-0016 addendum). Neither replaces the verifier: a reader checks the
  file with `emverify --key-history` and independently obtained trust.
