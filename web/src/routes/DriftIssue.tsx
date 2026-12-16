import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import type {
  AffectedItem,
  ConfigSide,
  DriftEvent,
  DriftIssueDetail,
  IssueFinding,
  IssueRun,
  ItemSnapshot,
} from "../api/client";
import { changeEventUrl } from "../api/client";
import { driftIssueQuery } from "../api/queries";
import { Badge, DriftStatusBadge, VerdictBadge } from "../components/Badge";
import { Hash } from "../components/Hash";
import { LedgerPanel } from "../components/LedgerPanel";
import { Empty, PageHeader, Section, TableRegion, td, tdNum, th, thNum } from "../components/Page";
import { QueryView } from "../components/QueryView";
import { Time } from "../components/Time";
import { diffLines, jsonLines, sideBySide, type DiffCell } from "../lib/diff";
import { ExternalIcon } from "../components/icons";
import { formatAge, plural, safeHttpUrl } from "../lib/format";

const route = getRouteApi("/drift/issue");

function RunLink({ id }: { id: string }) {
  if (!/^run_[0-9a-f]{32}$/.test(id)) return <code className="font-mono text-xs break-all">{id || "none"}</code>;
  return (
    <Link to="/runs/$runId" params={{ runId: id }} className="font-mono text-xs break-all">
      {id}
    </Link>
  );
}

function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <>
      <dt className="font-semibold">{label}</dt>
      <dd className="min-w-0">{children}</dd>
    </>
  );
}

function Fields({ children }: { children: ReactNode }) {
  return <dl className="grid gap-x-6 gap-y-2 text-sm sm:grid-cols-[max-content_1fr]">{children}</dl>;
}

// ---- Header -----------------------------------------------------------------------------------

/** now is when the response arrived (the query's dataUpdatedAt), so rendering stays pure. */
function Since({ d, now }: { d: DriftIssueDetail; now: number }) {
  if (d.issue.status === "resolved") {
    return (
      <Field label="Resolved">
        <Time iso={d.resolvedAt} /> <span className="text-muted">(no longer seen; tracked in the ledger)</span>
      </Field>
    );
  }
  const age = formatAge(d.openSince, now);
  return (
    <Field label="Open since">
      <Time iso={d.openSince} />
      {age ? <span> ({age} ago)</span> : null}
    </Field>
  );
}

function Header({ d, now }: { d: DriftIssueDetail; now: number }) {
  const i = d.issue;
  return (
    <div className="mb-8 space-y-4">
      <Fields>
        <Field label="Status">
          <DriftStatusBadge status={i.status} />
        </Field>
        <Field label="Rule">
          <span className="font-mono">{i.rule}</span>
          {d.rule ? <span> {d.rule.name}</span> : null}
        </Field>
        {d.rule ? (
          <>
            <Field label="Severity and class">
              {d.rule.severity}, {d.rule.class}
            </Field>
            <Field label="Error category">{d.rule.category}</Field>
          </>
        ) : null}
        <Since d={d} now={now} />
        <Field label="First seen">
          <Time iso={d.firstSeenAt} /> in run <RunLink id={i.firstSeen} />
        </Field>
        <Field label="Last seen">
          <RunLink id={i.lastSeen} />
        </Field>
        {i.confirmedIn ? (
          <Field label="Confirmed in">
            <RunLink id={i.confirmedIn} />
          </Field>
        ) : null}
        <Field label="Stream">
          <code className="font-mono text-xs break-all">{i.stream}</code>
        </Field>
        <Field label="Signature">
          <code className="font-mono text-xs break-all">{i.signature}</code>
        </Field>
      </Fields>
      <LedgerPanel ledger={d.ledger} compact />
    </div>
  );
}

// ---- What changed -----------------------------------------------------------------------------

const packText: Record<IssueRun["pack"]["state"], string> = {
  verified: "pack verified",
  missing: "pack missing",
  mismatch: "pack does not match the ledger",
  unverified: "pack does not verify",
  unreadable: "pack could not be read",
};

function PackState({ run }: { run: IssueRun }) {
  return <Badge tone={run.pack.state === "verified" ? "pass" : "fail"}>{packText[run.pack.state]}</Badge>;
}

function RunsTable({ d }: { d: DriftIssueDetail }) {
  const rows: [string, IssueRun | null][] = [
    ["Baseline: last PASS run before the issue first appeared", d.baseline],
    ["First run that saw the issue", d.firstSeenRun],
    ["Latest run that saw the issue", d.lastSeenRun],
  ];
  return (
    <TableRegion label="Runs compared">
      <table className="w-full border-collapse">
        <caption className="sr-only">Runs this page compares, with the state of each run&apos;s pack</caption>
        <thead>
          <tr>
            <th scope="col" className={th}>
              Role
            </th>
            <th scope="col" className={th}>
              Run
            </th>
            <th scope="col" className={th}>
              Time
            </th>
            <th scope="col" className={th}>
              Verdict
            </th>
            <th scope="col" className={th}>
              Pack
            </th>
          </tr>
        </thead>
        <tbody>
          {rows.map(([role, run]) => (
            <tr key={role}>
              <th scope="row" className={`${td} text-left font-normal`}>
                {role}
              </th>
              {run ? (
                <>
                  <td className={td}>
                    <RunLink id={run.runId} />
                  </td>
                  <td className={td}>
                    <Time iso={run.at} />
                  </td>
                  <td className={td}>
                    <VerdictBadge verdict={run.verdict} />
                  </td>
                  <td className={`${td} text-xs`}>
                    <PackState run={run} />
                    {run.pack.state !== "verified" ? <p className="mt-1 break-words">{run.pack.detail}</p> : null}
                  </td>
                </>
              ) : (
                <td className={td} colSpan={4}>
                  none: the stream has no PASS run before the issue first appeared
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </TableRegion>
  );
}

// evidenceLinks names what a finding links in its pack (PRD FR-ENG-06): its error category, the
// request rows of collection.json and the raw capture, e.g. "inaccuracy:alteration; requests 3, 4;
// capture 1a2b3c4d5e6f…".
function evidenceLinks(f: IssueFinding): string {
  const parts = [f.category];
  if (f.requests.length > 0) {
    const shown = f.requests.slice(0, 6).join(", ");
    const more = f.requests.length > 6 ? ` … (${f.requests.length} in all)` : "";
    parts.push(`${f.requests.length === 1 ? "request" : "requests"} ${shown}${more}`);
  }
  if (f.rawRef !== "") parts.push(`capture ${f.rawRef.slice(0, 12)}…`);
  return parts.join("; ");
}

function FindingsTable({ runs }: { runs: IssueRun[] }) {
  const rows: [IssueRun, IssueFinding, number][] = [];
  for (const r of runs) r.findings.forEach((f, k) => rows.push([r, f, k]));
  if (rows.length === 0) {
    return <Empty>No findings can be shown: no pack of a run that saw the issue verified on this request.</Empty>;
  }
  return (
    <TableRegion label="Findings">
      <table className="w-full border-collapse">
        <caption className="sr-only">Findings with this signature, from the verified packs</caption>
        <thead>
          <tr>
            <th scope="col" className={th}>
              Run
            </th>
            <th scope="col" className={th}>
              Item
            </th>
            <th scope="col" className={th}>
              Field
            </th>
            <th scope="col" className={th}>
              Expected
            </th>
            <th scope="col" className={th}>
              Observed
            </th>
            <th scope="col" className={th}>
              Explanation
            </th>
            <th scope="col" className={th}>
              Evidence
            </th>
          </tr>
        </thead>
        <tbody>
          {rows.map(([r, f, k]) => (
            <tr key={`${r.runId}-${k}`}>
              <td className={td}>
                <RunLink id={r.runId} />
              </td>
              <td className={`${td} font-mono text-xs break-all`}>
                {f.key || f.providerId || f.container}
                {f.childKey ? ` / ${f.childKey}` : ""}
              </td>
              <td className={`${td} font-mono text-xs`}>{f.field}</td>
              <td className={`${td} font-mono text-xs break-all`}>{f.expected}</td>
              <td className={`${td} font-mono text-xs break-all`}>{f.observed}</td>
              <td className={`${td} text-xs`}>{f.explanation}</td>
              <td className={`${td} font-mono text-xs break-all`}>{evidenceLinks(f)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableRegion>
  );
}

function ItemsTable({ items, omitted }: { items: AffectedItem[]; omitted: number }) {
  if (items.length === 0) {
    return <Empty>This issue names no single item (the finding is about a whole container or the collection).</Empty>;
  }
  return (
    <>
      <TableRegion label="Affected items">
        <table className="w-full border-collapse">
          <caption className="sr-only">Items the issue names</caption>
          <thead>
            <tr>
              <th scope="col" className={th}>
                Fixture key
              </th>
              <th scope="col" className={th}>
                Kind
              </th>
              <th scope="col" className={th}>
                Container
              </th>
              <th scope="col" className={th}>
                Marker
              </th>
            </tr>
          </thead>
          <tbody>
            {items.map((it, k) => (
              <tr key={`${it.key}-${k}`}>
                <td className={`${td} font-mono text-xs break-all`}>
                  {it.key || <span className="font-sans text-muted">none (matches no fixture item)</span>}
                </td>
                <td className={`${td} font-mono text-xs`}>
                  {it.kind || <span className="font-sans text-muted">unknown</span>}
                </td>
                <td className={`${td} font-mono text-xs`}>{it.container}</td>
                <td className={`${td} font-mono text-xs break-all`}>{it.marker}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableRegion>
      {omitted > 0 ? (
        <p className="mt-2 text-sm">{plural(omitted, "more item")} not listed (the server lists at most 25).</p>
      ) : null}
    </>
  );
}

function WhatChanged({ d }: { d: DriftIssueDetail }) {
  return (
    <Section title="What changed" id="changed-heading">
      <div className="space-y-4">
        {d.rule ? (
          <div className="max-w-3xl rounded-md border border-border bg-surface p-4 text-sm">
            <p className="font-semibold">
              Rule <span className="font-mono">{d.rule.id}</span>, {d.rule.name}
            </p>
            <p>Fires when: {d.rule.firesWhen}</p>
            <p className="mt-1 text-xs text-muted">From this server&apos;s rule catalogue {d.rule.ruleSet}.</p>
          </div>
        ) : (
          <p className="text-sm">
            This server&apos;s rule catalogue has no rule <span className="font-mono">{d.issue.rule}</span>, so no
            description is shown.
          </p>
        )}
        <RunsTable d={d} />
        <h3 className="text-base font-semibold">Findings</h3>
        <FindingsTable
          runs={d.firstSeenRun.runId === d.lastSeenRun.runId ? [d.firstSeenRun] : [d.firstSeenRun, d.lastSeenRun]}
        />
        <h3 className="text-base font-semibold">Affected items</h3>
        <ItemsTable items={d.items} omitted={d.itemsOmitted} />
      </div>
    </Section>
  );
}

// ---- Before / after ---------------------------------------------------------------------------

const marker: Record<DiffCell["kind"], string> = { same: " ", del: "-", add: "+" };
const srMarker: Record<DiffCell["kind"], string> = { same: "", del: "removed:", add: "added:" };
const cellTone: Record<DiffCell["kind"], string> = {
  same: "",
  del: "bg-fail-bg text-fail-fg",
  add: "bg-pass-bg text-pass-fg",
};

function DiffSide({ cell }: { cell: DiffCell | null }) {
  if (!cell) {
    return (
      <>
        <td className="border-b border-border px-2 align-top" />
        <td className="border-b border-border px-2 align-top" />
      </>
    );
  }
  return (
    <>
      <td className="border-b border-border px-2 text-right align-top text-xs text-muted tabular-nums select-none">
        {cell.line}
      </td>
      <td
        className={`border-b border-border px-2 align-top font-mono text-xs whitespace-pre-wrap break-all ${cellTone[cell.kind]}`}
      >
        <span aria-hidden="true" className="select-none">
          {marker[cell.kind]}{" "}
        </span>
        {srMarker[cell.kind] ? <span className="sr-only">{srMarker[cell.kind]}</span> : null}
        {cell.text}
      </td>
    </>
  );
}

function snapshotLabel(s: ItemSnapshot | null, side: "before" | "after"): string {
  if (!s) return side === "before" ? "no baseline record" : "no record";
  return s.runId;
}

function RequestFacts({ s, label }: { s: ItemSnapshot; label: string }) {
  const r = s.request;
  if (!r) return null;
  const headers = Object.keys(r.headers).sort();
  return (
    <div className="min-w-0 text-xs">
      <p className="font-semibold">{label}</p>
      <dl className="grid grid-cols-[max-content_1fr] gap-x-3 gap-y-0.5">
        <dt className="text-muted">request</dt>
        <dd className="font-mono break-all">
          {r.method} {r.endpoint}
        </dd>
        <dt className="text-muted">status</dt>
        <dd className="tabular-nums">{r.status}</dd>
        <dt className="text-muted">page</dt>
        <dd className="tabular-nums">{r.page}</dd>
        <dt className="text-muted">started</dt>
        <dd>
          <Time iso={r.startedAt} />
        </dd>
        {headers.map((h) => (
          <div key={h} className="contents">
            <dt className="font-mono text-muted">{h}</dt>
            <dd className="font-mono break-all">{r.headers[h]}</dd>
          </div>
        ))}
      </dl>
    </div>
  );
}

function ItemDiff({ it, d, index }: { it: AffectedItem; d: DriftIssueDetail; index: number }) {
  const name = it.key || it.after?.record?.providerId || `item ${index + 1}`;
  const notes: string[] = [];
  if (!it.before) {
    if (!d.baseline) notes.push("There is no baseline: the stream has no PASS run before the issue first appeared.");
    else if (d.baseline.pack.state !== "verified")
      notes.push("The baseline run's pack cannot be used (see Runs compared).");
    else if (!it.key) notes.push("This collected item matches no fixture item, so it has no earlier record.");
    else notes.push("The baseline run's ground truth has no item with this key.");
  } else if (!it.before.record) {
    notes.push("The baseline collection returned no item matching it.");
  }
  if (!it.after) {
    notes.push("The pack of the first run that saw the issue cannot be used (see Runs compared).");
  } else if (!it.after.record) {
    notes.push("The collection of the first run that saw the issue returned no item matching it.");
  }
  for (const [s, when] of [
    [it.before, "baseline"],
    [it.after, "first run that saw the issue"],
  ] as const) {
    if (s && s.matches > 1)
      notes.push(`The ${when} collection returned ${s.matches} items matching it; the first is shown.`);
  }
  const before = it.before?.record ?? null;
  const after = it.after?.record ?? null;
  const headingId = `diff-${index}`;
  if (!before && !after) {
    return (
      <div className="space-y-2">
        <h3 id={headingId} className="text-base font-semibold">
          Item <span className="font-mono">{name}</span>
        </h3>
        <Empty>No record to compare. {notes.join(" ")}</Empty>
      </div>
    );
  }
  const rows = sideBySide(diffLines(jsonLines(before), jsonLines(after)));
  const removed = rows.filter((r) => r.left?.kind === "del").length;
  const added = rows.filter((r) => r.right?.kind === "add").length;
  return (
    <div className="space-y-2">
      <h3 id={headingId} className="text-base font-semibold">
        Item <span className="font-mono">{name}</span>
      </h3>
      {notes.length > 0 ? (
        <ul className="list-disc pl-5 text-sm">
          {notes.map((n) => (
            <li key={n}>{n}</li>
          ))}
        </ul>
      ) : null}
      <p className="text-sm">
        {removed === 0 && added === 0
          ? "The two records are identical."
          : `${plural(removed, "line")} removed, ${plural(added, "line")} added (marked - and +).`}
      </p>
      <TableRegion label={`Before and after of item ${name}`}>
        <table className="w-full border-collapse">
          <caption className="sr-only">
            Canonical record of item {name}: before (run {snapshotLabel(it.before, "before")}) and after (run{" "}
            {snapshotLabel(it.after, "after")}), line by line
          </caption>
          <thead>
            <tr>
              <th scope="col" className={thNum}>
                Line
              </th>
              <th scope="col" className={th}>
                Before: <span className="font-mono normal-case">{snapshotLabel(it.before, "before")}</span>
              </th>
              <th scope="col" className={thNum}>
                Line
              </th>
              <th scope="col" className={th}>
                After: <span className="font-mono normal-case">{snapshotLabel(it.after, "after")}</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {rows.map((r, k) => (
              <tr key={k}>
                <DiffSide cell={r.left} />
                <DiffSide cell={r.right} />
              </tr>
            ))}
          </tbody>
        </table>
      </TableRegion>
      <div className="grid gap-4 sm:grid-cols-2">
        {it.before ? <RequestFacts s={it.before} label="Before: recorded request" /> : <div />}
        {it.after ? <RequestFacts s={it.after} label="After: recorded request" /> : null}
      </div>
    </div>
  );
}

function BeforeAfter({ d }: { d: DriftIssueDetail }) {
  return (
    <Section title="Before / after" id="diff-heading">
      <div className="space-y-6">
        <p className="max-w-3xl text-sm text-muted">
          Each affected item&apos;s canonical record as collected in the baseline run (before) and in the first run that
          saw the issue (after), from the verified packs. Values assigned when the test data was seeded, such as
          timestamps, can differ between runs that seed their own data. Only the findings above are test results; a
          difference shown here is not one by itself.
        </p>
        {d.items.length === 0 ? (
          <Empty>No item records to compare for this issue.</Empty>
        ) : (
          d.items.map((it, k) => <ItemDiff key={`${it.key}-${k}`} it={it} d={d} index={k} />)
        )}
      </div>
    </Section>
  );
}

// ---- Our configuration ------------------------------------------------------------------------

function ConfigTable({ base, first, changed }: { base: ConfigSide; first: ConfigSide; changed: string[] }) {
  const names = [...new Set([...Object.keys(base.components), ...Object.keys(first.components)])].sort();
  return (
    <TableRegion label="Configuration fingerprint">
      <table className="w-full border-collapse">
        <caption className="sr-only">Configuration fingerprint components of the two runs</caption>
        <thead>
          <tr>
            <th scope="col" className={th}>
              Component
            </th>
            <th scope="col" className={th}>
              Changed
            </th>
            <th scope="col" className={th}>
              Baseline SHA-256
            </th>
            <th scope="col" className={th}>
              First run that saw the issue SHA-256
            </th>
          </tr>
        </thead>
        <tbody>
          {names.map((n) => (
            <tr key={n}>
              <th scope="row" className={`${td} text-left font-mono`}>
                {n}
              </th>
              <td className={td}>{changed.includes(n) ? <Badge tone="warn">changed</Badge> : <span>same</span>}</td>
              <td className={td}>
                <Hash value={base.components[n] ?? ""} />
              </td>
              <td className={td}>
                <Hash value={first.components[n] ?? ""} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableRegion>
  );
}

function OurConfiguration({ d }: { d: DriftIssueDetail }) {
  const c = d.configuration;
  let summary: ReactNode;
  if (!c.baseline) {
    summary = (
      <p className="text-sm">
        Not compared: there is no baseline run (no PASS run of this stream before the issue first appeared).
      </p>
    );
  } else if (!c.compared) {
    summary = (
      <p className="text-sm">
        Not compared: the ledger entry of a run has no configuration fingerprint (it was recorded before fingerprints
        were kept).
      </p>
    );
  } else if (c.changed.length === 0) {
    summary = (
      <p className="flex flex-wrap items-center gap-2 text-sm">
        <Badge tone="pass">No change on our side</Badge>
        <span>
          Every configuration component of EvidenceMesh has the same hash in the baseline run and in the first run that
          saw the issue, so our own configuration does not explain it.
        </span>
      </p>
    );
  } else {
    summary = (
      <p className="flex flex-wrap items-center gap-2 text-sm">
        <Badge tone="warn">Our configuration changed</Badge>
        <span>
          {plural(c.changed.length, "component")} of EvidenceMesh&apos;s own configuration changed between the baseline
          run and the first run that saw the issue: <span className="font-mono">{c.changed.join(", ")}</span>. The drift
          may come from our side rather than the provider&apos;s.
        </span>
      </p>
    );
  }
  return (
    <Section title="Our configuration" id="config-heading">
      <div className="space-y-3">
        {summary}
        {c.baseline ? (
          <Fields>
            <Field label="Baseline fingerprint">
              <Hash value={c.baseline.sha256} empty="not recorded" /> <span className="text-muted">run</span>{" "}
              <RunLink id={c.baseline.runId} />
            </Field>
            <Field label="First run that saw the issue">
              <Hash value={c.firstSeen.sha256} empty="not recorded" /> <span className="text-muted">run</span>{" "}
              <RunLink id={c.firstSeen.runId} />
            </Field>
          </Fields>
        ) : null}
        {c.baseline && c.compared ? <ConfigTable base={c.baseline} first={c.firstSeen} changed={c.changed} /> : null}
      </div>
    </Section>
  );
}

// ---- Linked provider changes -----------------------------------------------------------------

type ChangeLink = DriftIssueDetail["changeLinks"]["links"][number];

const linkTypeText: Record<ChangeLink["type"], string> = {
  documented: "Documented: the change entry documents the observed drift",
  undocumented: "Undocumented: drift with no documented change",
  candidate: "Candidate: plausibly related, not established",
};

function LinkedChange({ l }: { l: ChangeLink }) {
  const href = safeHttpUrl(l.change?.link);
  return (
    <li className="rounded-md border border-border bg-surface p-4">
      <div className="mb-2 flex flex-wrap items-center gap-2">
        <Badge tone={l.type === "documented" ? "neutral" : "warn"}>{l.type}</Badge>
        <span className="text-xs text-muted">{linkTypeText[l.type]}</span>
      </div>
      <p className="text-sm font-semibold">
        {l.change === null ? (
          <>
            Change entry <code className="font-mono">{l.changeId}</code> (not in the change log)
          </>
        ) : href ? (
          <a href={href} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1">
            {l.change.title}
            <ExternalIcon />
            <span className="sr-only">(external site, opens in a new tab)</span>
          </a>
        ) : (
          l.change.title
        )}
      </p>
      <dl className="mt-2 grid gap-x-6 gap-y-1 text-xs sm:grid-cols-[max-content_1fr]">
        {l.change ? (
          <>
            <dt className="text-muted">Change entry</dt>
            <dd>
              {l.change.seq} · source <code className="font-mono">{l.change.source}</code>
            </dd>
          </>
        ) : null}
        <dt className="text-muted">Linked by</dt>
        <dd>
          {l.linker}, <Time iso={l.at} />
          {l.fromSuggestion ? " (confirming a machine suggestion)" : ""}
        </dd>
        <dt className="text-muted">Rationale</dt>
        <dd>{l.rationale}</dd>
      </dl>
    </li>
  );
}

function LinkedChanges({ d }: { d: DriftIssueDetail }) {
  const cl = d.changeLinks;
  return (
    <Section title="Linked provider changes" id="links-heading">
      {cl.state === "not-configured" ? (
        <Empty>This server has no change watcher, so no provider changes can be linked.</Empty>
      ) : cl.state === "unverified" ? (
        <Empty>Links are not shown: {cl.detail ?? "the change watcher's logs do not verify"}.</Empty>
      ) : cl.links.length === 0 ? (
        <Empty>No provider change has been linked to this issue (emctl watch link).</Empty>
      ) : (
        <ul className="grid gap-3" aria-label="Linked provider changes">
          {cl.links.map((l, k) => (
            <LinkedChange key={`${l.changeId}-${k}`} l={l} />
          ))}
        </ul>
      )}
      <p className="mt-3 max-w-3xl text-xs text-muted">
        A link is a statement by the named person, recorded in the change watcher&apos;s hash-chained link log. It
        decides nothing about the drift: the findings above are the test results.
      </p>
    </Section>
  );
}

// ---- Change Event export (FR-DRF-08, UJ-2 step 8) ----------------------------------------------

function ExportChangeEvent({ d }: { d: DriftIssueDetail }) {
  const q = { stream: d.issue.stream, signature: d.issue.signature };
  // The server builds a Change Event only from verified input; say so up front when this page
  // already shows that something it needs does not verify.
  const blocked =
    d.firstSeenRun.pack.state !== "verified" || d.lastSeenRun.pack.state !== "verified"
      ? "the run pack of a run that recorded a transition of this issue does not verify (see the runs above)"
      : d.changeLinks.state === "unverified"
        ? "the change watcher's logs do not verify"
        : null;
  return (
    <Section title="Export Change Event" id="export-heading">
      <p className="mb-3 max-w-3xl text-sm">
        The Change Event holds this issue&apos;s facts for your own change impact assessment: what changed, severity
        and error category, open since and age, the state history with ledger entries and runs, whether our
        configuration changed, linked provider changes and a recommended action. Every assessment and decision field in
        it, such as &ldquo;potential to influence results?&rdquo;, is empty: those are yours to fill in.
      </p>
      {blocked ? (
        <Empty>No Change Event can be exported: {blocked}. The server builds it only from verified input.</Empty>
      ) : (
        <div className="flex flex-wrap gap-x-6 gap-y-2">
          <a href={changeEventUrl({ ...q, format: "json" })} download className="font-semibold">
            Download Change Event (JSON)
          </a>
          <a href={changeEventUrl({ ...q, format: "html" })} download className="font-semibold">
            Download Change Event (HTML)
          </a>
        </div>
      )}
      <p className="mt-3 max-w-3xl text-xs text-muted">
        The JSON follows the change-event/v1 schema. The server verifies the ledger, the run pack of every run that
        recorded a transition of this issue and the change watcher&apos;s logs again for each download, and refuses the
        export if any of them does not verify. The same inputs always give the same file; it is unsigned, and{" "}
        <code className="font-mono">emctl changeevent</code> produces the same bytes from the run store.
      </p>
    </Section>
  );
}

// ---- State history ----------------------------------------------------------------------------

function History({ events }: { events: DriftEvent[] }) {
  return (
    <Section title="State history" id="history-heading">
      {events.length === 0 ? (
        <Empty>No status transitions are recorded for this issue.</Empty>
      ) : (
        <TableRegion label="State history">
          <table className="w-full border-collapse">
            <caption className="sr-only">Status transitions of this issue, in ledger order</caption>
            <thead>
              <tr>
                <th scope="col" className={thNum}>
                  Ledger entry
                </th>
                <th scope="col" className={th}>
                  Time
                </th>
                <th scope="col" className={th}>
                  Transition
                </th>
                <th scope="col" className={th}>
                  Run
                </th>
                <th scope="col" className={th}>
                  Our configuration changed
                </th>
              </tr>
            </thead>
            <tbody>
              {events.map((e, k) => (
                <tr key={`${e.seq}-${k}`}>
                  <td className={tdNum}>{e.seq}</td>
                  <td className={td}>
                    <Time iso={e.at} />
                  </td>
                  <td className={td}>
                    <span className="inline-flex items-center gap-1 whitespace-nowrap">
                      {e.from ? <DriftStatusBadge status={e.from} /> : <span className="text-xs text-muted">new</span>}
                      <span aria-hidden="true">→</span>
                      <span className="sr-only">to</span>
                      <DriftStatusBadge status={e.to} />
                    </span>
                  </td>
                  <td className={td}>
                    <RunLink id={e.runId} />
                  </td>
                  <td className={`${td} text-xs`}>
                    {e.configChanged.length === 0 ? (
                      "none"
                    ) : (
                      <span className="font-mono">{e.configChanged.join(", ")}</span>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableRegion>
      )}
      <p className="mt-3 max-w-3xl text-xs text-muted">
        &ldquo;Our configuration changed&rdquo; compares each run with the stream&apos;s previous conclusive run.
      </p>
    </Section>
  );
}

export function DriftIssuePage() {
  const search = route.useSearch();
  const stream = search.stream ?? "";
  const signature = search.signature ?? "";
  const ready = stream !== "" && signature !== "";
  const issue = useQuery({ ...driftIssueQuery({ stream, signature }), enabled: ready });
  return (
    <>
      <PageHeader title="Drift issue">
        What changed, since when, and whether anything on our side changed: one drift issue as replayed from the
        verified ledger, with findings and records from run packs verified on this request. These are test results, not
        statements about the provider.
      </PageHeader>
      <p className="mb-6 text-sm">
        <Link to="/drift" search={stream ? { stream } : {}} activeOptions={{ exact: true }}>
          Back to drift
        </Link>
      </p>
      {!ready ? (
        <Empty>
          No issue selected: this page needs a stream and a signature. Open an issue from the{" "}
          <Link to="/drift" search={{}}>
            Drift
          </Link>{" "}
          page.
        </Empty>
      ) : (
        <QueryView query={issue} label="the drift issue">
          {(d) => (
            <>
              <Header d={d} now={issue.dataUpdatedAt} />
              <WhatChanged d={d} />
              <BeforeAfter d={d} />
              <OurConfiguration d={d} />
              <LinkedChanges d={d} />
              <History events={d.events} />
              <ExportChangeEvent d={d} />
            </>
          )}
        </QueryView>
      )}
    </>
  );
}
