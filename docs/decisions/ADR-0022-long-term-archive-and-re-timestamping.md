# ADR-0022 — Long-term archive and re-timestamping: an RFC 4998-style archive timestamp chain

- **Status:** Accepted (delegated, see ADR-0000; not a GATE, so no GATE-LOG entry). Implemented
  2026-12-18 and tested only with development TSAs in the test process. No public TSA has been
  used for a renewal yet.
- **Date:** 2026-12-18
- **Milestone:** M8 (F-EVD-13).
- **Requirements:** PRD F-EVD-13 (long-term evidence archive, 30-year retention, re-timestamping
  plan), NFR-LTV-01 (30-year offline verifiability with standard algorithms), NFR-LTV-02
  (algorithm-migration and re-timestamping plan before TSA certificates or algorithms weaken),
  NFR-LTV-03 (re-implementable verification); THREAT_MODEL row "TSA certificate or algorithm
  weakens over 30 years" and risk R14.
- **Related:** ADR-0004 (DSSE + Ed25519 + RFC 3161), ADR-0007 (publisher key history),
  ADR-0009 (published ledger heads), EVIDENCE_PACK_SPEC.md §7, §10, §15.

## Context

A pack proves, offline, that a signed plan and a signed manifest existed at the times of their
RFC 3161 tokens (`plan.tsr`, `manifest.tsr`; a period pack has `bundle.tsr`). The verifier checks
each token against its TSA certificate **at the token's own time** (V05, V06, P02). Customers keep
these records for decades (FSR Code 24.10, see METHODOLOGY). Over that time:

- the TSA's certificate expires, or is revoked;
- a hash or signature algorithm used in the pack (SHA-256, Ed25519, the TSA's signature
  algorithm) may weaken.

After such an event a token or signature alone no longer shows that the pack existed before the
event. NFR-LTV-02 asks for a documented plan before that happens. The PRD's assumption was that
periodic re-timestamping of archived manifests suffices.

### What the standards say (primary sources, read 2026-12-18)

| Source | What it says (quoted or closely paraphrased) |
|---|---|
| RFC 3161 §4, item 3, https://www.rfc-editor.org/rfc/rfc3161.txt | "The TSA signing key MUST be of a sufficient length to allow for a sufficiently long lifetime. Even if this is done, the key will have a finite lifetime. Thus, any token signed by the TSA SHOULD be time-stamped again (if authentic copies of old CRLs are available) or notarized (if they aren't) at a later date to renew the trust that exists in the TSA's signature." |
| RFC 3161 §4, items 1 and 2 | A TSA that stops operating revokes its certificate; tokens made before the revocation stay valid when the CRL entry's reason code is unspecified, affiliationChanged, superseded or cessationOfOperation. When the TSA key is compromised, "Any token signed by the TSA using that private key cannot be trusted anymore." |
| RFC 4998 (Evidence Record Syntax, ERS) §1.1, https://www.rfc-editor.org/rfc/rfc4998.txt | Signed data may have to be archived "for 30 years or more"; hash and public key algorithms "can become weak or certificates can become invalid"; "timestamps are renewed by simply obtaining a new timestamp that covers the original data and its timestamps prior to the compromise of mechanisms used to generate the timestamps." |
| RFC 4998 §1.2 | Two kinds of renewal. **Timestamp Renewal** (the old timestamp is hashed and time-stamped again) is enough when "the timestamp authority certificate is about to expire" or the timestamp's public key algorithm weakens; it is "not sufficient if the hash algorithm used to build the hash tree … becomes insecure". **Hash-Tree Renewal** hashes and time-stamps again the archived data objects together with all earlier Archive Timestamps. Watching algorithm suitability is "out-of-band" and out of scope of ERS. |
| RFC 4998 §3.2 | An Archive Timestamp may omit the hash tree and cover a single data object; "Using this approach, it is possible to 'convert' existing timestamps into ArchiveTimestamps for renewal." |
| RFC 4998 §5.2 | "Before cryptographic algorithms that are used within the most recent Archive Timestamp … become weak or their timestamp certificates become invalid, Archive Timestamps have to be renewed by generating a new Archive Timestamp." |
| RFC 4998 §5.3 | Verification: the first Archive Timestamp contains the hash of the data; in a chain "The first hash value list of each ArchiveTimeStamp MUST contain the hash value of the timestamp of the Archive Timestamp before. Each Archive Timestamp MUST be valid relative to the time of the following Archive Timestamp"; a new chain's first timestamp must have been "generated before the last Archive Timestamp of the ArchiveTimeStampChain became invalid"; and "the last Archive Timestamp has to be valid at the time the verification is performed." |
| RFC 4998 §7 | Algorithms must be secure at the time of generation; renewed Archive Timestamps "should have the same or higher quality as the initial Archive Timestamp"; for redundancy it is "recommended to generate and manage at least two redundant Evidence Records with ArchiveTimeStampSequences using different hash algorithms and different TSAs using different signature algorithms." |
| RFC 6283 (XMLERS) abstract, https://www.rfc-editor.org/rfc/rfc6283.txt | XMLERS "provides alternative syntax and processing rules to the ASN.1 … ERS (RFC 4998) syntax by using XML." |
| ETSI TS 119 512 V1.2.1 (2023-05), https://www.etsi.org/deliver/etsi_ts/119500_119599/119512/01.02.01_60/ts_119512v010201p.pdf | Clause 1: protocols for trust service providers offering long-term preservation of signatures and general data (policy requirements are in ETSI TS 119 511). Clause 4.3.1, EXAMPLE 1: evidences "can be evidence records according to IETF RFC 4998 [3] or IETF RFC 6283 [4]". Clause F.1.6: "Based on monitoring the suitability of the cryptographic algorithms based on a suitable cryptographic policy, such as ETSI TS 119 312 [i.9] for example, the preservation service shall perform time-stamp- or hash-tree-renewals as specified in IETF RFC 4998 [3] and/or IETF RFC 6283 [4]." |

Not read, so nothing here relies on them: ETSI TS 119 511, ETSI TS 119 312 (algorithm suitability)
and ETSI TS 119 122-3 (ERS in CAdES). Which algorithms count as suitable, and until when, is
**UNVERIFIED** in this repository.

## Options considered

1. **Re-sign the pack later with a new key or algorithm.** Rejected: a new signature does not
   show that the content existed earlier, and it changes sealed files (EVIDENCE_PACK_SPEC §10,
   rule 1: packs are immutable).
2. **Full RFC 4998 EvidenceRecord (ASN.1/DER) or RFC 6283 XML next to the pack.** Standard
   syntax, but a second encoding family (DER structures, reduced hash trees) that every
   independent verifier would have to implement, for a pack whose other documents are canonical
   JSON (NFR-LTV-03). Kept as a later export if a customer's preservation service needs it.
3. **Timestamp Renewal only** (time-stamp the previous token, RFC 4998 §1.2). Cheapest, but it
   cannot carry a hash-algorithm migration, which then needs a second mechanism.
4. **Hand the pack to a qualified preservation service** (ETSI TS 119 511/512). Complementary:
   a customer can do this today with any file. It is not something the product can require.
5. **Chosen: an ERS-style archive timestamp chain inside the pack, every renewal a full
   re-hash.** Described below.

## Decision

1. **Format (additive, EVIDENCE_PACK_SPEC §15).** A renewal adds two files to the pack:
   `archive-timestamps/NNNN.json` and `archive-timestamps/NNNN.tsr`, numbered from `0001` without
   gaps. Nothing else in the pack is touched; `archive-timestamps/` is the only part of a pack that
   grows after sealing, and nothing in it is ever rewritten.
   - The statement (`NNNN.json`, canonical JSON, schema
     `https://evidencemesh.io/schemas/archive-timestamp/v1`) holds `seq`, `hashAlgorithm`
     (`SHA-256`), `packDigest`, `packFiles` and `coveredTokens`.
   - `packDigest` is the SHA-256 of the pack listing: one line `<sha256 hex>  <path>\n` for every
     file outside `archive-timestamps/`, sorted by path in byte order. It is reproducible with
     standard tools:
     `find . -type f ! -path './archive-timestamps/*' | sed 's|^\./||' | LC_ALL=C sort | xargs sha256sum | sha256sum`.
   - `coveredTokens` lists every earlier timestamp token with its SHA-256: each `*.tsr` file of the
     sealed pack (sorted by path; for a period pack that includes every run's `plan.tsr` and
     `manifest.tsr`), then `archive-timestamps/0001.tsr` up to the previous renewal.
   - `NNNN.tsr` is an RFC 3161 TimeStampToken whose message imprint is SHA-256 of the statement
     file.

   Every renewal therefore covers the data and all earlier timestamps, which is what RFC 4998 calls
   a Hash-Tree Renewal, and it includes the hash of the previous timestamp, which is what a
   Timestamp Renewal requires (§1.2, §5.3). One rule serves both cases. The cost: renewing needs the
   whole pack, which its keeper has anyway.

2. **Pack format version.** No sealed document changes, so the plan, manifest and period index
   schemas stay `v1` (EVIDENCE_PACK_SPEC §10). The statement has its own schema identifier, which
   a verifier must know or reject (§10 rule 3). Packs without renewals verify exactly as before;
   their reports have no V21 or P12 line. A verifier that predates this ADR fails a renewed pack at
   V13 or P09 ("unexpected files"); it never accepts it silently. No rule set changes.

3. **Verification (V21 for a run pack, P12 for a period pack; only when the pack has
   `archive-timestamps/`).** For renewal *i*:
   - the files are numbered `0001…` without gaps, each a `.json` and a `.tsr`, and nothing else is
     in the directory;
   - the statement is canonical JSON with the known schema, `seq` *i* and hash algorithm
     `SHA-256`; any other algorithm fails with "not known to this verifier" (use a release that
     knows it), never guessed;
   - `packDigest` and `packFiles` equal those recomputed from the pack;
   - `coveredTokens` equals exactly the sealed tokens and renewals 1…*i*−1 with their SHA-256;
   - the token is a valid RFC 3161 token over SHA-256(statement) (`VerifyToken`: CMS signature,
     SHA-256 imprint, one signer with the time-stamping EKU, chained to the supplied TSA roots at
     the token's time);
   - the token's time is not before any token it covers;
   - every timestamp the renewal must preserve was still valid at the renewal's time (RFC 4998
     §5.3 step 2): for renewal 1 every sealed token, for a later renewal the one before it. With
     roots, "valid" means the token's signer certificate chains to a supplied root at that time
     with the time-stamping usage; without roots, only the signer certificate's validity period is
     compared (and V21 warns).

   Trust in the renewal tokens follows V04: roots given with `--tsa-root` (repeatable; give the
   root of every TSA used), else the development root shipped in the pack (with a warning), else
   none (tokens checked but not chained, with a warning). A renewal by a TSA whose root is not
   supplied fails.

   With a verification time (`emverify` passes the current time; library callers may leave it
   zero), V21/P12 **warn** when the newest renewal's TSA certificate has expired: the chain can no
   longer be extended, and it shows the pack existed by the newest renewal's time. This is a
   warning, not a failure, because the checks of the sealed tokens (V05, V06) are also made at the
   tokens' own times; it is the only part of any report that depends on the clock.

4. **Renewing: `emctl archive renew PACK (--tsa-url URL | --dev-tsa DIR)`.** It verifies the pack
   first (run or period pack, with `--key`, `--tsa-root`, `--key-history` when given) and refuses
   one that does not verify, a ZIP archive (unzip, renew, re-zip), and a renewal that would not
   check, in particular one made after a timestamp it must preserve has expired (no renewal can
   repair that; RFC 4998 §5.2 says renew *before*). It prints the date by which the next renewal
   is due: the end of validity of the newest timestamp's TSA certificate (the earliest `notAfter`
   among the certificates the token carries). `emctl archive status PACK` prints the chain and that
   date, and exits 1 when the chain does not check or the date has passed.

5. **When to renew (operator procedure, not a verdict).** Whoever keeps the pack (the customer,
   NFR-LTV-03, or EvidenceMesh for its own copies) renews:
   - before the "renew before" date, with a margin the keeper chooses;
   - when the TSA announces a revocation for a reason other than key compromise, before the
     revocation time (RFC 3161 §4 item 1);
   - when an algorithm used in the newest renewal (its hash, or the TSA's signature algorithm) is
     announced as weakening, with a TSA using a stronger one (RFC 4998 §7: same or higher quality).
   Watching for these events is out-of-band, as RFC 4998 §1.2 says; the product does not do it.

6. **Algorithm migration (NFR-LTV-02).**
   - *TSA signature algorithm or key weakens:* renew with a TSA using a stronger algorithm. Built:
     nothing in the format names the TSA's signature algorithm; `VerifyToken` accepts what the CMS
     library verifies.
   - *SHA-256 weakens:* a verifier release adds a second `hashAlgorithm` value for the statement
     (pack digest, covered-token hashes and the RFC 3161 imprint), and the keeper renews with it
     while SHA-256 is still secure. That renewal re-hashes every file and every earlier token under
     the new algorithm, so the earlier SHA-256 evidence is preserved by a renewal made while it was
     sound. **Not built:** only `SHA-256` is known today, and `VerifyToken` requires a SHA-256
     imprint.
   - *Ed25519 (the publisher's signature) weakens:* the pack is not re-signed. The archive chain
     shows that the signed pack existed at each renewal's time; whether Ed25519 was still sound at
     the first renewal is a judgement the reader makes from public knowledge. The verifier does not
     know when an algorithm weakened (**UNVERIFIED** by any check).

## What is checked and what is not

| Checked by V21 / P12 | Not checked (reader's judgement or future work) |
|---|---|
| Every file of the pack is unchanged since each renewal (pack digest). | Revocation of any TSA certificate: no CRL or OCSP response is in the pack and the verifier is offline. A token from a TSA later revoked for key compromise "cannot be trusted anymore" (RFC 3161 §4); check the TSA's published revocation status. |
| Each renewal covers exactly the earlier tokens, in order. | Whether an algorithm was already weak when a renewal was made (no algorithm-suitability policy is built; ETSI TS 119 312 not read). |
| Each renewal token is valid at its own time and chains to the supplied roots. | That the supplied roots are the right ones: the reader obtains them independently, as for V04. |
| Each renewal was made while the timestamps it preserves were still valid (chain validity at the renewal's time). | Timestamp tokens embedded in `keys/history.jsonl` are covered as data (the pack digest), but their certificates' validity at renewal time is not checked. |
| Renewal times do not go backwards. | Redundant parallel chains with different TSAs and hash algorithms (RFC 4998 §7): one chain only. |
| (Warning) The newest renewal is still within its certificate's validity at verification time. | Export as an RFC 4998 EvidenceRecord or RFC 6283 XML (option 2): not built. |

## Consequences

- Packs stay immutable in what was sealed; a renewed pack is the sealed pack plus a growing
  `archive-timestamps/` directory, and it keeps verifying with the same trust inputs plus the
  roots of the renewal TSAs.
- The re-implementation guide (VERIFYING_EVIDENCE.md, V21/P12) needs only SHA-256, canonical JSON
  and RFC 3161, which an independent verifier already implements for V05/V06.
- Tests use development TSAs in the test process only (`LocalTSA`, also served over HTTP through
  `LocalTSA.ServeHTTP` to exercise `HTTPTSA`); certificate expiry is tested with TSAs whose
  validity window is set explicitly. Because the CMS signature of a development token carries the
  real signing time, those windows always include the real time of the test run.
- The demo (`scripts/demo.sh`) renews a pack and shows that a renewed pack verifies and that a
  change made after the renewal is detected.

## Not verified

- No renewal with a public or qualified TSA has been made; the behaviour of a real TSA's
  certificate chain (intermediates, validity periods) under V21 is tested only with development
  certificates.
- Typical validity periods of real TSA certificates, and therefore a sensible renewal interval,
  are not stated here (no source read).
- That a customer's preservation service accepts this format: such services expect RFC 4998 or
  RFC 6283 evidence records (ETSI TS 119 512 clause 4.3.1); conversion is option 2, not built.
