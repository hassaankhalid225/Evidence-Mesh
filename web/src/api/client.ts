// Typed client for the EvidenceMesh API v1 (internal/api/openapi.yaml).
// Same-origin, relative URLs only. No credentials, no caching of responses beyond TanStack Query's
// in-memory cache. Errors are RFC 9457 problem documents and are surfaced as ApiError. The only
// writes are the pack jobs (ADR-0024: POST to create, DELETE to cancel) and the administration
// settings (ADR-0023); every write sends the session's CSRF token (from GET /api/v1/me), and the
// browser sends the session cookie and its Origin with it.
import type { components, operations } from "./schema";

export type Schemas = components["schemas"];
export type Verdict = Schemas["Verdict"];
export type DriftStatus = Schemas["DriftStatus"];
export type LedgerState = Schemas["LedgerState"];
export type StreamList = Schemas["StreamList"];
export type StreamSummary = Schemas["StreamSummary"];
export type RunList = Schemas["RunList"];
export type RunSummary = Schemas["RunSummary"];
export type RunDetail = Schemas["RunDetail"];
export type Check = Schemas["Check"];
export type TrustSource = Schemas["TrustSource"];
export type DriftEventList = Schemas["DriftEventList"];
export type DriftEvent = Schemas["DriftEvent"];
export type DriftIssueList = Schemas["DriftIssueList"];
export type DriftIssue = Schemas["DriftIssue"];
export type DriftIssueDetail = Schemas["DriftIssueDetail"];
export type IssueRun = Schemas["IssueRun"];
export type IssueFinding = Schemas["IssueFinding"];
export type AffectedItem = Schemas["AffectedItem"];
export type ItemSnapshot = Schemas["ItemSnapshot"];
export type ConfigSide = Schemas["ConfigSide"];
export type RuleInfo = Schemas["RuleInfo"];
export type GapList = Schemas["GapList"];
export type Gap = Schemas["Gap"];
export type ChangeList = Schemas["ChangeList"];
export type Change = Schemas["Change"];
export type HeadList = Schemas["HeadList"];
export type PublishedHead = Schemas["PublishedHead"];
export type Health = Schemas["Health"];
/** GET /api/v1/me: a signed-in person, an API token, or {method: "none"} (no authentication). */
export type Me = Schemas["Me"];
export type AuthMethods = Schemas["AuthMethods"];
export type AuthMethod = Schemas["AuthMethod"];
/** One active External Auditor grant of the caller (ADR-0013 §4). */
export type MeGrant = Schemas["MeGrant"];
/** An organisation of a server with several organisations (ADR-0018). */
export type MeOrganisation = Schemas["MeOrganisation"];
export type WeeklyReport = Schemas["WeeklyReport"];
export type WeeklyStream = Schemas["WeeklyStream"];
export type WeeklyStatus = Schemas["WeeklyStatus"];
export type PackPreview = Schemas["PackPreview"];
export type PackRun = Schemas["PackRun"];
export type PackStreamSummary = Schemas["PackStreamSummary"];
export type AlertDeliveryList = Schemas["AlertDeliveryList"];
export type AlertDelivery = Schemas["AlertDelivery"];
export type AlertDeliveryAttempt = Schemas["AlertDeliveryAttempt"];
export type AuditPage = Schemas["AuditPage"];
export type AuditEntry = Schemas["AuditEntry"];
export type AuditOutcome = Schemas["AuditOutcome"];
/** Raw provider JSON of one affected item in one run (GET /api/v1/drift/issues/raw). */
export type RawItem = Schemas["RawItem"];
export type RawRequest = Schemas["RawRequest"];
/** What a run's own ledger entry recorded about drift (RunDetail.drift). */
export type RunDrift = Schemas["RunDrift"];
/** The publisher key history and the server's check of it (GET /api/v1/keys/history). */
export type KeyHistory = Schemas["KeyHistory"];
/** Administration (ADR-0023). Secrets are write-only: a route shows a webhook URL's fingerprint only. */
export type AlertRoute = Schemas["AlertRoute"];
export type AlertRouteList = Schemas["AlertRouteList"];
export type AlertRouteInput = Schemas["AlertRouteInput"];
export type AlertRouteMatch = Schemas["AlertRouteMatch"];
export type AlertTestResult = Schemas["AlertTestResult"];
export type AuditorGrant = Schemas["AuditorGrant"];
export type AuditorGrantList = Schemas["AuditorGrantList"];
export type AuditorGrantInput = Schemas["AuditorGrantInput"];
export type AuditorGrantCreated = Schemas["AuditorGrantCreated"];
export type RolesView = Schemas["RolesView"];
/** A server-side pack generation job (ADR-0024) and what creates one. */
export type PackJob = Schemas["PackJob"];
export type PackJobRequest = Schemas["PackJobRequest"];
export type PackJobState = Schemas["PackJobState"];

type QueryOf<Op extends keyof operations> = operations[Op] extends { parameters: { query?: infer Q } }
  ? NonNullable<Q>
  : never;
export type RunsQuery = QueryOf<"listRuns">;
export type DriftIssuesQuery = QueryOf<"listDriftIssues">;
export type DriftEventsQuery = QueryOf<"listDriftEvents">;
export type GapsQuery = QueryOf<"listGaps">;
export type DriftIssueQuery = QueryOf<"getDriftIssue">;
export type ChangeEventQuery = QueryOf<"getChangeEvent">;
export type RawItemQuery = QueryOf<"getDriftIssueRawItem">;
/**
 * The filters and page size of a paginated list: its query without the cursor, which the infinite
 * query supplies page by page. The page size (limit) is part of the query key, so changing it
 * loads the list again from the first page.
 */
export type PageFilters<Q> = Omit<Q, "cursor">;
export type ChangesQuery = QueryOf<"listChanges">;
export type WeeklyQuery = QueryOf<"getWeeklyReport">;
export type PackPreviewQuery = QueryOf<"previewPeriodPack">;
export type AlertDeliveriesQuery = QueryOf<"listAlertDeliveries">;
export type AuditQuery = QueryOf<"listAuditEntries">;

export const API_BASE = "/api/v1";

/** Problem types the API declares (Schemas["Problem"]["type"]). */
export type ProblemType = Schemas["Problem"]["type"];
export const PROBLEM_PREFIX = "https://evidencemesh.io/problems/";

/**
 * A problem document as received. `type` is kept as a plain string so a problem type added to the
 * server later is still shown (with its own title and detail) instead of being dropped.
 */
export interface ProblemDetails {
  type: string;
  title: string;
  status: number;
  detail: string;
  /** The request ID (RFC 9457 extension member), equal to the X-Request-Id header. */
  requestId?: string;
}

/** The short name of a problem type, e.g. "ledger-unverified"; "" when not one of ours. */
export function problemName(p: ProblemDetails | null): string {
  if (!p || !p.type.startsWith(PROBLEM_PREFIX)) return "";
  return p.type.slice(PROBLEM_PREFIX.length);
}

export class ApiError extends Error {
  /** HTTP status; 0 when the request did not complete (network error). */
  readonly status: number;
  /** The RFC 9457 document, when the server sent one. */
  readonly problem: ProblemDetails | null;
  /** The request path (relative). */
  readonly path: string;
  /** The server's request ID (X-Request-Id response header), when it sent one: quote it to the operator. */
  readonly requestId: string | null;
  /** The request method (GET for every read). */
  readonly method: string;

  constructor(
    message: string,
    status: number,
    problem: ProblemDetails | null,
    path: string,
    requestId: string | null = null,
    method = "GET",
  ) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.problem = problem;
    this.path = path;
    this.requestId = requestId;
    this.method = method;
  }

  get problemName(): string {
    return problemName(this.problem);
  }
}

function isProblem(v: unknown): v is ProblemDetails {
  if (typeof v !== "object" || v === null) return false;
  const o = v as Record<string, unknown>;
  return (
    typeof o["type"] === "string" &&
    typeof o["title"] === "string" &&
    typeof o["status"] === "number" &&
    typeof o["detail"] === "string"
  );
}

/** Builds a relative API URL; undefined, null and "" parameters are left out. */
export function apiUrl(path: string, query?: Record<string, string | number | boolean | undefined | null>): string {
  const params = new URLSearchParams();
  if (query) {
    for (const [k, v] of Object.entries(query)) {
      if (v === undefined || v === null || v === "") continue;
      params.set(k, String(v));
    }
  }
  const qs = params.toString();
  return API_BASE + path + (qs ? `?${qs}` : "");
}

/** A request ID worth showing: printable ASCII without spaces, at most 128 characters. */
function printableId(v: string | null | undefined): string | null {
  return v && /^[\x21-\x7e]{1,128}$/.test(v) ? v : null;
}

/** The X-Request-Id header (emserver sends one on every response), when present and printable. */
function requestIdOf(res: Response): string | null {
  return printableId(res.headers.get("X-Request-Id"));
}

/** Reads a failed response's problem document (if any) and returns the ApiError to throw. */
async function errorOf(res: Response, url: string, method: string): Promise<ApiError> {
  const contentType = res.headers.get("Content-Type") ?? "";
  let problem: ProblemDetails | null = null;
  if (contentType.includes("application/problem+json") || contentType.includes("application/json")) {
    try {
      const body: unknown = await res.json();
      if (isProblem(body)) problem = body;
    } catch {
      // not a problem document; reported with the status only
    }
  }
  // The header first; a problem document repeats it as requestId (kept when a proxy drops headers).
  const id = requestIdOf(res) ?? printableId(problem?.requestId);
  return new ApiError(problem?.detail ?? `HTTP ${res.status}`, res.status, problem, url, id, method);
}

/** What request() sends besides the method and URL. */
interface RequestOptions {
  body?: unknown;
  headers?: Record<string, string>;
  signal?: AbortSignal | undefined;
}

// --- Writes (ADR-0023) ---------------------------------------------------------------------------

/**
 * The session's CSRF token, from the last GET /api/v1/me (only a signed-in person has one; API
 * tokens and servers without authentication need none). Kept in memory only.
 */
let csrfToken: string | null = null;

/** Remembers the CSRF token of the /me answer (called by api.me). */
export function rememberCsrf(me: Me): void {
  csrfToken = me.method === "session" ? (me.csrfToken ?? null) : null;
}

/** The headers every write carries besides its own: the session's CSRF token, when there is one. */
function writeHeaders(): Record<string, string> {
  return csrfToken ? { "X-CSRF-Token": csrfToken } : {};
}

/** A JSON answer with its entity tag (the ETag header), when the server sent one. */
export interface Tagged<T> {
  data: T;
  etag: string | null;
}

/**
 * Sends one request to the API and returns the JSON answer with its ETag. Throws ApiError for
 * anything but a 2xx JSON response. A body is sent as application/json.
 */
async function request<T>(method: "GET" | "POST" | "DELETE", url: string, opts: RequestOptions = {}): Promise<Tagged<T>> {
  let res: Response;
  const headers: Record<string, string> = {
    Accept: "application/json, application/problem+json",
    ...(method === "GET" ? {} : writeHeaders()),
    ...opts.headers,
  };
  if (opts.body !== undefined) headers["Content-Type"] = "application/json";
  try {
    res = await fetch(url, {
      method,
      headers,
      credentials: "same-origin",
      cache: "no-store",
      redirect: "error",
      ...(opts.body !== undefined ? { body: JSON.stringify(opts.body) } : {}),
      ...(opts.signal ? { signal: opts.signal } : {}),
    });
  } catch (err) {
    if (err instanceof DOMException && err.name === "AbortError") throw err;
    throw new ApiError("The API could not be reached.", 0, null, url, null, method);
  }
  const contentType = res.headers.get("Content-Type") ?? "";
  const requestId = requestIdOf(res);
  if (!res.ok) throw await errorOf(res, url, method);
  if (!contentType.includes("application/json")) {
    throw new ApiError(`Unexpected response type "${contentType}".`, res.status, null, url, requestId, method);
  }
  try {
    return { data: (await res.json()) as T, etag: res.headers.get("ETag") };
  } catch {
    throw new ApiError("The response is not valid JSON.", res.status, null, url, requestId, method);
  }
}

/** GETs JSON from the API. Throws ApiError for anything but a 2xx JSON response. */
export async function getJSON<T>(url: string, signal?: AbortSignal): Promise<T> {
  return (await request<T>("GET", url, { signal })).data;
}

/** How a pack job is created: an Idempotency-Key (draft-ietf-httpapi-idempotency-key-header) and If-Match. */
export interface CreatePackJobOptions {
  /** Sent as an RFC 9651 String; the same key and request return the same job. */
  idempotencyKey?: string;
  /** The ETag of the preview the person looked at: 412 when the preview has changed since. */
  ifMatch?: string | null;
}

/**
 * A new Idempotency-Key: printable ASCII without quotes or backslashes, so no escaping is needed.
 * Each write gets its own; a network-level resend of the same request carries the same key, and
 * the pages disable a button while its write runs.
 */
export function newIdempotencyKey(): string {
  const c = typeof crypto !== "undefined" ? crypto : undefined;
  if (c?.randomUUID) return c.randomUUID();
  const b = new Uint8Array(16);
  c?.getRandomValues(b);
  return Array.from(b, (x) => x.toString(16).padStart(2, "0")).join("");
}

export interface WriteResult<T> {
  status: number;
  /** The response body; undefined for 204 No Content. */
  data: T | undefined;
  /** The ETag header (a resource version for If-Match), when sent. */
  etag: string | null;
}

/**
 * Sends one write. JSON body, the session's CSRF token, an Idempotency-Key (quoted, an RFC 9651
 * String) and If-Match when given. Throws ApiError for anything but a 2xx answer.
 */
export async function sendJSON<T>(
  method: "POST" | "PUT" | "DELETE",
  url: string,
  body?: unknown,
  opts: { ifMatch?: string; idempotencyKey?: string } = {},
): Promise<WriteResult<T>> {
  const headers: Record<string, string> = {
    Accept: "application/json, application/problem+json",
    "Idempotency-Key": `"${opts.idempotencyKey ?? newIdempotencyKey()}"`,
    ...writeHeaders(),
  };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  if (opts.ifMatch) headers["If-Match"] = opts.ifMatch;
  let res: Response;
  try {
    res = await fetch(url, {
      method,
      headers,
      credentials: "same-origin",
      cache: "no-store",
      redirect: "error",
      ...(body !== undefined ? { body: JSON.stringify(body) } : {}),
    });
  } catch {
    throw new ApiError("The API could not be reached.", 0, null, url, null, method);
  }
  if (!res.ok) throw await errorOf(res, url, method);
  const etag = res.headers.get("ETag");
  if (res.status === 204) return { status: 204, data: undefined, etag };
  const contentType = res.headers.get("Content-Type") ?? "";
  if (!contentType.includes("application/json")) {
    throw new ApiError(`Unexpected response type "${contentType}".`, res.status, null, url, requestIdOf(res), method);
  }
  try {
    return { status: res.status, data: (await res.json()) as T, etag };
  } catch {
    throw new ApiError("The response is not valid JSON.", res.status, null, url, requestIdOf(res), method);
  }
}

const seg = (s: string) => encodeURIComponent(s);

/** The administration writes and reads (ADR-0023). */
export const admin = {
  alertRoutes: (signal?: AbortSignal) => getJSON<AlertRouteList>(apiUrl("/alerts/routes"), signal),
  createAlertRoute: (input: AlertRouteInput) => sendJSON<AlertRoute>("POST", apiUrl("/alerts/routes"), input),
  updateAlertRoute: (name: string, input: AlertRouteInput, etag: string) =>
    sendJSON<AlertRoute>("PUT", apiUrl(`/alerts/routes/${seg(name)}`), input, { ifMatch: etag }),
  deleteAlertRoute: (name: string, etag: string) =>
    sendJSON<never>("DELETE", apiUrl(`/alerts/routes/${seg(name)}`), undefined, { ifMatch: etag }),
  testAlertRoute: (name: string) => sendJSON<AlertTestResult>("POST", apiUrl(`/alerts/routes/${seg(name)}/test`)),
  grants: (signal?: AbortSignal) => getJSON<AuditorGrantList>(apiUrl("/grants"), signal),
  createGrant: (input: AuditorGrantInput) => sendJSON<AuditorGrantCreated>("POST", apiUrl("/grants"), input),
  revokeGrant: (name: string) => sendJSON<AuditorGrant>("POST", apiUrl(`/grants/${seg(name)}/revoke`)),
  roles: (signal?: AbortSignal) => getJSON<RolesView>(apiUrl("/admin/roles"), signal),
};

export const api = {
  health: (signal?: AbortSignal) => getJSON<Health>(apiUrl("/health"), signal),
  me: async (signal?: AbortSignal) => {
    const me = await getJSON<Me>(apiUrl("/me"), signal);
    rememberCsrf(me);
    return me;
  },
  authMethods: (signal?: AbortSignal) => getJSON<AuthMethods>(apiUrl("/auth/methods"), signal),
  streams: (signal?: AbortSignal) => getJSON<StreamList>(apiUrl("/streams"), signal),
  runs: (q: RunsQuery, signal?: AbortSignal) => getJSON<RunList>(apiUrl("/runs", q), signal),
  run: (runId: string, signal?: AbortSignal) =>
    getJSON<RunDetail>(apiUrl(`/runs/${encodeURIComponent(runId)}`), signal),
  driftIssues: (q: DriftIssuesQuery, signal?: AbortSignal) =>
    getJSON<DriftIssueList>(apiUrl("/drift/issues", q), signal),
  driftIssue: (q: DriftIssueQuery, signal?: AbortSignal) =>
    getJSON<DriftIssueDetail>(apiUrl("/drift/issues/detail", q), signal),
  driftEvents: (q: DriftEventsQuery, signal?: AbortSignal) =>
    getJSON<DriftEventList>(apiUrl("/drift/events", q), signal),
  gaps: (q: GapsQuery, signal?: AbortSignal) => getJSON<GapList>(apiUrl("/gaps", q), signal),
  heads: (signal?: AbortSignal) => getJSON<HeadList>(apiUrl("/heads"), signal),
  changes: (q: ChangesQuery, signal?: AbortSignal) => getJSON<ChangeList>(apiUrl("/changes", q), signal),
  weekly: (q: WeeklyQuery, signal?: AbortSignal) => getJSON<WeeklyReport>(apiUrl("/weekly", q), signal),
  packPreview: (q: PackPreviewQuery, signal?: AbortSignal) => getJSON<PackPreview>(apiUrl("/packs/preview", q), signal),
  alertDeliveries: (q: AlertDeliveriesQuery, signal?: AbortSignal) =>
    getJSON<AlertDeliveryList>(apiUrl("/alerts/deliveries", q), signal),
  audit: (q: AuditQuery, signal?: AbortSignal) => getJSON<AuditPage>(apiUrl("/audit", q), signal),
  rawItem: (q: RawItemQuery, signal?: AbortSignal) => getJSON<RawItem>(apiUrl("/drift/issues/raw", q), signal),
  keyHistory: (signal?: AbortSignal) => getJSON<KeyHistory>(apiUrl("/keys/history"), signal),
  /** The pack preview with its ETag, which a pack job can send as If-Match. */
  packPreviewTagged: (q: PackPreviewQuery, signal?: AbortSignal) =>
    request<PackPreview>("GET", apiUrl("/packs/preview", q), { signal }),
  /** Starts generating a pack on the server (202 Accepted: the job, not yet done). */
  createPackJob: async (req: PackJobRequest, opts: CreatePackJobOptions = {}) => {
    const headers: Record<string, string> = {};
    if (opts.idempotencyKey) headers["Idempotency-Key"] = `"${opts.idempotencyKey}"`;
    if (opts.ifMatch) headers["If-Match"] = opts.ifMatch;
    return (await request<PackJob>("POST", apiUrl("/packs/jobs"), { body: req, headers })).data;
  },
  packJob: (jobId: string, signal?: AbortSignal) =>
    getJSON<PackJob>(apiUrl(`/packs/jobs/${encodeURIComponent(jobId)}`), signal),
  cancelPackJob: async (jobId: string) =>
    (await request<PackJob>("DELETE", apiUrl(`/packs/jobs/${encodeURIComponent(jobId)}`))).data,
};

/** Links the app opens in a new tab or offers for subscription (never fetched by the app). */
export const reportUrl = (runId: string) => `${API_BASE}/runs/${encodeURIComponent(runId)}/report`;
export const weeklyReportUrl = (week: string) => apiUrl("/weekly/report", { week });
/** Downloads (attachments): plain links, so the browser sends the same-origin session cookie. */
export const packUrl = (runId: string) => `${API_BASE}/runs/${encodeURIComponent(runId)}/pack`;
/** The ZIP a succeeded pack job wrote (ADR-0024). */
export const packJobDownloadUrl = (jobId: string) => `${API_BASE}/packs/jobs/${encodeURIComponent(jobId)}/download`;
export const reportPdfUrl = (runId: string) => `${API_BASE}/runs/${encodeURIComponent(runId)}/report.pdf`;
export const weeklyPdfUrl = (week: string) => apiUrl("/weekly/report.pdf", { week });
/** The Change Event of one drift issue: change-event/v1 JSON, or the same data as an HTML page. */
export const changeEventUrl = (q: ChangeEventQuery) => apiUrl("/drift/issues/change-event", q);
/** The raw signed publisher key history (history.jsonl), for offline checking with emverify. */
export const KEY_HISTORY_FILE_URL = `${API_BASE}/keys/history.jsonl`;
export const FEED_URL = `${API_BASE}/feed.atom`;
/** The same drift feed items as JSON Feed 1.1 (application/feed+json). */
export const JSON_FEED_URL = `${API_BASE}/feed.json`;
export const OPENAPI_URL = `${API_BASE}/openapi.yaml`;
/** The whole audit log with a tree head signed now (ADR-0021), for `emverify audit`. */
export const AUDIT_EXPORT_URL = `${API_BASE}/audit/export`;
