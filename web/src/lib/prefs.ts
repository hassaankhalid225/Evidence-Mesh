// User preferences, kept in this browser only (localStorage), never sent to the server. The theme
// keeps its own key ("em-theme", read before the first paint by public/theme-init.js); everything
// else is one JSON object under "em-prefs", also read by theme-init.js for density and motion.
// Every stored value is validated on read: an unknown or damaged value falls back to the default.
import { useSyncExternalStore } from "react";
import { applyTheme, readThemePreference, saveThemePreference, type ThemePreference } from "./theme";

export type Density = "comfortable" | "compact";
export type TimeDisplay = "utc" | "local";
export type Motion = "system" | "reduce";
export const PAGE_SIZES = [25, 50, 100, 200] as const;
export type PageSize = (typeof PAGE_SIZES)[number];
/** Auto-refresh intervals in seconds; 0 = off. */
export const REFRESH_INTERVALS = [0, 30, 60, 300, 900] as const;
export type RefreshInterval = (typeof REFRESH_INTERVALS)[number];

export interface Prefs {
  theme: ThemePreference;
  density: Density;
  time: TimeDisplay;
  pageSize: PageSize;
  motion: Motion;
  /** Single-key shortcuts ("?", "/", "g r", ...); Ctrl/Cmd+K always works (WCAG 2.1.4). */
  shortcuts: boolean;
  sidebarCollapsed: boolean;
  autoRefresh: RefreshInterval;
}

export const PREFS_KEY = "em-prefs";

export const DEFAULT_PREFS: Prefs = {
  theme: "system",
  density: "comfortable",
  time: "utc",
  pageSize: 50,
  motion: "system",
  shortcuts: true,
  sidebarCollapsed: false,
  autoRefresh: 0,
};

function storage(): Storage | null {
  try {
    return window.localStorage;
  } catch {
    return null;
  }
}

const pick = <T>(v: unknown, allowed: readonly T[], fallback: T): T =>
  (allowed as readonly unknown[]).includes(v) ? (v as T) : fallback;

/** Parses the stored JSON; anything invalid becomes the default. Exported for tests. */
export function parsePrefs(raw: string | null | undefined, theme: ThemePreference): Prefs {
  let o: Record<string, unknown> = {};
  if (raw) {
    try {
      const v: unknown = JSON.parse(raw);
      if (v && typeof v === "object" && !Array.isArray(v)) o = v as Record<string, unknown>;
    } catch {
      // damaged: defaults
    }
  }
  const d = DEFAULT_PREFS;
  return {
    theme,
    density: pick(o["density"], ["comfortable", "compact"] as const, d.density),
    time: pick(o["time"], ["utc", "local"] as const, d.time),
    pageSize: pick(o["pageSize"], PAGE_SIZES, d.pageSize),
    motion: pick(o["motion"], ["system", "reduce"] as const, d.motion),
    shortcuts: typeof o["shortcuts"] === "boolean" ? o["shortcuts"] : d.shortcuts,
    sidebarCollapsed: typeof o["sidebarCollapsed"] === "boolean" ? o["sidebarCollapsed"] : d.sidebarCollapsed,
    autoRefresh: pick(o["autoRefresh"], REFRESH_INTERVALS, d.autoRefresh),
  };
}

export function readPrefs(): Prefs {
  return parsePrefs(storage()?.getItem(PREFS_KEY), readThemePreference());
}

/** Applies the preferences that change the whole document (theme, density, motion). */
export function applyPrefs(p: Prefs): void {
  applyTheme(p.theme);
  const el = document.documentElement;
  el.setAttribute("data-density", p.density);
  if (p.motion === "reduce") el.setAttribute("data-motion", "reduce");
  else el.removeAttribute("data-motion");
}

// ---- A tiny store: every component reading preferences re-renders when one changes ---------------

let current: Prefs | null = null;
const listeners = new Set<() => void>();

function get(): Prefs {
  current ??= readPrefs();
  return current;
}

function emit() {
  for (const l of listeners) l();
}

export function setPrefs(patch: Partial<Prefs>): void {
  const next = { ...get(), ...patch };
  current = next;
  const s = storage();
  if (s) {
    const { theme, ...rest } = next;
    try {
      s.setItem(PREFS_KEY, JSON.stringify(rest));
    } catch {
      // storage full or refused: the preference still applies to this page
    }
    if (patch.theme !== undefined) saveThemePreference(theme);
  }
  applyPrefs(next);
  emit();
}

/** Back to the defaults (Settings → Reset); removes both stored keys. */
export function resetPrefs(): void {
  const s = storage();
  s?.removeItem(PREFS_KEY);
  saveThemePreference("system");
  current = { ...DEFAULT_PREFS };
  applyPrefs(current);
  emit();
}

// Another tab changed a preference: follow it.
function onStorage(e: StorageEvent) {
  if (e.key === PREFS_KEY || e.key === "em-theme" || e.key === null) {
    current = readPrefs();
    applyPrefs(current);
    emit();
  }
}

function subscribe(l: () => void): () => void {
  if (listeners.size === 0) window.addEventListener("storage", onStorage);
  listeners.add(l);
  return () => {
    listeners.delete(l);
    if (listeners.size === 0) window.removeEventListener("storage", onStorage);
  };
}

export function usePrefs(): Prefs {
  return useSyncExternalStore(subscribe, get, get);
}

/** Forgets the in-memory copy (tests start each case from localStorage). */
export function resetPrefsCacheForTests(): void {
  current = null;
}
