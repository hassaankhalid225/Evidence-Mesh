// Saved views: named filter presets of a list page (its URL search parameters), kept in this
// browser only (localStorage "em-views"). Applying one opens the page with those parameters.
import { useSyncExternalStore } from "react";

export interface SavedView {
  name: string;
  search: Record<string, string>;
}
export type ViewsByPage = Record<string, SavedView[]>;

export const VIEWS_KEY = "em-views";
const MAX_VIEWS = 30;

function storage(): Storage | null {
  try {
    return window.localStorage;
  } catch {
    return null;
  }
}

/** Parses the stored views; anything malformed is dropped. Exported for tests. */
export function parseViews(raw: string | null | undefined): ViewsByPage {
  const out: ViewsByPage = {};
  if (!raw) return out;
  let v: unknown;
  try {
    v = JSON.parse(raw);
  } catch {
    return out;
  }
  if (!v || typeof v !== "object" || Array.isArray(v)) return out;
  for (const [page, list] of Object.entries(v as Record<string, unknown>)) {
    if (!page.startsWith("/") || !Array.isArray(list)) continue;
    const views: SavedView[] = [];
    for (const item of list) {
      if (!item || typeof item !== "object") continue;
      const { name, search } = item as Record<string, unknown>;
      if (typeof name !== "string" || name.trim() === "" || name.length > 80) continue;
      if (!search || typeof search !== "object" || Array.isArray(search)) continue;
      const clean: Record<string, string> = {};
      for (const [k, val] of Object.entries(search as Record<string, unknown>)) {
        if (typeof val === "string" && k.length <= 40 && val.length <= 8192) clean[k] = val;
      }
      views.push({ name, search: clean });
    }
    if (views.length > 0) out[page] = views.slice(0, MAX_VIEWS);
  }
  return out;
}

let cache: ViewsByPage | null = null;
const listeners = new Set<() => void>();
const subscribe = (l: () => void) => {
  listeners.add(l);
  return () => listeners.delete(l);
};

export function loadViews(): ViewsByPage {
  cache ??= parseViews(storage()?.getItem(VIEWS_KEY));
  return cache;
}

/** Every saved view, re-rendering when one is saved or deleted. */
export function useViews(): ViewsByPage {
  return useSyncExternalStore(subscribe, loadViews, loadViews);
}

function persist(next: ViewsByPage) {
  cache = next;
  for (const l of listeners) l();
  try {
    storage()?.setItem(VIEWS_KEY, JSON.stringify(next));
  } catch {
    // storage full or refused: kept for this page visit only
  }
}

/** Saves (or replaces, by name) a view of a page. */
export function saveView(page: string, name: string, search: Record<string, string>): void {
  const all = loadViews();
  const list = (all[page] ?? []).filter((v) => v.name !== name);
  persist({ ...all, [page]: [...list, { name, search }].slice(-MAX_VIEWS) });
}

export function deleteView(page: string, name: string): void {
  const all = loadViews();
  const list = (all[page] ?? []).filter((v) => v.name !== name);
  const next: ViewsByPage = Object.fromEntries(Object.entries(all).filter(([p]) => p !== page));
  if (list.length > 0) next[page] = list;
  persist(next);
}

export function clearViews(): void {
  persist({});
  storage()?.removeItem(VIEWS_KEY);
}

export function resetViewsForTests(): void {
  cache = null;
}
