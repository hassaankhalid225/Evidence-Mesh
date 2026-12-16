import { describe, expect, it } from "vitest";
import { formatAge, formatLocal, formatUTC, formatWait, safeHttpUrl, splitStream, zoneOffsetNow } from "./format";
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

describe("formatAge", () => {
  const now = Date.parse("2026-12-16T12:00:00Z");
  it("uses the two largest whole units", () => {
    expect(formatAge("2026-12-13T08:00:00Z", now)).toBe("3 days 4 hours");
    expect(formatAge("2026-12-15T12:00:00Z", now)).toBe("1 day");
    expect(formatAge("2026-12-16T10:35:10Z", now)).toBe("1 hour 24 minutes");
    expect(formatAge("2026-12-16T11:35:00Z", now)).toBe("25 minutes");
  });
  it("never shows a negative age and says nothing for an invalid time", () => {
    expect(formatAge("2026-12-16T11:59:30Z", now)).toBe("less than a minute");
    expect(formatAge("2026-12-17T00:00:00Z", now)).toBe("less than a minute");
    expect(formatAge("not a date", now)).toBe("");
    expect(formatAge(null, now)).toBe("");
  });
});

describe("formatWait", () => {
  it("shows milliseconds below a second, else seconds to one decimal", () => {
    expect(formatWait(750)).toBe("750 ms");
    expect(formatWait(1500)).toBe("1.5 s");
    expect(formatWait(2000)).toBe("2 s");
    expect(formatWait(1234)).toBe("1.2 s");
    expect(formatWait(-1)).toBe("");
  });
});

describe("local time display", () => {
  it("writes the zone's offset at that instant, never a bare local time", () => {
    expect(formatLocal("2026-12-16T17:11:49Z", "Asia/Karachi")).toBe("2026-12-16 22:11:49 UTC+05:00");
    expect(formatLocal("2026-07-01T12:00:00Z", "Europe/London")).toBe("2026-07-01 13:00:00 UTC+01:00");
    expect(formatLocal("2026-12-01T12:00:00Z", "Europe/London")).toBe("2026-12-01 12:00:00 UTC+00:00");
    expect(formatLocal("2026-12-01T12:00:00Z", "UTC")).toBe("2026-12-01 12:00:00 UTC+00:00");
    expect(formatLocal("not a date", "UTC")).toBe("not a date");
    expect(zoneOffsetNow("Asia/Kolkata", Date.parse("2026-12-01T00:00:00Z"))).toBe("UTC+05:30");
  });
});

