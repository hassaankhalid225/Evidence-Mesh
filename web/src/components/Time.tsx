import { formatUTC } from "../lib/format";

/** A timestamp shown in UTC, with the machine-readable value kept in dateTime. */
export function Time({ iso }: { iso: string | null | undefined }) {
  if (!iso) return <span className="text-muted">none</span>;
  return (
    <time dateTime={iso} className="whitespace-nowrap tabular-nums">
      {formatUTC(iso)}
    </time>
  );
}
