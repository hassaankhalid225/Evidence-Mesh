# Weekly Drift Report (FR-ALR-04)

Once a week, EvidenceMesh writes a short report for each run store: for every test stream, did our
tests pass, did they detect drift, or did they not run? It is meant for the person who owns a
collection method and has to show, week by week, that someone checked it.

The report contains **test results**. It is not a statement that any method or tool is fit for
purpose and not a statement about any provider's product quality; every report carries that note.

Code: `internal/report/weekly.go`, `internal/report/templates/weekly.html.tmpl`,
`internal/report/pdfreport.go` (PDF, ADR-0011); commands: `emctl weekly`, `emctl schedule
--weekly-out DIR`; API: `GET /api/v1/weekly` (JSON) and `GET /api/v1/weekly/report` (HTML),
computed on each request (`docs/architecture/API.md`).

## 1. What goes in

| Input | Use | Checked before use |
|---|---|---|
| Drift ledger (`<store>/ledger.jsonl` or `--ledger FILE`) | runs, gaps, drift transitions, open issues | hash chain, sequence, policy (`drift.LoadFile`) |
| Change log of the change watcher (`<store>/watch` when it exists, or `--watch-dir DIR`) | provider changes flagged as drift candidates | hash chain (`watch.LoadChanges`) |

Nothing else. If the ledger or the change log does not verify, no report is written.

## 2. The week

Weeks are ISO 8601 weeks in UTC, written `2026-W50`: Monday 00:00 UTC to the next Monday 00:00 UTC
(end exclusive). `emctl weekly` without `--week` reports the last complete week. A week number
that does not exist (for example `2021-W53`) is refused.

A run belongs to a week by its `at` time, which is the RFC 3161 time-stamp of the run; the
simulated scheduler clock (`--now`) does not move results into another week. A gap belongs to the
week of its first missed slot (`gap.from`), because the scheduler may record it only after the week
ended. A report written early on Monday can therefore miss a gap the scheduler has not noticed yet;
the report names the ledger head it was computed from, so this is visible.

## 3. How it is computed

1. Every ledger entry up to the end of the week is replayed, in ledger order, through a fresh drift
   tracker with the ledger's own policy. This rebuilds the drift state at the end of the week
   exactly; later entries cannot change an earlier week's report.
2. For each stream, entries inside the week give the run count, verdict counts, last run, gaps
   (scheduled slots without a run) and drift transitions.
3. Issues the tracker still has open at the end of the week are listed per stream.
4. Each stream gets one status from fixed rules, first match wins:

| Status | Rule |
|---|---|
| `not-tested` | no run in the week (gaps, if any, are listed) |
| `drift-detected` | an issue was confirmed or flaky at the end of the week, or became confirmed or flaky during it |
| `under-confirmation` | an issue was suspected at the end of the week (seen once, waiting for a confirmation run) |
| `inconclusive` | every run in the week was inconclusive |
| `pass` | otherwise: runs completed and no drift issue was open at the end of the week |

   The rules are printed in every report (`statusRules` in the JSON). They use only the ledger
   (ground rule 5); nothing is estimated.
5. Provider changes are listed when they are drift candidates (the watcher's rules flagged them),
   their date is inside the week (the provider's published date, or the time we observed them when
   there is none), and one of their providers has a stream in the report. They are context for the
   reader; they do not change any status.

Streams are sorted by ID and changes by date then ID, so the same ledger and change log always give
byte-identical JSON. The report names the ledger it was computed from (entry count and head hash):
anyone holding that ledger can recompute it with `emctl weekly`.

## 4. Output

`<out>/weekly-<week>.html`, `<out>/weekly-<week>.json` (schema
`https://evidencemesh.io/schemas/weekly-drift-report/v1`) and `<out>/weekly-<week>.pdf`, written in
that order after all three are rendered. The HTML is self-contained (inline CSS, no scripts, no
external resources). The PDF (A4, ADR-0011) has the same content, a running header, "Page N of M"
and the scope note in the footer of every page. Both pass the same wording lint as the other
reports.

The PDF is deterministic: it is rendered from the report data alone (no clock; the weekly report
has no generation date, so the PDF has no `/CreationDate`; the file identifier is a hash of the
content), so the same ledger gives a byte-identical PDF, and its SHA-256 can be recorded. Rendering
the PDF from the JSON file gives the same bytes. The PDF uses the standard PDF fonts with their
Latin character set: `→` is written `->`, and characters outside the set (for example CJK or emoji
in a provider change title) appear as `[U+XXXX]`, with a note at the end of the report; the JSON
and HTML keep the original text. The PDF is **not** PDF/A (ADR-0011 lists what is missing).

JSON outline:

```
schema, week, from, to, note, statusRules[]
ledger        {entries, headHash}
summary       {streams, driftDetected, underConfirmation, pass, inconclusive, notTested}
streams[]     {stream, provider, status, runs, verdicts{}, lastRun, gapSlots, gaps[], events[], openIssues[]}
providerChanges[] {id, source, providers[], title, link, date, candidate[]}
changeWatcher  true when a change log was read
```

## 5. Commands

```
# the last complete week, from a run store (and its change watcher, if any)
bin/emctl weekly --store .em/store --out .em/weekly
# a given week, from a ledger file only
bin/emctl weekly --ledger .em/store/ledger.jsonl --week 2026-W50 --out .em/weekly
# from the scheduler: after the first job of each week, write last week's report once
bin/emctl schedule --spec fixtures/schedules/sim-daily.yaml --store .em/store --weekly-out .em/weekly
```

`emctl schedule --weekly-out` writes the report of the last complete week by the scheduler clock,
unless `weekly-<week>.json` is already there (the HTML is written first, so a present JSON file
means the HTML is complete too). If the JSON is there but the PDF is not (an interrupted write, or a
week reported before PDF output existed), the PDF is rendered from that JSON
(`weekly   2026-W50: PDF written from the existing JSON -> …`). Failures are printed
(`weekly   2026-W50 not written (will retry)`, or `… PDF not written (will retry)`) and retried
after the next job; they never stop test collection.

## 6. Not built yet

- **PDF/A.** The PDF (built, ADR-0011) does not embed its fonts and has no XMP metadata or
  output intent, so it is not PDF/A; that is a documented follow-up.
- **PDF from the API.** `GET /api/v1/weekly` serves JSON and HTML only.
- **Delivery.** The report is written to files. Sending it (email, chat, API) is future work, as
  for alerts (`ALERTS.md` §5).
- **Per-subscription reports.** v1 has one run store per customer; per-subscription filtering
  (FR-ALR-04 "per subscription") comes with multi-tenant storage.
