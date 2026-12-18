// The app shell: skip link, navigation sidebar (a drawer on small screens), top bar with
// breadcrumbs, the organisation slot, search, refresh, shortcuts, theme and the signed-in user;
// the page; the footer; and the app-wide overlays (command palette, shortcuts help, toasts).
import { useEffect, useMemo, useRef, useState, type ReactNode, type RefObject } from "react";
import { Link, Outlet, useRouter, useRouterState } from "@tanstack/react-router";
import { useQuery } from "@tanstack/react-query";
import { healthQuery, meQuery } from "../api/queries";
import { SIGN_IN_PATH, signOut } from "../lib/auth";
import { FEED_URL, JSON_FEED_URL, OPENAPI_URL, type Me, type MeGrant } from "../api/client";
import { watchSystemTheme, type ThemePreference } from "../lib/theme";
import { applyPrefs, readPrefs, setPrefs, usePrefs } from "../lib/prefs";
import { NAV_ITEMS, visibleNav, type NavGroup, type NavItem } from "../lib/nav";
import { useGlobalShortcuts } from "../lib/shortcuts";
import { openPalette, openShortcuts, setDrawer, ui } from "../lib/ui";
import { Breadcrumbs } from "./Breadcrumbs";
import { CommandPalette } from "./CommandPalette";
import { CloseIcon, CollapseIcon, ExpandIcon, FeedIcon, KeyboardIcon, LogoMark, MenuIcon, SearchIcon } from "./icons";
import { NavIcon } from "./NavIcon";
import { OrgSwitcher } from "./OrgSwitcher";
import { iconButtonClass, toolButtonClass } from "./Page";
import { RefreshControl } from "./RefreshControl";
import { ShortcutsHelp } from "./ShortcutsHelp";
import { Time } from "./Time";
import { Toasts } from "./Toasts";

const DESKTOP = "(min-width: 1024px)";

function useIsDesktop(): boolean {
  const [desktop, setDesktop] = useState(
    () => typeof window.matchMedia === "function" && window.matchMedia(DESKTOP).matches,
  );
  useEffect(() => {
    if (typeof window.matchMedia !== "function") return;
    const mql = window.matchMedia(DESKTOP);
    const on = () => setDesktop(mql.matches);
    mql.addEventListener("change", on);
    return () => mql.removeEventListener("change", on);
  }, []);
  return desktop;
}

function ThemeSelect() {
  const { theme } = usePrefs();
  const themeRef = useRef(theme);
  useEffect(() => {
    themeRef.current = theme;
  }, [theme]);
  useEffect(() => watchSystemTheme(() => themeRef.current), []);
  return (
    <select
      aria-label="Theme"
      title="Theme"
      className="min-h-8 rounded-md border border-border-strong bg-bg px-2 py-1 text-sm text-fg"
      value={theme}
      onChange={(e) => setPrefs({ theme: e.target.value as ThemePreference })}
    >
      <option value="system">System</option>
      <option value="light">Light</option>
      <option value="dark">Dark</option>
    </select>
  );
}

/**
 * Moves focus to the page heading after client-side navigation to another path (not on first
 * load, not when only the search changes). It waits for the router's onRendered event: when the
 * pathname changes, the previous page (and its heading, with the same id) is still rendered, and
 * focusing it would leave focus on <body> once that page unmounts (found by the E2E keyboard test).
 */
function useFocusHeadingOnNavigate() {
  const router = useRouter();
  useEffect(
    () =>
      router.subscribe("onRendered", (e) => {
        if (!e.fromLocation || !e.pathChanged) return;
        document.getElementById("page-title")?.focus();
      }),
    [router],
  );
}

/**
 * The caller's External Auditor grants (ADR-0013 §4), or undefined when the caller is not an
 * auditor on a server with grants: a grant token, or a signed-in External Auditor.
 */
function auditorGrants(me: Me | undefined): MeGrant[] | undefined {
  if (!me || (me.method !== "session" && me.method !== "grant")) return undefined;
  return me.grants;
}

/**
 * What an External Auditor may open: the runs each active grant names, and until when. Every
 * other page answers 403 for an auditor, so the main navigation is hidden for them.
 */
function AuditorAccess() {
  const me = useQuery(meQuery());
  const grants = auditorGrants(me.data);
  if (!grants) return null;
  return (
    <section
      aria-label="Your auditor access"
      className="mb-6 rounded-lg border border-info-border bg-bg p-4 shadow-card"
    >
      <p className="font-semibold">Your auditor access</p>
      {grants.length === 0 ? (
        <p className="mt-2 text-sm">
          You have no active auditor grant on this server: none was given, or it expired or was revoked. Ask the
          server&apos;s operator.
        </p>
      ) : (
        <ul className="mt-2 space-y-3">
          {grants.map((g) => (
            <li key={g.name}>
              <p className="text-sm">
                Grant <strong>{g.name}</strong>: read-only access
                {g.runs.length > 0 ? (
                  <> to {g.runs.length === 1 ? "this run" : "these runs"} (detail, report and evidence pack)</>
                ) : null}
                {g.auditLog ? (
                  <>
                    {g.runs.length > 0 ? " and" : " to"} the organisation&apos;s <Link to="/audit">audit log</Link> (view
                    and export)
                  </>
                ) : null}{" "}
                until <Time iso={g.expiresAt} />.
              </p>
              <ul className="mt-1 flex flex-wrap gap-x-4 gap-y-1">
                {g.runs.map((r) => (
                  <li key={r}>
                    <Link to="/runs/$runId" params={{ runId: r }} className="font-mono text-sm break-all">
                      {r}
                    </Link>
                  </li>
                ))}
              </ul>
            </li>
          ))}
        </ul>
      )}
      <p className="mt-2 text-sm text-muted">Other pages of this server are not open to auditor access.</p>
    </section>
  );
}

/** The signed-in user and a sign-out button; nothing when the server has no authentication. */
function CurrentUser() {
  const me = useQuery(meQuery());
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  if (me.data?.method === "grant") {
    // An auditor grant token: no session to sign out of.
    return (
      <span className="text-sm">
        Auditor grant <strong className="break-all">{me.data.grantName}</strong>
      </span>
    );
  }
  // Nothing to show: no authentication on this server ({method: "none"}), an older server without
  // /me (404), or no valid session (401). API tokens are for automation, not browsers.
  if (me.isError || !me.data || me.data.method !== "session") return null;
  const who = me.data.email || me.data.name || me.data.subject;
  // The role comes from the server's roles file (ADR-0013). No role and no permissions means the
  // file does not name this person: every data page will answer 403.
  const role = me.data.role ?? (me.data.permissions.length === 0 ? "no role" : null);
  return (
    <div className="flex flex-wrap items-center gap-2 text-sm">
      <span className="min-w-0">
        <span className="sr-only sm:not-sr-only">Signed in as </span>
        <strong className="break-all">{who}</strong>
        {role ? <span className="text-muted"> ({role})</span> : null}
      </span>
      <button
        type="button"
        disabled={busy}
        className={toolButtonClass}
        onClick={() => {
          setBusy(true);
          setError(null);
          signOut().catch((e: unknown) => {
            setBusy(false);
            setError(e instanceof Error ? e.message : "Sign-out failed.");
          });
        }}
      >
        Sign out
      </button>
      {error ? (
        <span role="alert" className="text-fail-fg">
          {error}
        </span>
      ) : null}
    </div>
  );
}

function ServerVersion() {
  const health = useQuery(healthQuery());
  if (health.isError) return <span>Server version: not available</span>;
  if (!health.data) return null;
  return (
    <span>
      Server version: <code className="font-mono">{health.data.version}</code> (API {health.data.api})
    </span>
  );
}

/** The navigation item of the current page: the longest path the location starts with. */
function currentItem(pathname: string): NavItem | undefined {
  let best: NavItem | undefined;
  for (const n of NAV_ITEMS) {
    const hit = n.to === "/" ? pathname === "/" : pathname === n.to || pathname.startsWith(`${n.to}/`);
    if (hit && (!best || n.to.length > best.to.length)) best = n;
  }
  return best;
}

function Sidebar({
  restricted,
  groups,
  collapsed,
  drawerOpen,
  closeDrawer,
}: {
  restricted: boolean;
  /** The pages this caller is offered (visibleNav). */
  groups: NavGroup[];
  collapsed: boolean;
  drawerOpen: boolean;
  closeDrawer: () => void;
}) {
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  const active = currentItem(pathname);
  // Collapsed applies on wide screens only; the drawer always shows labels.
  const hideLabel = collapsed ? "lg:sr-only" : "";
  return (
    <div
      id="app-sidebar"
      className={`em-nav fixed inset-y-0 left-0 z-40 w-72 max-w-[85vw] shrink-0 border-r border-nav-border bg-nav-bg text-nav-fg transition-transform duration-200 lg:static lg:z-auto lg:max-w-none lg:translate-x-0 lg:self-stretch lg:shadow-none lg:visible ${
        collapsed ? "lg:w-16" : "lg:w-64"
      } ${drawerOpen ? "visible translate-x-0 shadow-modal" : "invisible -translate-x-full"}`}
    >
      <div className="flex h-full flex-col lg:sticky lg:top-0 lg:h-screen">
        <div className={`flex h-14 shrink-0 items-center gap-2 px-4 ${collapsed ? "lg:justify-center lg:px-2" : ""}`}>
          <Link
            to="/"
            className="flex min-h-8 min-w-0 items-center gap-2.5 rounded-md text-base font-semibold text-nav-fg no-underline"
            title="EvidenceMesh"
          >
            <LogoMark className="h-7 w-7" />
            <span className={hideLabel}>EvidenceMesh</span>
          </Link>
          <button
            type="button"
            onClick={closeDrawer}
            aria-label="Close navigation"
            className="ml-auto inline-flex min-h-8 min-w-8 items-center justify-center rounded-md text-nav-fg hover:bg-nav-hover lg:hidden"
          >
            <CloseIcon className="h-5 w-5" />
          </button>
        </div>
        {groups.length === 0 ? (
          <div className="flex-1" />
        ) : (
          <nav
            aria-label={restricted ? "Help and settings" : "Main"}
            className="min-h-0 flex-1 overflow-y-auto px-2 pt-2 pb-4"
          >
            {groups.map((g) => (
              <div key={g.id} className="mb-4">
                <p
                  id={`nav-group-${g.id}`}
                  className={`px-3 pb-1.5 text-[0.6875rem] font-semibold tracking-wider text-nav-muted uppercase ${hideLabel}`}
                >
                  {g.label}
                </p>
                {collapsed ? <hr aria-hidden="true" className="mx-3 mb-2 hidden border-nav-border lg:block" /> : null}
                <ul aria-labelledby={`nav-group-${g.id}`} className="space-y-0.5">
                  {g.items.map((n) => {
                    const isActive = active?.to === n.to;
                    return (
                      <li key={n.to}>
                        <Link
                          to={n.to}
                          activeOptions={{ exact: true, includeSearch: false }}
                          aria-current={isActive ? "page" : undefined}
                          title={collapsed ? n.label : undefined}
                          onClick={closeDrawer}
                          className={`flex min-h-9 items-center gap-3 rounded-md px-3 py-2 text-sm font-medium no-underline ${
                            collapsed ? "lg:justify-center lg:px-0" : ""
                          } ${
                            isActive
                              ? "bg-nav-active-bg text-white shadow-[inset_3px_0_0_var(--em-nav-focus)]"
                              : "text-nav-fg hover:bg-nav-hover"
                          }`}
                        >
                          <NavIcon name={n.icon} className="h-[1.125rem] w-[1.125rem]" />
                          <span className={hideLabel}>{n.label}</span>
                        </Link>
                      </li>
                    );
                  })}
                </ul>
              </div>
            ))}
          </nav>
        )}
        <div className="hidden shrink-0 border-t border-nav-border p-2 lg:block">
          <button
            type="button"
            onClick={() => setPrefs({ sidebarCollapsed: !collapsed })}
            aria-expanded={!collapsed}
            aria-controls="app-sidebar"
            title={collapsed ? "Expand sidebar ([)" : "Collapse sidebar ([)"}
            className={`flex min-h-9 w-full items-center gap-3 rounded-md px-3 py-2 text-sm text-nav-muted hover:bg-nav-hover hover:text-nav-fg ${
              collapsed ? "justify-center px-0" : ""
            }`}
          >
            {collapsed ? (
              <ExpandIcon className="h-[1.125rem] w-[1.125rem]" />
            ) : (
              <CollapseIcon className="h-[1.125rem] w-[1.125rem]" />
            )}
            <span className={hideLabel}>{collapsed ? "Expand sidebar" : "Collapse sidebar"}</span>
          </button>
        </div>
      </div>
    </div>
  );
}

function TopBar({ menuRef, drawerOpen }: { menuRef: RefObject<HTMLButtonElement | null>; drawerOpen: boolean }) {
  return (
    <header className="em-no-print sticky top-0 z-30 border-b border-border bg-bg/95 backdrop-blur supports-[backdrop-filter]:bg-bg/85">
      <div className="flex min-h-14 flex-wrap items-center gap-x-3 gap-y-2 px-4 py-2 lg:px-6">
        <button
          ref={menuRef}
          type="button"
          onClick={() => setDrawer(true)}
          aria-label="Open navigation"
          aria-expanded={drawerOpen}
          aria-controls="app-sidebar"
          className={`${iconButtonClass} min-h-9 min-w-9 border border-border-strong text-fg lg:hidden`}
        >
          <MenuIcon className="h-5 w-5" />
        </button>
        <div className="min-w-0 flex-1">
          <Breadcrumbs />
        </div>
        {/*
          ORGANISATION SLOT. The caller's organisation on a server with several organisations
          (ADR-0018), with the switcher for people in several; empty on a single-store server.
        */}
        <div data-slot="organisation" className="flex min-w-0 items-center">
          <OrgSwitcher />
        </div>
        <button
          type="button"
          onClick={openPalette}
          className="inline-flex min-h-8 items-center gap-2 rounded-md border border-border-strong bg-surface px-2.5 py-1 text-sm text-muted hover:bg-surface-2 hover:text-fg sm:min-w-56"
          aria-keyshortcuts="Control+K Meta+K"
        >
          <SearchIcon className="h-4 w-4" />
          <span className="hidden sm:inline">Search or jump to…</span>
          <span className="sr-only sm:hidden">Search or jump to</span>
          <kbd className="ml-auto hidden rounded border border-border px-1.5 font-mono text-xs sm:inline">Ctrl K</kbd>
        </button>
        <RefreshControl />
        <button
          type="button"
          onClick={openShortcuts}
          className={`${iconButtonClass} hidden min-h-8 min-w-8 sm:inline-flex`}
          aria-label="Keyboard shortcuts"
          title="Keyboard shortcuts (?)"
        >
          <KeyboardIcon className="h-5 w-5" />
        </button>
        <ThemeSelect />
        <CurrentUser />
      </div>
    </header>
  );
}

/**
 * The root layout: the sign-in page (ADR-0025) gets a bare shell (no navigation, no data: nothing
 * there is open before signing in); every other page the full app shell.
 */
export function Layout({ children }: { children?: ReactNode }) {
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  return pathname === SIGN_IN_PATH ? <BareShell>{children}</BareShell> : <AppShell>{children}</AppShell>;
}

function BareShell({ children }: { children?: ReactNode }) {
  useEffect(() => applyPrefs(readPrefs()), []);
  return (
    <div className="flex min-h-screen flex-col">
      <header className="border-b border-border bg-bg">
        <div className="mx-auto flex max-w-[96rem] items-center gap-2 px-4 py-3 font-semibold lg:px-8">
          <LogoMark className="h-7 w-7" /> EvidenceMesh
        </div>
      </header>
      <main id="main" tabIndex={-1} className="mx-auto w-full max-w-[96rem] flex-1 px-4 py-8 focus:outline-none lg:px-8">
        {children ?? <Outlet />}
      </main>
      <footer className="border-t border-border bg-bg">
        <p className="mx-auto max-w-[96rem] px-4 py-4 text-sm text-muted lg:px-8">
          Test results and validation evidence for your own method validation or verification.
        </p>
      </footer>
      <Toasts />
    </div>
  );
}

function AppShell({ children }: { children?: ReactNode }) {
  useFocusHeadingOnNavigate();
  const me = useQuery(meQuery());
  // An auditor without "read" can open only the runs their grants name: the other pages would
  // all answer 403, so they are not offered.
  const auditorOnly = auditorGrants(me.data) !== undefined && !me.data?.permissions.includes("read");
  // Pages that need a permission (the audit log needs audit:read) are offered only with it.
  const permissions = me.data?.permissions;
  const groups = useMemo(() => visibleNav(permissions ?? [], auditorOnly), [permissions, auditorOnly]);
  const pages = useMemo(() => groups.flatMap((g) => g.items), [groups]);
  useGlobalShortcuts(auditorOnly, pages);
  const prefs = usePrefs();
  const { drawer } = ui.use();
  const desktop = useIsDesktop();
  const menuRef = useRef<HTMLButtonElement>(null);
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  const drawerModal = drawer && !desktop;

  // Apply the stored preferences once (theme-init.js did it before paint; this keeps them in sync).
  useEffect(() => applyPrefs(readPrefs()), []);
  // A new page closes the drawer.
  useEffect(() => setDrawer(false), [pathname]);
  // The drawer: Escape closes it; focus goes into it on open and back to the menu button on close.
  const wasOpen = useRef(false);
  useEffect(() => {
    if (drawerModal) {
      document.querySelector<HTMLElement>("#app-sidebar a, #app-sidebar button")?.focus();
      const onKey = (e: KeyboardEvent) => {
        if (e.key === "Escape") setDrawer(false);
      };
      window.addEventListener("keydown", onKey);
      wasOpen.current = true;
      return () => window.removeEventListener("keydown", onKey);
    }
    if (wasOpen.current) {
      wasOpen.current = false;
      menuRef.current?.focus();
    }
    return undefined;
  }, [drawerModal]);

  return (
    <div className="min-h-screen lg:flex">
      <a
        href="#main"
        onClick={(e) => {
          e.preventDefault();
          document.getElementById("main")?.focus();
        }}
        className="sr-only focus:not-sr-only focus:absolute focus:top-2 focus:left-2 focus:z-50 focus:rounded-md focus:bg-accent focus:px-3 focus:py-2 focus:text-accent-fg"
      >
        Skip to main content
      </a>
      <Sidebar
        restricted={auditorOnly}
        groups={groups}
        collapsed={prefs.sidebarCollapsed}
        drawerOpen={drawer}
        closeDrawer={() => setDrawer(false)}
      />
      {drawerModal ? (
        <div
          aria-hidden="true"
          className="fixed inset-0 z-30 bg-(--em-backdrop) lg:hidden"
          onClick={() => setDrawer(false)}
        />
      ) : null}
      <div className="flex min-h-screen min-w-0 flex-1 flex-col" inert={drawerModal}>
        <TopBar menuRef={menuRef} drawerOpen={drawer} />
        <main
          id="main"
          tabIndex={-1}
          className="em-print-full mx-auto w-full max-w-[96rem] flex-1 px-4 py-6 focus:outline-none lg:px-8 lg:py-8"
        >
          <AuditorAccess />
          {children ?? <Outlet />}
        </main>
        <footer className="em-no-print border-t border-border bg-bg">
          <div className="mx-auto flex max-w-[96rem] flex-wrap items-center gap-x-6 gap-y-2 px-4 py-4 text-sm text-muted lg:px-8">
            <p className="max-w-2xl">
              Test results and validation evidence for your own method validation or verification. EvidenceMesh reports
              what its tests observed; the judgement on fitness for purpose is yours.
            </p>
            <a href={FEED_URL} className="inline-flex items-center gap-1">
              <FeedIcon /> Atom drift feed
            </a>
            <a href={JSON_FEED_URL}>JSON drift feed</a>
            <a href={OPENAPI_URL}>API contract (OpenAPI)</a>
            <ServerVersion />
          </div>
        </footer>
      </div>
      <CommandPalette restricted={auditorOnly} pages={pages} />
      <ShortcutsHelp />
      <Toasts />
    </div>
  );
}
