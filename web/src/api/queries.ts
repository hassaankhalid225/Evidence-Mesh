// TanStack Query definitions. Query keys start with "ledger" for every response computed from the
// drift ledger, so all of them can be dropped at once when the ledger stops verifying.
import { QueryCache, QueryClient, queryOptions, type Query } from "@tanstack/react-query";
import { redirectToLogin } from "../lib/auth";
import {
  ApiError,
  api,
  type ChangesQuery,
  type DriftEventsQuery,
  type DriftIssuesQuery,
  type GapsQuery,
  type RunsQuery,
  type WeeklyQuery,
} from "./client";

export const keys = {
  health: ["health"] as const,
  me: ["me"] as const,
  streams: ["ledger", "streams"] as const,
  runs: (q: RunsQuery) => ["ledger", "runs", q] as const,
  run: (id: string) => ["ledger", "run", id] as const,
  driftIssues: (q: DriftIssuesQuery) => ["ledger", "drift", "issues", q] as const,
  driftEvents: (q: DriftEventsQuery) => ["ledger", "drift", "events", q] as const,
  gaps: (q: GapsQuery) => ["ledger", "gaps", q] as const,
  heads: ["ledger", "heads"] as const,
  changes: (q: ChangesQuery) => ["changes", q] as const,
  weekly: (q: WeeklyQuery) => ["ledger", "weekly", q] as const,
};

export const healthQuery = () => queryOptions({ queryKey: keys.health, queryFn: ({ signal }) => api.health(signal) });
/** Who is signed in. 404 (no auth on the server) and 401 are expected answers: never retried. */
export const meQuery = () => queryOptions({ queryKey: keys.me, queryFn: ({ signal }) => api.me(signal), retry: false });
export const streamsQuery = () =>
  queryOptions({ queryKey: keys.streams, queryFn: ({ signal }) => api.streams(signal) });
export const runsQuery = (q: RunsQuery) =>
  queryOptions({ queryKey: keys.runs(q), queryFn: ({ signal }) => api.runs(q, signal) });
export const runQuery = (id: string) =>
  queryOptions({ queryKey: keys.run(id), queryFn: ({ signal }) => api.run(id, signal) });
export const driftIssuesQuery = (q: DriftIssuesQuery) =>
  queryOptions({ queryKey: keys.driftIssues(q), queryFn: ({ signal }) => api.driftIssues(q, signal) });
export const driftEventsQuery = (q: DriftEventsQuery) =>
  queryOptions({ queryKey: keys.driftEvents(q), queryFn: ({ signal }) => api.driftEvents(q, signal) });
export const gapsQuery = (q: GapsQuery) =>
  queryOptions({ queryKey: keys.gaps(q), queryFn: ({ signal }) => api.gaps(q, signal) });
export const headsQuery = () => queryOptions({ queryKey: keys.heads, queryFn: ({ signal }) => api.heads(signal) });
export const changesQuery = (q: ChangesQuery) =>
  queryOptions({ queryKey: keys.changes(q), queryFn: ({ signal }) => api.changes(q, signal) });

export const weeklyQuery = (q: WeeklyQuery) =>
  queryOptions({ queryKey: keys.weekly(q), queryFn: ({ signal }) => api.weekly(q, signal) });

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
