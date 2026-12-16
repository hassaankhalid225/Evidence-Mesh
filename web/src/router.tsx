import { createRootRoute, createRoute, createRouter, type RouterHistory } from "@tanstack/react-router";
import { Layout } from "./components/Layout";
import { NotFoundPage } from "./routes/NotFound";
import { OverviewPage } from "./routes/Overview";
import { RunsPage } from "./routes/Runs";
import { RunPage } from "./routes/Run";
import { CompareRunsPage } from "./routes/CompareRuns";
import { DriftPage } from "./routes/Drift";
import { DriftIssuePage } from "./routes/DriftIssue";
import { GapsPage } from "./routes/Gaps";
import { ChangesPage } from "./routes/Changes";
import { WeeklyPage } from "./routes/Weekly";
import { PacksPage } from "./routes/Packs";
import { AlertDeliveriesPage, AlertDeliveryPage } from "./routes/AlertDeliveries";
import { ISO_WEEK_RE } from "./lib/isoweek";
import { isUtcDate } from "./lib/period";
import { nonNegInt, oneOf, parseSearch, str, stringifySearch } from "./lib/search";

export const VERDICTS = ["PASS", "WARN", "FAIL", "INCONCLUSIVE", "SEED_INCOMPLETE"] as const;
export const ISSUE_STATUSES = ["open", "all", "suspected", "confirmed", "flaky", "resolved"] as const;
export const DELIVERY_STATES = ["delivered", "pending", "failed"] as const;

export interface RunsSearch {
  stream?: string | undefined;
  verdict?: (typeof VERDICTS)[number] | undefined;
  cursor?: string | undefined;
}
/** Run comparison: the two run IDs as typed (checked on the page, so a bad ID is reported). */
export interface CompareSearch {
  a?: string | undefined;
  b?: string | undefined;
}

export interface DriftSearch {
  status?: (typeof ISSUE_STATUSES)[number] | undefined;
  stream?: string | undefined;
}
export interface DriftIssueSearch {
  stream?: string | undefined;
  signature?: string | undefined;
}
export interface StreamSearch {
  stream?: string | undefined;
}
export interface ChangesSearch {
  candidates?: "true" | undefined;
  source?: string | undefined;
  before?: number | undefined;
}

export interface WeeklySearch {
  week?: string | undefined;
}

/** Packs page: first and last day (UTC dates, YYYY-MM-DD) and comma-separated streams. */
export interface PacksSearch {
  from?: string | undefined;
  to?: string | undefined;
  streams?: string | undefined;
}

/** Alert deliveries page: only deliveries in this state (none: every state). */
export interface AlertDeliveriesSearch {
  state?: (typeof DELIVERY_STATES)[number] | undefined;
}

const rootRoute = createRootRoute({ component: Layout, notFoundComponent: NotFoundPage });

const overviewRoute = createRoute({ getParentRoute: () => rootRoute, path: "/", component: OverviewPage });

const runsRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/runs",
  validateSearch: (s: Record<string, unknown>): RunsSearch => ({
    stream: str(s["stream"]),
    verdict: oneOf(s["verdict"], VERDICTS),
    cursor: str(s["cursor"]),
  }),
  component: RunsPage,
});

const runRoute = createRoute({ getParentRoute: () => rootRoute, path: "/runs/$runId", component: RunPage });

// A static segment ranks before the $runId parameter, so /runs/compare is never read as a run ID.
const compareRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/runs/compare",
  validateSearch: (s: Record<string, unknown>): CompareSearch => ({ a: str(s["a"], 64), b: str(s["b"], 64) }),
  component: CompareRunsPage,
});

const driftRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/drift",
  validateSearch: (s: Record<string, unknown>): DriftSearch => ({
    status: oneOf(s["status"], ISSUE_STATUSES),
    stream: str(s["stream"]),
  }),
  component: DriftPage,
});

const driftIssueRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/drift/issue",
  validateSearch: (s: Record<string, unknown>): DriftIssueSearch => ({
    stream: str(s["stream"]),
    signature: str(s["signature"]),
  }),
  component: DriftIssuePage,
});

const gapsRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/gaps",
  validateSearch: (s: Record<string, unknown>): StreamSearch => ({ stream: str(s["stream"]) }),
  component: GapsPage,
});

const changesRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/changes",
  validateSearch: (s: Record<string, unknown>): ChangesSearch => ({
    candidates: oneOf(s["candidates"], ["true"] as const),
    source: str(s["source"]),
    before: nonNegInt(s["before"]),
  }),
  component: ChangesPage,
});

const weeklyRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/weekly",
  validateSearch: (s: Record<string, unknown>): WeeklySearch => {
    const week = str(s["week"], 8);
    return { week: week && ISO_WEEK_RE.test(week) ? week : undefined };
  },
  component: WeeklyPage,
});

const packsRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/packs",
  validateSearch: (s: Record<string, unknown>): PacksSearch => {
    const from = str(s["from"], 10);
    const to = str(s["to"], 10);
    return {
      from: from && isUtcDate(from) ? from : undefined,
      to: to && isUtcDate(to) ? to : undefined,
      streams: str(s["streams"], 8192),
    };
  },
  component: PacksPage,
});

const alertDeliveriesRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/alerts",
  validateSearch: (s: Record<string, unknown>): AlertDeliveriesSearch => ({
    state: oneOf(s["state"], DELIVERY_STATES),
  }),
  component: AlertDeliveriesPage,
});

const alertDeliveryRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/alerts/$deliveryId",
  component: AlertDeliveryPage,
});

const routeTree = rootRoute.addChildren([
  overviewRoute,
  runsRoute,
  runRoute,
  compareRoute,
  driftRoute,
  driftIssueRoute,
  gapsRoute,
  weeklyRoute,
  packsRoute,
  changesRoute,
  alertDeliveriesRoute,
  alertDeliveryRoute,
]);

export function createAppRouter(history?: RouterHistory) {
  return createRouter({
    routeTree,
    parseSearch,
    stringifySearch,
    defaultPreload: false,
    ...(history ? { history } : {}),
  });
}

declare module "@tanstack/react-router" {
  interface Register {
    router: ReturnType<typeof createAppRouter>;
  }
}
