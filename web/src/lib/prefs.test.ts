import { describe, expect, it } from "vitest";
import { DEFAULT_PREFS, parsePrefs, PREFS_KEY, readPrefs, resetPrefs, setPrefs } from "./prefs";

describe("preferences", () => {
  it("falls back to the default for anything unknown or damaged", () => {
    expect(parsePrefs(null, "system")).toEqual(DEFAULT_PREFS);
    expect(parsePrefs("{not json", "dark")).toEqual({ ...DEFAULT_PREFS, theme: "dark" });
    expect(
      parsePrefs(JSON.stringify({ density: "tiny", pageSize: 7, time: "local", shortcuts: "yes", autoRefresh: 60 }), "light"),
    ).toEqual({ ...DEFAULT_PREFS, theme: "light", time: "local", autoRefresh: 60 });
  });

  it("stores the theme under em-theme and the rest under em-prefs, and applies them to the document", () => {
    setPrefs({ theme: "dark", density: "compact", motion: "reduce", pageSize: 100 });
    expect(window.localStorage.getItem("em-theme")).toBe("dark");
    const stored = JSON.parse(window.localStorage.getItem(PREFS_KEY) ?? "{}");
    expect(stored).toMatchObject({ density: "compact", motion: "reduce", pageSize: 100 });
    expect(stored.theme).toBeUndefined();
    expect(document.documentElement.getAttribute("data-theme")).toBe("dark");
    expect(document.documentElement.getAttribute("data-density")).toBe("compact");
    expect(document.documentElement.getAttribute("data-motion")).toBe("reduce");
    expect(readPrefs()).toMatchObject({ theme: "dark", density: "compact", pageSize: 100 });
    resetPrefs();
    expect(window.localStorage.getItem(PREFS_KEY)).toBeNull();
    expect(window.localStorage.getItem("em-theme")).toBeNull();
    expect(document.documentElement.getAttribute("data-motion")).toBeNull();
  });
});
