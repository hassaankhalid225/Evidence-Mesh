import type { LedgerState } from "../api/client";
import { Badge } from "./Badge";
import { Hash } from "./Hash";

/** Which verified ledger a response was computed from (every ledger-backed response says so). */
export function LedgerPanel({ ledger, compact = false }: { ledger: LedgerState; compact?: boolean }) {
  if (compact) {
    return (
      <p className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted">
        <Badge tone="pass">Ledger verified</Badge>
        <span>{ledger.entries} entries</span>
        <span className="min-w-0">
          head <Hash value={ledger.headHash} empty="(empty ledger)" what="ledger head hash" />
        </span>
      </p>
    );
  }
  return (
    <section aria-labelledby="ledger-heading" className="rounded-lg border border-border bg-bg p-5 shadow-card">
      <div className="mb-3 flex flex-wrap items-center gap-3">
        <h2 id="ledger-heading" className="text-base font-semibold text-fg">
          Drift ledger
        </h2>
        <Badge tone="pass">Verified on this request</Badge>
      </div>
      <dl className="grid gap-x-6 gap-y-2.5 text-sm sm:grid-cols-[max-content_1fr] [&>dt]:font-medium [&>dt]:text-muted">
        <dt>Entries</dt>
        <dd className="tabular-nums">{ledger.entries}</dd>
        <dt>Head hash</dt>
        <dd>
          <Hash value={ledger.headHash} empty="(empty ledger)" what="ledger head hash" />
        </dd>
        <dt>File SHA-256</dt>
        <dd>
          <Hash value={ledger.sha256} what="ledger SHA-256" />
        </dd>
        <dt>Drift policy</dt>
        <dd>
          confirmed when present in {ledger.policy.confirmations} consecutive runs; flaky when presence flips at least{" "}
          {ledger.policy.flakyFlips} times within the last {ledger.policy.flakyWindow} conclusive runs
        </dd>
      </dl>
    </section>
  );
}
