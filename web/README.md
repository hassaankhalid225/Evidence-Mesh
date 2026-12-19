# EvidenceMesh web app (M7, first slice)

A single-page app over the EvidenceMesh API v1 (`internal/api/openapi.yaml`,
`docs/architecture/API.md`). It shows exactly what the API returns: test results, drift detected,
gaps, published ledger heads and provider changes. It never computes a verdict and never shows data
the server did not serve on the current page visit. Its only writes are "Generate pack" and its
Cancel (ADR-0024) and the Administration settings (ADR-0023): alert routes and auditor grants. Each
write sends the session's CSRF token from `/api/v1/me` (`X-CSRF-Token`) and its own
`Idempotency-Key`; deletes and revokes are confirmed in a dialog. Stack decision: ADR-0005.

## Pages

| Route | API | What it shows |
|---|---|---|
| `/?q=&sort=` | `GET /api/v1/streams`, `GET /api/v1/heads` | Totals; the provider × evidence-type matrix (FR-WEB-01, UJ-1; `src/lib/matrix.ts`): rows are providers, columns evidence types, grouped from the stream names `provider/evidenceType/fixture/recipe`; each cell shows the most severe latest verdict of its streams as text and icon, the last run and the last PASS (the oldest of the streams' latest PASS, so every stream passed at or after it) with links, open drift issues and gap slots with links to the filtered Drift and Gaps pages; a combination without a test stream, or with no run, says "not tested"; the status rules are printed under the table. Per-stream verdict counts, last run, open drift issues, gap slots (a `DataTable`: search, sort, columns, CSV); the verified ledger state; published ledger heads and whether the served ledger contains each (`consistent: false` is shown as an alert). |
| `/runs?stream=&verdict=&from=&to=&provider=&limit=&cursor=&q=&sort=&sel=` | `GET /api/v1/runs` | Runs newest first. Server filters: stream, verdict, first and last UTC day (`from`/`to`, both included), page size (`limit`, 25/50/100/200, default from Settings); `provider` narrows the loaded page by the stream name's provider and says so. The search box is a server filter too: `q` is sent to the API, which searches **every run** for each word in the run ID or stream (not only the loaded rows); a new search starts from the first page, and the page says "N runs on this page match … (the server searched every run)". Sort, columns and CSV export work on the loaded rows (`DataTable`, `serverSearch`). Cursor paging ("Next page", "First page"). A "Compare" checkbox per run: with exactly two ticked, "Compare selected runs" opens `/runs/compare` with the run recorded first in the ledger as run A; the ticks are kept in the URL (`sel=run_…~ledgerEntry`), so they survive pages, filters and a reload. |
| `/runs/compare?a=&b=` | `GET /api/v1/runs/{runId}` (twice) | Compares the configuration fingerprints of any two runs (PRD FR-EVD-04): both runs with their stream, time, ledger verdict, pack verification and fingerprint SHA-256; every component of either run with its hash on each side and its result (`same`, `changed`, `only in run A/B`, so a component one run lacks is shown, not dropped); for each differing component, its value in each run as a line diff of key-sorted JSON (the drift issue page's diff table, `src/components/LineDiff.tsx`). Values come from the API's `configurationComponents`, given only when the server checked they hash to the recorded component hash; a component the server cannot describe (for example one added to the engine later) is compared by name and hash only. The comparison is computed in the browser (`src/lib/fingerprint.ts`) and decides nothing: "Configuration changed" or "Same configuration", never a verdict. A form takes two run IDs (a malformed one is reported next to its field, nothing is fetched); "Swap A and B". Linked from each run page ("Compare with another run") and from a drift issue's "Our configuration" (its baseline and first-seen runs). |
| `/runs/:runId` | `GET /api/v1/runs/{runId}` | Ledger verdict vs the verifier's recomputed verdict, all verifier checks, pack state, trust sources, signed manifest summary, link to the HTML report (`/api/v1/runs/{runId}/report`, new tab, never framed). When the pack verifies: "Download report (PDF)" (`/api/v1/runs/{runId}/report.pdf`) and "Download evidence pack (ZIP)" (`/api/v1/runs/{runId}/pack`), plain `<a href download>` links, and the `emverify` command for the unzipped pack. "Drift recorded by this run": every finding signature the run's own ledger entry observed or changed, with the status change it recorded, each linked to its drift issue (`RunDetail.drift`). |
| `/drift?status=&stream=&limit=&elimit=&q=&sort=&eq=&esort=` | `GET /api/v1/drift/issues`, `GET /api/v1/drift/events` | Issues (default `open`) and status transitions, each a cursor-paged list with "Load more" (`useInfiniteQuery`), each with its own page size ("Issues per page" `limit`, "Events per page" `elimit`; 25/50/100/200, default from Settings; a new size loads that list again from its first page), search and sort (`q`/`sort` for issues, `eq`/`esort` for events), columns and CSV export. |
| `/drift/issue?stream=&signature=` | `GET /api/v1/drift/issues/detail`, `GET /api/v1/drift/issues/raw` | One drift issue (UJ-2), linked from the Drift page's issues and events and the Weekly page's open issues. Header (status, rule, severity, class, error category, open since with its age at the time of the response, or resolved at; first/last seen; stream; signature). "What changed": the rule's catalogue text, the runs compared (baseline = last PASS before the issue first appeared, first and latest run that saw it) with each pack's state, the findings and the affected items. "Before / after": each item's canonical record side by side as a line diff of key-sorted JSON (`src/lib/diff.ts`, LCS, no dependency); changed lines carry `-`/`+` as text and "removed:"/"added:" for screen readers, never colour alone; the recorded request of each side. "Our configuration": says plainly whether any fingerprint component changed between baseline and first failing run, with the per-component hashes. "State history": the issue's transitions. Anything the server could not back (no baseline, a pack that does not verify, no item key) is stated, not filled in. **Raw provider JSON** (FR-WEB-02, `src/components/RawJson.tsx`): per affected item, behind a "Show raw provider JSON" button (loaded only then; each side re-verifies a run pack on the server), the request metadata row of each side (method and allow-list path template, status, page, page-token SHA-256 when the request carried one, start time, the item's JSON Pointer in the captured page) and the provider's exact bytes of the item before and after, as text (React escapes it; it is never parsed into markup; `src/lib/jsonindent.ts` changes whitespace only), as a line diff when both sides were found, with "Download raw JSON" buttons that save the exact bytes (no BOM). A side the server could not show says why (no baseline, no capture, not found in the page, over the size limit, not UTF-8). |
| `/gaps?stream=&limit=&q=&sort=` | `GET /api/v1/gaps` | Scheduled slots with no run, with the reason in words; cursor-paged with "Load more"; page size ("Per page" `limit`, 25/50/100/200, default from Settings); search, sort, columns, CSV export. |
| `/weekly?week=YYYY-Www` | `GET /api/v1/weekly` | Weekly Drift Report: week picker (previous / next started week / last complete week, the server's default), summary tiles, per-stream status (text + icon), provider changes flagged as drift candidates, the note and `statusRules` verbatim, link to `/api/v1/weekly/report?week=` (new tab), "Download PDF" (`/api/v1/weekly/report.pdf?week=`, `<a href download>`). |
| `/packs?from=YYYY-MM-DD&to=YYYY-MM-DD&streams=` | `GET /api/v1/packs/preview`, `GET /api/v1/streams` | Period pack preview (UJ-4, F-WEB-04, ADR-0012 slice 1). Form: first and last day (UTC, both included) and stream checkboxes (none ticked = every stream; a text field when the stream list is unavailable). The days are sent as `from=<first>T00:00:00Z&to=<day after last>T00:00:00Z`, both inclusive as in `emctl bundle`, so consecutive periods leave no instant uncovered (`src/lib/period.ts`). Shows the statement that failing, INCONCLUSIVE and flaky runs cannot be excluded and that only the period and streams narrow the pack; totals; blockers (`role="alert"`); the `emctl bundle` and `emverify` commands with Copy buttons (the result, "Copied." or "Copy failed", is announced in a `role="status"`) and the variables they use; every run with a verdict badge, a flaky badge and "Included, cannot be excluded" (lock icon and text) for every run that did not pass or is flaky; no checkbox or button in the run list; per-stream counts (a stream with no run is listed), gaps, drift events, open issues at the period end, plan versions, configuration fingerprints, the limitations registry version and hash. |
| `/keys` | `GET /api/v1/keys/history`, `GET /api/v1/keys/history.jsonl` | Signing keys (F-EVD-10, ADR-0007): the server's check of the publisher key history it verifies packs with (verified / integrity only / does not verify / none, with the reason, where the history and its trust come from, the file's SHA-256, the event count and head), every key (status as of the last event, added / retired / compromised-since times, public key) and every signed event (type, key, signer, RFC 3161 time, reason, whether it counted, payload SHA-256), a download of the exact `history.jsonl`, and the `emverify --key-history` command. Nothing is shown of a history that does not verify. |
| `/alerts?state=&q=&sort=` | `GET /api/v1/alerts/deliveries` | Alert delivery history (PRD FR-ALR-03, ALERTS.md §2), read only. Totals by state over the whole history (tiles); a state filter (delivered, pending, failed; "Apply filter"); a table of deliveries (search, sort, columns, CSV export), newest last attempt first: state badge (text + icon), delivery ID linking to the detail page, destination kind and host, alert kind and ledger entry, attempts, first and last attempt (UTC), last outcome with HTTP status, error class and redacted error. Says when the store has no delivery history (`recorded: false`), when more deliveries match than the server's default limit of 100 (`truncated`), and how many history lines could not be read. A 403 (the route needs `alerts:admin`; a server without sign-in grants `read` only) is shown as "This page needs the alerts:admin permission", with the server's detail and `emctl alerts history` as the alternative; no redirect. |
| `/alerts/:deliveryId` | `GET /api/v1/alerts/deliveries?deliveryId=` | One delivery: state, destination, alert, attempts, first and last attempt, and every attempt oldest first (time, destination kind and host, attempt number, outcome with its meaning, HTTP status, error class, redacted error, retry wait or `notBefore`), plus the `emctl alerts redeliver` command for it. 404 (unknown delivery) and 403 are shown as on the list page. |
| `/changes?candidates=true&source=&before=&limit=&q=` | `GET /api/v1/changes` | Provider change log, drift candidates, spec diffs, `nextBefore` paging, page size. Search within the loaded entries (`q`, not sent to the server) and CSV export of the entries shown. A 404 means "no change watcher configured". Links to `/api/v1/feed.atom`. |
| `/admin` | `GET /api/v1/me`, `/api/v1/grants`, `/api/v1/alerts/routes`, `/api/v1/admin/roles` | Administration (F-WEB-06, Settings → Administration): one section per area, each shown only with its permission (`auditors:grant` grants, `alerts:admin` alert routes, `read` signing keys link, `audit:read` audit log link and export download, `users:admin` the read-only roles view: people and each role's permissions). The navigation entry needs any of them. A role with none is told so. The server checks every permission again. |
| `/admin/alert-routes` | `GET`/`POST /api/v1/alerts/routes`, `PUT`/`DELETE /api/v1/alerts/routes/{name}`, `POST …/{name}/test` | Alert routes (F-WEB-05, needs `alerts:admin`): a table of routes (filter in words, destination: webhook URL as `…last4` and fingerprint only, chat format and URL variable, email recipients); New route / Edit forms with labelled fields, fieldsets and hints tied by `aria-describedby` (name fixed after creation; the webhook URL is write-only, left empty to keep it); edits and deletes send `If-Match` with the route's `etag` and a stale edit (412) is explained; Delete and Send test ask in a dialog first; the test result is announced (`role="status"`). A server without `--alert-routes` says so. |
| `/admin/grants` | `GET`/`POST /api/v1/grants`, `POST /api/v1/grants/{name}/revoke` | Auditor grants (F-ADM-08, needs `auditors:grant`): status badges, holder (subject, email or the token's hash prefix), runs linked to their pages, audit log access, created / expires / revoked; New grant form (token, subject or email; runs; days to expiry; audit log); a new grant token is shown once in a dialog with a Copy button and never again; Revoke asks first. |
| `/help` | none | Getting started: the usual path through the app, a glossary of the terms it uses (`src/lib/glossary.ts`, the same text as the inline `?` help buttons), keyboard and search tips, and what the results are and are not. Static; open to every caller, an External Auditor included. |
| `/settings` | none | Preferences kept in this browser only (see "User control"): theme, table density, motion, time display (UTC or the browser's zone with its offset), default page size, auto-refresh, single-key shortcuts, saved views; "Reset to defaults". Open to every caller. |

## Honest-data rules (enforced in code and tests)

- **An error always replaces data.** `QueryView` renders the problem document whenever a query is in
  error, even if TanStack Query still holds older data.
- **No data from before the page was opened.** `QueryView` waits for `isFetchedAfterMount`, so cached
  responses are never shown while the page's own request is in flight.
- **`503 ledger-unverified` drops every cached ledger response** (`createQueryClient`, `QueryCache.onError`)
  and is shown as a prominent `role="alert"`: "The drift ledger does not verify. No data is shown."
- **Paged lists never end silently.** A list says how many items it shows and keeps "Load more"
  until the server answers with `nextCursor: null`. When the next page is refused with
  `409 ledger-changed` (the ledger was replaced or rebuilt, or, for drift issues, grew between pages),
  the pages loaded so far are hidden and the list can be loaded again from the first page.
- Problem documents (RFC 9457) are shown with status, type, title and the server's detail. Problems
  are not retried; only network failures are (twice).
- Timestamps are shown in UTC with an explicit zone; Settings can show them in the browser's time zone,
  always with the UTC offset written out and the UTC time in the tooltip. CSV exports keep the API's UTC
  timestamps. Hashes and IDs are shown in full.
- Search, sort and CSV export work on the rows the server returned for the page, and the page says
  so ("3 of 50 loaded runs match"); they never stand in for the server's filters. The Runs search
  is the exception: it is sent to the server (`q`), which searches every run, and the page says that
  instead.
- External links from the change log are rendered only for `http:`/`https:` URLs.
- Wording rules (CLAUDE.md rule 6) are checked by `src/wording.test.ts`.

## Authentication (when emserver enables it)

Backend-for-frontend: emserver runs the OIDC login and keeps an opaque HttpOnly session cookie. The
app never sees a token (`src/lib/auth.ts`).

- Any API call answering **401** (problem type `unauthenticated`) sends the whole window to
  `/auth/login?next=<path+search>`, once per page load, and not again within 30 s of the previous
  redirect (a timestamp in `sessionStorage`), so a server that keeps refusing shows the problem
  instead of looping. `/api/v1/me` answering 401 is not redirected.
- The header shows the signed-in person from `GET /api/v1/me` (email, else name, else subject)
  and a Sign out button (`POST /auth/logout`, same origin, then `/`). It shows nothing when `/me`
  answers `{"method":"none"}` (no authentication on the server), `{"method":"token"}`, 404 or 401.
- The dev and preview servers proxy `/auth` as well as `/api`.
- **Downloads** (evidence pack ZIP, report PDFs) are plain same-origin `<a href download>` links,
  never fetched by the app: the browser sends the session cookie itself (SameSite=Lax, same
  origin), the CSP below does not govern downloads, and the dev/preview proxy covers them under
  `/api`. The server re-verifies the pack on each download; if the session has expired or the pack
  no longer verifies, the server answers with a problem document (401 or 409) instead of the file,
  and the app's login redirect does not apply to it.

## Code splitting

Every page is its own chunk (`src/router.tsx`, `lazyRouteComponent` from the router: a dynamic
`import()`, no extra dependency), fetched the first time the page is opened. The entry chunk that
`index.html` loads holds the shell (layout, navigation, command palette), React, TanStack Query and
Router and the API client: about 397 kB minified (125 kB gzip) instead of 560 kB for everything.
The router loads a page's chunk before rendering it, so a navigation shows the new page whole and
focus still moves to its heading; if the chunk takes longer than 200 ms, the page skeleton
(`RoutePending`, the same bars as a page's loading state) is shown for at least 300 ms. A chunk
that no longer exists (emserver upgraded while a tab was open: emserver answers 404 for an unknown
asset) makes the router reload the page once. "Not found" stays in the entry chunk.
`npm run check:bundle` fails when the entry chunk exceeds 500 kB or a page is no longer split off.
Chunks are same-origin files under `/assets/`, so the CSP below is unchanged.

## Security

- Same-origin relative URLs only (`/api/v1/...`), `credentials: same-origin`, `redirect: error`.
- No inline scripts, no inline styles (ESLint forbids `style=` and `dangerouslySetInnerHTML`), no
  `eval`, no third-party CDNs, fonts or analytics. The theme is applied before first paint by
  `public/theme-init.js`, an external file, because the CSP forbids inline scripts.
- `localStorage` holds only display preferences: `em-theme` (theme), `em-prefs` (density, motion, time
  display, page size, auto-refresh, shortcuts, sidebar collapsed), `em-views` (saved views: page path,
  name and URL search parameters) and `em-columns` (hidden columns per table); every value is
  validated on read. The time of the last login redirect (loop guard) is in `sessionStorage`. Nothing
  sensitive is stored, and nothing of it is sent to the server.
- The production bundle runs under this policy (`vite preview` sends it; checked with Playwright,
  zero violations):
  `default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self'; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'`

## User control

No UI framework or new dependency was added for this; the pieces are small modules over React and
TanStack Router/Query (stores via `useSyncExternalStore`, no providers).

- **App shell** (`src/components/Layout.tsx`): sidebar with grouped navigation and icons
  (`src/lib/nav.ts`, shared by the sidebar, breadcrumbs, command palette and `g` shortcuts),
  collapsible to icons and remembered; a drawer under 1024 px (focus moved in and back, the page
  `inert`, Escape closes it); a top bar with breadcrumbs, the organisation name or switcher
  (ADR-0018), "Search or jump to…" (Ctrl/Cmd+K), Refresh with the last-updated time and optional
  auto-refresh, keyboard shortcuts (`?`), theme and the signed-in user.
- **Command palette** (`CommandPalette.tsx`): pages, actions, streams, the latest 200 runs, drift
  issues, a pasted run ID or ISO week; a native modal `<dialog>` with a combobox and listbox.
- **Keyboard shortcuts** (`src/lib/shortcuts.ts`): Ctrl/Cmd+K, `?`, `/` (search the page), `r`
  (refresh), `[` (sidebar), `g` then a page key. Single-key shortcuts can be turned off in Settings
  (WCAG 2.1.4) and never fire while typing or inside a dialog.
- **Tables** (`DataTable.tsx`): search over the loaded rows, sortable headers (`aria-sort`; ascending,
  descending, off), column chooser (remembered per table), CSV export of exactly the rows and
  columns on screen (`src/lib/csv.ts`: RFC 4180, UTF-8 BOM, a leading `=`, `+`, `-`, `@`, tab or CR is
  prefixed with `'` so no field runs as a spreadsheet formula), a toast confirming the file name.
  Lists longer than 200 rows are **windowed** (FR-WEB-07; `src/lib/virtual.ts`, no dependency):
  only the rows in view plus 12 above and below are in the DOM, spacer rows stand for the rest (their
  height set through the CSSOM, not a `style` attribute, so the CSP's `style-src 'self'` holds), the
  table scrolls inside a focusable region (70 % of the viewport high) with a sticky header, and
  `aria-rowcount` / `aria-rowindex` give screen readers the full size and each row's position. Tab
  and Shift+Tab at the edge of the drawn rows draw and focus the next or previous row; a focused row
  stays drawn; printing draws every row. Search, sort and CSV export always cover all rows.
- **URL state** (`src/lib/listParams.ts`): filters, search, sort, page size and ticked runs live in the
  URL (validated per route in `src/router.tsx`), so a reload, the back button or a shared link
  restores them. **Saved views** (`ListControls.tsx`, `src/lib/views.ts`) store a page's URL
  parameters under a name.
- **Copy buttons** next to run IDs and hashes (`CopyButton.tsx`, `Hash.tsx`), announced by a toast.
- **Help**: `/help` (Getting started) and `HelpTip` toggletips next to technical terms.
- **Loading and errors**: placeholder bars with a "Loading …" status; errors keep the problem
  document and add "Try again" and, when the server sends `X-Request-Id`, the request ID (the
  server sends none today).

## Accessibility (WCAG 2.2 AA target)

Landmarks (banner, main navigation, main, contentinfo), a skip link, focus moved to the page `h1`
after client-side navigation, visible 3 px focus outlines, keyboard-focusable scroll regions for wide
tables, `th scope`, table captions, form labels, filter forms with an explicit "Apply" button (no
change of context on input). Verdicts and statuses always carry text and an icon with a distinct
shape; colour is never the only signal. Colour tokens (`src/index.css`) are checked with axe-core
in Chromium by the E2E tests on every page in the light theme and on the Overview, Compare,
Settings and Getting started pages in the dark theme, and with the command palette, the mobile
drawer and an inline help panel open (no serious or critical violation, contrast included);
unit tests run axe-core in jsdom (contrast disabled there because jsdom cannot compute colours).

## Commands

```
npm ci
npm run dev          # http://127.0.0.1:5173, proxies /api to http://127.0.0.1:8080 (EM_API_TARGET overrides)
npm run build        # tsc -b, then vite build -> ../internal/webui/dist (embedded by emserver)
npm run preview      # serves that build on 127.0.0.1:4173 with the production CSP, proxies /api
npm run typecheck
npm run lint
npm test             # Vitest + Testing Library + axe-core (jsdom)
npm run gen:api      # regenerate src/api/schema.d.ts from ../internal/api/openapi.yaml
npm run check:api    # fails if src/api/schema.d.ts is stale (run in CI)
npm run check:bundle # after a build: the entry chunk is within its 500 kB budget and pages are split off
npm run check        # all of the above
../scripts/e2e.sh    # browser E2E tests against a real emserver (see "E2E tests"; = make e2e)
```

Run against a real store: `emserver --store DIR [--watch-dir DIR]` (listens on 127.0.0.1:8080), then
`npm run dev`. For production, `make build-full` (repository root) builds the app into
`internal/webui/dist` and compiles `emserver` with `-tags webui`, which embeds it and serves it at
`/` (`index.html` for the app's own routes, the CSP above; see `docs/architecture/API.md`, "Web
app"). In dev, sign-out through the Vite proxy is refused by the server's Origin check (the
browser's origin is :5173); test sign-out against the embedded build.

## E2E tests (browser, real server)

`make e2e` (repository root) or `scripts/e2e.sh [-- PLAYWRIGHT ARGS]` runs the Playwright tests in
`e2e/` against the real `emserver` with this app embedded (`-tags webui`), in Chromium:

1. builds the app and `emctl`, `emserver` and `emverify`;
2. writes a simulated run store with fixed scheduler clocks (`emctl schedule --once --now`,
   SIMULATED provider only, no network): daily runs of three streams (`sim/chat`, `sim/files`,
   `sim/mail`) on 2026-12-09..16 with one missed day (a gap slot per stream on 2026-12-11), a chat
   drift that is suspected, confirmed and resolved (three FAIL runs), and a mail drift that is still
   open (FAIL, suspected); plus a change watcher directory polled from a local feed (two simulated
   provider changes, one a drift candidate, linked to the chat drift issue); and the public
   methodology, limitations and key history pages (`emctl public --key-history`, with the store's
   root key and development TSA root), which `public.spec.ts` opens from disk;
3. starts `emserver` on a free loopback port with no authentication (read permission only), and a
   second `emserver` over the same store with only an External Auditor grants file
   (`--auditor-grants`; `emctl grants new --token` grants the ledger's first run), further servers
   for the audit log and two organisations, a server over the same store that generates period
   packs (ADR-0024: `--pack-key` with the store's file key, `--api-tokens` with one token scoped
   `read` + `pack:generate`), one with SAML sign-in (ADR-0025) whose identity provider is
   `emtestidp` (a test IdP built from `internal/samlsp/samltest/emtestidp`, never a release
   binary) on `http://localhost`, while that `emserver` is on `http://127.0.0.1` (so the IdP's
   POST to the ACS is cross-site), and an admin server (ADR-0023) with an API token holding `read`
   and `alerts:admin`, an alert routes file, plain-http webhooks to loopback allowed, an audit log
   file and a local webhook receiver that checks each delivery's HMAC signature; runs
   `npx playwright test --trace off` and always stops every server.

Run timestamps come from the machine's clock (only the scheduler clock is fixed), so the tests read
dates and run IDs from the API. No sleeps: every wait is on a locator or an event.
`EM_E2E_KEEP=1` keeps the work directory (store, binaries, server log). The browser is Chromium
for the pinned Playwright version: the pre-installed one where `PLAYWRIGHT_BROWSERS_PATH` holds it,
else `npx playwright install chromium` once. `playwright.config.ts` refuses to run without the
server address the script sets (`EM_E2E_BASE_URL`).

| Spec | PRD | What it checks |
|---|---|---|
| `overview.spec.ts` | FR-WEB-01 | Matrix: one row per provider, a column per evidence type, every cell with status text and an `aria-hidden` icon, last run, last PASS, open drift issues and gap slots with working links; the seeded results (chat, files PASS; mail FAIL with 1 open issue); PASS and FAIL icons differ in shape and the words remain under forced colours; axe-core (WCAG 2.0–2.2 A/AA, contrast included): no serious or critical violation. |
| `runs.spec.ts` | FR-WEB-03 | Run list and filters (verdict, stream, clear); run detail; **"Download evidence pack (ZIP)" → `emverify --key --tsa-root` on the downloaded file passes**, and a copy with one changed byte fails; report PDF download. |
| `compare.spec.ts` | FR-EVD-04 | Tick a chat and a mail run on the Runs page, "Compare selected runs": focus on the heading, "Configuration changed", every component row with its result and both hashes as the API reports them, the fixture values side by side, axe in light and dark, "Swap A and B"; two runs of one stream entered from the keyboard: "Same configuration"; "Compare with another run" from a run page; a malformed run ID is reported next to its field. |
| `drift.spec.ts` | FR-WEB-02 | From the Overview to a Change Event (JSON) download in 3 clicks; **from the Overview to the raw provider JSON in 3 clicks** (open mail issue → the issue → "Show raw provider JSON": request row with the allow-list path template, the raw item as text, axe); a confirmed and resolved issue: what changed, runs compared, affected items, before/after with "removed:"/"added:" text, recorded request, configuration fingerprint, the linked provider change, state history, Change Event (HTML) download. |
| `packs.spec.ts` | FR-WEB-04 | Preview lists every run; every FAIL run is marked "Included, cannot be excluded"; no checkbox, switch or button in the run list; **an attempt to exclude a FAIL run is refused**: an `exclude` URL parameter is ignored by the app (the run stays) and the API answers 400 with "There is no parameter that excludes a run" (FR-EVD-07); narrowing by stream is stated. |
| `tables.spec.ts` | FR-WEB-07 | A 10,000-gap list (answered by `page.route`, so the size does not depend on the store): `aria-rowcount` 10,001, fewer than 200 rows in the DOM, the first row's `aria-rowindex` 2, scroll to the end draws row 10,000 promptly (timing recorded as an annotation, must be under 2 s), the spacers make the scroll height about 10,000 rows, Home / End in the focused region, the header stays visible, no console error or CSP report, Export CSV holds all 10,000 rows, search filters all rows, axe. |
| `keys.spec.ts` | F-EVD-10 | The signing-keys page against the store's emctl key history: "Verified by the server", the root key (active) and its event, the download of `history.jsonl` is byte-identical to `<store>/keys/history.jsonl` and its SHA-256 is the one the API reports; axe. |
| `pages.spec.ts` | | Gaps (3 missed slots, reason in words); Weekly Drift Report for the week of the runs (status text and icon per stream, rules, PDF download); provider changes (candidate flag, filter, external links in a new tab); alert deliveries answer 403 on a server without sign-in and the page explains `alerts:admin`. |
| `public.spec.ts` | F-WEB-08, F-EVD-10 | The public methodology, known-limitations and publisher key history pages (static files from `emctl public`, ADR-0016, opened from disk): one h1, scope note, navigation between them, no console or CSP errors, the style applied under the page's own CSP, axe in light and dark, skip link and visible focus, the methodology contents list, a source link with an access date for every limitation and provider cap, and on `keys.html` the store's key and event with the published `history.jsonl` byte-identical to the store's. |
| `generate.spec.ts` | FR-WEB-04 (ADR-0012 slice 2, ADR-0024) | With a token holding `pack:generate`: preview a period, "Generate pack", the job finishes and the page shows the `Download bundle_….zip` link and the exact `emverify` command (axe); **the downloaded ZIP verifies with `emverify --key --tsa-root`**; a request with a stale `If-Match` answers 412. |
| `auditor.spec.ts` | F-ADM-08, FR-ADM-05 (part) | A browser sending the grant token sees "Your auditor access" with the granted run and no main navigation (axe); the run page opens and the pack fetched with the token **verifies with `emverify`**; another run shows the 403 explanation; over the API the granted run's detail, report and pack answer 200, another run, the run list, the streams and the feed 403; without the token 401. The browser sends the token as a header (a real auditor browser uses a session cookie; OIDC is not exercised here). |
| `admin.spec.ts` | F-WEB-05, F-WEB-06, FR-API-04 (part) | With an `alerts:admin` API token: the Administration area shows the Alert routes and Signing keys sections and hides Auditor grants and Roles, whose endpoints answer 403 to the token (axe); on the Alert routes page a webhook route is created from the form, test-sent after the confirmation dialog (the receiver gets a test alert whose HMAC signature verifies), edited (`If-Match`) and deleted after confirmation; the route's webhook URL is never shown in full; the server's audit log holds `alerts.route-create`, `-test`, `-update` and `-delete` for `alert-route:e2e-hook` by `token:e2e-admin` with before/after hashes and never the URL. Grants and the roles view need a signed-in Owner (no IdP here): covered by unit and Go tests. |
| `saml.spec.ts` | F-ADM-02, FR-ADM-01 (SAML part) | A data page without a session goes to the sign-in page (no navigation, axe), "Sign in with SSO (SAML)" → the test IdP (which checked the signed AuthnRequest) → "Sign in as alice@example.com" → back on the requested page, signed in as Owner; `/me` shows the `saml:` subject, email and name from the assertion's attributes; the session cookie is `__Host-`, HttpOnly, Secure, SameSite=Lax and the single-use SAML cookie is gone; Settings shows the SP metadata URL and ACS read only; sign-out ends the session. An unsigned assertion is refused (400 "Sign-in failed", no session cookie), and the audit log holds the refusal with reason `unsigned` and the later successful sign-in. API calls go through the page's fetch: Chromium sends `Secure` cookies to `http://127.0.0.1` (a potentially trustworthy origin), Playwright's request API does not. |
| `shell.spec.ts` | FR-WEB-07 (part) | Command palette (Ctrl+K, part of a run ID, Enter opens the run, focus on the heading, Escape returns focus); `?` shortcuts and `g d`; the sidebar collapses and stays collapsed after a reload; on a 390 x 844 phone the navigation is a drawer (opened, page inert, Escape, focus back, a link closes it); Getting started and an inline help toggletip from the keyboard, axe in light and dark. |
| `control.spec.ts` | | Runs: verdict filter, search, sort and two ticked runs survive a reload; Export CSV downloads exactly the rows on screen (header and run IDs checked against the API); Settings: dark theme, compact density and local time kept across a reload, local times show their offset, Reset to defaults; a saved view of the Drift page reopened from Settings. |
| `a11y.spec.ts`, `keyboard.spec.ts` | FR-WEB-07 (part) | Dark theme chosen, kept across reload, axe in dark; system theme follows the browser; skip link; every main navigation link (Getting started and Settings included) reached with Tab in order, visible focus outline, Enter opens it and focus moves to the page heading; keyboard-only journeys UJ-1→UJ-2 (to the Change Event download), the main path Overview → Runs → run detail → drift issue (from "Drift recorded by this run") → raw provider JSON, UJ-3 (filter, open run, pack download), UJ-4 (type the period, preview). |

Not covered by E2E, because the product does not have it yet: FR-WEB-02's "from an alert link"
(alerts carry no link to the web app; the test starts from the Overview), the Auditor grants and
Roles sections of FR-WEB-06 (they need a signed-in Owner or Admin; API tokens cannot hold
`auditors:grant` or `users:admin`), FR-ADM-01's OpenID Connect part (login E2E with a test IdP
and MFA: emserver's OIDC is not exercised here; SAML is, in `saml.spec.ts`) and the UJ-5 keyboard
journey. The 403 page is tested only for the no-sign-in server; a delivery list needs
an `alerts:admin` caller (OIDC or API token), which these tests do not set up.

## Dependencies (exact versions, `package-lock.json` committed)

Runtime (bundled):

| Package | Version | Why |
|---|---|---|
| react, react-dom | 19.3.1 | UI library (ADR-0005). |
| @tanstack/react-query | 5.108.7 | Server state: request de-duplication, refetch on focus, cache control used to enforce the honest-data rules. |
| @tanstack/react-router | 1.171.0 | Type-safe routes and search params (ADR-0005). Code-based routes, no router plugin or codegen. |

Development only:

| Package | Version | Why |
|---|---|---|
| vite | 8.4.4 | Dev server with `/api` proxy, production bundler. |
| @vitejs/plugin-react | 6.3.1 | JSX transform and fast refresh for Vite. |
| typescript | 5.9.3 | Strict type checking. 5.x because openapi-typescript and typescript-eslint support `<6.1`/`^5`. |
| tailwindcss, @tailwindcss/vite | 4.3.5 | Utility CSS compiled at build time into one static stylesheet; tokens are CSS variables. |
| openapi-typescript | 7.13.0 | Generates `src/api/schema.d.ts` from the OpenAPI contract so UI and API cannot drift. |
| vitest | 5.1.2 | Unit test runner (shares the Vite config). |
| jsdom | 31.3.0 | DOM for unit tests. |
| @testing-library/react, @testing-library/dom | 16.3.3, 10.4.2 | Render and query components the way users do (roles, labels). `dom` is a required peer. |
| @testing-library/jest-dom | 8.0.0 | Readable DOM assertions (`toBeInTheDocument`, `toHaveAttribute`). |
| axe-core | 4.14.1 | Accessibility rules in unit tests (and in the E2E tests, through @axe-core/playwright). |
| @playwright/test, playwright-core | 1.63.0 | E2E test runner and browser automation (`e2e/`). `playwright-core` is listed so @axe-core/playwright's peer resolves to the same copy. Browsers are not downloaded by `npm ci`. |
| @axe-core/playwright | 4.14.1 | Runs axe-core in the E2E tests' real browser, where colour contrast can be computed. |
| eslint, @eslint/js, typescript-eslint, eslint-plugin-react-hooks | 10.17.0, 10.0.1, 8.76.0, 7.1.1 | Lint, including CSP rules (no inline styles, no eval) and hook correctness. |
| @types/node, @types/react, @types/react-dom | 22.20.8, 19.3.4, 19.3.0 | Types (Node types only for config, scripts and tests). |

Not used: Radix UI. This slice needs no dialogs, menus or popovers; native `select`, `details`,
links and buttons cover every control accessibly. Add Radix primitives (copied shadcn-style) when a
component needs one.

## Known API gaps (not worked around)

- The provider × evidence-type matrix is grouped from the stream string `provider/evidenceType/fixture/recipe`
  on the client; the API has no "completeness / meaning / structure" breakdown per stream (UJ-1 step 2), no
  per-cell drift state other than the count of open issues (the Drift page shows each issue's state), and no
  filter on several streams, so a cell whose open issues or gaps span several streams links to the unfiltered
  Drift or Gaps page. Rows list only providers the ledger records; the matrix has no list of expected
  provider and evidence-type combinations. UJ-1 step 4 (filters, "affects my subscriptions only") is not
  built.
- Raw provider JSON is shown only for an item found in its captured page by its provider ID (the
  first object whose `id` member equals it, or for a Slack message ID `<channel>/<ts>` the `ts`
  member; see `docs/architecture/API.md`, "Raw provider JSON"); an item collected by a request
  whose page was not captured, or a page over 16 MiB or an item over 1 MiB, is stated, not shown.
  Page tokens are shown only as SHA-256 (see `docs/architecture/API.md`, "Raw provider JSON").
- Period packs are generated on the server from the Packs page ("Generate pack", ADR-0024) only
  when `emserver` has a pack key (`--pack-key` or `--kms-key`) and the user holds `pack:generate`;
  otherwise the page shows the `emctl bundle` commands to run on a machine that holds the signing
  key. Run packs download as ZIP; `emverify` verifies the ZIP directly or the unzipped directory.
- The pack preview does not show the clause map or the customer requirement profile (UJ-4 steps 2–3):
  the API has neither yet.
- `Change.link` from external feeds is not validated server-side; the app only renders http(s) links.
