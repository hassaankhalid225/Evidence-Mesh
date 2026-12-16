// Getting started: what the dashboard is for, the usual path through it, and what each term means
// (the same definitions as the inline help). Static: it reads no API data, so it works for every
// caller, an External Auditor included.
import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { OPENAPI_URL } from "../api/client";
import { Kbd } from "../components/ShortcutsHelp";
import { PageHeader, Section, secondaryButtonClass } from "../components/Page";
import { GLOSSARY, GLOSSARY_ORDER } from "../lib/glossary";
import { openPalette, openShortcuts } from "../lib/ui";

function Step({ n, title, children }: { n: number; title: string; children: ReactNode }) {
  return (
    <li className="flex gap-3 rounded-lg border border-border bg-surface p-4">
      <span
        aria-hidden="true"
        className="flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-accent text-sm font-semibold text-accent-fg"
      >
        {n}
      </span>
      <div className="min-w-0 space-y-1 text-sm">
        <h3 className="text-base font-semibold text-fg">{title}</h3>
        {children}
      </div>
    </li>
  );
}

export function HelpPage() {
  return (
    <>
      <PageHeader title="Getting started" summary="What this dashboard shows, and how to use it.">
        <p>
          EvidenceMesh tests, on a schedule, whether cloud evidence collection (Microsoft 365, Google Workspace, Slack)
          still returns complete and correct data, and records signed test results. This dashboard is read only: it
          shows those results and lets you download validation evidence for your own method validation records. It
          changes nothing on the server.
        </p>
      </PageHeader>

      <Section title="The usual path" id="help-path">
        <ol className="grid gap-3 md:grid-cols-2">
          <Step n={1} title="Check the Overview">
            <p className="text-muted">
              One cell per provider and evidence type shows its latest verdict. Open drift issues and gaps are counted
              at the top.
            </p>
            <Link to="/">Open the Overview</Link>
          </Step>
          <Step n={2} title="Look into a run">
            <p className="text-muted">
              A run page lists its findings, the verifier&apos;s checks and its configuration. Filter the Runs list by
              verdict, stream, provider or dates; your filters stay in the address, so you can bookmark or share them.
            </p>
            <Link to="/runs" search={{ verdict: "FAIL" }}>
              Show failing runs
            </Link>
          </Step>
          <Step n={3} title="Follow drift">
            <p className="text-muted">
              Each drift issue shows when it was first seen, whether it repeated, what changed before and after, and
              whether our own configuration changed at the same time (Compare runs).
            </p>
            <Link to="/drift">Open Drift</Link>
          </Step>
          <Step n={4} title="Keep the validation evidence">
            <p className="text-muted">
              Download a run&apos;s evidence pack or report from its page, the Weekly Drift Report, or preview a period
              pack. Anyone can check a pack offline with <code className="font-mono">emverify</code>; no account or
              network is needed.
            </p>
            <span className="flex flex-wrap gap-x-4">
              <Link to="/weekly">Weekly report</Link>
              <Link to="/packs">Period packs</Link>
            </span>
          </Step>
        </ol>
      </Section>

      <Section
        title="What the words mean"
        id="help-glossary"
        description="The same definitions appear behind the small ? buttons next to these terms on other pages."
      >
        <dl className="divide-y divide-border">
          {GLOSSARY_ORDER.map((id) => {
            const t = GLOSSARY[id];
            return (
              <div
                key={id}
                id={`term-${id}`}
                className="grid scroll-mt-20 gap-1 py-3 sm:grid-cols-[14rem_1fr] sm:gap-6"
              >
                <dt className="text-sm font-semibold text-fg">{t.term}</dt>
                <dd className="space-y-1 text-sm text-muted">
                  <p>{t.short}</p>
                  {t.more ? <p>{t.more}</p> : null}
                </dd>
              </div>
            );
          })}
        </dl>
      </Section>

      <Section title="Getting around faster" id="help-faster">
        <ul className="space-y-2 text-sm">
          <li>
            <Kbd>Ctrl</Kbd> <Kbd>K</Kbd> (<Kbd>⌘</Kbd> <Kbd>K</Kbd> on a Mac) searches pages, streams, run IDs and drift
            issues.{" "}
            <button type="button" className="text-accent underline" onClick={openPalette}>
              Open search
            </button>
          </li>
          <li>
            <Kbd>?</Kbd> lists every keyboard shortcut.{" "}
            <button type="button" className="text-accent underline" onClick={openShortcuts}>
              Show shortcuts
            </button>
          </li>
          <li>
            Every list can be searched, sorted by a column, narrowed to the columns you need and exported as CSV. Save
            filters you use often as a view.
          </li>
          <li>
            Theme, table density, time zone, page size and auto-refresh are in <Link to="/settings">Settings</Link>,
            kept in this browser only.
          </li>
        </ul>
      </Section>

      <Section title="What these results are, and are not" id="help-scope">
        <ul className="list-disc space-y-1 pl-5 text-sm text-muted">
          <li>
            Verdicts come only from fixed, versioned rules compared against planted ground truth. No machine-learning or
            language model decides a verdict.
          </li>
          <li>
            A result describes what our tests observed in a test tenant through the provider&apos;s official API. It is
            not a statement about the provider, and not a judgement on your own collection method: fitness for purpose
            is for you to decide.
          </li>
          <li>Drift detected means a test result changed; its cause is for a person to investigate.</li>
        </ul>
        <p className="mt-3">
          <a href={OPENAPI_URL} className={secondaryButtonClass}>
            API contract (OpenAPI)
          </a>
        </p>
      </Section>
    </>
  );
}
