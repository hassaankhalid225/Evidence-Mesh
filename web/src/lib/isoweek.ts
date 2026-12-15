// ISO 8601 week arithmetic in UTC (weeks start on Monday; week 1 contains the first Thursday).

export const ISO_WEEK_RE = /^(\d{4})-W(\d{2})$/;

/** The ISO week ("2026-W51") that contains the given instant (UTC). */
export function isoWeekOf(d: Date): string {
  const t = new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate()));
  const day = t.getUTCDay() || 7; // Monday=1 … Sunday=7
  t.setUTCDate(t.getUTCDate() + 4 - day); // the Thursday of this week decides the year
  const year = t.getUTCFullYear();
  const week = Math.ceil(((t.getTime() - Date.UTC(year, 0, 1)) / 86400000 + 1) / 7);
  return `${year}-W${String(week).padStart(2, "0")}`;
}

/** Monday 00:00 UTC of an ISO week; null when the string is not a valid ISO week. */
export function isoWeekStart(week: string): Date | null {
  const m = ISO_WEEK_RE.exec(week);
  if (!m) return null;
  const year = Number(m[1]);
  const w = Number(m[2]);
  if (w < 1 || w > 53) return null;
  const jan4 = new Date(Date.UTC(year, 0, 4));
  const monday1 = new Date(jan4);
  monday1.setUTCDate(jan4.getUTCDate() - ((jan4.getUTCDay() || 7) - 1));
  const start = new Date(monday1);
  start.setUTCDate(monday1.getUTCDate() + (w - 1) * 7);
  return isoWeekOf(start) === week ? start : null; // rejects W53 in 52-week years
}

/** The ISO week `delta` weeks after `week`; null when `week` is invalid. */
export function shiftIsoWeek(week: string, delta: number): string | null {
  const start = isoWeekStart(week);
  if (!start) return null;
  start.setUTCDate(start.getUTCDate() + delta * 7);
  return isoWeekOf(start);
}
