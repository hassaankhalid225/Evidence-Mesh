import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link, useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import type { RunList } from "../api/client";
import { runsQuery } from "../api/queries";
import { VerdictBadge } from "../components/Badge";
import { LedgerPanel } from "../components/LedgerPanel";
import {
  buttonClass,
  Empty,
  inputClass,
  PageHeader,
  secondaryButtonClass,
  TableRegion,
  td,
  tdNum,
  th,
  thNum,
} from "../components/Page";
import { QueryView } from "../components/QueryView";
import { field, StreamFilter } from "../components/StreamFilter";
import { Time } from "../components/Time";
import { VERDICTS, type RunsSearch } from "../router";

const route = getRouteApi("/runs");
const PAGE_SIZE = 50;

/** Runs ticked for comparison: run ID → ledger entry, kept while the filters or the page change. */
type Selection = ReadonlyMap<string, number>;

function RunsTable({
  data,
  selected,
  onToggle,
}: {
  data: RunList;
  selected: Selection;
  onToggle: (runId: string, seq: number) => void;
}) {
  if (data.runs.length === 0) return <Empty>No runs match these filters.</Empty>;
  return (
    <TableRegion label="Runs">
      <table className="w-full border-collapse">
        <caption className="sr-only">Runs recorded in the ledger, newest first</caption>
        <thead>
          <tr>
            <th scope="col" className={th}>
              Compare
            </th>
            <th scope="col" className={th}>
              Run
            </th>
            <th scope="col" className={th}>
              Time (manifest, RFC 3161)
            </th>
            <th scope="col" className={th}>
              Stream
            </th>
            <th scope="col" className={th}>
              Verdict
            </th>
            <th scope="col" className={thNum}>
              Drift signatures
            </th>
            <th scope="col" className={thNum}>
              Drift events
            </th>
            <th scope="col" className={thNum}>
              Ledger entry
            </th>
          </tr>
        </thead>
        <tbody>
          {data.runs.map((r) => (
            <tr key={r.runId}>
              <td className={td}>
                {/* The row height spaces the 16 px checkboxes well over 24 px apart (WCAG 2.5.8). */}
                <input
                  type="checkbox"
                  checked={selected.has(r.runId)}
                  onChange={() => onToggle(r.runId, r.seq)}
                  aria-label={`Compare ${r.runId}`}
                  className="h-4 w-4 accent-accent"
                />
              </td>
              <th scope="row" className={`${td} text-left font-normal`}>
                <Link to="/runs/$runId" params={{ runId: r.runId }} className="font-mono text-[0.8125rem]">
                  {r.runId}
                </Link>
              </th>
              <td className={td}>
                <Time iso={r.at} />
              </td>
              <td className={td}>
                <code className="font-mono text-[0.8125rem] break-all">{r.stream}</code>
              </td>
              <td className={td}>
                <VerdictBadge verdict={r.verdict} />
              </td>
              <td className={tdNum}>{r.driftSignatures}</td>
              <td className={tdNum}>{r.driftEvents}</td>
              <td className={tdNum}>{r.seq}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableRegion>
  );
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
      className="flex flex-wrap items-center gap-3 rounded-md border border-border bg-surface p-3 text-sm"
    >
      <p aria-live="polite" className="min-w-0">
        {status}
      </p>
      {n === 2 ? (
        <Link to="/runs/compare" search={{ a: ids[0], b: ids[1] }} className={`${buttonClass} no-underline`}>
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

export function RunsPage() {
  const search = route.useSearch();
  const navigate = useNavigate();
  const runs = useQuery(
    runsQuery({
      ...(search.stream ? { stream: search.stream } : {}),
      ...(search.verdict ? { verdict: search.verdict } : {}),
      ...(search.cursor ? { cursor: search.cursor } : {}),
      limit: PAGE_SIZE,
    }),
  );
  const filtered = Boolean(search.stream || search.verdict);
  const [selected, setSelected] = useState<Selection>(new Map());
  const toggle = (runId: string, seq: number) =>
    setSelected((prev) => {
      const next = new Map(prev);
      if (next.has(runId)) next.delete(runId);
      else next.set(runId, seq);
      return next;
    });

  return (
    <>
      <PageHeader title="Runs">
        Every run recorded in the verified drift ledger, newest first (by the manifest&apos;s RFC 3161 time, then run
        ID). Gaps are not runs; see the Gaps page. Tick two runs to compare their configuration fingerprints.
      </PageHeader>
      <form
        role="search"
        aria-label="Filter runs"
        className="mb-4 flex flex-wrap items-end gap-3 rounded-md border border-border bg-surface p-3"
        onSubmit={(e) => {
          e.preventDefault();
          const stream = field(e.currentTarget, "stream");
          const verdict = field(e.currentTarget, "verdict");
          const next: RunsSearch = {
            stream: stream || undefined,
            verdict: (VERDICTS as readonly string[]).includes(verdict) ? (verdict as RunsSearch["verdict"]) : undefined,
          };
          void navigate({ to: "/runs", search: next });
        }}
        key={`${search.stream ?? ""}|${search.verdict ?? ""}`}
      >
        <StreamFilter value={search.stream} />
        <div className="flex flex-col gap-1">
          <label htmlFor="filter-verdict" className="text-xs font-semibold">
            Verdict
          </label>
          <select id="filter-verdict" name="verdict" defaultValue={search.verdict ?? ""} className={inputClass}>
            <option value="">All verdicts</option>
            {VERDICTS.map((v) => (
              <option key={v} value={v}>
                {v}
              </option>
            ))}
          </select>
        </div>
        <button type="submit" className={buttonClass}>
          Apply filters
        </button>
        {filtered ? (
          <Link to="/runs" search={{}} className={secondaryButtonClass}>
            Clear filters
          </Link>
        ) : null}
      </form>
      <QueryView query={runs} label="runs">
        {(data) => (
          <div className="space-y-3">
            <LedgerPanel ledger={data.ledger} compact />
            <CompareBar selected={selected} onClear={() => setSelected(new Map())} />
            <RunsTable data={data} selected={selected} onToggle={toggle} />
            <nav aria-label="Pages of runs" className="flex flex-wrap items-center gap-3">
              {search.cursor ? (
                <Link
                  to="/runs"
                  search={{ stream: search.stream, verdict: search.verdict }}
                  className={secondaryButtonClass}
                >
                  First page
                </Link>
              ) : null}
              {data.nextCursor ? (
                <Link
                  to="/runs"
                  search={{ stream: search.stream, verdict: search.verdict, cursor: data.nextCursor }}
                  className={secondaryButtonClass}
                >
                  Next page (older runs)
                </Link>
              ) : (
                <span className="text-sm text-muted">No older runs match.</span>
              )}
            </nav>
          </div>
        )}
      </QueryView>
    </>
  );
}
