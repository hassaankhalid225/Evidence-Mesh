import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link, useNavigate } from "@tanstack/react-router";
import { useMemo, useState } from "react";
import type { RunSummary } from "../api/client";
import { runsQuery, streamsQuery } from "../api/queries";
import { VerdictBadge } from "../components/Badge";
import { CopyButton } from "../components/CopyButton";
import { DataTable, type Column } from "../components/DataTable";
import { LedgerPanel } from "../components/LedgerPanel";
import { PageSizeSelect, SavedViews } from "../components/ListControls";
import {
  buttonClass,
  Empty,
  filterBarClass,
  inputClass,
  labelClass,
  PageHeader,
  secondaryButtonClass,
} from "../components/Page";
import { HelpTip } from "../components/HelpTip";
import { QueryView } from "../components/QueryView";
import { field, StreamFilter } from "../components/StreamFilter";
import { Time } from "../components/Time";
import { splitStream } from "../lib/format";
import { usePageSize, usePatchSearch, useTableControl } from "../lib/listParams";
import { VERDICTS, type RunsSearch } from "../router";

const route = getRouteApi("/runs");

/** Runs ticked for comparison: run ID → ledger entry, kept in the URL (sel=run_…~12,run_…~14). */
type Selection = ReadonlyMap<string, number>;

export function parseSelection(sel: string | undefined): Selection {
  const out = new Map<string, number>();
  for (const part of (sel ?? "").split(",")) {
    const m = /^(run_[0-9a-f]{32})~(\d{1,12})$/.exec(part);
    if (m?.[1] && m[2] && out.size < 10) out.set(m[1], Number(m[2]));
  }
  return out;
}

function formatSelection(s: Selection): string | undefined {
  const parts = [...s.entries()].map(([id, seq]) => `${id}~${seq}`);
  return parts.length > 0 ? parts.join(",") : undefined;
}

/**
 * The ticked runs in ledger order (the order they were recorded; manifest times can tie to the
 * second): the earlier one is run A.
 */
function ordered(selected: Selection): string[] {
  return [...selected.entries()].sort(([, sa], [, sb]) => sa - sb).map(([id]) => id);
}

function CompareBar({ selected, onClear }: { selected: Selection; onClear: () => void }) {
  const n = selected.size;
  const ids = ordered(selected);
  let status: string;
  if (n === 0) status = "Tick two runs to compare their configuration fingerprints.";
  else if (n === 1) status = "1 run ticked: tick one more to compare.";
  else if (n === 2) status = "2 runs ticked.";
  else status = `${n} runs ticked: tick exactly two to compare.`;
  return (
    <div
      role="group"
      aria-label="Compare runs"
      className={`flex flex-wrap items-center gap-3 rounded-lg border p-3 text-sm ${
        n > 0 ? "border-accent bg-accent-soft" : "border-border bg-bg"
      }`}
    >
      <p aria-live="polite" className="min-w-0">
        {status}
      </p>
      {n === 2 ? (
        <Link to="/runs/compare" search={{ a: ids[0], b: ids[1] }} className={buttonClass}>
          Compare selected runs
        </Link>
      ) : null}
      {n > 0 ? (
        <button type="button" onClick={onClear} className={secondaryButtonClass}>
          Clear selection
        </button>
      ) : null}
    </div>
  );
}

function providerOf(stream: string): string {
  return splitStream(stream)?.provider ?? "";
}

function RunsFilters({ search, providers }: { search: RunsSearch; providers: string[] }) {
  const navigate = useNavigate();
  const [error, setError] = useState("");
  const filtered = Boolean(search.stream || search.verdict || search.from || search.to || search.provider);
  return (
    <form
      role="search"
      aria-label="Filter runs"
      className={filterBarClass}
      onSubmit={(e) => {
        e.preventDefault();
        const stream = field(e.currentTarget, "stream");
        const verdict = field(e.currentTarget, "verdict");
        const provider = field(e.currentTarget, "provider");
        const from = field(e.currentTarget, "from");
        const to = field(e.currentTarget, "to");
        if (from && to && to < from) {
          setError("The last day must be the same day as the first day or later.");
          return;
        }
        setError("");
        const next: RunsSearch = {
          ...search,
          stream: stream || undefined,
          verdict: (VERDICTS as readonly string[]).includes(verdict) ? (verdict as RunsSearch["verdict"]) : undefined,
          provider: provider || undefined,
          from: from || undefined,
          to: to || undefined,
          cursor: undefined,
        };
        void navigate({ to: "/runs", search: next });
      }}
      key={`${search.stream ?? ""}|${search.verdict ?? ""}|${search.provider ?? ""}|${search.from ?? ""}|${search.to ?? ""}`}
    >
      <StreamFilter value={search.stream} />
      <div className="flex flex-col gap-1">
        <span className="flex items-center gap-1">
          <label htmlFor="filter-verdict" className={labelClass}>
            Verdict
          </label>
          <HelpTip term="verdict" />
        </span>
        <select id="filter-verdict" name="verdict" defaultValue={search.verdict ?? ""} className={inputClass}>
          <option value="">All verdicts</option>
          {VERDICTS.map((v) => (
            <option key={v} value={v}>
              {v}
            </option>
          ))}
        </select>
      </div>
      <div className="flex flex-col gap-1">
        <label htmlFor="filter-provider" className={labelClass}>
          Provider
        </label>
        <select id="filter-provider" name="provider" defaultValue={search.provider ?? ""} className={inputClass}>
          <option value="">All providers</option>
          {search.provider && !providers.includes(search.provider) ? (
            <option value={search.provider}>{search.provider}</option>
          ) : null}
          {providers.map((p) => (
            <option key={p} value={p}>
              {p}
            </option>
          ))}
        </select>
      </div>
      <div className="flex flex-col gap-1">
        <label htmlFor="filter-from" className={labelClass}>
          From (UTC day)
        </label>
        <input id="filter-from" name="from" type="date" defaultValue={search.from ?? ""} className={inputClass} />
      </div>
      <div className="flex flex-col gap-1">
        <label htmlFor="filter-to" className={labelClass}>
          To (UTC day, included)
        </label>
        <input id="filter-to" name="to" type="date" defaultValue={search.to ?? ""} className={inputClass} />
      </div>
      <div className="flex flex-wrap gap-2">
        <button type="submit" className={buttonClass}>
          Apply filters
        </button>
        {filtered ? (
          <Link
            to="/runs"
            search={{ q: search.q, sort: search.sort, limit: search.limit, sel: search.sel }}
            className={secondaryButtonClass}
          >
            Clear filters
          </Link>
        ) : null}
      </div>
      {error ? (
        <p role="alert" className="w-full text-sm font-semibold text-fail-fg">
          {error}
        </p>
      ) : null}
    </form>
  );
}

export function RunsPage() {
  const search = route.useSearch();
  const patch = usePatchSearch();
  const table = useTableControl();
  // The search goes to the server (q searches every run, not just this page), so a new search
  // starts again from the first page.
  const control = { ...table, setQ: (q: string | undefined) => patch({ q, cursor: undefined }) };
  const limit = usePageSize(search.limit);
  const runs = useQuery(
    runsQuery({
      ...(search.q ? { q: search.q } : {}),
      ...(search.stream ? { stream: search.stream } : {}),
      ...(search.verdict ? { verdict: search.verdict } : {}),
      ...(search.from ? { from: `${search.from}T00:00:00Z` } : {}),
      ...(search.to ? { to: `${search.to}T23:59:59.999999999Z` } : {}),
      ...(search.cursor ? { cursor: search.cursor } : {}),
      limit,
    }),
  );
  const streams = useQuery(streamsQuery());
  const providers = useMemo(
    () => [...new Set((streams.data?.streams ?? []).map((s) => providerOf(s.stream)).filter(Boolean))].sort(),
    [streams.data],
  );

  // The ticked runs: shown at once, and kept in the URL so a reload or a shared link keeps them.
  const [selected, setSelected] = useState<Selection>(() => parseSelection(search.sel));
  // When the URL's selection changes (back, a saved view, a shared link), follow it.
  const [urlSel, setUrlSel] = useState(search.sel);
  if (urlSel !== search.sel) {
    setUrlSel(search.sel);
    setSelected(parseSelection(search.sel));
  }
  const choose = (next: Selection) => {
    setSelected(next);
    patch({ sel: formatSelection(next) });
  };
  const toggle = (runId: string, seq: number) => {
    const next = new Map(selected);
    if (next.has(runId)) next.delete(runId);
    else next.set(runId, seq);
    choose(next);
  };

  const columns: Column<RunSummary>[] = [
    {
      id: "compare",
      header: "Compare",
      cell: (r) => (
        // The row height spaces the 16 px checkboxes well over 24 px apart (WCAG 2.5.8).
        <input
          type="checkbox"
          checked={selected.has(r.runId)}
          onChange={() => toggle(r.runId, r.seq)}
          aria-label={`Compare ${r.runId}`}
          className="h-4 w-4 accent-accent"
        />
      ),
      exported: false,
      sortable: false,
    },
    {
      id: "run",
      header: "Run",
      rowHeader: true,
      value: (r) => r.runId,
      cell: (r) => (
        <span className="inline-flex items-center gap-1 whitespace-nowrap">
          <Link to="/runs/$runId" params={{ runId: r.runId }} className="font-mono text-[0.8125rem]">
            {r.runId}
          </Link>
          <CopyButton value={r.runId} what="run ID" />
        </span>
      ),
    },
    { id: "at", header: "Time (manifest, RFC 3161)", value: (r) => r.at, cell: (r) => <Time iso={r.at} /> },
    {
      id: "stream",
      header: "Stream",
      value: (r) => r.stream,
      cell: (r) => <code className="font-mono text-[0.8125rem] whitespace-nowrap">{r.stream}</code>,
    },
    { id: "verdict", header: "Verdict", value: (r) => r.verdict, cell: (r) => <VerdictBadge verdict={r.verdict} /> },
    {
      id: "driftSignatures",
      header: "Drift signatures",
      numeric: true,
      value: (r) => r.driftSignatures,
      cell: (r) => r.driftSignatures,
    },
    {
      id: "driftEvents",
      header: "Drift events",
      numeric: true,
      value: (r) => r.driftEvents,
      cell: (r) => r.driftEvents,
    },
    { id: "seq", header: "Ledger entry", numeric: true, value: (r) => r.seq, cell: (r) => r.seq },
  ];

  return (
    <>
      <PageHeader
        title="Runs"
        summary="Every run recorded in the verified drift ledger, newest first, with its verdict."
      >
        Ordered by the manifest&apos;s RFC 3161 time, then run ID. Gaps are not runs; see the Gaps page. Tick two runs
        to compare their configuration fingerprints.
      </PageHeader>
      <RunsFilters search={search} providers={providers} />
      <QueryView query={runs} label="runs">
        {(data) => {
          const rows = search.provider ? data.runs.filter((r) => providerOf(r.stream) === search.provider) : data.runs;
          return (
            <div className="space-y-3">
              <LedgerPanel ledger={data.ledger} compact />
              <CompareBar selected={selected} onClear={() => choose(new Map())} />
              {search.provider ? (
                <p className="text-sm text-muted">
                  Provider <strong className="text-fg">{search.provider}</strong>: {rows.length} of the{" "}
                  {data.runs.length} runs of this page (the server filters by stream; the provider is read from the
                  stream name on this page).
                </p>
              ) : null}
              <DataTable
                id="runs"
                label="Runs"
                caption="Runs recorded in the ledger, newest first"
                rows={rows}
                rowKey={(r) => r.runId}
                columns={columns}
                control={control}
                noun={["run", "runs"]}
                serverSearch
                searchPlaceholder="Search every run by run ID or stream…"
                toolbar={
                  <>
                    <SavedViews page="/runs" />
                    <PageSizeSelect
                      id="runs-page-size"
                      value={limit}
                      onChange={(v) => patch({ limit: v, cursor: undefined })}
                    />
                  </>
                }
                empty={
                  <Empty
                    title="No runs match these filters."
                    action={
                      <Link to="/runs" search={{}} className={secondaryButtonClass}>
                        Show all runs
                      </Link>
                    }
                  >
                    The ledger records no run for this stream, verdict, provider and period. Widen the period or choose
                    &ldquo;All&rdquo; in a filter.
                  </Empty>
                }
              />
              <nav aria-label="Pages of runs" className="flex flex-wrap items-center gap-3">
                {search.cursor ? (
                  <Link to="/runs" search={(prev) => ({ ...prev, cursor: undefined })} className={secondaryButtonClass}>
                    First page
                  </Link>
                ) : null}
                {data.nextCursor ? (
                  <Link
                    to="/runs"
                    search={(prev) => ({ ...prev, cursor: data.nextCursor ?? undefined })}
                    className={secondaryButtonClass}
                  >
                    Next page (older runs)
                  </Link>
                ) : (
                  <span className="text-sm text-muted">No older runs match.</span>
                )}
              </nav>
            </div>
          );
        }}
      </QueryView>
    </>
  );
}
