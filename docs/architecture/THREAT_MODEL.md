# EvidenceMesh — Threat Model (STRIDE)

_Status: v1 for GATE 2 · 2026-12-15 · Required by PRD NFR-SEC-01 before M3, review at M8._
_Scope: the code in this repository today plus the planned service (ARCHITECTURE.md §8). Every
"mitigation in code" cites a file or function; every planned mitigation is labelled **Planned**._

## 1. What we protect

| Asset | Why it matters |
|---|---|
| **Truth of published test results** | Customers file packs in validation records; a false PASS could hide evidence loss in real cases. This is the asset everything else serves. |
| **Publisher signing key** (Ed25519) | Whoever holds it can sign plans and manifests in EvidenceMesh's name. |
| **Provider tenant credentials** (planned) | Admin access to our test tenants; misuse could corrupt ground truth or breach provider terms. |
| **Ground truth and raw captures** | Basis of every result; must be complete and unchanged. |
| **Verifier integrity** (`emverify`) | Experts rely on it, or on re-implementing it, to decide whether a pack holds. |
| **Drift history** (planned) | The dated record of provider changes cannot be back-filled; its integrity is a product moat. |
| **Customer account data** (planned) | Names, emails, audit logs, subscriptions. No customer case data in v1. |
| **Audit log** (built, ADR-0021) | The record of who did what in the service, used by customers and their auditors to show how validation evidence was handled. Holds subjects, email addresses, roles and peer addresses (personal data); never bodies, query strings, cookies or tokens. |

## 2. Trust boundaries

```mermaid
flowchart LR
  subgraph TB1["TB1 Operator workstation / worker host"]
    CLI["emctl + engine"]
    KEY[("signing-key.pem")]
    STORE[("capture store")]
  end
  subgraph TB2["TB2 Provider clouds"]
    TEN["Test tenants (sim today)"]
  end
  subgraph TB3["TB3 External TSA"]
    TSA["RFC 3161 TSA"]
  end
  subgraph TB4["TB4 Distribution channel"]
    PACK[("evidence pack")]
  end
  subgraph TB5["TB5 Verifier's machine (untrusted by us, trusted by the reader)"]
    VER["emverify / re-implementation"]
  end
  subgraph TB6["TB6 Planned SaaS: API, web app, Postgres, KMS"]
    API["emserver + web"]
  end
  subgraph TB7["TB7 Supply chain: GitHub, CI, Go modules"]
    CI["GitHub Actions"]
  end
  subgraph TB8["TB8 Identity provider (customer's or ours)"]
    IDP["OIDC provider"]
  end
  subgraph TB9["TB9 AWS KMS (built, ADR-0020; tested against a fake only)"]
    KMS["KMS Ed25519 key: Sign, GetPublicKey"]
  end
  CLI -- "HTTPS + tenant credentials" --> TEN
  CLI -- "SHA-256 digest only" --> TSA
  CLI -- "SigV4: DSSE PAE ≤ 4096 bytes or a digest statement" --> KMS
  CLI --> PACK
  PACK --> VER
  API -.-> CLI
  API -- "OIDC code flow, JWKS (https)" --> IDP
  CI --> CLI
  CI --> VER
```

Key point: **the verifier does not trust EvidenceMesh**. It trusts only (a) a publisher key the
reader obtained independently, (b) TSA roots the reader chose, and (c) its own recomputation.

---

## 3. STRIDE by component

Legend — **S**poofing, **T**ampering, **R**epudiation, **I**nformation disclosure, **D**enial of
service, **E**levation of privilege. Impact: H/M/L.

### 3.1 Operator CLI (`emctl`) and engine host — TB1

| STRIDE | Threat | Impact | Mitigation in code | Planned |
|---|---|---|---|---|
| T | Fixture file crafted so an auditor reads something different from what is expanded (YAML anchors, merge keys, custom tags, multi-document tricks, silent timestamp coercion) | M | `fixture.Parse`: `checkPlainYAML` rejects anchors/aliases and non-`!!` tags; `KnownFields(true)` rejects unknown fields; second document rejected; `keepTimestampLiterals` stops yaml.v3 rewriting dates in string fields | JSON Schema in CI |
| T | Non-deterministic expansion lets a re-run produce different expectations | M | `fixture.Expand` is pure; `detrand` seeded from set name/version/seed/generator key; items sorted; `expectedHash` and `sourceHash` committed in the plan | Golden hash per published fixture version in CI |
| T | Ground truth altered between plan and seal by a bug or a second process | H | `Writer.Seal` refuses if `SHA-256(JCS(groundTruth)) != plan.groundTruthSha256` | — |
| T | Evidence JSON with floats or duplicate keys gives two readings of "the same" data | M | `canon.Canonicalize` rejects floats, `-0`, out-of-range integers, duplicate keys, invalid UTF-8 and lone surrogates | — |
| I | Credentials written to captures or request records | H | `RequestRecord.Endpoint` is path + query only (comment in `provider.go`); captures store response **bodies** only, never request headers (`sim.Provider.Collect`) | Redaction tests per real connector; secrets only from a secrets manager (NFR-SEC-02) |
| I | Secrets committed to git | H | `.gitignore` excludes `*.pem`, `*.key`, `.env*`, `secrets/`, `/.em/`; gitleaks job in `.github/workflows/ci.yml` | Pre-commit hook |
| I | **Job-queue database DSN** (PostgreSQL connection string with password) leaks through flags, shell history, process lists, logs or error messages | H | **Built** (`emctl schedule --queue-dsn-env NAME`, `internal/queue/pgqueue`): the DSN is read only from the environment variable `NAME`, never a flag value (a DSN passed as `NAME` is refused without being echoed); the start-up line names only the variable; `pgqueue.Open` replaces a parse error by a fixed message and redacts the DSN and password from every error, which may name only the host or socket and the user (tests `TestOpenErrorsDoNotLeakDSN`, `TestScheduleQueueDSNNeverEchoed`). Once migrated the queue runs under a role without `CREATE` (tested); CI uses a throwaway `trust` database with no password | Secrets manager (NFR-SEC-02); `sslmode=verify-full` for any remote database; rotate the role's password on suspicion |
| T | Someone with write access to the queue database edits jobs (cancels, delays or duplicates runs) | M | Jobs only decide *when* a run happens: results, verdicts and drift state come from signed, time-stamped packs and the hash-chained ledger; a slot without a run is recorded as a gap (P05); per-tenant exclusion is a unique index, so it holds even for hand-written SQL (`TestUniqueIndexIsTheGuarantee`) | Database audit logging; least-privilege runtime role in production |
| T | A second process writing the same run store (another `emctl schedule`, `emctl demo --store`, a worker) appends to a stale copy of the ledger: the last save wins and runs vanish from a chain that still verifies, or a half-written pack or the store's first signing key is overwritten | H | **Built** (ADR-0014): every append goes through `drift.LedgerFile` (`flock` on `<ledger>.lock`, full re-read and verification, refusal of a ledger that no longer extends what the process saw, atomic save); one scheduler process per store and schedule (`<store>/schedule/<name>.lock`, a second is refused); unique `.pending-*` pack directories; key and dev-TSA creation under `keys/keys.lock`; alert cursor, watcher and weekly report locked. Tests: lost update reproduced without the lock (`TestUnlockedWritersLoseEntries`), four OS processes appending at once (`TestLedgerFileConcurrentProcesses`), three concurrent demos on a fresh store (`TestConcurrentDemosShareOneStore`), scheduler plus two workers on PostgreSQL | Published heads (P11) catch a rebuilt ledger after the fact |
| D | A process that hangs while holding the ledger lock blocks every other writer of the store (appends wait for the lock) | L | The lock is held only for read-verify-append-save, never during collection or network calls; the OS releases it when the process dies | Lock wait timeout with a clear error |
| D | Huge provider response exhausts memory | L | `sim` client reads at most 64 MiB per response (`io.LimitReader`); HTTP TSA response capped at 1 MiB | Per-connector limits, streaming captures |
| E | Path traversal via capture digests | M | `capture.Dir.Get` rejects anything that is not 64 hex characters (`validDigest`) before building a path | — |
| R | Operator denies having run or changed a run | M | Plan and manifest are signed and timestamped; `Writer` never rewrites a sealed plan | `emserver` requests are in the tamper-evident audit log (ADR-0021, §3.8e); `emctl` commands run on the host are not recorded there |

### 3.2 Signing key

| STRIDE | Threat | Impact | Mitigation in code | Planned |
|---|---|---|---|---|
| S | Attacker with the private key signs false packs in our name | H | Key generated with `crypto/rand`; written `0600` inside a `0700` directory; `GenerateKey` **refuses to overwrite** an existing key (`evidence/keys.go`, test `TestGenerateKeyRefusesOverwrite`, CLI test `TestKeygenRefusesOverwrite`). **Built:** signed, time-stamped key history with rotation and revocation (ADR-0007, V17): a revoked key's signatures after `compromisedSince` fail, and keys it added are void. **Built (ADR-0020, tested against a KMS fake only):** an Ed25519 key in AWS KMS (`internal/kmssign`, `emctl --kms-key`), with a sign-only IAM policy on one key (§3.2a) | Live KMS test (needs an AWS account); offline root key, daily published history head |
| S | Reader trusts the key shipped inside the pack (attacker substitutes their own key + re-signs) | H | V01 **warns** when no independent key is supplied ("proves integrity, not authorship"); `VERIFY.md` tells readers to get the key independently; keys in `keys/` must be named by their key ID | Public key page, key transparency log, fingerprints in contracts |
| S | Key ID collision / mismatch tricks | L | `VerifyEnvelope` requires `keyid == KeyID(trusted pub)`; key ID = SHA-256 of raw key | — |
| T | Signature of a plan replayed as a manifest signature | M | DSSE PAE binds `payloadType` (`evidence.PAE`); test `TestDSSERejectsTypeConfusion` | — |
| R | Publisher later denies signing | L | Ed25519 signatures + RFC 3161 tokens over the signature bytes | Key history with rotation records |
| I | Private key read by another local user | H | File mode `0600`; demo keeps the private key outside the pack directory (`<out>/keys/`). With `--kms-key` there is no private key on the host (ADR-0020) | Retire the file key once KMS signs (no command yet, ADR-0020 §8) |

### 3.2a AWS KMS signer — TB9 (built, ADR-0020; tested against a contract fake only)

| STRIDE | Threat | Impact | Mitigation in code | Planned |
|---|---|---|---|---|
| S | Stolen AWS credentials sign false packs | H | The IAM policy allows only `kms:Sign` (with `kms:SigningAlgorithm` = `ED25519_SHA_512`, `kms:MessageType` = `RAW`) and `kms:GetPublicKey` on one key (`docs/user-guide/KMS_SIGNING.md`); credentials only from the AWS default chain, never from flags or repository files (`kmssign.NewClient`) | Short-lived role credentials; CloudTrail review of `Sign` calls; revoke the key in the history (`compromisedSince`) on suspicion |
| S | A wrong KMS endpoint, a re-pointed alias or another key's ARN supplies a key the publisher did not intend | H | The KMS key signs only if the signed key history allows its key ID now (`openSigningPublisher`; test `TestKMSKeyThroughCLI`: alias re-pointed → refused before `Sign`); the key ARN from `GetPublicKey` is pinned for every `Sign` (`kmssign.Open`) | — |
| T | KMS (or a man in the middle) returns a signature for another message or key, a non-Ed25519 signature, or a wrong algorithm label | H | Every signature must name the pinned ARN and `ED25519_SHA_512`, be 64 bytes and verify locally against the public key before it is used (`kmssign.Signer.Sign`; tests `TestSignRefusesBadAnswers`) | — |
| T | A large payload is signed by digest and the file is swapped | H | Digest statement with size and SHA-256 of the pack file (ADR-0008); verifiers check both (`TestKMSSignedPackTampering`) | — |
| I | Credentials or signed bodies leak into logs | M | SDK wire logging off (`ClientLogMode = 0`, no-op logger); errors carry the KMS error name and key ARN only; tests check the secret never appears in requests or errors | — |
| D | KMS throttling or outage | M | At most 3 attempts per call (`AWS_MAX_ATTEMPTS` cannot raise it), 30 s timeout; the command fails and writes nothing (`TestRetriesAreBounded`, `TestSignTimesOut`) | Server-side generation (ADR-0024): a KMS failure fails the job closed (nothing published); the caller creates a new job. No automatic retry queue |
| R | The publisher denies a KMS signature | L | Same as file keys: the key is in the signed history, every signature is RFC 3161 time-stamped | CloudTrail as a second record |

### 3.3 Time-Stamp Authority — TB3

| STRIDE | Threat | Impact | Mitigation in code | Planned |
|---|---|---|---|---|
| S | Forged token from a certificate that is in the token's bag but did not sign it | H | `VerifyToken` identifies the **actual CMS signer** with `pkcs7.GetOnlySigner` (exactly one signer) and chain-checks *that* certificate, not any certificate in the bag | — |
| S | Token signed by a certificate not authorised for time-stamping | M | Requires the time-stamping EKU on the signer (`hasTimeStampingEKU`) and in chain verification (`KeyUsages`) | — |
| T | Token for different data | H | Imprint must equal SHA-256 of the DSSE signature bytes; SHA-256 required; CMS signature verified by `timestamp.Parse` | — |
| T | The recorded TSA identity is edited, or `plan.tsr` is swapped for a token from another TSA, so a reader is misled about who stamped the run | M | **Built** (PRD FR-EVD-04): `configuration.tsaIdentity` (signer certificate subject, issuer, serial, SHA-256, policy OID, as read from `plan.tsr`) is inside the signed manifest (V03, V15) and the fingerprint (component `tsa`); V16 reads it again from `plan.tsr` and fails on any difference, and warns when `manifest.tsr` has another signer. Tests: `TestTamperedBuildAndTSADetectedByV16`, `TestPlanTokenFromAnotherTSAFailsV16`, `TestManifestTokenFromAnotherCertificateWarnsV16` | — |
| T | Replay of an old TSA response during issuance | L | `HTTPTSA.Timestamp` sends a random 64-bit nonce and checks nonce and imprint in the response | — |
| S | Development TSA mistaken for a trusted one | M | `LocalTSA` subject says "DEVELOPMENT … (untrusted)"; manifest `tsa` = `local-development-tsa`; V04 warns when using a shipped root | Contract with a qualified/commercial TSA; root not shipped for real TSAs |
| I | TSA learns content | L | Only a SHA-256 digest is sent | — |
| D | TSA unavailable → no pack | M | 30 s client timeout; run fails closed (no unsigned pack) | Secondary TSA; queued retry |
| T | TSA certificate or algorithm weakens over 30 years | M | **Built** (ADR-0022): `emctl archive renew` adds an RFC 3161 archive timestamp over the pack digest and every earlier token; V21/P12 check that each renewal covers the unchanged pack and was made while the timestamps it preserves were valid; `emctl archive status` prints the renew-before date. Tests: `TestRenewalMustPrecedeTSACertificateExpiry`, `TestRenewedPackTamperingFailsV21` | Migration away from SHA-256 (new `hashAlgorithm`); revocation checks; redundant chains (RFC 4998 §7) |

### 3.4 Provider APIs and tenant credentials — TB2 (planned connectors; sim today)

| STRIDE | Threat | Impact | Mitigation in code | Planned |
|---|---|---|---|---|
| S | Collector talks to the wrong endpoint (DNS/proxy hijack) and receives fabricated data | H | Today: simulator on `127.0.0.1` only | TLS with system roots, pinned base URLs per connector, base URL in fingerprint |
| T | Provider changes behaviour (the thing we test for) | — | Detected by design: rules `rs-1.3.0`; STRUCT-001 raw-schema fingerprint; profiles in `sim/profiles.go` prove detection | Change watcher |
| T | Another actor edits seeded data in the tenant (insider at provider, compromised admin) → false drift | M | `captured` mode + CAPT-001/ID-001 make changes visible; findings never dropped; seed read-back before every run (FR-SEED-02, simulator) within a settle window pre-registered in the signed plan: a deleted, moved or re-parented seeded item makes the run SEED_INCOMPLETE instead of a false FAIL, with a `seed-incomplete` ops alert; stability re-read after collection (FR-SEED-05, simulator): an item the collection missed that is also gone from the tenant is `tenant-instability-suspected` (SEED_INCOMPLETE), never confirmed as provider drift; removing the re-read or the settle record from a pack, or changing the plan's window, is caught by V14 (`internal/evidence/stability_test.go`) | Tenant isolation, one identity per tenant per role, seed read-back, stability re-read and documented settle windows for the real connectors, retention settings captured |
| T | Throttling/5xx cause apparent data loss | M | XPORT-001; verdict INCONCLUSIVE when failing findings coincide with degraded transport (`reconcile.verdict`) | Drift confirmation before alerting |
| I | Tenant credentials leak (logs, packs, CI) | H | No real credentials exist yet; endpoints recorded without credentials | Secrets manager, least-privilege scopes (NFR-SEC-03), quarterly access review |
| E | Over-broad API scopes let a compromised worker reach beyond the test tenant | H | **Partly built** (PRD FR-SEED-04): every connector declares a scope manifest (least-privilege scopes per role, each cited with URL and access date: `sim/m365/gmail/slack.ScopeManifest()`); each run records the declared scopes and the scopes the identities were granted in the signed manifest and the configuration fingerprint (`configuration.scopes`, component `scopes`), and a `SCOPE_EXCESS` warning when a role holds more than it declares; the verifier recomputes the warning (V19) and the run report, `emverify` and the run detail show it. Observation: Gmail from the token response's `scope`, Slack from the `x-oauth-scopes` header; **M365 grants are not observable** (the client-credentials response carries none and Microsoft says not to read the token), so an over-broad M365 grant is not detected by a run | Least-privilege app registrations; separate tenants per provider; Exchange RBAC for Applications scoped to the test mailbox and `Test-ServicePrincipalAuthorization` checks by an administrator (M365); quarterly access review (NFR-SEC-03) |
| T | Someone edits the recorded scopes to hide an over-broad grant | M | **Built**: the scope record is inside the signed manifest (V03, V15) and hashed into the fingerprint (V16); the warnings must equal those recomputed from the declared and granted scopes (V19). Tests: `TestTamperedScopesDetected` | — |
| T/E | A collector (through a bug, a changed nextLink or a tampered response) calls an undocumented endpoint, or the collection code path performs a seeding write that alters the data under test | H | **Built** (PRD FR-REC-02): per-provider allow-list of documented endpoints with a role each (`provider.AllowList`, `m365/gmail/slack/sim.Endpoints()`); every request, server-returned URLs included, is checked before a token is requested (`TestEndpointAllowListRuntime`); the build fails when source builds an unlisted path or names a URL off the listed origins (`TestEndpointAllowListStatic`, `internal/provider/endpointscan`). Query parameters are not part of the list | Record the allow-list hash in the configuration fingerprint |
| R | Provider ToS breach (production monitoring in dev sandboxes) | H | — | Paid tenants; `docs/legal/OPEN_QUESTIONS.md` resolved before production monitoring (NFR-LEG-01) |

### 3.5 Capture store

| STRIDE | Threat | Impact | Mitigation in code | Planned |
|---|---|---|---|---|
| T | Raw capture changed after collection | H | Content-addressed: `Get` re-hashes on every read and returns `ErrCorrupt` on mismatch (`capture.Memory`, `capture.Dir`); files written via temp file + rename and made read-only `0400`; pack root `capturesRoot` signed | Object-lock / write-once bucket policy |
| T | Capture removed or extra capture added to a pack | H | V13: every referenced digest present, count and Merkle root match the manifest, files outside the layout rejected (`unexpectedFiles`); test `TestRemovedOrAddedCaptureIsDetected` | — |
| T | File in `captures/xx/<64 non-hex chars>` smuggled into a pack | L | V13 requires 64 lowercase hex names under the matching shard (`isLowerHex64`; fixed 2026-12-15, `TestSmuggledNonHexCaptureAndBadJSONAreCaught`) | — |
| I | Captures contain personal data | L | Synthetic data only. The fixture loader refuses content that is not provably synthetic (FR-FIX-06, FIXTURE_LANGUAGE.md §1.2): addresses and hosts only on RFC 2606 / RFC 6761 reserved domains or explicitly passed tenant domains, IP addresses only in the RFC 5737 / RFC 3849 documentation ranges, no phone-number-like digit runs unless allow-listed, `author` / `user` and tenant-domain local parts from the fabricated-persona list (`FDL-EMAIL-DOMAIN`, `FDL-URL-DOMAIN`, `FDL-IP-ADDRESS`, `FDL-PHONE-NUMBER`, `FDL-PERSONA`); no tenant domain is committed | Names in free text and scheme-less host names are not recognised (review); verified fictional phone ranges |

### 3.6 Pack distribution — TB4

| STRIDE | Threat | Impact | Mitigation in code | Planned |
|---|---|---|---|---|
| T | Any byte of a pack changed in transit or storage | H | Every file is covered: signatures (V02/V03), readable copies byte-equal to signed payloads (V15), file hashes and Merkle roots (V11–V13), timestamps (V05/V06); test `TestEveryPackFileIsTamperEvident`; demo step 4 | — |
| T | Extra misleading file added (e.g. a fake "report.pdf") | M | `unexpectedFiles` rejects anything outside the documented layout (V13) | Reports as signed, listed artefacts |
| S | Pack from someone else presented as ours | H | V01 with independently supplied (root) key; V17 links the signing key to it through the key history | Publish the key history on the website |
| T | `VERIFY.md` edited to mislead readers | L | Not signed (known). Text tells readers to get the key independently; the normative procedure is in this repository | Sign it or list it in the manifest |
| I | Pack forwarded beyond intended audience | L | Content is synthetic test data | Pack-scoped auditor access (FR-ADM-05) |
| I | A recipient who needs to know that one item was collected gets the whole pack, and with it every other item | L | **Item inclusion proofs** (FR-EVD-13, `emctl proof`, `EVIDENCE_PACK_SPEC.md` §14): one item, its audit path and the signed plan and manifest; no other item record, no ground truth, collection or raw captures (test `TestItemProofVerifiesForEveryLeaf` checks no such file is in a proof). Residual, documented in §14.3: the manifest's findings about other items travel with the proof, and unsalted leaves let someone who can guess another item's exact canonical record confirm the guess against a sibling hash. Content is synthetic test data | Salted leaves or a redacted manifest view in a later format version, if customers need it |

### 3.7 Verifier (`emverify`) — TB5

| STRIDE | Threat | Impact | Mitigation in code | Planned |
|---|---|---|---|---|
| T | Verifier reports "verified" for a pack that should fail | H | Independent checks V01–V22 (V21 only for a renewed pack); never stops early; recomputes results (V14); exit code 1 on any failure; tests in `evidence_test.go` and `cmd/emverify/main_test.go` | Fix gaps below; second independent implementation from `VERIFYING_EVIDENCE.md` (FR-EVD-09) |
| T | Forged or altered item proof: a changed item, a moved leaf, a wrong tree size or tree, a tampered sibling hash, a manifest of another run, a valid proof of a different item presented as the one asked about | H | `emverify --proof` (I01–I12, `evidence.VerifyItemProof`): strict format (I01); the same signature, time-stamp and key-history rules as V01–V07/V17 (I02–I09); manifest bound to the plan and to the proof's run (I10); RFC 9162 inclusion against the **signed** root at the **signed** tree size, RFC 6962 domain separation so no inner node can pose as a leaf (I11); expected item key and run (I12, `--item`, `--run`). Tests: `internal/evidence/proof_test.go` (every leaf of real packs; each tampering case; re-signed manifest with another root; wrong key; another run's manifest; digest-statement packs; property test over random trees of sizes 1–33, 63–65, 127, 129), `internal/merkle/probes_test.go` (98 reference probes of transparency-dev/merkle), `cmd/emverify/proof_test.go`, demo step 4b. V11/V12 now also check the signed item counts the proofs use as tree sizes | — |
| T | Re-signed manifest displays a different verdict than the evidence supports | H | V14 binds `manifest.results` to `resultHash` and requires the recomputed verdict to equal the shown one; the text report states any mismatch (fixed 2026-12-15, `TestResignedDisplayedVerdictIsCaught`) | — |
| T | Ground-truth catalogue or seed log relaxed after the plan | H | V09 compares `plan.groundTruthSha256` with the manifest, and V11 with the file (fixed 2026-12-15, `TestGroundTruthCatalogueChangedAfterPlanIsCaught`) | — |
| T/I | Server hands out an altered or unverified pack as evidence, or a path trick reads files outside the pack | H | **Built** (`GET /api/v1/runs/{runId}/pack`): served only when the pack verifies on the request; each file is read once and the ZIP is built from the bytes that were verified (no time-of-check/time-of-use gap); the run directory and every entry must be regular files under `os.Root` (symlinks, other file types and files outside the pack layout are refused); size and entry limits; the recipient re-verifies offline with `emverify`, so the server is not trusted | Signed downloads are not needed: the pack carries its own signatures |
| T/E/D | **Hostile ZIP archive given to `emverify`** (PRD UJ-7: a reader verifies the ZIP they were sent): zip-slip (`..`), absolute paths, symbolic links or devices, duplicate or case-colliding names that unpack differently on different systems, encrypted or unusual compression, a zip bomb, millions of entries, a huge central directory, or files outside the pack layout dressed up as evidence | H | **Built** (`internal/packzip`, `emverify PACK.zip`): the archive is recognised by its signature and refused (exit 2, nothing verified) unless every entry is a regular file (or an empty directory entry of the layout) under one top-level directory, with a clean UTF-8 name (no `..`, `.`, empty segment, leading `/`, backslash, colon or control character), no duplicate even ignoring case (Unicode simple folding), not encrypted, Store or Deflate only, and inside the run or period pack layout (`evidence.PackPathAllowed`, `bundle.PathAllowed`, the same rules the server's ZIP writer `packzip.Write` enforces). Limits: 100,000 entries, 256 MiB per file, 1 GiB in all, 64 MiB of central directory (read from the end records before Go's reader parses the list); decompression stops one byte past the limit whatever the header declares. Files are decompressed once into an in-memory, read-only `fs.FS` that the verifier reads (`evidence.VerifyFS`, `bundle.VerifyFS`): nothing is extracted, so there is no path to escape and the bytes verified are the archive's bytes. A CRC-32 mismatch fails check Z01 while the evidence checks still name the changed file. Tests: `internal/packzip/packzip_test.go` (each rule, zip bombs with honest and lying headers, ZIP64 entry count, `fstest.TestFS`), `cmd/emverify/zip_test.go` (server download → `emverify` passes; one flipped byte → V12 fails, with and without a fixed-up CRC; period pack zipped with `zip -r`) | Residual: up to about 1 GiB of memory for an archive at the limits; names in local headers are not compared with the central directory (only the central directory's names are used); the manual `unzip` route depends on the unzip tool (VERIFYING_EVIDENCE.md, "Verifying a ZIP archive") |
| S | Trojaned verifier binary | H | Open, small Go code. **Built:** reproducible release builds (`CGO_ENABLED=0 -trimpath`, from the committed tree), checked in CI by building every binary twice from two paths; `SHA256SUMS`; a CycloneDX SBOM per binary from its embedded build information; anyone can rebuild and compare (`docs/RELEASING.md`) | Signed releases with a key separate from the evidence key (founder decision, FR-CLI-02, NFR-SEC-04) |
| D | Malicious pack exhausts verifier memory (huge files, deep JSON) | L | For a ZIP archive: entry, per-file, total and central-directory limits (row above). For a directory: none | Size limits per file for directories |
| D | Old pack fails because verifier has a newer rule set (V10) | M | The verifier keeps every released rule set (registry in `reconcile/rulesets.go`) and recomputes under the pack's; an unknown rule set fails V10 with the reason | A committed test pack per released rule set must keep verifying |
| I | Verifier leaks pack content | L | No network code in the verify path | — |

### 3.8 Web app and API — TB6 (partly built; authentication in §3.8b)

| STRIDE | Threat | Impact | Planned mitigation |
|---|---|---|---|
| S | Account takeover | H | **Built:** OIDC sign-in with an explicit allow-list, server-side sessions, API tokens stored as hashes (ADR-0010, §3.8b). Planned: SAML; MFA is the identity provider's (no local accounts) |
| E | Cross-organisation access; role bypass | H | **Built:** server-side RBAC after the PRD matrix (FR-ADM-02, ADR-0013, §3.8c): every route declares a permission, one central check, deny by default. **Built:** several organisations on one server, each with its own store and credential files, the organisation taken from the credential (FR-ADM-04, ADR-0018, §3.8d), with route-table and fuzz tests |
| T | Failing runs hidden from a pack | H | **Built for the CLI path:** period pack (`internal/bundle`) includes every run the ledger records in the period, whatever its verdict; the verifier recomputes the run list from the hash-chained ledger and fails P05/P08 if any run is missing; streams that stopped running are listed with zero runs. **Built for the web app's preview** (ADR-0012): `GET /api/v1/packs/preview` and the Packs page use the same selection (`bundle.Select`) as the builder and P05/P06; there is no parameter, checkbox or button that removes a run (any other parameter is 400, `runsCanBeExcluded` is always false); narrowing the period or streams is recorded in the signed index and the left-out streams are shown. **Built for server-side generation** (ADR-0024): a job uses the same `bundle.Select` and `bundle.Build`, accepts no field that removes a run (unknown fields are 400), `If-Match` ties it to the preview the person approved (412 when the ledger moved), and the server verifies the ZIP as `emverify` reads it before offering it |
| T / I | Preview suggests a pack that differs from the one built (a pack without the failing runs seems possible, or the shown command builds something else) | M | **Built** (ADR-0012): the preview is computed only from a ledger that verifies on the request; its run list is `bundle.Select` of the signed index; a test runs the shown `emctl bundle` command as shown and checks the pack lists exactly the previewed runs and verifies; the command quotes every value for a POSIX shell and uses `$EM_…` placeholders, so it reveals no server paths; fractional-second bounds are refused because the index records whole seconds. Residual: runs recorded after the preview are in the pack too (the response says so); plan versions shown come from manifests whose hash matches the ledger but are not verified per request (P08 checks them in the built pack) |
| R | User denies an action | M | **Built:** tamper-evident append-only audit log of every request, sign-in and sign-out, per organisation (FR-ADM-03, ADR-0021, §3.8e) |
| T | Webhook spoofing / replay | M | **Built for alerts** (`internal/alert`): HMAC-SHA256 over `timestamp.body`, receiver-side tolerance window and constant-time compare (`alert.VerifySignature`), dedup by alert ID and by `Idempotency-Key` (the delivery ID, stable across retries), https only, redirects not followed, secret only from an environment variable (FR-ALR-03) |
| I | Alert delivery history, retry progress lines or the delivery-history API leak a webhook or chat URL (bearer credentials in path or query), the webhook secret or alert payloads | M | **Built** (`alert.History`, `alert.Redact`): the history records the destination by kind and host only; a receiver's answer has the endpoint, its path and query replaced by `[redacted]`, any other URL by `[url]`, control characters dropped, 300-byte cap; no secret, signature, password or payload is written. `GET /api/v1/alerts/deliveries` needs `alerts:admin` (it names the destinations). Tests: `TestHistoryRedaction`, `TestAlertsHistoryAndRedeliver`. The history file is `0600` in the store and not encrypted |
| D | A down or hostile alert receiver blocks all alerts, or retries hammer it | L | **Built** (`alert.Dispatcher`): at most 4 attempts per delivery per dispatch with exponential backoff and jitter; `Retry-After` honoured (a long one defers to a later dispatch); no retry on 4xx other than 408/429; other destinations still get the alerts; a delivery failing for 24 hours fails for good (recorded, shown as an ops alert, redeliverable) so it no longer holds back the cursor. Collection never waits on alerts. Residual: a receiver that answers 2xx and then drops an alert cannot be detected by the sender |
| I | Chat webhook URL leaked (Slack and Teams URLs are bearer credentials) | M | **Built** (`alert.Chat`): the URL is read only from an environment variable, never a flag or file; errors and logs name the host only; https only; redirects not followed. Alert text holds synthetic test data only. Rotation is in the chat tool |
| I/T | Alert email read or altered in transit; SMTP password leaked | M | **Built** (`alert.Email`): STARTTLS required (or implicit TLS), TLS 1.2+, certificates checked; plain text only to loopback; AUTH only over TLS; password only from an environment variable; plain addresses only and line breaks stripped from the subject (no header injection) |
| I/T | Weekly report email read or altered, or a report sent that does not match the record | M | **Built** (`emctl weekly --email-to`, `schedule --weekly-email-to`): the same transport as alert email; attachments are the files on disk and the PDF must render from the JSON or nothing is sent; the text lists each attachment's SHA-256 and the ledger head hash, so a recipient can check the JSON against the ledger with `emctl weekly`; `.sent.json` records hashes and a recipient count, not addresses; attachment names, content types and extra header names are checked (no header injection). Mail is not signed (S/MIME is not built) |
| I/E | Alert routes file used to leak credentials or send alerts to an attacker's receiver | M | **Built** (`alert.LoadRoutes`): the file holds environment variable names, never URLs with tokens or secrets; strict YAML (unknown fields refused); every destination passes the same checks as the flag-configured sinks (https only, no redirects, TLS for email); `--dry-run` shows where each alert would go. Whoever can edit the file can add a receiver, so it belongs with the rest of the operator's configuration |
| I | API keys leaked | M | **Built:** shown once, stored as SHA-256 only, revocable without restart, expire after 90 days by default (`emctl tokens --expires`, §3.8b); scoped (`read` by default; `pack:generate` and `alerts:admin` only when asked for, ADR-0013), so a leaked read token will not be able to generate packs |
| T/I | Script injection or framing of the web app | H | **Built:** the embedded app is served under `default-src 'self'` with no inline script or style, `frame-ancestors 'none'`, `form-action 'none'`; no `dangerouslySetInnerHTML`; external links only for http(s), with `noopener noreferrer`. The app's files are public (no data); every API call is authenticated (`docs/architecture/API.md`, "Web app") |
| D | Abuse of pack generation | L | **Built** (ADR-0024): `pack:generate` only; `Idempotency-Key` replays return the same job (the write API's parser and per-caller keys, ADR-0023 §3); at most `--pack-workers` jobs run at once, 4 queued or running and 200 kept per organisation (`429 too-many-jobs`); each result capped (`--pack-max-bytes`, sized before copying); results deleted after the retention. Residual: no per-caller request rate limit |
| S/E | **The server signs in the publisher's name** (a stolen `pack:generate` credential, or a compromised server host, produces signed packs) | H | **Built** (ADR-0024): the key is named by the operator (`--pack-key` or `--kms-key`), never taken from a request and never a default file; it must be valid now in the key history (checked on every create and before signing); with `--kms-key` the private key stays in KMS and the host holds only `kms:Sign` on one key (ADR-0020); every create and download is in the audit log, fail-closed for create; each signature is bound to a job and a bundle ID; a session's writes need its CSRF token and this server's origin (ADR-0023 §1). Every generated pack still lists every run (no exclusion), so a misused key cannot hide a FAIL run | A compromised host can sign while it runs; detection is the audit log and the key history (revoke the key). A separate signing worker that holds the key away from the web-facing process is future work (ADR-0024 "Not decided"). `--pack-key` is for development |
| T | Back-filling drift history | H | `internal/drift` ledger: hash-chained entries, replay on load, observations older than the stream's latest run rejected (`ErrOutOfOrder`); each entry names a signed, RFC 3161 time-stamped manifest; slots without a run are recorded as gap entries; daily signed ledger heads (ADR-0009, P11) |

### 3.8a Change watcher — fetches public provider documentation (built)

| STRIDE | Threat | Impact | Mitigation |
|---|---|---|---|
| T | Hostile or malformed feed (XML entity expansion, huge body) | M | Feeds and CSDL documents with a DTD refused; strict decoders; 64 MiB body cap; 2-minute timeout; https only (loopback http for tests); no credentials sent (`internal/watch`) |
| T | Change log edited to hide or invent a provider change | M | Change and link logs are hash-chained and verified on every load (`watch.LoadChain`) |
| R | A link "explains away" a drift event with no owner | M | Links are recorded only by a named person with a written reason; machine suggestions are marked as such; rules suggest, nobody but a person links (FR-WAT-04) |
| I | Feed reveals customer data | L | The feed holds stream names, rule IDs and signatures only — no item content; suspected events are not published |
| S | Feed links point at an attacker's host (Host-header injection) | L | Feed site URLs come only from `emserver --public-url`, checked at start (absolute http(s), no credentials, query or fragment); never from the request. Without it the RSS feed is 404 and the JSON feed names no site. Item links are published only when they are http(s) |
| R | The public changelog blames a provider for drift we caused, or for an unreviewed suspicion | M | Entries need a confirmation, no configuration change anywhere in the episode, and a named person's documented/undocumented link with a reason; machine suggestions never count; a publication delay (default 7 days); the tool only writes files, and publishing is the founder's decision (legal question #12) (`internal/report/changelog.go`) |

### 3.8b Authentication — `emserver` ↔ browser, automation and the identity provider — TB6/TB8 (built)

ADR-0010. The browser holds only an opaque session cookie; ID tokens are validated and dropped on
the server; API tokens are stored as SHA-256 hashes. Code: `internal/api/auth.go`,
`internal/oidc`, `internal/apitoken`; tests: `internal/api/auth_test.go`,
`internal/oidc/oidc_test.go`, `internal/apitoken/apitoken_test.go`, `cmd/emserver/main_test.go`.

| STRIDE | Threat | Impact | Mitigation in code | Residual / planned |
|---|---|---|---|---|
| S | Anyone with a Google or Entra account signs in (multi-tenant app, no tenant check) | H | No default rule: OIDC without `--oidc-allow-email/-domain/-subject` is a startup error; email and domain rules need `email_verified: true` (JSON `true` only); ASCII-only case folding (no Kelvin-sign look-alikes); domain match is exact (`TestAllowList`) | Entra tokens normally lack `email_verified`, so Entra deployments must use subject rules |
| S | Forged ID token: `alg: none`, HS256 keyed with the RSA public key, key from a header (`jku`, `jwk`), weak key, wrong issuer or audience, replay | H | `oidc.VerifyIDToken`: RS256/ES256 only, alg must match the JWK's type, keys only from the issuer's JWKS over https, RSA ≥ 2048 bits, EC point on curve, signature before claims, `iss` exact, `aud`/`azp`, `exp`/`iat` ± 2 min, `nonce` bound to the login (`TestVerifyIDTokenRejects`, `TestCallbackIDTokenErrors`) | — |
| S | Mix-up or redirect to a fake IdP | M | Discovery `issuer` must equal the configured one; endpoints https; redirects only to the same host; RFC 9207 `iss` on the callback checked when present | — |
| S | Authorization code injection or theft | H | PKCE S256 with a 32-byte verifier kept server-side; confidential client (`client_secret_basic`); code redeemed once by the IdP | — |
| S/T | Login CSRF and **session fixation** (victim's browser signed in to the attacker's account, or a pre-set session ID) | M | `state` is single use, ≤ 10 min, and bound to the starting browser by the `__Host-em_login` cookie; a new random session ID at every sign-in, the browser's previous session ended; `__Host-` prefix stops sibling subdomains from setting the cookie (`TestCallbackStateErrors`, `TestLoginFlowDetails`) | — |
| T | **CSRF** on state-changing routes | M | `POST /auth/logout` requires an `Origin` naming this server (`TestLogout`). Every API write (alert routes, grants, fixtures and the pack jobs, ADR-0024) goes through one rule (ADR-0023 §1, §3.8f): a session caller must send the session's CSRF token (`X-CSRF-Token`, from `GET /api/v1/me`; made by `startSession` for every sign-in method) and come from this server's own origin (`Origin`, or `Sec-Fetch-Site: same-origin`) (`TestWriteCSRF`, `TestPackJobPermissions`); cookies SameSite=Lax; no CORS headers | — |
| T | **Open redirect** through `next` after sign-in | M | `next` must be a local path: no `//`, no backslash, no control characters, no scheme or host; else `/`; kept server-side, not in the URL the IdP sees (`TestSafeNext`) | — |
| I | **Session or token theft** (XSS, logs, disk) | H | Cookie HttpOnly, Secure, `__Host-`; the web app never receives a token; tokens, cookies, codes, state, nonce, secret and ID tokens never logged (asserted in tests); token file holds hashes only, mode 0600; the client secret only from an environment variable | A token created with `--expires never` never expires (the default is 90 days); a stolen token is limited to its scopes (ADR-0013); a stolen session cookie is valid up to 1 h idle / 12 h absolute |
| I | Unauthenticated read of stream names, drift feed or run data | M | Every route except health, the OpenAPI document and `/auth/*` needs a session or token; unknown paths answer 401 (no enumeration); non-loopback without auth refused at start unless `--no-auth-behind-proxy` | With `--no-auth-behind-proxy` the proxy must authenticate every request |
| E | **IdP compromise** or a malicious IdP administrator | H | Not preventable by the relying party: whoever controls the IdP can sign in as any allowed subject. Limits: the allow-list (an IdP admin must still produce an allowed email or subject), audit log of every sign-in with subject and email, sessions ≤ 12 h | Choose the IdP the customer already trusts for their other systems; every sign-in is also in the tamper-evident audit log (ADR-0021) |
| D | Memory exhaustion via `/auth/login`, or **anonymous lockout**: one client fills the pending-login table so nobody can sign in | M | At most 1000 pending logins (expired after 10 min, purged at the cap), 10 000 sessions; IdP bodies capped at 1 MiB, 10 s timeouts; JWKS refetched at most once a minute on unknown `kid`. **Per-client limits** shared with SAML (ADR-0025 §9): a token bucket (20 starts, then one per 3 s) and at most 50 pending sign-ins per client, else 429 `rate-limited` with `Retry-After`, audited; IPv6 grouped by /64; at most 10 000 tracked clients (`TestPendingLoginLimit`, `TestLoginStartLimits`, `TestPendingPerClient`, `TestLoginBucketTableBound`, `TestJWKSRefetchAndKeyChecks`) | A distributed attacker with more than 20 addresses (or /64s) can still fill the 1000 pending logins; behind a reverse proxy without `--trusted-proxy` every client shares the proxy's bucket (R25) |
| S/E | An OIDC subject equal to a SAML subject (`saml:` + NameID) matches a roles-file entry meant for a SAML user | M | OIDC sign-ins whose `sub` starts with `saml:` are refused (403, audited `refused`); `--oidc-allow-subject saml:…` is a configuration error (`TestOIDCSubjectSAMLPrefixRefused`, `TestAuthConfigErrors`) | — |
| R | A person denies signing in or a script denies a call | L | slog audit lines: sign-in succeeded/refused/failed (subject, email), signed out, API token used (name, method, path) | **Built:** the same events and every request are also entries in the tamper-evident audit log (ADR-0021, §3.8e); the slog lines themselves are not tamper-evident |
| D | Restart or crash signs everyone out | L | Documented (sessions are in memory) | Sessions in Postgres (ADR-0002) |

### 3.8b-SAML SAML 2.0 sign-in — `emserver` ↔ browser ↔ SAML identity provider — TB6/TB8 (built)

ADR-0025. SP-initiated Web Browser SSO only; the browser still holds only the opaque session
cookie of §3.8b. Code: `internal/samlsp`, `internal/api/saml.go`, `cmd/emserver/saml.go`; tests:
`internal/samlsp/*_test.go`, `internal/api/saml_test.go`, `cmd/emserver/saml_test.go`,
`web/e2e/saml.spec.ts`.

| STRIDE | Threat | Impact | Mitigation in code | Residual / planned |
|---|---|---|---|---|
| S | **XML signature wrapping**: the signature verifies over one element while the SP reads another (a forged assertion before/after the signed one, the signed one moved into `Extensions` or `Advice`) | H | Exactly one `Assertion` in the document, a direct child of `Response`; `ds:Signature` only directly under `Response` or `Assertion`; one `Reference` to `#` + the element's own ID; only the element goxmldsig returns as verified is read (`TestTamperedAndWrapped`, `TestSAMLRefusals` "signature wrapping") | Our own SP code (ADR-0025 chose it over `crewjam/saml` v0.5.1, which has GO-2026-6909); to be included in the first external penetration test |
| S | **Unsigned or partly signed assertion** (only the Response signed, or nothing signed) | H | The `Assertion` must carry its own valid signature, always (`TestRefused` "unsigned assertion", "only the Response signed"; E2E "unsigned assertion") | IdPs set to sign only the Response must be changed (operator guide) |
| S | Signature by a key the IdP does not hold, weak keys or algorithms (SHA-1, RSA < 2048, certificate in the message) | H | Only certificates from the IdP metadata the operator configured; RSA ≥ 2048; RSA-SHA256/384/512 and SHA-256/512 digests only; exclusive canonicalisation without comments; goxmldsig v1.6.1 (GO-2026-4753 and GO-2026-6821 fixed) | Metadata (and its `validUntil`) is read at start only; an IdP certificate rollover needs the metadata file updated and a restart; while the metadata lists two signing certificates, a signature without `KeyInfo` is refused (goxmldsig "Missing x509 Element"; fails closed, ADR-0025 §9) |
| S | **NameID spoofing** by comments (`a@x.com<!---->.evil.com`) or a NameID in a foreign namespace | H | Comments, DOCTYPE and processing instructions refused before parsing; elements matched by namespace and local name (`TestTamperedAndWrapped` "comment inside the NameID", `TestForeignNameIDSigned`) | — |
| S | Assertion for **another SP** or another ACS (audience / recipient confusion), or an IdP other than the configured one | H | Every `AudienceRestriction` must name our entity ID; bearer `Recipient` = our ACS URL; `Destination` = our ACS (required on a signed Response); both `Issuer`s = the IdP entity ID (`TestRefused`) | — |
| S/T | **Replay** of a captured Response, **unsolicited (IdP-initiated) Response**, login CSRF / session fixation onto the attacker's account | H | `InResponseTo` must equal the request ID that this browser's single-use `__Host-em_saml` cookie maps to (≤ 10 min); assertion IDs kept in a replay cache until their `NotOnOrAfter` (≤ 24 h); IdP-initiated sign-in not supported; a new session ID at every sign-in (`TestSAMLReplay`, `TestSAMLRefusals`) | The replay cache is in memory: after a restart a replay still fails on the missing request binding |
| S | Expired or not yet valid assertion | M | `Conditions` and bearer times, `IssueInstant` not before the request, `SessionNotOnOrAfter` caps the session; 2 min skew (`TestRefused`, `TestSAMLSessionNotOnOrAfter`) | — |
| E | A SAML-signed-in person matched as an OIDC subject, or anyone the IdP knows signs in | H | Subject is `saml:` + NameID, and OIDC subjects starting with `saml:` are refused (§3.8b), so the two never collide; SAML needs a roles file and a person not named in it is refused (403) at sign-in; organisation binding as ADR-0018 (`TestSAMLOrganisations`) | The email attribute is trusted as verified: configure one the IdP's administrators control |
| D | XML bombs, deep nesting, huge documents, quadratic canonicalisation | M | ≤ 512 KiB form body, ≤ 256 KiB XML, depth ≤ 24, ≤ 20 000 elements in the document and ≤ 900 in the assertion, no entities; only exclusive canonicalisation (GO-2026-6821 class); ≤ 1 000 pending SAML sign-ins (`TestMalformedInput`, `TestAssertionElementLimit`, `TestSAMLLoginLimits`) | — |
| D | **Anonymous lockout or CPU** through `GET /auth/saml/login`: each start signs an AuthnRequest (one RSA signature) and holds a pending sign-in | M | The per-client limits of §3.8b, shared with `/auth/login` (one bucket and one pending count per client for both routes; `TestLoginStartLimits`) | As §3.8b: many addresses can still fill the 1000 pending sign-ins (R25) |
| I | Attacker-chosen bytes from a posted Response written to the server log | L | The log detail of a failed sign-in is at most 200 printable ASCII bytes and names only fixed words, element positions or line numbers; goxmldsig messages pass only from an allow-list of its fixed texts (`TestErrorDetailBounded`, `TestSAMLLogDetailBounded`) | — |
| I | Assertion content, keys or cookies in logs or the audit log | M | The audit entry has a reason category only; the SAMLResponse, signature values, attribute values (other than the email), the request ID, cookies and the SP key are never logged (`TestSAMLNothingSecretLogged`); the SP key file is never logged and a readable key file is warned about | — |
| I | Assertion read by a network observer | M | HTTPS to the ACS (required unless loopback); encrypted assertions are not supported, so TLS is the only confidentiality layer | Assertion encryption, if a customer requires it, needs an SP decryption key on the server (new ADR) |
| R | A person denies a SAML sign-in | L | `auth.saml-sign-in` audit entries (ok / refused / failed with reason) in the tamper-evident log (ADR-0021) | — |

### 3.8c Authorisation — roles file and token scopes — TB6 (built)

ADR-0013. Code: `internal/authz`, `internal/api/authorize.go`, `internal/apitoken` (scopes);
tests: `internal/authz/authz_test.go`, `internal/api/authorize_test.go`, the contract test,
`cmd/emserver/main_test.go`, `cmd/emctl/tokenscmd_test.go`; External Auditor grants (ADR-0013
§4): `internal/grant`, `internal/api/grants_test.go`, `cmd/emctl/grantscmd_test.go`,
`web/e2e/auditor.spec.ts`. Since ADR-0024 (2026-12-18) the four pack job routes declare
`pack:generate`, the first permission above `read` that lets a caller make the server sign.

| STRIDE | Threat | Impact | Mitigation in code | Residual / planned |
|---|---|---|---|---|
| E | **A route added without a permission check** (the usual way RBAC is bypassed) | H | Each route declares `route.Perm`; `api.New` refuses an empty or unknown one, or one that disagrees with the public paths; the check is one wrapper around every handler, not code in each handler; `TestRoutesDeclarePermissions` pins the route → permission table; the contract test requires `403` on exactly the operations that need a permission and sends each a caller without it | — |
| E | **Privilege escalation by a token-file format change**: old tokens or a missing field read as "all scopes" | H | A line without `scopes` has exactly `read`; a present `scopes` must be a non-empty, known, unrepeated, canonical list or the whole file is refused (at start) or every token is refused (while running); `emctl tokens new` without `--scope` writes `read` explicitly | — |
| E | **A person missing from the roles file gets access** (allow-list admits a whole domain) | H | With `--roles`, no entry means no permission: 403 on every route but `/me` (`TestRoleMatrixOnRoutes`); decided per request | Without `--roles` every allowed person has `read`, by design (backward compatible); write permissions need a role |
| E | **External Auditor sees the whole run store** instead of one pack | H | The role grants no permission. Access comes only from a grant (ADR-0013 §4, `internal/grant`) that names runs, and opens four `GET` routes of those runs: detail, report, PDF and pack (`grantRoutes`, pinned by `TestGrantRoutesPinned`; `api.New` refuses a grant route that is not a `GET` of one run needing `read`). Every other route and every other run answers 403 (`TestGrantToken` walks the whole route table) | Period packs are not grantable until the server stores them |
| E | **Unauthenticated caller gets write rights** (loopback, or `--no-auth-behind-proxy` with a proxy that only authenticates) | H | Without authentication a caller has `read` only; no reserved permission is granted (`TestReservedPermissions`) | — |
| S/E | **Role by email**: an unverified address, a reassigned address or a look-alike matches an Owner entry | H | Email entries need `email_verified: true` (JSON `true`); ASCII-only case folding (no Kelvin-sign look-alikes); exact address; a `subject` entry wins over an email entry; Entra should use subjects (its docs say not to use `email` for authorisation) | An identity provider that marks a reassigned address verified still matches; prefer subjects for Owner and Admin |
| T/E | **Roles file edited** to grant someone Owner | H | The file is configuration on the server host, like the token file and the allow-list flags; strict parsing; the server logs the roles file at start and every refusal | **Residual:** whoever can write the file holds every right; changes are not signed or audited. Keep it mode 0600, owned by the operator, in configuration management. The audit log records each request's role as resolved then, so a role change shows in later entries, but the edit itself is not recorded. Planned: role management through the app with its own audit entries |
| D/E | **Broken roles file** (bad edit, partial write) | M | Invalid at start: `emserver` exits 2. Invalid while running: nobody has a role (fail closed, not open), the error is logged on each refused request; the fix applies on the next request (`TestRolesFileReload`) | A typo locks everyone out until fixed; write the file atomically (rename) |
| S | **Identity-provider group claim forged or misread** | M | Not used: roles come only from the server-side file (ADR-0013 §5) | Group claims are `UNVERIFIED` future work |
| I | 403 confirms that a route exists | L | Routing comes before authorisation, but the routes are public in `openapi.yaml` anyway; the detail names only the caller's own role or token and the missing permission, never other people or file paths | — |
| S/E | **Auditor grant token stolen or leaked** (mail, chat, a log) | H | `ema_` prefix so secret scanners can recognise it; 256 random bits; shown once; only its SHA-256 is stored; never logged (tested); every grant expires (30 days by default, at most 365; `never` refused); `emctl grants revoke` applies on the next request; the token opens only the grant's runs, read-only | A bearer token is not bound to a device or person: whoever holds it reads the granted runs until expiry or revocation. Send it over a secure channel; prefer a person grant (sign-in) where the auditor can sign in |
| I | **Timing attack on grant token comparison** | M | The presented token's SHA-256 is compared with every token grant's hash using `crypto/subtle.ConstantTimeCompare`, without stopping at a match | — |
| E | **Expired or revoked grant still honoured** | H | Expiry and revocation are checked on every request against the server's clock (`Options.Now`; tests use an injected clock, one second before and at expiry); the grants file is re-read when it changes; a person's grants are looked up per request, so a running session loses them at once | A wrong server clock moves every expiry; run NTP |
| E | **A grant widens another role, or admits an unknown person** | H | A person grant counts only while the roles file gives the person `External Auditor`; a Viewer's grant adds nothing; a person the roles file does not name gets 403 even with a grant (`TestGrantSession`) | — |
| S/E | **Person grant matched by a reassigned or unverified email** | M | Email grants need `email_verified: true` and match ASCII case-insensitively only; subject grants match exactly | As for roles: prefer `--subject` grants, especially with Entra |
| T/E | **Grants file edited** to give someone access, or extend an expiry | H | Configuration on the server host, mode 0600, written atomically by `emctl grants`; strict parsing (no expiry beyond 365 days, no unknown fields); an invalid file stops the start, and while running honours no grant (fail closed, logged) | **Residual:** whoever can write the file can grant any run; changes are not signed or audited (edits on the host are outside the audit log, ADR-0021). No HTTP route writes grants |
| R | **An auditor's views cannot be proven** | M | Each request a grant opens is logged (`auditor grant used`: grant, subject, run, path) | **Built** (ADR-0021): every request of a grant holder, opened or refused, is an entry in the organisation's tamper-evident audit log (`TestAuditRecordsRequests`, `TestAuditMultiOrg`); a grant made with `--audit-log` lets the auditor export and verify that log. Residual: see §3.8e |
| I | **Grant holder learns about other runs** | L | A run outside the grant answers 403 whether or not it exists (no existence oracle); `/me` lists only the caller's own grants; the report and pack come from the run's own pack | The run detail's `ledger` block shows the whole ledger's entry count and head hash (not its content) |
| R | A role change or a refused request cannot be attributed | M | slog `permission denied` lines (reason, subject, role, token name, permission, path); **built:** every refusal is also an audit entry (outcome `denied`, ADR-0021) | Role changes themselves are host edits, not recorded |

### 3.8d Several organisations on one server — `emserver --orgs` — TB6 (built)

ADR-0018 (PRD F-ADM-06, FR-ADM-04). Code: `internal/orgs`, `internal/api/org.go`,
`internal/api/server.go` (dispatch), `cmd/emserver` (`--orgs`), `cmd/emctl/orgscmd.go`; tests:
`internal/api/orgs_test.go` (including `FuzzOrgIsolation`), `internal/orgs/orgs_test.go`,
`cmd/emserver/main_test.go`, `cmd/emctl/orgscmd_test.go`, `web/e2e/orgs.spec.ts`.

| STRIDE | Threat | Impact | Mitigation in code | Residual / planned |
|---|---|---|---|---|
| E/I | **A credential of organisation A reads B's runs, packs, reports, drift, gaps, alert deliveries, change log or fixtures** | H | No route takes an organisation. Each organisation has its own handler set built at start over its own store, keys, watcher directory and credential files, with no reference to another; the front dispatches by the credential only. `TestOrgIsolationRouteTable` walks the whole route table with every credential kind of each organisation (runs of both organisations and an unknown one, queries naming both) and requires the same answer as a single-store server over the caller's own store, and no run ID or ledger hash of the other organisation; `FuzzOrgIsolation` does the same for arbitrary queries and headers | — |
| S/E | **Organisation chosen by the client**: an `org` parameter, a header (`X-…-Org`, `Forwarded`, `Host`) or a path | H | Nothing in the request selects an organisation: `org` is `400` on every API route (strict query check), and no header is read for it (tested with hostile headers and in the fuzz test). `/auth/login?org=` only asks; the callback binds it only when that organisation's roles file names the person | — |
| S | **A token valid in two organisations** (the same hash in both files, by copy or edit) resolves to the wrong one | H | At start (`emserver`, `emctl orgs check`) a token or grant-token hash in two organisations' files is refused. While running, a hash found in more than one file (valid, expired or revoked) is refused with 401 and logged as an error, never resolved (`TestOrgTokenBinding`) | — |
| E | **A dispatch bug** hands A's identity to B's handlers | H | Each organisation's permission check refuses an identity whose organisation is not its own (500, logged), on every route (`TestOrgHandlersRefuseForeignIdentity`) | — |
| T/I | **Configuration that shares data**: two organisations on the same store, token, roles, grants or watcher path, or one store inside another, also through hard or symbolic links | H | `internal/orgs` refuses at start: cleaned paths must be distinct, `os.SameFile` across every owned path, no store or watcher directory inside another organisation's (after resolving symbolic links); the same checks in `emctl orgs check` | Operator-supplied public keys and TSA roots may be shared on purpose (public trust anchors) |
| I | **A person learns which organisations exist** through sign-in | L | An unknown organisation, one that does not name the person, and a person named by none get the same "Not allowed" page (tested byte for byte); the reason is logged only. `/me` lists only the caller's own memberships | Organisation IDs are not secret: they appear in logs and in `/me` |
| E | **Session falls back to "every allowed person reads"** in an organisation without a roles file | H | With `--orgs`, membership is explicit: an organisation without a roles file admits no session; with no authentication at all, or `--no-auth-behind-proxy`, `emserver --orgs` does not start | — |
| S | **A person removed from an organisation keeps reading it** with a running session | M | Permissions are decided per request from the session's organisation's roles file (403 after removal, tested) | The session stays bound until it ends (≤ 12 h); `/me` still answers |
| I | Log lines of one organisation read by another | L | Log lines of an organisation's handlers carry `org=<id>`; the log stream belongs to the operator, not to an organisation | Customers do not see the server log |
| D | **One organisation slows the others** (heavy verification, many requests) | M | The verification slots (`MaxConcurrentVerify`) bound the work per process | Shared by all organisations: no per-organisation quota or rate limit. Run one `emserver` per organisation where that matters (ADR-0018 option A) |
| E | **Compromise of the process** (a bug in shared code) reads every organisation | H | Go memory safety; each organisation's handlers hold references to their own files only | **Residual (R20):** one process and one operating-system user read every store. Use one `emserver` per organisation, under separate users, where the customer requires operating-system isolation |

### 3.8e Tamper-evident audit log — TB6 (built, ADR-0021, provisional)

PRD FR-ADM-03, F-ADM-05. Code: `internal/auditlog` (entries, Memory / File / Postgres stores,
tree heads, exports, verification), `internal/merkle` (RFC 6962 inclusion and consistency
proofs), `internal/api/audit.go`, `cmd/emserver/audit.go`, `cmd/emctl/auditcmd.go`,
`cmd/emverify/audit.go`. Tests: `internal/auditlog/auditlog_test.go` (tamper cases),
`internal/auditlog/audittest` (store conformance, also on PostgreSQL), `internal/api/audit_test.go`,
`internal/api/orgs_test.go`, `cmd/emserver/audit_test.go`, `cmd/emctl/auditcmd_test.go`,
`cmd/emverify/audit_test.go`, `web/e2e/audit.spec.ts`.

| STRIDE | Threat | Impact | Mitigation in code | Residual / planned |
|---|---|---|---|---|
| T | **An entry is edited, deleted, reordered or inserted** in a copy given to an auditor | H | Each entry's RFC 8785 canonical JSON is an RFC 6962 leaf; an export carries a tree head signed over exactly its entries; `emverify audit` recomputes the root (A05) and every inclusion proof (A06) and checks sequence numbers and organisation (A02); tested for each case and for a head signed by another key | — |
| T/R | **The operator rewrites the stored log** and signs a new head over it | H | The File store refuses a file that shrank or whose already-read part changed while it runs; PostgreSQL triggers refuse UPDATE, DELETE and TRUNCATE; `emverify audit --previous` / `emctl audit consistency` prove with an RFC 6962 consistency proof that a later export extends an earlier head (A07) | **Residual (R22):** whoever holds the store and the key can rewrite history and sign a fresh head. Only a head published earlier and kept elsewhere (customer, auditor) shows it. Heads are signed on demand only, so there is no automatic outside commitment |
| R | **Requests that were served are missing** | M | Write methods and audit routes are recorded before they run and refused with 503 when the entry cannot be written | **Residual (R23):** a read whose entry fails after the response is served and only logged as an error; the log cannot show that gap. With the default in-memory store every entry is lost on restart (warned at start) |
| I | **Secrets or case data in entries** | H | Entries carry the route template and the run ID only: never bodies, query strings, cookies, tokens or headers other than a sanitised, truncated User-Agent (credential-like text removed); `TestAuditNoSecrets`, `FuzzAuditNoSecrets` | Entries hold email addresses and peer addresses (personal data); no retention or erasure handling yet (OPEN_QUESTIONS 30) |
| E/I | **One organisation reads another's log** | H | Each organisation has its own log, served only to its own callers; entries name their organisation and a store refuses another's; requests refused before an organisation is known go to the `_server` log, which no route serves (`TestAuditMultiOrg`, `TestOrgIsolationRouteTable`) | — |
| R | **A forged head time** | L | The head's time is the signer's clock | Planned: an RFC 3161 time stamp on heads (as on run packs) |
| D | **The log fills memory or disk** | M | Memory store capped at 100 000 entries (then writes fail, so write requests get 503); File and PostgreSQL grow without bound | No retention or rotation yet |

### 3.8f Write API — alert routes, auditor grants, fixture registration — TB6 (built, ADR-0023)

Code: `internal/api/write.go` (CSRF, idempotency keys, If-Match, body limits), `internal/api/admin.go`,
`internal/api/fixtures.go`, `internal/alert/routestore.go`, `internal/grant`. Tests:
`internal/api/write_test.go`, `internal/api/contract_test.go`, `internal/api/orgs_test.go`,
`internal/alert/routestore_test.go`, `internal/grant/grant_test.go`, `web/e2e/admin.spec.ts`.

| STRIDE | Threat | Impact | Mitigation in code | Residual / planned |
|---|---|---|---|---|
| S/E | **Cross-site request forgery**: another site makes a signed-in browser create a route to the attacker's receiver or grant access | H | Writes authenticated by the session cookie need the session's CSRF token in `X-CSRF-Token` (synchronizer token from `/me`, constant-time compare) **and** an own-origin `Origin` (or `Sec-Fetch-Site: same-origin`); cookie `SameSite=Lax`; no CORS. Bearer tokens are exempt (never ambient). `TestWriteCSRF` | — |
| I | **A secret is echoed**: a webhook URL (often a bearer credential) or a grant token in a response, log line, audit entry or error text | H | URLs are write-only (fingerprint and last four characters only), removed from validation errors; grant tokens shown once in the `201` and never in an idempotent replay; audit entries hold only SHA-256 state hashes; `TestWriteAuditAndSecrets`, `TestGrantsAPI` | — |
| E/I | **A route points at another server secret**: `alerts:admin` names `EVIDENCEMESH_OIDC_CLIENT_SECRET` as a chat URL or signing secret and has it sent to a receiver | H | Through the API, environment variable names must start with `EVIDENCEMESH_ALERT_`; `TestAlertRouteValidation` | The routes file itself (edited on the host) is not restricted, as before (§3.8) |
| I/E | **SSRF**: a webhook route (written by any `alerts:admin` caller) to the metadata service, an internal service or the host itself, reached by the test-send or by `emctl`'s deliveries | M | **Built (ADR-0023 §5a, closes R26):** https only; every routes-file and test-send delivery connects only to globally reachable addresses (IANA special-purpose registries: loopback, RFC 1918, link-local incl. 169.254.169.254, CGNAT, ULA, NAT64/6to4/Teredo, documentation, reserved, multicast refused), checked by the dialer on the resolved address it connects to and again in `net.Dialer.Control`, so DNS rebinding cannot pass; literal non-public hosts refused at write time; no proxy; redirects not followed; loopback only for a URL written as loopback and only with `--alert-allow-loopback-webhooks`; the answer says `destination-refused` and the kind of address, never the URL, name or resolved address (`TestCheckAddr`, `TestDestinationsRefuseAtDialTime`, `TestDestinationsRedirectToBlocked`, `TestAlertRouteDestinations`, `TestAlertsRoutesFileDestinations`) | Routes-file deliveries cannot use an egress proxy; operator-given `--webhook`/`--chat` destinations are not restricted (by design: internal SIEMs) |
| T | **Lost update**: two admins edit the same route | L | `If-Match` required (428 without, 412 on a stale version), checked under the file lock; `TestAlertRouteIfMatch` | — |
| T | **Duplicate effects on retry** | L | `Idempotency-Key` (FR-API-03): same key and body replays, another body 422, in flight 409; `TestWriteIdempotency` | Keys are in memory and lost on restart; every write built so far is harmless to repeat (ADR-0023 §3) |
| T | **Concurrent writers corrupt a file** (web app and `emctl` at once) | M | Routes and grants files changed under `<file>.lock` with a temporary file, `fsync` and rename; `TestRoutesStoreConcurrent`, `TestAddConcurrent` | R18 (network filesystems) applies |
| E/I | **A write reaches another organisation's files** | H | Each organisation's handlers read and write only its own routes, grants and registry files (ADR-0018); the organisations file refuses shared paths; `TestOrgWritesIsolated`, `TestOrgIsolationRouteTable` | — |
| R | **A write is denied later** | M | Fail-closed audit entry before the write; the final entry names the target and before/after hashes (ADR-0023 §6) | ADR-0021 is provisional (OPEN_QUESTIONS 31) |
| T | **A fixture version is silently replaced** | M | Append-only registry; the same version with other hashes is `409 immutable` and changes nothing; `TestFixtureRegisterImmutable` | The server cannot recompute hashes (it does not see the set); the signed manifest is the evidence |

### 3.9 Supply chain and CI — TB7

| STRIDE | Threat | Impact | Mitigation in code / repo | Planned |
|---|---|---|---|---|
| T | Malicious or vulnerable dependency | H | Five direct dependencies only (`go.mod`: `digitorus/pkcs7`, `digitorus/timestamp`, `yaml.v3`, `lib/pq` for the PostgreSQL queue, chosen over pgx because the pgx releases that build with Go 1.24 have known vulnerabilities, ADR-0002; `golang.org/x/sys` for Windows file locks, linked into Windows builds only, ADR-0014); `go.sum` pins hashes; **govulncheck** in CI; release SBOMs list every linked module | Dependency review; licence scan |
| I | Secret committed | H | **gitleaks** job on full history in CI | — |
| T | Bad code merged | M | CI: gofmt, `go vet`, golangci-lint (incl. `gosec`, `errorlint`, `bodyclose`), `go test -race`, offline demo; workflow `permissions: contents: read` | Branch protection, required reviews |
| T | Compromised third-party GitHub Action (tags are mutable) | M | **Pinned to commit SHAs** (the SHAs the runner resolved for `@v4`, `@v5`, `@v8`, `@v2` on 2026-12-15, tag kept as a comment) | Dependabot (or Renovate) to propose SHA updates |
| T | `govulncheck@latest` changes under us | L | **Pinned** to `golang.org/x/vuln` v1.11.0 | Update with the SHA pins |
| S | Release binary not from our source | H | `-trimpath -buildvcs=false`, version via ldflags (`Makefile`) | Signed releases, SBOM, provenance attestation |
| R/T | A pack cannot be tied to the binary that produced it, or a change in our build or a dependency is blamed on the provider | M | **Built** (PRD FR-EVD-04): `configuration.build` records the sealing binary's module, Go version, allow-listed build settings, the SHA-256 of the running executable (equal to `SHA256SUMS` and the SBOM for a release binary) and every linked module; components `build` and `dependencies` (V16), and drift attribution names a change in either as ours. **Limit:** the digest is the sealing process's own statement, bound by the publisher's signature; the verifier cannot prove which binary ran (a publisher who controls the key can record any digest, §4). Free-text build flags (`-ldflags`, `CGO_*FLAGS`) are not recorded so no local path leaks. Tests: `TestNewBuildRecordFromBuildInfo`, `TestBuildRecordProblems`, `TestTamperedBuildAndTSADetectedByV16`, `TestDriftAttributionBuildDependenciesTSA` | Signed releases; build provenance attestation |

---

## 4. Insider threat: the publisher

The most important honest statement in this document: **EvidenceMesh, as publisher, controls both
the ground truth and the collection.** Signatures prove *who* signed and *that nothing changed
since*; they cannot prove that what was signed is true.

What the code does about a dishonest publisher today:

| Attack by key holder | Mitigation | Code / test |
|---|---|---|
| Re-sign a manifest with a different verdict and matching `resultHash` | **V14** recomputes results from the shipped ground truth and collection with the verifier's own rules; a mismatched `resultHash` fails | `Verify` V14; `TestResignedFalseResultIsCaught` |
| Change the method (e.g. page size) after seeing results and re-sign the plan | **V07** plan token must not be later than manifest token; **V08** manifest names the plan payload hash | `TestPlanSwappedAfterResultsIsCaught` |
| Change the recipe, fixture or rule set between plan and manifest | **V09**, **V10** | `Verify` |
| Hide failing evidence by dropping captures | **V13** | `TestRemovedOrAddedCaptureIsDetected` |
| Show findings that point at evidence the pack does not hold (a request row or capture that is not there, a wrong error category) | **V18** checks every finding's `requests`, `rawRef` and `category` against `collection.json`, the shipped captures and the rule catalogue; **V14** binds the links to the recomputation | `TestResignedBrokenFindingLinksFailV18` |
| Overstate compliance with acceptance criteria (mark a criterion met that was not, drop or loosen a criterion after the plan was time-stamped, or attach an assessment the plan does not support) | The criteria are in the signed, time-stamped plan (V05, V07); **V20** checks they are well formed and recomputes the met / not-met assessment from the V14-recomputed results, comparing canonical bytes; an assessment without criteria (or criteria without an assessment) fails | `TestResignedAlteredAssessmentIsCaught`, `TestAssessmentWithoutCriteriaIsCaught` |

What it does **not** stop (residual):

1. **Fabricated collection.** A key holder can write a `collection.json` and matching `captures/`
   that never came from a provider. Every hash and V14 will agree. Only external evidence can help:
   public methodology, RFC 3161 times from an external TSA, a public key history, publishing run
   hashes daily (so history cannot be rewritten later), and — planned — re-runs by customers or
   third parties against their own tenants (customer-run worker, PRD §6.1 item 12).
2. **Relabelled verdict** and 3. **Relaxed expectations after the plan**: both were verifier gaps
   found on 2026-12-15 and fixed the same day (V14, V09). They are listed here so reviewers can see
   they were considered.
4. **Selective publication.** The publisher can run many times and publish only good runs. Built:
   the period pack's completeness rule (FR-EVD-07, checks P05/P08) — every run in the
   publisher's hash-chained ledger for the period must be in the pack, and streams that stopped
   running are shown with zero runs. A key holder who rebuilds the ledger without a run is caught by
   P10 (`emverify --previous`) against any earlier period pack the customer holds. Residual risk:
   runs recorded after the customer's last pack and never shown can still be dropped. Built:
   daily signed, time-stamped ledger heads (ADR-0009, `emverify --heads`, P11), which catch such a
   rebuild for anyone holding a later head, once the founder publishes the heads file. Residual:
   the time between a run and the next head, and heads nobody saved. Planned: per-plan run
   sequence numbers.
5. **Plan registered after a private dry run.** Pre-registration proves order within one pack, not
   that no earlier unpublished attempt existed. Planned: public, timestamped plan index.

The honest summary for customers: the evidence is **tamper-evident and independently
recomputable**, but its truth ultimately rests on the publisher's honesty, which is supported by
a public methodology, an external TSA, a published key history, and the raw captures being open to
inspection. That is the claim; no stronger claim may be made in sales or packs.

---

## 5. Residual risks

| # | Risk | Likelihood | Impact | Owner | Treatment |
|---|---|---|---|---|---|
| R1 | Verifier prints an unverified `manifest.results` verdict | — | — | Engine | **Fixed 2026-12-15** (V14) |
| R2 | Ground-truth catalogue/log changed after plan | — | — | Engine | **Fixed 2026-12-15** (V09) |
| R3 | Non-hex file smuggled into `captures/` | — | — | Engine | **Fixed 2026-12-15** (V13) |
| R4 | Publisher fabricates a whole consistent pack | Low | High | Founder | Accept with transparency: public methodology, external TSA, key history, daily run index; customer-run worker later |
| R5 | Signing key on a workstation disk (file key) | Medium | High | Founder | Accept for demos only. KMS signer built (ADR-0020, `--kms-key`), tested against a fake only: run it against a real AWS key before the first customer pack (M8) |
| R6 | ~~KMS Ed25519 4096-byte RAW limit vs large DSSE PAE~~ **Fixed 2026-12-15/16** (ADR-0008 digest statements; ADR-0020 signer declares the limit) | — | — | Engine | — |
| R21 | The KMS signer is tested only against a contract fake built from the documentation; the Ed25519 signature and SPKI encodings, region availability and the IAM conditions are **UNVERIFIED** live | Medium | Medium | Founder | The signer refuses anything it cannot check (fails closed); first live run checks ADR-0020 "Not verified" |
| R7 | Development TSA tokens mistaken for trusted time | Medium | Medium | Engine | Warnings exist; use an external TSA for every customer pack |
| R8 | Old packs fail V10 after rule-set change | Low (multi-rule-set verifier built) | Medium | Engine | Registry of released rule sets; committed test packs per rule set; procedure in EVIDENCE_PACK_SPEC §10 |
| R9 | GitHub Actions referenced by mutable tags | Low | Medium | Engine | Done 2026-12-15: SHAs pinned; keep them updated |
| R10 | Provider ToS issues with monitoring tenants | Medium | High | Founder | `OPEN_QUESTIONS.md`; paid tenants |
| R11 | Tenant credentials compromised (once connectors exist) | Low | High | Founder | Secrets manager, least privilege, isolated tenants |
| R12 | `VERIFY.md` not signed | Low | Low | Engine | Sign or list in manifest |
| R13 | Missing `VERIFYING_EVIDENCE.md` blocks independent re-implementation | High (today) | Medium | Engine | Write before first pilot pack |
| R14 | Algorithms/TSA certificates weaken over 30-year retention | Low (near term) | High | Engine + pack keeper | ADR-0022 archive renewals (built); the keeper must renew before the renew-before date; SHA-256 migration not built |
| R15 | ~~API tokens are not scoped~~ **Fixed 2026-12-16** (ADR-0013): scopes, `read` by default and for old tokens; tokens expire after 90 days by default | — | — | Engine | Revoke on suspicion (`emctl tokens revoke`, immediate); short `--expires` for automation |
| R16 | Compromised identity provider can sign in as any allowed subject | Low | High | Customer | Allow-list, tamper-evident audit log of every sign-in (ADR-0021), 12 h session cap; use the IdP the customer already trusts (§3.8b) |
| R17 | The roles file and the token file are unsigned configuration: whoever can write them holds every right | Low | High | Operator | File permissions (0600, operator-owned), configuration management; fail closed on a broken file; the audit log records each request's resolved role (ADR-0021) but not edits to the files; in-app role management planned (§3.8c) |
| R18 | Store on a network filesystem: `flock(2)` may not exclude other hosts (NFS emulation **UNVERIFIED**); on Windows a crashed holder's `LockFileEx` lock is released by the OS "depending upon available system resources", and a rename over a ledger held open by an unlocked reader may fail (**UNVERIFIED**) | Low | High | Operator | Keep run stores on a local filesystem; Windows locks with `LockFileEx` (ADR-0014 addendum, CI job `go-windows`); a failed rename leaves the old valid ledger; emctl refuses lock-guarded writes on platforms with neither lock |
| R19 | The public demo (ADR-0015) is unauthenticated: if it were ever given a real store, that data would be public | Low | High | Founder | The demo server refuses any ledger entry outside `sim/...` streams and any private key in the store; the deploy script copies public keys only and checks the staged project; no flag points the demo at another store |
| R20 | With `emserver --orgs` (ADR-0018), organisations share one process, one operating-system user, the OIDC client and allow-list, and the verification slots: a bug in shared code, or the host account, reaches every store, and one organisation can slow the others | Low | High | Operator | Separate stores, credential files and handler sets per organisation, the organisation from the credential only, route-table and fuzz tests (§3.8d); where a customer needs operating-system isolation, one `emserver` per organisation under its own user |
| R22 | The audit log's operator (store and signing key) can rewrite the whole log and sign a new head; heads are signed on demand only, with the signer's clock | Low | High | Operator / Customer | Customers and auditors keep exported heads and check later exports with `emverify audit --previous`; PostgreSQL triggers and the File store's checks stop accidental rewrites; RFC 3161 on heads planned (ADR-0021) |
| R23 | Audit gaps: a read whose entry fails after the response is not on the log; the default in-memory log is lost on restart | Medium | Medium | Operator | Use `--audit-log FILE` or `--audit-dsn-env`; write requests fail closed (503); failures are logged as errors |
| R24 | SAML sign-in (ADR-0025) rests on our own SP code over goxmldsig, not a widely used SP library (`crewjam/saml`'s usable version has GO-2026-6909 under Go 1.24), and it has been tested only against an in-process and a local test IdP, not a live Entra ID, Okta or Google tenant | Low | High | Founder | Strict profile (signed assertion always, SP-initiated only, no encryption, comments refused), wrapping and spoofing tests (§3.8b-SAML); live test-tenant sign-in and an external review before a customer relies on it; revisit `crewjam/saml` ≥ v0.5.2 when the module moves to Go 1.25 |
| R25 | Sign-in start limits are per client address: an attacker with many addresses can still fill the 1000 pending sign-ins for up to 10 minutes, and behind a reverse proxy not named with `--trusted-proxy` every client shares one bucket (an attacker can then make sign-in slow for everyone); the audit log records the TCP peer, not the forwarded address | Low | Medium | Operator | Name the proxy with `--trusted-proxy` (ADR-0025 §9); rate-limit at the proxy or WAF as well; the pending sign-ins expire after 10 minutes and existing sessions are unaffected |
| R26 | **Closed 2026-12-18.** A caller with `alerts:admin` could create an https webhook route to a private address, and the test-send reached it from the server (SSRF) | — | — | — | Public addresses only, checked at dial time on the resolved address (ADR-0023 §5a, §3.8f). Left: no egress proxy for routes-file deliveries |

## 6. Review

Re-run this model when: a real connector lands, the KMS signer lands, `emserver` gets its first
endpoint, a sign-in method changes (SAML, ADR-0025, was added 2026-12-18), the pack format changes version, or before the M8 security review.
