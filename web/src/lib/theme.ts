// Theme preference: "system" (default), "light" or "dark". Only this preference is stored in
// localStorage. public/theme-init.js applies it before the first paint (same key and values).

export type ThemePreference = "system" | "light" | "dark";
export const THEME_KEY = "em-theme";

function storage(): Storage | null {
  try {
    return window.localStorage;
  } catch {
    return null;
  }
}

export function readThemePreference(): ThemePreference {
  const v = storage()?.getItem(THEME_KEY);
  return v === "light" || v === "dark" ? v : "system";
}

function systemPrefersDark(): boolean {
  return typeof window.matchMedia === "function" && window.matchMedia("(prefers-color-scheme: dark)").matches;
}

export function applyTheme(pref: ThemePreference): void {
  const dark = pref === "dark" || (pref === "system" && systemPrefersDark());
  document.documentElement.setAttribute("data-theme", dark ? "dark" : "light");
}

export function saveThemePreference(pref: ThemePreference): void {
  const s = storage();
  if (!s) return;
  if (pref === "system") s.removeItem(THEME_KEY);
  else s.setItem(THEME_KEY, pref);
}

/** Re-applies the theme when the system preference changes while "system" is selected. */
export function watchSystemTheme(getPref: () => ThemePreference): () => void {
  if (typeof window.matchMedia !== "function") return () => {};
  const mql = window.matchMedia("(prefers-color-scheme: dark)");
  const onChange = () => {
    if (getPref() === "system") applyTheme("system");
  };
  mql.addEventListener("change", onChange);
  return () => mql.removeEventListener("change", onChange);
}
