// Compare the configuration fingerprints of any two runs (PRD FR-EVD-04: "UI and pack show a
// component-level diff between any two runs"). Both sides come from GET /api/v1/runs/{runId}: each
// run's signed manifest as the server verified it on this request. The comparison only shows what
// differs; it decides nothing.
import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link, useNavigate } from "@tanstack/react-router";
import type { ReactNode } from "react";
import type { RunDetail } from "../api/client";
import { runQuery } from "../api/queries";
import { Badge, VerdictBadge } from "../components/Badge";
import { Hash } from "../components/Hash";
import { diffCounts, LineDiffTable } from "../components/LineDiff";
import {
  buttonClass,
  Empty,
  inputClass,
  PageHeader,
  secondaryButtonClass,
  Section,
  TableRegion,
  td,
  th,
} from "../components/Page";
import { ProblemAlert } from "../components/Problem";
import { QueryView } from "../components/QueryView";
import { field } from "../components/StreamFilter";
import { Time } from "../components/Time";
import {
  compareFingerprints,
  componentValueDiff,
  type ComponentComparison,
  type FingerprintComparison,
} from "../lib/fingerprint";
import { isRunId, plural } from "../lib/format";

const route = getRouteApi("/runs/compare");

/** Element ID of a component's section: component names are identifiers, but never trust that. */
const componentAnchor = (name: string) => `component-${name.replace(/[^A-Za-z0-9_-]/g, "_")}`;

// ---- Choosing the runs -----------------------------------------------------------------------

function RunIdInput({ side, value }: { side: "A" | "B"; value: string | undefined }) {
  const id = `compare-${side.toLowerCase()}`;
  const invalid = value !== undefined && !isRunId(value);
  return (
    <div className="flex min-w-0 flex-1 flex-col gap-1">
      <label htmlFor={id} className="text-xs font-semibold">
        Run {side}
      </label>
      <input
        id={id}
        name={side.toLowerCase()}
        type="text"
        defaultValue={value ?? ""}
        spellCheck={false}
        autoComplete="off"
        placeholder="run_…"
        aria-describedby={invalid ? `${id}-error ${id}-hint` : `${id}-hint`}
        aria-invalid={invalid || undefined}
        className={`${inputClass} min-w-[20rem] font-mono`}
      />
      <span id={`${id}-hint`} className="text-xs text-muted">
        A run ID: <code className="font-mono">run_</code> and 32 hexadecimal digits.
      </span>
      {invalid ? (
        <span id={`${id}-error`} className="text-xs font-semibold text-fail-fg">
          &ldquo;{value}&rdquo; is not a run ID.
        </span>
      ) : null}
    </div>
  );
}

function CompareForm({ a, b }: { a: string | undefined; b: string | undefined }) {
  const navigate = useNavigate();
  return (
    <form
      aria-label="Runs to compare"
      className="mb-6 flex flex-wrap items-end gap-3 rounded-md border border-border bg-surface p-3"
      onSubmit={(e) => {
        e.preventDefault();
        const na = field(e.currentTarget, "a").trim();
        const nb = field(e.currentTarget, "b").trim();
        void navigate({ to: "/runs/compare", search: { a: na || undefined, b: nb || undefined } });
      }}
      key={`${a ?? ""}|${b ?? ""}`}
    >
      <RunIdInput side="A" value={a} />
      <RunIdInput side="B" value={b} />
      <div className="flex flex-wrap gap-2 pb-5">
        <button type="submit" className={buttonClass}>
          Compare
        </button>
        {a && b ? (
          <Link to="/runs/compare" search={{ a: b, b: a }} className={secondaryButtonClass}>
            Swap A and B
          </Link>
        ) : null}
      </div>
    </form>
  );
}

// ---- The two runs ------------------------------------------------------------------------------

function RunsCompared({ da, db }: { da: RunDetail; db: RunDetail }) {
  const rows: [string, RunDetail][] = [
    ["Run A", da],
    ["Run B", db],
  ];
  return (
    <TableRegion label="Runs compared">
      <table className="w-full border-collapse">
        <caption className="sr-only">The two runs compared, as the ledger records them</caption>
        <thead>
          <tr>
            <th scope="col" className={th}>
              Side
            </th>
            <th scope="col" className={th}>
              Run
            </th>
            <th scope="col" className={th}>
              Stream
            </th>
            <th scope="col" className={th}>
              Time (manifest, RFC 3161)
            </th>
            <th scope="col" className={th}>
              Ledger verdict
            </th>
            <th scope="col" className={th}>
              Pack
            </th>
            <th scope="col" className={th}>
              Configuration fingerprint SHA-256
            </th>
          </tr>
        </thead>
        <tbody>
          {rows.map(([side, d]) => (
            <tr key={side}>
              <th scope="row" className={`${td} text-left whitespace-nowrap`}>
                {side}
              </th>
              <td className={td}>
                <Link
                  to="/runs/$runId"
                  params={{ runId: d.run.runId }}
                  className="font-mono text-[0.8125rem] break-all"
                >
                  {d.run.runId}
                </Link>
              </td>
              <td className={td}>
                <code className="font-mono text-[0.8125rem] break-all">{d.run.stream}</code>
              </td>
              <td className={td}>
                <Time iso={d.run.at} />
              </td>
              <td className={td}>
                <VerdictBadge verdict={d.run.verdict} />
              </td>
              <td className={td}>
                {d.verification.ok ? <Badge tone="pass">verifies</Badge> : <Badge tone="fail">does not verify</Badge>}
              </td>
              <td className={td}>
                <Hash
                  value={d.manifest?.configurationFingerprint ?? ""}
                  empty="not shown"
                  what="configuration fingerprint"
                />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableRegion>
  );
}

function Notes({ da, db }: { da: RunDetail; db: RunDetail }) {
  const notes: ReactNode[] = [];
  if (da.run.runId === db.run.runId) notes.push("Both sides are the same run.");
  else if (da.run.stream !== db.run.stream)
    notes.push(
      "The runs belong to different test streams, so their fixture and recipe components are expected to differ.",
    );
  for (const [side, d] of [
    ["A", da],
    ["B", db],
  ] as const) {
    if (!d.verification.ok) {
      const failed = d.verification.checks.filter((c) => !c.ok).length;
      notes.push(
        <>
          The pack of run {side} does not verify on this request ({plural(failed, "check")} of the offline verifier
          failed; see{" "}
          <Link to="/runs/$runId" params={{ runId: d.run.runId }}>
            its run page
          </Link>
          ). Its configuration below is what its signed manifest records.
        </>,
      );
    }
  }
  if (notes.length === 0) return null;
  return (
    <div role="note">
      <ul className="list-disc space-y-1 pl-5 text-sm">
        {notes.map((n, i) => (
          <li key={i}>{n}</li>
        ))}
      </ul>
    </div>
  );
}

// ---- Fingerprint comparison ------------------------------------------------------------------------

function StatusCell({ c }: { c: ComponentComparison }) {
  switch (c.status) {
    case "same":
      return <span>same</span>;
    case "changed":
      return <Badge tone="warn">changed</Badge>;
    case "only-a":
      return <Badge tone="warn">only in run A</Badge>;
    case "only-b":
      return <Badge tone="warn">only in run B</Badge>;
  }
}

function Summary({ cmp }: { cmp: FingerprintComparison }) {
  if (cmp.components.length === 0) {
    return <Empty>Neither run records configuration fingerprint components.</Empty>;
  }
  if (cmp.identical) {
    return (
      <p className="flex flex-wrap items-center gap-2 text-sm">
        <Badge tone="pass">Same configuration</Badge>
        <span>
          Every configuration fingerprint component has the same hash in both runs: EvidenceMesh&apos;s configuration
          did not change between them.
        </span>
      </p>
    );
  }
  return (
    <p className="flex flex-wrap items-center gap-2 text-sm">
      <Badge tone="warn">Configuration changed</Badge>
      <span>
        {plural(cmp.differing.length, "component")} of {cmp.components.length} differ:{" "}
        <span className="font-mono">{cmp.differing.join(", ")}</span>. If drift was detected between these runs, the
        change on our side may explain it rather than the provider.
      </span>
    </p>
  );
}

function ComponentsTable({ cmp }: { cmp: FingerprintComparison }) {
  if (cmp.components.length === 0) return null;
  return (
    <TableRegion label="Configuration fingerprint components">
      <table className="w-full border-collapse">
        <caption className="sr-only">
          Configuration fingerprint components of run A and run B, with their SHA-256 hashes
        </caption>
        <thead>
          <tr>
            <th scope="col" className={th}>
              Component
            </th>
            <th scope="col" className={th}>
              Result
            </th>
            <th scope="col" className={th}>
              Run A SHA-256
            </th>
            <th scope="col" className={th}>
              Run B SHA-256
            </th>
          </tr>
        </thead>
        <tbody>
          {cmp.components.map((c) => (
            <tr key={c.name}>
              <th scope="row" className={`${td} text-left font-mono`}>
                {c.status === "same" ? (
                  c.name
                ) : (
                  <a href={`#${componentAnchor(c.name)}`} className="font-mono">
                    {c.name}
                  </a>
                )}
              </th>
              <td className={td}>
                <StatusCell c={c} />
              </td>
              <td className={td}>
                <Hash value={c.a?.sha256 ?? ""} empty="not recorded" what="SHA-256 of run A" />
              </td>
              <td className={td}>
                <Hash value={c.b?.sha256 ?? ""} empty="not recorded" what="SHA-256 of run B" />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableRegion>
  );
}

function ComponentChange({ c, a, b }: { c: ComponentComparison; a: string; b: string }) {
  const rows = componentValueDiff(c);
  let what: string;
  if (c.status === "only-a")
    what =
      "Recorded for run A only: run B's manifest has no such component (sealed by an engine that did not record it, or it does not apply to that run).";
  else if (c.status === "only-b")
    what =
      "Recorded for run B only: run A's manifest has no such component (sealed by an engine that did not record it, or it does not apply to that run).";
  else if (rows === null) what = "The hashes differ.";
  else {
    const { removed, added } = diffCounts(rows);
    what = `The hashes differ: ${plural(removed, "line")} removed, ${plural(added, "line")} added (marked - and +).`;
  }
  return (
    <div className="space-y-2">
      <h3 id={componentAnchor(c.name)} tabIndex={-1} className="text-base font-semibold">
        Component <span className="font-mono">{c.name}</span>
      </h3>
      <p className="text-sm">{what}</p>
      {rows === null ? (
        <p className="text-sm text-muted">
          This server shows only the hash of this component, not its value: it is a component the server does not know
          how to describe.
        </p>
      ) : (
        <LineDiffTable
          label={`Values of component ${c.name}`}
          caption={`Value of component ${c.name} in run A (${a}) and in run B (${b}), as canonical JSON, line by line`}
          left={
            <>
              Run A: <span className="font-mono normal-case">{a}</span>
            </>
          }
          right={
            <>
              Run B: <span className="font-mono normal-case">{b}</span>
            </>
          }
          rows={rows}
        />
      )}
    </div>
  );
}

function ComparisonBody({ da, db }: { da: RunDetail; db: RunDetail }) {
  const ma = da.manifest;
  const mb = db.manifest;
  let fingerprint: ReactNode;
  let changes: ReactNode = null;
  if (!ma || !mb) {
    const sides = [!ma ? "A" : null, !mb ? "B" : null].filter(Boolean).join(" and ");
    fingerprint = (
      <Empty>
        Not compared: the manifest signature of run {sides} does not verify, so the server does not show its
        configuration.
      </Empty>
    );
  } else {
    const cmp = compareFingerprints(ma.configurationComponents, mb.configurationComponents);
    const differing = cmp.components.filter((c) => c.status !== "same");
    fingerprint = (
      <div className="space-y-3">
        <Summary cmp={cmp} />
        <ComponentsTable cmp={cmp} />
      </div>
    );
    if (differing.length > 0) {
      changes = (
        <Section title="What changed" id="changes-heading">
          <div className="space-y-6">
            <p className="max-w-3xl text-sm text-muted">
              Each differing component&apos;s value as each run&apos;s signed manifest records it, shown only where the
              server checked that the value hashes to the recorded component hash. A configuration change is not a test
              result by itself.
            </p>
            {differing.map((c) => (
              <ComponentChange key={c.name} c={c} a={da.run.runId} b={db.run.runId} />
            ))}
          </div>
        </Section>
      );
    }
  }
  return (
    <>
      <Section title="Runs compared" id="compared-heading">
        <div className="space-y-3">
          <RunsCompared da={da} db={db} />
          <Notes da={da} db={db} />
        </div>
      </Section>
      <Section title="Configuration fingerprint" id="fingerprint-heading">
        {fingerprint}
      </Section>
      {changes}
    </>
  );
}

function sideError(side: "A" | "B", id: string) {
  return function SideError(error: unknown) {
    return (
      <div className="space-y-2">
        <p className="text-sm font-semibold">
          Run {side} (<code className="font-mono">{id}</code>):
        </p>
        <ProblemAlert error={error} />
      </div>
    );
  };
}

function Comparison({ a, b }: { a: string; b: string }) {
  const qa = useQuery(runQuery(a));
  const qb = useQuery(runQuery(b));
  return (
    <QueryView query={qa} label="run A" renderError={sideError("A", a)}>
      {(da) => (
        <QueryView query={qb} label="run B" renderError={sideError("B", b)}>
          {(db) => <ComparisonBody da={da} db={db} />}
        </QueryView>
      )}
    </QueryView>
  );
}

export function CompareRunsPage() {
  const { a, b } = route.useSearch();
  return (
    <>
      <p className="mb-2 text-sm">
        <Link to="/runs">All runs</Link>
      </p>
      <PageHeader title="Compare runs" summary="What changed on our side between two runs.">
        The configuration fingerprints of any two runs, component by component, from each run&apos;s signed manifest as
        the server verified it on this request. A component that changed says EvidenceMesh&apos;s own configuration (or
        the test&apos;s fixture, recipe or tenant settings) differs between the runs; it is not a test result.
      </PageHeader>
      <CompareForm a={a} b={b} />
      {isRunId(a) && isRunId(b) ? (
        <Comparison a={a} b={b} />
      ) : (
        <Empty>
          Choose two runs: tick two runs on the <Link to="/runs">Runs</Link> page and choose &ldquo;Compare selected
          runs&rdquo;, or enter two run IDs above.
        </Empty>
      )}
    </>
  );
}
