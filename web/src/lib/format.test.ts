import { describe, expect, it } from "vitest";
import { formatUTC, safeHttpUrl, splitStream } from "./format";
import { nonNegInt, parseSearch, stringifySearch } from "./search";

describe("formatUTC", () => {
  it("formats in UTC with an explicit zone", () => {
    expect(formatUTC("2026-12-01T09:00:02Z")).toBe("2026-12-01 09:00:02 UTC");
    expect(formatUTC("2026-12-01T10:00:02+01:00")).toBe("2026-12-01 09:00:02 UTC");
  });
  it("shows an unparseable value unchanged rather than guessing", () => {
    expect(formatUTC("not a date")).toBe("not a date");
    expect(formatUTC(null)).toBe("");
  });
});

describe("splitStream", () => {
  it("splits provider/evidenceType/fixture/recipe", () => {
    expect(splitStream("sim/chat/sim-chat-core/sim-list-all")).toEqual({
      provider: "sim",
      evidenceType: "chat",
      fixture: "sim-chat-core",
      recipe: "sim-list-all",
    });
  });
  it("returns null for other shapes", () => {
    expect(splitStream("a/b/c")).toBeNull();
    expect(splitStream("a//c/d")).toBeNull();
  });
});

describe("safeHttpUrl", () => {
  it("allows http and https only", () => {
    expect(safeHttpUrl("https://example.com/x")).toBe("https://example.com/x");
    expect(safeHttpUrl("javascript:alert(1)")).toBeNull();
    expect(safeHttpUrl("data:text/html,hi")).toBeNull();
    expect(safeHttpUrl("/relative")).toBeNull();
    expect(safeHttpUrl(undefined)).toBeNull();
  });
});

describe("search params", () => {
  it("round-trips plain strings and drops empty values", () => {
    const s = stringifySearch({ stream: "sim/chat/x/y", verdict: "FAIL", cursor: undefined, before: 12 });
    expect(s).toBe("?stream=sim%2Fchat%2Fx%2Fy&verdict=FAIL&before=12");
    expect(parseSearch(s)).toEqual({ stream: "sim/chat/x/y", verdict: "FAIL", before: "12" });
    expect(stringifySearch({})).toBe("");
  });
  it("accepts only non-negative integers for paging", () => {
    expect(nonNegInt("12")).toBe(12);
    expect(nonNegInt("-1")).toBeUndefined();
    expect(nonNegInt("1e3")).toBeUndefined();
  });
});
