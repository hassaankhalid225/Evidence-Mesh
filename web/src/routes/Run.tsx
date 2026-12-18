import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import {
  packUrl,
  reportPdfUrl,
  reportUrl,
  type Check,
  type RunDetail,
  type TrustSource,
} from "../api/client";
import { runQuery } from "../api/queries";
import { Badge, VerdictBadge } from "../components/Badge";
import { CopyButton } from "../components/CopyButton";
import { Hash } from "../components/Hash";
import { HelpTip } from "../components/HelpTip";
import { ExternalIcon } from "../components/icons";
import { LedgerPanel } from "../components/LedgerPanel";
import {
  Empty,
  Field,
  Fields,
  PageHeader,
  Section,
  TableRegion,
  td,
  tdNum,
  th,
  thNum,
} from "../components/Page";
import { QueryView } from "../components/QueryView";
import { Time } from "../components/Time";

const route = getRouteApi("/runs/$runId");

/** The run's test plan as pre-registered before seeding, and check V23 (ADR-0026). */
function TestPlanSection({ d }: { d: RunDetail }) {
  const p = d.plan;
  const changed = d.planChanged;
  const changeNote = changed ? (
    <p className="text-sm" role="note">
      <Badge tone="warn">plan changed</Badge> Test plan{" "}
      {changed.from || "none pre-registered"} →{" "}
      {changed.to || "none pre-registered"} since the stream&apos;s previous
      run. Drift states restart here; this run is not compared with earlier runs
      as if they ran the same test.
    </p>
  ) : null;
  if (!p) {
    return (
      <Section title="Test plan" id="test-plan-heading">
        <div className="space-y-2">
          {changeNote}
          <Empty>
            This pack&apos;s rule set does not pre-register the plan before
            seeding: its plan was signed after seeding and before collection.
          </Empty>
        </div>
      </Section>
    );
  }
  const v = p.version;
  const status = p.planPrecedesSeed.status;
  return (
    <Section title="Test plan" id="test-plan-heading">
      <div className="space-y-3">
        {changeNote}
        <Fields>
          <Field label="Plan version">
            {v ? (
              <span className="font-mono">{v.version}</span>
            ) : (
              <span className="text-muted">none recorded</span>
            )}
          </Field>
          <Field label="Plan precedes seed (V23)">
            {status === "pass" ? (
              <Badge tone="pass">PASS</Badge>
            ) : status === "fail" ? (
              <Badge tone="fail">FAIL</Badge>
            ) : (
              <Badge tone="neutral">not checked</Badge>
            )}
          </Field>
          <Field label="Pre-registered (RFC 3161)">
            <Time iso={p.preRegisteredAt} />
          </Field>
          <Field label="First seed request (publisher clock)">
            <Time iso={p.firstSeedRequestAt} />
          </Field>
          <Field label="Plan definition SHA-256">
            <Hash
              value={v?.definitionSha256 ?? ""}
              what="plan definition SHA-256"
            />
          </Field>
          <Field label="Supersedes definition">
            <Hash
              value={v?.supersedes ?? ""}
              empty="none (first plan of the stream)"
              what="superseded plan definition SHA-256"
            />
          </Field>
        </Fields>
        <p className="break-words text-xs text-muted">
          {p.planPrecedesSeed.detail}
        </p>
      </div>
    </Section>
  );
}

function CheckResult({ c }: { c: Check }) {
  if (!c.ok) return <Badge tone="fail">FAIL</Badge>;
  if (c.warning) return <Badge tone="warn">PASS with caveat</Badge>;
  return <Badge tone="pass">PASS</Badge>;
}

function VerificationSummary({ d }: { d: RunDetail }) {
  const v = d.verification;
  const failed = v.checks.filter((c) => !c.ok).length;
  const caveats = v.checks.filter((c) => c.ok && c.warning).length;
  if (v.ok) {
    return (
      <div className="flex flex-wrap items-center gap-2 text-sm">
        <Badge tone="pass">Pack verifies</Badge>
        <span>
          All {v.checks.length} checks of the offline verifier passed on this
          request
          {caveats > 0 ? `, ${caveats} with a caveat` : ""}.
        </span>
      </div>
    );
  }
  return (
    <div
      role="alert"
      className="rounded-md border-2 border-l-8 border-fail-border bg-fail-bg p-4 text-fail-fg"
    >
      <p className="text-lg font-bold">The pack does not verify.</p>
      <p className="text-sm">
        {failed} of {v.checks.length} checks failed on this request. The
        ledger&apos;s record of this run is shown below, but the pack on disk is
        not the evidence the ledger recorded, or it has been changed.
      </p>
    </div>
  );
}

const trustText: Record<TrustSource, string> = {
  operator: "supplied to the server by the operator (independent of the store)",
  store: "the store's keys/ directory (same trust domain as the data)",
  pack: "the copy shipped in the pack (not independent; the verifier warns)",
};

function TrustList({ trust }: { trust: RunDetail["trust"] }) {
  const items: [string, TrustSource][] = [
    ["Publisher key", trust.publisherKey],
    ["TSA root", trust.tsaRoot],
    ["Key history", trust.keyHistory],
  ];
  const independent = items.every(([, s]) => s === "operator");
  return (
    <div className="space-y-2">
      <Fields>
        {items.map(([label, src]) => (
          <Field key={label} label={label}>
            <Badge tone={src === "operator" ? "pass" : "warn"}>{src}</Badge>{" "}
            <span className="text-muted">{trustText[src]}</span>
          </Field>
        ))}
      </Fields>
      {!independent ? (
        <p className="text-sm text-muted">
          Only operator-supplied trust is independent of the store: someone who
          can write the store can also replace its keys. For independent
          verification, run <code className="font-mono">emverify</code> with a
          pinned key and TSA root.
        </p>
      ) : null}
    </div>
  );
}

function ReportLink({ d }: { d: RunDetail }) {
  const available = d.pack.present && d.pack.matchesLedger && d.verification.ok;
  if (!available) {
    return (
      <p className="text-sm">
        No report and no evidence pack download: the server produces them only
        for a pack that is present, matches the ledger&apos;s manifest hash and
        verifies.
      </p>
    );
  }
  return (
    <>
      <a
        href={reportUrl(d.run.runId)}
        target="_blank"
        rel="noopener noreferrer"
        className="inline-flex items-center gap-1 font-semibold"
      >
        Open the Validation Evidence Report <ExternalIcon />
        <span className="sr-only">(opens in a new tab)</span>
      </a>
      <a href={reportPdfUrl(d.run.runId)} download className="font-semibold">
        Download report (PDF)
      </a>
      <a href={packUrl(d.run.runId)} download className="font-semibold">
        Download evidence pack (ZIP)
      </a>
    </>
  );
}

function VerifyHint({ d }: { d: RunDetail }) {
  if (!(d.pack.present && d.pack.matchesLedger && d.verification.ok))
    return null;
  return (
    <p className="mb-6 max-w-3xl text-sm text-muted">
      The server checks the pack again before each download and refuses one that
      no longer verifies. To check the evidence pack yourself, unzip it and run{" "}
      <code className="font-mono break-all">
        emverify --key root.pub.pem --tsa-root tsa-root.pem {d.run.runId}
      </code>{" "}
      with a publisher key and TSA root you obtained independently.
    </p>
  );
}

type DualPath = NonNullable<NonNullable<RunDetail["manifest"]>["dualPath"]>;

function Signatures({ sigs }: { sigs: string[] }) {
  if (sigs.length === 0) return <span className="text-muted">none</span>;
  return (
    <ul className="space-y-1">
      {sigs.map((s) => (
        <li key={s}>
          <code className="font-mono break-all text-xs">{s}</code>
        </li>
      ))}
    </ul>
  );
}

// DualPathResults shows a dual official-path run (ADR-0017, PRD FR-REC-05): each path reconciled
// against the same ground truth, and the two paths compared with each other.
function DualPathResults({ dp }: { dp: DualPath }) {
  const x = dp.crossPath;
  return (
    <div className="space-y-3">
      <h3 className="font-semibold">Dual official-path results</h3>
      <p className="text-sm">
        Both paths were reconciled against the same ground truth and compared
        with each other. The signed verdict is the worst of the two path
        verdicts and the cross-path verdict.
      </p>
      <TableRegion label="Per-path results">
        <table className="w-full border-collapse">
          <caption className="sr-only">
            Each path reconciled against the ground truth
          </caption>
          <thead>
            <tr>
              <th scope="col" className={th}>
                Path
              </th>
              <th scope="col" className={th}>
                Recipe (method)
              </th>
              <th scope="col" className={th}>
                Verdict
              </th>
              <th scope="col" className={thNum}>
                Expected
              </th>
              <th scope="col" className={thNum}>
                Collected
              </th>
              <th scope="col" className={thNum}>
                Matched
              </th>
              <th scope="col" className={thNum}>
                Findings
              </th>
              <th scope="col" className={th}>
                Divergent signatures
              </th>
            </tr>
          </thead>
          <tbody>
            {dp.paths.map((p) => (
              <tr key={p.path}>
                <th scope="row" className={`${td} text-left font-mono`}>
                  {p.path}
                </th>
                <td className={td}>
                  <code className="font-mono">{p.recipe}</code> ({p.method})
                </td>
                <td className={td}>
                  <VerdictBadge verdict={p.verdict} />
                </td>
                <td className={tdNum}>{p.expectedItems}</td>
                <td className={tdNum}>{p.collectedItems}</td>
                <td className={tdNum}>{p.matchedItems}</td>
                <td className={tdNum}>{p.findings}</td>
                <td className={td}>
                  <Signatures sigs={p.signatures} />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableRegion>
      <Fields>
        <Field label="Paths compared">
          <VerdictBadge verdict={x.verdict} /> {x.inBoth} of {x.itemsCompared}{" "}
          items in scope returned by both paths, {x.onlyA} only by path A,{" "}
          {x.onlyB} only by path B; {x.valuesCompared} values compared;{" "}
          {x.disagreements} disagreement(s)
        </Field>
        <Field label="Cross-path signatures">
          <Signatures sigs={x.signatures} />
        </Field>
      </Fields>
    </div>
  );
}

// What this run's own ledger entry recorded about drift: each signature it observed or changed,
// linked to its drift issue (the issue page shows the raw provider JSON before and after).
function RunDriftTable({ d }: { d: RunDetail }) {
  if (d.drift.length === 0) {
    return (
      <Empty>
        This run&apos;s ledger entry recorded no finding signature and no drift
        status change.
      </Empty>
    );
  }
  return (
    <TableRegion label="Drift recorded by this run">
      <table className="w-full border-collapse">
        <caption className="sr-only">
          Finding signatures this run&apos;s ledger entry observed or changed,
          with the status change it recorded
        </caption>
        <thead>
          <tr>
            <th scope="col" className={th}>
              Drift issue (signature)
            </th>
            <th scope="col" className={th}>
              Rule
            </th>
            <th scope="col" className={th}>
              In this run&apos;s findings
            </th>
            <th scope="col" className={th}>
              Status change recorded
            </th>
          </tr>
        </thead>
        <tbody>
          {d.drift.map((x) => (
            <tr key={x.signature}>
              <th scope="row" className={`${td} text-left font-normal`}>
                <Link
                  to="/drift/issue"
                  search={{ stream: d.run.stream, signature: x.signature }}
                  className="font-mono text-xs break-all"
                >
                  {x.signature}
                </Link>
              </th>
              <td className={`${td} font-mono text-xs`}>{x.rule}</td>
              <td className={td}>{x.seen ? "yes" : "no"}</td>
              <td className={td}>
                {x.transition ? (
                  <>
                    {x.transition.from || "not tracked"} &rarr;{" "}
                    {x.transition.to}
                  </>
                ) : (
                  <span className="text-muted">none</span>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableRegion>
  );
}

function RunBody({ d }: { d: RunDetail }) {
  const m = d.manifest;
  return (
    <>
      <div className="mb-6 flex flex-wrap items-center gap-4">
        <span className="flex items-center gap-2 text-sm">
          Ledger verdict: <VerdictBadge verdict={d.run.verdict} />
        </span>
        <span className="flex items-center gap-2 text-sm">
          Verifier&apos;s recomputed verdict:{" "}
          {d.verification.recomputedVerdict ? (
            <VerdictBadge verdict={d.verification.recomputedVerdict} />
          ) : (
            <Badge tone="neutral">could not recompute</Badge>
          )}
        </span>
        <ReportLink d={d} />
      </div>
      <VerifyHint d={d} />

      <Section
        title="Verification"
        id="verification-heading"
        help={<HelpTip term="verifier" label="a verifier check" />}
      >
        <div className="space-y-3">
          <VerificationSummary d={d} />
          <TableRegion label="Verifier checks">
            <table className="w-full border-collapse">
              <caption className="sr-only">
                Checks of the offline verifier, as run by the server on this
                request
              </caption>
              <thead>
                <tr>
                  <th scope="col" className={th}>
                    ID
                  </th>
                  <th scope="col" className={th}>
                    Check
                  </th>
                  <th scope="col" className={th}>
                    Result
                  </th>
                  <th scope="col" className={th}>
                    Detail
                  </th>
                </tr>
              </thead>
              <tbody>
                {d.verification.checks.map((c, i) => (
                  <tr key={`${c.id}-${i}`}>
                    <th scope="row" className={`${td} text-left font-mono`}>
                      {c.id}
                    </th>
                    <td className={td}>{c.title}</td>
                    <td className={td}>
                      <CheckResult c={c} />
                    </td>
                    <td className={`${td} break-words text-xs`}>{c.detail}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableRegion>
          <Fields>
            <Field label="Plan time">
              <Time iso={d.verification.planTime} />
            </Field>
            <Field label="Manifest time">
              <Time iso={d.verification.manifestTime} />
            </Field>
          </Fields>
        </div>
      </Section>

      <TestPlanSection d={d} />

      <Section
        title="Ledger record"
        id="ledger-record-heading"
        help={<HelpTip term="ledger" label="the drift ledger" />}
      >
        <Fields>
          <Field label="Stream">
            <code className="font-mono break-all">{d.run.stream}</code>
          </Field>
          <Field label="Time (manifest, RFC 3161)">
            <Time iso={d.run.at} />
          </Field>
          <Field label="Ledger entry">{d.run.seq}</Field>
          <Field label="Manifest SHA-256 (ledger)">
            <Hash value={d.run.manifestSha256} what="manifest SHA-256" />
          </Field>
          <Field label="Drift signatures">{d.run.driftSignatures}</Field>
          <Field label="Drift events caused">{d.run.driftEvents}</Field>
        </Fields>
      </Section>

      <Section title="Drift recorded by this run" id="run-drift-heading">
        <RunDriftTable d={d} />
      </Section>

      <Section title="Pack on disk" id="pack-heading">
        <Fields>
          <Field label="Present">
            {d.pack.present ? (
              <Badge tone="pass">yes</Badge>
            ) : (
              <Badge tone="fail">no</Badge>
            )}
          </Field>
          <Field label="Manifest SHA-256 (disk)">
            <Hash
              value={d.pack.manifestSha256}
              empty="(no manifest)"
              what="pack manifest SHA-256"
            />
          </Field>
          <Field label="Matches the ledger">
            {d.pack.matchesLedger ? (
              <Badge tone="pass">yes</Badge>
            ) : (
              <Badge tone="fail">no</Badge>
            )}
          </Field>
        </Fields>
      </Section>

      <Section title="Trust used for verification" id="trust-heading">
        <TrustList trust={d.trust} />
      </Section>

      <Section title="Signed manifest" id="manifest-heading">
        {m === null ? (
          <Empty>
            The manifest signature does not verify, so the server does not show
            its contents.
          </Empty>
        ) : (
          <div className="space-y-4">
            <Fields>
              <Field label="Provider / evidence type">
                {m.provider} / {m.evidenceType}
              </Field>
              <Field label="Tenant (pseudonymous)">{m.tenant}</Field>
              <Field label="Fixture">
                <code className="font-mono">{m.fixture.name}</code> version{" "}
                {m.fixture.version}
              </Field>
              <Field label="Recipe">
                <code className="font-mono">{m.recipe}</code>
              </Field>
              <Field label="Rule set">
                <code className="font-mono">{m.ruleSet}</code>
              </Field>
              <Field label="Engine / collector">
                {m.engineVersion} / {m.collectorVersion}
              </Field>
              <Field label="Collection">
                <Time iso={m.collectionStarted} /> to{" "}
                <Time iso={m.collectionEnded} />
              </Field>
              <Field label="Verdict (signed)">
                <VerdictBadge verdict={m.verdict} />
              </Field>
              <Field label="Findings">{m.findings}</Field>
              <Field label="Seed verification">
                {m.seedCheck === null ? (
                  <span className="text-muted">not performed</span>
                ) : (
                  <>
                    {m.seedCheck.complete ? (
                      <Badge tone="pass">complete</Badge>
                    ) : (
                      <Badge tone="fail">incomplete</Badge>
                    )}{" "}
                    {m.seedCheck.verified} of {m.seedCheck.items} seeded items
                    read back as planted
                  </>
                )}
              </Field>
              <Field label="Acceptance criteria">
                {m.criteriaAssessment === null ? (
                  <span className="text-muted">
                    none pre-registered (plan sealed before per-assertion
                    criteria)
                  </span>
                ) : m.criteriaAssessment.outcome === "not-assessed" ? (
                  <>
                    <Badge tone="neutral">not assessed</Badge>{" "}
                    {m.criteriaAssessment.criteria} criteria: seeded ground
                    truth not proven intact
                  </>
                ) : m.criteriaAssessment.notMet === 0 ? (
                  <>
                    <Badge tone="pass">all met</Badge>{" "}
                    {m.criteriaAssessment.met} of{" "}
                    {m.criteriaAssessment.criteria} pre-registered criteria met
                  </>
                ) : (
                  <>
                    <Badge tone="fail">not met</Badge>{" "}
                    {m.criteriaAssessment.notMet} of{" "}
                    {m.criteriaAssessment.criteria} pre-registered criteria not
                    met:{" "}
                    <code className="font-mono">
                      {m.criteriaAssessment.notMetIds.join(", ")}
                    </code>
                  </>
                )}
              </Field>
              <Field label="Result hash">
                <Hash value={m.resultHash} what="result hash" />
              </Field>
              <Field
                label={
                  <>
                    Configuration fingerprint{" "}
                    <HelpTip
                      term="fingerprint"
                      label="a configuration fingerprint"
                    />
                  </>
                }
              >
                <Hash
                  value={m.configurationFingerprint}
                  what="configuration fingerprint"
                />{" "}
                <span className="text-muted">
                  ({m.configurationComponents.length} components)
                </span>{" "}
                <Link to="/runs/compare" search={{ a: d.run.runId }}>
                  Compare with another run
                </Link>
              </Field>
              <Field label="Time-stamp authority">{m.tsa}</Field>
              <Field label="Schema">
                <code className="font-mono">{m.schema}</code>
              </Field>
            </Fields>
            {m.seedCheck !== null && !m.seedCheck.complete ? (
              <div
                role="note"
                className="rounded border border-border-strong p-3 text-sm"
              >
                <p className="mb-1 font-semibold">
                  Seeded ground truth not proven intact (SEED_INCOMPLETE): this
                  run gives no PASS or FAIL and does not change drift state.
                </p>
                {m.seedCheck.missing.length > 0 ? (
                  <p>
                    Not read back:{" "}
                    <code className="font-mono">
                      {m.seedCheck.missing.join(", ")}
                    </code>
                  </p>
                ) : null}
                {m.seedCheck.mismatched.length > 0 ? (
                  <p>
                    Read back with a different identity:{" "}
                    <code className="font-mono">
                      {m.seedCheck.mismatched.join(", ")}
                    </code>
                  </p>
                ) : null}
              </div>
            ) : null}
            <TableRegion label="Item counts">
              <table className="w-full border-collapse">
                <caption className="sr-only">
                  Item and request counts from the signed manifest
                </caption>
                <thead>
                  <tr>
                    <th scope="col" className={thNum}>
                      Expected items
                    </th>
                    <th scope="col" className={thNum}>
                      Collected items
                    </th>
                    <th scope="col" className={thNum}>
                      Matched items
                    </th>
                    <th scope="col" className={thNum}>
                      Requests
                    </th>
                    <th scope="col" className={thNum}>
                      Captures
                    </th>
                  </tr>
                </thead>
                <tbody>
                  <tr>
                    <td className={tdNum}>{m.counts.expectedItems}</td>
                    <td className={tdNum}>{m.counts.collectedItems}</td>
                    <td className={tdNum}>{m.counts.matchedItems}</td>
                    <td className={tdNum}>{m.counts.requests}</td>
                    <td className={tdNum}>{m.counts.captures}</td>
                  </tr>
                </tbody>
              </table>
            </TableRegion>
            {m.dualPath !== null ? <DualPathResults dp={m.dualPath} /> : null}
            {m.findingsByRule.length > 0 ? (
              <TableRegion label="Findings by rule">
                <table className="w-full border-collapse">
                  <caption className="sr-only">
                    Findings by reconciliation rule
                  </caption>
                  <thead>
                    <tr>
                      <th scope="col" className={th}>
                        Rule
                      </th>
                      <th scope="col" className={thNum}>
                        Findings
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {m.findingsByRule.map((f) => (
                      <tr key={f.rule}>
                        <th
                          scope="row"
                          className={`${td} text-left font-mono font-normal`}
                        >
                          {f.rule}
                        </th>
                        <td className={tdNum}>{f.count}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </TableRegion>
            ) : (
              <p className="text-sm text-muted">No findings by rule.</p>
            )}
            {m.wording ? (
              <blockquote className="border-l-4 border-border-strong pl-3 text-sm">
                <p className="mb-1 text-xs font-semibold text-muted">
                  Statement in the signed manifest
                </p>
                {m.wording}
              </blockquote>
            ) : null}
          </div>
        )}
      </Section>
      <LedgerPanel ledger={d.ledger} compact />
    </>
  );
}

export function RunPage() {
  const { runId } = route.useParams();
  const run = useQuery(runQuery(runId));
  return (
    <>
      <p className="mb-2 text-sm">
        <Link to="/runs">All runs</Link>
      </p>
      <PageHeader
        title={
          <>
            Run <span className="font-mono text-xl break-all">{runId}</span>
          </>
        }
        summary="This run's verdict, findings, verifier checks and downloads."
        actions={
          <CopyButton
            value={runId}
            what="run ID"
            className="h-8 w-8 border border-border-strong"
          />
        }
      >
        The ledger&apos;s record of this run, a summary of its signed manifest,
        and the offline verifier&apos;s checks, computed by the server on this
        request.
      </PageHeader>
      <QueryView query={run} label="the run">
        {(d) => <RunBody d={d} />}
      </QueryView>
    </>
  );
}
