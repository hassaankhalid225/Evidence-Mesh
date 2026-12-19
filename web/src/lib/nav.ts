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
  | "/audit"
  | "/admin"
  | "/admin/alert-routes"
  | "/admin/grants"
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
  | "audit"
  | "admin"
  | "grants"
  | "settings";

export interface NavItem {
  to: NavPath;
  label: string;
  /** One line: what the page is for (command palette, help page). */
  description: string;
  icon: NavIconName;
  /** The second key of the "g" shortcut ("g r" opens Runs). */
  key: string;
  /**
   * The permission (GET /api/v1/me "permissions") the page needs. A page with one is offered only
   * to callers that have it, whatever else they may or may not read.
   */
  perm?: string;
  /** The page is offered to callers with any one of these permissions (each of its sections checks its own). */
  anyPerm?: readonly string[];
}

/** The permissions behind the Administration area's sections (ADR-0023, F-WEB-06). */
export const ADMIN_PERMS = ["auditors:grant", "alerts:admin", "users:admin", "audit:read"] as const;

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
      {
        to: "/admin/alert-routes",
        label: "Alert routes",
        description: "Who gets which alert: create, edit, test-send and delete routes",
        icon: "alerts",
        key: "t",
        perm: "alerts:admin",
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
        to: "/audit",
        label: "Audit log",
        description: "Who used this server and what they did: every request and sign-in, tamper-evident",
        icon: "audit",
        key: "u",
        perm: "audit:read",
      },
      {
        to: "/admin",
        label: "Administration",
        description: "Auditor grants, alert routes, signing keys, audit log export and roles",
        icon: "admin",
        key: "m",
        anyPerm: ADMIN_PERMS,
      },
      {
        to: "/admin/grants",
        label: "Auditor grants",
        description: "Time-boxed read access for External Auditors to named runs",
        icon: "grants",
        key: "e",
        perm: "auditors:grant",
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

/**
 * The navigation a caller is offered: a page that needs a permission only with that permission;
 * for an auditor without "read" (restricted), only AUDITOR_PATHS and the permission pages they
 * have (an auditor grant that includes the audit log, ADR-0021). Groups left empty are dropped.
 */
export function visibleNav(permissions: readonly string[], restricted: boolean): NavGroup[] {
  const allowed = (i: NavItem) =>
    i.perm
      ? permissions.includes(i.perm)
      : i.anyPerm
        ? i.anyPerm.some((p) => permissions.includes(p))
        : !restricted || AUDITOR_PATHS.includes(i.to);
  return NAV_GROUPS.map((g) => ({ ...g, items: g.items.filter(allowed) })).filter((g) => g.items.length > 0);
}

export function navItem(to: NavPath): NavItem {
  const item = NAV_ITEMS.find((n) => n.to === to);
  if (!item) throw new Error(`no navigation item ${to}`);
  return item;
}
