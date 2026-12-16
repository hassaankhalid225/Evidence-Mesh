import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ApiError, type HeadList, type StreamSummary } from "../api/client";
import { headsQuery, streamsQuery } from "../api/queries";
import { Badge, VerdictBadge } from "../components/Badge";
import { Hash } from "../components/Hash";
import { GapIcon } from "../components/icons";
import { LedgerPanel } from "../components/LedgerPanel";
import { Empty, PageHeader, Section, TableRegion, td, tdNum, th, thNum } from "../components/Page";
import { ProblemAlert } from "../components/Problem";
import { QueryView } from "../components/QueryView";
import { Time } from "../components/Time";
import { splitStream } from "../lib/format";
import { buildMatrix, cellKey, matrixRules, type CellStatus, type MatrixCell } from "../lib/matrix";

function StreamName({ stream }: { stream: string }) {
  const p = splitStream(stream);
  if (!p) return <code className="font-mono text-[0.8125rem] break-all">{stream}</code>;
  return (
    <div className="min-w-48">
      <div className="font-semibold">
        {p.provider} <span className="text-muted">/</span> {p.evidenceType}
      </div>
      <div className="text-xs text-muted">
        fixture <code className="font-mono">{p.fixture}</code>, recipe <code className="font-mono">{p.recipe}</code>
      </div>
    </div>
  );
}

function Totals({ streams }: { streams: StreamSummary[] }) {
  const runs = streams.reduce((n, s) => n + s.runs, 0);
  const lastFailed = streams.filter((s) => s.lastRun?.verdict === "FAIL").length;
  const open = streams.reduce((n, s) => n + s.openIssues, 0);
  const gaps = streams.reduce((n, s) => n + s.gapSlots, 0);
  const tiles: { label: string; value: number }[] = [
    { label: "Test streams", value: streams.length },
    { label: "Runs recorded", value: runs },
    { label: "Streams whose last run is FAIL", value: lastFailed },
    { label: "Open drift issues", value: open },
    { label: "Scheduled slots with no run", value: gaps },
  ];
  return (
    <dl className="mb-6 grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-5">
      {tiles.map((t) => (
        <div key={t.label} className="rounded-md border border-border bg-surface p-3">
          <dt className="text-xs font-medium text-muted">{t.label}</dt>
          <dd className="text-2xl font-bold tabular-nums">{t.value}</dd>
        </div>
      ))}
    </dl>
  );
}

function StreamsTable({ streams }: { streams: StreamSummary[] }) {
  if (streams.length === 0) {
    return <Empty>The ledger records no test streams yet.</Empty>;
  }
  return (
    <TableRegion label="Test streams">
      <table className="w-full border-collapse">
        <caption className="sr-only">
          Test results per stream: verdict counts, first and last run, open drift issues and gap slots
        </caption>
        <thead>
          <tr>
            <th scope="col" className={th}>
              Stream
            </th>
            <th scope="col" className={thNum}>
              Runs
            </th>
            <th scope="col" className={thNum}>
              PASS
            </th>
            <th scope="col" className={thNum}>
              WARN
            </th>
            <th scope="col" className={thNum}>
              FAIL
            </th>
            <th scope="col" className={thNum}>
              INCONCLUSIVE
            </th>
            <th scope="col" className={th}>
              Last run
            </th>
            <th scope="col" className={th}>
              Last PASS
            </th>
            <th scope="col" className={th}>
              First run
            </th>
            <th scope="col" className={th}>
              Open drift issues
            </th>
            <th scope="col" className={th}>
              Gap slots
            </th>
          </tr>
        </thead>
        <tbody>
          {streams.map((s) => (
            <tr key={s.stream}>
              <th scope="row" className={`${td} text-left font-normal`}>
                <StreamName stream={s.stream} />
                <Link to="/runs" search={{ stream: s.stream }} className="text-xs">
                  All runs of this stream
                </Link>
              </th>
              <td className={tdNum}>{s.runs}</td>
              <td className={tdNum}>{s.pass}</td>
              <td className={tdNum}>{s.warn}</td>
              <td className={tdNum}>{s.fail}</td>
              <td className={tdNum}>{s.inconclusive}</td>
              <td className={td}>
                {s.lastRun ? (
                  <div className="space-y-1">
                    <VerdictBadge verdict={s.lastRun.verdict} />
                    <div className="text-xs">
                      <Time iso={s.lastRun.at} />
                    </div>
                    <Link to="/runs/$runId" params={{ runId: s.lastRun.runId }} className="text-xs">
                      Run details<span className="sr-only"> for {s.stream}</span>
                    </Link>
                  </div>
                ) : (
                  <span className="text-muted">no run recorded</span>
                )}
              </td>
              <td className={`${td} text-xs`}>
                {s.lastPass ? (
                  <div className="space-y-1">
                    <Time iso={s.lastPass.at} />
                    {s.lastPass.runId !== s.lastRun?.runId ? (
                      <div>
                        <Link to="/runs/$runId" params={{ runId: s.lastPass.runId }}>
                          PASS run<span className="sr-only"> for {s.stream}</span>
                        </Link>
                      </div>
                    ) : null}
                  </div>
                ) : (
                  <span className="text-muted">never passed</span>
                )}
              </td>
              <td className={`${td} text-xs`}>
                <Time iso={s.firstRunAt} />
              </td>
              <td className={td}>
                {s.openIssues > 0 ? (
                  <Link to="/drift" search={{ stream: s.stream }} className="no-underline">
                    <Badge tone="warn">{s.openIssues} open</Badge>
                  </Link>
                ) : (
                  <span className="tabular-nums">0</span>
                )}
              </td>
              <td className={td}>
                {s.gapSlots > 0 ? (
                  <Link to="/gaps" search={{ stream: s.stream }} className="no-underline">
                    <Badge tone="warn" icon={<GapIcon />}>
                      {s.gapSlots} {s.gapSlots === 1 ? "slot" : "slots"}
                    </Badge>
                  </Link>
                ) : (
                  <span className="tabular-nums">0</span>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableRegion>
  );
}

function CellStatusBadge({ status }: { status: CellStatus }) {
  if (status === "NOT_TESTED") return <Badge tone="neutral">Not tested</Badge>;
  return <VerdictBadge verdict={status} />;
}

const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

function MatrixCellBody({ cell }: { cell: MatrixCell }) {
  const where = `${cell.provider} / ${cell.evidenceType}`;
  const n = cell.streams.length;
  return (
    <div className="min-w-44 space-y-1">
      <CellStatusBadge status={cell.status} />
      {n > 1 || cell.untested > 0 ? (
        <div className="text-xs text-muted">
          {plural(n, "test stream", "test streams")}
          {cell.untested > 0 && cell.status !== "NOT_TESTED" ? <>, {cell.untested} not tested</> : null}
        </div>
      ) : null}
      <div className="text-xs">
        <span className="font-medium">Last run: </span>
        {cell.lastRun ? (
          <>
            <Time iso={cell.lastRun.at} />{" "}
            <Link to="/runs/$runId" params={{ runId: cell.lastRun.runId }}>
              Run details<span className="sr-only"> for {where}</span>
            </Link>
          </>
        ) : (
          <span className="text-muted">no run recorded</span>
        )}
      </div>
      <div className="text-xs">
        <span className="font-medium">Last PASS: </span>
        {cell.lastPass ? (
          <>
            <Time iso={cell.lastPass.at} />{" "}
            <Link to="/runs/$runId" params={{ runId: cell.lastPass.runId }}>
              PASS run<span className="sr-only"> for {where}</span>
            </Link>
          </>
        ) : cell.neverPassed > 0 ? (
          <span>
            {n > 1 ? plural(cell.neverPassed, "stream never passed", "streams never passed") : "never passed"}
          </span>
        ) : (
          <span className="text-muted">none</span>
        )}
      </div>
      <div className="flex flex-wrap gap-1">
        {cell.openIssues > 0 ? (
          <Link to="/drift" search={cell.issueStream ? { stream: cell.issueStream } : {}} className="no-underline">
            <Badge tone="warn">{plural(cell.openIssues, "open drift issue", "open drift issues")}</Badge>
            <span className="sr-only"> for {where}</span>
          </Link>
        ) : (
          <span className="text-xs text-muted">no open drift issues</span>
        )}
        {cell.gapSlots > 0 ? (
          <Link to="/gaps" search={cell.gapStream ? { stream: cell.gapStream } : {}} className="no-underline">
            <Badge tone="warn" icon={<GapIcon />}>
              {plural(cell.gapSlots, "gap slot", "gap slots")}
            </Badge>
            <span className="sr-only"> for {where}</span>
          </Link>
        ) : null}
      </div>
    </div>
  );
}

function MatrixTable({ streams }: { streams: StreamSummary[] }) {
  const m = buildMatrix(streams);
  if (m.providers.length === 0) {
    return <Empty>The ledger records no test streams named provider/evidence type/fixture/recipe yet.</Empty>;
  }
  return (
    <>
      <TableRegion label="Provider by evidence type">
        <table className="w-full border-collapse">
          <caption className="sr-only">
            Latest test result per provider (rows) and evidence type (columns): status, last run, last PASS, open drift
            issues and gap slots
          </caption>
          <thead>
            <tr>
              <th scope="col" className={th}>
                Provider
              </th>
              {m.evidenceTypes.map((t) => (
                <th key={t} scope="col" className={th}>
                  {t}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {m.providers.map((p) => (
              <tr key={p}>
                <th scope="row" className={`${td} text-left font-semibold`}>
                  {p}
                </th>
                {m.evidenceTypes.map((t) => {
                  const cell = m.cells.get(cellKey(p, t));
                  return (
                    <td key={t} className={td}>
                      {cell ? (
                        <MatrixCellBody cell={cell} />
                      ) : (
                        <span className="text-xs text-muted">
                          not tested
                          <span className="sr-only">
                            {" "}
                            (no test stream for {p} / {t})
                          </span>
                        </span>
                      )}
                    </td>
                  );
                })}
              </tr>
            ))}
          </tbody>
        </table>
      </TableRegion>
      <ul className="mt-2 list-disc space-y-0.5 pl-5 text-xs text-muted">
        {matrixRules.map((r) => (
          <li key={r}>{r}</li>
        ))}
        {m.other.length > 0 ? (
          <li>
            {plural(m.other.length, "test stream is", "test streams are")} not named
            provider/evidenceType/fixture/recipe and {m.other.length === 1 ? "appears" : "appear"} only in the table
            below.
          </li>
        ) : null}
      </ul>
    </>
  );
}

function HeadsBody({ data }: { data: HeadList }) {
  if (!data.published) {
    return (
      <p className="text-sm">
        This store has no published ledger heads (<code className="font-mono">heads.jsonl</code>), so the ledger cannot
        be compared with an earlier published state. Publish heads daily with{" "}
        <code className="font-mono">emctl heads</code>.
      </p>
    );
  }
  const missing = data.heads.filter((h) => !h.inLedger);
  return (
    <div className="space-y-3">
      <p className="flex flex-wrap items-center gap-2 text-sm">
        <span>
          Published heads: <strong className="tabular-nums">{data.heads.length}</strong>.
        </span>
        <span>Consistent with the served ledger:</span>
        {data.consistent ? <Badge tone="pass">yes</Badge> : <Badge tone="fail">no</Badge>}
      </p>
      {!data.consistent ? (
        <div role="alert" className="rounded-md border-2 border-l-8 border-fail-border bg-fail-bg p-4 text-fail-fg">
          <h3 className="text-lg font-bold">The served ledger does not contain every published head.</h3>
          <p className="mt-1 text-sm">
            {missing.length} published {missing.length === 1 ? "head is" : "heads are"} not part of this ledger. This
            means the ledger was rebuilt or rewritten after the head was published. Results computed from it should not
            be relied on until the operator explains the difference.
          </p>
          <ul className="mt-2 list-disc space-y-1 pl-5 text-sm">
            {missing.map((h) => (
              <li key={h.line}>
                heads.jsonl line {h.line}: {h.entries} entries, time-stamped <Time iso={h.timestampedAt} />
                {h.detail ? <>: {h.detail}</> : null}
              </li>
            ))}
          </ul>
        </div>
      ) : null}
      {data.heads.length > 0 ? (
        <TableRegion label="Published ledger heads">
          <table className="w-full border-collapse">
            <thead>
              <tr>
                <th scope="col" className={thNum}>
                  Line
                </th>
                <th scope="col" className={thNum}>
                  Entries
                </th>
                <th scope="col" className={th}>
                  Time-stamped (RFC 3161)
                </th>
                <th scope="col" className={th}>
                  Key ID
                </th>
                <th scope="col" className={th}>
                  In served ledger
                </th>
                <th scope="col" className={th}>
                  Head hash
                </th>
              </tr>
            </thead>
            <tbody>
              {data.heads.map((h) => (
                <tr key={h.line}>
                  <td className={tdNum}>{h.line}</td>
                  <td className={tdNum}>{h.entries}</td>
                  <td className={td}>
                    <Time iso={h.timestampedAt} />
                  </td>
                  <td className={td}>
                    <Hash value={h.keyId} />
                  </td>
                  <td className={td}>{h.inLedger ? <Badge tone="pass">yes</Badge> : <Badge tone="fail">no</Badge>}</td>
                  <td className={td}>
                    <Hash value={h.headHash} />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableRegion>
      ) : null}
      {data.trust ? (
        <p className="text-xs text-muted">
          Trust used to verify the heads: publisher key from {data.trust.publisherKey}, TSA root from{" "}
          {data.trust.tsaRoot}, key history from {data.trust.keyHistory}.
        </p>
      ) : null}
    </div>
  );
}

export function OverviewPage() {
  const streams = useQuery(streamsQuery());
  const heads = useQuery(headsQuery());
  // When the ledger does not verify, the heads check fails for the same reason; one alert is enough.
  const ledgerBroken = streams.error instanceof ApiError && streams.error.problemName === "ledger-unverified";
  return (
    <>
      <PageHeader title="Overview">
        Test results per test stream, computed from the drift ledger after it verified completely on this request.
      </PageHeader>
      <QueryView query={streams} label="stream summaries">
        {(data) => (
          <>
            <Totals streams={data.streams} />
            <Section title="Provider × evidence type" id="matrix-heading">
              <MatrixTable streams={data.streams} />
            </Section>
            <Section title="Test streams" id="streams-heading">
              <StreamsTable streams={data.streams} />
            </Section>
            <div className="mb-8">
              <LedgerPanel ledger={data.ledger} />
            </div>
          </>
        )}
      </QueryView>
      {ledgerBroken ? null : (
        <Section title="Published ledger heads" id="heads-heading">
          <QueryView
            query={heads}
            label="published heads"
            renderError={(e) => <ProblemAlert error={e} title="Published ledger heads could not be checked." />}
          >
            {(data) => <HeadsBody data={data} />}
          </QueryView>
        </Section>
      )}
    </>
  );
}
