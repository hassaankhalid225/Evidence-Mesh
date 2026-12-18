// A list table the user controls: search over the loaded rows, sortable column headers, columns
// shown or hidden (remembered per table in this browser), CSV export of exactly the rows and
// columns on screen. Search and sort are kept in the URL by the page (shareable, survive a
// reload). Everything here works on the rows the page loaded: the server's own filters (stream,
// verdict, dates, page size) are applied by the page before the rows arrive. A page whose API
// searches (the runs list's q) passes `serverSearch`: the search text then goes to the server,
// which searches every record, and the table does not narrow the rows again.
//
// Long lists (more than VIRTUAL_THRESHOLD rows, e.g. 10,000) are windowed (PRD F-WEB-07,
// FR-WEB-07): only the rows near the scroll position are drawn, between two spacer rows, inside a
// scrolling region with a sticky header. Search, sort and Export CSV still use every row. The
// table carries aria-rowcount and each row aria-rowindex, so a screen reader announces "row 4,812
// of 10,001". Tab moves through the rows' links as if every row were drawn: at the last drawn row
// the next rows are drawn and focus moves on (and Shift+Tab backwards); the row holding focus
// stays drawn while the region scrolls. Printing draws every row.
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { setHiddenColumns, useHiddenColumns } from "../lib/columns";
import { csvFileName, downloadText, toCsv } from "../lib/csv";
import { formatSort, matchesQuery, nextSort, parseSort, sortRows, type SortValue } from "../lib/table";
import { toast } from "../lib/toast";
import { VIRTUAL_THRESHOLD, windowRange } from "../lib/virtual";
import { ColumnsIcon, DownloadIcon, SearchIcon, SortIcon } from "./icons";
import { Popover } from "./Popover";
import { Empty, td, th, toolButtonClass } from "./Page";

export interface Column<R> {
  id: string;
  /** Header text: column header, column chooser and CSV header. */
  header: string;
  /** What the header shows, when not just the text. */
  headerContent?: ReactNode;
  cell: (r: R) => ReactNode;
  /** The value used to sort, search and export. No value: not sortable, exported as "". */
  value?: (r: R) => SortValue;
  /** The CSV text when it differs from value. */
  csv?: (r: R) => string | number | null | undefined;
  numeric?: boolean;
  /** Always shown (the row's name); cannot be hidden. */
  rowHeader?: boolean;
  hiddenByDefault?: boolean;
  sortable?: boolean;
  /** false: a control column (a checkbox), left out of the CSV export. */
  exported?: boolean;
  /** Extra classes of the cells. */
  className?: string;
}

export interface TableControl {
  q: string | undefined;
  sort: string | undefined;
  setQ: (q: string | undefined) => void;
  setSort: (sort: string | undefined) => void;
}

/** A search field kept in step with the URL: typing updates it after a short pause. */
export function SearchField({
  value,
  onChange,
  label,
  placeholder,
}: {
  value: string | undefined;
  onChange: (v: string | undefined) => void;
  label: string;
  placeholder: string;
}) {
  const [text, setText] = useState(value ?? "");
  const [synced, setSynced] = useState(value);
  const timer = useRef<number | undefined>(undefined);
  // The URL changed from elsewhere (a saved view, "Clear"): show it.
  if (synced !== value) {
    setSynced(value);
    setText(value ?? "");
  }
  return (
    <label className="relative flex min-w-0 flex-1 items-center sm:max-w-sm">
      <span className="sr-only">{label}</span>
      <SearchIcon className="pointer-events-none absolute left-2.5 h-4 w-4 text-muted" />
      <input
        type="search"
        data-page-search
        value={text}
        maxLength={200}
        placeholder={placeholder}
        onChange={(e) => {
          const v = e.target.value;
          setText(v);
          window.clearTimeout(timer.current);
          timer.current = window.setTimeout(() => onChange(v.trim() || undefined), 250);
        }}
        onKeyDown={(e) => {
          if (e.key === "Enter") {
            e.preventDefault();
            window.clearTimeout(timer.current);
            onChange(text.trim() || undefined);
          }
        }}
        className="min-h-8 w-full rounded-md border border-border-strong bg-bg py-1 pr-2 pl-8 text-sm text-fg placeholder:text-muted"
      />
    </label>
  );
}

export function DataTable<R>({
  id,
  label,
  caption,
  rows,
  rowKey,
  columns,
  control,
  empty,
  noun = ["row", "rows"],
  searchPlaceholder = "Search the rows below…",
  toolbar,
  rowLabel,
  serverSearch = false,
}: {
  /** Names the table's remembered columns and the CSV file. */
  id: string;
  /** The region's name: "Runs" gives "Runs (table)". */
  label: string;
  caption: string;
  rows: readonly R[];
  rowKey: (r: R) => string;
  columns: Column<R>[];
  control: TableControl;
  /** Shown instead of the table when the server returned no rows. */
  empty: ReactNode;
  noun?: [string, string];
  searchPlaceholder?: string;
  /** More toolbar controls (saved views, page size), placed after the search. */
  toolbar?: ReactNode;
  /** An accessible name for a row (for screen readers reading the table by rows). */
  rowLabel?: (r: R) => string;
  /**
   * The search is done by the server over every record, not over the loaded rows: rows are
   * already the matches. The table shows them as they are and says so.
   */
  serverSearch?: boolean;
}) {
  const hidden = useHiddenColumns(
    id,
    columns.filter((c) => c.hiddenByDefault).map((c) => c.id),
  );
  const visible = columns.filter((c) => c.rowHeader || !hidden.includes(c.id));
  const sort = parseSort(control.sort);
  const sortCol = sort ? columns.find((c) => c.id === sort.column && c.value) : undefined;

  const shown = useMemo(() => {
    const searchable = columns.filter((c) => c.value || c.csv);
    const text = (r: R) => searchable.map((c) => (c.csv ? c.csv(r) : c.value?.(r)) ?? null);
    const filtered = control.q && !serverSearch ? rows.filter((r) => matchesQuery(text(r), control.q)) : [...rows];
    return sortCol?.value && sort ? sortRows(filtered, sortCol.value, sort.dir) : filtered;
  }, [rows, columns, control.q, sortCol, sort, serverSearch]);

  const [one, many] = noun;
  const exportCsv = () => {
    const cols = visible.filter((c) => c.exported !== false);
    const header = cols.map((c) => c.header);
    const data = shown.map((r) => cols.map((c) => (c.csv ? c.csv(r) : (c.value?.(r) ?? ""))));
    const name = csvFileName(id);
    downloadText(name, toCsv(header, data));
    toast(`Exported ${shown.length} ${shown.length === 1 ? one : many} to ${name}.`);
  };

  // No rows: the page's own empty state, unless a server-side search found nothing (the search
  // field must stay on screen so the search can be changed or cleared).
  if (rows.length === 0 && !(serverSearch && control.q)) return <>{empty}</>;

  return (
    <div className="space-y-2">
      <div
        className="em-no-print flex flex-wrap items-center gap-2"
        role="toolbar"
        aria-label={`${label}: search, columns and export`}
      >
        <SearchField
          value={control.q}
          onChange={control.setQ}
          label={`Search ${label.toLowerCase()}`}
          placeholder={searchPlaceholder}
        />
        {toolbar}
        <div className="ml-auto flex flex-wrap items-center gap-2">
          <Popover
            label="Columns"
            icon={<ColumnsIcon />}
            buttonClassName={toolButtonClass}
            panelLabel={`Columns of ${label.toLowerCase()}`}
          >
            {() => (
              <fieldset>
                <legend className="mb-2 text-xs font-semibold text-muted uppercase">Show columns</legend>
                <ul className="space-y-1">
                  {columns.map((c) => (
                    <li key={c.id}>
                      <label className="flex min-h-7 items-center gap-2">
                        <input
                          type="checkbox"
                          className="h-4 w-4 accent-accent"
                          checked={c.rowHeader || !hidden.includes(c.id)}
                          disabled={c.rowHeader}
                          onChange={(e) =>
                            setHiddenColumns(
                              id,
                              e.target.checked ? hidden.filter((h) => h !== c.id) : [...hidden, c.id],
                            )
                          }
                        />
                        <span>
                          {c.header}
                          {c.rowHeader ? (
                            <>
                              {" "}
                              <span className="text-muted">(always shown)</span>
                            </>
                          ) : null}
                        </span>
                      </label>
                    </li>
                  ))}
                </ul>
                <button
                  type="button"
                  className="mt-2 text-sm text-accent underline"
                  onClick={() =>
                    setHiddenColumns(
                      id,
                      columns.filter((c) => c.hiddenByDefault).map((c) => c.id),
                    )
                  }
                >
                  Reset columns
                </button>
              </fieldset>
            )}
          </Popover>
          <button type="button" onClick={exportCsv} className={toolButtonClass} disabled={shown.length === 0}>
            <DownloadIcon />
            Export CSV
          </button>
        </div>
      </div>
      <p className="text-xs text-muted" aria-live="polite">
        {control.q && serverSearch
          ? `${rows.length} ${rows.length === 1 ? one : many} on this page match “${control.q}” (the server searched every ${one}).`
          : control.q
            ? `${shown.length} of ${rows.length} loaded ${rows.length === 1 ? one : many} match “${control.q}”.`
            : `${rows.length} ${rows.length === 1 ? one : many} loaded.`}
        {sortCol && sort ? ` Sorted by ${sortCol.header}, ${sort.dir === "asc" ? "ascending" : "descending"}.` : ""}
        {control.q || sortCol ? (
          <>
            {" "}
            <button
              type="button"
              className="em-no-print text-accent underline"
              onClick={() => {
                control.setQ(undefined);
                control.setSort(undefined);
              }}
            >
              Clear search and sort
            </button>
          </>
        ) : null}
      </p>
      {shown.length === 0 && serverSearch ? (
        <Empty title={`No ${one} matches the search and filters.`}>
          The server searched every {one} for every word of “{control.q}”. Clear the search, or change the filters
          above.
        </Empty>
      ) : shown.length === 0 ? (
        <Empty title="No loaded row matches the search.">
          Nothing on this page contains every word of “{control.q}”. Clear the search, or change the filters above to
          ask the server for other {many}.
        </Empty>
      ) : (
        <TableBody
          label={label}
          caption={caption}
          rows={shown}
          rowKey={rowKey}
          rowLabel={rowLabel}
          visible={visible}
          header={visible.map((c) => {
            const sortable = c.sortable ?? Boolean(c.value);
            const dir = sort && sortCol?.id === c.id ? sort.dir : null;
            const cls = c.numeric ? `${th} text-right` : th;
            return (
              <th
                key={c.id}
                scope="col"
                className={cls}
                aria-sort={dir === "asc" ? "ascending" : dir === "desc" ? "descending" : undefined}
              >
                {sortable ? (
                  <button
                    type="button"
                    onClick={() => control.setSort(formatSort(nextSort(sort, c.id)))}
                    className={`-mx-1 inline-flex min-h-6 items-center gap-1 rounded px-1 font-semibold tracking-wide uppercase hover:bg-surface-2 hover:text-fg ${
                      c.numeric ? "flex-row-reverse" : ""
                    } ${dir ? "text-fg" : ""}`}
                    title={`Sort by ${c.header.toLowerCase()}`}
                  >
                    {c.headerContent ?? c.header}
                    <SortIcon dir={dir} className={`h-3.5 w-3.5 ${dir ? "" : "opacity-60"}`} />
                  </button>
                ) : (
                  (c.headerContent ?? c.header)
                )}
              </th>
            );
          })}
        />
      )}
    </div>
  );
}

/** Focusable elements inside a row (links, buttons, form controls). */
const FOCUSABLE = 'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), [tabindex]:not([tabindex="-1"])';

function cellsOf<R>(r: R, visible: Column<R>[]) {
  return visible.map((c) =>
    c.rowHeader ? (
      <th key={c.id} scope="row" className={`${td} text-left font-normal ${c.className ?? ""}`}>
        {c.cell(r)}
      </th>
    ) : (
      <td key={c.id} className={`${td} ${c.numeric ? "text-right tabular-nums" : ""} ${c.className ?? ""}`}>
        {c.cell(r)}
      </td>
    ),
  );
}

/**
 * A row standing for the rows not drawn. Its height is set through the CSSOM (element.style), not
 * a style attribute: the app's CSP (style-src 'self') refuses style attributes in markup, while
 * script changes to an element's style object are not inline styles (checked in the E2E tests,
 * which run under emserver's CSP).
 */
function SpacerRow({ height, columns }: { height: number; columns: number }) {
  const cell = useRef<HTMLTableCellElement>(null);
  useLayoutEffect(() => {
    if (cell.current) cell.current.style.height = `${height}px`;
  }, [height]);
  return (
    <tr aria-hidden="true" data-spacer="true">
      <td ref={cell} colSpan={columns} className="border-0 p-0" />
    </tr>
  );
}

/** True while the browser prints (a windowed table then draws every row). */
function usePrinting(): boolean {
  const [printing, setPrinting] = useState(false);
  useEffect(() => {
    const on = () => setPrinting(true);
    const off = () => setPrinting(false);
    window.addEventListener("beforeprint", on);
    window.addEventListener("afterprint", off);
    return () => {
      window.removeEventListener("beforeprint", on);
      window.removeEventListener("afterprint", off);
    };
  }, []);
  return printing;
}

function TableBody<R>({
  label,
  caption,
  rows,
  rowKey,
  rowLabel,
  visible,
  header,
}: {
  label: string;
  caption: string;
  rows: readonly R[];
  rowKey: (r: R) => string;
  rowLabel: ((r: R) => string) | undefined;
  visible: Column<R>[];
  header: ReactNode;
}) {
  const printing = usePrinting();
  const windowed = rows.length > VIRTUAL_THRESHOLD && !printing;
  const region = useRef<HTMLDivElement>(null);
  const [scrollTop, setScrollTop] = useState(0);
  const [viewport, setViewport] = useState(0);
  const [rowHeight, setRowHeight] = useState(40);
  const [focused, setFocused] = useState<number | null>(null);
  // After Tab drew new rows: the row to focus and whether its first or last focusable.
  const pending = useRef<{ row: number; edge: "first" | "last" } | null>(null);

  const { start, end } = windowed
    ? windowRange({ total: rows.length, scrollTop, viewport, rowHeight, keep: focused })
    : { start: 0, end: rows.length };

  // Measure the viewport and the average drawn row height after every render (rows can wrap, and
  // the density setting changes their height); both only move the window. The guards (state set
  // only when a value changes, by more than a pixel for the height) keep this from looping.
  // eslint-disable-next-line react-hooks/exhaustive-deps -- runs after every render on purpose (see above)
  useLayoutEffect(() => {
    if (!windowed || !region.current) return;
    const el = region.current;
    if (el.clientHeight !== viewport) setViewport(el.clientHeight);
    const drawn = el.querySelectorAll<HTMLTableRowElement>("tbody tr[aria-rowindex]");
    if (drawn.length > 0) {
      let sum = 0;
      drawn.forEach((tr) => (sum += tr.getBoundingClientRect().height));
      const avg = Math.round(sum / drawn.length);
      if (avg > 0 && Math.abs(avg - rowHeight) > 1) setRowHeight(avg);
    }
  });

  // Focus the row Tab asked for, once it is drawn.
  useLayoutEffect(() => {
    const p = pending.current;
    if (!p || !region.current) return;
    const tr = region.current.querySelector<HTMLTableRowElement>(`tbody tr[aria-rowindex="${p.row + 2}"]`);
    if (!tr) return;
    pending.current = null;
    const f = tr.querySelectorAll<HTMLElement>(FOCUSABLE);
    const target = p.edge === "first" ? f[0] : f[f.length - 1];
    (target ?? region.current).focus();
  });

  const scrollToRow = useCallback(
    (row: number) => {
      const el = region.current;
      if (!el) return;
      const top = row * rowHeight;
      if (top < el.scrollTop) el.scrollTop = top;
      else if (top + rowHeight > el.scrollTop + el.clientHeight) el.scrollTop = top + rowHeight - el.clientHeight;
      setScrollTop(el.scrollTop);
    },
    [rowHeight],
  );

  const rowOf = (el: EventTarget | null): number | null => {
    const tr = el instanceof Element ? el.closest("tbody tr[aria-rowindex]") : null;
    const idx = tr ? Number(tr.getAttribute("aria-rowindex")) - 2 : NaN;
    return Number.isFinite(idx) ? idx : null;
  };

  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (!windowed || e.key !== "Tab" || e.altKey || e.ctrlKey || e.metaKey) return;
    const row = rowOf(e.target);
    if (row === null) return;
    const tr = (e.target as Element).closest("tr");
    const f = tr ? Array.from(tr.querySelectorAll<HTMLElement>(FOCUSABLE)) : [];
    const atEdge = e.shiftKey ? f[0] === e.target : f[f.length - 1] === e.target;
    if (!atEdge) return;
    // Leaving the row: if the next row in that direction is not drawn, draw it and focus it.
    const next = e.shiftKey ? row - 1 : row + 1;
    if (next < 0 || next >= rows.length) return;
    if (next >= start && next < end) return; // drawn: the browser moves focus itself
    e.preventDefault();
    pending.current = { row: next, edge: e.shiftKey ? "last" : "first" };
    setFocused(next);
    scrollToRow(next);
  };

  const columns = visible.length;
  const spacer = (h: number, key: string) => (h > 0 ? <SpacerRow key={key} height={h} columns={columns} /> : null);

  return (
    <div
      ref={region}
      role="region"
      aria-label={`${label} (table)`}
      tabIndex={0}
      onScroll={windowed ? (e) => setScrollTop(e.currentTarget.scrollTop) : undefined}
      onKeyDown={onKeyDown}
      onFocus={windowed ? (e) => setFocused(rowOf(e.target)) : undefined}
      className={`overflow-x-auto rounded-lg border border-border bg-bg shadow-card [&_tbody_tr:hover]:bg-surface [&_tbody_tr:last-child>*]:border-b-0 ${
        windowed ? "max-h-[70vh] overflow-y-auto" : ""
      }`}
      data-windowed={windowed ? "true" : undefined}
    >
      <table className="w-full border-collapse" aria-rowcount={rows.length + 1}>
        <caption className="sr-only">{caption}</caption>
        <thead className={windowed ? "sticky top-0 z-10" : undefined}>
          <tr aria-rowindex={1}>{header}</tr>
        </thead>
        <tbody>
          {spacer(start * rowHeight, "spacer-top")}
          {rows.slice(start, end).map((r, k) => (
            <tr key={rowKey(r)} aria-label={rowLabel?.(r)} aria-rowindex={start + k + 2}>
              {cellsOf(r, visible)}
            </tr>
          ))}
          {spacer((rows.length - end) * rowHeight, "spacer-bottom")}
        </tbody>
      </table>
    </div>
  );
}
