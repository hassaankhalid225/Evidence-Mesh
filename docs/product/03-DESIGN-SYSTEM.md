# EvidenceMesh design system (web app and public pages)

Status: current for the web app in `web/` and the public methodology and limitations pages
(`internal/publicpages/page.css`). The tokens live in `web/src/index.css`; the public pages copy the
values of the tokens they use, and `TestTokensMatchWebApp` (`internal/publicpages/pages_test.go`)
fails when a copy differs.

## 1. Principles

1. **Calm and exact.** The people using EvidenceMesh are forensic and eDiscovery professionals
   reading test results that end up in method-validation records. The interface is restrained: one
   accent colour, neutral surfaces, no decoration that competes with the data, no marketing copy.
2. **Honest wording.** "Validation evidence", "drift detected", "test results". Never claims about a
   court, admissibility or a method being valid (`web/src/wording.test.ts` enforces the list).
3. **Never colour alone.** Every status carries a word and an icon whose shape differs per status
   (WCAG 1.4.1). Colour only reinforces.
4. **The user is in control.** Theme, density, time zone display, page size, motion, shortcuts,
   visible columns and saved views are the user's choice; filters live in the URL so a view can be
   shared and survives a reload. Preferences stay in the browser (`localStorage`), never on the
   server.
5. **Accessible by default.** WCAG 2.2 AA: contrast pairs below, visible 3 px focus outlines,
   keyboard operation of every control, targets of at least 24 by 24 px, focus moved to the page
   heading after navigation, reduced motion honoured.

## 2. Colour tokens

All tokens are CSS custom properties named `--em-*`, mapped to Tailwind colours (`bg-surface`,
`text-muted`, ...) in `@theme inline`. Values for the light theme, then the dark theme:

| Token | Light | Dark | Use |
|---|---|---|---|
| `--em-bg` | `#ffffff` | `#0f1623` | Cards, tables, inputs (content surfaces). |
| `--em-canvas` | `#f4f6f9` | `#0a0f18` | The page background behind cards. |
| `--em-surface` | `#f7f8fa` | `#141c2b` | Table headers, toolbars, hover rows. |
| `--em-surface-2` | `#eceff4` | `#1c2638` | Hover of buttons, skeletons, code chips. |
| `--em-fg` | `#0f172a` | `#e6eaf0` | Body text. |
| `--em-muted` | `#475569` | `#a3aec0` | Secondary text, labels, column headers. |
| `--em-border` | `#d5dbe3` | `#2a3548` | Dividers and card outlines (decorative). |
| `--em-border-strong` | `#64748b` | `#8592a6` | Input and button outlines (UI component boundary, ≥ 3:1). |
| `--em-accent` | `#1d4ed8` | `#93c5fd` | Links, primary buttons, the current page. |
| `--em-accent-fg` | `#ffffff` | `#0b0f17` | Text on the accent. |
| `--em-accent-soft` | `#e8efff` | `#18294a` | Selected rows and options. |
| `--em-focus` | `#1d4ed8` | `#93c5fd` | Focus outline. |
| `--em-nav-bg` | `#0f1e36` | `#070c15` | The navigation sidebar (dark in both themes). |
| `--em-nav-fg` / `--em-nav-muted` | `#e2e8f0` / `#9fb0c8` | same | Sidebar text and group labels. |
| `--em-nav-active-bg` / `--em-nav-hover` | `#1f3a68` / `#182b4b` | `#1a2e50` / `#121d31` | Current page and hover in the sidebar. |
| `--em-nav-focus` | `#93c5fd` | `#93c5fd` | Focus outline inside the sidebar. |

Status tokens (each a `-fg`, `-bg` and `-border`): `pass` (green), `warn` (amber), `fail` (red),
`info` (blue), `neutral` (grey); values in `web/src/index.css`.

### Checked contrast pairs (WCAG 2.2 AA)

Text pairs need 4.5:1, UI component boundaries and focus indicators 3:1. Computed with the WCAG
relative-luminance formula; the E2E tests also run axe-core (contrast included) on every page in
the light theme and on the Overview and Compare pages in the dark theme.

| Pair | Light | Dark |
|---|---|---|
| fg on bg / canvas / surface-2 | 17.9 / 16.5 / 15.5 | 15.0 / 15.9 / 12.6 |
| muted on bg / canvas / surface-2 | 7.6 / 7.0 / 6.6 | 8.1 / 8.6 / 6.8 |
| accent on bg / canvas / accent-soft | 6.7 / 6.2 / 5.8 | 10.0 / 10.6 / 8.0 |
| accent-fg on accent | 6.7 | 10.6 |
| nav-fg on nav-bg / nav-active-bg | 13.5 / 9.1 | 15.9 / 11.0 |
| nav-muted on nav-bg | 7.6 | 8.9 |
| border-strong on bg (UI) | 4.8 | 5.7 |
| focus on canvas (UI) / nav-focus on nav-bg (UI) | 6.2 / 9.3 | 10.6 / 10.9 |
| status fg on status bg (pass, warn, fail, info, neutral) | ≥ 8.0 each | ≥ 10.7 each |

## 3. Type, spacing, shape, elevation

- **Type:** the system UI font stack (`--font-sans`); `--font-mono` for IDs, hashes and commands
  (ligatures off, so `--` and `->` stay as typed). Scale (Tailwind): 12 (`text-xs`, labels and
  column headers, upper case for headers), 14 (`text-sm`, body of tables and forms), 16
  (`text-base`, section titles and summaries), 24 (`text-2xl`, page titles, semibold). Numbers in
  tables use tabular figures.
- **Spacing:** the 4 px Tailwind scale. Cards have 20 px padding; sections are separated by
  `--em-gap` (24 px, 16 px when compact).
- **Density:** `--em-cell-py` / `--em-cell-px` set the table cell padding: 10 / 12 px
  (comfortable, default) or 5 / 10 px (compact, `data-density="compact"` on `<html>`).
- **Radius:** `--em-radius-sm` 4 px (badges, chips), `--em-radius-md` 6 px (buttons, inputs),
  `--em-radius-lg` 10 px (cards, tables, dialogs).
- **Elevation:** `shadow-card` (cards and tables, barely visible), `shadow-pop` (menus, popovers,
  toasts), `shadow-modal` (dialogs and the mobile navigation drawer), over a `--em-backdrop` scrim.
- **Motion:** only short colour and opacity transitions, a slow pulse on loading skeletons and the
  drawer slide. All of it stops under `prefers-reduced-motion: reduce` or when Settings → Motion is
  "Reduce" (`data-motion="reduce"`).

## 4. Components (web/src/components)

| Component | Notes |
|---|---|
| App shell (`Layout`, `Sidebar`, `TopBar`) | Skip link; dark sidebar with grouped navigation and icons, collapsible to icons (remembered), a drawer under 1024 px; top bar with breadcrumbs, the organisation slot (`OrgSwitcher`: the organisation's name, or a switcher when the user belongs to several; ADR-0018), search, refresh with last-updated time and optional auto-refresh, theme and the signed-in user. |
| `CommandPalette` | Ctrl/Cmd+K: pages, streams, recent runs, drift issues and a typed run ID; a native modal `<dialog>` with a combobox and a listbox (`aria-activedescendant`). |
| `ShortcutsHelp` | `?`: every keyboard shortcut. Single-key shortcuts can be turned off in Settings (WCAG 2.1.4). |
| `PageHeader` | h1 (focus target after navigation), one-line summary, longer explanation, actions. |
| `Section` | A card with an h2, optional description, inline help and actions. |
| `Tiles`, `Fields` | Summary counts as cards (a border tone when a count needs attention, always with its label); key-value lists. |
| `DataTable` | Sortable column headers (`aria-sort`), search over the loaded rows, column show and hide (remembered per table), CSV export of the visible rows (RFC 4180, spreadsheet-formula guard), density-aware cells, row count. Search and sort live in the URL. Over 200 rows it is windowed: only the visible rows (plus 12) are drawn inside a focusable scroll region (70 % of the viewport, sticky header), with `aria-rowcount` / `aria-rowindex`, Tab and Shift+Tab drawing the next or previous row, all rows when printing, and search, sort and CSV over every row. |
| `RawJson` | Behind a "Show raw provider JSON" disclosure button (`aria-expanded`): the request metadata row per side, the provider's exact bytes as text in a focusable region or as a before / after line diff (`LineDiffTable`, `-` / `+` as text), and exact-byte downloads. Never rendered as markup. |
| `ListControls`, `Popover` | Page size (`Per page`) and saved views (named URL filter sets in this browser); a small disclosure panel closed with Escape. |
| `Badge`, `VerdictBadge`, `DriftStatusBadge` | Word plus icon, tone from the status tokens. |
| `Hash` + `CopyButton` | IDs and hashes in full (never shortened), with a copy button and a toast. |
| `HelpTip` | An accessible toggletip ("What is this?") for technical terms, from the shared glossary (`src/lib/glossary.ts`), reachable with Tab, closed with Escape. |
| `QueryView` | Loading skeleton with a "Loading …" status, the problem document with a Try again button and the request ID (`X-Request-Id`) when the server sends one, or the data. An error always replaces data. |
| `Empty` | What is not there and what to do next, with an optional action. |
| Settings and Getting started pages | Preferences kept in this browser only (theme, density, time zone, page size, auto-refresh, motion, shortcuts, saved views); the usual path through the app and the glossary. |
| `Toasts` | Short confirmations (copied, exported) in a polite live region; never the only place information appears. |

## 5. Print

Report-like pages (run detail, drift issue, compare, weekly report, period pack preview, signing keys) print
without the sidebar, top bar, toolbars and buttons, in light colours, with tables unclipped and the
URL printed after each external link (`@media print` in `web/src/index.css`).
