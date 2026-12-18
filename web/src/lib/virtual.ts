// Row windowing for long tables (PRD F-WEB-07, FR-WEB-07: "dense tables with virtualisation").
// Pure arithmetic, no dependency: which rows of a long list to draw for a scroll position. The
// table draws rows [start, end) between two spacer rows whose heights stand for the rows not
// drawn, so the scroll bar and the scroll position behave as if every row were there.

/** Lists with more rows than this are windowed; shorter ones are drawn whole (and print whole). */
export const VIRTUAL_THRESHOLD = 200;
/** Rows drawn above and below the visible ones, so fast scrolling and Tab find rows ready. */
export const OVERSCAN = 12;
/** Rows assumed visible when the viewport has no height yet (first render, tests without layout). */
export const MIN_VISIBLE = 30;
/** A focused row further than this from the visible rows is no longer kept drawn. */
export const MAX_KEEP_DISTANCE = 500;

export interface WindowInput {
  total: number;
  scrollTop: number;
  /** Height of the scroll viewport (px); 0 when unknown. */
  viewport: number;
  /** Average row height (px), > 0. */
  rowHeight: number;
  overscan?: number;
  /** A row to keep drawn (the one holding focus), when not too far away. */
  keep?: number | null | undefined;
}

export interface WindowRange {
  start: number;
  end: number;
}

export function windowRange({ total, scrollTop, viewport, rowHeight, overscan = OVERSCAN, keep }: WindowInput): WindowRange {
  if (total <= 0) return { start: 0, end: 0 };
  const h = rowHeight > 0 ? rowHeight : 1;
  const first = Math.max(0, Math.floor(Math.max(0, scrollTop) / h));
  const visible = viewport > 0 ? Math.ceil(viewport / h) : MIN_VISIBLE;
  let start = Math.max(0, Math.min(first, total - 1) - overscan);
  let end = Math.min(total, first + visible + overscan);
  if (keep !== null && keep !== undefined && keep >= 0 && keep < total) {
    const distance = keep < start ? start - keep : keep >= end ? keep - end + 1 : 0;
    if (distance > 0 && distance <= MAX_KEEP_DISTANCE) {
      start = Math.min(start, keep);
      end = Math.max(end, keep + 1);
    }
  }
  return { start, end };
}
