# Evidence Pack Specification — format version 1

_Status: normative for format v1 · 2026-12-15 · Source of truth: `internal/evidence/` (`pack.go`,
`manifest.go`, `dsse.go`, `tsa.go`, `verify.go`, `proof.go`), `internal/canon`, `internal/merkle`,
`internal/capture`, `internal/model`, `internal/provider`, `internal/reconcile`._

This document describes **what the code writes and checks today**. Where this text and the code
disagree, the code wins and this document has a bug. Requirements in the PRD (FR-EVD-01…13) that
the code does not yet meet are listed in §11, not described as if they existed.

The key words MUST, MUST NOT, SHOULD and MAY follow RFC 2119.

An evidence pack holds **test results and the material needed to check them**. It is not a
statement that any method is valid and makes no claim about admissibility (manifest field
`wording`, §5.2).

---

## 1. Terms

| Term | Meaning |
|---|---|
| **Pack** | One directory produced by one run (`evidence.Writer`). One plan, one manifest. |
| **Plan** | The pre-registered test plan, signed and timestamped **before** collection (`evidence.Plan`). |
| **Manifest** | The signed record of the run (`evidence.Manifest`). |
| **JCS** | RFC 8785 JSON Canonicalization Scheme, restricted to the EvidenceMesh profile (§3). |
| **hex** | Lowercase hexadecimal, no prefix. Every hash in a pack is SHA-256 rendered as 64 hex characters. |
| **Publisher** | Whoever holds the Ed25519 signing key that signed the plan and manifest (a key file, or a key in AWS KMS, ADR-0020). |
| **Key ID** | `hex(SHA-256(raw 32-byte Ed25519 public key))` (`evidence.KeyID`). |

---

## 2. Directory layout

File names are the constants in `internal/evidence/pack.go`. A conforming pack contains **exactly**
these files and nothing else (enforced by `unexpectedFiles` in `verify.go`, check V13).

```
<pack>/
├── preregistration.json      FilePreRegistration           OPTIONAL (rs-1.8.0+): canonical pre-registration payload (§5.2)
├── preregistration.dsse.json FilePreRegistrationEnvelope   OPTIONAL (rs-1.8.0+): DSSE envelope over it
├── preregistration.tsr       FilePreRegistrationTimestamp  OPTIONAL (rs-1.8.0+): RFC 3161 token for its signature
├── plan.json                 FilePlan             canonical plan payload (readable copy)
├── plan.dsse.json            FilePlanEnvelope     DSSE envelope over the plan
├── plan.tsr                  FilePlanTimestamp    RFC 3161 TimeStampToken (DER) for the plan signature
├── manifest.json             FileManifest         canonical manifest payload (readable copy)
├── manifest.dsse.json        FileManifestEnvelope DSSE envelope over the manifest
├── manifest.tsr              FileManifestTS       RFC 3161 TimeStampToken (DER) for the manifest signature
├── ground-truth.json         FileGroundTruth      JCS of provider.GroundTruth
├── collection.json           FileCollection       JCS of provider.Collection (path B of a dual-path run inside, field pathB)
├── captures/                 DirCaptures          raw provider responses, content-addressed
│   └── <d[0:2]>/<d>          one file per SHA-256 digest d (64 hex chars)
├── keys/                     DirKeys
│   ├── <keyid>.pub.pem       publisher Ed25519 public key(s), PKIX "PUBLIC KEY" PEM
│   └── history.jsonl         FileKeyHistory       OPTIONAL: publisher key history (ADR-0007, check V17)
├── tsa/tsa-root.pem          FileTSARoot          OPTIONAL: development TSA root certificate (PEM)
├── archive-timestamps/       DirArchiveTimestamps OPTIONAL: added after sealing by renewals (§15, ADR-0022)
│   ├── 0001.json             archive timestamp statement (canonical JSON)
│   └── 0001.tsr              RFC 3161 TimeStampToken over SHA-256(0001.json); then 0002.*, …
└── VERIFY.md                 FileVerifyGuide      human instructions (not signed; see §9)
```

Rules:

- `plan.json` MUST be byte-identical to the payload inside `plan.dsse.json`; the same holds for
  `manifest.json` and `manifest.dsse.json` (check V15), and for `preregistration.json` and
  `preregistration.dsse.json` (check V23).
- The three `preregistration.*` files are present together, and only in packs sealed under a rule
  set with plan-before-seed (`rs-1.8.0` and later; ADR-0026, check V23). Under an older rule set
  their presence fails V10.
- Every file under `captures/` MUST be at `captures/<first two hex chars>/<64 hex chars>`, and its
  SHA-256 MUST equal its file name (`capture.Dir`, check V13).
- Every file under `keys/` other than `history.jsonl` MUST be named `<KeyID>.pub.pem` for the key
  it contains (check V01).
- `keys/history.jsonl` is the publisher's key history (`Writer.KeyHistory`): one line per key
  event, `{"envelope": <DSSE>, "timestamp": <base64 RFC 3161 token>}`. The signed payload is the
  canonical `{"seq", "prevHash", "event": {"type": add|retire|revoke, "keyId", "publicKey"?,
  "compromisedSince"?, "reason"?}}`. Format and evaluation rules: ADR-0007; check V17.
- `archive-timestamps/` holds only `NNNN.json` and `NNNN.tsr` (four digits, from `0001`, without
  gaps); it is absent until the pack is first renewed (§15, check V21).
- `tsa/tsa-root.pem` is written only when the run used a development TSA (`Writer.TSARootPEM`).
  Real TSAs are trusted through roots the verifier supplies independently.
- The writer creates files with mode `0600` and directories with `0750`; capture files are
  made read-only (`0400`) by `capture.Dir.Put`. File modes are **not** part of the format and
  are not checked by the verifier.

---

## 3. Canonical JSON (EvidenceMesh JCS profile)

All signed and hashed JSON is produced by `canon.Marshal` / `canon.Canonicalize`
(`internal/canon/canon.go`). The output is RFC 8785 canonical JSON with these extra restrictions:

1. **Numbers are integers only**, in the range `[-(2^53-1), 2^53-1]`. Fractions, exponents
   (`1e3`) and `-0` are rejected. Integers are written in shortest decimal form.
2. **Duplicate object keys are rejected** (I-JSON, RFC 7493, as RFC 8785 §3.1 requires).
3. **Input must be valid UTF-8.** `\u` escapes that encode an unpaired UTF-16 surrogate are rejected.
4. Object members are sorted by **UTF-16 code units** of their keys (RFC 8785 §3.2.3), not by bytes.
5. Strings escape only `"`, `\` and U+0000..U+001F (`\b \t \n \f \r` short forms; others as
   lowercase `\u00xx`). Everything else, including `<`, `>`, `&` and non-ASCII, is raw UTF-8.
6. No insignificant whitespace; no trailing data after the value.

The verifier checks that the plan payload, manifest payload, `ground-truth.json` and
`collection.json` are already canonical (`isCanonical`: canonicalising them again gives the same
bytes). A pack whose signed payload is valid JSON but not canonical fails V02/V03.

**Serialisation of Go structs.** The JSON shape of each object is defined by the Go struct tags
listed in §5 and §6 (`encoding/json` then `canon.Canonicalize`). Fields tagged `omitempty` are
absent when empty. A Go `nil` map or slice without `omitempty` is serialised as `null`.

---

## 4. Signatures: DSSE envelopes

`plan.dsse.json` and `manifest.dsse.json` are DSSE envelopes (`internal/evidence/dsse.go`;
spec: https://github.com/secure-systems-lab/dsse/blob/master/envelope.md):

```json
{
  "payloadType": "<string>",
  "payload":     "<standard base64 (RFC 4648 §4, with padding) of the payload bytes>",
  "signatures":  [ { "keyid": "<KeyID hex>", "sig": "<standard base64 of the 64-byte Ed25519 signature>" } ]
}
```

The envelope file itself is indented JSON and is **not** canonical; only the payload bytes inside it
are signed.

### 4.1 Payload types

| Constant (`dsse.go`) | Value |
|---|---|
| `PayloadTypePlan` | `application/vnd.evidencemesh.test-plan+json; version=1` |
| `PayloadTypeManifest` | `application/vnd.evidencemesh.run-manifest+json; version=1` |
| `PayloadTypeDigestStatement` | `application/vnd.evidencemesh.digest-statement+json; version=1` (§4.4) |
| `PayloadTypePreRegistration` | `application/vnd.evidencemesh.pre-registration+json; version=1` (§5.2, `rs-1.8.0`+) |

### 4.2 Pre-Authentication Encoding (PAE)

The Ed25519 signature (RFC 8032, pure Ed25519, not Ed25519ph) is computed over:

```
PAE(type, body) = "DSSEv1" SP LEN(type) SP type SP LEN(body) SP body
```

where `SP` is one ASCII space (0x20) and `LEN` is the byte length written as ASCII decimal with no
leading zeros. Because the type is signed, a plan signature can never be replayed as a manifest
signature (test `TestDSSERejectsTypeConfusion`).

### 4.3 Verification rule

A verifier MUST (`VerifyEnvelope`):
1. reject the envelope if `payloadType` is not the expected type for that file;
2. base64-decode `payload`;
3. accept the envelope if **at least one** signature has a `keyid` that is in the trusted key set,
   equals `KeyID(pub)` of that trusted key, and verifies with Ed25519 over `PAE(payloadType, payload)`.

Today the writer emits exactly one signature per envelope. The RFC 3161 timestamp covers the
**first** signature (`SignatureBytes`, §7).

### 4.4 Digest statements (ADR-0008)

A signer may have a message limit. For example, AWS KMS `Sign` with Ed25519 accepts at most 4096
bytes. When `PAE(type, payload)` is larger than the signer's limit, the writer signs a **digest
statement** instead of the payload. The statement's envelope has
`payloadType = application/vnd.evidencemesh.digest-statement+json; version=1`, and its payload
is the canonical JSON

```json
{"file":"manifest.json","payloadType":"<the real payload type>","sha256":"<lowercase hex>","size":<bytes>}
```

The real payload is the pack file `file`, byte for byte (`plan.json`, `manifest.json` or
`bundle.json`). Signers without a limit, such as the file key used offline, always sign inline,
so both forms occur. The AWS KMS signer (ADR-0020) declares the 4096-byte limit; it produces pure
Ed25519 signatures (`ED25519_SHA_512`), so its envelopes, key IDs and key-history events are
indistinguishable in format from a file key's, and nothing else in this specification changes.

Where the expected type is T, a verifier MUST (`VerifyEnvelopeResolved`):
1. if `payloadType` is the digest-statement type, verify its signature as in §4.3 over
   `PAE(digest-statement type, statement)`;
2. require the statement to be canonical (§3), with exactly the four members above;
3. require the statement's `payloadType` to equal T;
4. require `file` to be a clean relative path inside the pack (no `..`, no leading `/`, no `\`);
5. read that file and require its length to equal `size` and its SHA-256 to equal `sha256`;
6. use the file's bytes as the payload from then on, including the canonical-JSON check and V15.

Any failure is a signature failure for that envelope (V02, V03 or P02). The RFC 3161 token
still covers the first signature's bytes (§7). Key-history events are always inline.

---

## 5. The Plan (`plan.json`)

Go type `evidence.Plan`, schema identifier `https://evidencemesh.io/schemas/test-plan/v1`.
Built after seeding and committed by `Writer.CommitPlan` before collection. Under `rs-1.8.0` and
later it is the **seed record** of a pre-registration signed before seeding (§5.2;
`evidence.BuildSeededPlan`, field `seedRecord`); packs sealed without a pre-registration
(`evidence.BuildPlan`) use the newest rule set without plan-before-seed
(`reconcile.SealingRuleSet(false)`, `rs-1.7.0`).

| JSON field | Type | Meaning |
|---|---|---|
| `schema` | string | Always `https://evidencemesh.io/schemas/test-plan/v1`. |
| `planId` | string | `plan_` + 32 hex chars from a CSPRNG (`NewID`). Unique, not reproducible. |
| `createdAt` | string | Wall-clock time the plan was built, RFC 3339 UTC with minimal fractional digits (`model.FormatTime`). Self-asserted; the trusted time is the RFC 3161 token. |
| `provider` | string | Provider name from ground truth (e.g. `sim`). |
| `evidenceType` | string | `metadata.evidenceType` of the fixture set (e.g. `mail`). |
| `tenant` | string | Pseudonymous tenant label. Never a customer name. |
| `fixture` | object `FixtureRef` | See below. |
| `groundTruthRoot` | string (hex) | `ItemsRoot(groundTruth.items)` (§8.1). |
| `groundTruthItems` | integer | Number of top-level ground-truth items. |
| `groundTruthSha256` | string (hex) | SHA-256 of JCS(ground truth) at plan time. Covers items **and** catalogue, seed log and container IDs. |
| `recipe` | object `Recipe` | The collection method under test. See below. |
| `ruleSet` | string | Rule-set version the results are computed under: a released rule set (§10). New pre-registered packs use `rs-1.8.0` (`reconcile.RuleSetVersion`); packs built without a pre-registration use `rs-1.7.0` (`reconcile.SealingRuleSet`). |
| `ruleCatalogueHash` | string (hex) | `RuleCatalogueHash()` (§8.3) of that rule set's catalogue. |
| `limitations` | array of `Limitation` | Documented provider limitations that reclassify findings to class `expected`. Always an array (empty `[]` when none). Since `rs-1.4.0` it includes the listing caps the run's collector is subject to (`limits.CapLimitations`, PRD FR-ENG-04): one entry with `beyondListingPosition` per registry cap of behaviour `listing` whose provider, collection method and kind match the run. |
| `engineVersion` | string | Build version of the engine (`internal/version.Version`; `dev` for unversioned builds). |
| `acceptanceCriteria` | array of string | The verdict policy, verbatim `evidence.DefaultAcceptance` (5 sentences: SEED_INCOMPLETE, FAIL, INCONCLUSIVE, WARN, PASS), plus `evidence.DualPathAcceptance` in a dual-path plan (the verdict is the worst of the two path verdicts and the cross-path verdict). |
| `baselineSchema` | array of string, **optional** (`omitempty`) | Raw-response schema fingerprint (`"$.path:type"` strings, sorted) from an earlier run. When present, STRUCT-001 compares this run against it. |
| `seedVerification` | string, **optional** (`omitempty`) | Pre-registers seed verification (PRD FR-SEED-02): `read-back-by-provider-id` when the provider implements `provider.SeedVerifier`. When present, the run must record a read-back in `collection.json` (`seedReadBack`), or every seeded item counts as not proven and the verdict is `SEED_INCOMPLETE`. |
| `seedSettle` | object `SeedSettle`, **optional** (`omitempty`, since `rs-1.2.0`) | Pre-registers the provider's settle window for seed verification (PRD FR-SEED-02): `{windowMillis, firstBackoffMillis, maxBackoffMillis, source}` (integers in milliseconds; `source` names the documentation the window comes from). Present when the provider declares one (`provider.SeedSettler`; simulator: `{2000, 100, 500, …}`). The read-back must record following exactly this window (`seedReadBack.settle`), or no seeded item counts as proven. |
| `stabilityReRead` | string, **optional** (`omitempty`, since `rs-1.2.0`) | Pre-registers the stability re-read (PRD FR-SEED-05): `re-read-missed-by-provider-id` when the provider implements `provider.SeedVerifier`. When present, every item of a COMP-001 finding not covered by a limitation must be re-read after collection (`collection.stabilityReadBack`), or it counts as not proven and the verdict is `SEED_INCOMPLETE`. |
| `pathB` | object `Recipe`, **optional** (`omitempty`, since `rs-1.5.0`; ADR-0017) | Pre-registers a second official path to the same evidence (PRD F-REC-04, FR-REC-05): a recipe with the same `provider`, `evidenceType`, `containers` (as a set) and `includeDeleted` as `recipe`, a different `method` and a different `name` (`provider.CheckPathPair`). Both paths are collected in the same run, each is reconciled against the same ground truth, and the two are compared with each other (rules XPATH-001, XPATH-002). A dual-path plan carries no listing-cap limitation (a limitation names no collection method). When present, `acceptanceCriteria` gains a sixth sentence, `evidence.DualPathAcceptance`. Absent in single-path plans. |
| `limitationsRegistry` | object `RegistryRef`, **optional** (`omitempty`, since `rs-1.7.0`) | The known-limitations registry `limitations` come from (PRD FR-ENG-05): `{version, hash}`, `version` `lr-x.y.z` (`limits.Version`) and `hash` `sha256:<hex>` (`limits.Hash`, SHA-256 of the registry's canonical JSON). Set by `emctl demo` / `emctl schedule` runs; absent when the run names no registry. `manifest.versions.limitationsRegistry` repeats the version (V22). V10 rejects it under earlier rule sets. |
| `seedRecord` | object `SeedRecord`, **optional** (`omitempty`, since `rs-1.8.0`; ADR-0026) | Binds this plan, and so the seeded ground truth with its provider IDs, to the pre-registration (§5.2): `{preRegistrationSha256` (SHA-256 of `preregistration.json`), `preRegistrationId`, `planVersion` (§5.3), `firstRequestAt` and `endedAt` (publisher's clock: the first seed request and the end of seeding, RFC 3339), `logEntries` (number of seed log entries)}`. Required under rule sets with plan-before-seed (V23); present under an older rule set it fails V10. |
| `assertionCriteria` | object `AssertionCriteria`, **optional** (`omitempty`, criteria version `ac-1.0.0`, from 2026-12-16 `ac-1.1.0`; independent of the rule set) | Per-assertion acceptance criteria (PRD FR-EVD-03), pre-registered with the plan: one explicit criterion per assertion with its threshold, derived as in §5.1. Absent in plans built before criteria existed. The manifest records whether each is met (`criteriaAssessment`, §6.2; check V20). |

### 5.1 Per-assertion acceptance criteria (`assertionCriteria`)

Code: `internal/evidence/criteria.go` (`DeriveCriteria`, `Plan.RegisterCriteria`). FSR Code 24.8.1
asks that acceptance criteria be "established in advance of the experimental part of the
validation study or the review of validation data" and be "clearly stated"; FSR Code 24.3.8 lists the assessment of acceptance-criteria compliance as a
validation step (h) (paraphrase in `docs/research/01-standards-validation.md`), and the PRD's
clause map puts the criterion-by-criterion results under FSR Code 24.12.2 (i). The
plan's `acceptanceCriteria` (the verdict policy) is unchanged; `assertionCriteria` adds one explicit
criterion per assertion.

`AssertionCriteria`:

| Field | Type | Meaning |
|---|---|---|
| `version` | string | Criteria version: the derivation and assessment rules. New plans use `ac-1.1.0` (`evidence.CriteriaVersion`); released: `ac-1.0.0`, `ac-1.1.0`. A verifier keeps every released version, as it keeps every released rule set. |
| `profile` | object, optional | The customer requirement profile applied: `{id, sha256}` (SHA-256 of the canonical JSON of the profile document). Absent when none. |
| `note` | string | `evidence.PurposeBuiltNote`: 100% criteria are used only because the dataset is purpose-built (quotes FSR-G-218 §7.3.3). |
| `criteria` | array of `Criterion` | In derivation order (below). |

`Criterion`:

| Field | Type | Meaning |
|---|---|---|
| `id` | string | `AC-<rule ID>` or `AC-FIELD-<kind>.<field>`. Stable for the same rule, kind and field. |
| `assertion` | string | What is asserted about the collection, in one sentence. |
| `rules` | array of string | Catalogue rules whose findings are the non-conformities of the assertion (sorted for field criteria). |
| `kind`, `field` | string, optional | For field criteria: the kind and the compared field. |
| `population` | integer, optional | Number of objects the assertion covers, counted from the ground truth and the recipe at plan time; present exactly when `unit` is. |
| `unit` | string, optional | `expected items`, `expected child objects`, `containers in scope` or `compared values`. |
| `maxFindings` | integer | Largest number of findings of `rules` outside documented known limitations with which the criterion is met. `0` = 100%. |
| `criterion` | string | The criterion as one sentence: assertion, threshold and population. |
| `purposeBuilt` | boolean | True exactly when `maxFindings` is 0 (a 100% criterion; see `note`). |
| `requirement` | string, optional | The customer's requirement reference, from the profile. |
| `source` | string | `rule-catalogue`, `fixture-catalogue`, or `requirement-profile` when the profile set the threshold. |

Derivation (`ac-1.0.0`), a pure function of the ground truth, the plan's recipe, the rule set's
catalogue, whether the plan registers a raw-schema baseline, and the optional profile:

1. **One criterion per rule** of the catalogue, in catalogue order, except `XPORT-001` (degraded
   transport is a condition of the run, not a non-conformity of the records; under the verdict
   policy it can make a failing run INCONCLUSIVE), the field rules below, and `STRUCT-001` when the
   plan registers no baseline (the rule cannot fire then). `maxFindings` 0. Populations:
   `COMP-001` the expected items in scope, `COMP-004` their child objects, `COMP-005` and
   `COMP-006` the containers in scope. An item is expected in scope when its container is in the
   recipe's containers (all when none are listed) and it is not deleted, or it is deleted and the
   kind exposes deleted items and the recipe asks for them (the reconciliation engine's rule).
2. **One criterion per compared field** of each kind with expected objects in scope, kinds in name
   order, fields in catalogue order: the field rules `MEAN-001`, `MEAN-004`, `TIME-001`, `TIME-002`,
   `CAPT-001`, `FIELD-001` that can fire for its comparison mode (and per-item mode overrides).
   Population: the values that will be compared (a field is compared unless its mode is `ignore`
   and, except for `presence`, only when the fixture sets it).
3. **Dual-path plans** (`ac-1.1.0`, ADR-0017). The cross-path rules `XPATH-001` and `XPATH-002`
   get a criterion (`AC-XPATH-001`, population the expected items in scope; `AC-XPATH-002`, no
   population) only when the plan registers `pathB`; in a dual-path plan every other criterion's
   assertion ends "(Checked on each of the two pre-registered paths.)" and counts the findings of
   both paths. For a single-path plan `ac-1.1.0` derives exactly what `ac-1.0.0` derives (with the
   new version string). V20 rejects a cross-path criterion in an `ac-1.0.0` plan or a plan without
   `pathB`.
4. **Profile.** A `requirement-profile/v1` document (`evidence.ParseRequirementProfile`, strict:
   `{"schema": "https://evidencemesh.io/schemas/requirement-profile/v1", "profileId", "criteria":
   [{"id", "requirement"?, "maxFindings"?}]}`) sets the requirement reference and, if given, a
   different threshold for the criteria it names; a criterion ID the plan does not have is an
   error. `emctl demo --requirement-profile FILE`.

Because the criteria are in the signed, time-stamped plan, they are fixed before collection (V05,
V07, V08). They are derived after seeding, from the seeded ground truth, like the rest of the plan
(§11).

`FixtureRef`:

| Field | Type | Meaning |
|---|---|---|
| `name` | string | Fixture set name. |
| `version` | string | Fixture set SemVer. |
| `sourceHash` | string (hex) | SHA-256 of JCS(parsed fixture set) (`fixture.Expand`). |
| `expectedHash` | string (hex) | SHA-256 of JCS(`{metadata, sourceHash, containers, items}`) of the expanded set, before seeding. |

`Recipe` (`provider.Recipe`):

| Field | Type | Meaning |
|---|---|---|
| `name` | string | Recipe name (demo: `sim-list-all`). |
| `provider` | string | Provider name. |
| `evidenceType` | string | Evidence type label of the recipe. (In the demo this is the fixture set name; see §11.) |
| `method` | string | Provider-specific method, e.g. `list`, `delta`, `export`. |
| `containers` | array of string, optional | Container keys in scope; absent = all containers. |
| `pageSize` | integer | Requested page size. |
| `includeDeleted` | boolean | Ask the provider for deleted items. |
| `includeHistory` | boolean | Ask the provider for edit history / versions. |
| `downloadContent` | boolean | Collector fetches child content and hashes it itself. |
| `endpoint` | string, **optional** (`omitempty`, since `rs-1.7.0`) | The HTTP method and path template the method reads (`GET /users/{mailbox}/mailFolders/{folderId}/messages`): the provider's declared endpoint for `method` (`provider.MethodSpec`), on its collect allow-list. PRD FR-REC-01. |
| `idType` | string, **optional** (`omitempty`, since `rs-1.7.0`) | The ID type the method returns (`item-id`, `ImmutableId`, `message-id`, `channel-ts`). |
| `query` | string, **optional** (`omitempty`, since `rs-1.7.0`) | A provider query restricting the collection. Declared by the recipe format; **no collection method of this build supports one**, so recipe validation and the campaign refuse a recipe that sets it (the ground truth would first have to be restricted to the query's semantics). |
| `dateRange` | object `{from, to}`, **optional** (`omitempty`, since `rs-1.7.0`) | A date range restricting the collection (RFC 3339 UTC, `Z`). Declared and refused like `query`. |
| `settleMillis` | integer, **optional** (`omitempty`, since `rs-1.7.0`) | The seed settle window the recipe runs under, in milliseconds; must equal the provider's (`plan.seedSettle.windowMillis`, V22). A recipe for a provider without a settle window must not set it. |

The recipe's parameters are checked against the provider's declared methods before the plan is
committed (`provider.CheckRecipe`: method known; `endpoint` and `idType`, when set, the method's;
`pageSize` within `1..maxPageSize`, or `0` for a method that does not page; no `query` or
`dateRange`; `settleMillis` the provider's window). Recipe **documents** (YAML or JSON,
`apiVersion: evidencemesh.io/v1`, `kind: Recipe`, JSON Schema `internal/recipe/recipe-v1.schema.json`)
carry the same fields and are described in `docs/architecture/RECIPES.md`. The plan records the
recipe as parsed, so the recipe document's content is bound by the plan's signature; the built-in
recipe files under `internal/recipe/builtin/` have golden hashes (`recipe.Hash`).

`Limitation` (`reconcile.Limitation`):

| Field | Type | Meaning |
|---|---|---|
| `id` | string | Limitation identifier. |
| `provider` | string | Applies only when equal to the ground-truth provider. |
| `rule` | string | Rule ID it covers. |
| `kind` | string, optional | Item kind; absent = any kind. |
| `field` | string, optional | Field; absent = any field. |
| `reason` | string | Why the behaviour is expected. |
| `source` | string | URL of the provider documentation (for the simulator's own cap: the repository file that specifies it). |
| `accessDate` | string, **optional** (`omitempty`, since `rs-1.4.0`) | When `source` was read (`YYYY-MM-DD`). Cited in the finding's annotation. |
| `apiPath` | string, **optional** (`omitempty`; registry `lr-1.2.0`) | The API request the limitation concerns (method and path), PRD FR-ENG-05. Registry metadata: it changes no result, so any rule set may carry it. |
| `firstObserved` | string, **optional** (`omitempty`; registry `lr-1.2.0`) | The date (`YYYY-MM-DD`) the behaviour was first observed in a run, or `not-observed` (`model.NotObserved`) until a run against a live tenant shows it. No entry is observed yet: every behaviour comes from provider documentation or the simulator. Registry metadata, like `apiPath`. |
| `beyondListingPosition` | integer, **optional** (`omitempty`, since `rs-1.4.0`) | Makes the entry a documented **listing cap** of N = this value items per container listing (generated from a registry cap, `limits.CapLimitation`). It must be positive, and the entry must name rule `COMP-001` and no field. It covers a COMP-001 finding only for an item the cap documents as not returned: when the item's kind declares a listing order (`creation`, `creation-desc`), an item whose 0-based position in that order among the container's items expected present is N or later; when the order is `unspecified`, every item not returned, but only if the collection returned exactly N of the container's n > N expected items. An item missing before the cap is never covered. Under rule sets before `rs-1.4.0` it covers nothing (and V10 rejects it). |

---

### 5.2 Pre-registration (`preregistration.json`, `rs-1.8.0`+, ADR-0026)

Go type `evidence.PreRegistration`, schema identifier
`https://evidencemesh.io/schemas/pre-registration/v1`, payload type
`application/vnd.evidencemesh.pre-registration+json; version=1`. Built by
`evidence.BuildPreRegistration` and written by `Writer.PreRegister` (DSSE envelope signed by the
key that later signs the plan, and an RFC 3161 token over the signature) **before the first seed
request**. The seeder (`campaign.PreRegistered.Seed`) waits until its clock has passed the token's
time (at most 10 s) before seeding.

| JSON field | Type | Meaning |
|---|---|---|
| `schema` | string | Always `https://evidencemesh.io/schemas/pre-registration/v1`. |
| `preRegistrationId` | string | `prereg_` + 32 hex chars from a CSPRNG. |
| `createdAt` | string | Wall-clock time, self-asserted; the trusted time is `preregistration.tsr`. |
| `planVersion` | object `PlanVersion` | §5.3. |
| `definition` | object | `{subject, judgement}`: what defines the test. Its SHA-256 (JCS) is `planVersion.definitionSha256`. |
| `definition.subject` | object | What is tested: `provider`, `evidenceType`, `fixture` (`FixtureRef`), `seedPlanSha256` (SHA-256 of JCS of the expanded fixture's ordered seed steps), `seedSteps`, `catalogueSha256` (SHA-256 of JCS of the provider catalogue), `expectedItems`, `expectedGroundTruthSha256` (below), `recipe`, `pathB` (optional). Its SHA-256 is `planVersion.subjectSha256`. |
| `definition.judgement` | object | How results are judged: `ruleSet`, `ruleCatalogueHash`, `limitations`, `acceptanceCriteria` (verdict policy), `criteriaVersion`, `requirementProfile` (optional), `seedVerification`, `seedSettle`, `stabilityReRead` (as in §5), `limitationsRegistry` (optional, as `plan.limitationsRegistry`; set when the run names a registry, and copied into the seed record's plan). |
| `baselineSchema` | array of string, optional | As in §5; a reference for MEAN-003, **not** part of the definition. |
| `engineVersion` | string | Build version of the engine. |

`expectedGroundTruthSha256` is SHA-256 of JCS of the list of each expected item's **expectation**,
sorted by key then marker: the item with everything removed that seeding assigns, namely
`providerId`, `rawRef`, `position`, and every field the catalogue marks `captured` or does not
declare (`evidence.ExpectedGroundTruthSHA256`). It is computed from the expanded fixture before
seeding and recomputed by V23 from the seeded ground truth.

`plan.json` (§5) is the pack's seed record: V23 requires that it names this pre-registration
(`seedRecord`) and that `provider`, `evidenceType`, `fixture`, `recipe`, `pathB`, `ruleSet`,
`ruleCatalogueHash`, `limitations`, `acceptanceCriteria`, `seedVerification`, `seedSettle`,
`stabilityReRead`, `baselineSchema` and `assertionCriteria.version` / `.profile` equal the
pre-registered values.

### 5.3 Plan versions (`PlanVersion`, ADR-0026)

| JSON field | Type | Meaning |
|---|---|---|
| `stream` | string | `provider/evidenceType/fixture/recipe`: the drift-ledger stream (`evidence.StreamID`). |
| `version` | string | Semantic version `MAJOR.MINOR.PATCH`. `1.0.0` for a stream's first plan; a changed subject is the next MAJOR, a changed judgement alone the next MINOR; PATCH is reserved and stays `0`. |
| `definitionSha256` | string (hex) | SHA-256 of JCS(`definition`). |
| `subjectSha256` | string (hex) | SHA-256 of JCS(`definition.subject`). |
| `supersedes` | string (hex), optional | `definitionSha256` of the version this one replaces; absent for `1.0.0`. |

The same definition keeps the same version record; a changed definition never reuses a version.
The drift ledger enforces the chain per stream on every append and replay
(`evidence.CheckPlanSuccession`): the same definition with the identical record, or a new
definition that supersedes the stream's last recorded plan with its exact next MAJOR or MINOR.
`manifest.planVersion` (§6) and each observation's `plan` in the ledger carry the record. A plan
change is a comparison boundary for drift (ADR-0026): events of the run carry `planChanged`, and
the period pack lists `planChanges` (§12.2).

## 6. The Manifest (`manifest.json`)

Go type `evidence.Manifest`, schema identifier `https://evidencemesh.io/schemas/run-manifest/v1`.
Written by `Writer.Seal` after collection and reconciliation.

| JSON field | Type | Meaning |
|---|---|---|
| `schema` | string | Always `https://evidencemesh.io/schemas/run-manifest/v1`. |
| `runId` | string | `run_` + 32 hex chars from a CSPRNG. |
| `planPayloadSha256` | string (hex) | SHA-256 of the exact plan payload bytes (= SHA-256 of `plan.json`). Binds the manifest to one plan. |
| `provider` | string | Copied from the plan. |
| `evidenceType` | string | Copied from the plan. |
| `tenant` | string | Copied from the plan. |
| `fixture` | `FixtureRef` | Copied from the plan. |
| `groundTruthRoot` | string (hex) | Copied from the plan. |
| `groundTruthSha256` | string (hex) | SHA-256 of `ground-truth.json` as shipped. |
| `recipe` | `Recipe` | The recipe recorded in the collection (`collection.recipe`). |
| `versions` | object | See below. |
| `configuration` | object | Configuration details. See below. |
| `configurationFingerprint` | object | `{sha256, components}`: per-component hashes of our side of the configuration. See below. |
| `collectionStarted` | string | Wall-clock start of collection, RFC 3339 UTC (self-asserted). |
| `collectionEnded` | string | Wall-clock end of collection, RFC 3339 UTC (self-asserted). |
| `counts` | object | See below. |
| `evidence` | object `EvidenceRoots` | Commitments to the shipped data. See below. |
| `results` | object `Result` | Full reconciliation result (§6.1). |
| `resultHash` | string (hex) | `ResultHash(results)` (§8.4). |
| `tsa` | string | TSA name: its URL, or `local-development-tsa`. |
| `verification` | string | `evidence.VerificationText`: how to verify. |
| `wording` | string | `evidence.WordingText`: "Objective test results for use in the recipient's own method validation or verification. This is not a statement that any method is valid, and it makes no claim about admissibility." |
| `pathB` | object `PathBRecord`, **optional** (`omitempty`, since `rs-1.5.0`) | Present exactly when `plan.pathB` is: `{recipe, collectionRoot, collectionItems, requests}`, the second path's recipe (`collection.json` → `pathB.recipe`, equal to `plan.pathB`, V09), `ItemsRoot(pathB.items)` (§8.1), the number of its top-level items and of its request rows (V12). `collectionSha256` covers it too, since path B's collection is inside `collection.json`. Top-level `counts` and `evidence` describe path A (`counts.requests` too: path B's are `pathB.requests`), except `counts.captures` and `evidence.capturesRoot`, which cover the whole pack. |
| `planVersion` | object `PlanVersion`, **optional** (`omitempty`, since `rs-1.8.0`; ADR-0026) | The pre-registered plan version (§5.3), copied from `plan.seedRecord.planVersion`; V23 requires it to equal the pre-registration's. The drift ledger records it with the run, and a period pack's P08 requires it to equal the ledger's record. Present under an older rule set it fails V10. |
| `seedSettle` | object `SeedSettleRecord`, **optional** (`omitempty`, since `rs-1.7.0`) | The settle record of the seed read-back (PRD FR-EVD-01 #7): a copy of `collection.json` → `seedReadBack.settle` (`{window, rounds, deadline, …}`), lifted into the signed manifest so the settle window the run followed is readable without the collection. Absent when the run had no settle window. V22. |
| `countsByContainer` | array of `ContainerCount`, **optional** (`omitempty`, since `rs-1.7.0`) | Counts per container (PRD FR-EVD-01 #8): `{container, kind?, expected, retrieved}` for every ground-truth container in the recipe's scope and every container the collection returned items in, sorted by `container` (`evidence.ContainerCounts`). `expected` counts top-level ground-truth items expected present (not deleted, or deleted where the kind shows deleted items and the recipe includes them, as reconciliation does); `retrieved` counts top-level collected items. `pathB.countsByContainer` does the same for path B. V22 recomputes both. |
| `drift` | object `DriftRecord`, **optional** (`omitempty`, since `rs-1.7.0`) | Drift transitions (PRD FR-EVD-01 #17): the drift-state changes this run causes in the drift ledger it is recorded in, previewed against the ledger before sealing (`drift.Ledger.Preview`). See below. Absent when the run is sealed without a ledger. |
| `criteriaAssessment` | object `CriteriaAssessment`, **optional** (`omitempty`) | Criterion-by-criterion assessment of compliance with `plan.assertionCriteria` (§6.2). Present exactly when the plan has criteria. Outside `results`, so it changes neither `resultHash` nor the verdict. |

`versions`:

| Field | Type | Meaning |
|---|---|---|
| `engine` | string | Engine build version. |
| `ruleSet` | string | Rule set that produced `results` (`results.ruleSet`). |
| `collector` | string | `<provider name>/<engine version>` (e.g. `sim/dev`). |
| `normalizers` | array of string | Sorted, de-duplicated normaliser names declared by the catalogue (e.g. `text/v1`, `html-text/v1`). |
| `go` | string | Go toolchain version (`runtime.Version()`). |
| `limitationsRegistry` | string, **optional** (`omitempty`, since `rs-1.7.0`) | Version of the known-limitations registry (`plan.limitationsRegistry.version`; PRD FR-ENG-05, FR-EVD-01 #10). |

`drift` (`evidence.DriftRecord`, since `rs-1.7.0`):

| Field | Type | Meaning |
|---|---|---|
| `stream` | string | The run's drift stream, `provider/evidenceType/fixture.name/recipe.name` (`evidence.StreamID`). |
| `policy` | object `{confirmations, flakyWindow, flakyFlips}` | The ledger's drift policy (`drift.Policy`; RULES.md). |
| `ledgerEntries` | integer | Number of ledger entries (all streams, gaps included) the preview was computed after. |
| `previousRun` | string, optional | Run ID of the stream's latest run in the ledger then (gap entries are not runs); absent for the stream's first run. |
| `transitions` | array of `{signature, rule, from, to}` | The transitions, in signature order: `from` `""` (untracked), `suspected`, `confirmed`, `resolved` or `flaky`; `to` one of the last four. `[]` when the run changes nothing; an `INCONCLUSIVE` or `SEED_INCOMPLETE` run changes nothing (FR-DRF-03). |
| `planChanged` | object `{from, to}`, **optional** (`omitempty`, since `rs-1.8.0`; ADR-0026) | Present when the run is the stream's first compared under a new plan version: `from` is the plan version of the stream's last conclusive run (gaps excluded), `to` this run's `manifest.planVersion.version` (`""` for a run without one), `from` ≠ `to`. The drift ledger then restarts confirmation (a plan change is a comparison boundary). Requires `previousRun` and a conclusive verdict (V22); V10 rejects it before `rs-1.8.0`; P13 checks it against the ledger replay. |

A run is previewed before sealing and recorded in the ledger after it is verified, so another run
of the same stream may be recorded in between. The transitions are then those of the state the run
was previewed against; the ledger's are authoritative. A single pack can only check the record
against its own results (V22); a period pack checks it against the ledger (P13, §12.4).

`configuration`:

| Field | Type | Meaning |
|---|---|---|
| `apiMeta` | map string→string | API metadata seen during collection (sim: `X-Sim-Api-Version`). |
| `providerMeta` | map string→string | Provider metadata from ground truth (`groundTruth.meta`); `{}` when none. |
| `tenantSettings` | map string→string | Operator-supplied tenant settings (retention, holds, licence). Demo: `{"holds":"none","retention":"none (simulated tenant)"}`. |
| `environment` | map string→string | `os` and `arch` of the machine that sealed the pack. |
| `scopes` | object `ScopeRecord`, optional | Scope manifest record (PRD FR-SEED-04). Present when the provider declares a scope manifest (`provider.ScopeReporter`: the simulator, M365, Gmail, Slack); absent in packs sealed before scope recording. See below. |
| `build` | object `BuildRecord`, optional | The build of the program that sealed the run (PRD FR-EVD-04: build digest, SDK/client library versions). Present in packs sealed by a binary that carries Go build information (`evidence.CurrentBuild`); absent in packs sealed before build recording. See below. |
| `tsaIdentity` | object `TSAIdentity`, optional | The time-stamp authority as observed in `plan.tsr` (PRD FR-EVD-04: TSA identity). Absent in packs sealed before TSA identity recording. See below. |

`configuration.scopes` (`evidence.ScopeRecord`):

| Field | Type | Meaning |
|---|---|---|
| `manifest` | object `ScopeManifest` | The provider's declared least-privilege scopes: `provider`, `version` (e.g. `sim-scopes-1`), `roles` (exactly `seed`, `collect`, `verify` in that order; each `{role, identity, scopes: [{name, why, doc, accessed?, unverified?}] sorted by name, note?}`) and `observation` (how granted scopes are observed, with its documentation, or why they cannot be). |
| `granted` | array of `{role, scopes, source}` | Scopes each role's identity was observed to hold during the run, roles in `seed`, `collect`, `verify` order, scopes sorted and unique. A role that could not be observed is absent (M365: none; Gmail: `collect`; Slack: the roles that made a Web API call). |
| `warnings` | array of `{code, role, scopes}` | `provider.CheckScopes(manifest, granted)`: one `SCOPE_EXCESS` per role granted a scope its declaration does not list, with the extra scopes sorted; `[]` when none. A role granted fewer scopes than declared gets no warning (FR-SEED-04 defines only excess). |

The record is configuration, not a result: it never changes findings, the verdict or `resultHash`,
so it needs no rule set. V19 recomputes `warnings`.

`configuration.build` (`evidence.BuildRecord`), read once per process from the Go build information
embedded in the running binary (`runtime/debug.ReadBuildInfo`; types `BuildInfo`, `Module`,
`BuildSetting` as documented by `go doc runtime/debug` for go1.24.7, the same text as
<https://pkg.go.dev/runtime/debug>, accessed 2026-12-16):

| Field | Type | Meaning |
|---|---|---|
| `path` | string | Package path of the main package (`BuildInfo.Path`), e.g. `github.com/hassaankhalid225/evidence-mesh/cmd/emctl`. |
| `module` | object `{path, version, sum?, replace?}` | The main module (`BuildInfo.Main`). `version` is `(devel)` for a build from a source tree (all `make build` and release builds); the release version is in `versions.engine`. |
| `goVersion` | string | Toolchain that built the binary (`BuildInfo.GoVersion`). |
| `settings` | array of `{key, value}` | Build settings whose key is in `evidence.BuildSettingKeys` (`-asan`, `-buildmode`, `-compiler`, `-msan`, `-race`, `-tags`, `-trimpath`, `CGO_ENABLED`, `DefaultGODEBUG`, `GOARCH`, `GOOS`, the architecture level keys `GO386`/`GOAMD64`/`GOARM`/…, `GOEXPERIMENT`, `GOFIPS140`, `vcs`, `vcs.modified`, `vcs.revision`, `vcs.time`), sorted by key. Flags that can carry free text (`-ldflags`, `-gcflags`, `-asmflags`, `CGO_*FLAGS`, `-pgo`) are left out: they can name local paths, and the executable digest covers their effect. Our builds use `-buildvcs=false`, so the `vcs*` keys are normally absent. |
| `executableSha256` | string (hex) | SHA-256 of the running executable file: on Linux `/proc/self/exe` ("attempting to open it will open the executable", proc_pid_exe(5) <https://man7.org/linux/man-pages/man5/proc_pid_exe.5.html>, accessed 2026-12-16), elsewhere the file at the path `os.Executable()` returns, which may have been replaced since the process started. Hashed once per process. Empty when it could not be read. For a release binary it equals the binary's line in `SHA256SUMS` and the hash in its CycloneDX SBOM (`docs/RELEASING.md`); release builds are reproducible, so anyone can rebuild the binary from the tagged tree and compare. |
| `executableNote` | string, optional | Present only when `executableSha256` is empty: a fixed text saying the executable could not be read (never an error message, which could carry a local path). |
| `dependencies` | array of `{path, version, sum?, replace?}` | Every module that contributed packages to the binary (`BuildInfo.Deps`), sorted by path. The connectors use no provider SDK (they call the providers' HTTP APIs with the Go standard library, whose version is `goVersion`), so this list is the binary's client libraries (today `digitorus/pkcs7`, `digitorus/timestamp`, `lib/pq`, `yaml.v3`, and on Windows builds also `golang.org/x/sys` for file locks). |

The verifier cannot prove that the binary that ran had this digest: the record is the sealing
process's own statement, bound by the publisher's signature (V03). V16 checks that it is well
formed and that the fingerprint commits to it.

`configuration.tsaIdentity` (`evidence.TSAIdentity`), read from `plan.tsr` when the plan is
committed (the first token of the run, and the only one that exists before the manifest is
sealed):

| Field | Type | Meaning |
|---|---|---|
| `name` | string | The run's name for its TSA (`Timestamper.Name`: the TSA's URL, or `local-development-tsa`); equal to the manifest's `tsa`. |
| `subject`, `issuer` | string | Distinguished names (Go `pkix.Name.String`, RFC 2253 style) of the certificate that signed the token's CMS SignedData: the certificate the single SignerInfo identifies (its `sid`: issuer and serial number, or subject key identifier; RFC 5652 §5.3) and embedded in the token (RFC 3161 §2.4.1 `certReq`), the same one `VerifyToken` chain-checks (§7). |
| `serial` | string | That certificate's serial number, lowercase hex without leading zeros (Go `big.Int.Text(16)`). |
| `certSha256` | string (hex) | SHA-256 of that certificate's DER encoding. |
| `policy` | string | `TSTInfo.policy` (RFC 3161 §2.4.2), dotted OID: the TSA policy under which the token was issued. |

RFC 3161 <https://www.rfc-editor.org/rfc/rfc3161> and RFC 5652 <https://www.rfc-editor.org/rfc/rfc5652>,
accessed 2026-12-16.

`configurationFingerprint` (PRD FR-EVD-04): `components` maps each name to the SHA-256 (hex) of the
canonical JSON of:

| Component | Canonical JSON of |
|---|---|
| `engine` | `{"engine": versions.engine, "go": versions.go}` |
| `ruleSet` | `versions.ruleSet` (a JSON string) |
| `collector` | `versions.collector` |
| `normalizers` | `versions.normalizers`, sorted |
| `fixture` | `fixture` |
| `recipe` | `recipe` |
| `api` | `configuration.apiMeta` (`{}` if absent) |
| `tenant` | `configuration.tenantSettings` |
| `environment` | `configuration.environment` |
| `scopes` | Only when `configuration.scopes` is present: `{"provider": manifest.provider, "manifest": manifest.version, "declared": {role: sorted declared names}, "granted": {role: sorted granted scopes}}` (citations and wording are left out; warnings are derived). Absent otherwise, so older packs recompute exactly as before. |
| `build` | Only when `configuration.build` is present: `{"path", "module", "goVersion", "settings", "executableSha256"}` from it (`settings` `[]` when absent; `dependencies` and `executableNote` left out). |
| `dependencies` | Only when `configuration.build` is present: `configuration.build.dependencies` (`[]` when empty). |
| `tsa` | Only when `configuration.tsaIdentity` is present: `configuration.tsaIdentity`. |
| `pathB` | Only in a dual-path run (`manifest.pathB` present, `rs-1.5.0`): `manifest.pathB.recipe`. A second path is our configuration, so a changed path B is our change in drift attribution. |
| `limitationsRegistry` | Only when `versions.limitationsRegistry` is present (`rs-1.7.0`): that version (a JSON string). A new registry version is our change. |

`sha256` is the SHA-256 of the canonical JSON of the `components` map. Drift tracking compares
components between runs, so a drift event that coincides with one of our own changes names the
changed components (FR-DRF-06). A changed `build` (a new binary) or `dependencies` (a module
version) is our change. `tsa` is the only component drift attribution leaves out
(`evidence.NotAttributableComponents`): the TSA stamps signatures after the plan and after the
results exist, so a renewed TSA certificate cannot change what a run collects. The drift tracker,
the drift issue detail and the Change Event export all use `evidence.AttributableChanges`; the
period report's configuration history (§12.6, section G) lists every changed component, `tsa`
included.

`counts`:

| Field | Type | Meaning |
|---|---|---|
| `expectedItems` | integer | `results.stats.expectedItems`. |
| `collectedItems` | integer | Top-level items in `collection.json`. |
| `matchedItems` | integer | `results.stats.matchedItems`. |
| `requests` | integer | Number of HTTP exchanges recorded in collection telemetry. |
| `captures` | integer | Number of capture files in the pack. |

`evidence` (`EvidenceRoots`):

| Field | Type | Meaning |
|---|---|---|
| `collectionRoot` | string (hex) | `ItemsRoot(collection.items)` (§8.1). |
| `collectionItems` | integer | Number of top-level collected items. |
| `collectionSha256` | string (hex) | SHA-256 of `collection.json`. |
| `capturesRoot` | string (hex) | `CapturesRoot(sorted capture digests)` (§8.2). |
| `captureCount` | integer | Number of capture files. |

### 6.1 Results (`reconcile.Result`)

| Field | Type | Meaning |
|---|---|---|
| `ruleSet` | string | Equals `plan.ruleSet` (`rs-1.8.0` for new pre-registered packs, `rs-1.7.0` without a pre-registration). |
| `verdict` | string | `PASS`, `WARN`, `FAIL`, `INCONCLUSIVE` or, since `rs-1.1.0`, `SEED_INCOMPLETE` (policy in `plan.acceptanceCriteria`; code `reconcile.verdict` and `reconcile.CheckSeed`). |
| `stats` | object | `expectedItems`, `collectedItems`, `matchedItems`, `expectedChildren`, `matchedChildren`, `fieldsCompared` (integers) and `findingsByRule` (map rule ID → integer). |
| `findings` | array of `Finding` | Sorted by severity rank (critical first), then by signature string. `[]` when none. |
| `seedCheck` | object `SeedCheck`, **optional** (`omitempty`) | Since `rs-1.1.0` (never present under `rs-1.0.0`). Seed verification outcome; present when the plan pre-registered seed verification or the collection records a read-back. Not complete ⇒ `verdict` is `SEED_INCOMPLETE`. |
| `paths` | array of `PathResult`, **optional** (`omitempty`, since `rs-1.5.0`) | Dual-path run only: path A, then path B, each `{path: "A"|"B", recipe: recipe name, method, verdict, stats}`, where `verdict` is the verdict policy over that path's own findings and `stats` its statistics (as `stats` above, `findingsByRule` counting only that path's findings). In a dual-path run the top-level `stats` are path A's except `findingsByRule`, which counts every finding of both paths and the comparison. |
| `crossPath` | object `CrossPathSummary`, **optional** (`omitempty`, since `rs-1.5.0`) | Dual-path run only: `{itemsCompared, inBoth, onlyA, onlyB, childrenCompared, valuesCompared, disagreements, verdict}`: ground-truth items in scope; those returned by both paths, only by A, only by B; expected child objects of items returned by both; field values compared between the paths; cross-path findings not classed `expected`; and the verdict policy over the cross-path findings alone (degraded transport on either path counting as degraded). The run's `verdict` is the worst of `paths[0].verdict`, `paths[1].verdict` and `crossPath.verdict` in the order FAIL, INCONCLUSIVE, WARN, PASS; `SEED_INCOMPLETE` (one seed check and one stability check for both paths) takes precedence and is then also every path's and the comparison's verdict. |
| `stabilityCheck` | object `StabilityCheck`, **optional** (`omitempty`, since `rs-1.2.0`) | Stability re-read outcome (PRD FR-SEED-05); present when the plan pre-registered the re-read and there is at least one COMP-001 finding not covered by a limitation, or the collection records a re-read. Not complete ⇒ `verdict` is `SEED_INCOMPLETE`. |

`SeedCheck` (`reconcile.SeedCheck`, computed by `reconcile.CheckSeed(groundTruth, collection.seedReadBack)`):

| Field | Type | Meaning |
|---|---|---|
| `method` | string | Read path (`seedReadBack.method`); `""` when pre-registered but not recorded. |
| `compared` | array of string | Identity fields compared, sorted (`container`, `deleted`, `kind`, `parent`). |
| `items` | integer | Ground-truth items to read back (from `rs-1.6.0`, not counting `notObservable` items). |
| `verified` | integer | Items read back with the recorded identity. |
| `missing` | array of `SeedIssue` | Items not proven present, sorted by key then provider ID. `[]` when none. |
| `mismatched` | array of `SeedIssue` | One entry per differing identity field, sorted by key, provider ID, field. `[]` when none. |
| `notObservable` | array of `SeedIssue`, **optional** (`omitempty`, since `rs-1.6.0`) | Seeded items that are deleted and of a kind whose catalogue entry declares deleted items not visible (`observability.deletedVisible: false`; `reconcile.DeletedNotObservable`): no read can prove them, so they are not required. Sorted by key then provider ID; `explanation` says why. Absent when none, and always absent under earlier rule sets (V10). |

`SeedIssue`: `key`, `providerId`?, `field`? (mismatched only), `expected`?, `observed`?, `status`?
(HTTP status of the read), `rawRef`? (capture digest of the read's raw response), `explanation`
(fixed text per outcome).

`StabilityCheck` (`reconcile.StabilityCheck`, computed by `reconcile.CheckStability(groundTruth,
StabilityKeys(findings), collection.stabilityReadBack)`): the `SeedCheck` fields above, restricted
to the re-read items, plus `keys` (array of string: the item keys of the COMP-001 findings not
reclassified as `expected`, sorted, unique) and `label` (string, optional: `tenant-instability-suspected`
when not complete).

`collection.json` (`provider.Collection`) carries the observations as `seedReadBack`
(**optional**, omitted when the provider has no seed verifier; the simulator, Microsoft 365 mail,
Gmail and Slack all have one): `{method, compared, items,
settle?}` where each item is `{key, providerId, status, found, kind?, containerId?, parentId?,
deleted, captureRef?, round?, readAt?, earlierCaptureRefs?}`, sorted by key. `round` (omitted for
the first round) and `readAt` (RFC 3339 UTC with nanoseconds, the start of that round) are set
when the final read of the item was made in a later settle round; `earlierCaptureRefs` lists the
capture digests of its earlier rounds' responses. `settle` (**optional**, since `rs-1.2.0`) is
`{window, startedAt, deadline, rounds}`: the `SeedSettle` followed, the start of the first round,
`startedAt` + window, and the number of rounds. The campaign fills it in before collection; the
collector under test never does.

`pathB` (**optional**, since `rs-1.5.0`) is path B's `provider.Collection` of a dual-path run:
`{recipe, items, telemetry, …}` as collected by `plan.pathB`, with its own request rows (`seq`
from 0) and captures. It never carries `seedReadBack`, `stabilityReadBack` or a nested `pathB`
(V10): those are recorded once, on the top-level collection, for both paths.

`stabilityReadBack` (**optional**, since `rs-1.2.0`) has the same shape (never `settle`, `round` or
`readAt`): the re-read, after collection, of the items of the COMP-001 findings not covered by a
limitation. Omitted when the provider has no seed verifier or there was nothing to re-read.

`Finding`:

| Field | Type | Meaning |
|---|---|---|
| `rule` | string | Rule ID (e.g. `COMP-001`). Exactly one rule per finding. |
| `class` | string | `completeness`, `meaning`, `structure`, `identity`, `cosmetic`, `transport` or `expected`. |
| `severity` | string | `critical`, `major`, `minor` or `info`. |
| `category` | string | Error-taxonomy category of the finding's rule (`incompleteness`, `inaccuracy:existence`, `inaccuracy:alteration`, `inaccuracy:association`, `inaccuracy:corruption`, `misinterpretation`, `none`); must equal the rule's `category` in the catalogue (§8.3, check V18). From rule set `rs-1.3.0` (PRD FR-ENG-06); absent before, and V10 rejects it in an older pack. |
| `container`, `key`, `childKey`, `field`, `providerId` | string, optional | Subject of the finding (`key`, `childKey`: fixture keys). |
| `expected`, `observed` | string, optional | Values compared (long values clipped to 512 bytes plus a length note). |
| `rawRef` | string (hex), optional | Capture digest of the raw response that produced the observed item (from `rs-1.3.0` also COMP-003: the first of the duplicates; ORDER-001: the item returned out of order; STRUCT-001 for a new path: the first response showing it). |
| `requests` | array of integer, **optional** (`omitempty`) | Sequence numbers (`collection.json` → `telemetry.requests[].seq`) of the request rows whose responses are the evidence, ascending. Fixed per rule (`reconcile.linkRequests`): XPORT-001 → every 429/5xx row; a finding with `rawRef` → every row whose `captureRef` is `rawRef` (COMP-003 → the rows of every duplicate); a finding about something absent (COMP-001, COMP-005, COMP-006) → every row made for its `container`; STRUCT-001 for a new path → the first row whose response shows it (`reconcile.FingerprintSources`). Omitted when none applies: STRUCT-001 for a path absent from every response, or a container for which no request was made (the missing row is the evidence). From rule set `rs-1.3.0` (PRD FR-ENG-06, NFR-AUD-01); V10 rejects it in an older pack. |
| `explanation` | string | Plain-English explanation. |
| `annotations` | array of string, optional | Extra context, e.g. `known-limitation: <reason> (<source>)` (from `rs-1.4.0`: `(<source> (accessed <accessDate>))` when the limitation has an access date), `page-boundary`, and for a finding covered by a listing cap (from `rs-1.4.0`) `listing-cap: item <i> of <n> in the documented listing order (<order>) of the container; one listing returns the first <N>` or, for an undocumented order, `listing-cap: <N> of <n> expected items returned, exactly the documented cap of <N>; …`. |
| `limitation` | string, optional | Limitation ID when the finding was reclassified to `expected`. |
| `path` | string, **optional** (`omitempty`, since `rs-1.5.0`) | Dual-path run only: `A` or `B`, the path whose collection the finding is about; its `requests` are rows of that path's collection (path B: `collection.json` → `pathB` → `telemetry.requests`). Absent for a cross-path finding (XPATH-001, XPATH-002), which compares both paths, links no request rows and cites the capture of the observation it compares in `rawRef` (XPATH-001: the item the returning path returned; XPATH-002: path B's item). In a dual-path run the drift signature appends `|A` or `|B` (`Finding.Signature`), so the same problem on the two paths is tracked separately. |

Each finding links to its evidence (PRD FR-ENG-06, NFR-AUD-01): rule ID (`rule`), error category
(`category`, the rule's category, which the plan commits to through `ruleCatalogueHash`, §8.3),
fixture key (`key`, `childKey`), request rows (`requests`) and raw capture (`rawRef`), from rule set
`rs-1.3.0`. Packs sealed under `rs-1.0.0` to `rs-1.2.0` have no `category` or `requests` in their
findings (and COMP-003, ORDER-001 and STRUCT-001 findings no `rawRef`); readers fall back to the
rule's category, and V18 does not apply to them.

### 6.2 Criteria assessment (`criteriaAssessment`)

Computed at seal time by `evidence.AssessCriteria(plan.assertionCriteria, results, resultHash,
groundTruth)` and recomputed by V20 from the recomputed results. Rules (`ac-1.0.0` and `ac-1.1.0`
alike; in a dual-path run the findings of both paths and the cross-path findings are assigned the
same way, so XPATH-001 goes to `AC-XPATH-001`):

1. Each finding is assigned to one criterion: none for `XPORT-001`; for a field rule,
   `AC-FIELD-<kind>.<field>` (kind of the ground-truth item with the finding's `key`, or of its
   child with the finding's `childKey`); otherwise `AC-<rule>`. The criterion must exist and list
   the rule, else the finding is unassigned.
2. Per criterion: `findings` = assigned findings with `class` ≠ `expected`; `covered` = those with
   `class` = `expected` (documented known limitations).
3. Verdict `SEED_INCOMPLETE`: every criterion `not-assessed` (the ground truth is not proven
   intact). Otherwise `met` when `findings` ≤ `maxFindings`, else `not-met`.
4. `outcome`: `not-assessed` (SEED_INCOMPLETE), `all-met` (no `not-met` and no unassigned finding)
   or `not-all-met`.

| Field | Type | Meaning |
|---|---|---|
| `version` | string | Equals `plan.assertionCriteria.version`. |
| `criteriaSha256` | string (hex) | SHA-256 of the canonical JSON of `plan.assertionCriteria`. |
| `resultHash` | string (hex) | Equals the manifest's `resultHash`: the results assessed. |
| `outcome` | string | `all-met`, `not-all-met` or `not-assessed`. |
| `met`, `notMet`, `notAssessed` | integer | Number of criteria with each status. |
| `unassignedFindings` | integer | Findings (other than transport) under no criterion; 0 for criteria derived by `ac-1.0.0`. |
| `criteria` | array | `{id, status, findings, covered}` per criterion, in plan order; `status` is `met`, `not-met` or `not-assessed`. |

The assessment never changes the verdict, which follows the rule set's verdict policy. With the
derived thresholds (all 0), PASS coincides with `all-met`, SEED_INCOMPLETE with `not-assessed`,
and every other verdict with `not-all-met` (test `TestCriteriaCoverEveryFindingOfEveryDriftProfile`);
a customer profile with a higher threshold can make `all-met` coincide with WARN or FAIL.

---

## 7. Trusted timestamps (`plan.tsr`, `manifest.tsr`, `preregistration.tsr`)

Each `.tsr` file is a DER-encoded RFC 3161 `TimeStampToken` (CMS SignedData), **not** a full
`TimeStampResp`.

- **Message imprint** = SHA-256 of the **raw signature bytes** of the first DSSE signature in the
  corresponding envelope (base64-decoded `signatures[0].sig`). Hash algorithm MUST be SHA-256.
- The token MUST embed the TSA certificate (requests set `certReq=true`; `HTTPTSA` also sends and
  checks a 64-bit nonce and the imprint at issue time).
- Verification (`VerifyToken`): parse and check the CMS signature; require SHA-256; compare the
  imprint; identify the **actual CMS signer** (`pkcs7.GetOnlySigner`, exactly one signer); require
  the time-stamping extended key usage on that signer; if trusted roots are supplied, chain that
  signer certificate to them at the token's `genTime` with the time-stamping EKU.
- A pack stamped by `LocalTSA` carries subject `EvidenceMesh DEVELOPMENT TSA (untrusted)`. Such
  timestamps prove internal consistency only, not time to a third party.
- The identity of the TSA (signer certificate subject, issuer, serial, SHA-256, and the token's
  policy) is read from `plan.tsr` and recorded in `configuration.tsaIdentity` (§6); V16 reads it
  again from `plan.tsr` and compares.

---

## 8. Hashes and Merkle trees

### 8.1 `ItemsRoot` (ground truth and collection)

RFC 6962 §2.1 Merkle Tree Hash with SHA-256 (`internal/merkle`):

```
leaf_i    = canonical JSON bytes (§3) of items[i]          (one model.Item, children nested inside)
LeafHash  = SHA-256(0x00 || leaf_i)
NodeHash  = SHA-256(0x01 || left || right)
MTH([])   = SHA-256("")                                     (empty tree)
MTH([h])  = h
MTH(D[n]) = NodeHash(MTH(D[0:k]), MTH(D[k:n]))  where k = largest power of two < n
```

Leaves are taken **in the order of the `items` array in the file**:

- `ground-truth.json`: items are sorted by `model.SortItems` (key, then provider ID, then marker;
  children sorted the same way, recursively).
- `collection.json`: items are in **collection order** (containers in key order, then page order
  as returned by the provider). This order is evidence (it feeds ORDER-001 and COMP-005) and is
  deliberately not re-sorted.

Only top-level items are leaves; children are inside their parent's leaf.

The number of leaves is signed too: `plan.groundTruthItems` for the ground-truth tree and
`manifest.evidence.collectionItems` for the collection tree (V11, V12). An item inclusion proof
(§14) uses these counts as the tree size.

`model.Item` JSON fields: `key`?, `kind`, `container`?, `parent`?, `providerId`?, `marker`?,
`fields` (map string→string, canonical text forms), `expect`? (map field→mode), `deleted` (bool),
`edited` (bool), `history`? (array of maps), `children`? (array of items), `rawRef`?, `position`
(integer, −1 when unknown). `?` = omitted when empty.

### 8.2 `CapturesRoot`

```
digests  = all capture digests, de-duplicated, sorted ascending as lowercase hex strings
leaf_i   = the 32 raw bytes of digests[i]  (hex-decoded, NOT the file content)
root     = MTH over those leaves (same tree as §8.1, leaf prefix 0x00 applied to the 32 bytes)
```

At seal time `digests` is the set of digests **referenced** by `ground-truth.json` (`log[].captureRef`),
and by `collection.json` (`telemetry.requests[].captureRef`, every item's or child's `rawRef`,
`seedReadBack.items[].captureRef` and `.earlierCaptureRefs[]`, and
`stabilityReadBack.items[].captureRef`; in a dual-path run also `pathB.telemetry.requests[].captureRef`
and every `rawRef` of `pathB.items` and their children).
At verification time V13 recomputes the root over the digests **found in `captures/`** and also
requires every referenced digest to be present, so the two sets must be equal.

### 8.3 `RuleCatalogueHash`

`hex(SHA-256(JCS(reconcile.Rules())))`, where `Rules()` is the array of rule objects
`{id, name, class, severity, firesWhen, category}` in catalogue order. Any change to a rule's text,
class, severity or category changes this hash. Each released rule set records the frozen hash of
its own catalogue (`reconcile.RuleSet.CatalogueSHA256`, §10); `rs-1.0.0` and `rs-1.1.0` share
`36431f61edcd9ad511b896fa8ad06652af0da68e29ed58615a94cdc7b03f226d` (as do `rs-1.2.0` to
`rs-1.4.0`); `rs-1.5.0` adds XPATH-001 and XPATH-002 and has
`72b00a14ef93b72e5e97d33c61a9569c41dd43676019461abd9b0df0cd75f7a1`.

### 8.4 `ResultHash`

`hex(SHA-256(JCS(results)))` over the `reconcile.Result` object (§6.1).

### 8.5 Other hashes

| Name | Definition |
|---|---|
| `planPayloadSha256` | SHA-256 of the plan payload bytes. |
| `groundTruthSha256` | SHA-256 of `ground-truth.json` bytes (which are canonical). |
| `collectionSha256` | SHA-256 of `collection.json` bytes (which are canonical). |
| Capture file name | SHA-256 of the capture file bytes, exactly as received from the provider (response body only). |
| `fixture.sourceHash` | SHA-256 of JCS of the parsed fixture set. |
| `fixture.expectedHash` | SHA-256 of JCS of `{metadata, sourceHash, containers, items}` after expansion. |
| Key ID | SHA-256 of the raw 32-byte Ed25519 public key. |

---

## 9. Verification procedure (`evidence.Verify`, CLI `emverify`)

The verifier never stops at the first failure; it reports every check, sorted by ID. Exit status
of `emverify`: `0` verified, `1` verification failed, `2` usage or I/O error. It needs no network.

| ID | Check | Passes when |
|---|---|---|
| V00 | Read file | Emitted (as a failure) for any expected file that cannot be read. |
| V01 | Publisher key | Shipped keys are well-formed and correctly named. With `--key`: uses only the supplied keys. Without: uses shipped keys and **warns** ("proves integrity, not authorship"). |
| V02 | Plan signature | §4.3 succeeds for `plan.dsse.json` with type `…test-plan…` and the payload is canonical. |
| V03 | Manifest signature | Same for `manifest.dsse.json` with type `…run-manifest…`. |
| V04 | TSA trust | With `--tsa-root`: trusted. Else shipped `tsa/tsa-root.pem` is used with a **warning**. Else **warning**: tokens checked but not chained. A corrupt shipped root fails. |
| V05 | Plan timestamp | §7 succeeds for `plan.tsr` against the plan signature. |
| V06 | Manifest timestamp | §7 succeeds for `manifest.tsr` against the manifest signature. |
| V07 | Plan registered before results | Plan token time is **not after** manifest token time (equal times pass). |
| V08 | Manifest references this plan | `SHA-256(plan payload) == manifest.planPayloadSha256`. |
| V09 | Method unchanged since plan | `plan.fixture == manifest.fixture`, `plan.groundTruthRoot == manifest.groundTruthRoot`, `plan.groundTruthSha256 == manifest.groundTruthSha256`, `plan.recipe` deep-equals `manifest.recipe`, `plan.ruleSet == manifest.versions.ruleSet`; in a dual-path run `plan.pathB` and `manifest.pathB` are both present and `plan.pathB` deep-equals `manifest.pathB.recipe`. |
| V10 | Rule set released and known to this verifier | `plan.ruleSet` is a released rule set the verifier has (`reconcile.LookupRuleSet`; else FAIL with the reason: newer than this verifier, or not a released rule set); `plan.ruleCatalogueHash` equals that rule set's frozen catalogue hash; the shown verdict is one the rule set can give; `results.ruleSet == plan.ruleSet`; under a rule set without seed verification there is no `plan.seedVerification`, `results.seedCheck` or `collection.seedReadBack`; under a rule set without listing caps (before `rs-1.4.0`) no `plan.limitations` entry has `beyondListingPosition` or `accessDate`; and no entry has a negative `beyondListingPosition`, or a listing cap with a rule other than `COMP-001` or a field; under a rule set without dual-path reconciliation (before `rs-1.5.0`) there is no `plan.pathB`, `manifest.pathB`, `collection.json` → `pathB`, `results.paths`, `results.crossPath` or finding `path`; under `rs-1.5.0` these are all present or all absent (findings: a `path` on every non-XPATH finding exactly when the run is dual-path), path B is a comparable path (`provider.CheckPathPair`), a dual-path plan has no listing cap, path B's collection has no seed read-back, stability re-read or nested `pathB`, and every `path` is `A` or `B` (none on an XPATH finding); under a rule set without `DeletedNotObservable` (before `rs-1.6.0`) neither `results.seedCheck` nor `results.stabilityCheck` has `notObservable`; under a rule set without `RunRecord` (before `rs-1.7.0`) there is no `plan.limitationsRegistry`, `manifest.versions.limitationsRegistry`, `manifest.seedSettle`, `manifest.countsByContainer`, `manifest.pathB.countsByContainer` or `manifest.drift`, and no recipe (`plan.recipe`, `plan.pathB`, `manifest.recipe`) has `endpoint`, `idType`, `query`, `dateRange` or `settleMillis`. (Request-row `pageTokenHash` / `apiVersion` and a limitation's `apiPath` / `firstObserved` are collector telemetry and registry metadata, not run-record claims: allowed under any rule set.) Under a rule set without plan-before-seed (before `rs-1.8.0`) there are no `preregistration.*` files, no `plan.seedRecord`, no `manifest.planVersion` and no `manifest.drift.planChanged`. |
| V11 | Ground truth integrity | File parses as JSON (else FAIL); `SHA-256(ground-truth.json) == manifest.groundTruthSha256`, `ItemsRoot == manifest.groundTruthRoot`, number of items `== plan.groundTruthItems`, file is canonical. |
| V12 | Collection integrity | File parses as JSON (else FAIL); `SHA-256(collection.json) == evidence.collectionSha256`, `ItemsRoot == evidence.collectionRoot`, number of items `== evidence.collectionItems`, file is canonical; in a dual-path run `collection.json` → `pathB` and `manifest.pathB` are both present, `ItemsRoot(pathB.items) == manifest.pathB.collectionRoot`, the number of its items `== manifest.pathB.collectionItems`, of its request rows `== manifest.pathB.requests`, and `pathB.recipe` deep-equals `manifest.pathB.recipe`. |
| V13 | Raw captures integrity | Every capture file is named by 64 lowercase hex characters under its two-character shard and hashes to its name; every referenced digest is present; no files outside the §2 layout; `CapturesRoot == evidence.capturesRoot`; file count `== evidence.captureCount`. |
| V14 | Results recomputed independently | Under the pack's rule set (V10; unknown rule set ⇒ FAIL, not recomputed), `reconcile.ReconcileUnder(ruleSet, groundTruth, collection, {plan.limitations, plan.baselineSchema vs. fingerprint of shipped captures, seedVerification: plan.seedVerification != "", seedSettle: plan.seedSettle, stabilityReRead: plan.stabilityReRead != ""})` gives a result whose `ResultHash == manifest.resultHash`; also `ResultHash(manifest.results) == manifest.resultHash` and the recomputed verdict equals `manifest.results.verdict`. The seed check from `collection.seedReadBack` is part of the recomputation from `rs-1.1.0`; the settle window and the stability check from `collection.stabilityReadBack` from `rs-1.2.0`; the findings' evidence links (`category`, `requests`, the first request showing a new schema path) from `rs-1.3.0`; the classification of COMP-001 findings beyond a documented listing cap (`plan.limitations[].beyondListingPosition`) as `expected`, and the access date in limitation annotations, from `rs-1.4.0`; from `rs-1.5.0`, when `collection.json` has `pathB`, path B reconciled separately against the same ground truth (without the baseline schema), the two paths compared (XPATH-001, XPATH-002), `results.paths`, `results.crossPath` and the combined verdict (§6.1). Under an earlier rule set these inputs are ignored (and their presence fails V10). |
| V15 | Readable copies match | `plan.json` and `manifest.json` are byte-identical to the signed payloads. |
| V16 | Configuration fingerprint | Recomputing `configurationFingerprint` from the manifest fields gives exactly the recorded value. When `configuration.build` is present it is well formed (`BuildRecord.Problems`: Go version and paths set, settings only from `BuildSettingKeys` and sorted by key, dependencies sorted by path, unique, each with a version, `executableSha256` 64 lowercase hex or empty with `executableNote`). When `configuration.tsaIdentity` is present its `name` equals the manifest's `tsa` and the rest equals what `TSAIdentityFromToken` reads from `plan.tsr`; if `manifest.tsr` was signed by a different certificate the check passes **with a warning** naming it (the TSA renewed its certificate between the two stamps). Packs without these records are checked exactly as before. |
| V17 | Signing key valid at signing time | With a key history (supplied via `VerifyOptions.KeyHistory`, else `keys/history.jsonl`): the history chains to a supplied root key and the plan and manifest signers are valid at their V05/V06 times (ADR-0007). No history: warning. |
| V18 | Finding evidence links resolve | Rule set `rs-1.3.0` and later (earlier packs: passes as "not applicable"; V10 rejects links in them). For every finding in `manifest.results.findings`: `category` equals the verifier's catalogue category of `rule`; every `requests` entry is the `seq` of a row in `collection.json` → `telemetry.requests` (for a finding with `path` `B`: `collection.json` → `pathB` → `telemetry.requests`), and that row's `captureRef` (if any) is a capture in the pack; `rawRef` (if any) is a capture in the pack (PRD FR-ENG-06, NFR-AUD-01). V14 already binds the links to the recomputation; V18 states, finding by finding, that each link resolves inside the pack. |
| V19 | Scope manifest and SCOPE_EXCESS warnings | No `configuration.scopes`: passes as "not recorded". Otherwise the manifest is well formed (`ScopeManifest.Validate`), `granted` is in canonical order (known roles, each once, scopes sorted and unique) and `warnings` equals `provider.CheckScopes(manifest, granted)`. A consistent record with a `SCOPE_EXCESS` passes **with a warning** naming the role and the extra scopes (PRD FR-SEED-04: "the pack shows it"); it does not affect the verdict. The record itself is bound by the manifest signature (V03, V15) and the `scopes` fingerprint component (V16). |
| V20 | Acceptance criteria assessed | Neither `plan.assertionCriteria` nor `manifest.criteriaAssessment` present: passes as "not applicable" (packs sealed before criteria existed). Exactly one present: FAIL. Both: the criteria are well formed for the pack's rule set (known `version`, the purpose-built note, unique non-empty IDs, rules in the catalogue, `maxFindings` ≥ 0, `purposeBuilt` ⇔ `maxFindings` = 0, `population` with `unit`), and the canonical JSON of `AssessCriteria` over the criteria and the V14-recomputed results equals that of `manifest.criteriaAssessment` (§6.2; PRD FR-EVD-03). Not run when V14 could not recompute. |
| V21 | Archive timestamp chain (long-term renewal) | Only for a pack with `archive-timestamps/` (§15; ADR-0022); absent otherwise. Every renewal checks: numbering and pairing, canonical statement with the known schema and `hashAlgorithm` `SHA-256`, `packDigest`/`packFiles` recomputed, `coveredTokens` exactly the earlier tokens, a valid RFC 3161 token over SHA-256(statement) chained to the TSA roots at its time, a time not before the tokens it covers, and every timestamp it preserves still valid at its time. Warns when the roots are not independently supplied, and (with a verification time) when the newest renewal's TSA certificate has expired. |
| V22 | Run record | Rule set `rs-1.7.0` and later (earlier packs: passes as "run record not applicable", but still checks every request row's `pageTokenHash` form). `plan.limitationsRegistry`, when present, is `{lr-x.y.z, sha256:<64 hex>}` and `manifest.versions.limitationsRegistry` is its version (else both absent); every `plan.limitations[].firstObserved` is `YYYY-MM-DD` or `not-observed`; `manifest.seedSettle` deep-equals `collection.json` → `seedReadBack.settle`, whose window is `plan.seedSettle`; a recipe's `settleMillis`, when set, is `plan.seedSettle.windowMillis`; `manifest.countsByContainer` (and `pathB.countsByContainer`) equal `evidence.ContainerCounts` recomputed from `ground-truth.json` and `collection.json`; every request row's `pageTokenHash` is 64 lowercase hex characters (a hash, never a token); `manifest.drift`, when present: `stream` is the run's stream, the policy is usable, `previousRun` is a run ID other than this run's (and `ledgerEntries` ≥ 1 with one), `transitions` is present, in strict signature order, with known statuses and `from` ≠ `to`; none when the verdict is `INCONCLUSIVE` or `SEED_INCOMPLETE`; a transition to `suspected` or `confirmed` names a drift signature of this run's results (`evidence.DriftSignatures`: findings not classed `expected` or `transport`) with its rule, one to `resolved` a signature the run does not show; with no `previousRun` every `from` is `""`; `planChanged`, when present, has `from` ≠ `to`, `to` equal to `manifest.planVersion.version` (or `""`), a `previousRun` and a conclusive verdict. Whether the transitions follow from the ledger's history needs the ledger: P13. PRD FR-EVD-01 #7, #8, #10, #17; FR-REC-01, FR-REC-03; FR-ENG-05. |
| V23 | Plan precedes seed | Only under rule sets with plan-before-seed (`rs-1.8.0` and later; ADR-0026); absent otherwise. `preregistration.json`, `.dsse.json` and `.tsr` are present; the envelope (type `…pre-registration…`) is signed by the key that signed the plan and its payload is canonical and equals `preregistration.json`; `preregistration.tsr` verifies (§7) against its signature; the schema is known; `planVersion` is valid, its `definitionSha256`, `subjectSha256` and `stream` are recomputed from `definition`; `plan.seedRecord` names this pre-registration (payload SHA-256, ID, plan version) and its `logEntries` equals the ground truth's seed log length; the plan's method and judgement fields equal the pre-registered ones (§5.2); the seeded ground truth matches the subject (fixture hashes, `catalogueSha256`, `expectedItems`, `expectedGroundTruthSha256`); `manifest.planVersion` equals the pre-registered version; and the **order**: pre-registration token time ≤ `seedRecord.firstRequestAt` ≤ `seedRecord.endedAt`, and pre-registration token time ≤ `plan.tsr` time. A failed order check says `PLAN AFTER SEED`. `firstRequestAt` is the publisher's clock (see METHODOLOGY). |

Re-implementers SHOULD follow the order above. The step-by-step guide is
`docs/methodology/VERIFYING_EVIDENCE.md`.

**Verifier gaps found while writing this spec — all fixed on 2026-12-15** (commit "fix(evidence):
close three verifier gaps", regression tests in `internal/evidence/evidence_test.go`):

1. The displayed `manifest.results` is now bound to `resultHash`, and the verdicts must agree (V14).
   Before the fix, a key holder could make a FAIL pack display PASS.
2. `plan.groundTruthSha256` is now compared (V09), so the catalogue and seed log cannot be relaxed
   after the plan.
3. Capture file names must be 64 lowercase hex characters (V13).
4. Unparseable `ground-truth.json` / `collection.json` now fail V11 / V12 explicitly.
5. _(2026-12-16, with item proofs.)_ V11 / V12 also compare the number of items with the signed
   counts `plan.groundTruthItems` / `evidence.collectionItems`, which item proofs use as tree sizes
   (§14). Before, a wrong count was not detected. Honest packs always had the right counts, so no
   existing pack is affected.

Still by design: V07 allows equal timestamps; with one-second TSA resolution, plan and manifest often share a time.

---

## 10. Versioning and compatibility

| Item | Current value | Changes when |
|---|---|---|
| Plan schema | `https://evidencemesh.io/schemas/test-plan/v1` | Any field added, removed or re-typed in `evidence.Plan`. |
| Manifest schema | `https://evidencemesh.io/schemas/run-manifest/v1` | Any field added, removed or re-typed in `evidence.Manifest` or the types it embeds. |
| DSSE payload types | `…; version=1` | Bumped together with the schema identifier of the same document. |
| Item proof | `https://evidencemesh.io/schemas/item-proof/v1` (§14) | Any field added, removed or re-typed in `evidence.ItemProof`, a new tree, or a change to the leaf or audit-path rules. The proof is unsigned; it carries signed files and is verified against them. |
| Pre-registration schema | `https://evidencemesh.io/schemas/pre-registration/v1` (§5.2, ADR-0026) | Any field added, removed or re-typed in `evidence.PreRegistration`, its definition or `PlanVersion`, or a change to the expected-ground-truth commitment. |
| Rule set | `rs-1.8.0` for new pre-registered packs, `rs-1.7.0` for packs built without a pre-registration (+ `ruleCatalogueHash`); released: `rs-1.0.0`, `rs-1.1.0`, `rs-1.2.0`, `rs-1.3.0`, `rs-1.4.0`, `rs-1.5.0`, `rs-1.6.0`, `rs-1.7.0`, `rs-1.8.0` | Any change in rule behaviour, verdict policy, catalogue text or result content. `rs-1.1.0` added the `SEED_INCOMPLETE` verdict; `rs-1.2.0` added its settle-window and stability re-read conditions; `rs-1.3.0` added the findings' evidence links; `rs-1.4.0` added documented listing caps (`plan.limitations[].beyondListingPosition`); `rs-1.5.0` added dual official-path reconciliation (`plan.pathB`) and the rules XPATH-001 and XPATH-002; `rs-1.6.0` added `notObservable` for deleted items a provider does not show; `rs-1.7.0` added the run record (registry version, recipe declarations, settle record, counts per container, drift transitions; §5, §6, V22, P13) without changing findings, verdicts or `resultHash`; `rs-1.8.0` is `rs-1.7.0` plus the plan pre-registered before seeding (§5.2, §5.3, V23) and the plan change in the drift record (`manifest.drift.planChanged`). The catalogue (and its hash) is unchanged from `rs-1.0.0` to `rs-1.4.0`; `rs-1.5.0` has its own, which `rs-1.6.0`, `rs-1.7.0` and `rs-1.8.0` keep. |
| Archive timestamp statement | `https://evidencemesh.io/schemas/archive-timestamp/v1` (§15), `hashAlgorithm` `SHA-256` | Any field added, removed or re-typed in `evidence.ArchiveTimestamp`, or a change to the pack digest or covered-token rules. A new `hashAlgorithm` value (algorithm migration, ADR-0022) needs a verifier release that knows it. |
| Acceptance criteria | `ac-1.1.0` for new plans (`evidence.CriteriaVersion`, §5.1, §6.2); released: `ac-1.0.0`, `ac-1.1.0` | Any change to how criteria are derived or assessed. Independent of the rule set: adding criteria changed no rule set, result or verdict. `ac-1.1.0` adds the cross-path criteria of dual-path plans (§5.1 step 3). |
| Requirement profile | `https://evidencemesh.io/schemas/requirement-profile/v1` (§5.1) | Any field added, removed or re-typed in `evidence.RequirementProfile`. |
| Fixture language | `apiVersion: evidencemesh.io/v1` | Breaking change to the fixture format. |
| Recipe document | `apiVersion: evidencemesh.io/v1`, `kind: Recipe`; JSON Schema `https://evidencemesh.io/schemas/recipe/v1` (`internal/recipe/recipe-v1.schema.json`, `docs/architecture/RECIPES.md`) | Breaking change to the recipe document format. The plan records the parsed recipe, not the document. |
| Known-limitations registry | `lr-1.2.0` (`limits.Version`, hash `limits.Hash`; `docs/methodology/LIMITATIONS.md`) | Any entry added, removed or changed. `lr-1.2.0` adds `apiPath`, `accessDate` and `firstObserved` to every entry (PRD FR-ENG-05). Recorded in the plan from `rs-1.7.0` (`plan.limitationsRegistry`). |
| Marker format | `EM1-<sourceHash[0:8]>-<key>` | Change of marker layout. |
| Normalisers | named and versioned (`text/v1`, `html-text/v1`) | A new version gets a new name; old names never change meaning. |

Rules:

1. A published pack is **immutable**. Nothing in it is ever rewritten; corrections are new runs.
   The one exception is additive: a renewal (§15) adds the next `archive-timestamps/NNNN.json` and
   `.tsr`, and nothing in that directory is rewritten either. The plan, manifest and period index
   schemas are unchanged by renewals; a verifier that predates §15 fails a renewed pack at V13 (or
   P09) instead of accepting it.
2. Adding, removing or renaming a JSON field in a signed document is a **breaking change** for
   byte-level verification, because canonical bytes change. It requires a new schema identifier
   and payload-type version.
   _Pre-release note:_ no pack has been published yet, so optional fields have been added within
   v1 without a new identifier (`configurationFingerprint`; `plan.seedVerification`,
   `results.seedCheck` and `collection.seedReadBack` for seed verification; `plan.seedSettle`,
   `plan.stabilityReRead`, `results.stabilityCheck`, `collection.stabilityReadBack`,
   `seedReadBack.settle` and the per-read `round`, `readAt`, `earlierCaptureRefs` for the settle
   window and the stability re-read; `results.findings[].category` and `.requests` for finding
   traceability; `plan.limitations[].accessDate` and `.beyondListingPosition` for documented
   listing caps; `configuration.scopes` and the optional `scopes` fingerprint component for the
   scope manifest; `configuration.build`, `configuration.tsaIdentity` and the optional `build`,
   `dependencies` and `tsa` fingerprint components for the build digest, dependency modules and
   TSA identity; `plan.pathB`, `manifest.pathB`, `collection.pathB`, `results.paths`,
   `results.crossPath`, `results.findings[].path` and the optional `pathB` fingerprint component
   for dual-path runs, rule set `rs-1.5.0`; `results.seedCheck.notObservable` and
   `results.stabilityCheck.notObservable` for deleted items a provider does not show, rule set
   `rs-1.6.0`; `plan.assertionCriteria` and `manifest.criteriaAssessment` for per-assertion
   acceptance criteria, checked by V20 and not tied to a rule set; the run record of rule set
   `rs-1.7.0`: `plan.limitationsRegistry`, the recipe's `endpoint`, `idType`, `query`,
   `dateRange` and `settleMillis`, `manifest.versions.limitationsRegistry`, `manifest.seedSettle`,
   `manifest.countsByContainer`, `manifest.pathB.countsByContainer`, `manifest.drift` and the
   optional `limitationsRegistry` fingerprint component, checked by V22; `preregistration.*`,
   `plan.seedRecord`, `manifest.planVersion` and `manifest.drift.planChanged` for the plan
   pre-registered before seeding, rule set `rs-1.8.0`; and, with no rule set,
   request rows' `pageTokenHash` and `apiVersion` and limitations' `apiPath` and `firstObserved`). A verifier that does not know these semantics is stopped by
   V10 (it does not have rule set `rs-1.1.0`, `rs-1.2.0`, `rs-1.3.0`, `rs-1.4.0`, `rs-1.5.0`, `rs-1.6.0`, `rs-1.7.0` or `rs-1.8.0`), not by the schema identifier.
   `configuration.scopes` is not tied to a rule set, because it changes no result: a verifier
   that predates it does not hash the `scopes` component and so fails V16 on a pack that records
   scopes; it never accepts the pack silently. The same holds for `configuration.build` and
   `configuration.tsaIdentity` (components `build`, `dependencies`, `tsa`): no rule set, no change
   to results or verdicts, and an older verifier fails V16 on a pack that records them. The drift ledger
   (`ledger.jsonl`, §12.3) likewise gained optional `observation.tenantInstability`,
   `observation.stabilityVerified` and `events[].stabilityVerified` within its v1 format; entries
   without them hash and replay exactly as before; the same holds for `observation.plan`,
   `events[].planChanged` and the tracker's `lastPlan` (ADR-0026). The first published pack freezes v1; from then on rule 2 applies strictly.
3. A verifier MUST select its parsing rules by `schema` and `payloadType`, and MUST reject a type it
   does not know rather than guessing.
4. **Rule-set compatibility.** To keep packs verifiable for decades (NFR-LTV-01), a verifier
   keeps every released rule set and recomputes a pack's results (V14) under the rule set the pack
   names (`plan.ruleSet`, checked against `plan.ruleCatalogueHash` by V10), never under a newer
   one. The released rule sets are an append-only registry, `released` in
   `internal/reconcile/rulesets.go`: per rule set its ID, frozen catalogue and catalogue hash, the
   verdicts it can give, and switches for behaviour that differs between rule sets (today
   `SeedCheck` from `rs-1.1.0`, `SettleWindow` and `StabilityReRead` from `rs-1.2.0`, `FindingTrace` from `rs-1.3.0`, `ListingCaps` from `rs-1.4.0`, `DualPath` from `rs-1.5.0`, `DeletedNotObservable` from `rs-1.6.0`, `RunRecord` from `rs-1.7.0`, `PlanBeforeSeed` from `rs-1.8.0`). `emverify --rule-sets` lists them. A pack naming a rule set
   the verifier does not have fails V10 with the reason ("newer than this verifier": use a
   verifier release that lists it; or "not a released rule set") and V14 fails without a
   recomputation; such a pack never verifies. A pack whose contents contradict its rule set (for
   example `SEED_INCOMPLETE`, a seed check or a seed read-back in an `rs-1.0.0` pack) fails V10.
   Released rule sets and the behaviour they freeze:

   | Rule set | Catalogue | Verdicts | Behaviour |
   |---|---|---|---|
   | `rs-1.0.0` | 20 rules, `36431f61…f226d` | PASS, WARN, FAIL, INCONCLUSIVE | Verdict from findings only; no seed verification. |
   | `rs-1.1.0` | same as `rs-1.0.0` | + SEED_INCOMPLETE | Seed verification (`results.seedCheck`), without a settle window; an incomplete check makes the verdict `SEED_INCOMPLETE`, which takes precedence. |
   | `rs-1.2.0` | same as `rs-1.0.0` | as `rs-1.1.0` | Settle window of the seed read-back (`plan.seedSettle`) and stability re-read (`results.stabilityCheck`); an incomplete stability check also makes the verdict `SEED_INCOMPLETE`. |
   | `rs-1.3.0` | same as `rs-1.0.0` | as `rs-1.1.0` | `rs-1.2.0` plus finding evidence links (`results.findings[].category`, `.requests`, and a `rawRef` for COMP-003, ORDER-001 and a new STRUCT-001 path), checked by V18. No verdict changes. |
   | `rs-1.4.0` | same as `rs-1.0.0` | as `rs-1.1.0` | `rs-1.3.0` plus documented listing caps (PRD FR-ENG-04): a plan limitation with `beyondListingPosition` (§5, `Limitation`) classes the COMP-001 finding of an item beyond the cap as `expected` (no FAIL; listed, never dropped), never one before it; page-boundary analysis (COMP-005) leaves covered items out; limitation annotations cite `accessDate`. |
   | `rs-1.5.0` | 22 rules (adds XPATH-001, XPATH-002), `72b00a14…5f7a1` | as `rs-1.1.0` | `rs-1.4.0` plus dual official-path reconciliation (PRD F-REC-04, FR-REC-05; ADR-0017): with `plan.pathB`, path A and path B are each reconciled against the same ground truth (findings tagged `path`), then compared with each other (XPATH-001 presence, XPATH-002 values; `results.paths`, `results.crossPath`); the verdict is the worst of the two path verdicts and the cross-path verdict. A single-path run is computed exactly as under `rs-1.4.0`. |
   | `rs-1.6.0` | same as `rs-1.5.0` | as `rs-1.1.0` | `rs-1.5.0` plus seed verification of providers that do not show deleted items: a seeded item that is deleted and of a kind whose catalogue declares deleted items not visible (`deletedVisible: false`) is not required by the seed check or the stability check and is listed in `notObservable` instead of `missing`. Every other item is checked exactly as under `rs-1.5.0`. |
   | `rs-1.7.0` | same as `rs-1.5.0` | as `rs-1.1.0` | `rs-1.6.0` plus the run record (PRD FR-EVD-01 #7, #8, #10, #17; FR-REC-01; FR-ENG-05): the registry the plan's limitations come from (`plan.limitationsRegistry`, `versions.limitationsRegistry`), the recipe's declared endpoint, ID type, query, date range and settle window, the seed settle record and counts per container in the manifest, and the run's drift transitions (`manifest.drift`), checked by V22 (and against the ledger by P13). No result or verdict changes: findings, verdicts and `resultHash` are those of `rs-1.6.0`. |
   | `rs-1.8.0` | same as `rs-1.5.0` | as `rs-1.1.0` | `rs-1.7.0` plus the plan pre-registered before seeding (PRD FR-EVD-02; ADR-0026): the pack carries `preregistration.*` (§5.2), `plan.seedRecord` and `manifest.planVersion`, checked by V23, and the run record of `rs-1.7.0` (V22), whose drift record also names a plan change (`manifest.drift.planChanged`, V22, P13). Results and verdicts are computed exactly as under `rs-1.6.0`. |

   The behaviour of `rs-1.0.0` is that of the engine at commit `3f2f8cf`, the last whose builds
   sealed `rs-1.0.0` packs. Earlier development builds also labelled their packs `rs-1.0.0`
   while some rules were still being corrected (for example the page-size and listing-order
   fixes); no pack was published from them, and a pack from such a build may not recompute
   identically. Committed test packs sealed by the `rs-1.0.0`, `rs-1.1.0`, `rs-1.2.0`, `rs-1.3.0`, `rs-1.4.0`, `rs-1.5.0`, `rs-1.6.0` and `rs-1.8.0` builds
   (`internal/evidence/testdata/rulesets/`) must keep verifying. Likewise `rs-1.1.0` is the
   behaviour at commit `c581c4f` and `rs-1.2.0` that at commit `3e66a31`; `rs-1.3.0` is introduced by
   commit `bff3872` and `rs-1.4.0` by commit `02db85c`, which also adds its test packs; `rs-1.5.0` is
   introduced by commit `65fc9c0`, and its test packs (sealed by a `make build` binary of commit
   `510c03c`) are added by commit `6a98370`; `rs-1.6.0` is introduced by commit `36d58ce`, and its
   test pack (sealed by a `make build` binary of that commit; a simulator run, so it shows no
   `notObservable`, which the simulator's catalogue never produces) is added by commit `906fcd1`.
   `rs-1.7.0` is introduced by commit `ce3bf91`, and its test packs (sealed by a `make build`
   binary of commit `67feb13`; the standard run and `drift-record/`) are added by commit `c57ed88`.
   `rs-1.8.0` is introduced by commit `939eaf7` (then `rs-1.6.0` plus `PlanBeforeSeed`) and
   becomes `rs-1.7.0` plus `PlanBeforeSeed` in merge commit `@@MERGE@@`; its test packs (sealed by a
   `make build` binary of that merge commit) are added by commit `@@PACKS@@`.
   A pack contradicting
   its rule set fails V10: for example a settle window, settle rounds or a stability re-read in
   an `rs-1.1.0` pack, a finding `category` or `requests` in an `rs-1.2.0` pack, a plan
   limitation with `beyondListingPosition` or `accessDate` in an `rs-1.3.0` pack, a
   `plan.pathB`, `results.paths` or finding `path` in an `rs-1.4.0` pack, or a
   `results.seedCheck.notObservable` or `results.stabilityCheck.notObservable` in an `rs-1.5.0`
   pack, a `manifest.countsByContainer`, `manifest.drift` or recipe `endpoint` in an `rs-1.6.0`
   pack, or `preregistration.json`, `plan.seedRecord` or `manifest.planVersion` in an `rs-1.7.0`
   pack.

   **Adding a rule set** (for example `rs-1.2.0`). Every step is local to the files named:
   1. In `internal/reconcile/rules.go`, if the catalogue text changes: copy the current `rules`
      into a new frozen variable (for example `rulesRS1`) and point the older registry entries at
      it, then edit `rules`. Never edit a catalogue an entry already uses.
   2. In `internal/reconcile/rulesets.go`, add a `bool` field to `RuleSet` for the new behaviour
      (for example `SettleWindow`), gate the new code in the engine on it (`e.rs.SettleWindow`),
      and leave it off in every older entry, so packs sealed under them recompute as before. A
      rule that only the new catalogue has never fires under an older rule set.
   3. Append the entry: new ID, the catalogue's frozen hash (`go test ./internal/reconcile` prints
      it on mismatch), the verdicts it can give, the switches, and a one-sentence summary.
      If the plan, results or collection gain a field that only the new rule set may carry, add
      the matching contradiction check to `ruleSetProblems` (`internal/evidence/verify.go`).
   4. Bump `RuleSetVersion` (it must equal the last entry; a test enforces it) and regenerate
      `docs/architecture/RULES.md` (`emctl rules --write`).
   5. Commit a test pack sealed by the new build under
      `internal/evidence/testdata/rulesets/<id>/`: `pack/` (the run pack), `root-key.pub.pem` and
      `tsa-root.pem` from `emctl demo --fixtures <dir holding only sim-files-core.yaml>
      --drift seed-item-lost --out <dir>` (public files only, never `signing-key.pem`). A test
      requires one for every released rule set; add its expected verdict to `committedVerdicts`
      in `internal/evidence/ruleset_test.go`. When the new behaviour does not show in that run,
      add a second pack that exercises it under `<id>/<name>/` with the same three entries
      (`rs-1.4.0/listing-cap/`: `emctl demo --fixtures <dir holding only
      fixtures/probes/sim/sim-chat-listing-cap.yaml> --drift silent-listing-cap`, PASS with one
      COMP-001 finding classed `expected` under the cap `sim-chat-listing-cap`;
      `rs-1.5.0/dual-path/`: `emctl demo --fixtures <dir holding only
      fixtures/sim/sim-files-core.yaml> --path-b export --drift export-drops-item`, FAIL with path
      A PASS, path B FAIL and one XPATH-001 for each item the export path drops;
      `rs-1.7.0/drift-record/`: the second of two `emctl demo --fixtures <dir holding only
      fixtures/sim/sim-files-core.yaml> --drift deleted-hidden --store <store>` runs, FAIL with a
      `manifest.drift` that moves its finding from `suspected` to `confirmed` after the first run;
      `rs-1.8.0/pack/`: as `rs-1.6.0/`, with the run record and the
      pre-registration (V22, V23); `rs-1.8.0/plan-change/`: the second of two `emctl demo --fixtures <dir holding only
      fixtures/sim/sim-files-core.yaml> --store <store>` runs, the second with
      `--requirement-profile <profile naming AC-COMP-001>`, PASS with plan `1.1.0` superseding the
      first plan's definition).
   6. Update this table, the V10 table in `docs/methodology/VERIFYING_EVIDENCE.md`, the
      methodology version note and `CHANGELOG.md`.
5. Unknown fields: the Go verifier ignores unknown JSON fields when decoding (`encoding/json`), but
   signatures and hashes are computed over exact bytes, so an unknown field cannot be added to a
   signed payload without breaking V02/V03/V08.
6. Algorithms are fixed for v1: SHA-256, Ed25519 (pure), RFC 8785 profile, RFC 6962 tree, RFC 3161
   with SHA-256 imprint. Re-timestamping is built (§15, ADR-0022): a renewal preserves a pack
   across a TSA certificate's expiry or a TSA algorithm's weakening. Migration away from SHA-256
   is planned as a new `hashAlgorithm` for renewals (ADR-0022 decision 6), not built.

---

## 11. Differences from the PRD and ADR-0004 (not yet built)

| Requirement | Status in code |
|---|---|
| FR-EVD-02: plan produced **before seeding**; plan token time < run start; a changed plan is a new plan version | Built under `rs-1.8.0` (ADR-0026, §5.2, §5.3, V23): the pre-registration is signed and time-stamped before the first seed request, `plan.json` is the seed record, and V23 checks the order and the binding. Plan versions (semver + `supersedes`) are chained per stream in the drift ledger. **Limits:** the first seed request time is the publisher's clock (corroboration by provider audit logs is OPEN_QUESTIONS 39); the legacy seed-then-plan flow (`campaign.Run`, used by `emctl probe` and the defect library) seals `rs-1.7.0` packs, with the run record but without V23. |
| FR-EVD-01 #10 known-limitations **registry version** | Built (`rs-1.7.0`): `plan.limitationsRegistry` `{version, hash}` and `versions.limitationsRegistry`, V22. Limitations are still embedded in the plan (the plan is self-contained); listing-cap limitations are generated from the registry's cap entries (`limits.CapLimitations`) and carry the cap's ID as their own. Every registry entry has an API path, access date and first-observed date (`lr-1.2.0`, FR-ENG-05); `firstObserved` is `not-observed` for every entry until a live tenant shows the behaviour. |
| FR-EVD-01 #16 retention/hold settings at **seed and collection** time | **Pending.** One operator-supplied `tenantSettings` map, recorded once. Observing retention and hold settings at seed and collection time needs each provider's retention/hold APIs against a live, authorised test tenant; none is connected, and the simulator has no retention model. A field that could only ever say "not observed" adds no evidence, and fixing its shape before the APIs are observed would force a format change later, so no field is added. |
| FR-EVD-05/07 multi-run Validation Evidence Pack | Built: period pack (§12), `internal/bundle`, `emctl bundle`, `emverify` P01–P09, cross-pack continuity P10 (`--previous`). Daily published ledger heads planned. |
| FR-EVD-01 #7 settle window; #8 counts per container; #17 drift-state transitions | Built (`rs-1.7.0`): `manifest.seedSettle`, `manifest.countsByContainer`, `manifest.drift` (V22; drift transitions against the ledger: P13). The drift transitions are previewed before sealing: a run of the same stream recorded in between makes P13 warn and the ledger's transitions apply. |
| FR-EVD-01 #18 personnel/roles | **Pending a founder decision** (who is named, and whether names or role labels belong in a pack handed to third parties). Not in the manifest. |
| FR-REC-01 recipe parameters: query, date range | The recipe format declares `query` and `dateRange` (§5, `Recipe`; `docs/architecture/RECIPES.md`), but no collection method of this build supports either: the ground truth would first have to be restricted to their semantics, so validation refuses them. |
| FR-SEED-02 seed verification after a **settle window** via an independent read path | Built for the simulated provider and, against contract fakes, for the M365 mail, Gmail and Slack connectors: read-back by provider ID before collection with the pre-registered settle window (`plan.seedSettle`, `seedReadBack.settle`, `results.seedCheck`, `SEED_INCOMPLETE`). The real connectors' windows (30 s) are an EvidenceMesh choice, labelled as such in `plan.seedSettle.source`: none of the three providers documents a read-after-write delay (UNVERIFIED until run against live tenants). Deleted items a provider does not show are listed as `notObservable` (`rs-1.6.0`). |
| FR-SEED-05 stability re-read before a drift is confirmed | Built for the simulated provider (`plan.stabilityReRead`, `collection.stabilityReadBack`, `results.stabilityCheck`, ledger `tenantInstability` / `stabilityVerified`). Only COMP-001 triggers a re-read; providers without seed verification have none. |
| FR-EVD-04 fingerprint with its own hash, build digests, scopes, SKU, region, TSA identity | Partial: `configurationFingerprint` (component hashes + overall hash, V16), `configuration`, `versions`, `tsa`; declared and granted scopes (`configuration.scopes`, component `scopes`, FR-SEED-04, V19); build digest and dependency modules (`configuration.build`, components `build` and `dependencies`) and TSA identity (`configuration.tsaIdentity`, component `tsa`), checked by V16. **Not built: tenant licence SKUs and tenant region**, which can only be read from live tenants (none exist yet); `tenantSettings` is operator-supplied text. No run-environment container image digest either (runs do not execute in an image yet). M365 granted permissions are not observed (the token response carries none; see `docs/providers/m365-mail.md` §3). |
| FR-EVD-08 / ADR-0004: key ID checked against a **shipped key history** | Built: `keys/history.jsonl` (ADR-0007), check V17 (and P02 for period packs); `emverify --key-history` for an independently obtained copy. |
| FR-EVD-13 per-item inclusion proofs (`emverify --item`) | Built (§14): proofs are exported **on request** with `emctl proof` for any item of any v1 pack and checked with `emverify --proof FILE [--item KEY]`. Packs do not ship pre-computed proofs: a proof is computed from the pack on request (about 19 KB for one message of the 209-item demo mail run, most of it the signed plan and manifest), so the "evidence types selected by the user" become a per-request choice of item and tree. |
| FR-EVD-03 explicit acceptance criteria per assertion | Built (§5.1, §6.2, V20): criteria derived from the fixture and the rule catalogue (thresholds 0 = 100%, with the purpose-built note) and optionally a customer requirement profile, pre-registered in the signed plan, assessed met / not met in the manifest. Under `rs-1.8.0` the criteria rules (version, requirement profile, verdict policy) are fixed before seeding in the pre-registration and the derived criteria after seeding in the seed record (see FR-EVD-02 above); under older rule sets they are fixed after seeding like the rest of the plan; timestamp precision (the PRD example "at ≥ s precision") is part of each timestamp field's criterion ("without loss of timestamp precision", rule TIME-002), not a separate minimum precision. |
| F-REC-04 / FR-REC-05 dual official-path recipes (e.g. Graph vs Purview export; Slack Web API vs workspace export; Drive API vs Vault) | Built in the pack format, engine and verifier (`plan.pathB`, rule set `rs-1.5.0`, ADR-0017) for paths this repository can drive: the simulator's `list` and `export`, and Gmail's `list` (`format=full`) and `list-raw` (`format=raw`) against the contract fake (live agreement UNVERIFIED). **Not built:** Purview eDiscovery export, Google Vault export and Slack workspace export paths, which need E5 / Vault licences or a workspace export grant on real tenants (GAP_AUDIT §5); per-path listing caps (a dual-path plan carries none). |
| FR-EVD-06 clause tags on **each pack field** | Partial. The period report shows clause tags per section (margin column; JSON `clauseRefs` / `clauseNone`). Every field of `plan.json` and `manifest.json` is tagged in `report.FieldClauses` through the report section that presents it, or an explicit `none` with the reason (format identifiers), and a reflection lint (`TestFieldClausesCoverEveryField`) fails when a field is added without tags. Nested fields inherit their parent's tags unless tagged themselves. The tags are not yet shown per field in the HTML/PDF or written into the pack: doing so would change the period-report layout and JSON, which are left as they are. |
| F-EVD-13 / NFR-LTV-02 long-term archive and re-timestamping | Built (§15, ADR-0022): `emctl archive renew` adds an RFC 3161 archive timestamp over the pack digest and every earlier token; V21 / P12 check the chain. **Not built:** a second `hashAlgorithm` for migrating away from SHA-256; revocation checking of TSA certificates; redundant parallel chains; export as an RFC 4998 or RFC 6283 evidence record. |
| ADR-0004 `result_hash` | Implemented as `resultHash` (camelCase). |
| `docs/methodology/VERIFYING_EVIDENCE.md` (referenced by `manifest.verification`, `VERIFY.md`, code comments) | Written (V01–V23, period packs P01–P13). |
| Demo recipe `evidenceType` | Since the built-in recipe files (`internal/recipe/builtin/`), `emctl demo` and `emctl schedule` use the fixture set's evidence type (`mail`), equal to `plan.evidenceType`. Older packs, and recipes built in tests, may still carry the fixture set name. |

---

## 12. Period pack (format version 1)

A period pack bundles every run of a reporting period with the drift ledger. Built by
`internal/bundle.Build` (`emctl bundle`), verified by `internal/bundle.Verify` (`emverify`).

### 12.1 Layout

```
<period-pack>/
  bundle.json          signed index (readable copy; must equal the DSSE payload byte for byte)
  bundle.dsse.json     DSSE envelope over the index
  bundle.tsr           RFC 3161 token over SHA-256 of the envelope's first signature bytes
  ledger.jsonl         the complete drift ledger (all streams, all time), not only the period
  runs/<runId>/        one complete run pack (§2) per run in the period; runId = run_ + 32 hex
  keys/<keyid>.pub.pem publisher key(s), as in §2
  keys/history.jsonl   publisher key history, as in §2 (optional)
  tsa/tsa-root.pem     development TSA root, only when a development TSA was used
  archive-timestamps/  renewals of the whole period pack (§15), only once renewed
  VERIFY.md            short human guide
```

Any other file or directory fails P09. A run pack inside `runs/<runId>/` may itself carry
`archive-timestamps/` if it was renewed before bundling; P08 then runs V21 on it.

### 12.2 Index (`bundle.json`)

Payload type `application/vnd.evidencemesh.period-pack+json; version=1`; schema
`https://evidencemesh.io/schemas/period-pack/v1`. Fields:

| Field | Meaning |
|---|---|
| `schema`, `bundleId`, `createdAt` | Format, random ID, publisher clock time (informational; the trusted time is `bundle.tsr`) |
| `periodFrom`, `periodTo` | RFC 3339 UTC; a run is in the period when `periodFrom ≤ at ≤ periodTo` |
| `streams` | Covered streams, sorted. Default: every stream in the ledger with a run at or before `periodTo` |
| `ledger` | `{sha256, entries, headHash}` of `ledger.jsonl` |
| `runs` | `[{runId, stream, at, verdict, manifestSha256, plan?}]` in ledger order; `at` = verified manifest time-stamp; `plan` = the run's plan version (§5.3) when it records one, which P08 compares with the run pack's `manifest.planVersion` |
| `summary` | Per stream: runs, PASS/WARN/FAIL/INCONCLUSIVE counts, first and last run, `gapSlots` (scheduled slots without a run, omitted when 0) |
| `gaps` | `[{stream, recordedAt, from, to, slots, reason, detail}]`: the ledger's gap entries recorded in the period (§12.5), in ledger order; omitted when none |
| `driftEvents` | Drift state transitions recorded by runs in the period |
| `openIssuesAtPeriodEnd` | Drift issues open at `periodTo` (ledger replayed up to `periodTo`) |
| `planChanges` | `[{stream, runId, at, from, to, supersedes?}]`: runs in the period whose plan version differs from that of the stream's previous run (gaps skipped; `""` = no plan version recorded), ledger order; omitted when none (ADR-0026). Drift is not compared across them as if the runs ran the same test. |
| `wording` | Fixed scope statement (validation evidence, not a certification) |

A stream is `provider/evidenceType/fixture/recipe` (`bundle.StreamOf`). Everything except
`bundleId`, `createdAt` and `wording` is recomputed from the ledger by the verifier (P05, P06).

### 12.3 Run store

`emctl demo --store DIR` keeps the inputs a period pack is built from: each run pack in
`DIR/runs/<runId>/` (written under a temporary name and renamed when sealed), the ledger in
`DIR/ledger.jsonl`, and in `DIR/keys/` the signing key and a persisted **development** TSA, so all
runs in the store share one key and one TSA root. `DIR/keys/` holds private keys (`0600`) and is
never copied into a pack. Production replaces the store with Postgres (ADR-0002) and the keys with
KMS (ADR-0006).

### 12.4 Verification

P01–P09 and P13 (and P10 with `--previous`, P11 with `--heads`, P12 for a renewed period pack, §15), specified in `docs/methodology/VERIFYING_EVIDENCE.md` ("Period Validation Evidence
Packs"), together with that section's limits. P13 (since `rs-1.7.0`): for every run pack P08
verified that records `manifest.drift` (§6), the run's ledger entry must have the same stream and
policy, at least `ledgerEntries` entries before it, and `previousRun` must be a run of the stream
recorded before it; when `previousRun` is the stream's run recorded right before the entry, the
transitions must equal the entry's events (signature, rule, from, to) exactly, and `planChanged`
must equal the plan change the ledger replay shows for the entry (`drift.Ledger.ComparisonPlanChanges`;
both absent when there is none). When another run of
the stream was recorded in between, P13 warns (the ledger's transitions apply). Run packs without
a drift record are not checked; with none at all P13 passes as not applicable.

### 12.5 Gap entries (FR-DRF-07, NFR-REL-01)

A scheduled slot of a stream that got no run is recorded in the ledger as a **gap entry**: an
ordinary hash-chained entry whose observation has a `gap` object and no run data (no `runId`,
`verdict`, `manifestSha256`, `signatures`, `rules` or `config`).

| Field | Meaning |
|---|---|
| `from`, `to` | First and last slot of the gap, RFC 3339 UTC (equal for one slot) |
| `slots` | Number of scheduled slots in `[from, to]` |
| `reason` | `missed` (the scheduler was not running), `skipped` (the stream's previous run had not finished), `failed` (the slot's run failed permanently) |
| `detail` | Optional human-readable context, for example the last error of a failed run (at most 300 characters) |

The observation's `at` is the publisher clock time the gap was recorded, in whole seconds, never
before the stream's previous entry. Rules enforced on append and on replay: a gap is well formed,
carries no run data, and shares no slot with an earlier gap of the same stream (gaps may arrive out
of slot order: a run can fail for good after the next slot was skipped). Gaps change no drift
state: the runs before and after a gap still count as consecutive for confirmation.

Gaps are selected for a period pack by `at`, like runs. The index lists them (`gaps`) and counts
their slots per stream (`gapSlots`); P05 recomputes both from the ledger, so a gap cannot be left
out of a pack without verification failing. A gap entry's absence proves nothing by itself: it is
written by the publisher's own scheduler (see VERIFYING_EVIDENCE.md, limits).

### 12.6 Period Validation Evidence Report (readable view)

`emctl report --period DIR` (`internal/report.BuildPeriod`) renders a period pack as HTML and,
with `--pdf`, as PDF. The report is **not** part of the signed pack and adds nothing to it: it is
produced only after P01–P09 and P13 (and P10/P11 when asked, P12 for a renewed period pack) pass, and every value in it comes from the
verified index, the verified run manifests, and each run's `plan.json` and `ground-truth.json`,
which are used only when their SHA-256 equals the `planPayloadSha256` and `groundTruthSha256` of
the verified manifest. Where the report and the signed pack differ, the pack is authoritative.

Sections, in the order of PRD FR-EVD-05. Each is always present; an empty one says so ("None: …").
Each carries its clause tags in the margin (FR-EVD-06; `report.PeriodSections`).

| | Section | Content and source |
|---|---|---|
| A | Scope and applicability | Title, pack ID, period, index time-stamp, report date; covered streams with run counts (index `streams`, `summary`); the completeness statement (P05, P06) and the P10/P11 outcomes |
| B | Customer requirement profile | Placeholder supplied by the customer; never filled in by EvidenceMesh (plans of format version 1 record no profile) |
| C | Test specification | Per stream, "these results apply to" from the runs' plans and fixture counts; "these results do not cover" (shared with the run report) |
| D | Pre-registered test plans | Per stream, runs grouped by plan content (fixture, recipe, rule set and catalogue hash, engine version, acceptance criteria, declared limitation IDs) with the plan time-stamps (V05) |
| E | Methodology reference and version | Methodology version, rule sets named in the manifests |
| F | Fixture summary | Per fixture: hashes, expected items and child objects, objects by kind, stress data (lifecycle states, non-ASCII, right-to-left, combining marks, format characters, characters outside the BMP), from the ground truth of the first run that used it |
| G | Configuration fingerprints | Per stream, distinct `configurationFingerprint.sha256` in order of first use, with versions, run counts and the components changed since the previous one (V16) |
| H | Results | Results by stream (index `summary`), every run with its verdict, findings count, rules and criteria assessment (`criteriaAssessment`), and per stream each pre-registered acceptance criterion with the runs in which it was met, not met or not assessed (runs without criteria counted separately) |
| I | Performance characteristics | Per stream: item and child-object completeness and repeatability over the *N* conclusive runs; formulas in `docs/methodology/METHODOLOGY.md` §8 |
| J | Drift | Index `driftEvents` and `openIssuesAtPeriodEnd` |
| K | Anomalies | Flaky signatures (events to `flaky` in the period, or flaky at its end) with their presence pattern over the period's conclusive runs and the ledger window; INCONCLUSIVE runs; index `gaps` |
| L | Limitations | Known-limitation entries declared in the plans; findings classed `expected` by stream, limitation and signature, with the number of runs |
| M | References | Methodology, verification guide, this specification, rule catalogue, limitations registry, provider documents for the providers in the period, NIST CFTT CDX for comparison |
| N | Personnel and roles | System roles; packs of format version 1 record no named personnel (§11); reviewer roles left to the recipient |
| O | Signed manifests, time-stamps and raw-data access | Every check outcome, ledger head and hash, and where the raw data lies in the pack |
| P | Clause map | Every section's clause tags and who supplies it, plus the records only the customer completes (review, risk assessment, statement on validity) |

#### 12.6.1 JSON form (`period-report/v1`)

`emctl report --period DIR --format json` writes the same report as JSON
(`report.RenderPeriodJSON`; default file `<pack>.report.json`). It is encoded from the same
`PeriodData` as the HTML and PDF; nothing is recomputed, and like them it is not part of the signed
pack. Schema: `internal/report/period-report-v1.schema.json` (JSON Schema draft 2020-12, `$id`
`https://evidencemesh.io/schemas/period-report/v1`), embedded in the binaries
(`report.PeriodReportSchema`). An incompatible change gets a new schema ID.

| Field | Meaning |
|---|---|
| `schema` | `https://evidencemesh.io/schemas/period-report/v1` |
| `title`, `notice`, `wording` | Fixed title; what the document is and is not; the signed index's `wording` |
| `pack` | `bundleId`, `indexSchema`, `periodFrom`, `periodTo`, `sealedAt` (RFC 3161 time of the signed index) |
| `scope.streams` | The streams the pack covers (index `streams`) |
| `generator` | `name` (`EvidenceMesh`) and `version` (the build version) |
| `methodology` | Methodology `version` and `document` (`docs/methodology/METHODOLOGY.md`) |
| `ruleSets` | Rule sets named in the run manifests, sorted |
| `generatedAt` | When the report was generated (section A's report date) |
| `totals`, `trustWarnings` | The headline counts and the checks that passed with a warning |
| `sections` | Exactly the 16 sections A–P above, in that order. Section H's `data` holds `runs[].criteria` (`{outcome, criteria, met, notMet, notAssessed, notMetIds}`, `null` when the run's plan has no criteria) and `acceptanceCriteria` (per stream with runs: `{stream, runs, runsWithoutCriteria, criteria: [{id, criterion, criterionVersions, runs, met, notMet, notAssessed}]}`) |

Each section is `{id, letter, title, clauseRefs, clauseNone?, suppliedBy, empty, emptyStatement,
data}`. `clauseRefs` are the section's clause tags, the same as the HTML/PDF margin (FR-EVD-06);
when no clause applies, `clauseRefs` is `[]` and `clauseNone.reason` says why (only section P).
`empty` is true when the section has no period-specific entries; `emptyStatement` then states it
("None: …"), and is `""` otherwise. `data` holds the section's content with a fixed shape per
section; a list with no entries is `[]`, and a value that does not exist (a quiet stream's first
run, an undefined rate) is `null`. Rates keep the report's form (`"96.66%"`, truncated to two
decimals) next to their `part` and `whole`.

Output is deterministic: fields in a fixed order, no maps, lists in the model's order, two-space
indentation and one trailing newline. The same pack, trust inputs and report time give the same
bytes; only `generatedAt` and section A's `reportDate` depend on when the report is made. The
schema fixes the sections' order, IDs, letters and titles; tests validate real period packs
against it, lint every section for a clause tag or an explicit none, and pin a golden file.

## 13. Published ledger heads (`heads.jsonl`, ADR-0009)

Not part of any pack: obtained independently and passed to `emverify --heads` (check P11).
One line per head: `{"envelope": <DSSE envelope>, "timestamp": <base64 RFC 3161 token>}`.
The envelope's payload type is `application/vnd.evidencemesh.ledger-head+json; version=1`; the
payload is the RFC 8785 canonical JSON

| Field | Meaning |
|---|---|
| `schema` | `https://evidencemesh.io/schemas/ledger-head/v1` |
| `entries` | Number of ledger entries at the time of the head (≥ 1) |
| `headHash` | `hash` of entry number `entries` (the last one), 64 hex |
| `issuedAt` | Publisher clock, RFC 3339 UTC; informational (the trusted time is the token's) |

The token is over SHA-256 of the first signature's bytes, as for every other envelope (§4).
`emctl heads` writes `<store>/heads.jsonl` and refuses to append a head the ledger contradicts.

## 14. Item inclusion proofs (`item-proof/v1`)

PRD F-EVD-11 / FR-EVD-13, ADR-0004. Built by `evidence.BuildItemProofFS` (`emctl proof`),
verified by `evidence.VerifyItemProof` (`emverify --proof`).

An item proof is a self-contained JSON file that shows **one item record was part of a sealed
run** without the other items: the recipient gets the item, its Merkle audit path, and the signed
plan and manifest with their time-stamps. It needs no change to the pack format: the leaves are
exactly the §8.1 leaves, and the roots and sizes are the ones the signed plan and manifest already
carry. So every pack of format v1, including packs sealed before proofs existed, can produce
proofs.

### 14.1 Trees

| `tree` | Leaves (§8.1) | Root | Size |
|---|---|---|---|
| `collection` | `collection.json` items, in collection order | `manifest.evidence.collectionRoot` | `manifest.evidence.collectionItems` |
| `ground-truth` | `ground-truth.json` items, sorted (`model.SortItems`) | `manifest.groundTruthRoot` (= `plan.groundTruthRoot`, pre-registered) | `plan.groundTruthItems` |

A `collection` proof shows what the method under test returned for the item; a `ground-truth`
proof shows what was expected for it, as fixed in the plan before collection.

### 14.2 File format

The file is UTF-8 JSON (indented, two spaces, trailing newline; members in this order; `files`
sorted by name; `<`, `>`, `&` not escaped). It is **not** signed and need not be canonical; the
verifier decodes it strictly (unknown members and trailing data are rejected).

| Field | Type | Meaning |
|---|---|---|
| `schema` | string | `https://evidencemesh.io/schemas/item-proof/v1` |
| `runId` | string | The run the proof is for; must equal the signed `manifest.runId` |
| `tree` | string | `collection` or `ground-truth` (§14.1) |
| `leafIndex` | integer | Zero-based position of the leaf, `0 ≤ leafIndex < treeSize` |
| `treeSize` | integer | Number of leaves; must equal the signed size (§14.1) |
| `item` | object | The item (`model.Item`, §8.1). **The leaf is the RFC 8785 canonical form of this object** (§3) |
| `auditPath` | array of string | RFC 6962 audit path (`PATH(m, D[n])`, RFC 6962 §2.1.1) from the leaf's sibling up to the root's child, each 64 lowercase hex characters; `[]` for a one-leaf tree |
| `files` | object | Pack files by their pack path (§2), each the standard base64 (RFC 4648 §4, padded) of the file's exact bytes. Always `plan.dsse.json`, `plan.tsr`, `manifest.dsse.json`, `manifest.tsr`; `plan.json` / `manifest.json` only when the matching envelope signs a digest statement (§4.4); every `keys/<keyid>.pub.pem` and `keys/history.jsonl` of the pack; `tsa/tsa-root.pem` when present. No other name is allowed. |
| `wording` | string | `evidence.ProofWording`: what the proof shows and does not show (informational, not checked) |

A collected item carries no `key`; its fixture key is the end of its marker
`EM1-<plan.fixture.sourceHash[0:8]>-<key>` (`evidence.ItemKey`). `emctl proof --item KEY` selects
by that key (key or marker), `--provider-id` by provider ID, `--index` by leaf index; criteria that
match several leaves (a duplicated item) must be narrowed with `--index`. `emctl proof` verifies
the pack first (every check of §9) and checks the proof before writing it; the export is deterministic.

### 14.3 Disclosure

A proof discloses the one item, the hashes of sibling subtrees, and the whole signed plan and
manifest. The manifest holds the run's results, so findings about **other** items (their keys,
provider IDs and the compared values, clipped to 512 bytes) are disclosed with it; the other
items' records, the ground truth, the collection and the raw captures are not. Leaves are not
salted: someone who can guess another item's exact canonical record can confirm the guess against
a sibling hash. Items are synthetic test fixtures in isolated test tenants (THREAT_MODEL.md §3.6).

### 14.4 Verification (checks I01–I12)

| ID | Check | Passes when |
|---|---|---|
| I01 | Proof file format | §14.2 holds: known schema, known tree, `0 ≤ leafIndex < treeSize`, hex audit path, the item canonicalises (§3) to a JSON object, only allowed file names, valid base64, the four required files present. **If I01 fails, no other check is run.** |
| I02 | Publisher key | As V01, for the keys in `files` (or the supplied keys). |
| I03 | Plan signature | As V02 for `plan.dsse.json` (a digest statement is resolved against `files`). |
| I04 | Manifest signature | As V03 for `manifest.dsse.json`. |
| I05 | TSA trust | As V04, for `tsa/tsa-root.pem` in `files` (or the supplied roots). |
| I06 | Plan time-stamp | As V05. |
| I07 | Manifest time-stamp | As V06. |
| I08 | Plan registered before results | As V07. |
| I09 | Signing key valid at signing time | As V17, with the supplied key history or `keys/history.jsonl` in `files`. |
| I10 | Manifest belongs to this plan and run | Plan and manifest payloads have the v1 schemas; `SHA-256(plan payload) == manifest.planPayloadSha256`; `plan.groundTruthRoot == manifest.groundTruthRoot`; `manifest.runId == runId`. |
| I11 | Item included in the signed Merkle tree | `treeSize` equals the signed size (§14.1), and RFC 9162 §2.1.3.2 verification of `LeafHash(JCS(item))` at `leafIndex` in a tree of `treeSize` with `auditPath` gives exactly the signed root. |
| I12 | Proof is for the expected item and run | Only with expectations (`emverify --item KEY`, `--run RUNID`): the item's fixture key (`evidence.ItemKey`) and the run ID equal them. |

The proof **verifies** if and only if no check failed and I11 ran. Warnings (I02, I05, I09) must be
shown. Exit status of `emverify --proof`: `0` verified, `1` verification failed, `2` usage or I/O
error. The Merkle code is tested against the 98 inclusion-proof probes of the transparency-dev
reference implementation (`internal/merkle/testdata/`).

---

## 15. Archive timestamps (`archive-timestamps/`, ADR-0022)

Long-term renewal of a sealed pack (PRD F-EVD-13, NFR-LTV-02). Built by `evidence.RenewArchive`
(`emctl archive renew`), checked by `evidence.CheckArchiveChain` (V21 for a run pack, P12 for a
period pack). The design follows the Evidence Record idea of RFC 4998 (§1.2, §5); it is not its
ASN.1 syntax.

### 15.1 Files

Renewal *i* (from 1) adds `archive-timestamps/<i as 4 digits>.json` (the statement) and
`.tsr` (its token). Numbers have no gaps; nothing else may be in the directory. Sealed files are
never changed by a renewal.

### 15.2 Statement (`NNNN.json`)

Canonical JSON (§3) of `evidence.ArchiveTimestamp`:

| Field | Meaning |
|---|---|
| `schema` | `https://evidencemesh.io/schemas/archive-timestamp/v1` |
| `seq` | *i* |
| `hashAlgorithm` | `SHA-256`, used for `packDigest`, the `coveredTokens` hashes and the token's imprint. Any other value fails with "not known to this verifier". |
| `packDigest` | hex SHA-256 of the pack listing: for every regular file outside `archive-timestamps/`, the line `<hex SHA-256 of the file>  <path>` and a newline (two spaces; `path` relative and `/`-separated), lines sorted by path in byte order. The command below gives the same value. |
| `packFiles` | number of lines in the listing |
| `coveredTokens` | `[{path, sha256}]`: every `*.tsr` file outside `archive-timestamps/`, sorted by path (a run pack: `manifest.tsr`, `plan.tsr`; a period pack: `bundle.tsr` and every run's two tokens), followed by `archive-timestamps/0001.tsr` … `<i−1>.tsr`. |

The pack digest with standard tools, run in the pack directory:

```
find . -type f ! -path './archive-timestamps/*' | sed 's|^\./||' | LC_ALL=C sort | xargs sha256sum | sha256sum
```

### 15.3 Token (`NNNN.tsr`)

A DER RFC 3161 TimeStampToken (as §7) whose message imprint is SHA-256 of the statement file's
bytes, with the TSA certificate embedded.

### 15.4 Verification (V21, P12)

The rules are listed in §9 (V21) and in `docs/methodology/VERIFYING_EVIDENCE.md` (V21). In
short: each renewal covers the unchanged pack and exactly the earlier tokens, its token is valid
at its time, and it was made while every timestamp it preserves was still valid (for renewal 1
the sealed tokens, then each previous renewal: RFC 4998 §5.3 step 2). Not checked: revocation of
TSA certificates and the suitability of algorithms at renewal time (ADR-0022).
