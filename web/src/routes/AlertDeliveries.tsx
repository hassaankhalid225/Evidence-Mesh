// Alert delivery history (PRD FR-ALR-03, docs/architecture/ALERTS.md §2): read only. The API serves
// it only to callers with alerts:admin, so a 403 is an expected answer and is explained plainly.
import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link, useNavigate } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { ApiError, type AlertDelivery, type AlertDeliveryAttempt, type AlertDeliveryList } from "../api/client";
import { alertDeliveriesQuery } from "../api/queries";
import { Badge, type Tone } from "../components/Badge";
import { DataTable, type Column } from "../components/DataTable";
import { InfoIcon } from "../components/icons";
import { SavedViews } from "../components/ListControls";
import {
  buttonClass,
  Empty,
  filterBarClass,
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
import { ProblemAlert } from "../components/Problem";
import { QueryView } from "../components/QueryView";
import { field } from "../components/StreamFilter";
import { Time } from "../components/Time";
import { formatWait, plural } from "../lib/format";
import { useTableControl } from "../lib/listParams";
import { DELIVERY_STATES, type AlertDeliveriesSearch } from "../router";

const listRoute = getRouteApi("/alerts");
const detailRoute = getRouteApi("/alerts/$deliveryId");

type State = AlertDelivery["state"];
type Outcome = AlertDeliveryAttempt["outcome"];

const stateTone: Record<State, Tone> = { delivered: "pass", pending: "warn", failed: "fail" };
const stateText: Record<State, string> = {
  delivered: "the destination accepted the alert",
  pending: "not delivered yet; a later dispatch tries again",
  failed: "failed for good; not tried again unless redelivered",
};
const stateLabel: Record<State | "all", string> = {
  all: "All states",
  delivered: "Delivered",
  pending: "Pending",
  failed: "Failed",
};
const outcomeTone: Record<Outcome, Tone> = { delivered: "pass", retrying: "warn", deferred: "info", failed: "fail" };
const outcomeText: Record<Outcome, string> = {
  delivered: "accepted",
  retrying: "tried again in the same dispatch",
  deferred: "left for a later dispatch",
  failed: "terminal",
};
const kindText: Record<AlertDelivery["kind"], string> = {
  drift: "drift",
  gap: "gap",
  "seed-incomplete": "seed incomplete",
  test: "delivery test",
};

function StateBadge({ state }: { state: State }) {
  return <Badge tone={stateTone[state] ?? "neutral"}>{state}</Badge>;
}

function OutcomeBadge({ outcome }: { outcome: Outcome }) {
  return <Badge tone={outcomeTone[outcome] ?? "neutral"}>{outcome}</Badge>;
}

/** "webhook siem.lab.example": the destination kind, then its host (never a URL). */
function Destination({ name }: { name: string }) {
  const i = name.indexOf(" ");
  const kind = i < 0 ? name : name.slice(0, i);
  const rest = i < 0 ? "" : name.slice(i + 1);
  return (
    <span className="inline-block min-w-40">
      <span className="font-semibold">{kind}</span>{" "}
      {rest ? <code className="font-mono text-xs break-all">{rest}</code> : null}
    </span>
  );
}

function None() {
  return <span className="text-muted">none</span>;
}

/** The 403 answer: the page needs alerts:admin. The server's own detail is shown too. */
function NeedsAlertsAdmin({ error }: { error: ApiError }) {
  return (
    <section
      role="status"
      aria-labelledby="needs-alerts-admin"
      className="rounded-md border-2 border-info-border bg-info-bg p-4 text-info-fg"
      data-problem="forbidden"
    >
      <div className="flex items-start gap-3">
        <InfoIcon className="mt-0.5 h-5 w-5" />
        <div className="min-w-0 space-y-2 text-sm">
          <h2 id="needs-alerts-admin" className="text-base font-semibold">
            This page needs the <code className="font-mono">alerts:admin</code> permission.
          </h2>
          <p>
            The alert delivery history names the configured alert destinations and how they answer, so the server shows
            it only to callers with <code className="font-mono">alerts:admin</code> (&ldquo;Manage
            subscriptions&rdquo;), not to everyone who can see test results. The roles Owner, Admin, Quality Reviewer
            and Analyst have it; an API token has it only when created with{" "}
            <code className="font-mono">--scope alerts:admin</code>. Ask the server&apos;s operator if you need it.
          </p>
          <p>
            A server without sign-in grants <code className="font-mono">read</code> only and always answers this page
            with 403; on that machine, use <code className="font-mono">emctl alerts history</code> instead.
          </p>
          <p>
            <span className="font-semibold">Detail (from the server):</span>{" "}
            <span className="break-words">{error.problem?.detail ?? error.message}</span>
          </p>
        </div>
      </div>
    </section>
  );
}

function DeliveriesError({ error }: { error: unknown }) {
  if (error instanceof ApiError && error.status === 403) return <NeedsAlertsAdmin error={error} />;
  return <ProblemAlert error={error} />;
}

function Totals({ totals }: { totals: AlertDeliveryList["totals"] }) {
  const tiles: { label: string; value: number }[] = [
    { label: "Deliveries", value: totals.delivered + totals.pending + totals.failed },
    { label: "Delivered", value: totals.delivered },
    { label: "Pending", value: totals.pending },
    { label: "Failed for good", value: totals.failed },
  ];
  return (
    <dl className="mb-6 grid grid-cols-2 gap-3 sm:grid-cols-4">
      {tiles.map((t) => (
        <div key={t.label} className="rounded-md border border-border bg-surface p-3">
          <dt className="text-xs font-medium text-muted">{t.label}</dt>
          <dd className="text-2xl font-bold tabular-nums">{t.value}</dd>
        </div>
      ))}
    </dl>
  );
}

/** Lines of the history file that could not be read are counted by the server, never hidden. */
function Unreadable({ n }: { n: number }) {
  if (n === 0) return null;
  return (
    <p className="mb-4 rounded-md border border-warn-border bg-warn-bg p-3 text-sm text-warn-fg">
      {plural(n, "line")} of the delivery history could not be read (a write cut short by a crash) and{" "}
      {n === 1 ? "is" : "are"} not included.
    </p>
  );
}

function AlertCell({ d }: { d: AlertDelivery }) {
  return (
    <span className="inline-block min-w-32 text-xs">
      <span className="block">{kindText[d.kind] ?? d.kind}</span>
      <span className="block text-muted">{d.ledgerSeq < 0 ? "no ledger entry" : `ledger entry ${d.ledgerSeq}`}</span>
    </span>
  );
}

function lastOutcomeText(d: AlertDelivery): string {
  return [
    d.lastAttempt.httpStatus ? `HTTP ${d.lastAttempt.httpStatus}` : "",
    d.lastAttempt.errorClass ?? "",
    d.lastAttempt.error ?? "",
  ]
    .filter(Boolean)
    .join(" · ");
}

const deliveryColumns: Column<AlertDelivery>[] = [
  { id: "state", header: "State", value: (d) => d.state, cell: (d) => <StateBadge state={d.state} /> },
  {
    id: "delivery",
    header: "Delivery",
    rowHeader: true,
    value: (d) => d.deliveryId,
    cell: (d) => (
      <Link
        to="/alerts/$deliveryId"
        params={{ deliveryId: d.deliveryId }}
        className="font-mono text-xs break-all"
        title="Open every attempt of this delivery"
      >
        {d.deliveryId}
      </Link>
    ),
  },
  {
    id: "destination",
    header: "Destination",
    value: (d) => d.destination,
    cell: (d) => <Destination name={d.destination} />,
  },
  {
    id: "alert",
    header: "Alert",
    value: (d) => kindText[d.kind] ?? d.kind,
    csv: (d) => `${kindText[d.kind] ?? d.kind}; ${d.ledgerSeq < 0 ? "no ledger entry" : `ledger entry ${d.ledgerSeq}`}`,
    cell: (d) => <AlertCell d={d} />,
  },
  { id: "attempts", header: "Attempts", numeric: true, value: (d) => d.attempts, cell: (d) => d.attempts },
  { id: "firstAt", header: "First attempt", value: (d) => d.firstAt, cell: (d) => <Time iso={d.firstAt} /> },
  { id: "lastAt", header: "Last attempt", value: (d) => d.lastAt, cell: (d) => <Time iso={d.lastAt} /> },
  {
    id: "outcome",
    header: "Last outcome",
    value: (d) => d.lastAttempt.outcome,
    csv: (d) => [d.lastAttempt.outcome, lastOutcomeText(d)].filter(Boolean).join(": "),
    className: "text-xs",
    cell: (d) => (
      <>
        <OutcomeBadge outcome={d.lastAttempt.outcome} />
        {d.lastAttempt.outcome !== "delivered" ? (
          <div className="mt-1 max-w-sm break-words">{lastOutcomeText(d) || <None />}</div>
        ) : null}
      </>
    ),
  },
];

const pageIntro = (
  <>
    Every alert sent to each configured destination (webhook, chat, email), as recorded by{" "}
    <code className="font-mono">emctl alerts</code> and <code className="font-mono">emctl schedule</code>. A delivery is
    one alert to one destination; its state is that of its last attempt. Destinations are named by kind and host only,
    and error texts are redacted: no URL path, secret or payload is recorded. This history is operational data, not
    validation evidence. Read only: nothing is sent from this page.
  </>
);

export function AlertDeliveriesPage() {
  const search = listRoute.useSearch();
  const navigate = useNavigate();
  const deliveries = useQuery(alertDeliveriesQuery(search.state ? { state: search.state } : {}));
  const control = useTableControl();
  return (
    <>
      <PageHeader title="Alert deliveries" summary="Alerts sent to webhooks, chat and email, and whether they arrived.">
        {pageIntro}
      </PageHeader>
      <div className={filterBarClass}>
        <form
          role="search"
          aria-label="Filter alert deliveries"
          className="flex flex-wrap items-end gap-3"
          key={search.state ?? ""}
          onSubmit={(e) => {
            e.preventDefault();
            const st = field(e.currentTarget, "state");
            const next: AlertDeliveriesSearch = {
              ...search,
              state: (DELIVERY_STATES as readonly string[]).includes(st) ? (st as State) : undefined,
            };
            void navigate({ to: "/alerts", search: next });
          }}
        >
          <div className="flex flex-col gap-1">
            <label htmlFor="filter-state" className="text-xs font-semibold">
              Delivery state
            </label>
            <select id="filter-state" name="state" defaultValue={search.state ?? "all"} className={inputClass}>
              {(["all", ...DELIVERY_STATES] as const).map((s) => (
                <option key={s} value={s}>
                  {stateLabel[s]}
                </option>
              ))}
            </select>
          </div>
          <button type="submit" className={buttonClass}>
            Apply filter
          </button>
          {search.state ? (
            <Link to="/alerts" search={{}} className={secondaryButtonClass}>
              Clear filter
            </Link>
          ) : null}
        </form>
        <div className="ml-auto flex flex-wrap items-center gap-2 self-center">
          <SavedViews page="/alerts" />
        </div>
      </div>
      <QueryView query={deliveries} label="alert deliveries" renderError={(e) => <DeliveriesError error={e} />}>
        {(data) =>
          !data.recorded ? (
            <Empty>
              No alert has been sent to a destination yet: the store has no delivery history. Deliveries appear here
              once <code className="font-mono">emctl alerts</code> or <code className="font-mono">emctl schedule</code>{" "}
              sends an alert or a delivery test.
            </Empty>
          ) : (
            <>
              <Totals totals={data.totals} />
              <Unreadable n={data.unreadableLines} />
              <Section title={`Deliveries: ${stateLabel[search.state ?? "all"]}`} id="deliveries-heading">
                <ul className="mb-3 max-w-3xl list-disc space-y-1 pl-5 text-sm text-muted">
                  {DELIVERY_STATES.map((s) => (
                    <li key={s}>
                      <strong className="text-fg">{s}</strong>: {stateText[s]}
                    </li>
                  ))}
                </ul>
                <div className="space-y-3">
                  <DataTable
                    id="alert-deliveries"
                    label="Alert deliveries"
                    caption="Alert deliveries, newest last attempt first"
                    rows={data.deliveries}
                    rowKey={(d) => d.deliveryId}
                    columns={deliveryColumns}
                    control={control}
                    noun={["delivery", "deliveries"]}
                    searchPlaceholder="Search delivery, destination, alert or outcome…"
                    empty={<Empty>No deliveries are in the state &ldquo;{search.state}&rdquo;.</Empty>}
                  />
                  {data.deliveries.length > 0 ? (
                    <p className="text-sm text-muted" aria-live="polite">
                      {data.truncated
                        ? `Showing the newest ${data.deliveries.length} deliveries; more are recorded. Filter by state, or use emctl alerts history for the whole history.`
                        : `Showing all ${plural(data.deliveries.length, "delivery", "deliveries")}.`}
                    </p>
                  ) : null}
                </div>
              </Section>
            </>
          )
        }
      </QueryView>
    </>
  );
}

// ---- One delivery ------------------------------------------------------------------------------

function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <>
      <dt className="font-semibold">{label}</dt>
      <dd className="min-w-0">{children}</dd>
    </>
  );
}

function AttemptsTable({ d, attempts }: { d: AlertDelivery; attempts: AlertDeliveryAttempt[] }) {
  if (attempts.length === 0) return <Empty>The history records no attempt of this delivery.</Empty>;
  return (
    <TableRegion label="Attempts">
      <table className="w-full border-collapse">
        <caption className="sr-only">Every attempt of this delivery, oldest first</caption>
        <thead>
          <tr>
            <th scope="col" className={th}>
              Time
            </th>
            <th scope="col" className={th}>
              Destination
            </th>
            <th scope="col" className={thNum}>
              Attempt
            </th>
            <th scope="col" className={th}>
              Outcome
            </th>
            <th scope="col" className={thNum}>
              HTTP status
            </th>
            <th scope="col" className={th}>
              Error class
            </th>
            <th scope="col" className={th}>
              Error (redacted)
            </th>
            <th scope="col" className={th}>
              Retry
            </th>
          </tr>
        </thead>
        <tbody>
          {attempts.map((a) => (
            <tr key={`${a.attempt}-${a.at}`}>
              <td className={td}>
                <Time iso={a.at} />
              </td>
              <td className={td}>
                <Destination name={d.destination} />
              </td>
              <td className={tdNum}>{a.attempt}</td>
              <td className={td}>
                <OutcomeBadge outcome={a.outcome} />
                <div className="mt-1 text-xs text-muted">{outcomeText[a.outcome]}</div>
              </td>
              <td className={tdNum}>{a.httpStatus ?? <None />}</td>
              <td className={`${td} font-mono text-xs whitespace-nowrap`}>{a.errorClass ?? <None />}</td>
              <td className={`${td} max-w-md break-words text-xs`}>{a.error || <None />}</td>
              <td className={`${td} text-xs`}>
                {a.retryInMs || a.notBefore ? (
                  <dl className="grid grid-cols-[max-content_auto] gap-x-2 gap-y-1">
                    {a.retryInMs ? (
                      <>
                        <dt className="text-muted">after</dt>
                        <dd>{formatWait(a.retryInMs)}</dd>
                      </>
                    ) : null}
                    {a.notBefore ? (
                      <>
                        <dt className="text-muted">not before</dt>
                        <dd>
                          <Time iso={a.notBefore} />
                        </dd>
                      </>
                    ) : null}
                  </dl>
                ) : (
                  <None />
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableRegion>
  );
}

function DeliveryBody({ data }: { data: AlertDeliveryList }) {
  const d = data.deliveries[0];
  if (!d) return <Empty>The server returned no delivery with this ID.</Empty>;
  return (
    <>
      <dl className="mb-8 grid gap-x-6 gap-y-2 text-sm sm:grid-cols-[max-content_1fr]">
        <Field label="State">
          <StateBadge state={d.state} /> <span className="text-muted">({stateText[d.state]})</span>
        </Field>
        <Field label="Destination">
          <Destination name={d.destination} />
        </Field>
        <Field label="Alert">
          <span>{kindText[d.kind] ?? d.kind}</span> <code className="font-mono text-xs break-all">{d.alertId}</code>
          <span className="text-muted">
            {d.ledgerSeq < 0 ? " (a delivery test; no ledger entry)" : ` (ledger entry ${d.ledgerSeq})`}
          </span>
        </Field>
        <Field label="Attempts">{d.attempts}</Field>
        <Field label="First attempt">
          <Time iso={d.firstAt} />
        </Field>
        <Field label="Last attempt">
          <Time iso={d.lastAt} />
        </Field>
      </dl>
      <Unreadable n={data.unreadableLines} />
      <Section title="Attempts (oldest first)" id="attempts-heading">
        <p className="mb-3 max-w-3xl text-sm text-muted">
          The delivery ID is stable across retries; the signed webhook sends it as{" "}
          <code className="font-mono">Idempotency-Key</code>. A failed delivery is sent again only by{" "}
          <code className="font-mono">emctl alerts redeliver --delivery {d.deliveryId}</code>.
        </p>
        <AttemptsTable d={d} attempts={data.attempts ?? []} />
      </Section>
    </>
  );
}

export function AlertDeliveryPage() {
  const { deliveryId } = detailRoute.useParams();
  const delivery = useQuery(alertDeliveriesQuery({ deliveryId }));
  return (
    <>
      <p className="mb-2 text-sm">
        <Link to="/alerts">All alert deliveries</Link>
      </p>
      <PageHeader
        title={
          <>
            Delivery <span className="font-mono text-xl break-all">{deliveryId}</span>
          </>
        }
      >
        One alert to one destination, with every attempt recorded in the delivery history.
      </PageHeader>
      <QueryView query={delivery} label="the delivery" renderError={(e) => <DeliveriesError error={e} />}>
        {(data) => <DeliveryBody data={data} />}
      </QueryView>
    </>
  );
}
