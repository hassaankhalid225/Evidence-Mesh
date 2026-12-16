import "@testing-library/jest-dom/vitest";
import { afterEach, beforeEach, vi } from "vitest";
import { cleanup } from "@testing-library/react";
import { nav, resetAuthRedirectState } from "../lib/auth";
import { resetPrefsCacheForTests } from "../lib/prefs";
import { clearToastsForTests } from "../lib/toast";
import { resetUiForTests } from "../lib/ui";
import { resetViewsForTests } from "../lib/views";
import { resetColumnsForTests } from "../lib/columns";

beforeEach(() => {
  // jsdom cannot navigate; tests assert on this spy instead.
  vi.spyOn(nav, "assign").mockImplementation(() => {});
});

afterEach(() => {
  cleanup();
  document.documentElement.removeAttribute("data-theme");
  document.documentElement.removeAttribute("data-density");
  document.documentElement.removeAttribute("data-motion");
  resetAuthRedirectState();
  window.localStorage.clear();
  resetPrefsCacheForTests();
  resetUiForTests();
  clearToastsForTests();
  resetViewsForTests();
  resetColumnsForTests();
});

// jsdom has no matchMedia.
if (typeof window.matchMedia !== "function") {
  Object.defineProperty(window, "matchMedia", {
    writable: true,
    value: (query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addEventListener: () => {},
      removeEventListener: () => {},
      addListener: () => {},
      removeListener: () => {},
      dispatchEvent: () => false,
    }),
  });
}
