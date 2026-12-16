import { useInfiniteQuery } from "@tanstack/react-query";
import { getRouteApi, Link, useNavigate } from "@tanstack/react-router";
import type { Gap } from "../api/client";
import { gapsQuery } from "../api/queries";
import { Badge } from "../components/Badge";
import { GapIcon } from "../components/icons";
import { LedgerPanel } from "../components/LedgerPanel";
import { flattenPages, LoadMore, PagedError } from "../components/Paged";
import { DataTable, type Column } from "../components/DataTable";
import { PageSizeSelect, SavedViews } from "../components/ListControls";
import { buttonClass, Empty, filterBarClass, PageHeader, secondaryButtonClass } from "../components/Page";
import { QueryView } from "../components/QueryView";
import { field, StreamFilter } from "../components/StreamFilter";
import { Time } from "../components/Time";
import { usePageSize, usePatchSearch, useTableControl } from "../lib/listParams";

const route = getRouteApi("/gaps");

const reasonText: Record<Gap["reason"], string> = {
  missed: "the scheduler was not running",
  skipped: "the previous run had not finished",
  failed: "the run failed permanently",
};

const gapColumns: Column<Gap>[] = [
  { id: "seq", header: "Ledger entry", numeric: true, value: (g) => g.seq, cell: (g) => g.seq },
  {
    id: "stream",
    header: "Stream",
    value: (g) => g.stream,
    cell: (g) => <code className="font-mono text-xs break-all">{g.stream}</code>,
  },
  { id: "from", header: "First missed slot", value: (g) => g.from, cell: (g) => <Time iso={g.from} /> },
  { id: "to", header: "Last missed slot", value: (g) => g.to, cell: (g) => <Time iso={g.to} /> },
  { id: "slots", header: "Slots", numeric: true, value: (g) => g.slots, cell: (g) => g.slots },
  {
    id: "reason",
    header: "Reason",
    value: (g) => g.reason,
    csv: (g) => `${g.reason}: ${reasonText[g.reason]}`,
    cell: (g) => (
      <>
        <Badge tone="warn" icon={<GapIcon />}>
          {g.reason}
        </Badge>
        <div className="mt-1 text-xs text-muted">{reasonText[g.reason]}</div>
      </>
    ),
  },
  {
    id: "detail",
    header: "Detail",
    value: (g) => g.detail,
    className: "break-words text-xs",
    cell: (g) => g.detail || <span className="text-muted">none</span>,
  },
  { id: "recordedAt", header: "Recorded at", value: (g) => g.recordedAt, cell: (g) => <Time iso={g.recordedAt} /> },
];

export function GapsPage() {
  const search = route.useSearch();
  const navigate = useNavigate();
  const patch = usePatchSearch();
  // Rows per request: the URL's (the selector), else the Settings default. Part of the query key,
  // so a new size loads the list again from its first page.
  const limit = usePageSize(search.limit);
  const options = gapsQuery({ ...(search.stream ? { stream: search.stream } : {}), limit });
  const gaps = useInfiniteQuery(options);
  const control = useTableControl();
  return (
    <>
      <PageHeader title="Gaps" summary="Scheduled test slots that had no run.">
        Scheduled slots of a stream that had no run. Gaps are recorded in the ledger so missing days stay visible; they
        are never listed as runs.
      </PageHeader>
      <div className={filterBarClass}>
        <form
          role="search"
          aria-label="Filter gaps"
          className="flex flex-wrap items-end gap-3"
          key={search.stream ?? ""}
          onSubmit={(e) => {
            e.preventDefault();
            const stream = field(e.currentTarget, "stream");
            void navigate({ to: "/gaps", search: { ...search, stream: stream || undefined } });
          }}
        >
          <StreamFilter value={search.stream} />
          <button type="submit" className={buttonClass}>
            Apply filter
          </button>
          {search.stream ? (
            <Link to="/gaps" search={{ limit: search.limit }} className={secondaryButtonClass}>
              Clear filter
            </Link>
          ) : null}
        </form>
        <div className="ml-auto flex flex-wrap items-center gap-2 self-center">
          <SavedViews page="/gaps" />
        </div>
      </div>
      <QueryView query={gaps} label="gaps" renderError={(e) => <PagedError error={e} queryKey={options.queryKey} />}>
        {(data) => {
          const { items, last } = flattenPages(data.pages, (p) => p.gaps);
          return (
            <div className="space-y-3">
              {last ? <LedgerPanel ledger={last.ledger} compact /> : null}
              <DataTable
                id="gaps"
                label="Gaps"
                caption="Scheduled slots recorded as having no run, in ledger order"
                rows={items}
                rowKey={(g) => String(g.seq)}
                columns={gapColumns}
                control={control}
                noun={["gap", "gaps"]}
                searchPlaceholder="Search stream, reason or detail…"
                toolbar={<PageSizeSelect id="gaps-page-size" value={limit} onChange={(v) => patch({ limit: v })} />}
                empty={<Empty>No gaps are recorded for this selection: every scheduled slot has a run.</Empty>}
              />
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
