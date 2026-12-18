// The audit log (PRD FR-ADM-03, F-ADM-05, F-ADM-08; ADR-0021): who used this server and what they
// did, newest first, from GET /api/v1/audit. Read only. The API serves it only to callers with
// audit:read (Owner, Admin, Quality Reviewer, and External Auditor grants that include the audit
// log), so a 403 is an expected answer and is explained plainly. Every view of this page is itself
// recorded in the log. The export (a signed tree head over the whole log) is a plain download link
// so the browser sends the same-origin session cookie; `emverify audit` checks it offline.
import { useInfiniteQuery } from "@tanstack/react-query";
import { getRouteApi, Link, useNavigate } from "@tanstack/react-router";
import { ApiError, AUDIT_EXPORT_URL, type AuditEntry, type AuditOutcome } from "../api/client";
import { auditQuery } from "../api/queries";
import { Badge, type Tone } from "../components/Badge";
import { DataTable, type Column } from "../components/DataTable";
import { InfoIcon } from "../components/icons";
import { PageSizeSelect } from "../components/ListControls";
import { buttonClass, Empty, filterBarClass, inputClass, PageHeader, secondaryButtonClass } from "../components/Page";
import { flattenPages, LoadMore } from "../components/Paged";
import { ProblemAlert } from "../components/Problem";
import { QueryView } from "../components/QueryView";
import { field } from "../components/StreamFilter";
import { Time } from "../components/Time";
import { usePageSize, usePatchSearch, useTableControl } from "../lib/listParams";
import { isUtcDate } from "../lib/period";
import { AUDIT_OUTCOMES, type AuditSearch } from "../router";

const route = getRouteApi("/audit");

const outcomeTone: Record<AuditOutcome, Tone> = {
  ok: "pass",
  unauthenticated: "warn",
  denied: "fail",
  "not-found": "neutral",
  "rate-limited": "warn",
  "client-error": "neutral",
  error: "fail",
  started: "info",
  refused: "fail",
  failed: "fail",
};

/** What each outcome means, for the legend and the filter. */
export const outcomeText: Record<AuditOutcome, string> = {
  ok: "answered (2xx or 3xx)",
  unauthenticated: "no valid credential (401)",
  denied: "refused: no permission, or the Host check (403)",
  "not-found": "no such resource or route (404, 405)",
  "rate-limited": "too many requests (429)",
  "client-error": "other request error (4xx)",
  error: "server error (5xx)",
  started: "recorded before a fail-closed request ran; its result follows in a later entry",
  refused: "sign-in refused: the account is not allowed",
  failed: "sign-in did not complete",
};

const authText: Record<string, string> = {
  none: "no credential",
  session: "signed in",
  token: "API token",
  grant: "auditor grant",
};

function OutcomeBadge({ outcome }: { outcome: AuditOutcome }) {
  return <Badge tone={outcomeTone[outcome] ?? "neutral"}>{outcome}</Badge>;
}

function None() {
  return <span className="text-muted">none</span>;
}

function who(e: AuditEntry): string {
  return [e.subject, e.email, e.role].filter(Boolean).join(" · ");
}

function resources(e: AuditEntry): string {
  return Object.entries(e.resources ?? {})
    .map(([k, v]) => `${k}=${v}`)
    .join(", ");
}

const auditColumns: Column<AuditEntry>[] = [
  { id: "seq", header: "Entry", numeric: true, value: (e) => e.seq, cell: (e) => e.seq },
  { id: "time", header: "Time", value: (e) => e.time, cell: (e) => <Time iso={e.time} /> },
  {
    id: "who",
    header: "Who",
    rowHeader: true,
    value: (e) => who(e) || authText[e.authMethod] || e.authMethod,
    csv: (e) => [authText[e.authMethod] ?? e.authMethod, who(e)].filter(Boolean).join(": "),
    cell: (e) => (
      <span className="inline-block min-w-40 text-xs">
        {e.subject ? <code className="block font-mono break-all">{e.subject}</code> : <None />}
        {e.email ? <span className="block break-all">{e.email}</span> : null}
        <span className="block text-muted">
          {authText[e.authMethod] ?? e.authMethod}
          {e.role ? ` · ${e.role}` : ""}
        </span>
      </span>
    ),
  },
  {
    id: "action",
    header: "Action",
    value: (e) => e.action,
    cell: (e) => <code className="font-mono text-xs whitespace-nowrap">{e.action}</code>,
  },
  {
    id: "request",
    header: "Request",
    value: (e) => `${e.method} ${e.route ?? ""}`.trim(),
    cell: (e) => (
      <span className="inline-block min-w-40 text-xs">
        <code className="font-mono break-all">
          {e.method} {e.route ?? <span className="text-muted">(no route)</span>}
        </code>
        {resources(e) ? <span className="block font-mono break-all text-muted">{resources(e)}</span> : null}
      </span>
    ),
  },
  {
    id: "result",
    header: "Result",
    value: (e) => e.outcome,
    csv: (e) => `${e.status} ${e.outcome}`,
    cell: (e) => (
      <span className="inline-flex flex-wrap items-center gap-1 text-xs">
        <OutcomeBadge outcome={e.outcome} />
        {e.status ? <span className="tabular-nums">{e.status}</span> : null}
      </span>
    ),
  },
  {
    id: "from",
    header: "From",
    value: (e) => e.clientIp ?? "",
    csv: (e) => [e.clientIp, e.userAgent].filter(Boolean).join("; "),
    cell: (e) => (
      <span className="inline-block min-w-32 text-xs">
        {e.clientIp ? <code className="block font-mono">{e.clientIp}</code> : <None />}
        {/* One line, cut with an ellipsis so the column stays inside the table; the full
            user agent is in the tooltip, the CSV and the JSON export. */}
        {e.userAgent ? (
          <span className="block max-w-[9rem] truncate text-muted" title={e.userAgent}>
            {e.userAgent}
          </span>
        ) : null}
      </span>
    ),
  },
  {
    id: "requestId",
    header: "Request ID",
    value: (e) => e.requestId ?? "",
    cell: (e) => (e.requestId ? <code className="font-mono text-xs break-all">{e.requestId}</code> : <None />),
  },
];

/** The 403 answer: the page needs audit:read. The server's own detail is shown too. */
function NeedsAuditRead({ error }: { error: ApiError }) {
  return (
    <section
      role="status"
      aria-labelledby="needs-audit-read"
      className="rounded-md border-2 border-info-border bg-info-bg p-4 text-info-fg"
      data-problem="forbidden"
    >
      <div className="flex items-start gap-3">
        <InfoIcon className="mt-0.5 h-5 w-5" />
        <div className="min-w-0 space-y-2 text-sm">
          <h2 id="needs-audit-read" className="text-base font-semibold">
            This page needs the <code className="font-mono">audit:read</code> permission.
          </h2>
          <p>
            The audit log names everyone who used this server and what they did, so the server shows it only to the
            roles Owner, Admin and Quality Reviewer, and to an External Auditor whose grant includes the audit log
            (<code className="font-mono">emctl grants new --audit-log</code>). API tokens never have it. Ask the
            server&apos;s operator if you need it.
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

function AuditError({ error }: { error: unknown }) {
  if (error instanceof ApiError && error.status === 403) return <NeedsAuditRead error={error} />;
  return <ProblemAlert error={error} />;
}

/** The export: a download of every entry with a tree head signed now, or why there is none. */
function ExportPanel({ signing, size }: { signing: boolean; size: number }) {
  return (
    <section aria-labelledby="audit-export-heading" className="rounded-md border border-border bg-surface-2 p-4 text-sm">
      <h2 id="audit-export-heading" className="mb-2 text-base font-semibold">
        Export and verify
      </h2>
      {signing ? (
        <>
          <p className="mb-3 max-w-3xl">
            The export holds all {size} entries and a tree head the server signs at the moment you download it (RFC 6962
            Merkle root). Check it on any computer, with the server&apos;s public key obtained separately:{" "}
            <code className="font-mono">emverify audit --key PUB.pem audit-export.json</code>. Keep the file: a later
            export checked with <code className="font-mono">--previous</code> shows that no entry it covers was edited,
            removed or reordered since. The export is recorded in the log too.
          </p>
          <a href={AUDIT_EXPORT_URL} download className={buttonClass}>
            Export audit log (JSON)
          </a>
        </>
      ) : (
        <p className="max-w-3xl">
          This server has no key to sign audit tree heads (emserver <code className="font-mono">--audit-key</code> or{" "}
          <code className="font-mono">--audit-kms-key</code>), so it cannot export a verifiable audit log. The log is
          still recorded. Ask the server&apos;s operator.
        </p>
      )}
    </section>
  );
}

const startOfDay = (d: string) => `${d}T00:00:00Z`;
const endOfDay = (d: string) => `${d}T23:59:59Z`;

export function AuditLogPage() {
  const search = route.useSearch();
  const navigate = useNavigate();
  const patch = usePatchSearch();
  const limit = usePageSize(search.limit);
  const filters = {
    ...(search.subject ? { subject: search.subject } : {}),
    ...(search.action ? { action: search.action } : {}),
    ...(search.outcome ? { outcome: search.outcome } : {}),
    ...(search.from ? { from: startOfDay(search.from) } : {}),
    ...(search.to ? { to: endOfDay(search.to) } : {}),
    limit,
  };
  const options = auditQuery(filters);
  const audit = useInfiniteQuery(options);
  const control = useTableControl();
  const filtered = Boolean(search.subject || search.action || search.outcome || search.from || search.to);
  return (
    <>
      <PageHeader title="Audit log" summary="Who used this server and what they did, newest first.">
        Every API request to this organisation, refused ones included, and every sign-in and sign-out: who (the
        credential), what (the action and the run named in the path), when, from where (the address the server saw)
        and the result. Never recorded: request bodies, query strings, cookies, tokens or passwords. The log is
        append-only and tamper-evident: its entries form an RFC 6962 Merkle tree, and an export carries a tree head the
        server signs, so an edited, removed or reordered entry is detected when the export is verified. Viewing this
        page is recorded too. This log is the server&apos;s operational record, not validation evidence.
      </PageHeader>
      <div className={filterBarClass}>
        <form
          role="search"
          aria-label="Filter the audit log"
          className="flex flex-wrap items-end gap-3"
          key={[search.subject, search.action, search.outcome, search.from, search.to].join("|")}
          onSubmit={(e) => {
            e.preventDefault();
            const f = e.currentTarget;
            const outcome = field(f, "outcome");
            const from = field(f, "from");
            const to = field(f, "to");
            const next: AuditSearch = {
              ...search,
              subject: field(f, "subject") || undefined,
              action: field(f, "action") || undefined,
              outcome: (AUDIT_OUTCOMES as readonly string[]).includes(outcome) ? (outcome as AuditOutcome) : undefined,
              from: from && isUtcDate(from) ? from : undefined,
              to: to && isUtcDate(to) ? to : undefined,
            };
            void navigate({ to: "/audit", search: next });
          }}
        >
          <div className="flex flex-col gap-1">
            <label htmlFor="audit-subject" className="text-xs font-semibold">
              Who (subject, exact)
            </label>
            <input
              id="audit-subject"
              name="subject"
              defaultValue={search.subject ?? ""}
              placeholder="token:ci"
              className={inputClass}
            />
          </div>
          <div className="flex flex-col gap-1">
            <label htmlFor="audit-action" className="text-xs font-semibold">
              Action (exact, or a prefix ending in &ldquo;.&rdquo;)
            </label>
            <input
              id="audit-action"
              name="action"
              defaultValue={search.action ?? ""}
              placeholder="run."
              className={inputClass}
            />
          </div>
          <div className="flex flex-col gap-1">
            <label htmlFor="audit-outcome" className="text-xs font-semibold">
              Result
            </label>
            <select id="audit-outcome" name="outcome" defaultValue={search.outcome ?? ""} className={inputClass}>
              <option value="">All results</option>
              {AUDIT_OUTCOMES.map((o) => (
                <option key={o} value={o}>
                  {o}
                </option>
              ))}
            </select>
          </div>
          <div className="flex flex-col gap-1">
            <label htmlFor="audit-from" className="text-xs font-semibold">
              From (UTC day)
            </label>
            <input id="audit-from" name="from" type="date" defaultValue={search.from ?? ""} className={inputClass} />
          </div>
          <div className="flex flex-col gap-1">
            <label htmlFor="audit-to" className="text-xs font-semibold">
              To (UTC day)
            </label>
            <input id="audit-to" name="to" type="date" defaultValue={search.to ?? ""} className={inputClass} />
          </div>
          <button type="submit" className={buttonClass}>
            Apply filter
          </button>
          {filtered ? (
            <Link to="/audit" search={{ limit: search.limit }} className={secondaryButtonClass}>
              Clear filter
            </Link>
          ) : null}
        </form>
      </div>
      <QueryView query={audit} label="the audit log" renderError={(e) => <AuditError error={e} />}>
        {(data) => {
          const { items, last } = flattenPages(data.pages, (p) => p.entries);
          return (
            <div className="space-y-4">
              {last ? <ExportPanel signing={last.signing} size={last.treeSize} /> : null}
              <DataTable
                id="audit-log"
                label="Audit log"
                caption="Audit log entries, newest first"
                rows={items}
                rowKey={(e) => String(e.seq)}
                columns={auditColumns}
                control={control}
                noun={["entry", "entries"]}
                searchPlaceholder="Search who, action, request, result or address…"
                toolbar={<PageSizeSelect id="audit-page-size" value={limit} onChange={(v) => patch({ limit: v })} />}
                empty={<Empty>No entry matches this filter.</Empty>}
              />
              {items.length > 0 ? (
                <LoadMore
                  shown={items.length}
                  noun="entries"
                  nounOne="entry"
                  hasNextPage={audit.hasNextPage}
                  isFetchingNextPage={audit.isFetchingNextPage}
                  fetchNextPage={audit.fetchNextPage}
                />
              ) : null}
              <details className="text-sm">
                <summary className="cursor-pointer font-semibold">What the results mean</summary>
                <ul className="mt-2 max-w-3xl list-disc space-y-1 pl-5 text-muted">
                  {AUDIT_OUTCOMES.map((o) => (
                    <li key={o}>
                      <strong className="text-fg">{o}</strong>: {outcomeText[o]}
                    </li>
                  ))}
                </ul>
              </details>
            </div>
          );
        }}
      </QueryView>
    </>
  );
}
