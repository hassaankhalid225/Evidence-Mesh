import { describe, expect, it } from "vitest";
import { MAX_KEEP_DISTANCE, MIN_VISIBLE, OVERSCAN, windowRange } from "./virtual";

describe("windowRange", () => {
  it("draws the visible rows and the overscan around them", () => {
    expect(windowRange({ total: 10_000, scrollTop: 0, viewport: 400, rowHeight: 40 })).toEqual({ start: 0, end: 10 + OVERSCAN });
    expect(windowRange({ total: 10_000, scrollTop: 4000, viewport: 400, rowHeight: 40 })).toEqual({
      start: 100 - OVERSCAN,
      end: 110 + OVERSCAN,
    });
  });
  it("stays within the list at the end and with odd inputs", () => {
    expect(windowRange({ total: 10_000, scrollTop: 10_000 * 40, viewport: 400, rowHeight: 40 })).toEqual({
      start: 9999 - OVERSCAN,
      end: 10_000,
    });
    expect(windowRange({ total: 0, scrollTop: 0, viewport: 400, rowHeight: 40 })).toEqual({ start: 0, end: 0 });
    expect(windowRange({ total: 5, scrollTop: -10, viewport: 400, rowHeight: 0 })).toEqual({ start: 0, end: 5 });
  });
  it("assumes some rows are visible before layout", () => {
    expect(windowRange({ total: 10_000, scrollTop: 0, viewport: 0, rowHeight: 40 }).end).toBe(MIN_VISIBLE + OVERSCAN);
  });
  it("keeps the focused row drawn unless it is far away", () => {
    const r = windowRange({ total: 10_000, scrollTop: 4000, viewport: 400, rowHeight: 40, keep: 20 });
    expect(r.start).toBe(20);
    const far = windowRange({ total: 10_000, scrollTop: 400_000 - 4000, viewport: 400, rowHeight: 40, keep: 20 });
    expect(far.start).toBeGreaterThan(20 + MAX_KEEP_DISTANCE);
    const below = windowRange({ total: 10_000, scrollTop: 0, viewport: 400, rowHeight: 40, keep: 300 });
    expect(below).toEqual({ start: 0, end: 301 });
  });
});
