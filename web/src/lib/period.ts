// The period of a pack preview, chosen as whole UTC days.
//
// `emctl bundle --from --to` (and GET /api/v1/packs/preview) take RFC 3339 times and include both
// ends. The Packs page lets people pick days instead: the period starts at 00:00:00Z on the first
// day and ends at 00:00:00Z on the day after the last day. Consecutive periods therefore leave no
// instant uncovered (a run at exactly that midnight would be in both packs; never in neither).

const DATE_RE = /^(\d{4})-(\d{2})-(\d{2})$/;

/** True for a real calendar date written YYYY-MM-DD. */
export function isUtcDate(s: string): boolean {
  const m = DATE_RE.exec(s);
  if (!m) return false;
  const d = new Date(Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3])));
  return d.toISOString().slice(0, 10) === s;
}

/** The day after a YYYY-MM-DD date. */
export function nextDay(s: string): string {
  const m = DATE_RE.exec(s);
  if (!m) throw new Error(`not a date: ${s}`);
  const d = new Date(Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3]) + 1));
  return d.toISOString().slice(0, 10);
}

/**
 * The API period for a first and last day (both inclusive), or null when either is not a date or
 * the last day is before the first.
 */
export function periodOfDays(first: string, last: string): { from: string; to: string } | null {
  if (!isUtcDate(first) || !isUtcDate(last) || last < first) return null;
  return { from: `${first}T00:00:00Z`, to: `${nextDay(last)}T00:00:00Z` };
}
