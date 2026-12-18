// The app's pages, in navigation order and grouped as in the sidebar. Shared by the sidebar, the
// breadcrumbs, the command palette and the "g" keyboard shortcuts, so they never disagree.

export type NavPath =
  | "/"
  | "/runs"
  | "/runs/compare"
  | "/drift"
  | "/gaps"
  | "/weekly"
  | "/packs"
  | "/keys"
  | "/changes"
  | "/alerts"
  | "/help"
  | "/settings";

export type NavIconName =
  | "overview"
  | "runs"
  | "compare"
  | "drift"
  | "gaps"
  | "weekly"
  | "packs"
  | "keys"
  | "changes"
  | "alerts"
  | "help"
  | "settings";

export interface NavItem {
  to: NavPath;
  label: string;
  /** One line: what the page is for (command palette, help page). */
  description: string;
  icon: NavIconName;
  /** The second key of the "g" shortcut ("g r" opens Runs). */
  key: string;
}

export interface NavGroup {
  id: string;
  label: string;
  items: NavItem[];
}

export const NAV_GROUPS: NavGroup[] = [
  {
    id: "monitor",
    label: "Monitoring",
    items: [
      {
        to: "/",
        label: "Overview",
        description: "Latest test result per provider and evidence type",
        icon: "overview",
        key: "o",
      },
      {
        to: "/runs",
        label: "Runs",
        description: "Every recorded run, with filters and downloads",
        icon: "runs",
        key: "r",
      },
      {
        to: "/runs/compare",
        label: "Compare runs",
        description: "Configuration fingerprints of two runs side by side",
        icon: "compare",
        key: "c",
      },
      { to: "/drift", label: "Drift", description: "Drift issues and their status changes", icon: "drift", key: "d" },
      { to: "/gaps", label: "Gaps", description: "Scheduled slots that had no run", icon: "gaps", key: "g" },
    ],
  },
  {
    id: "reports",
    label: "Reports and evidence",
    items: [
      {
        to: "/weekly",
        label: "Weekly report",
        description: "Weekly Drift Report with PDF download",
        icon: "weekly",
        key: "w",
      },
      {
        to: "/packs",
        label: "Period packs",
        description: "Preview of a period validation evidence pack",
        icon: "packs",
        key: "p",
      },
      {
        to: "/keys",
        label: "Signing keys",
        description: "The publisher's signed key history, checked by the server, with a download",
        icon: "keys",
        key: "k",
      },
    ],
  },
  {
    id: "sources",
    label: "Sources and alerts",
    items: [
      {
        to: "/changes",
        label: "Provider changes",
        description: "What providers announced about their APIs",
        icon: "changes",
        key: "l",
      },
      {
        to: "/alerts",
        label: "Alert deliveries",
        description: "Alerts sent to webhooks, chat and email",
        icon: "alerts",
        key: "a",
      },
    ],
  },
  {
    id: "support",
    label: "Help and settings",
    items: [
      {
        to: "/help",
        label: "Getting started",
        description: "What the dashboard shows, the usual path, and what each term means",
        icon: "help",
        key: "h",
      },
      {
        to: "/settings",
        label: "Settings",
        description: "Theme, density, time zone, page size and saved views (this browser only)",
        icon: "settings",
        key: "s",
      },
    ],
  },
];

export const NAV_ITEMS: NavItem[] = NAV_GROUPS.flatMap((g) => g.items);

/** Pages an External Auditor (grant only, no "read") can use: the rest answer 403. */
export const AUDITOR_PATHS: readonly NavPath[] = ["/help", "/settings"];

export function navItem(to: NavPath): NavItem {
  const item = NAV_ITEMS.find((n) => n.to === to);
  if (!item) throw new Error(`no navigation item ${to}`);
  return item;
}
