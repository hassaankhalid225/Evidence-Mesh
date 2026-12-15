import { describe, expect, it } from "vitest";
import { isoWeekOf, isoWeekStart, shiftIsoWeek } from "./isoweek";

describe("ISO weeks", () => {
  it("finds the week of a date, including year boundaries", () => {
    expect(isoWeekOf(new Date("2026-12-14T00:00:00Z"))).toBe("2026-W51");
    expect(isoWeekOf(new Date("2026-12-20T23:59:59Z"))).toBe("2026-W51");
    expect(isoWeekOf(new Date("2027-01-01T00:00:00Z"))).toBe("2026-W53");
    expect(isoWeekOf(new Date("2025-12-29T00:00:00Z"))).toBe("2026-W01");
  });
  it("finds the Monday of a week and rejects invalid weeks", () => {
    expect(isoWeekStart("2026-W51")?.toISOString()).toBe("2026-12-14T00:00:00.000Z");
    expect(isoWeekStart("2026-W01")?.toISOString()).toBe("2025-12-29T00:00:00.000Z");
    expect(isoWeekStart("2025-W53")).toBeNull();
    expect(isoWeekStart("2026-W00")).toBeNull();
    expect(isoWeekStart("2026-51")).toBeNull();
  });
  it("moves across years", () => {
    expect(shiftIsoWeek("2026-W53", 1)).toBe("2027-W01");
    expect(shiftIsoWeek("2027-W01", -1)).toBe("2026-W53");
    expect(shiftIsoWeek("2026-W51", -1)).toBe("2026-W50");
  });
});
