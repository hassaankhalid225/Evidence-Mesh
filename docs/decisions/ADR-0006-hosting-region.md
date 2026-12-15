# ADR-0006 — Host v1 in a single UK region, with EU as the fallback; synthetic data only

- **Status:** Accepted (delegated, see ADR-0000)
- **Date:** 2026-12-15
- **Related:** PRD NFR-REG-01, NFR-PRIV-01, NFR-DEP-01, FR-EVD-10/11; ADR-0002, ADR-0004, ADR-0005;
  `docs/architecture/ARCHITECTURE.md` §8.1; `docs/architecture/THREAT_MODEL.md`

## Context

- The brief (§6.2) recommends "a single cloud region at first (EU or UK region recommended for
  data-protection reasons; decide via ADR)". The PRD makes it a requirement (NFR-REG-01).
- **Buyers are in the UK first.** The clearest written driver is the UK Forensic Science
  Regulator's statutory Code of Practice v2 (in force 2 October 2025), and the first economic buyer
  is the quality manager of a UK-accredited digital forensic lab (PRD persona P1;
  `docs/research/00-SYNTHESIS.md`; `docs/research/06-buyers-workflows.md`). EU and US eDiscovery
  firms are second.
- **The Code prefers UK data centres for evidential data in the cloud.** FSR Code v2 §26.11.2 says
  evidential data in cloud services "should only be performed from data centres physically located
  in the UK" (quoted in `docs/research/01-standards-validation.md` §1.4, source [S2] there).
  EvidenceMesh does not hold customer evidential data in v1, but UK buyers are likely to ask the
  question anyway (research 01, implication 15).
- **Data minimisation.** v1 stores only: synthetic fixture data and raw responses from our own
  test tenants, signed packs, and (once the web app exists) customer account data and audit logs.
  No customer case data, no customer tenant data (NFR-PRIV-01/02).
- **Packs must verify offline without us** (ADR-0004), so region choice affects availability and
  data protection, not the validity of evidence already issued.
- Solo founder: one region, one cloud, managed Postgres and object storage, a KMS. Multi-region is
  out of scope for v1.

## Options

| Option | Pros | Cons |
|---|---|---|
| **A. UK region (London)** for everything | Matches §26.11.2 preference and first buyers; simple story on the trust page ("all data in the UK") | Some services/features may arrive later in London than in larger EU regions (UNVERIFIED per service) |
| B. EU region (e.g. Ireland or Frankfurt) | Large regions, broad service coverage; good fit for EU buyers | UK forensic buyers may object under §26.11.2 for any evidential data; weaker message to P1 |
| C. US region | Cheapest/broadest services (UNVERIFIED) | Poor fit for UK/EU buyers' data-protection expectations; no buyer driver |
| D. Self-host only (customer-run worker) | No hosting decision for us | Contradicts GATE 1 decision A (our own tenants, shared drift ledger) |

## Decision

1. **Production hosting for v1 is a single UK region (London).** All stateful services — Postgres,
   object storage (captures, packs), KMS signing key, secrets manager, backups — live in that
   region. The region identifier is recorded in the configuration fingerprint and on the public
   trust page (NFR-REG-01).
2. **Fallback:** if a required managed service (in particular a KMS that can produce signatures
   compatible with our verifier, see "Consequences") is not available in the chosen UK region, use
   one **EU** region for that service only, document it on the trust page, and record it in the
   fingerprint. No US regions for stateful data in v1.
3. **Cloud vendor is not fixed by this ADR.** It is decided in the deployment ADR at M3–M4 by
   checking, per vendor, the UK region's managed Postgres, object storage with write-once/object
   lock, KMS key types, and price. Verified example so far: AWS lists `eu-west-2` "Europe (London)",
   geography United Kingdom, enabled by default
   (https://docs.aws.amazon.com/global-infrastructure/latest/regions/aws-regions.html, accessed
   2026-12-15). Equivalent London regions of other vendors: **UNVERIFIED** (not checked in this
   session).
4. **Synthetic data only in v1.** Fixtures use fabricated personas and reserved domains
   (`example.test`); captures come only from our own test tenants. Any future feature that would
   bring customer case data or customer tenant data into EvidenceMesh needs a new ADR and a DPIA.
5. **TSA location is not restricted**: only a SHA-256 digest is sent to the TSA.
6. **CI and development** (GitHub Actions, developer laptops) may run anywhere because they process
   only synthetic data, the open fixture files and test keys. Production signing keys never leave
   the KMS.

## Consequences

- Positive: simple, true statement for UK buyers; data minimisation keeps privacy risk low; packs
  stay verifiable even if the region is unavailable.
- Region outage stops new runs and the dashboard; it does not affect packs already issued. Missed
  runs are recorded as **gaps**, never back-filled (NFR-REL-01).
- **KMS and Ed25519.** AWS KMS supports the key spec `ECC_NIST_EDWARDS25519` with signing algorithm
  `ED25519_SHA_512`, which requires `MessageType: RAW`; `Sign` accepts messages of at most 4096
  bytes (https://docs.aws.amazon.com/kms/latest/developerguide/symm-asymm-choose-key-spec.html and
  https://docs.aws.amazon.com/kms/latest/APIReference/API_Sign.html, both accessed 2026-12-15).
  Whether this key spec is offered in `eu-west-2` specifically: **UNVERIFIED** (the pages do not
  list per-region availability). Our DSSE PAE for a manifest with many findings exceeds 4096 bytes,
  so a KMS signer needs a design change (sign a small statement containing the payload digest, or
  another option). This must be settled in an ADR before the KMS signer is built (M8).
- UK–EU personal-data transfers for the fallback case rely on the UK and EU data-protection
  frameworks in force at that time: **UNVERIFIED** legal position, to be checked with a lawyer
  before any personal data (customer accounts) is placed in an EU fallback region. Added to the
  founder's open questions.
- Customers outside the UK/EU (e.g. US eDiscovery firms) are served from the UK region in v1;
  revisit if a paying customer requires US hosting.

## How to reverse

The engine and verifier are region-independent. Moving region means re-creating infrastructure
(IaC), migrating Postgres and object storage, and creating a new signing key in the new region's KMS
with a published key-history entry (old packs keep verifying with the old public key).

## Founder should re-check

- Whether early UK buyers (P1) actually ask about data location in interviews.
- The cloud vendor choice and its London-region KMS key types at M3–M4.
