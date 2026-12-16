# EvidenceMesh web app (M7, first slice)

A read-only single-page app over the EvidenceMesh API v1 (`internal/api/openapi.yaml`,
`docs/architecture/API.md`). It shows exactly what the API returns: test results, drift detected,
gaps, published ledger heads and provider changes. It never computes a verdict and never shows data
the server did not serve on the current page visit. Stack decision: ADR-0005.

## Pages

| Route | API | What it shows |
|---|---|---|
| `/` | `GET /api/v1/streams`, `GET /api/v1/heads` | Totals; the provider × evidence-type matrix (FR-WEB-01, UJ-1; `src/lib/matrix.ts`): rows are providers, columns evidence types, grouped from the stream names `provider/evidenceType/fixture/recipe`; each cell shows the most severe latest verdict of its streams as text and icon, the last run and the last PASS (the oldest of the streams' latest PASS, so every stream passed at or after it) with links, open drift issues and gap slots with links to the filtered Drift and Gaps pages; a combination without a test stream, or with no run, says "not tested"; the status rules are printed under the table. Per-stream verdict counts, last run, open drift issues, gap slots; the verified ledger state; published ledger heads and whether the served ledger contains each (`consistent: false` is shown as an alert). |
| `/runs?stream=&verdict=&cursor=` | `GET /api/v1/runs` | Runs newest first, filters, cursor paging ("Next page", "First page"). |
| `/runs/:runId` | `GET /api/v1/runs/{runId}` | Ledger verdict vs the verifier's recomputed verdict, all verifier checks, pack state, trust sources, signed manifest summary, link to the HTML report (`/api/v1/runs/{runId}/report`, new tab, never framed). When the pack verifies: "Download report (PDF)" (`/api/v1/runs/{runId}/report.pdf`) and "Download evidence pack (ZIP)" (`/api/v1/runs/{runId}/pack`), plain `<a href download>` links, and the `emverify` command for the unzipped pack. |
| `/drift?status=&stream=` | `GET /api/v1/drift/issues`, `GET /api/v1/drift/events` | Issues (default `open`) and status transitions, each a cursor-paged list with "Load more" (`useInfiniteQuery`). |
| `/drift/issue?stream=&signature=` | `GET /api/v1/drift/issues/detail` | One drift issue (UJ-2), linked from the Drift page's issues and events and the Weekly page's open issues. Header (status, rule, severity, class, error category, open since with its age at the time of the response, or resolved at; first/last seen; stream; signature). "What changed": the rule's catalogue text, the runs compared (baseline = last PASS before the issue first appeared, first and latest run that saw it) with each pack's state, the findings and the affected items. "Before / after": each item's canonical record side by side as a line diff of key-sorted JSON (`src/lib/diff.ts`, LCS, no dependency); changed lines carry `-`/`+` as text and "removed:"/"added:" for screen readers, never colour alone; the recorded request of each side. "Our configuration": says plainly whether any fingerprint component changed between baseline and first failing run, with the per-component hashes. "State history": the issue's transitions. Anything the server could not back (no baseline, a pack that does not verify, no item key) is stated, not filled in. |
| `/gaps?stream=` | `GET /api/v1/gaps` | Scheduled slots with no run, with the reason in words; cursor-paged with "Load more". |
| `/weekly?week=YYYY-Www` | `GET /api/v1/weekly` | Weekly Drift Report: week picker (previous / next started week / last complete week, the server's default), summary tiles, per-stream status (text + icon), provider changes flagged as drift candidates, the note and `statusRules` verbatim, link to `/api/v1/weekly/report?week=` (new tab), "Download PDF" (`/api/v1/weekly/report.pdf?week=`, `<a href download>`). |
| `/packs?from=YYYY-MM-DD&to=YYYY-MM-DD&streams=` | `GET /api/v1/packs/preview`, `GET /api/v1/streams` | Period pack preview (UJ-4, F-WEB-04, ADR-0012 slice 1). Form: first and last day (UTC, both included) and stream checkboxes (none ticked = every stream; a text field when the stream list is unavailable). The days are sent as `from=<first>T00:00:00Z&to=<day after last>T00:00:00Z`, both inclusive as in `emctl bundle`, so consecutive periods leave no instant uncovered (`src/lib/period.ts`). Shows the statement that failing, INCONCLUSIVE and flaky runs cannot be excluded and that only the period and streams narrow the pack; totals; blockers (`role="alert"`); the `emctl bundle` and `emverify` commands with Copy buttons (the result, "Copied." or "Copy failed", is announced in a `role="status"`) and the variables they use; every run with a verdict badge, a flaky badge and "Included, cannot be excluded" (lock icon and text) for every run that did not pass or is flaky; no checkbox or button in the run list; per-stream counts (a stream with no run is listed), gaps, drift events, open issues at the period end, plan versions, configuration fingerprints, the limitations registry version and hash. |
| `/alerts?state=` | `GET /api/v1/alerts/deliveries` | Alert delivery history (PRD FR-ALR-03, ALERTS.md §2), read only. Totals by state over the whole history (tiles); a state filter (delivered, pending, failed; "Apply filter"); a table of deliveries, newest last attempt first: state badge (text + icon), delivery ID linking to the detail page, destination kind and host, alert kind and ledger entry, attempts, first and last attempt (UTC), last outcome with HTTP status, error class and redacted error. Says when the store has no delivery history (`recorded: false`), when more deliveries match than the server's default limit of 100 (`truncated`), and how many history lines could not be read. A 403 (the route needs `alerts:admin`; a server without sign-in grants `read` only) is shown as "This page needs the alerts:admin permission", with the server's detail and `emctl alerts history` as the alternative; no redirect. |
| `/alerts/:deliveryId` | `GET /api/v1/alerts/deliveries?deliveryId=` | One delivery: state, destination, alert, attempts, first and last attempt, and every attempt oldest first (time, destination kind and host, attempt number, outcome with its meaning, HTTP status, error class, redacted error, retry wait or `notBefore`), plus the `emctl alerts redeliver` command for it. 404 (unknown delivery) and 403 are shown as on the list page. |
| `/changes?candidates=true&source=&before=` | `GET /api/v1/changes` | Provider change log, drift candidates, spec diffs, `nextBefore` paging. A 404 means "no change watcher configured". Links to `/api/v1/feed.atom`. |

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
- Timestamps are shown in UTC with an explicit zone. Hashes and IDs are shown in full.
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

## Security

- Same-origin relative URLs only (`/api/v1/...`), `credentials: same-origin`, `redirect: error`.
- No inline scripts, no inline styles (ESLint forbids `style=` and `dangerouslySetInnerHTML`), no
  `eval`, no third-party CDNs, fonts or analytics. The theme is applied before first paint by
  `public/theme-init.js`, an external file, because the CSP forbids inline scripts.
- Only the theme preference (`em-theme`) is stored in `localStorage`; the time of the last login
  redirect (loop guard) in `sessionStorage`. Nothing sensitive is stored.
- The production bundle runs under this policy (`vite preview` sends it; checked with Playwright,
  zero violations):
  `default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self'; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'`

## Accessibility (WCAG 2.2 AA target)

Landmarks (banner, main navigation, main, contentinfo), a skip link, focus moved to the page `h1`
after client-side navigation, visible 3 px focus outlines, keyboard-focusable scroll regions for wide
tables, `th scope`, table captions, form labels, filter forms with an explicit "Apply" button (no
change of context on input). Verdicts and statuses always carry text and an icon with a distinct
shape; colour is never the only signal. Colour tokens (`src/index.css`) were checked with axe-core
in Chromium in both themes (no contrast violations); unit tests run axe-core in jsdom (contrast
disabled there because jsdom cannot compute colours).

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
npm run check        # all of the above
```

Run against a real store: `emserver --store DIR [--watch-dir DIR]` (listens on 127.0.0.1:8080), then
`npm run dev`. For production, `make build-full` (repository root) builds the app into
`internal/webui/dist` and compiles `emserver` with `-tags webui`, which embeds it and serves it at
`/` (`index.html` for the app's own routes, the CSP above; see `docs/architecture/API.md`, "Web
app"). In dev, sign-out through the Vite proxy is refused by the server's Origin check (the
browser's origin is :5173); test sign-out against the embedded build.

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
| axe-core | 4.14.1 | Accessibility rules in unit tests (and in the Playwright screenshot check). |
| eslint, @eslint/js, typescript-eslint, eslint-plugin-react-hooks | 10.17.0, 10.0.1, 8.76.0, 7.1.1 | Lint, including CSP rules (no inline styles, no eval) and hook correctness. |
| @types/node, @types/react, @types/react-dom | 22.20.8, 19.3.4, 19.3.0 | Types (Node types only for config, scripts and tests). |

Not used: Radix UI. This slice needs no dialogs, menus or popovers; native `select`, `details`,
links and buttons cover every control accessibly. Add Radix primitives (copied shadcn-style) when a
component needs one. Playwright is not a dependency yet: the screenshot/CSP/axe check used the
machine's pre-installed Playwright; adding `@playwright/test` E2E is the next step (NFR-ACC-01).

## Known API gaps (not worked around)

- The provider × evidence-type matrix is grouped from the stream string `provider/evidenceType/fixture/recipe`
  on the client; the API has no "completeness / meaning / structure" breakdown per stream (UJ-1 step 2), no
  per-cell drift state other than the count of open issues (the Drift page shows each issue's state), and no
  filter on several streams, so a cell whose open issues or gaps span several streams links to the unfiltered
  Drift or Gaps page. Rows list only providers the ledger records; the matrix has no list of expected
  provider and evidence-type combinations. UJ-1 step 4 (filters, "affects my subscriptions only") is not
  built.
- The drift-issue detail shows canonical records, not raw provider JSON or page tokens (packs keep
  whole pages by hash; see `docs/architecture/API.md`, "Drift issue detail").
- No period-pack generation or download (UJ-4 steps 4–7): the Packs page is a read-only preview, and
  the pack is built with the `emctl bundle` command it shows, on a machine that holds the signing
  key (ADR-0012). Run packs download as ZIP; `emverify` verifies the ZIP directly or the unzipped directory.
- The pack preview does not show the clause map or the customer requirement profile (UJ-4 steps 2–3):
  the API has neither yet.
- `Change.link` from external feeds is not validated server-side; the app only renders http(s) links.
