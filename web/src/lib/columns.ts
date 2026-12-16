// Hidden columns per table, kept in this browser only (localStorage "em-columns").
import { useSyncExternalStore } from "react";

export const COLUMNS_KEY = "em-columns";
type Hidden = Record<string, string[]>;

function storage(): Storage | null {
  try {
    return window.localStorage;
  } catch {
    return null;
  }
}

function read(): Hidden {
  try {
    const v: unknown = JSON.parse(storage()?.getItem(COLUMNS_KEY) ?? "{}");
    if (!v || typeof v !== "object" || Array.isArray(v)) return {};
    const out: Hidden = {};
    for (const [k, ids] of Object.entries(v as Record<string, unknown>)) {
      if (Array.isArray(ids)) out[k] = ids.filter((x): x is string => typeof x === "string").slice(0, 50);
    }
    return out;
  } catch {
    return {};
  }
}

let cache: Hidden | null = null;
const listeners = new Set<() => void>();
const get = (): Hidden => (cache ??= read());
const subscribe = (l: () => void) => {
  listeners.add(l);
  return () => listeners.delete(l);
};
function update(next: Hidden) {
  cache = next;
  for (const l of listeners) l();
}

/** The hidden column IDs of a table (the table's defaults until the user chooses). */
export function useHiddenColumns(table: string, defaults: string[]): string[] {
  const all = useSyncExternalStore(subscribe, get, get);
  return all[table] ?? defaults;
}

export function setHiddenColumns(table: string, ids: string[]): void {
  const next = { ...get(), [table]: ids };
  update(next);
  try {
    storage()?.setItem(COLUMNS_KEY, JSON.stringify(next));
  } catch {
    // refused: applies to this page visit only
  }
}

export function clearHiddenColumns(): void {
  update({});
  storage()?.removeItem(COLUMNS_KEY);
}

export function resetColumnsForTests(): void {
  cache = null;
}
