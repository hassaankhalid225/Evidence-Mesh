# Public provider changelog (F-FEED-01)

`emctl changelog` writes `changelog.html` and `changelog.json` (and the feeds of §6): the drift that EvidenceMesh's
known-answer tests **confirmed** and that **a named person attributed to the provider**, once a
publication delay has passed. It is the "public changelog" of PRD F-FEED-01 / FR-FEED-01.

> **Not published by the tool.** The command only writes files. Publishing a changelog derived
> from testing provider services is open legal question #12 (`docs/legal/OPEN_QUESTIONS.md`):
> provider terms (benchmark or publicity clauses) and trademarks. Publishing is the founder's
> decision.

```
emctl changelog [--store DIR | --ledger FILE] [--watch-dir DIR] [--out DIR]
                [--delay 168h] [--as-of 2026-12-16T00:00:00Z] [--site-url URL]
```

The ledger, the change log and the link log are verified before anything is written. The command
prints how many confirmed drifts were withheld and why. These counts are for you; they are not in
the files.

## 1. What makes an entry (all must hold)

| Rule | Why |
|---|---|
| The drift event moved a signature to **confirmed** | Suspected drift is not yet seen twice; flaky and resolved transitions are not new findings |
| **None of our own configuration changed** anywhere in the episode, from the signature's onset to its confirmation | FR-FEED-01: never list an internal change. The configuration fingerprint names our changes per run, so a drift that began with our change carries the note on its *suspected* event. That is why the whole episode is checked, not only the confirmation |
| A **named person** recorded a link of type `documented` (a provider notice describes the change) or `undocumented` (no notice was found), with a reason (`emctl watch link`) | Attribution is a person's decision. Machine suggestions and `candidate` links never count |
| The confirmation is older than the **publication delay** (default 7 days) at the as-of time, and the link was recorded by then | Time to review the attribution, and to tell the provider, before an entry is public |

The rules are printed in the changelog itself.

## 2. Entry fields

| Field | Source |
|---|---|
| `date`, `confirmedAt` | The confirmation event |
| `provider`, `evidenceType`, `stream` | The stream ID (`provider/evidenceType/fixture/recipe`) |
| `description` | The rule's name and ID, for example "Missing item (COMP-001) confirmed in mail collection from m365 by repeated known-answer tests." |
| `rule`, `severity`, `class`, `errorCategory` | The rule catalogue (`docs/architecture/RULES.md`). The error category is the SWGDE/FSR taxonomy the catalogue already uses |
| `attribution` | `documented` when any person-recorded link is documented, else `undocumented` |
| `providerNotices` | For each documented link: the change entry's ID and title, and its link when it is `http(s)` |
| `resolvedAt` | The first later resolution of the same signature, if one happened by the as-of time |

The `id` is `urn:evidencemesh:changelog:` followed by a hash of the stream, the signature and the
confirmation time, so it is stable.

## 3. Provider × evidence-type matrix

The changelog also holds the F-FEED-01 matrix: one cell per provider and evidence type (over all
their streams), **as of the cutoff** (the as-of time minus the delay), so it never shows more
than the entries do. Status rules, first match wins:

| Status | When |
|---|---|
| `not-tested` | No run of the provider and evidence type in the 48 hours before the cutoff |
| `drift-published` | A drift issue is confirmed or flaky at the cutoff and has an entry in the changelog (the cell links to it) |
| `drift-under-review` | A drift issue is confirmed or flaky at the cutoff without an entry: not attributed by a person, caused by our own configuration change, or within the delay. It is not presented as a provider change |
| `inconclusive` | Every run in those 48 hours was inconclusive (INCONCLUSIVE or SEED_INCOMPLETE) |
| `no-confirmed-drift` | Otherwise. Suspected drift (seen once) is not shown |

The matrix is produced each time `emctl changelog` runs; run it daily, or let the scheduler
keep it current (§5), for a daily matrix. The 48-hour window allows for a daily schedule with
some delay.

## 4. Determinism and wording

The same ledger, change log, link log, delay and `--as-of` give the same bytes. Without
`--as-of`, the as-of time is the current time, truncated to the second and recorded in the
file (`asOf`, `cutoff`, `delay`). The file also names the ledger head it was computed from.

`changelog.html` and `changelog.json` both pass the forbidden-terms lint (PRD FR-EVD-12): every
visible text of the page and every string value of the JSON except bare URLs. If either breaks
the rules, nothing is written.

## 5. Keeping it current

`emctl schedule --changelog-out DIR` regenerates the changelog after the scheduler's passes, so
nobody has to run `emctl changelog` by hand:

```
emctl schedule --spec FILE --store DIR [--watch-sources FILE] [--watch-dir DIR]
               --changelog-out DIR [--changelog-delay 168h]
```

- Same rules, inputs and bytes as `emctl changelog`, with the scheduler clock as the as-of time
  (simulated with `--now`). The ledger is the store's; the change and link logs are in
  `--watch-dir` (default `<store>/watch`).
- The files are rewritten only when their content changed: a new ledger, change or link entry, or
  time alone (the delay lets an entry through, a matrix cell goes stale). An idle pass leaves them
  alone, so `asOf` is the last time anything in the changelog changed. Writes are atomic
  (temporary file in the same directory, then rename).
- Each write prints one line with the entry count and the withheld counts.
- It still only writes files. Publishing them is the founder's decision (legal question #12).
- The link log must exist (`emctl watch link` creates it with the first link); otherwise the
  scheduler refuses to start and says so.

Details: `docs/architecture/SCHEDULER.md` §6.

## 6. Public feeds (F-FEED-02)

`emctl changelog` also writes the changelog's entries as feeds, next to the page:

```
emctl changelog ... [--site-url https://example.org/changelog/]
```

- `changelog.feed.json`: JSON Feed 1.1, always. With `--site-url`, `home_page_url` is the
  changelog page, `feed_url` the feed, and each item's `url` its entry on the page.
- `changelog.rss`: RSS 2.0, only with `--site-url` (RSS requires the channel link). The channel
  links to the changelog page and names its own URL in `atom:link rel="self"`; each item's
  `guid` is the entry ID (a URN, `isPermaLink="false"`). Without `--site-url`, a `changelog.rss`
  left by an earlier run is removed, so no stale feed stays next to the new files.
- `--site-url` is the URL of the directory the files will be published in: absolute http(s),
  ending in `/`, without credentials, query or fragment.
- The feeds hold exactly the changelog's entries (newest first) and nothing it withholds. They
  do not depend on the as-of time: an item's date is its confirmation, and the feed's last change
  is the newest confirmation (the Unix epoch when there is none). They pass the wording lint and
  the JSON Feed 1.1 and RSS 2.0 checks of `internal/feedspec` (tests). In CI, the feeds the demo
  writes also pass the JSON Feed Validator and the W3C Feed Validation Service's code, run
  offline (`scripts/feedvalidate.sh`, `docs/architecture/CHANGE_WATCHER.md` §6.1).
- These are the **public** feeds. The drift feeds of `emserver` (`/api/v1/feed.json`,
  `/api/v1/feed.rss`, `/api/v1/feed.atom`) are the **authenticated** feeds
  (`docs/architecture/CHANGE_WATCHER.md` §6).

## 7. Not built yet

- Serving the changelog and its feeds from `emserver`.
- Feeds from `emctl schedule --changelog-out`: the scheduler keeps `changelog.html` and
  `changelog.json` current but does not write the feeds yet; run `emctl changelog` for them.
