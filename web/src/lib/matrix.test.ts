import { describe, expect, it } from "vitest";
import type { StreamSummary, Verdict } from "../api/client";
import { buildMatrix, cellKey } from "./matrix";

const run = (n: number, verdict: Verdict) => ({
  runId: `run_${String(n).padStart(32, "0")}`,
  at: `2026-12-1${n}T09:00:00Z`,
  verdict,
});

function stream(name: string, over: Partial<StreamSummary> = {}): StreamSummary {
  return {
    stream: name,
    runs: 1,
    pass: 1,
    warn: 0,
    fail: 0,
    inconclusive: 0,
    firstRunAt: "2026-12-10T09:00:00Z",
    lastRun: run(1, "PASS"),
    lastPass: run(1, "PASS"),
    openIssues: 0,
    gapSlots: 0,
    ...over,
  };
}

describe("buildMatrix", () => {
  it("groups streams by provider and evidence type, sorted, and leaves odd names out", () => {
    const m = buildMatrix([
      stream("slack/chat/f/r"),
      stream("m365/mail/f/r"),
      stream("m365/chat/f/r"),
      stream("m365/mail/f2/r"),
      stream("not-a-stream-name"),
    ]);
    expect(m.providers).toEqual(["m365", "slack"]);
    expect(m.evidenceTypes).toEqual(["chat", "mail"]);
    expect(m.cells.get(cellKey("m365", "mail"))?.streams.map((s) => s.stream)).toEqual([
      "m365/mail/f/r",
      "m365/mail/f2/r",
    ]);
    expect(m.cells.has(cellKey("slack", "mail"))).toBe(false); // no stream: the page says "not tested"
    expect(m.other.map((s) => s.stream)).toEqual(["not-a-stream-name"]);
    expect(buildMatrix([]).providers).toEqual([]);
  });

  it("takes the most severe latest verdict, the newest last run and the oldest last PASS", () => {
    const m = buildMatrix([
      stream("p/t/a/r", { lastRun: run(5, "PASS"), lastPass: run(5, "PASS") }),
      stream("p/t/b/r", { lastRun: run(4, "FAIL"), lastPass: run(2, "PASS"), openIssues: 2 }),
      stream("p/t/c/r", { lastRun: run(3, "WARN"), lastPass: run(3, "PASS"), gapSlots: 3 }),
    ]);
    const c = m.cells.get(cellKey("p", "t"));
    expect(c?.status).toBe("FAIL");
    expect(c?.lastRun).toMatchObject({ stream: "p/t/a/r", at: "2026-12-15T09:00:00Z", verdict: "PASS" });
    // Every stream has a PASS at or after the 12th.
    expect(c?.lastPass).toMatchObject({ stream: "p/t/b/r", at: "2026-12-12T09:00:00Z" });
    expect(c?.openIssues).toBe(2);
    expect(c?.issueStream).toBe("p/t/b/r");
    expect(c?.gapSlots).toBe(3);
    expect(c?.gapStream).toBe("p/t/c/r");
  });

  it("orders WARN over INCONCLUSIVE over PASS", () => {
    const cell = (...verdicts: Verdict[]) =>
      buildMatrix(verdicts.map((v, i) => stream(`p/t/${i}/r`, { lastRun: run(i + 1, v) }))).cells.get(cellKey("p", "t"))
        ?.status;
    expect(cell("PASS", "WARN", "INCONCLUSIVE")).toBe("WARN");
    expect(cell("PASS", "INCONCLUSIVE")).toBe("INCONCLUSIVE");
    expect(cell("SEED_INCOMPLETE", "PASS")).toBe("SEED_INCOMPLETE");
    expect(cell("PASS", "PASS")).toBe("PASS");
  });

  it("says not tested and never passed instead of filling in", () => {
    const untested = stream("p/t/a/r", { runs: 0, pass: 0, firstRunAt: null, lastRun: null, lastPass: null });
    const neverPassed = stream("p/t/b/r", { pass: 0, fail: 1, lastRun: run(2, "FAIL"), lastPass: null });
    const only = buildMatrix([untested]).cells.get(cellKey("p", "t"));
    expect(only).toMatchObject({ status: "NOT_TESTED", untested: 1, lastRun: null, lastPass: null, neverPassed: 0 });
    const both = buildMatrix([untested, neverPassed, stream("p/t/c/r")]).cells.get(cellKey("p", "t"));
    expect(both).toMatchObject({ status: "FAIL", untested: 1, lastPass: null, neverPassed: 1 });
    // Several streams with issues: no single stream to filter on.
    const two = buildMatrix([stream("p/t/a/r", { openIssues: 1 }), stream("p/t/b/r", { openIssues: 1 })]);
    expect(two.cells.get(cellKey("p", "t"))).toMatchObject({ openIssues: 2, issueStream: null });
  });
});
