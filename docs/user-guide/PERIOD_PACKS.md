# Building a period pack

_PRD UJ-4, FR-EVD-05/07, FR-WEB-04. ADR-0012, ADR-0024. Commands: `emctl bundle`, `emverify`,
`emctl report --period`, `emctl templates`. Web app: **Packs**. API: `GET /api/v1/packs/preview`,
`/api/v1/packs/jobs`._

A **period pack** is a signed, time-stamped Validation Evidence Pack. It holds every recorded test
run of chosen test streams in a chosen period: the run table with verdicts, drift events, gaps,
issues open at the period end, every run's own evidence pack, and the whole hash-chained ledger. A
forensic unit files it in its method-validation record. It is validation evidence: objective test
results. It is not a statement that a method is valid.

Building one takes two steps:

1. **Preview** in the web app (or the API): choose the period and the streams, and check what the
   pack will hold.
2. **Build**, either on the server with **Generate pack** (step 2a: needs the permission
   `pack:generate` and a server with a pack signing key), or with `emctl bundle` on a machine
   that holds the publisher's signing key, using the command the preview shows (step 2b).

## 1. Preview the pack

Open **Packs** in the web app.

1. **Period.** Pick the first and the last day (UTC). Both days are included in full: the
   preview asks for `<first day>T00:00:00Z` to `<day after the last day>T00:00:00Z`, both ends
   inclusive, as `emctl bundle` reads `--from` and `--to`.
2. **Streams.** Leave all unticked for every stream the ledger records up to the period end
   (streams without runs in the period are listed with zero runs), or tick the streams the pack
   should cover. A stream is `provider/evidenceType/fixture/recipe`.
3. Choose **Preview the pack**.

The page shows:

- **What the pack must contain.** Every run of the period and streams is in the pack, whatever its
  verdict. There is no way to leave out a FAIL, INCONCLUSIVE or flaky run. Runs that did not pass,
  and flaky runs, carry the label **Included, cannot be excluded**. The only way to change what
  is in the pack is to narrow the period or the streams. The pack records that narrowing: its
  signed index states the period and the streams, and it ships the whole ledger. The page lists
  the streams a narrowed selection leaves out.
- **Blockers**, if any. Examples: no runs in the period, or a run whose evidence pack is missing
  from the store (`emctl bundle` would refuse). Another example: a run pack whose `manifest.json`
  does not match the ledger (the pack would fail `emverify` check P08). Fix these first.
- **Counts:** runs, PASS, WARN, FAIL, INCONCLUSIVE, flaky runs, gap slots. INCONCLUSIVE counts
  SEED_INCOMPLETE runs too (seed verification could not prove the test data intact); the run list
  shows each run's own verdict.
- **Commands** to build and verify the pack, with copy buttons.
- **Runs** in ledger order with their verdicts. A run is marked flaky when its stream had a flaky
  drift issue right after the run.
- **Per-stream summary, gaps, drift events, issues open at the period end.**
- **Plan versions** (fixture, recipe, rule set, engine and collector versions),
  **configuration fingerprints**, and the **known-limitations registry** version.

The preview is computed from the ledger only when the ledger verifies. If it does not, the page
says so and shows nothing. The preview does not include the clause map or your requirement
profile. Step 3 below renders the clause map.

With the API, the same preview is `GET /api/v1/packs/preview?from=…&to=…[&streams=a,b]`
(`docs/architecture/API.md`, "Period pack preview").

## 2a. Generate the pack on the server

Under the preview, **Generate the pack on the server** offers **Generate pack** when:

- you have the permission `pack:generate` (roles Owner, Admin, Quality Reviewer, or an API token
  created with `emctl tokens new --scope pack:generate`); otherwise the section says so;
- the preview lists no blockers;
- the server's operator started `emserver` with a pack signing key: `--kms-key KEY` (AWS KMS,
  `KMS_SIGNING.md`) or, for development, `--pack-key FILE`. Without one the page explains that
  the server cannot sign (`signing-unavailable`) and the command in step 2b still works.

Choose **Generate pack**. The server builds exactly the previewed selection: the request carries
the preview's version (`If-Match`), so if runs were recorded since you opened the preview the
server refuses (`precondition-failed`) and you preview again. A retried click returns the same job
instead of a second one. The page shows the steps (checking, building, archiving, verifying) and
a **Cancel** button. The server verifies the finished ZIP before offering it; a pack that fails a
check is never offered.

When it is done the page shows **Download bundle_….zip**, its SHA-256, the signing key ID and the
exact command to check it:

```sh
emverify --key "$EM_PUBLISHER_KEY" --tsa-root "$EM_TSA_ROOT" bundle_….zip
```

Obtain the publisher key and the TSA root independently of the server. The server keeps the result
for 7 days by default (`emserver --pack-retention`); then it is deleted. Each job creation and each
download is in the audit log (ADR-0021). The API steps are in `docs/architecture/API.md`, "Pack
generation jobs".

## 2b. Build the pack with `emctl bundle`

On the machine that holds the signing key, set the four variables the commands use:

| Variable | Meaning |
|---|---|
| `EM_STORE` | The run store: the one the server reads, or a copy of it. Without `--key`, `emctl bundle` signs with `<store>/keys/signing-key.pem`. |
| `EM_PACK_DIR` | A new directory for the pack. It must not exist. |
| `EM_PUBLISHER_KEY` | The publisher's root public key (PEM), obtained independently of the pack. |
| `EM_TSA_ROOT` | The time-stamping authority's root certificate (PEM), obtained independently of the pack. |

Then paste the two commands from the preview, for example:

```sh
emctl bundle --store "$EM_STORE" --out "$EM_PACK_DIR" \
  --from 2026-12-01T00:00:00Z --to 2026-12-16T00:00:00Z
emverify --key "$EM_PUBLISHER_KEY" --tsa-root "$EM_TSA_ROOT" "$EM_PACK_DIR"
```

`emctl bundle` prints the period, the run count and a per-stream summary. Compare them with the
preview. If more runs of the period were recorded after you previewed, they are in the pack too:
the pack always holds every run the ledger records for the period when the command runs.

`emverify` must end with `RESULT: period pack verified.` (exit status 0). Among its checks:

- **P05:** the pack lists every recorded run and gap of its period and streams.
- **P06:** the summary, drift events and open issues match the ledger.
- **P08:** every run pack verifies.

The full list is in `docs/methodology/VERIFYING_EVIDENCE.md`. A pack that leaves out a recorded run
does not verify.

For production, sign with the publisher's real key (`--key`) and an external time-stamping
authority (`--tsa-url`). Without them, `emctl bundle` uses the store's development key and
development TSA, which are for demos only.

## 3. Report and templates

- `emctl report --period "$EM_PACK_DIR" --out report.html` renders the period report with the
  clause map. Add `--pdf` for a PDF. `--previous <earlier pack>` shows continuity (P10).
  `--heads <heads.jsonl>` shows P11.
- `emctl report --period "$EM_PACK_DIR" --format json --out report.json` writes the same report
  as JSON (schema `period-report/v1`, EVIDENCE_PACK_SPEC.md §12.6.1) for your own tools: every
  section A–P with its clause tags as `clauseRefs`. `--previous` and `--heads` work the same way;
  `--pdf` is not combined with `--format json`. The default output stays HTML.
- The report time (`generatedAt`, and section A `reportDate` in JSON) is the current time by
  default, so two reports of the same pack differ in that value. `--as-of 2026-12-16T00:00:00Z`
  fixes it: the same pack, options and `--as-of` give byte-identical HTML and JSON (and run
  reports with `--pack`). Give the time in UTC with a `Z` suffix and whole seconds; any other
  form, such as an offset like `+05:00`, is refused with exit status 2. `--as-of` sets only the
  date printed on the report; it does not change what is verified or which runs are included.
- `emctl templates` writes the unsigned customer templates: end-user requirements, statement of
  completion, change impact assessment, reviewer attestation (`TEMPLATES.md`). Your unit completes
  and signs them; they are not part of the pack.

## Not yet in the web app

- The period report (HTML, PDF, JSON) and the customer templates: still `emctl report --period`
  and `emctl templates` (step 3).
- A production time-stamping authority is the operator's choice (`emserver --pack-tsa-url`);
  without it the server uses the store's development TSA, which is for demos only.
- Continuity with the previous pack (P10) is not checked by the server.
