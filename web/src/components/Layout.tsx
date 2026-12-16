import { useEffect, useRef, useState, type ReactNode } from "react";
import { Link, Outlet, useRouter } from "@tanstack/react-router";
import { useQuery } from "@tanstack/react-query";
import { healthQuery, meQuery } from "../api/queries";
import { signOut } from "../lib/auth";
import { FEED_URL, JSON_FEED_URL, OPENAPI_URL } from "../api/client";
import {
  applyTheme,
  readThemePreference,
  saveThemePreference,
  watchSystemTheme,
  type ThemePreference,
} from "../lib/theme";
import { FeedIcon } from "./icons";

const nav: {
  to: "/" | "/runs" | "/drift" | "/gaps" | "/weekly" | "/packs" | "/changes" | "/alerts";
  label: string;
}[] = [
  { to: "/", label: "Overview" },
  { to: "/runs", label: "Runs" },
  { to: "/drift", label: "Drift" },
  { to: "/gaps", label: "Gaps" },
  { to: "/weekly", label: "Weekly" },
  { to: "/packs", label: "Packs" },
  { to: "/changes", label: "Provider changes" },
  { to: "/alerts", label: "Alert deliveries" },
];

function ThemeSelect() {
  const [pref, setPref] = useState<ThemePreference>(() => readThemePreference());
  const prefRef = useRef(pref);
  useEffect(() => {
    prefRef.current = pref;
    applyTheme(pref);
  }, [pref]);
  useEffect(() => watchSystemTheme(() => prefRef.current), []);
  return (
    <label className="flex items-center gap-2 text-sm">
      <span>Theme</span>
      <select
        className="rounded border border-border-strong bg-bg px-2 py-1 text-sm text-fg"
        value={pref}
        onChange={(e) => {
          const v = e.target.value as ThemePreference;
          saveThemePreference(v);
          setPref(v);
        }}
      >
        <option value="system">System</option>
        <option value="light">Light</option>
        <option value="dark">Dark</option>
      </select>
    </label>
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

/** The signed-in user and a sign-out button; nothing when the server has no authentication. */
function CurrentUser() {
  const me = useQuery(meQuery());
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  // Nothing to show: no authentication on this server ({method: "none"}), an older server without
  // /me (404), or no valid session (401). API tokens are for automation, not browsers.
  if (me.isError || !me.data || me.data.method !== "session") return null;
  const who = me.data.email || me.data.name || me.data.subject;
  // The role comes from the server's roles file (ADR-0013). No role and no permissions means the
  // file does not name this person: every data page will answer 403.
  const role = me.data.role ?? (me.data.permissions.length === 0 ? "no role" : null);
  return (
    <div className="flex flex-wrap items-center gap-2 text-sm">
      <span>
        Signed in as <strong className="break-all">{who}</strong>
        {role ? <span className="text-muted"> ({role})</span> : null}
      </span>
      <button
        type="button"
        disabled={busy}
        className="rounded border border-border-strong bg-bg px-2 py-1 text-sm font-medium text-fg hover:bg-surface-2 disabled:opacity-60"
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

export function Layout({ children }: { children?: ReactNode }) {
  useFocusHeadingOnNavigate();
  return (
    <div className="flex min-h-screen flex-col">
      <a
        href="#main"
        onClick={(e) => {
          e.preventDefault();
          document.getElementById("main")?.focus();
        }}
        className="sr-only focus:not-sr-only focus:absolute focus:left-2 focus:top-2 focus:z-50 focus:rounded focus:bg-accent focus:px-3 focus:py-2 focus:text-accent-fg"
      >
        Skip to main content
      </a>
      <header className="border-b border-border bg-surface">
        <div className="mx-auto flex max-w-screen-2xl flex-wrap items-center gap-x-6 gap-y-2 px-4 py-3">
          <Link to="/" className="text-lg font-bold text-fg no-underline">
            EvidenceMesh
          </Link>
          <nav aria-label="Main" className="flex-1">
            <ul className="flex flex-wrap gap-1">
              {nav.map((n) => (
                <li key={n.to}>
                  <Link
                    to={n.to}
                    activeOptions={{ exact: n.to === "/", includeSearch: false }}
                    className="block rounded px-3 py-1.5 text-sm font-medium text-fg no-underline hover:bg-surface-2"
                    activeProps={{ className: "bg-surface-2 underline decoration-2 underline-offset-4" }}
                  >
                    {n.label}
                  </Link>
                </li>
              ))}
            </ul>
          </nav>
          <CurrentUser />
          <ThemeSelect />
        </div>
      </header>
      <main id="main" tabIndex={-1} className="mx-auto w-full max-w-screen-2xl flex-1 px-4 py-6 focus:outline-none">
        {children ?? <Outlet />}
      </main>
      <footer className="border-t border-border bg-surface">
        <div className="mx-auto flex max-w-screen-2xl flex-wrap items-center gap-x-6 gap-y-2 px-4 py-4 text-sm text-muted">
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
  );
}
