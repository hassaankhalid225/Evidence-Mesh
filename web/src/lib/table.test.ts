import { describe, expect, it } from "vitest";
import { compareValues, formatSort, matchesQuery, nextSort, parseSort, sortRows } from "./table";

describe("table sorting and search", () => {
  it("reads and writes the sort parameter", () => {
    expect(parseSort("-at")).toEqual({ column: "at", dir: "desc" });
    expect(parseSort("seq")).toEqual({ column: "seq", dir: "asc" });
    expect(parseSort("--x")).toBeUndefined();
    expect(parseSort("a b")).toBeUndefined();
    expect(formatSort({ column: "at", dir: "desc" })).toBe("-at");
    expect(formatSort(undefined)).toBeUndefined();
  });

  it("cycles ascending, descending, server order", () => {
    expect(nextSort(undefined, "at")).toEqual({ column: "at", dir: "asc" });
    expect(nextSort({ column: "at", dir: "asc" }, "at")).toEqual({ column: "at", dir: "desc" });
    expect(nextSort({ column: "at", dir: "desc" }, "at")).toBeUndefined();
    expect(nextSort({ column: "at", dir: "desc" }, "seq")).toEqual({ column: "seq", dir: "asc" });
  });

  it("compares numbers numerically and text with numeric awareness; empty last both ways", () => {
    expect(compareValues(2, 10)).toBeLessThan(0);
    expect(compareValues("run 2", "run 10")).toBeLessThan(0);
    const rows = [{ v: 3 }, { v: null }, { v: 1 }, { v: 2 }];
    expect(sortRows(rows, (r) => r.v, "asc").map((r) => r.v)).toEqual([1, 2, 3, null]);
    expect(sortRows(rows, (r) => r.v, "desc").map((r) => r.v)).toEqual([3, 2, 1, null]);
  });

  it("keeps the server's order for equal values (stable)", () => {
    const rows = [
      { id: "a", v: "PASS" },
      { id: "b", v: "FAIL" },
      { id: "c", v: "PASS" },
    ];
    expect(sortRows(rows, (r) => r.v, "asc").map((r) => r.id)).toEqual(["b", "a", "c"]);
    expect(sortRows(rows, (r) => r.v, "desc").map((r) => r.id)).toEqual(["a", "c", "b"]);
  });

  it("matches every word in any text, ignoring case", () => {
    expect(matchesQuery(["run_ab", "sim/mail/x/y", "FAIL"], "mail fail")).toBe(true);
    expect(matchesQuery(["run_ab", "sim/mail/x/y", "FAIL"], "mail pass")).toBe(false);
    expect(matchesQuery(["x"], "  ")).toBe(true);
    expect(matchesQuery(["x"], undefined)).toBe(true);
  });
});
