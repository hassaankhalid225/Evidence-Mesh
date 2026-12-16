// Shared helpers for the E2E tests. The store is written by scripts/e2e.sh; run timestamps and run
// IDs are not fixed (the runs use the wall clock), so tests read them from the API.
import { expect, type APIRequestContext, type Page } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";

export const CHAT = "sim/chat/sim-chat-core/sim-list-all";
export const FILES = "sim/files/sim-files-core/sim-list-all";
export const MAIL = "sim/mail/sim-mail-core/sim-list-all";

/** The words a status badge may carry. */
export const STATUS_WORDS = ["PASS", "WARN", "FAIL", "INCONCLUSIVE", "SEED_INCOMPLETE", "Not tested"];

export function env(name: string): string {
  const v = process.env[name];
  if (!v) throw new Error(`${name} is not set: run the E2E tests with scripts/e2e.sh (make e2e)`);
  return v;
}

/** GET an API path and return its JSON body; fails the test on any non-2xx answer. */
export async function api<T>(request: APIRequestContext, path: string): Promise<T> {
  const res = await request.get(path);
  expect(res.status(), `${path}: ${await res.text()}`).toBe(200);
  return (await res.json()) as T;
}

export interface RunRef {
  runId: string;
  at: string;
  verdict: string;
}
export interface StreamSummary {
  stream: string;
  runs: number;
  fail: number;
  firstRunAt: string;
  lastRun: RunRef | null;
  openIssues: number;
  gapSlots: number;
}
export interface RunListItem {
  runId: string;
  seq: number;
  stream: string;
  at: string;
  verdict: string;
}

export async function streams(request: APIRequestContext): Promise<StreamSummary[]> {
  return (await api<{ streams: StreamSummary[] }>(request, "/api/v1/streams")).streams;
}

/** Every run of the store (newest first), following the cursor. */
export async function allRuns(request: APIRequestContext, query = ""): Promise<RunListItem[]> {
  const out: RunListItem[] = [];
  let cursor: string | null = null;
  do {
    const q: string = cursor ? `${query}&cursor=${encodeURIComponent(cursor)}` : query;
    const page: { runs: RunListItem[]; nextCursor: string | null } = await api(request, `/api/v1/runs?${q}`);
    out.push(...page.runs);
    cursor = page.nextCursor;
  } while (cursor);
  return out;
}

/** The first and last UTC day (YYYY-MM-DD) that hold a run, from the stream summaries. */
export async function runDays(request: APIRequestContext): Promise<{ first: string; last: string }> {
  const s = await streams(request);
  const firsts = s.map((x) => x.firstRunAt).sort();
  const lasts = s.flatMap((x) => (x.lastRun ? [x.lastRun.at] : [])).sort();
  const first = firsts[0];
  const last = lasts[lasts.length - 1];
  if (!first || !last) throw new Error("the store has no runs");
  return { first: first.slice(0, 10), last: last.slice(0, 10) };
}

/** ISO 8601 week (YYYY-Www) of a UTC timestamp. */
export function isoWeek(iso: string): string {
  const d = new Date(iso.slice(0, 10) + "T00:00:00Z");
  d.setUTCDate(d.getUTCDate() + 4 - (d.getUTCDay() || 7)); // Thursday of the same week
  const yearStart = Date.UTC(d.getUTCFullYear(), 0, 1);
  const week = Math.ceil(((d.getTime() - yearStart) / 86_400_000 + 1) / 7);
  return `${d.getUTCFullYear()}-W${String(week).padStart(2, "0")}`;
}

/** Waits for the page heading (h1) and for every "Loading" placeholder to go away. */
export async function pageReady(page: Page, title: string | RegExp): Promise<void> {
  await expect(page.getByRole("heading", { level: 1, name: title })).toBeVisible();
  await expect(page.getByText(/^Loading/)).toHaveCount(0);
}

/**
 * Runs axe-core (WCAG 2.0/2.1/2.2 A and AA rules, colour contrast included) in the real browser
 * and fails on any serious or critical violation.
 */
export async function expectNoSeriousA11yViolations(page: Page, what: string): Promise<void> {
  const r = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  const serious = r.violations
    .filter((v) => v.impact === "serious" || v.impact === "critical")
    .map((v) => `${v.id} (${v.impact}): ${v.help}; ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`);
  expect(serious, `axe on ${what}`).toEqual([]);
}

/** Presses Tab until `target` has focus (at most `max` presses); fails the test otherwise. */
export async function tabTo(page: Page, target: import("@playwright/test").Locator, max = 150): Promise<void> {
  for (let i = 0; i < max; i++) {
    await page.keyboard.press("Tab");
    if (await target.evaluate((el) => el === document.activeElement)) return;
  }
  throw new Error(`not reachable with Tab in ${max} presses: ${target.toString()}`);
}
