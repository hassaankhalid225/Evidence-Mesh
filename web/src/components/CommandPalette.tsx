// Command palette (Ctrl/Cmd+K): jump to any page, stream, run or drift issue, or change a display
// preference, from the keyboard. A combobox with a listbox (WAI-ARIA APG "combobox with listbox
// popup", aria-activedescendant); the dialog is a native modal <dialog>. It only navigates: it
// shows no verdict and computes nothing. Runs and issues listed are the newest the API returns.
import { useInfiniteQuery, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate, type NavigateOptions } from "@tanstack/react-router";
import { useEffect, useId, useMemo, useRef, useState, type ReactNode } from "react";
import { driftIssuesQuery, runsQuery, streamsQuery } from "../api/queries";
import { formatUTC, isRunId, plural } from "../lib/format";
import { ISO_WEEK_RE } from "../lib/isoweek";
import { visibleNav, type NavItem } from "../lib/nav";
import { setPrefs } from "../lib/prefs";
import { closePalette, openShortcuts, ui } from "../lib/ui";
import { Dialog } from "./Dialog";
import { NavIcon } from "./NavIcon";
import { DriftIcon, KeyboardIcon, RefreshIcon, RunsIcon, SearchIcon, SunIcon } from "./icons";

export interface PaletteItem {
  id: string;
  group: string;
  label: string;
  detail?: string;
  /** Extra words that match (not shown). */
  keywords?: string;
  icon?: ReactNode;
  run: () => void;
}

/** Every whitespace-separated word of the query appears in the item's text (case-insensitive). */
export function matches(item: Pick<PaletteItem, "label" | "detail" | "keywords" | "group">, query: string): boolean {
  const hay = `${item.group} ${item.label} ${item.detail ?? ""} ${item.keywords ?? ""}`.toLowerCase();
  return query
    .toLowerCase()
    .split(/\s+/)
    .filter(Boolean)
    .every((w) => hay.includes(w));
}

const PER_GROUP = 8;

/**
 * pages: the pages this caller is offered (the layout's visibleNav). Default: every page that needs
 * no permission, or none for an auditor without "read".
 */
export function CommandPalette({ restricted, pages }: { restricted: boolean; pages?: readonly NavItem[] }) {
  const open = ui.use().palette;
  return (
    <Dialog
      open={open}
      onClose={closePalette}
      titleId="palette-title"
      title="Search and jump"
      hideTitle
      placement="top"
      wide
    >
      <PaletteBody
        restricted={restricted}
        pages={pages ?? (restricted ? [] : visibleNav([], false).flatMap((g) => g.items))}
      />
    </Dialog>
  );
}

function PaletteBody({ restricted, pages }: { restricted: boolean; pages: readonly NavItem[] }) {
  const navigate = useNavigate();
  const client = useQueryClient();
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  const listId = useId();
  const inputRef = useRef<HTMLInputElement>(null);
  // Data sources: only fetched while the palette is open, and never for an auditor (403).
  const streams = useQuery({ ...streamsQuery(), enabled: !restricted });
  const runs = useQuery({ ...runsQuery({ limit: 200 }), enabled: !restricted });
  const issues = useInfiniteQuery({ ...driftIssuesQuery({ status: "all" }), enabled: !restricted });

  useEffect(() => inputRef.current?.focus(), []);

  const go = (opts: NavigateOptions) => {
    closePalette();
    void navigate(opts);
  };

  const items = useMemo<PaletteItem[]>(() => {
    const out: PaletteItem[] = [];
    const q = query.trim();
    if (isRunId(q)) {
      out.push({
        id: `open-${q}`,
        group: "Go to",
        label: `Open run ${q}`,
        icon: <RunsIcon />,
        run: () => go({ to: "/runs/$runId", params: { runId: q } }),
      });
    }
    if (!restricted && ISO_WEEK_RE.test(q)) {
      out.push({
        id: `week-${q}`,
        group: "Go to",
        label: `Weekly report for ${q}`,
        icon: <RunsIcon />,
        run: () => go({ to: "/weekly", search: { week: q } }),
      });
    }
    for (const n of pages) {
      out.push({
        id: `page-${n.to}`,
        group: "Pages",
        label: n.label,
        detail: n.description,
        icon: <NavIcon name={n.icon} />,
        run: () => go({ to: n.to }),
      });
    }
    out.push(
      {
        id: "action-refresh",
        group: "Actions",
        label: "Refresh data now",
        keywords: "reload update",
        icon: <RefreshIcon />,
        run: () => {
          closePalette();
          void client.refetchQueries({ type: "active" });
        },
      },
      {
        id: "action-shortcuts",
        group: "Actions",
        label: "Show keyboard shortcuts",
        keywords: "help keys",
        icon: <KeyboardIcon />,
        run: () => openShortcuts(),
      },
      ...(["light", "dark", "system"] as const).map((t) => ({
        id: `theme-${t}`,
        group: "Actions",
        label: `Theme: ${t === "system" ? "follow the system" : t}`,
        keywords: "appearance colour color mode",
        icon: <SunIcon />,
        run: () => {
          setPrefs({ theme: t });
          closePalette();
        },
      })),
      ...(["comfortable", "compact"] as const).map((d) => ({
        id: `density-${d}`,
        group: "Actions",
        label: `Table density: ${d}`,
        keywords: "rows spacing",
        icon: <SunIcon />,
        run: () => {
          setPrefs({ density: d });
          closePalette();
        },
      })),
      ...(["utc", "local"] as const).map((t) => ({
        id: `time-${t}`,
        group: "Actions",
        label: t === "utc" ? "Show times in UTC" : "Show times in my time zone",
        keywords: "clock timezone zone",
        icon: <SunIcon />,
        run: () => {
          setPrefs({ time: t });
          closePalette();
        },
      })),
    );
    for (const s of streams.data?.streams ?? []) {
      out.push({
        id: `stream-${s.stream}`,
        group: "Streams",
        label: s.stream,
        detail: `${plural(s.runs, "run")}${s.openIssues > 0 ? `, ${plural(s.openIssues, "open drift issue")}` : ""}`,
        icon: <RunsIcon />,
        run: () => go({ to: "/runs", search: { stream: s.stream } }),
      });
    }
    for (const r of runs.data?.runs ?? []) {
      out.push({
        id: `run-${r.runId}`,
        group: "Runs",
        label: r.runId,
        detail: `${r.verdict} · ${r.stream} · ${formatUTC(r.at)}`,
        icon: <RunsIcon />,
        run: () => go({ to: "/runs/$runId", params: { runId: r.runId } }),
      });
    }
    for (const i of issues.data?.pages[0]?.issues ?? []) {
      out.push({
        id: `issue-${i.stream}|${i.signature}`,
        group: "Drift issues",
        label: i.signature,
        detail: `${i.status} · ${i.stream}`,
        keywords: `${i.rule} drift issue`,
        icon: <DriftIcon />,
        run: () => go({ to: "/drift/issue", search: { stream: i.stream, signature: i.signature } }),
      });
    }
    return out;
    // eslint-disable-next-line react-hooks/exhaustive-deps -- go and client are stable for this dialog
  }, [query, restricted, pages, streams.data, runs.data, issues.data]);

  // Filter, then cap each group so one large group does not push the others out of view.
  const shown = useMemo(() => {
    const q = query.trim();
    const counts = new Map<string, number>();
    return items.filter((it) => {
      if (q && !matches(it, q)) return false;
      if (!q && (it.group === "Runs" || it.group === "Drift issues")) {
        // Without a query: pages, actions, streams and only a few recent runs and issues.
        if ((counts.get(it.group) ?? 0) >= 3) return false;
      }
      const n = counts.get(it.group) ?? 0;
      if (n >= PER_GROUP) return false;
      counts.set(it.group, n + 1);
      return true;
    });
  }, [items, query]);

  const current = Math.min(active, Math.max(shown.length - 1, 0));
  const optionId = (i: number) => `${listId}-opt-${i}`;
  useEffect(() => {
    document.getElementById(optionId(current))?.scrollIntoView?.({ block: "nearest" });
  });

  const loading = !restricted && (streams.isLoading || runs.isLoading || issues.isLoading);
  let lastGroup = "";

  return (
    <div className="flex flex-col">
      <div className="flex items-center gap-2 border-b border-border px-4">
        <SearchIcon className="h-5 w-5 text-muted" />
        <input
          ref={inputRef}
          type="text"
          role="combobox"
          aria-expanded="true"
          aria-controls={listId}
          aria-activedescendant={shown.length > 0 ? optionId(current) : undefined}
          aria-autocomplete="list"
          aria-label="Search pages, streams, runs and drift issues"
          placeholder="Search pages, streams, runs, drift issues, or paste a run ID…"
          spellCheck={false}
          autoComplete="off"
          value={query}
          onChange={(e) => {
            setQuery(e.target.value);
            setActive(0);
          }}
          onKeyDown={(e) => {
            if (e.key === "ArrowDown") {
              e.preventDefault();
              setActive((a) => (shown.length === 0 ? 0 : (Math.min(a, shown.length - 1) + 1) % shown.length));
            } else if (e.key === "ArrowUp") {
              e.preventDefault();
              setActive((a) =>
                shown.length === 0 ? 0 : (Math.min(a, shown.length - 1) - 1 + shown.length) % shown.length,
              );
            } else if (e.key === "Home" && e.ctrlKey) {
              setActive(0);
            } else if (e.key === "Enter") {
              e.preventDefault();
              shown[current]?.run();
            }
          }}
          className="min-h-12 w-full bg-transparent py-3 text-base text-fg outline-none placeholder:text-muted focus-visible:outline-none"
        />
        <kbd className="hidden rounded border border-border px-1.5 py-0.5 font-mono text-xs text-muted sm:inline">
          Esc
        </kbd>
      </div>
      <ul id={listId} role="listbox" aria-label="Results" className="max-h-[55vh] overflow-y-auto p-2">
        {shown.map((it, i) => {
          const header = it.group !== lastGroup;
          lastGroup = it.group;
          return (
            <li key={it.id} role="presentation">
              {header ? (
                <p
                  role="presentation"
                  className="px-2 pt-2 pb-1 text-xs font-semibold tracking-wide text-muted uppercase"
                >
                  {it.group}
                </p>
              ) : null}
              <div
                id={optionId(i)}
                role="option"
                aria-selected={i === current}
                onMouseMove={() => setActive(i)}
                onClick={() => it.run()}
                className={`flex min-h-10 cursor-pointer items-center gap-3 rounded-md px-2.5 py-2 text-sm ${
                  i === current ? "bg-accent-soft text-fg" : "text-fg"
                }`}
              >
                <span className="text-muted">{it.icon}</span>
                <span className="min-w-0 flex-1">
                  <span
                    className={`block truncate ${it.group === "Runs" || it.group === "Drift issues" || it.group === "Streams" ? "font-mono text-[0.8125rem]" : "font-medium"}`}
                  >
                    {it.label}
                  </span>
                  {it.detail ? <span className="block truncate text-xs text-muted">{it.detail}</span> : null}
                </span>
                {i === current ? (
                  <kbd aria-hidden="true" className="rounded border border-border px-1.5 font-mono text-xs text-muted">
                    Enter
                  </kbd>
                ) : null}
              </div>
            </li>
          );
        })}
      </ul>
      <p className="border-t border-border px-4 py-2 text-xs text-muted" aria-live="polite">
        {loading
          ? "Loading streams, runs and drift issues…"
          : shown.length === 0
            ? "Nothing matches. Try a stream name, a run ID, a verdict such as FAIL, or a page name."
            : `${shown.length} ${shown.length === 1 ? "result" : "results"}. Arrow keys to move, Enter to open, Esc to close.`}
      </p>
    </div>
  );
}
