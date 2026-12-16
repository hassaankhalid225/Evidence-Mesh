// Deterministic formatting: timestamps are always shown in UTC with an explicit zone, so two
// people looking at the same record see the same text regardless of their locale.

const pad = (n: number, w = 2) => String(n).padStart(w, "0");

/** "2026-12-01 09:00:02 UTC"; the input unchanged when it is not a valid date. */
export function formatUTC(iso: string | null | undefined): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return (
    `${pad(d.getUTCFullYear(), 4)}-${pad(d.getUTCMonth() + 1)}-${pad(d.getUTCDate())} ` +
    `${pad(d.getUTCHours())}:${pad(d.getUTCMinutes())}:${pad(d.getUTCSeconds())} UTC`
  );
}

/** The browser's IANA time zone ("Asia/Karachi"); "UTC" when it cannot be read. */
export function browserTimeZone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  } catch {
    return "UTC";
  }
}

/**
 * "2026-12-01 14:00:02 UTC+05:00" in the given IANA time zone (the browser's by default): the
 * same fixed format as formatUTC, with the zone's offset at that instant written out, so a local
 * time is never ambiguous. The input unchanged when it is not a valid date.
 */
export function formatLocal(iso: string | null | undefined, timeZone = browserTimeZone()): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  let parts: Intl.DateTimeFormatPart[];
  try {
    parts = new Intl.DateTimeFormat("en-GB", {
      timeZone,
      year: "numeric",
      month: "2-digit",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit",
      second: "2-digit",
      hourCycle: "h23",
      timeZoneName: "longOffset",
    }).formatToParts(d);
  } catch {
    return formatUTC(iso);
  }
  const get = (t: Intl.DateTimeFormatPartTypes) => parts.find((p) => p.type === t)?.value ?? "";
  const zone = get("timeZoneName").replace(/^GMT/, "UTC");
  return `${get("year")}-${get("month")}-${get("day")} ${get("hour")}:${get("minute")}:${get("second")} ${
    zone === "UTC" ? "UTC+00:00" : zone
  }`;
}

/** The offset of a time zone now, as "UTC+05:00". */
export function zoneOffsetNow(timeZone = browserTimeZone(), nowMs = Date.now()): string {
  return formatLocal(new Date(nowMs).toISOString(), timeZone).split(" ")[2] ?? "UTC+00:00";
}

export interface StreamParts {
  provider: string;
  evidenceType: string;
  fixture: string;
  recipe: string;
}

/** Splits "provider/evidenceType/fixture/recipe"; null when the stream has another shape. */
export function splitStream(stream: string): StreamParts | null {
  const parts = stream.split("/");
  if (parts.length !== 4 || parts.some((p) => p === "")) return null;
  const [provider, evidenceType, fixture, recipe] = parts as [string, string, string, string];
  return { provider, evidenceType, fixture, recipe };
}

/** Returns the URL when it is an absolute http(s) URL, else null (blocks javascript: and data:). */
export function safeHttpUrl(raw: string | undefined): string | null {
  if (!raw) return null;
  try {
    const u = new URL(raw);
    return u.protocol === "https:" || u.protocol === "http:" ? u.href : null;
  } catch {
    return null;
  }
}

export function plural(n: number, one: string, many = `${one}s`): string {
  return `${n} ${n === 1 ? one : many}`;
}

/**
 * How long ago an RFC 3339 time was, at nowMs, in the two largest whole units ("3 days 4 hours",
 * "25 minutes"). "" when the time is not valid; "less than a minute" for future or very recent
 * times (clocks differ; never a negative age).
 */
export function formatAge(iso: string | null | undefined, nowMs: number): string {
  if (!iso) return "";
  const t = new Date(iso).getTime();
  if (Number.isNaN(t)) return "";
  const s = Math.floor((nowMs - t) / 1000);
  if (s < 60) return "less than a minute";
  const counts: [number, string][] = [
    [Math.floor(s / 86400), "day"],
    [Math.floor((s % 86400) / 3600), "hour"],
    [Math.floor((s % 3600) / 60), "minute"],
  ];
  const first = counts.findIndex(([n]) => n > 0);
  const parts = counts.slice(first, first + 2).filter(([n]) => n > 0);
  return parts.map(([n, name]) => plural(n, name)).join(" ");
}

/** A wait in milliseconds as text: "750 ms", "1.5 s", "2 s". Deterministic, no locale. */
export function formatWait(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) return "";
  if (ms < 1000) return `${Math.round(ms)} ms`;
  const s = Math.round(ms / 100) / 10;
  return `${Number.isInteger(s) ? s.toFixed(0) : s.toFixed(1)} s`;
}

/** A run ID as the ledger records it: "run_" and 32 lowercase hexadecimal digits. */
export function isRunId(s: string | undefined): s is string {
  return s !== undefined && /^run_[0-9a-f]{32}$/.test(s);
}
