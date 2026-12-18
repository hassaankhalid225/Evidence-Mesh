# ADR-0012 — Pack builder on the server: a read-only preview first, generation later

- **Status:** Accepted (delegated, see ADR-0000; not a GATE: the brief's GATEs are the phase
  gates 0–2, so there is no GATE-LOG entry). Slice 1 implemented: `bundle.Select`,
  `GET /api/v1/packs/preview` (`internal/api/packs.go`), the web app's Packs page
  (`web/src/routes/Packs.tsx`). **Slice 2 (generation on the server) implemented 2026-12-18 by
  ADR-0024**: asynchronous jobs under `/api/v1/packs/jobs`, an operator-named pack key
  (`emserver --pack-key` or `--kms-key`), fail-closed audit, `Idempotency-Key` and `If-Match`. The
  open questions below are kept as written, with ADR-0024's answers noted.
- **Date:** 2026-12-16
- **Requirements:** PRD UJ-4, F-WEB-04 / FR-WEB-04 ("Pack builder MUST implement FR-EVD-05/07";
  "attempt to exclude FAIL run is refused"), FR-EVD-05 (pack contents), FR-EVD-07 (completeness
  of disclosure), FR-API-01/03/04, FR-ADM-02/03, NFR-PERF-01; THREAT_MODEL §3.8 ("Failing runs
  hidden from a pack") and §4 item 4 (selective publication).
- **Related:** ADR-0002 (job queue), ADR-0006 (keys in a KMS), ADR-0007 (key history), ADR-0008
  (digest statements for signers with a message limit), ADR-0009 (published ledger heads),
  ADR-0010 (authentication; "scopes come with the write endpoints"), ADR-0011 (PDF reports),
  ADR-0013 (authorisation: answers slice 2 questions 2, 3 and 8).

## Context
- A period Validation Evidence Pack is built today by `emctl bundle --store --out [--from] [--to]
  [--streams]` (`cmd/emctl/bundlecmd.go`, `internal/bundle`). It needs the publisher's signing
  key and a time-stamping authority. `emverify` checks it (P01–P11); P05 and P06 recompute the
  run list, summary, drift events, gaps and open issues from the pack's hash-chained ledger, so a
  pack that leaves out a recorded run does not verify.
- The HTTP API (`internal/api`, ADR-0010) is read-only and the server holds **no signing key**.
  UJ-4 asks for a "Packs → New pack" page: pick the period and streams, preview the included runs,
  plan versions, drift events, gaps and limitations, then generate, sign, time-stamp, download,
  and record who generated which pack in the audit log (step 6).
- Generation on the server needs things that do not exist yet: a signer the server may use
  (production keys belong in a KMS, ADR-0006; the KMS client needs an AWS account, STATUS "Next
  steps" 2), write endpoints with CSRF protection, token scopes (ADR-0010: "Scopes come with the
  write endpoints"), roles (FR-ADM-02), and a tamper-evident audit log (FR-ADM-03), whose
  mechanism waits for patent-attorney input (STATUS "Founder actions" 4; `docs/research/05-ip.md`
  design-around 1).

## Options
| Option | For | Against |
|---|---|---|
| A. Generate on the server now, with a file key on the server host | UJ-4 complete in one step | A signing key on a network-facing host, against ADR-0006; no audit log of who generated which pack (UJ-4 step 6, FR-ADM-03); no scopes or roles, so every token and signed-in person could sign in the publisher's name |
| **B. Slice 1: a read-only preview on the server; generation by `emctl bundle` on a machine that holds the key. Slice 2: generation on the server once its prerequisites exist** | No new trust in the server; the preview gives the user what UJ-4 step 3 asks for and the exact command; nothing to undo later | Two steps for the user until slice 2 (preview in the browser, command on the key-holding machine) |
| C. The server writes an unsigned "draft pack" that the CLI then signs | Fewer steps | A new, unsigned artefact that looks like evidence and could be filed by mistake; the CLI would have to recompute it anyway, because it cannot trust a draft |
| D. Nothing on the server until slice 2 | No interim design | UJ-4 has no screen at all; users cannot see what a pack would hold before asking an operator |

## Decision (slice 1, built)
1. **Option B.** `GET /api/v1/packs/preview?from=&to=[&streams=]` returns what `emctl bundle`
   would put into the pack. The server builds, signs and stores nothing.
2. **Period: exactly `emctl bundle`'s.** `from` and `to` are RFC 3339 date-times, **both ends
   inclusive** (`bundle.inPeriod`: not before `from`, not after `to`); `to` must be after `from`.
   - The response gives them in UTC.
   - Both are **required**: `emctl bundle`'s defaults are relative to "now", and a server default
     would put the clock into the response (ground rule: deterministic output).
   - Fractions of a second are **refused** (400). The pack index records its period with
     `time.RFC3339`, which drops fractions, while the run selection uses the full value; a
     fractional bound could make the signed period and the selection disagree. `emctl bundle`
     itself accepts a fraction today; the resulting pack fails P05 when a run falls in the dropped
     fraction (fails closed, nothing is hidden). Making the CLI refuse fractions too is a
     follow-up.
   - The web app picks **whole UTC days**: `from = <first day>T00:00:00Z`,
     `to = <day after the last day>T00:00:00Z`. Consecutive periods then leave no instant
     uncovered; a run at exactly that midnight would be in both packs, never in neither.
3. **Streams: exactly `--streams`.** A comma-separated list of full stream names
   (`provider/evidenceType/fixture/recipe`); without it, every stream the ledger records up to the
   period end, including streams with no run in the period (they are listed with zero runs).
   - Duplicate or empty names are 400, so the command shown never has them.
   - A stream the ledger does not record up to the period end is 400, as `emctl bundle` refuses
     it.
   - There are no separate provider or evidence-type filters, because `emctl bundle` has none; a
     stream name starts with its provider and evidence type, and the web app lists streams to
     tick.
4. **One selection function.** `bundle.Select` is exported from the code that `Build` uses to
   write the signed index and that `Verify` uses for P05/P06 (`derive`/`selectRuns`); `Build` now
   calls `Select`. The preview applies it to the ledger that verified on the request. Three tests
   tie the preview to the pack:
   - `TestSelectMatchesBuild` (bundle): `Select` equals the built index.
   - `TestPackPreviewMatchesBundle` (api): the preview equals `bundle.Build`'s index for the same
     store, period and streams.
   - `TestPackPreviewCommandBuildsThePreviewedPack` (emctl): runs the **shown command, as
     shown**, and checks that the index lists exactly the previewed runs and verifies.
5. **No exclusion, by construction (FR-EVD-07).** There is no parameter that removes a run. Any
   unknown parameter (`exclude`, `runs`, `skip`, `verdict`, …) is 400 with a detail saying that
   no run can be excluded and that only the period and streams narrow the pack. The schema fixes
   `completeness.runsCanBeExcluded` to `false`. The Packs page has no checkbox or button in its
   run list, and marks every run that did not pass and every flaky run "Included, cannot be
   excluded" (icon and text).
6. **Narrowing is recorded, and the preview says how.** The signed index states the period and the
   covered streams, and the pack ships the whole ledger, so a reader sees what a narrowed
   selection leaves out. The preview lists those streams (`selection.leftOut`) and carries the
   fixed statements `completeness.statement` and `completeness.narrowing`.
7. **What the preview shows** (UJ-4 step 3, FR-EVD-05):
   - every run in ledger order with its verdict;
   - a `flaky` mark per run;
   - gaps, drift events, and issues open at the period end;
   - per-stream counts;
   - plan versions and configuration fingerprints;
   - the known-limitations registry version and hash;
   - blockers;
   - the commands.

   Choices made:
   - **Flaky run** = right after the run, its stream had a drift issue in status `flaky`, read
     from the ledger's recorded transitions. A display mark only: the pack's index has no per-run
     flag, and its ledger holds the same transitions.
   - **Plan versions** (fixture and version, recipe, rule set, engine and collector versions,
     plan payload hash) come from each run's `manifest.json` **only when its SHA-256 equals the
     hash the verified ledger recorded**. Packs are not verified per request: verifying every
     run of a month on each preview costs too much. `emverify` P08 verifies them in the built
     pack.
   - **Configuration fingerprints** come from the ledger entries.
   - **The limitations registry** is this server's (`limits.Version`, `limits.Hash()`). The
     period index does not record it; each run's signed plan embeds the limitations that run
     applied.
   - **Blockers** say when `emctl bundle` would refuse the selection (no runs, empty ledger, a
     run pack missing from the store), or when the pack it builds would fail `emverify`: a
     `manifest.json` that does not match the ledger fails P08.
8. **Commands with placeholders.** The `emctl bundle` command contains the exact `--from`, `--to`
   and (when chosen) `--streams` values, POSIX-quoted where needed. The `emverify` command uses
   `"$EM_STORE"`, `"$EM_PACK_DIR"`, `"$EM_PUBLISHER_KEY"` and `"$EM_TSA_ROOT"`, each explained in
   `commands.variables`. The reasons:
   - the server never returns its own filesystem paths;
   - the store path on the key-holding machine is not the server's;
   - variables keep the commands safe to paste.

   The note says that runs recorded in the period after the preview will be in the pack too.
9. **Same guarantees as the other endpoints.** Served only from a ledger that verifies (503
   otherwise), with a strong ETag (SHA-256 of the body), no clock in the response, stable
   ordering. Authentication as ADR-0010. The preview takes one slot of the verification
   semaphore while it reads manifests.
10. **Not in the preview:** the clause map and the customer requirement profile (UJ-4 steps 2–3).
    The API has neither; `emctl report --period` renders the clause map from a built pack.

## Slice 2: generation on the server (built by ADR-0024; the questions as first asked)
Each question needed an answer before the server may sign anything in the publisher's name.
_ADR-0024 answers questions 1 (`POST /api/v1/packs/jobs` → `202` + job; `Idempotency-Key` per
draft-ietf-httpapi-idempotency-key-header-09; `If-Match` with the preview's ETag, `412` when the
ledger moved; `Origin` check for sessions; retention 7 days by default), 4 (the ADR-0021 audit log,
fail-closed for create and cancel), 5 (option (a): the operator names a file key or, in
production, the ADR-0020 KMS key; checked against the key history on every create; option (b)
stays open) and 6 (`--pack-tsa-url`; a TSA failure fails the job closed). Still open: future
`to`, P10 continuity, formats and templates from the server, grants of stored period packs._

1. **Write endpoints.** A likely shape:
   - `POST /api/v1/packs` with `{from, to, streams}`, answered `202` with a job resource
     (ADR-0002 queue), because NFR-PERF-01 allows minutes;
   - `GET /api/v1/packs/{bundleId}` and a deterministic ZIP download, like the run pack's;
   - the period report as HTML and PDF.

   Open:
   - an idempotency key (FR-API-03: the same key returns the same pack ID);
   - whether the request must carry the preview's ETag (`If-Match`), so the pack cannot differ
     silently from the preview the person approved (412 when the ledger moved);
   - whether a period whose `to` is still in the future may be generated (the pack would miss
     runs recorded later in the period);
   - CSRF protection for browser sessions: `Origin` check or a custom header (THREAT_MODEL
     §3.8b residual);
   - storage and retention of generated packs;
   - automatic P10 continuity against the previous pack of the same streams.
2. **Token scopes** (FR-API-04, UJ-6 step 3; ADR-0010 deferred them to this point). Proposal:
   `read`, `pack`, `alerts-admin`, stored with each token in the token file. _Answered by
   ADR-0013 §3: built as `read`, `pack:generate`, `alerts:admin`; old tokens are `read`;
   `emctl tokens new --scope`, `tokens list` shows scopes._
   - Existing tokens and tokens created without `--scope` become `read` only, so no token gains
     signing rights silently.
   - Open: the file format change and how `emctl tokens` shows scopes.
3. **Roles** (FR-ADM-02). The matrix lets Owner, Admin and Quality Reviewer generate packs, and
   not Analyst, Viewer or External Auditor; service accounts are scoped.
   - Open: where a person's role comes from. Candidates are an identity-provider group claim or a
     server-side mapping file next to the allow-list; whether Entra and Google
     expose groups in the same way is `UNVERIFIED`: check it against their documentation.
   - Today every allowed person has the same read-only access.
   - _Answered by ADR-0013 §2 and §5: the six PRD roles, from a server-side roles file
     (`emserver --roles`); identity-provider groups were checked and are `UNVERIFIED` future
     work. Slice 2's generation route declares `pack:generate` (Owner, Admin, Quality Reviewer,
     tokens with that scope)._
4. **Audit log** (UJ-4 step 6, FR-ADM-03): who generated which pack. A record would hold the
   subject or token name, the `bundleId`, the SHA-256 of the signed index, the period, streams,
   preview ETag, time and result.
   - FR-ADM-03 requires a tamper-evident, append-only log whose mechanism is chosen "with
     patent-attorney input". That input is a founder action (STATUS "Founder actions" 4).
   - **Proposed rule:** no generation endpoint before that log exists (fail closed). slog lines
     are not enough for evidence generation.
5. **Signer custody.** The server must not hold a file key in production (ADR-0006). Candidates:
   - (a) the KMS signer (M8): the period index can exceed the 4096-byte `Sign` limit, which
     ADR-0008's digest statement already handles, and both verifiers accept it;
   - (b) a separate signing worker with the key, fed by the job queue, so the web-facing process
     never holds signing rights.

   Open:
   - which of the two;
   - the IAM policy (sign-only, one key);
   - how the server checks that the key is valid now in the published key history (ADR-0007),
     as `emctl bundle` does before signing;
   - how revocation stops generation.
6. **Time-stamping.** Production packs need an external RFC 3161 TSA, not the development TSA
   (THREAT_MODEL §3.3). Which TSA (commercial or qualified) is a founder decision. A TSA outage
   must fail the job closed (no unsigned or unstamped pack), with a retry. P07 (the index is
   sealed after its last run) holds as long as generation reads the ledger once.
7. **Formats and templates** (UJ-4 step 4): HTML, PDF and JSON, and the unsigned customer
   templates (`emctl templates`). These are listed so slice 2 does not forget them; they need no
   new trust.
8. **External Auditor access** (UJ-4 step 7, FR-ADM-05): pack-scoped, time-boxed read access. It
   depends on roles and on stored packs. _ADR-0013 §4 (amended 2026-12-16): expiring grants of
   named runs (detail, report, PDF, run pack) are built; grants of stored period packs come with
   slice 2._

## Consequences
- The web app covers UJ-4 steps 1–3 for reading: period, streams, preview, and the command. Steps
  4–7 still happen on the command line (`emctl bundle`, `emctl report --period`, `emctl
  templates`) on a machine that holds the key.
- **The server's trust does not change.** It holds no key, the API stays read-only, and the
  preview adds no write path. ADR-0010's "no scopes yet" stayed accurate until ADR-0013 added
  scopes and roles (still with no write path).
- **The preview cannot promise a pack without the failing runs.** The run set is the signed
  index's, there is no way to remove a run, and the shown command reproduces the previewed
  run list, as the emctl test shows.
- `bundle.Select` is now part of the `bundle` package's API. A change to the selection rules
  changes the builder, the verifier (P05/P06) and the preview together, which is the intent.
- A preview is a snapshot of the ledger at request time. The pack built later holds every run
  recorded for the period by then (the command note says so). The ETag lets a client tell
  whether the preview changed.

## References
- PRD `docs/product/02-PRD.md`: UJ-4 (§ user journeys), FR-EVD-05, FR-EVD-07, FR-WEB-04,
  FR-API-03/04, FR-ADM-02/03/05, NFR-PERF-01, the RBAC matrix (§9.11).
- `docs/architecture/API.md` ("Period pack preview"), `docs/architecture/EVIDENCE_PACK_SPEC.md`,
  `docs/methodology/VERIFYING_EVIDENCE.md` (P01–P11).
- `docs/user-guide/PERIOD_PACKS.md` (how to use the preview and the commands).
