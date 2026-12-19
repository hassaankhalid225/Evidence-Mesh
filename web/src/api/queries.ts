// TanStack Query definitions. Query keys start with "ledger" for every response computed from the
// drift ledger, so all of them can be dropped at once when the ledger stops verifying.
import { infiniteQueryOptions, QueryCache, QueryClient, queryOptions, type Query } from "@tanstack/react-query";
import { redirectToLogin } from "../lib/auth";
import {
  ApiError,
  admin,
  api,
  type AlertDeliveriesQuery,
  type AuditQuery,
  type ChangesQuery,
  type DriftEventsQuery,
  type DriftIssueQuery,
  type DriftIssuesQuery,
  type GapsQuery,
  type PackPreviewQuery,
  type PageFilters,
  type RawItemQuery,
  type RunsQuery,
  type WeeklyQuery,
} from "./client";

export const keys = {
  health: ["health"] as const,
  me: ["me"] as const,
  authMethods: ["auth", "methods"] as const,
  streams: ["ledger", "streams"] as const,
  runs: (q: RunsQuery) => ["ledger", "runs", q] as const,
  run: (id: string) => ["ledger", "run", id] as const,
  driftIssues: (q: PageFilters<DriftIssuesQuery>) => ["ledger", "drift", "issues", q] as const,
  driftIssue: (q: DriftIssueQuery) => ["ledger", "drift", "issue", q] as const,
  rawItem: (q: RawItemQuery) => ["ledger", "drift", "raw", q] as const,
  driftEvents: (q: PageFilters<DriftEventsQuery>) => ["ledger", "drift", "events", q] as const,
  gaps: (q: PageFilters<GapsQuery>) => ["ledger", "gaps", q] as const,
  heads: ["ledger", "heads"] as const,
  // Not computed from the drift ledger: the publisher key history is trust material.
  keyHistory: ["keys", "history"] as const,
  changes: (q: ChangesQuery) => ["changes", q] as const,
  weekly: (q: WeeklyQuery) => ["ledger", "weekly", q] as const,
  packPreview: (q: PackPreviewQuery) => ["ledger", "packs", "preview", q] as const,
  // A pack job (ADR-0024): its own state, not computed from the ledger on each request.
  packJob: (jobId: string) => ["packs", "jobs", jobId] as const,
  // Not computed from the drift ledger: the alert delivery history is operational data.
  alertDeliveries: (q: AlertDeliveriesQuery) => ["alerts", "deliveries", q] as const,
  // Not computed from the drift ledger: the audit log is the server's own record (ADR-0021).
  audit: (q: PageFilters<AuditQuery>) => ["audit", q] as const,
  // Administration settings (ADR-0023): not computed from the drift ledger.
  alertRoutes: ["admin", "alert-routes"] as const,
  grants: ["admin", "grants"] as const,
  roles: ["admin", "roles"] as const,
};

export const healthQuery = () => queryOptions({ queryKey: keys.health, queryFn: ({ signal }) => api.health(signal) });
/** Who is signed in. 404 (no auth on the server) and 401 are expected answers: never retried. */
export const meQuery = () => queryOptions({ queryKey: keys.me, queryFn: ({ signal }) => api.me(signal), retry: false });
/**
 * How people sign in on this server (public; ADR-0025). Older servers without the route answer
 * 404: the sign-in page then offers OpenID Connect, the only method they had.
 */
export const authMethodsQuery = () =>
  queryOptions({ queryKey: keys.authMethods, queryFn: ({ signal }) => api.authMethods(signal), retry: false });
export const streamsQuery = () =>
  queryOptions({ queryKey: keys.streams, queryFn: ({ signal }) => api.streams(signal) });
export const runsQuery = (q: RunsQuery) =>
  queryOptions({ queryKey: keys.runs(q), queryFn: ({ signal }) => api.runs(q, signal) });
export const runQuery = (id: string) =>
  queryOptions({ queryKey: keys.run(id), queryFn: ({ signal }) => api.run(id, signal) });

// Paginated ledger lists (drift issues, drift events, gaps): infinite queries. Each page's
// nextCursor is the next page's cursor; null on the last page. The first page has no cursor. A
// refetch (on focus, for example) loads the first page again and recomputes every later cursor
// from the fresh pages, so the pages on screen always come from one walk of the served ledger.
const withCursor = <Q extends object>(q: Q, cursor: string | null) => (cursor ? { ...q, cursor } : q);
const nextCursor = (page: { nextCursor: string | null }) => page.nextCursor;
export const driftIssuesQuery = (q: PageFilters<DriftIssuesQuery>) =>
  infiniteQueryOptions({
    queryKey: keys.driftIssues(q),
    queryFn: ({ signal, pageParam }) => api.driftIssues(withCursor(q, pageParam), signal),
    initialPageParam: null as string | null,
    getNextPageParam: nextCursor,
  });
export const driftEventsQuery = (q: PageFilters<DriftEventsQuery>) =>
  infiniteQueryOptions({
    queryKey: keys.driftEvents(q),
    queryFn: ({ signal, pageParam }) => api.driftEvents(withCursor(q, pageParam), signal),
    initialPageParam: null as string | null,
    getNextPageParam: nextCursor,
  });
export const gapsQuery = (q: PageFilters<GapsQuery>) =>
  infiniteQueryOptions({
    queryKey: keys.gaps(q),
    queryFn: ({ signal, pageParam }) => api.gaps(withCursor(q, pageParam), signal),
    initialPageParam: null as string | null,
    getNextPageParam: nextCursor,
  });
export const driftIssueQuery = (q: DriftIssueQuery) =>
  queryOptions({ queryKey: keys.driftIssue(q), queryFn: ({ signal }) => api.driftIssue(q, signal) });
/** Raw provider JSON of one affected item, one side; loaded only when the reader asks for it. */
export const rawItemQuery = (q: RawItemQuery) =>
  queryOptions({ queryKey: keys.rawItem(q), queryFn: ({ signal }) => api.rawItem(q, signal) });
export const keyHistoryQuery = () =>
  queryOptions({ queryKey: keys.keyHistory, queryFn: ({ signal }) => api.keyHistory(signal) });
export const headsQuery = () => queryOptions({ queryKey: keys.heads, queryFn: ({ signal }) => api.heads(signal) });
export const changesQuery = (q: ChangesQuery) =>
  queryOptions({ queryKey: keys.changes(q), queryFn: ({ signal }) => api.changes(q, signal) });

export const weeklyQuery = (q: WeeklyQuery) =>
  queryOptions({ queryKey: keys.weekly(q), queryFn: ({ signal }) => api.weekly(q, signal) });

/**
 * The period pack preview (read-only), with its ETag: generating the pack sends it as If-Match, so
 * the server builds only the selection the person looked at (412 when the ledger moved since).
 */
export const packPreviewQuery = (q: PackPreviewQuery) =>
  queryOptions({ queryKey: keys.packPreview(q), queryFn: ({ signal }) => api.packPreviewTagged(q, signal) });

/** Whether a pack job has reached a final state. */
export const packJobDone = (state: string | undefined) =>
  state === "succeeded" || state === "failed" || state === "cancelled";

/** A pack job, polled every second until it is finished. */
export const packJobQuery = (jobId: string, pollMs = 1000) =>
  queryOptions({
    queryKey: keys.packJob(jobId),
    queryFn: ({ signal }) => api.packJob(jobId, signal),
    refetchInterval: (q) => (packJobDone(q.state.data?.state) ? false : pollMs),
  });

/** The alert delivery history (read only; needs alerts:admin, so 403 is an expected answer). */
export const alertDeliveriesQuery = (q: AlertDeliveriesQuery) =>
  queryOptions({ queryKey: keys.alertDeliveries(q), queryFn: ({ signal }) => api.alertDeliveries(q, signal) });

/**
 * The audit log, newest first (needs audit:read, so 403 is an expected answer). Each page's
 * nextCursor (absent on the last page) is the next, older page's cursor. Every load of a page is
 * itself recorded in the log, so a refetch shows the views that came after.
 */
export const auditQuery = (q: PageFilters<AuditQuery>) =>
  infiniteQueryOptions({
    queryKey: keys.audit(q),
    queryFn: ({ signal, pageParam }) => api.audit(withCursor(q, pageParam), signal),
    initialPageParam: null as string | null,
    getNextPageParam: (page) => page.nextCursor ?? null,
  });

/** Alert routes (alerts:admin), without secrets; 403 and 404 not-configured are expected answers. */
export const alertRoutesQuery = () =>
  queryOptions({ queryKey: keys.alertRoutes, queryFn: ({ signal }) => admin.alertRoutes(signal) });
/** External Auditor grants (auditors:grant), never their tokens. */
export const grantsQuery = () => queryOptions({ queryKey: keys.grants, queryFn: ({ signal }) => admin.grants(signal) });
/** The roles file, read only (users:admin). */
export const rolesQuery = () => queryOptions({ queryKey: keys.roles, queryFn: ({ signal }) => admin.roles(signal) });

/** Problems after which no response computed from the drift ledger may be shown any more. */
const LEDGER_FATAL = new Set(["ledger-unverified"]);

export function createQueryClient(): QueryClient {
  const client: QueryClient = new QueryClient({
    queryCache: new QueryCache({
      onError: (error, query) => {
        // Authentication is enabled and there is no valid session: let the server log the user in.
        // /me answering 401 only means "nobody to show" (the header shows nothing).
        if (error instanceof ApiError && error.status === 401 && query.queryKey[0] !== "me") {
          redirectToLogin();
          return;
        }
        // The server serves no ledger data while the ledger does not verify. Drop every cached
        // ledger response too, so no page can show data from before the failure: unused ones are
        // removed, ones on screen are reset (no data) and fetched again. Only queries that still
        // hold data match, so this cannot loop.
        if (error instanceof ApiError && LEDGER_FATAL.has(error.problemName)) {
          const stale = (q: Query) =>
            q.queryKey[0] === "ledger" && q.queryHash !== query.queryHash && q.state.data !== undefined;
          client.removeQueries({ predicate: (q) => stale(q) && q.getObserversCount() === 0 });
          void client.resetQueries({ predicate: stale });
        }
      },
    }),
    defaultOptions: {
      queries: {
        // The server answers with Cache-Control: no-store; always ask again on mount and focus.
        staleTime: 0,
        gcTime: 5 * 60 * 1000,
        refetchOnWindowFocus: true,
        // A problem document is an answer, not a transient failure: do not retry it.
        retry: (count, error) => !(error instanceof ApiError && error.status !== 0) && count < 2,
      },
    },
  });
  return client;
}
