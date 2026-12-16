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
  inputClass,
  PageHeader,
  secondaryButtonClass,
  Section,
  TableRegion,
  td,
  tdNum,
  th,
  thNum,
} from "../components/Page";
import { QueryView } from "../components/QueryView";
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

function IssuesTable({ issues }: { issues: DriftIssue[] }) {
  if (issues.length === 0) return <Empty>No drift issues match these filters.</Empty>;
  return (
    <TableRegion label="Drift issues">
      <table className="w-full border-collapse">
        <caption className="sr-only">Tracked drift issues, sorted by stream then signature</caption>
        <thead>
          <tr>
            <th scope="col" className={th}>
              Status
            </th>
            <th scope="col" className={th}>
              Stream
            </th>
            <th scope="col" className={th}>
              Rule
            </th>
            <th scope="col" className={th}>
              Signature
            </th>
            <th scope="col" className={th}>
              Runs (first seen, last seen, confirmed in)
            </th>
            <th scope="col" className={thNum}>
              Consecutive runs
            </th>
            <th scope="col" className={th}>
              Recent conclusive runs (oldest first)
            </th>
          </tr>
        </thead>
        <tbody>
          {issues.map((i) => (
            <tr key={`${i.stream}|${i.signature}`}>
              <td className={td}>
                <DriftStatusBadge status={i.status} />
              </td>
              <td className={td}>
                <code className="inline-block min-w-48 font-mono text-xs break-all">{i.stream}</code>
              </td>
              <td className={`${td} font-mono text-xs whitespace-nowrap`}>{i.rule}</td>
              <td className={td}>
                <Signature stream={i.stream} value={i.signature} />
              </td>
              <td className={td}>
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
              </td>
              <td className={tdNum}>{i.consecutive}</td>
              <td className={td}>
                <Window window={i.window} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableRegion>
  );
}

function EventsTable({ events }: { events: DriftEvent[] }) {
  if (events.length === 0) return <Empty>No drift events are recorded for this selection.</Empty>;
  return (
    <TableRegion label="Drift events">
      <table className="w-full border-collapse">
        <caption className="sr-only">Drift status transitions in ledger order</caption>
        <thead>
          <tr>
            <th scope="col" className={thNum}>
              Ledger entry
            </th>
            <th scope="col" className={th}>
              Time
            </th>
            <th scope="col" className={th}>
              Transition
            </th>
            <th scope="col" className={th}>
              Stream
            </th>
            <th scope="col" className={th}>
              Rule
            </th>
            <th scope="col" className={th}>
              Signature
            </th>
            <th scope="col" className={th}>
              Run
            </th>
            <th scope="col" className={th}>
              Our configuration changed
            </th>
          </tr>
        </thead>
        <tbody>
          {events.map((e, idx) => (
            <tr key={`${e.seq}-${e.signature}-${idx}`}>
              <td className={tdNum}>{e.seq}</td>
              <td className={td}>
                <Time iso={e.at} />
              </td>
              <td className={td}>
                <span className="inline-flex items-center gap-1 whitespace-nowrap">
                  {e.from ? <DriftStatusBadge status={e.from} /> : <span className="text-xs text-muted">new</span>}
                  <span aria-hidden="true">→</span>
                  <span className="sr-only">to</span>
                  <DriftStatusBadge status={e.to} />
                </span>
              </td>
              <td className={td}>
                <code className="font-mono text-xs break-all">{e.stream}</code>
              </td>
              <td className={`${td} font-mono text-xs whitespace-nowrap`}>{e.rule}</td>
              <td className={td}>
                <Signature stream={e.stream} value={e.signature} />
              </td>
              <td className={td}>
                <RunLink id={e.runId} />
              </td>
              <td className={`${td} text-xs`}>
                {e.configChanged.length === 0 ? (
                  <span>none</span>
                ) : (
                  <ul className="list-disc pl-4">
                    {e.configChanged.map((c) => (
                      <li key={c} className="font-mono">
                        {c}
                      </li>
                    ))}
                  </ul>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableRegion>
  );
}

export function DriftPage() {
  const search = route.useSearch();
  const navigate = useNavigate();
  const status = search.status ?? "open";
  const streamQ = search.stream ? { stream: search.stream } : {};
  const issuesOptions = driftIssuesQuery({ status, ...streamQ });
  const eventsOptions = driftEventsQuery(streamQ);
  const issues = useInfiniteQuery(issuesOptions);
  const events = useInfiniteQuery(eventsOptions);
  const filtered = Boolean(search.stream || search.status);

  return (
    <>
      <PageHeader title="Drift">
        Drift detected across runs of the same test stream, replayed from the verified ledger with fixed rules: a
        finding signature is suspected when it first appears, confirmed when it persists, resolved when it disappears,
        and flaky when its presence keeps flipping. These are test results, not statements about the provider.
      </PageHeader>
      <form
        role="search"
        aria-label="Filter drift"
        className="mb-6 flex flex-wrap items-end gap-3 rounded-md border border-border bg-surface p-3"
        key={`${search.stream ?? ""}|${search.status ?? ""}`}
        onSubmit={(e) => {
          e.preventDefault();
          const stream = field(e.currentTarget, "stream");
          const st = field(e.currentTarget, "status");
          const next: DriftSearch = {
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
          <label htmlFor="filter-status" className="text-xs font-semibold">
            Issue status
          </label>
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
          <Link to="/drift" search={{}} className={secondaryButtonClass}>
            Clear filters
          </Link>
        ) : null}
      </form>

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
                <IssuesTable issues={items} />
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
                <EventsTable events={items} />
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
