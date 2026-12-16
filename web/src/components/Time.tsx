import { formatLocal, formatUTC } from "../lib/format";
import { usePrefs } from "../lib/prefs";

/**
 * A timestamp in UTC (the default) or in the browser's time zone (Settings → Time display),
 * always with an explicit zone; the other form is in the tooltip and the machine-readable value
 * in dateTime.
 */
export function Time({ iso }: { iso: string | null | undefined }) {
  const { time } = usePrefs();
  if (!iso) return <span className="text-muted">none</span>;
  const local = time === "local";
  return (
    <time dateTime={iso} title={local ? formatUTC(iso) : undefined} className="whitespace-nowrap tabular-nums">
      {local ? formatLocal(iso) : formatUTC(iso)}
    </time>
  );
}
