import { useInfiniteQuery } from "@tanstack/react-query";
import { getRouteApi, Link, useNavigate } from "@tanstack/react-router";
import type { Gap } from "../api/client";
import { gapsQuery } from "../api/queries";
import { Badge } from "../components/Badge";
import { GapIcon } from "../components/icons";
import { LedgerPanel } from "../components/LedgerPanel";
import { flattenPages, LoadMore, PagedError } from "../components/Paged";
import {
  buttonClass,
  Empty,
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

const route = getRouteApi("/gaps");

const reasonText: Record<Gap["reason"], string> = {
  missed: "the scheduler was not running",
  skipped: "the previous run had not finished",
  failed: "the run failed permanently",
};

function GapsTable({ gaps }: { gaps: Gap[] }) {
  if (gaps.length === 0) return <Empty>No gaps are recorded for this selection: every scheduled slot has a run.</Empty>;
  return (
    <TableRegion label="Gaps">
      <table className="w-full border-collapse">
        <caption className="sr-only">Scheduled slots recorded as having no run, in ledger order</caption>
        <thead>
          <tr>
            <th scope="col" className={thNum}>
              Ledger entry
            </th>
            <th scope="col" className={th}>
              Stream
            </th>
            <th scope="col" className={th}>
              First missed slot
            </th>
            <th scope="col" className={th}>
              Last missed slot
            </th>
            <th scope="col" className={thNum}>
              Slots
            </th>
            <th scope="col" className={th}>
              Reason
            </th>
            <th scope="col" className={th}>
              Detail
            </th>
            <th scope="col" className={th}>
              Recorded at
            </th>
          </tr>
        </thead>
        <tbody>
          {gaps.map((g) => (
            <tr key={g.seq}>
              <td className={tdNum}>{g.seq}</td>
              <td className={td}>
                <code className="font-mono text-xs break-all">{g.stream}</code>
              </td>
              <td className={td}>
                <Time iso={g.from} />
              </td>
              <td className={td}>
                <Time iso={g.to} />
              </td>
              <td className={tdNum}>{g.slots}</td>
              <td className={td}>
                <Badge tone="warn" icon={<GapIcon />}>
                  {g.reason}
                </Badge>
                <div className="mt-1 text-xs text-muted">{reasonText[g.reason]}</div>
              </td>
              <td className={`${td} break-words text-xs`}>{g.detail || <span className="text-muted">none</span>}</td>
              <td className={td}>
                <Time iso={g.recordedAt} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableRegion>
  );
}

export function GapsPage() {
  const search = route.useSearch();
  const navigate = useNavigate();
  const options = gapsQuery(search.stream ? { stream: search.stream } : {});
  const gaps = useInfiniteQuery(options);
  return (
    <>
      <PageHeader title="Gaps">
        Scheduled slots of a stream that had no run. Gaps are recorded in the ledger so missing days stay visible; they
        are never listed as runs.
      </PageHeader>
      <form
        role="search"
        aria-label="Filter gaps"
        className="mb-4 flex flex-wrap items-end gap-3 rounded-md border border-border bg-surface p-3"
        key={search.stream ?? ""}
        onSubmit={(e) => {
          e.preventDefault();
          const stream = field(e.currentTarget, "stream");
          void navigate({ to: "/gaps", search: { stream: stream || undefined } });
        }}
      >
        <StreamFilter value={search.stream} />
        <button type="submit" className={buttonClass}>
          Apply filter
        </button>
        {search.stream ? (
          <Link to="/gaps" search={{}} className={secondaryButtonClass}>
            Clear filter
          </Link>
        ) : null}
      </form>
      <QueryView query={gaps} label="gaps" renderError={(e) => <PagedError error={e} queryKey={options.queryKey} />}>
        {(data) => {
          const { items, last } = flattenPages(data.pages, (p) => p.gaps);
          return (
            <div className="space-y-3">
              {last ? <LedgerPanel ledger={last.ledger} compact /> : null}
              <GapsTable gaps={items} />
              {items.length > 0 ? (
                <LoadMore
                  shown={items.length}
                  noun="gaps"
                  nounOne="gap"
                  hasNextPage={gaps.hasNextPage}
                  isFetchingNextPage={gaps.isFetchingNextPage}
                  fetchNextPage={gaps.fetchNextPage}
                />
              ) : null}
            </div>
          );
        }}
      </QueryView>
    </>
  );
}
