// Client-side sorting and searching of the rows a page has loaded. The order and the narrowing
// apply to what is on screen only; filters the API knows are sent to the server instead.

export type SortValue = string | number | null | undefined;

export interface Sort {
  column: string;
  dir: "asc" | "desc";
}

/** "-at" = column "at", descending; "seq" = ascending. Undefined for anything else. */
export function parseSort(s: string | undefined): Sort | undefined {
  if (!s) return undefined;
  const m = /^(-?)([A-Za-z][A-Za-z0-9]{0,39})$/.exec(s);
  if (!m?.[2]) return undefined;
  return { column: m[2], dir: m[1] ? "desc" : "asc" };
}

export function formatSort(s: Sort | undefined): string | undefined {
  return s ? `${s.dir === "desc" ? "-" : ""}${s.column}` : undefined;
}

/** Ascending, then descending, then back to the server's order. */
export function nextSort(current: Sort | undefined, column: string): Sort | undefined {
  if (!current || current.column !== column) return { column, dir: "asc" };
  if (current.dir === "asc") return { column, dir: "desc" };
  return undefined;
}

/** Numbers before text, empty values last; text compared with numeric awareness ("run 2" < "run 10"). */
export function compareValues(a: SortValue, b: SortValue): number {
  const ea = a === null || a === undefined || a === "";
  const eb = b === null || b === undefined || b === "";
  if (ea || eb) return ea === eb ? 0 : ea ? 1 : -1;
  if (typeof a === "number" && typeof b === "number") return a - b;
  return String(a).localeCompare(String(b), "en", { numeric: true, sensitivity: "base" });
}

/** A stable sort: rows that compare equal keep the server's order. Empty values stay last. */
export function sortRows<R>(rows: readonly R[], value: (r: R) => SortValue, dir: "asc" | "desc"): R[] {
  return rows
    .map((r, i) => ({ r, i, v: value(r) }))
    .sort((x, y) => {
      const ex = x.v === null || x.v === undefined || x.v === "";
      const ey = y.v === null || y.v === undefined || y.v === "";
      if (ex !== ey) return ex ? 1 : -1;
      const c = compareValues(x.v, y.v);
      return (dir === "desc" ? -c : c) || x.i - y.i;
    })
    .map((x) => x.r);
}

/** Every whitespace-separated word of the query appears in one of the texts (case-insensitive). */
export function matchesQuery(texts: readonly SortValue[], query: string | undefined): boolean {
  const words = (query ?? "").toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return true;
  const hay = texts
    .filter((t) => t !== null && t !== undefined)
    .join("\u0000")
    .toLowerCase();
  return words.every((w) => hay.includes(w));
}
