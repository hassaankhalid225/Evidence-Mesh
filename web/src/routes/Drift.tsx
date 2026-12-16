import { useInfiniteQuery } from "@tanstack/react-query";
import { getRouteApi, Link, useNavigate } from "@tanstack/react-router";
import type { DriftEvent, DriftIssue } from "../api/client";
import { driftEventsQuery, driftIssuesQuery } from "../api/queries";
import { DriftStatusBadge } from "../components/Badge";
import { LedgerPanel } from "../components/LedgerPanel";
import { flattenPages, LoadMore, PagedError } from "../components/Paged";
import {
  buttonClass,
  Empty,
  filterBarClass,
  inputClass,
  PageHeader,
  secondaryButtonClass,
  Section,
} from "../components/Page";
import { HelpTip } from "../components/HelpTip";
import { QueryView } from "../components/QueryView";
import { DataTable, type Column } from "../components/DataTable";
import { PageSizeSelect, SavedViews } from "../components/ListControls";
import { usePageSize, usePatchSearch, useTableControl } from "../lib/listParams";
import { field, StreamFilter } from "../components/StreamFilter";
import { Time } from "../components/Time";
import { ISSUE_STATUSES, type DriftSearch } from "../router";

const route = getRouteApi("/drift");

const statusLabel: Record<(typeof ISSUE_STATUSES)[number], string> = {
  open: "Open (suspected, confirmed or flaky)",
  all: "All issues",
  suspected: "Suspected",
  confirmed: "Confirmed",
  flaky: "Flaky",
  resolved: "Resolved",
};

function RunLink({ id }: { id: string }) {
  if (!id) return <span className="text-muted">none</span>;
  if (!/^run_[0-9a-f]{32}$/.test(id)) return <code className="font-mono text-xs break-all">{id}</code>;
  return (
    <Link to="/runs/$runId" params={{ runId: id }} className="font-mono text-xs whitespace-nowrap">
      {id}
    </Link>
  );
}

/** Presence of the signature in the last conclusive runs, as text (not only as shapes). */
function Window({ window }: { window: boolean[] }) {
  if (window.length === 0) return <span className="text-muted">no runs</span>;
  const present = window.filter(Boolean).length;
  return (
    <span className="inline-block min-w-32">
      <span aria-hidden="true" className="block font-mono tracking-widest">
        {window.map((p) => (p ? "■" : "□")).join("")}
      </span>
      <span className="block text-xs">
        present in {present} of the last {window.length}
      </span>
    </span>
  );
}

/** The signature, linked to the issue's detail page (what changed, before / after, our configuration). */
function Signature({ stream, value }: { stream: string; value: string }) {
  return (
    <Link
      to="/drift/issue"
      search={{ stream, signature: value }}
      className="inline-block min-w-56 font-mono text-xs break-all"
      title="Open the issue detail"
    >
      {value}
    </Link>
  );
}

const issueColumns: Column<DriftIssue>[] = [
  {
    id: "status",
    header: "Status",
    value: (i) => i.status,
    cell: (i) => <DriftStatusBadge status={i.status} />,
  },
  {
    id: "stream",
    header: "Stream",
    value: (i) => i.stream,
    cell: (i) => <code className="inline-block min-w-48 font-mono text-xs break-all">{i.stream}</code>,
  },
  {
    id: "rule",
    header: "Rule",
    value: (i) => i.rule,
    cell: (i) => i.rule,
    className: "font-mono text-xs whitespace-nowrap",
  },
  {
    id: "signature",
    header: "Signature",
    value: (i) => i.signature,
    cell: (i) => <Signature stream={i.stream} value={i.signature} />,
  },
  {
    id: "runs",
    header: "Runs (first seen, last seen, confirmed in)",
    csv: (i) => `first ${i.firstSeen || "none"}; last ${i.lastSeen || "none"}; confirmed ${i.confirmedIn || "none"}`,
    sortable: false,
    cell: (i) => (
      <dl className="grid grid-cols-[max-content_auto] gap-x-2 gap-y-1 text-xs leading-6">
        <dt className="text-muted">first</dt>
        <dd>
          <RunLink id={i.firstSeen} />
        </dd>
        <dt className="text-muted">last</dt>
        <dd>
          <RunLink id={i.lastSeen} />
        </dd>
        <dt className="text-muted">confirmed</dt>
        <dd>
          <RunLink id={i.confirmedIn} />
        </dd>
      </dl>
    ),
  },
  {
    id: "consecutive",
    header: "Consecutive runs",
    numeric: true,
    value: (i) => i.consecutive,
    cell: (i) => i.consecutive,
  },
  {
    id: "window",
    header: "Recent conclusive runs (oldest first)",
    value: (i) => i.window.filter(Boolean).length,
    csv: (i) => `present in ${i.window.filter(Boolean).length} of the last ${i.window.length}`,
    cell: (i) => <Window window={i.window} />,
  },
];

const eventColumns: Column<DriftEvent>[] = [
  { id: "seq", header: "Ledger entry", numeric: true, value: (e) => e.seq, cell: (e) => e.seq },
  { id: "at", header: "Time", value: (e) => e.at, cell: (e) => <Time iso={e.at} /> },
  {
    id: "transition",
    header: "Transition",
    value: (e) => `${e.from || "new"} to ${e.to}`,
    cell: (e) => (
      <span className="inline-flex items-center gap-1 whitespace-nowrap">
        {e.from ? <DriftStatusBadge status={e.from} /> : <span className="text-xs text-muted">new</span>}
        <span aria-hidden="true">→</span>
        <span className="sr-only">to</span>
        <DriftStatusBadge status={e.to} />
      </span>
    ),
  },
  {
    id: "stream",
    header: "Stream",
    value: (e) => e.stream,
    cell: (e) => <code className="font-mono text-xs break-all">{e.stream}</code>,
  },
  {
    id: "rule",
    header: "Rule",
    value: (e) => e.rule,
    cell: (e) => e.rule,
    className: "font-mono text-xs whitespace-nowrap",
  },
  {
    id: "signature",
    header: "Signature",
    value: (e) => e.signature,
    cell: (e) => <Signature stream={e.stream} value={e.signature} />,
  },
  { id: "run", header: "Run", value: (e) => e.runId, cell: (e) => <RunLink id={e.runId} /> },
  {
    id: "config",
    header: "Our configuration changed",
    value: (e) => e.configChanged.join(", ") || "none",
    className: "text-xs",
    cell: (e) =>
      e.configChanged.length === 0 ? (
        <span>none</span>
      ) : (
        <ul className="list-disc pl-4">
          {e.configChanged.map((c) => (
            <li key={c} className="font-mono">
              {c}
            </li>
          ))}
        </ul>
      ),
  },
];

export function DriftPage() {
  const search = route.useSearch();
  const navigate = useNavigate();
  const status = search.status ?? "open";
  const issueControl = useTableControl();
  const eventControl = useTableControl("e");
  const patch = usePatchSearch();
  // Rows per request of each list: the URL's (the selector), else the Settings default. The size
  // is part of each query's key, so a new size loads that list again from its first page.
  const issueLimit = usePageSize(search.limit);
  const eventLimit = usePageSize(search.elimit);
  const streamQ = search.stream ? { stream: search.stream } : {};
  const issuesOptions = driftIssuesQuery({ status, ...streamQ, limit: issueLimit });
  const eventsOptions = driftEventsQuery({ ...streamQ, limit: eventLimit });
  const issues = useInfiniteQuery(issuesOptions);
  const events = useInfiniteQuery(eventsOptions);
  const filtered = Boolean(search.stream || search.status);

  return (
    <>
      <PageHeader title="Drift" summary="Findings that appeared, repeated or went away across the runs of a stream.">
        Drift detected across runs of the same test stream, replayed from the verified ledger with fixed rules: a
        finding signature is suspected when it first appears, confirmed when it persists, resolved when it disappears,
        and flaky when its presence keeps flipping. These are test results, not statements about the provider.
      </PageHeader>
      <div className={filterBarClass}>
        <form
          role="search"
          aria-label="Filter drift"
          className="flex flex-wrap items-end gap-3"
          key={`${search.stream ?? ""}|${search.status ?? ""}`}
          onSubmit={(e) => {
            e.preventDefault();
            const stream = field(e.currentTarget, "stream");
            const st = field(e.currentTarget, "status");
            const next: DriftSearch = {
              ...search,
              stream: stream || undefined,
              status:
                st && st !== "open" && (ISSUE_STATUSES as readonly string[]).includes(st)
                  ? (st as DriftSearch["status"])
                  : undefined,
            };
            void navigate({ to: "/drift", search: next });
          }}
        >
          <div className="flex flex-col gap-1">
            <span className="flex items-center gap-1">
              <label htmlFor="filter-status" className="text-xs font-semibold">
                Issue status
              </label>
              <HelpTip term="driftStatus" label="a drift status" />
            </span>
            <select id="filter-status" name="status" defaultValue={status} className={inputClass}>
              {ISSUE_STATUSES.map((s) => (
                <option key={s} value={s}>
                  {statusLabel[s]}
                </option>
              ))}
            </select>
          </div>
          <StreamFilter value={search.stream} />
          <button type="submit" className={buttonClass}>
            Apply filters
          </button>
          {filtered ? (
            <Link to="/drift" search={{ limit: search.limit, elimit: search.elimit }} className={secondaryButtonClass}>
              Clear filters
            </Link>
          ) : null}
        </form>
        <div className="ml-auto flex flex-wrap items-center gap-2 self-center">
          <SavedViews page="/drift" />
        </div>
      </div>

      <Section title={`Issues: ${statusLabel[status]}`} id="issues-heading">
        <QueryView
          query={issues}
          label="drift issues"
          renderError={(e) => <PagedError error={e} queryKey={issuesOptions.queryKey} />}
        >
          {(data) => {
            const { items, last } = flattenPages(data.pages, (p) => p.issues);
            return (
              <div className="space-y-3">
                {last ? <LedgerPanel ledger={last.ledger} compact /> : null}
                <DataTable
                  id="drift-issues"
                  label="Drift issues"
                  caption="Tracked drift issues, sorted by stream then signature"
                  rows={items}
                  rowKey={(i) => `${i.stream}|${i.signature}`}
                  columns={issueColumns}
                  control={issueControl}
                  noun={["issue", "issues"]}
                  searchPlaceholder="Search stream, rule, signature or status…"
                  toolbar={
                    <PageSizeSelect
                      id="drift-issues-page-size"
                      label="Issues per page"
                      value={issueLimit}
                      onChange={(v) => patch({ limit: v })}
                    />
                  }
                  empty={
                    <Empty
                      title="No drift issues match these filters."
                      action={
                        status !== "all" ? (
                          <Link to="/drift" search={{ ...search, status: "all" }} className={secondaryButtonClass}>
                            Show all issues, resolved included
                          </Link>
                        ) : undefined
                      }
                    >
                      {status === "open"
                        ? "No drift is open: every finding signature seen so far has resolved, or none has appeared."
                        : "No issue is in this state for this selection."}
                    </Empty>
                  }
                />
                {items.length > 0 ? (
                  <LoadMore
                    shown={items.length}
                    noun="issues"
                    nounOne="issue"
                    hasNextPage={issues.hasNextPage}
                    isFetchingNextPage={issues.isFetchingNextPage}
                    fetchNextPage={issues.fetchNextPage}
                  />
                ) : null}
              </div>
            );
          }}
        </QueryView>
      </Section>

      <Section title="Events (status transitions, oldest first)" id="events-heading">
        <p className="mb-3 max-w-3xl text-sm text-muted">
          &ldquo;Our configuration changed&rdquo; lists EvidenceMesh&apos;s own configuration components that changed
          since the stream&apos;s previous conclusive run. &ldquo;none&rdquo; means only the provider side can explain
          the transition.
        </p>
        <QueryView
          query={events}
          label="drift events"
          renderError={(e) => <PagedError error={e} queryKey={eventsOptions.queryKey} />}
        >
          {(data) => {
            const { items, last } = flattenPages(data.pages, (p) => p.events);
            return (
              <div className="space-y-3">
                {last ? <LedgerPanel ledger={last.ledger} compact /> : null}
                <DataTable
                  id="drift-events"
                  label="Drift events"
                  caption="Drift status transitions in ledger order"
                  rows={items}
                  rowKey={(e) => `${e.seq}|${e.signature}|${e.to}`}
                  columns={eventColumns}
                  control={eventControl}
                  noun={["event", "events"]}
                  searchPlaceholder="Search events…"
                  toolbar={
                    <PageSizeSelect
                      id="drift-events-page-size"
                      label="Events per page"
                      value={eventLimit}
                      onChange={(v) => patch({ elimit: v })}
                    />
                  }
                  empty={<Empty>No drift events are recorded for this selection.</Empty>}
                />
                {items.length > 0 ? (
                  <LoadMore
                    shown={items.length}
                    noun="events"
                    nounOne="event"
                    hasNextPage={events.hasNextPage}
                    isFetchingNextPage={events.isFetchingNextPage}
                    fetchNextPage={events.fetchNextPage}
                  />
                ) : null}
              </div>
            );
          }}
        </QueryView>
      </Section>
    </>
  );
}
