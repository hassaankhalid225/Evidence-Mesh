import { useEffect, useRef, useState, type ReactNode } from "react";
import { Link, Outlet, useRouter } from "@tanstack/react-router";
import { useQuery } from "@tanstack/react-query";
import { healthQuery, meQuery } from "../api/queries";
import { nav as browser, signOut, switchOrganisationUrl } from "../lib/auth";
import { FEED_URL, JSON_FEED_URL, OPENAPI_URL, type Me, type MeGrant, type MeOrganisation } from "../api/client";
import {
  applyTheme,
  readThemePreference,
  saveThemePreference,
  watchSystemTheme,
  type ThemePreference,
} from "../lib/theme";
import { FeedIcon } from "./icons";
import { Time } from "./Time";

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
    <section aria-label="Your auditor access" className="mb-6 rounded border border-border bg-surface p-4">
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
                Grant <strong>{g.name}</strong>: read-only access to {g.runs.length === 1 ? "this run" : "these runs"}{" "}
                (detail, report and evidence pack) until <Time iso={g.expiresAt} />.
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

/** The caller's organisation on a server with several organisations (ADR-0018); undefined otherwise. */
function organisationOf(me: Me | undefined): MeOrganisation | undefined {
  return me && me.method !== "none" ? me.organisation : undefined;
}

/**
 * The organisation whose data the app shows, on a server with several organisations. A signed-in
 * person named by several organisations' roles files can switch: the server binds a new sign-in
 * to the chosen organisation (the credential, never a request parameter, selects the data). API
 * tokens and grant tokens belong to one organisation and cannot switch.
 */
function CurrentOrganisation() {
  const me = useQuery(meQuery());
  const [choice, setChoice] = useState<string | null>(null);
  const org = organisationOf(me.data);
  if (!org) return null;
  const options = me.data?.method === "session" ? (me.data.organisations ?? []) : [];
  if (options.length < 2) {
    return (
      <span className="text-sm">
        Organisation: <strong className="break-all">{org.name}</strong>
      </span>
    );
  }
  const selected = choice ?? org.id;
  return (
    <div className="flex flex-wrap items-center gap-2 text-sm">
      <label className="flex items-center gap-2">
        <span>Organisation</span>
        <select
          className="rounded border border-border-strong bg-bg px-2 py-1 text-sm text-fg"
          value={selected}
          onChange={(e) => setChoice(e.target.value)}
        >
          {options.map((o) => (
            <option key={o.id} value={o.id}>
              {o.name}
            </option>
          ))}
        </select>
      </label>
      <button
        type="button"
        disabled={selected === org.id}
        className="rounded border border-border-strong bg-bg px-2 py-1 text-sm font-medium text-fg hover:bg-surface-2 disabled:opacity-60"
        onClick={() => browser.assign(switchOrganisationUrl(selected))}
      >
        Switch (signs in again)
      </button>
    </div>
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
  const me = useQuery(meQuery());
  // An auditor without "read" can open only the runs their grants name: the other pages would
  // all answer 403, so they are not offered.
  const auditorOnly = auditorGrants(me.data) !== undefined && !me.data?.permissions.includes("read");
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
          {auditorOnly ? (
            <div className="flex-1" />
          ) : (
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
          )}
          <CurrentOrganisation />
          <CurrentUser />
          <ThemeSelect />
        </div>
      </header>
      <main id="main" tabIndex={-1} className="mx-auto w-full max-w-screen-2xl flex-1 px-4 py-6 focus:outline-none">
        <AuditorAccess />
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
