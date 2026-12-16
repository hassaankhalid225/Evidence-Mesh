// URL parameters shared by the list pages: client-side search and sort of a table (q, sort, or
// with a prefix when a page has two tables), the page size (limit) and a period of UTC days.
import { useNavigate, useSearch } from "@tanstack/react-router";
import { isUtcDate } from "./period";
import { PAGE_SIZES, usePrefs, type PageSize } from "./prefs";
import { str } from "./search";
import { parseSort } from "./table";
import type { TableControl } from "../components/DataTable";

export function qParam(v: unknown): string | undefined {
  return str(v, 200);
}

export function sortParam(v: unknown): string | undefined {
  const s = str(v, 41);
  return parseSort(s) ? s : undefined;
}

export function limitParam(v: unknown): PageSize | undefined {
  const n = typeof v === "number" ? v : typeof v === "string" && /^\d{1,3}$/.test(v) ? Number(v) : NaN;
  return (PAGE_SIZES as readonly number[]).includes(n) ? (n as PageSize) : undefined;
}

export function dayParam(v: unknown): string | undefined {
  const s = str(v, 10);
  return s && isUtcDate(s) ? s : undefined;
}

type Patch = Record<string, string | number | undefined>;

/** Updates search parameters of the current page (replacing the history entry by default). */
export function usePatchSearch(): (patch: Patch, opts?: { push?: boolean }) => void {
  const navigate = useNavigate();
  return (patch, opts) =>
    void navigate({
      to: ".",
      search: ((prev: Record<string, unknown>) => ({ ...prev, ...patch })) as never,
      replace: !opts?.push,
    });
}

/** Search and sort of one table, in the URL as `${prefix}q` and `${prefix}sort`. */
export function useTableControl(prefix = ""): TableControl {
  const search = useSearch({ strict: false }) as Record<string, unknown>;
  const patch = usePatchSearch();
  return {
    q: qParam(search[`${prefix}q`]),
    sort: sortParam(search[`${prefix}sort`]),
    setQ: (q) => patch({ [`${prefix}q`]: q }),
    setSort: (sort) => patch({ [`${prefix}sort`]: sort }),
  };
}

/** The page size: the URL's, else the user's default (Settings). */
export function usePageSize(limit: PageSize | undefined): PageSize {
  const prefs = usePrefs();
  return limit ?? prefs.pageSize;
}
