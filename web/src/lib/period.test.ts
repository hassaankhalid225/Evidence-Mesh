import { describe, expect, it } from "vitest";
import { isUtcDate, nextDay, periodOfDays } from "./period";

describe("pack periods of whole UTC days", () => {
  it("accepts only real calendar dates", () => {
    expect(isUtcDate("2026-12-01")).toBe(true);
    expect(isUtcDate("2028-02-29")).toBe(true);
    for (const bad of ["2026-02-29", "2026-13-01", "2026-12-1", "2026-12-01T00:00:00Z", "", "x"]) {
      expect(isUtcDate(bad)).toBe(false);
    }
  });

  it("ends at midnight after the last day, across months and years", () => {
    expect(nextDay("2026-12-31")).toBe("2027-01-01");
    expect(nextDay("2028-02-28")).toBe("2028-02-29");
    expect(periodOfDays("2026-12-01", "2026-12-31")).toEqual({
      from: "2026-12-01T00:00:00Z",
      to: "2027-01-01T00:00:00Z",
    });
    expect(periodOfDays("2026-12-05", "2026-12-05")).toEqual({
      from: "2026-12-05T00:00:00Z",
      to: "2026-12-06T00:00:00Z",
    });
  });

  it("refuses a last day before the first, or a non-date", () => {
    expect(periodOfDays("2026-12-02", "2026-12-01")).toBeNull();
    expect(periodOfDays("2026-12-01", "soon")).toBeNull();
  });
});
