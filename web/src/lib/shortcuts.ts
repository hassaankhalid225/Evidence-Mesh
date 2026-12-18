// Keyboard shortcuts of the whole app. Ctrl/Cmd+K always opens the command palette; the
// single-key shortcuts ("?", "/", "r", "[", "g" then a letter) work only when Settings → Keyboard
// shortcuts is on (WCAG 2.1.4 Character Key Shortcuts: they can be turned off), never while typing
// in a field and never while a dialog is open.
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useEffect } from "react";
import { NAV_ITEMS, visibleNav, type NavItem } from "./nav";
import { readPrefs, setPrefs } from "./prefs";
import { openPalette, openShortcuts, ui } from "./ui";

export interface ShortcutHelp {
  keys: string[];
  what: string;
  /** Single-key shortcuts can be turned off in Settings. */
  single: boolean;
}

export function shortcutList(): ShortcutHelp[] {
  return [
    { keys: ["Ctrl", "K"], what: "Open search and jump (Cmd+K on a Mac)", single: false },
    { keys: ["?"], what: "Show these keyboard shortcuts", single: true },
    { keys: ["/"], what: "Focus the search field of the list on this page", single: true },
    { keys: ["r"], what: "Refresh the data on this page", single: true },
    { keys: ["["], what: "Collapse or expand the sidebar", single: true },
    ...NAV_ITEMS.map((n) => ({ keys: ["g", n.key], what: `Go to ${n.label}`, single: true })),
    { keys: ["Esc"], what: "Close a dialog, the search or the navigation drawer", single: false },
  ];
}

function typing(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  if (target.isContentEditable) return true;
  const tag = target.tagName;
  return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT";
}

/**
 * Installs the global key handler (once, in the layout). pages: the pages "g" may open (the
 * layout's visibleNav); default every page that needs no permission, none when restricted.
 */
export function useGlobalShortcuts(restricted: boolean, pages?: readonly NavItem[]): void {
  const navigate = useNavigate();
  const client = useQueryClient();
  useEffect(() => {
    let pendingG = 0; // time of a "g" press waiting for its second key
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.toLowerCase() === "k") {
        e.preventDefault();
        if (!ui.get().palette) openPalette();
        return;
      }
      if (e.defaultPrevented || e.ctrlKey || e.metaKey || e.altKey) return;
      if (typing(e.target) || ui.get().palette || ui.get().shortcuts) return;
      if (document.querySelector("dialog[open]")) return;
      if (!readPrefs().shortcuts) return;
      const now = Date.now();
      if (pendingG && now - pendingG < 1500) {
        pendingG = 0;
        const allowed = pages ?? (restricted ? [] : visibleNav([], false).flatMap((g) => g.items));
        const item = allowed.find((n) => n.key === e.key.toLowerCase());
        if (item) {
          e.preventDefault();
          void navigate({ to: item.to });
        }
        return;
      }
      switch (e.key) {
        case "?":
          e.preventDefault();
          openShortcuts();
          return;
        case "/": {
          const search = document.querySelector<HTMLInputElement>("[data-page-search]");
          e.preventDefault();
          if (search) search.focus();
          else openPalette();
          return;
        }
        case "r":
          e.preventDefault();
          void client.refetchQueries({ type: "active" });
          return;
        case "[":
          e.preventDefault();
          setPrefs({ sidebarCollapsed: !readPrefs().sidebarCollapsed });
          return;
        case "g":
          pendingG = now;
          return;
        default:
          return;
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [navigate, client, restricted, pages]);
}
