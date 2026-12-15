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
