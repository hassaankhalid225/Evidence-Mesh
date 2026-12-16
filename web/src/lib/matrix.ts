// Provider × evidence-type matrix (PRD FR-WEB-01, UJ-1), computed from GET /api/v1/streams. A cell
// groups every test stream "provider/evidenceType/fixture/recipe" of one provider and evidence
// type. The status rules are fixed and shown on the page (matrixRules); nothing is inferred beyond
// what the stream summaries say.
import type { StreamSummary, Verdict } from "../api/client";
import { splitStream } from "./format";

export type CellStatus = Verdict | "NOT_TESTED";

/** Severity order of a latest verdict: the most severe one decides a cell's status. */
const severity: Record<Verdict, number> = { FAIL: 4, WARN: 3, INCONCLUSIVE: 2, SEED_INCOMPLETE: 2, PASS: 1 };

export const matrixRules = [
  "Status: the most severe latest verdict among the cell's test streams (FAIL, then WARN, then INCONCLUSIVE or SEED_INCOMPLETE, then PASS).",
  "Not tested: the ledger records no run for the cell, or no test stream exists for that provider and evidence type.",
  "Last PASS: when every stream of the cell has passed, the oldest of their latest PASS runs, so every stream has a PASS at or after it.",
] as const;

export interface CellRun {
  stream: string;
  runId: string;
  at: string;
}

export interface MatrixCell {
  provider: string;
  evidenceType: string;
  /** The cell's streams, sorted by name. */
  streams: StreamSummary[];
  status: CellStatus;
  /** Streams with no run recorded. */
  untested: number;
  /** The newest latest run of the cell's streams; null when none ran. */
  lastRun: (CellRun & { verdict: Verdict }) | null;
  /** The oldest of the streams' latest PASS (see matrixRules); null when a stream that ran never passed, or none ran. */
  lastPass: CellRun | null;
  /** Streams that ran but never passed. */
  neverPassed: number;
  openIssues: number;
  /** The only stream with open drift issues, when exactly one has them (for a filtered link). */
  issueStream: string | null;
  gapSlots: number;
  /** The only stream with gap slots, when exactly one has them. */
  gapStream: string | null;
}

export interface Matrix {
  providers: string[];
  evidenceTypes: string[];
  /** Cells by cellKey(provider, evidenceType); a missing key is a combination without any stream. */
  cells: Map<string, MatrixCell>;
  /** Streams whose name is not provider/evidenceType/fixture/recipe: not in the matrix. */
  other: StreamSummary[];
}

export const cellKey = (provider: string, evidenceType: string) => `${provider}\u0000${evidenceType}`;

const byName = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);
const time = (iso: string) => Date.parse(iso);

function onlyOne(streams: StreamSummary[], pick: (s: StreamSummary) => number): string | null {
  const matching = streams.filter((s) => pick(s) > 0);
  return matching.length === 1 && matching[0] ? matching[0].stream : null;
}

function buildCell(provider: string, evidenceType: string, streams: StreamSummary[]): MatrixCell {
  let status: CellStatus = "NOT_TESTED";
  let lastRun: MatrixCell["lastRun"] = null;
  let ran = 0;
  let neverPassed = 0;
  let lastPass: CellRun | null = null;
  for (const s of streams) {
    const r = s.lastRun;
    if (!r) continue;
    ran++;
    if (status === "NOT_TESTED" || severity[r.verdict] > severity[status]) status = r.verdict;
    if (!lastRun || time(r.at) > time(lastRun.at))
      lastRun = { stream: s.stream, runId: r.runId, at: r.at, verdict: r.verdict };
    const p = s.lastPass;
    if (!p) neverPassed++;
    else if (!lastPass || time(p.at) < time(lastPass.at)) lastPass = { stream: s.stream, runId: p.runId, at: p.at };
  }
  if (neverPassed > 0) lastPass = null;
  return {
    provider,
    evidenceType,
    streams,
    status,
    untested: streams.length - ran,
    lastRun,
    lastPass,
    neverPassed,
    openIssues: streams.reduce((n, s) => n + s.openIssues, 0),
    issueStream: onlyOne(streams, (s) => s.openIssues),
    gapSlots: streams.reduce((n, s) => n + s.gapSlots, 0),
    gapStream: onlyOne(streams, (s) => s.gapSlots),
  };
}

/** Groups stream summaries into the provider × evidence-type matrix. Deterministic: rows, columns and streams are sorted. */
export function buildMatrix(streams: StreamSummary[]): Matrix {
  const groups = new Map<string, { provider: string; evidenceType: string; streams: StreamSummary[] }>();
  const providers = new Set<string>();
  const types = new Set<string>();
  const other: StreamSummary[] = [];
  for (const s of [...streams].sort((a, b) => byName(a.stream, b.stream))) {
    const p = splitStream(s.stream);
    if (!p) {
      other.push(s);
      continue;
    }
    providers.add(p.provider);
    types.add(p.evidenceType);
    const k = cellKey(p.provider, p.evidenceType);
    const g = groups.get(k) ?? { provider: p.provider, evidenceType: p.evidenceType, streams: [] };
    g.streams.push(s);
    groups.set(k, g);
  }
  const cells = new Map<string, MatrixCell>();
  for (const [k, g] of groups) cells.set(k, buildCell(g.provider, g.evidenceType, g.streams));
  return { providers: [...providers].sort(byName), evidenceTypes: [...types].sort(byName), cells, other };
}
