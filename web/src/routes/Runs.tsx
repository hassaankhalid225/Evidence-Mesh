import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link, useNavigate } from "@tanstack/react-router";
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

function RunsTable({ data }: { data: RunList }) {
  if (data.runs.length === 0) return <Empty>No runs match these filters.</Empty>;
  return (
    <TableRegion label="Runs">
      <table className="w-full border-collapse">
        <caption className="sr-only">Runs recorded in the ledger, newest first</caption>
        <thead>
          <tr>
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

  return (
    <>
      <PageHeader title="Runs">
        Every run recorded in the verified drift ledger, newest first (by the manifest&apos;s RFC 3161 time, then run
        ID). Gaps are not runs; see the Gaps page.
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
            <RunsTable data={data} />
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
