// Packs (UJ-4, F-WEB-04, ADR-0012): a preview of the period Validation Evidence Pack, and (slice 2,
// ADR-0024) "Generate pack": the server builds, signs and verifies the pack in a job, the page shows
// its progress, then the download and the exact emverify command to check it offline. The page
// also shows the commands that build and check the pack with `emctl bundle`. Runs cannot be
// removed: there is no control for it here and no API parameter for it (FR-EVD-07). Only the
// period and the streams change the pack.
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { getRouteApi, Link, useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import {
  api,
  newIdempotencyKey,
  packJobDownloadUrl,
  type PackJob,
  type PackPreview,
  type PackRun,
} from "../api/client";
import { keys, meQuery, packJobDone, packJobQuery, packPreviewQuery, streamsQuery } from "../api/queries";
import { Badge, DriftStatusBadge, VerdictBadge } from "../components/Badge";
import { Hash } from "../components/Hash";
import { CopyIcon, GapIcon, LockIcon, QuestionIcon, WarnIcon } from "../components/icons";
import { LedgerPanel } from "../components/LedgerPanel";
import {
  buttonClass,
  Empty,
  inputClass,
  PageHeader,
  secondaryButtonClass,
  Section,
  TableRegion,
  td,
  tdNum,
  th,
  thNum,
} from "../components/Page";
import { HelpTip } from "../components/HelpTip";
import { ProblemAlert } from "../components/Problem";
import { QueryView } from "../components/QueryView";
import { field } from "../components/StreamFilter";
import { Time } from "../components/Time";
import { periodOfDays } from "../lib/period";
import type { PacksSearch } from "../router";

const route = getRouteApi("/packs");

/** Runs whose result must be disclosed: anything but a clean PASS, and every flaky run. */
function mustDisclose(r: PackRun): boolean {
  return r.verdict !== "PASS" || r.flaky;
}

function splitStreams(v: string | undefined): string[] {
  return v ? v.split(",").filter((s) => s !== "") : [];
}

/** Copies a command to the clipboard and says whether it worked (never silently). */
function CopyButton({ text, label }: { text: string; label: string }) {
  const [status, setStatus] = useState("");
  return (
    <span className="inline-flex items-center gap-2">
      <button
        type="button"
        className={`${secondaryButtonClass} inline-flex items-center gap-1`}
        onClick={() => {
          const clip = typeof navigator !== "undefined" ? navigator.clipboard : undefined;
          if (!clip) {
            setStatus("Copying is not available here: select the command and copy it.");
            return;
          }
          clip.writeText(text).then(
            () => setStatus("Copied."),
            () => setStatus("Copy failed: select the command and copy it."),
          );
        }}
      >
        <CopyIcon /> Copy <span className="sr-only">{label}</span>
      </button>
      <span role="status" className="text-xs text-muted">
        {status}
      </span>
    </span>
  );
}

function Command({ title, text, id }: { title: string; text: string; id: string }) {
  return (
    <div className="mb-4">
      <div className="mb-1 flex flex-wrap items-center gap-3">
        <h3 id={id} className="text-sm font-semibold">
          {title}
        </h3>
        <CopyButton text={text} label={title} />
      </div>
      <pre className="rounded-md border border-border bg-surface p-3 font-mono text-[0.8125rem] whitespace-pre-wrap break-all">
        <code>{text}</code>
      </pre>
    </div>
  );
}

function StreamChoices({ selected }: { selected: string[] }) {
  const streams = useQuery(streamsQuery());
  const names = streams.isError ? undefined : streams.data?.streams.map((s) => s.stream);
  if (!names) {
    // Without the stream list, a text field (exact names, comma-separated) instead of invented options.
    return (
      <div className="flex flex-col gap-1">
        <label htmlFor="pack-streams" className="text-xs font-semibold">
          Streams (comma-separated exact names; empty for all streams)
        </label>
        <input
          id="pack-streams"
          name="streams"
          type="text"
          defaultValue={selected.join(",")}
          maxLength={8192}
          className={`${inputClass} w-96 max-w-full font-mono`}
        />
      </div>
    );
  }
  return (
    // gap-2: the checkboxes are smaller than 24 px, so they are spaced at least 24 px apart (WCAG 2.5.8).
    <fieldset className="flex flex-col gap-2">
      <legend className="text-xs font-semibold">Streams (none ticked: every stream)</legend>
      {names.length === 0 ? <p className="text-sm text-muted">The ledger records no stream yet.</p> : null}
      {names.map((n, i) => (
        <label key={n} htmlFor={`pack-stream-${i}`} className="flex items-center gap-2 text-sm">
          <input
            id={`pack-stream-${i}`}
            type="checkbox"
            name="stream"
            value={n}
            defaultChecked={selected.includes(n)}
            className="h-4 w-4 accent-accent"
          />
          <code className="font-mono text-[0.8125rem] break-all">{n}</code>
        </label>
      ))}
    </fieldset>
  );
}

function PeriodForm({ search }: { search: PacksSearch }) {
  const navigate = useNavigate();
  const [error, setError] = useState("");
  const selected = splitStreams(search.streams);
  return (
    <form
      aria-labelledby="pack-form-heading"
      className="em-no-print mb-6 space-y-4 rounded-lg border border-border bg-bg p-4 shadow-card"
      onSubmit={(e) => {
        e.preventDefault();
        const form = e.currentTarget;
        const from = field(form, "from");
        const to = field(form, "to");
        if (!periodOfDays(from, to)) {
          setError("Choose a first day and a last day that is the same day or later.");
          return;
        }
        setError("");
        const ticked = new FormData(form).getAll("stream").filter((v): v is string => typeof v === "string");
        const typed = field(form, "streams");
        const streams = ticked.length > 0 ? ticked.join(",") : typed;
        void navigate({ to: "/packs", search: { from, to, streams: streams || undefined } });
      }}
    >
      <h2 id="pack-form-heading" className="text-lg font-semibold">
        Period and streams
      </h2>
      <div className="flex flex-wrap items-end gap-4">
        <div className="flex flex-col gap-1">
          <label htmlFor="pack-from" className="text-xs font-semibold">
            First day (UTC)
          </label>
          <input
            id="pack-from"
            name="from"
            type="date"
            required
            defaultValue={search.from ?? ""}
            className={inputClass}
          />
        </div>
        <div className="flex flex-col gap-1">
          <label htmlFor="pack-to" className="text-xs font-semibold">
            Last day (UTC, included)
          </label>
          <input id="pack-to" name="to" type="date" required defaultValue={search.to ?? ""} className={inputClass} />
        </div>
      </div>
      <StreamChoices selected={selected} />
      {error ? (
        <p role="alert" className="text-sm text-fail-fg">
          {error}
        </p>
      ) : null}
      <button type="submit" className={buttonClass}>
        Preview the pack
      </button>
    </form>
  );
}

function Tiles({ p }: { p: PackPreview }) {
  const c = p.completeness;
  const tiles: { label: string; value: number }[] = [
    { label: "Runs", value: c.runs },
    { label: "PASS", value: c.pass },
    { label: "WARN", value: c.warn },
    { label: "FAIL", value: c.fail },
    { label: "INCONCLUSIVE", value: c.inconclusive },
    { label: "Flaky", value: c.flaky },
    { label: "Slots without a run", value: c.gapSlots },
  ];
  return (
    <dl className="mb-6 grid grid-cols-2 gap-3 sm:grid-cols-4 lg:grid-cols-7">
      {tiles.map((t) => (
        <div key={t.label} className="rounded-lg border border-border bg-bg p-4 shadow-card">
          <dt className="text-xs font-medium text-muted">{t.label}</dt>
          <dd className="mt-1 text-2xl font-semibold text-fg tabular-nums">{t.value}</dd>
        </div>
      ))}
    </dl>
  );
}

function Completeness({ p }: { p: PackPreview }) {
  const c = p.completeness;
  const disclosed = c.fail + c.inconclusive + c.warn;
  return (
    <section
      aria-labelledby="completeness-heading"
      className="mb-6 rounded-md border-2 border-warn-border bg-warn-bg p-4 text-warn-fg"
    >
      <h2 id="completeness-heading" className="mb-2 flex items-center gap-2 text-lg font-semibold">
        <LockIcon /> Every run in the period is in the pack
      </h2>
      <p className="mb-2 text-sm">{c.statement}</p>
      <p className="mb-2 text-sm">{c.narrowing}</p>
      <p className="text-sm font-semibold">
        This pack includes {disclosed} run{disclosed === 1 ? "" : "s"} that did not pass and {c.flaky} flaky run
        {c.flaky === 1 ? "" : "s"}. None of them can be removed; there is no control for it on this page.
      </p>
    </section>
  );
}

function Included({ r }: { r: PackRun }) {
  if (mustDisclose(r)) {
    return (
      <Badge tone="warn" icon={<LockIcon />}>
        Included, cannot be excluded
      </Badge>
    );
  }
  return <Badge tone="pass">Included</Badge>;
}

function PackInStore({ r }: { r: PackRun }) {
  if (!r.pack.present) return <Badge tone="fail">missing from the store</Badge>;
  if (!r.pack.matchesLedger) return <Badge tone="fail">manifest does not match the ledger</Badge>;
  return <span className="text-xs">present, manifest matches the ledger</span>;
}

function RunsTable({ p }: { p: PackPreview }) {
  if (p.runs.length === 0) return <Empty>No run is recorded in this period for these streams.</Empty>;
  return (
    <TableRegion label="Runs in the pack">
      <table className="w-full border-collapse">
        <caption className="sr-only">Every run the pack would contain, oldest first; none can be excluded</caption>
        <thead>
          <tr>
            <th scope="col" className={th}>
              Run
            </th>
            <th scope="col" className={th}>
              Time (manifest, RFC 3161)
            </th>
            <th scope="col" className={th}>
              Stream
            </th>
            <th scope="col" className={th}>
              Verdict
            </th>
            <th scope="col" className={th}>
              Flaky
            </th>
            <th scope="col" className={th}>
              In the pack
            </th>
            <th scope="col" className={th}>
              Run pack in the store
            </th>
            <th scope="col" className={th}>
              Configuration fingerprint
            </th>
          </tr>
        </thead>
        <tbody>
          {p.runs.map((r) => (
            <tr key={r.runId}>
              <th scope="row" className={`${td} text-left font-normal`}>
                <Link to="/runs/$runId" params={{ runId: r.runId }} className="font-mono text-[0.8125rem]">
                  {r.runId}
                </Link>
              </th>
              <td className={td}>
                <Time iso={r.at} />
              </td>
              <td className={td}>
                <code className="font-mono text-[0.8125rem] break-all">{r.stream}</code>
              </td>
              <td className={td}>
                <VerdictBadge verdict={r.verdict} />
              </td>
              <td className={td}>
                {r.flaky ? (
                  <Badge tone="info" icon={<QuestionIcon />}>
                    flaky
                  </Badge>
                ) : (
                  <span className="text-xs">no</span>
                )}
              </td>
              <td className={td}>
                <Included r={r} />
              </td>
              <td className={td}>
                <PackInStore r={r} />
              </td>
              <td className={td}>
                {r.configurationFingerprint ? (
                  <Hash value={r.configurationFingerprint} copy={false} />
                ) : (
                  <span className="text-xs text-muted">not recorded</span>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableRegion>
  );
}

function SummaryTable({ p }: { p: PackPreview }) {
  if (p.summary.length === 0) return <Empty>The selection covers no stream.</Empty>;
  return (
    <TableRegion label="Streams in the pack">
      <table className="w-full border-collapse">
        <caption className="sr-only">Runs per stream in the period</caption>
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
            <th scope="col" className={thNum}>
              Flaky
            </th>
            <th scope="col" className={thNum}>
              Slots without a run
            </th>
            <th scope="col" className={th}>
              First and last run
            </th>
          </tr>
        </thead>
        <tbody>
          {p.summary.map((s) => (
            <tr key={s.stream}>
              <th scope="row" className={`${td} text-left font-normal`}>
                <code className="font-mono text-[0.8125rem] break-all">{s.stream}</code>
              </th>
              <td className={tdNum}>{s.runs}</td>
              <td className={tdNum}>{s.pass}</td>
              <td className={tdNum}>{s.warn}</td>
              <td className={tdNum}>{s.fail}</td>
              <td className={tdNum}>{s.inconclusive}</td>
              <td className={tdNum}>{s.flaky}</td>
              <td className={tdNum}>{s.gapSlots}</td>
              <td className={`${td} text-xs`}>
                {s.firstRun ? (
                  <>
                    <Time iso={s.firstRun} /> to <Time iso={s.lastRun} />
                  </>
                ) : (
                  <span>no run in the period (the stream is still listed)</span>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableRegion>
  );
}

function Gaps({ p }: { p: PackPreview }) {
  if (p.gaps.length === 0) return <Empty>No gap is recorded in this period for these streams.</Empty>;
  return (
    <ul className="space-y-2 text-sm">
      {p.gaps.map((g) => (
        <li key={g.seq} className="flex flex-wrap items-center gap-2">
          <Badge tone="neutral" icon={<GapIcon />}>
            {g.slots} slot{g.slots === 1 ? "" : "s"} {g.reason}
          </Badge>
          <Time iso={g.from} />
          {g.to !== g.from ? (
            <>
              to <Time iso={g.to} />
            </>
          ) : null}
          <code className="font-mono text-xs break-all">{g.stream}</code>
          {g.detail ? <span className="text-xs text-muted">{g.detail}</span> : null}
        </li>
      ))}
    </ul>
  );
}

function DriftEvents({ p }: { p: PackPreview }) {
  if (p.driftEvents.length === 0) return <Empty>No drift status transition in this period for these streams.</Empty>;
  return (
    <ol className="space-y-2 text-sm">
      {p.driftEvents.map((e, i) => (
        <li key={`${e.seq}-${e.signature}-${i}`}>
          <span className="inline-flex items-center gap-1 whitespace-nowrap">
            {e.from ? <DriftStatusBadge status={e.from} /> : <span className="text-muted">new</span>}
            <span aria-hidden="true">→</span>
            <span className="sr-only">to</span>
            <DriftStatusBadge status={e.to} />
          </span>{" "}
          <Link to="/drift/issue" search={{ stream: e.stream, signature: e.signature }} className="font-mono break-all">
            {e.signature}
          </Link>
          <div className="text-xs text-muted">
            <Time iso={e.at} /> · run <span className="font-mono">{e.runId}</span>
            {e.configChanged.length > 0 ? <> · our configuration changed: {e.configChanged.join(", ")}</> : null}
          </div>
        </li>
      ))}
    </ol>
  );
}

function OpenIssues({ p }: { p: PackPreview }) {
  if (p.openIssuesAtPeriodEnd.length === 0) return <Empty>No drift issue is open at the end of the period.</Empty>;
  return (
    <ul className="space-y-2 text-sm">
      {p.openIssuesAtPeriodEnd.map((o) => (
        <li key={`${o.stream}|${o.signature}`}>
          <DriftStatusBadge status={o.status} />{" "}
          <Link to="/drift/issue" search={{ stream: o.stream, signature: o.signature }} className="font-mono break-all">
            {o.signature}
          </Link>
          <div className="text-xs text-muted">
            <code className="font-mono break-all">{o.stream}</code>
          </div>
        </li>
      ))}
    </ul>
  );
}

function PlanVersions({ p }: { p: PackPreview }) {
  return (
    <>
      {p.planVersions.length === 0 ? (
        <Empty>No plan versions could be read (no run, or no run pack whose manifest matches the ledger).</Empty>
      ) : (
        <ul className="mb-4 space-y-2 text-sm">
          {p.planVersions.map((v, i) => (
            <li key={i} className="rounded-md border border-border p-3">
              <p>
                Fixture <code className="font-mono">{v.fixture.name}</code> version{" "}
                <code className="font-mono">{v.fixture.version}</code>, recipe{" "}
                <code className="font-mono">{v.recipe}</code>, rule set <code className="font-mono">{v.ruleSet}</code>,
                engine <code className="font-mono">{v.engineVersion}</code>, collector{" "}
                <code className="font-mono">{v.collectorVersion}</code>
              </p>
              <p className="text-xs text-muted">
                {v.runs.length} run{v.runs.length === 1 ? "" : "s"} in {v.streams.join(", ")}
              </p>
            </li>
          ))}
        </ul>
      )}
      <h3 className="mb-2 text-sm font-semibold">Configuration fingerprints</h3>
      {p.configurations.length === 0 ? (
        <Empty>No run, so no configuration fingerprint.</Empty>
      ) : (
        <ul className="space-y-2 text-sm">
          {p.configurations.map((c, i) => (
            <li key={i}>
              {c.recorded ? (
                <Hash value={c.sha256} what="SHA-256" />
              ) : (
                <span className="text-muted">not recorded (older ledger entries)</span>
              )}
              <span className="text-xs text-muted">
                {" "}
                · {c.runs.length} run{c.runs.length === 1 ? "" : "s"}
              </span>
            </li>
          ))}
        </ul>
      )}
    </>
  );
}

/** The steps of a job as the page names them. */
const STEP_LABELS: Record<string, string> = {
  queued: "Waiting for a free worker",
  checking: "Checking the ledger and the signing key",
  building: "Building and signing the pack",
  reading: "Reading the run pack",
  archiving: "Writing the ZIP archive",
  verifying: "Verifying the finished pack",
  done: "Done",
};

const stepLabel = (step: string) => STEP_LABELS[step] ?? step;

function formatBytes(n: number): string {
  if (n < 1024) return `${n} bytes`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KiB`;
  return `${(n / (1024 * 1024)).toFixed(1)} MiB`;
}

/** A pack job's progress, and its result once it has one. */
function JobStatus({ jobId, onCancelled }: { jobId: string; onCancelled: (j: PackJob) => void }) {
  const job = useQuery(packJobQuery(jobId));
  const queryClient = useQueryClient();
  const cancel = useMutation({
    mutationFn: () => api.cancelPackJob(jobId),
    onSuccess: (j) => {
      queryClient.setQueryData(keys.packJob(jobId), j);
      onCancelled(j);
    },
  });
  return (
    <QueryView query={job} label="the pack job">
      {(j) => {
        const running = !packJobDone(j.state);
        return (
          <div className="space-y-3" data-job-state={j.state}>
            <p role="status" aria-live="polite" className="text-sm">
              {j.state === "succeeded"
                ? "The pack is ready and passed the server's own verification."
                : j.state === "failed"
                  ? "Generating the pack failed."
                  : j.state === "cancelled"
                    ? "The job was cancelled; nothing was offered for download."
                    : `Step ${Math.min(j.stepsDone + 1, j.stepsTotal)} of ${j.stepsTotal}: ${stepLabel(j.step)}.`}
            </p>
            {running ? (
              <div className="flex flex-wrap items-center gap-3">
                <progress
                  max={j.stepsTotal}
                  value={j.stepsDone}
                  aria-label="Pack generation progress"
                  className="h-2 w-64 max-w-full"
                />
                <button
                  type="button"
                  className={secondaryButtonClass}
                  disabled={cancel.isPending}
                  onClick={() => cancel.mutate()}
                >
                  Cancel
                </button>
              </div>
            ) : null}
            {cancel.isError ? <ProblemAlert error={cancel.error} title="The job could not be cancelled" /> : null}
            {j.state === "failed" && j.error ? (
              <div role="alert" className="rounded-md border-2 border-fail-border bg-fail-bg p-3 text-sm text-fail-fg">
                <p className="font-semibold">
                  <code className="font-mono">{j.error.type.replace("https://evidencemesh.io/problems/", "")}</code>
                </p>
                <p>{j.error.detail}</p>
              </div>
            ) : null}
            {j.state === "succeeded" && j.result ? <JobResult j={j} /> : null}
            <p className="text-xs text-muted">
              Job <code className="font-mono">{j.jobId}</code>, created <Time iso={j.createdAt} /> by{" "}
              <code className="font-mono">{j.createdBy.subject}</code>
              {j.expiresAt ? (
                <>
                  ; kept until <Time iso={j.expiresAt} />
                </>
              ) : null}
              .
            </p>
          </div>
        );
      }}
    </QueryView>
  );
}

function JobResult({ j }: { j: PackJob }) {
  const r = j.result;
  if (!r) return null;
  return (
    <div className="space-y-3">
      <p>
        <a className={buttonClass} href={packJobDownloadUrl(j.jobId)} download={r.filename}>
          Download {r.filename}
        </a>{" "}
        <span className="text-sm text-muted">
          {formatBytes(r.bytes)}, {r.runs} run{r.runs === 1 ? "" : "s"}
        </span>
      </p>
      <p className="text-sm">
        SHA-256 <Hash value={r.sha256} what="SHA-256 of the ZIP" />
        {r.signingKeyId ? (
          <>
            {" "}
            · index signed by key <Hash value={r.signingKeyId} copy={false} />
          </>
        ) : null}
      </p>
      <Command title="Check it offline (emverify)" text={r.verify.command} id="pack-job-verify" />
      <dl className="grid max-w-4xl gap-x-6 gap-y-1 text-sm sm:grid-cols-[max-content_1fr]">
        {r.verify.variables.map((v) => (
          <div key={v.name} className="contents">
            <dt>
              <code className="font-mono">{v.name}</code>
            </dt>
            <dd>{v.meaning}</dd>
          </div>
        ))}
      </dl>
      <p className="max-w-3xl text-sm">{r.verify.note}</p>
      <blockquote className="border-l-4 border-border-strong pl-3 text-sm">{j.wording}</blockquote>
    </div>
  );
}

/**
 * "Generate pack" (ADR-0024): for callers with pack:generate. The request carries the preview's
 * ETag as If-Match, so the server builds exactly the selection on screen (412 if the ledger moved),
 * and an Idempotency-Key, so a retried click returns the same job instead of a second one.
 */
function GeneratePack({ p, etag }: { p: PackPreview; etag: string | null }) {
  // The selection exactly as the preview states it: the streams only when they were chosen.
  const streams = p.selection.streamsRequested ? p.selection.streams : [];
  const me = useQuery(meQuery());
  const [idemKey, setIdemKey] = useState(newIdempotencyKey);
  const [jobId, setJobId] = useState<string | null>(null);
  const create = useMutation({
    mutationFn: () =>
      api.createPackJob(
        {
          kind: "period-pack",
          from: p.period.from,
          to: p.period.to,
          ...(streams.length > 0 ? { streams } : {}),
        },
        { idempotencyKey: idemKey, ifMatch: etag },
      ),
    onSuccess: (j) => setJobId(j.jobId),
  });
  const allowed = me.data?.permissions.includes("pack:generate") ?? false;
  if (!allowed) {
    return (
      <p className="text-sm text-muted">
        Generating the pack on the server needs the permission <code className="font-mono">pack:generate</code>{" "}
        (roles Owner, Admin and Quality Reviewer, or an API token with that scope). You can build it with the command
        below instead.
      </p>
    );
  }
  const blocked = p.blockers.length > 0;
  return (
    <div className="space-y-3">
      <p className="max-w-3xl text-sm">
        The server builds this exact pack (the runs listed below, none excluded), signs its index with the server&apos;s
        pack key, time-stamps it, and verifies the finished ZIP before offering it. Check it yourself with emverify
        afterwards.
      </p>
      {jobId === null || create.isPending ? (
        <button
          type="button"
          className={buttonClass}
          disabled={blocked || create.isPending}
          onClick={() => create.mutate()}
        >
          {create.isPending ? "Starting…" : "Generate pack"}
        </button>
      ) : (
        <button
          type="button"
          className={secondaryButtonClass}
          onClick={() => {
            // A new pack is a new request: a new idempotency key.
            setIdemKey(newIdempotencyKey());
            setJobId(null);
            create.reset();
          }}
        >
          Generate another
        </button>
      )}
      {blocked ? <p className="text-sm">The problems above must be solved before the pack can be generated.</p> : null}
      {create.isError ? <ProblemAlert error={create.error} title="The pack could not be generated" /> : null}
      {jobId ? <JobStatus jobId={jobId} onCancelled={() => setIdemKey(newIdempotencyKey())} /> : null}
    </div>
  );
}

function PreviewBody({ p, etag }: { p: PackPreview; etag: string | null }) {
  return (
    <>
      <p className="mb-2 text-lg">
        Period <Time iso={p.period.from} /> to <Time iso={p.period.to} />, both ends included (as{" "}
        <code className="font-mono">emctl bundle</code> defines a period).
      </p>
      <p className="mb-4 max-w-3xl text-sm text-muted">
        {p.selection.streamsRequested
          ? `${p.selection.streams.length} chosen stream${p.selection.streams.length === 1 ? "" : "s"}.`
          : "Every stream the ledger records up to the end of the period."}{" "}
        {p.selection.leftOut.length > 0
          ? `Left out by this choice (and visible to a reader in the pack's ledger): ${p.selection.leftOut.join(", ")}.`
          : "No stream is left out."}
      </p>
      {p.blockers.length > 0 ? (
        <div role="alert" className="mb-6 rounded-md border-2 border-fail-border bg-fail-bg p-4 text-fail-fg">
          <h2 className="mb-2 flex items-center gap-2 text-lg font-semibold">
            <WarnIcon /> This pack cannot be built as it is
          </h2>
          <ul className="list-disc space-y-1 pl-6 text-sm">
            {p.blockers.map((b) => (
              <li key={b}>{b}</li>
            ))}
          </ul>
        </div>
      ) : null}
      <Completeness p={p} />
      <Tiles p={p} />
      <Section title="Generate the pack on the server" id="pack-generate-heading">
        <GeneratePack p={p} etag={etag} />
      </Section>
      <Section title="Build and check the pack" id="pack-commands-heading">
        <p className="mb-3 max-w-3xl text-sm">{p.commands.note}</p>
        <Command title="Build (emctl bundle)" text={p.commands.bundle} id="pack-cmd-bundle" />
        <Command title="Check (emverify)" text={p.commands.verify} id="pack-cmd-verify" />
        <dl className="grid max-w-4xl gap-x-6 gap-y-1 text-sm sm:grid-cols-[max-content_1fr]">
          {p.commands.variables.map((v) => (
            <div key={v.name} className="contents">
              <dt>
                <code className="font-mono">{v.name}</code>
              </dt>
              <dd>{v.meaning}</dd>
            </div>
          ))}
        </dl>
      </Section>
      <Section title={`Runs (${p.runs.length})`} id="pack-runs-heading">
        <p className="mb-3 max-w-3xl text-sm">
          Every run is listed with its verdict. Runs that did not pass and flaky runs are marked{" "}
          <strong>Included, cannot be excluded</strong>. To change what is in the pack, change the period or the streams
          above.
        </p>
        <RunsTable p={p} />
      </Section>
      <Section title="Streams" id="pack-streams-heading">
        <SummaryTable p={p} />
      </Section>
      <Section title="Slots without a run (gaps)" id="pack-gaps-heading">
        <Gaps p={p} />
      </Section>
      <Section title="Drift events in the period" id="pack-events-heading">
        <DriftEvents p={p} />
      </Section>
      <Section title="Drift issues open at the end of the period" id="pack-open-heading">
        <OpenIssues p={p} />
      </Section>
      <Section title="Plan versions" id="pack-plans-heading">
        <PlanVersions p={p} />
      </Section>
      <Section title="Known-limitations registry" id="pack-limits-heading">
        <p className="text-sm">
          Registry <code className="font-mono">{p.limitationsRegistry.version}</code>, hash{" "}
          <Hash value={p.limitationsRegistry.hash} empty="not available" what="limitations registry hash" />. Each
          run&apos;s signed plan lists the limitations that run applied.
        </p>
      </Section>
      <blockquote className="mb-6 border-l-4 border-border-strong pl-3 text-sm">{p.wording}</blockquote>
      <LedgerPanel ledger={p.ledger} compact />
    </>
  );
}

function Preview({ search }: { search: PacksSearch }) {
  const period = search.from && search.to ? periodOfDays(search.from, search.to) : null;
  const streams = search.streams || undefined;
  const preview = useQuery({
    ...packPreviewQuery({ from: period?.from ?? "", to: period?.to ?? "", ...(streams ? { streams } : {}) }),
    enabled: period !== null,
  });
  if (!period) {
    return <Empty>Choose the first and the last day of the period to see what the pack would contain.</Empty>;
  }
  return (
    <QueryView query={preview} label="the pack preview">
      {(t) => (
        <PreviewBody key={`${period.from}|${period.to}|${streams ?? ""}`} p={t.data} etag={t.etag} />
      )}
    </QueryView>
  );
}

export function PacksPage() {
  const search = route.useSearch();
  return (
    <>
      <PageHeader
        title="Period Validation Evidence Pack"
        summary="Preview the validation evidence of a period before it is built."
        help={<HelpTip term="periodPack" label="a period pack" />}
      >
        Preview what a period pack would contain: every run of the chosen days and streams, with its verdict. Generate
        it on the server (with the permission <code className="font-mono">pack:generate</code>, when the server has a
        pack signing key), or build it with <code className="font-mono">emctl bundle</code> on a machine that holds
        the publisher&apos;s signing key.
      </PageHeader>
      <PeriodForm key={`${search.from ?? ""}|${search.to ?? ""}|${search.streams ?? ""}`} search={search} />
      <Preview search={search} />
    </>
  );
}
