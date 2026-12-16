import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import { useState, type ReactNode } from "react";
import { weeklyPdfUrl, weeklyReportUrl, type WeeklyReport, type WeeklyStatus, type WeeklyStream } from "../api/client";
import { weeklyQuery } from "../api/queries";
import { Badge, DriftStatusBadge, VerdictBadge, type Tone } from "../components/Badge";
import { Hash } from "../components/Hash";
import { ExternalIcon, GapIcon } from "../components/icons";
import {
  Empty,
  PageHeader,
  secondaryButtonClass,
  Section,
  TableRegion,
  td,
  tdNum,
  th,
  thNum,
} from "../components/Page";
import { QueryView } from "../components/QueryView";
import { Time } from "../components/Time";
import { safeHttpUrl } from "../lib/format";
import { isoWeekStart, shiftIsoWeek } from "../lib/isoweek";

const route = getRouteApi("/weekly");

const statusTone: Record<WeeklyStatus, Tone> = {
  "drift-detected": "fail",
  "under-confirmation": "warn",
  pass: "pass",
  inconclusive: "neutral",
  "not-tested": "neutral",
};

const statusLabel: Record<WeeklyStatus, string> = {
  "drift-detected": "drift detected",
  "under-confirmation": "under confirmation",
  pass: "pass",
  inconclusive: "inconclusive",
  "not-tested": "not tested",
};

function WeeklyStatusBadge({ status }: { status: WeeklyStatus }) {
  return (
    <Badge tone={statusTone[status] ?? "neutral"} {...(status === "not-tested" ? { icon: <GapIcon /> } : {})}>
      {statusLabel[status] ?? status}
    </Badge>
  );
}

const VERDICT_ORDER = ["PASS", "WARN", "FAIL", "INCONCLUSIVE", "SEED_INCOMPLETE"];

function Verdicts({ verdicts }: { verdicts: WeeklyStream["verdicts"] }) {
  const keys = Object.keys(verdicts).sort(
    (a, b) => (VERDICT_ORDER.indexOf(a) + 1 || 99) - (VERDICT_ORDER.indexOf(b) + 1 || 99) || a.localeCompare(b),
  );
  if (keys.length === 0) return <span className="text-muted">none</span>;
  return (
    <ul className="space-y-0.5 text-xs">
      {keys.map((k) => (
        <li key={k} className="tabular-nums">
          {k} {verdicts[k]}
        </li>
      ))}
    </ul>
  );
}

function RunLink({ id }: { id: string | undefined }) {
  if (!id) return <span className="text-muted">none</span>;
  return (
    <Link to="/runs/$runId" params={{ runId: id }} className="font-mono text-xs whitespace-nowrap">
      {id}
    </Link>
  );
}

function Tiles({ r }: { r: WeeklyReport }) {
  const tiles: { label: string; value: number }[] = [
    { label: "Streams", value: r.summary.streams },
    { label: "Drift detected", value: r.summary.driftDetected },
    { label: "Under confirmation", value: r.summary.underConfirmation },
    { label: "Pass", value: r.summary.pass },
    { label: "Inconclusive", value: r.summary.inconclusive },
    { label: "Not tested", value: r.summary.notTested },
  ];
  return (
    <dl className="mb-6 grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-6">
      {tiles.map((t) => (
        <div key={t.label} className="rounded-lg border border-border bg-bg p-4 shadow-card">
          <dt className="text-xs font-medium text-muted">{t.label}</dt>
          <dd className="mt-1 text-2xl font-semibold text-fg tabular-nums">{t.value}</dd>
        </div>
      ))}
    </dl>
  );
}

function StreamsTable({ streams }: { streams: WeeklyStream[] }) {
  if (streams.length === 0) return <Empty>The ledger records no test stream for this week.</Empty>;
  return (
    <TableRegion label="Weekly streams">
      <table className="w-full border-collapse">
        <caption className="sr-only">Status of each test stream in the week</caption>
        <thead>
          <tr>
            <th scope="col" className={th}>
              Stream
            </th>
            <th scope="col" className={th}>
              Status
            </th>
            <th scope="col" className={thNum}>
              Runs
            </th>
            <th scope="col" className={th}>
              Verdicts
            </th>
            <th scope="col" className={th}>
              Last run in the week
            </th>
            <th scope="col" className={th}>
              Gaps
            </th>
            <th scope="col" className={th}>
              Open drift issues at the end of the week
            </th>
            <th scope="col" className={th}>
              Drift events in the week
            </th>
          </tr>
        </thead>
        <tbody>
          {streams.map((s) => (
            <tr key={s.stream}>
              <th scope="row" className={`${td} text-left font-normal`}>
                <code className="inline-block min-w-48 font-mono text-xs break-all">{s.stream}</code>
                <div className="text-xs text-muted">provider {s.provider}</div>
              </th>
              <td className={td}>
                <WeeklyStatusBadge status={s.status} />
              </td>
              <td className={tdNum}>{s.runs}</td>
              <td className={td}>
                <Verdicts verdicts={s.verdicts} />
              </td>
              <td className={td}>
                {s.lastRun ? (
                  <div className="space-y-1">
                    <VerdictBadge verdict={s.lastRun.verdict} />
                    <div className="text-xs">
                      <Time iso={s.lastRun.at} />
                    </div>
                    <RunLink id={s.lastRun.runId} />
                  </div>
                ) : (
                  <span className="text-muted">no run</span>
                )}
              </td>
              <td className={`${td} text-xs`}>
                {s.gaps.length === 0 ? (
                  <span className="tabular-nums">{s.gapSlots} slots</span>
                ) : (
                  <ul className="space-y-1">
                    {s.gaps.map((g, i) => (
                      <li key={`${g.from}-${i}`}>
                        {g.slots} {g.reason}: <Time iso={g.from} />
                        {g.to !== g.from ? (
                          <>
                            {" "}
                            to <Time iso={g.to} />
                          </>
                        ) : null}
                      </li>
                    ))}
                  </ul>
                )}
              </td>
              <td className={`${td} text-xs`}>
                {s.openIssues.length === 0 ? (
                  <span>none</span>
                ) : (
                  <ul className="space-y-2">
                    {s.openIssues.map((o) => (
                      <li key={o.signature}>
                        <DriftStatusBadge status={o.status} />{" "}
                        <Link
                          to="/drift/issue"
                          search={{ stream: s.stream, signature: o.signature }}
                          className="font-mono break-all"
                        >
                          {o.signature}
                        </Link>
                        <div className="text-muted">
                          first seen <RunLink id={o.firstSeen} />
                        </div>
                      </li>
                    ))}
                  </ul>
                )}
              </td>
              <td className={`${td} text-xs`}>
                {s.events.length === 0 ? (
                  <span>none</span>
                ) : (
                  <details>
                    <summary className="cursor-pointer">{s.events.length} transitions</summary>
                    <ol className="mt-2 space-y-2">
                      {s.events.map((e, i) => (
                        <li key={`${e.runId}-${e.signature}-${i}`}>
                          <span className="inline-flex items-center gap-1 whitespace-nowrap">
                            {e.from ? <DriftStatusBadge status={e.from} /> : <span className="text-muted">new</span>}
                            <span aria-hidden="true">→</span>
                            <span className="sr-only">to</span>
                            <DriftStatusBadge status={e.to} />
                          </span>{" "}
                          <code className="font-mono break-all">{e.signature}</code>
                          <div className="text-muted">
                            <Time iso={e.at} />
                            {e.configChanged && e.configChanged.length > 0 ? (
                              <> · our configuration changed: {e.configChanged.join(", ")}</>
                            ) : null}
                          </div>
                        </li>
                      ))}
                    </ol>
                  </details>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableRegion>
  );
}

function ProviderChanges({ r }: { r: WeeklyReport }) {
  if (!r.changeWatcher) {
    return <Empty>No change log was read for this report: the server has no change watcher configured.</Empty>;
  }
  if (r.providerChanges.length === 0) {
    return <Empty>No provider change flagged as a drift candidate is dated in this week.</Empty>;
  }
  return (
    <ul className="space-y-3">
      {r.providerChanges.map((c) => {
        const href = safeHttpUrl(c.link);
        return (
          <li key={c.id} className="rounded-md border border-border bg-surface p-3 text-sm">
            <p className="font-semibold">
              {href ? (
                <a href={href} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1">
                  {c.title}
                  <ExternalIcon />
                  <span className="sr-only">(external site, opens in a new tab)</span>
                </a>
              ) : (
                c.title
              )}
            </p>
            <p className="text-xs text-muted">
              <Time iso={c.date} /> · source <code className="font-mono">{c.source}</code> · providers{" "}
              {c.providers.join(", ")}
            </p>
            <p className="mt-1 text-xs">Flagged by: {c.candidate.join("; ")}</p>
          </li>
        );
      })}
    </ul>
  );
}

function WeekNav({ week, children }: { week: string; children?: ReactNode }) {
  const prev = shiftIsoWeek(week, -1);
  const next = shiftIsoWeek(week, 1);
  const nextStart = next ? isoWeekStart(next) : null;
  const [now] = useState(() => Date.now());
  // Only offer weeks that have started; the server answers for any week, but a future one is empty.
  const nextStarted = nextStart !== null && nextStart.getTime() <= now;
  return (
    <nav aria-label="Weeks" className="em-no-print mb-6 flex flex-wrap items-center gap-3">
      {prev ? (
        <Link to="/weekly" search={{ week: prev }} className={secondaryButtonClass}>
          <span aria-hidden="true">← </span>Previous week ({prev})
        </Link>
      ) : null}
      {next && nextStarted ? (
        <Link to="/weekly" search={{ week: next }} className={secondaryButtonClass}>
          Next week ({next})<span aria-hidden="true"> →</span>
        </Link>
      ) : null}
      <Link to="/weekly" search={{}} className={secondaryButtonClass}>
        Last complete week
      </Link>
      {children}
    </nav>
  );
}

function WeeklyBody({ r }: { r: WeeklyReport }) {
  return (
    <>
      <p className="mb-4 text-lg">
        <strong>{r.week}</strong>: <Time iso={r.from} /> to <Time iso={r.to} /> (end exclusive)
      </p>
      <WeekNav week={r.week}>
        <a
          href={weeklyReportUrl(r.week)}
          target="_blank"
          rel="noopener noreferrer"
          className="inline-flex items-center gap-1 font-semibold"
        >
          Open the printable Weekly Drift Report <ExternalIcon />
          <span className="sr-only">(opens in a new tab)</span>
        </a>
        <a href={weeklyPdfUrl(r.week)} download className="font-semibold">
          Download PDF <span className="sr-only">of the Weekly Drift Report for {r.week}</span>
        </a>
      </WeekNav>
      <Tiles r={r} />
      <Section title="Test streams" id="weekly-streams-heading">
        <StreamsTable streams={r.streams} />
      </Section>
      <Section title="Provider changes flagged as drift candidates" id="weekly-changes-heading">
        <p className="mb-3 max-w-3xl text-sm text-muted">Context only; they change no status.</p>
        <ProviderChanges r={r} />
      </Section>
      <Section title="How statuses are assigned" id="weekly-rules-heading">
        <p className="mb-2 text-sm">Fixed rules, as served by the API; the first rule that matches wins:</p>
        <ol className="mb-4 list-decimal space-y-1 pl-6 text-sm">
          {r.statusRules.map((rule) => (
            <li key={rule}>{rule}</li>
          ))}
        </ol>
        <blockquote className="border-l-4 border-border-strong pl-3 text-sm">
          <p className="mb-1 text-xs font-semibold text-muted">Note in the report</p>
          {r.note}
        </blockquote>
      </Section>
      <p className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted">
        <Badge tone="pass">Ledger verified</Badge>
        <span>{r.ledger.entries} entries</span>
        <span className="min-w-0">
          head <Hash value={r.ledger.headHash} empty="(empty ledger)" what="ledger head hash" />
        </span>
      </p>
    </>
  );
}

export function WeeklyPage() {
  const search = route.useSearch();
  const report = useQuery(weeklyQuery(search.week ? { week: search.week } : {}));
  return (
    <>
      <PageHeader
        title="Weekly Drift Report"
        summary="One week of test results per stream, as a report you can download."
      >
        One ISO week (UTC) of test results per stream, computed by the server from the verified ledger and, when
        configured, the verified provider change log. Without a chosen week, the last complete week is shown.
      </PageHeader>
      <QueryView query={report} label="the weekly report">
        {(r) => <WeeklyBody r={r} />}
      </QueryView>
    </>
  );
}
