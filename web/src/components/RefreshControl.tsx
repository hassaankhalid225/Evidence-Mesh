// Refresh the data on screen, see when it was last answered, and optionally refresh it on an
// interval the user picks (Off by default; Settings or the select here). Refreshing asks the server
// again: every figure on screen stays one the server verified on a request.
import { useIsFetching, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { formatLocal, formatUTC } from "../lib/format";
import { REFRESH_INTERVALS, setPrefs, usePrefs, type RefreshInterval } from "../lib/prefs";
import { RefreshIcon } from "./icons";
import { toolButtonClass } from "./Page";

export const intervalLabel = (s: RefreshInterval) =>
  s === 0 ? "Off" : s < 60 ? `Every ${s} s` : `Every ${s / 60} min`;

/** Time of the most recent successful answer of any query (ms), updated as answers arrive. */
function useLastAnswer(): number | null {
  const client = useQueryClient();
  const [last, setLast] = useState<number | null>(null);
  useEffect(
    () =>
      client.getQueryCache().subscribe((e) => {
        if (e.type === "updated" && e.action.type === "success" && e.query.queryKey[0] !== "health") {
          setLast(e.query.state.dataUpdatedAt || Date.now());
        }
      }),
    [client],
  );
  return last;
}

export function RefreshControl() {
  const client = useQueryClient();
  const prefs = usePrefs();
  const fetching = useIsFetching() > 0;
  const last = useLastAnswer();
  const refresh = () => void client.refetchQueries({ type: "active" });

  useEffect(() => {
    if (prefs.autoRefresh === 0) return;
    const id = window.setInterval(() => {
      if (document.visibilityState === "visible") void client.refetchQueries({ type: "active" });
    }, prefs.autoRefresh * 1000);
    return () => window.clearInterval(id);
  }, [prefs.autoRefresh, client]);

  const lastText = last
    ? (prefs.time === "local"
        ? formatLocal(new Date(last).toISOString())
        : formatUTC(new Date(last).toISOString())
      ).slice(11)
    : null;

  return (
    <div className="flex items-center gap-2">
      <button
        type="button"
        onClick={refresh}
        className={toolButtonClass}
        aria-label={fetching ? "Refreshing data" : "Refresh data"}
        title="Refresh data (r)"
      >
        <RefreshIcon className={`h-4 w-4 ${fetching ? "motion-safe:animate-spin" : ""}`} />
        <span className="hidden xl:inline">Refresh</span>
      </button>
      <span className="hidden text-xs whitespace-nowrap text-muted lg:inline" aria-live="off">
        {lastText ? <>Updated {lastText}</> : "Not loaded yet"}
      </span>
      <div className="hidden items-center md:flex">
        <select
          aria-label="Auto-refresh"
          value={prefs.autoRefresh}
          onChange={(e) => setPrefs({ autoRefresh: Number(e.target.value) as RefreshInterval })}
          className="min-h-8 rounded-md border border-border-strong bg-bg px-1.5 py-1 text-xs text-fg"
        >
          {REFRESH_INTERVALS.map((s) => (
            <option key={s} value={s}>
              {s === 0 ? "Auto-refresh off" : `Auto: ${intervalLabel(s).toLowerCase()}`}
            </option>
          ))}
        </select>
      </div>
    </div>
  );
}
