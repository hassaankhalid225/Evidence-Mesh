// Settings: how this dashboard looks and behaves for the person using it. Every choice is kept in
// this browser only (localStorage) and is never sent to the server; nothing here changes test
// results, the ledger or what other people see.
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { authMethodsQuery, meQuery } from "../api/queries";
import type { ReactNode } from "react";
import { CopyButton } from "../components/CopyButton";
import { Empty, Field, Fields, PageHeader, Section, secondaryButtonClass } from "../components/Page";
import { clearHiddenColumns } from "../lib/columns";
import { browserTimeZone, formatLocal, formatUTC, zoneOffsetNow } from "../lib/format";
import { ADMIN_PERMS, NAV_ITEMS } from "../lib/nav";
import {
  PAGE_SIZES,
  REFRESH_INTERVALS,
  resetPrefs,
  setPrefs,
  usePrefs,
  type Density,
  type Motion,
  type PageSize,
  type RefreshInterval,
  type TimeDisplay,
} from "../lib/prefs";
import type { ThemePreference } from "../lib/theme";
import { toast } from "../lib/toast";
import { clearViews, deleteView, useViews } from "../lib/views";

interface Choice<T extends string | number> {
  value: T;
  label: string;
  hint?: ReactNode;
}

/** A labelled group of radio buttons; a choice applies at once. */
function Radios<T extends string | number>({
  name,
  legend,
  description,
  value,
  choices,
  onChange,
}: {
  name: string;
  legend: string;
  description?: ReactNode;
  value: T;
  choices: Choice<T>[];
  onChange: (v: T) => void;
}) {
  const id = `pref-${name}`;
  return (
    <div className="grid gap-2 border-t border-border py-4 first:border-t-0 first:pt-0 last:pb-0 sm:grid-cols-[16rem_1fr] sm:gap-6">
      <div>
        <p id={`${id}-label`} className="text-sm font-semibold text-fg">
          {legend}
        </p>
        {description ? (
          <p id={`${id}-desc`} className="pt-1 text-sm text-muted">
            {description}
          </p>
        ) : null}
      </div>
      <div
        role="radiogroup"
        aria-labelledby={`${id}-label`}
        aria-describedby={description ? `${id}-desc` : undefined}
        className="flex flex-col gap-1.5"
      >
        {choices.map((c) => (
          <label key={String(c.value)} className="flex min-h-7 items-start gap-2 text-sm">
            <input
              type="radio"
              name={name}
              value={String(c.value)}
              checked={c.value === value}
              onChange={() => onChange(c.value)}
              className="mt-0.5 h-4 w-4 accent-accent"
            />
            <span>
              <span className="text-fg">{c.label}</span>
              {c.hint ? <span className="block text-xs text-muted">{c.hint}</span> : null}
            </span>
          </label>
        ))}
      </div>
    </div>
  );
}

const refreshLabel = (s: RefreshInterval) =>
  s === 0 ? "Off" : s < 60 ? `Every ${s} seconds` : s === 60 ? "Every minute" : `Every ${s / 60} minutes`;

function pageLabel(path: string): string {
  return NAV_ITEMS.find((n) => n.to === path)?.label ?? path;
}

function SavedViewsList() {
  const views = useViews();
  const pages = Object.keys(views).sort();
  if (pages.length === 0) {
    return (
      <Empty title="No saved views yet.">
        On a list page (Runs, Drift, Gaps, Provider changes, Alert deliveries), set the filters you use often, then open
        Views and save them under a name.
      </Empty>
    );
  }
  return (
    <div className="space-y-4">
      <ul className="space-y-3">
        {pages.map((page) => (
          <li key={page}>
            <h3 className="text-sm font-semibold text-fg">{pageLabel(page)}</h3>
            <ul className="mt-1 divide-y divide-border rounded-md border border-border">
              {(views[page] ?? []).map((v) => (
                <li key={v.name} className="flex flex-wrap items-center gap-2 px-3 py-1.5 text-sm">
                  <Link
                    to={page as "/runs"}
                    search={v.search as never}
                    className="min-w-0 flex-1 truncate"
                    title={`Open ${pageLabel(page)} with the view “${v.name}”`}
                  >
                    {v.name}
                  </Link>
                  <code className="hidden max-w-md truncate font-mono text-xs text-muted md:inline">
                    {new URLSearchParams(v.search).toString() || "no filters"}
                  </code>
                  <button
                    type="button"
                    aria-label={`Delete the view ${v.name}`}
                    className="min-h-6 rounded px-2 text-sm text-fail-fg underline hover:bg-fail-bg"
                    onClick={() => {
                      deleteView(page, v.name);
                      toast(`Deleted the view “${v.name}”.`);
                    }}
                  >
                    Delete
                  </button>
                </li>
              ))}
            </ul>
          </li>
        ))}
      </ul>
      <button
        type="button"
        className={secondaryButtonClass}
        onClick={() => {
          clearViews();
          toast("Deleted every saved view.");
        }}
      >
        Delete all saved views
      </button>
    </div>
  );
}

/** Settings → Administration: offered only to callers with an administration permission. */
function AdministrationLink() {
  const me = useQuery(meQuery());
  const perms = me.data?.permissions ?? [];
  if (!ADMIN_PERMS.some((p) => perms.includes(p))) return null;
  return (
    <Section
      title="Administration"
      id="settings-admin"
      description="Server settings that affect everyone: auditor grants, alert routes, signing keys, the audit log and roles. Changes there are recorded in the audit log."
    >
      <Link to="/admin" className={secondaryButtonClass}>
        Open Administration
      </Link>
    </Section>
  );
}

/**
 * The server's SAML service provider details (ADR-0025), read only: what an identity provider's
 * administrator enters to register this server. Shown only when the server offers SAML sign-in.
 */
function SamlDetails() {
  const methods = useQuery(authMethodsQuery());
  const saml = methods.data?.methods.find((m) => m.method === "saml");
  if (!saml?.entityId) return null;
  const rows: [string, string | undefined][] = [
    ["SP entity ID", saml.entityId],
    ["SP metadata URL", saml.metadataUrl],
    ["Assertion consumer service (HTTP-POST)", saml.acsUrl],
  ];
  return (
    <Section
      title="Single sign-on (SAML)"
      id="settings-saml"
      description="Set by the server's operator (emserver --saml-* flags); read only here. Give these to your identity provider's administrator, or the metadata URL alone."
    >
      <Fields>
        {rows.map(([label, value]) =>
          value ? (
            <Field key={label} label={label}>
              <span className="font-mono break-all">{value}</span> <CopyButton value={value} what={label} />
            </Field>
          ) : null,
        )}
      </Fields>
    </Section>
  );
}

export function SettingsPage() {
  const prefs = usePrefs();
  const zone = browserTimeZone();
  const now = new Date().toISOString();
  return (
    <>
      <PageHeader
        title="Settings"
        summary="How this dashboard looks and behaves for you."
        actions={
          <button
            type="button"
            className={secondaryButtonClass}
            onClick={() => {
              resetPrefs();
              clearHiddenColumns();
              toast("Settings and column choices are back to their defaults.");
            }}
          >
            Reset to defaults
          </button>
        }
      >
        <p>
          Stored in this browser only and never sent to the server. They change nothing in the test results, the ledger
          or what other people see, and apply at once.
        </p>
      </PageHeader>

      <Section title="Appearance" id="settings-appearance">
        <Radios<ThemePreference>
          name="theme"
          legend="Theme"
          description="System follows your operating system's light or dark setting."
          value={prefs.theme}
          onChange={(theme) => setPrefs({ theme })}
          choices={[
            { value: "system", label: "System" },
            { value: "light", label: "Light" },
            { value: "dark", label: "Dark" },
          ]}
        />
        <Radios<Density>
          name="density"
          legend="Table density"
          description="Compact fits more rows on screen."
          value={prefs.density}
          onChange={(density) => setPrefs({ density })}
          choices={[
            { value: "comfortable", label: "Comfortable" },
            { value: "compact", label: "Compact" },
          ]}
        />
        <Radios<Motion>
          name="motion"
          legend="Motion"
          description="Reduce turns off animations (loading pulses, panel transitions)."
          value={prefs.motion}
          onChange={(motion) => setPrefs({ motion })}
          choices={[
            { value: "system", label: "Follow the system setting" },
            { value: "reduce", label: "Reduce motion" },
          ]}
        />
      </Section>

      <Section title="Time" id="settings-time">
        <Radios<TimeDisplay>
          name="time"
          legend="Show times in"
          description="Every time keeps its zone on screen. Exports, reports and evidence packs always use UTC."
          value={prefs.time}
          onChange={(time) => setPrefs({ time })}
          choices={[
            { value: "utc", label: "UTC (default)", hint: `Now: ${formatUTC(now)}` },
            {
              value: "local",
              label: `This browser's time zone: ${zone} (${zoneOffsetNow(zone)})`,
              hint: `Now: ${formatLocal(now, zone)}. Hover a time to see it in UTC.`,
            },
          ]}
        />
      </Section>

      <Section title="Lists and data" id="settings-lists">
        <Radios<PageSize>
          name="pageSize"
          legend="Rows per page"
          description="How many runs, drift issues, drift events, gaps or provider changes each request asks the server for. A page's own Per page choice wins."
          value={prefs.pageSize}
          onChange={(pageSize) => setPrefs({ pageSize })}
          choices={PAGE_SIZES.map((n) => ({ value: n, label: String(n) }))}
        />
        <Radios<RefreshInterval>
          name="autoRefresh"
          legend="Auto-refresh"
          description="Fetches the open page again on a timer. The Refresh button in the top bar always works."
          value={prefs.autoRefresh}
          onChange={(autoRefresh) => setPrefs({ autoRefresh })}
          choices={REFRESH_INTERVALS.map((s) => ({ value: s, label: refreshLabel(s) }))}
        />
      </Section>

      <Section title="Keyboard" id="settings-keyboard">
        <div className="grid gap-2 sm:grid-cols-[16rem_1fr] sm:gap-6">
          <div>
            <p className="text-sm font-semibold text-fg">Single-key shortcuts</p>
            <p className="pt-1 text-sm text-muted">
              Keys such as <kbd className="font-mono">?</kbd>, <kbd className="font-mono">/</kbd> and{" "}
              <kbd className="font-mono">g</kbd> then a letter. Turn them off if they clash with speech input or other
              tools. Ctrl+K (⌘K on a Mac) always opens search.
            </p>
          </div>
          <label className="flex min-h-7 items-start gap-2 text-sm">
            <input
              type="checkbox"
              checked={prefs.shortcuts}
              onChange={(e) => setPrefs({ shortcuts: e.target.checked })}
              className="mt-0.5 h-4 w-4 accent-accent"
            />
            <span className="text-fg">Use single-key shortcuts</span>
          </label>
        </div>
      </Section>

      <Section
        title="Saved views"
        id="settings-views"
        description="Named filter presets of list pages, kept in this browser."
      >
        <SavedViewsList />
      </Section>

      <SamlDetails />
      <AdministrationLink />
    </>
  );
}
