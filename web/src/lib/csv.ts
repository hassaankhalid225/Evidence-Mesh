// CSV export of the rows on screen (RFC 4180: comma-separated, CRLF line ends, fields with a
// comma, quote or line break quoted, quotes doubled). A field that a spreadsheet would run as a
// formula (starting with =, +, -, @, tab or carriage return) is prefixed with an apostrophe, so
// an exported provider string can never execute in the reader's spreadsheet (CSV injection).

const FORMULA = /^[=+\-@\t\r]/;

export function csvField(v: string | number | boolean | null | undefined): string {
  if (v === null || v === undefined) return "";
  let s = String(v);
  if (typeof v === "string" && FORMULA.test(s)) s = `'${s}`;
  return /[",\r\n]/.test(s) ? `"${s.replaceAll('"', '""')}"` : s;
}

export function toCsv(header: string[], rows: (string | number | boolean | null | undefined)[][]): string {
  return [header, ...rows].map((r) => r.map(csvField).join(",")).join("\r\n") + "\r\n";
}

/** "runs-20261216-171149.csv": the table name and the UTC time of the export. */
export function csvFileName(name: string, now = new Date()): string {
  const iso = now.toISOString(); // 2026-12-16T17:11:49.123Z
  const stamp = `${iso.slice(0, 10).replaceAll("-", "")}-${iso.slice(11, 19).replaceAll(":", "")}`;
  return `${name.replace(/[^A-Za-z0-9_-]+/g, "-")}-${stamp}.csv`;
}

/** Saves text as a file through a temporary link (no server round trip). */
export function downloadText(fileName: string, text: string, type = "text/csv;charset=utf-8", bom = true): void {
  // A byte order mark so spreadsheet programs read UTF-8; left out for files whose exact bytes
  // matter (raw provider JSON, whose SHA-256 the page shows).
  const blob = new Blob(bom ? ["\uFEFF", text] : [text], { type });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = fileName;
  a.rel = "noopener";
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 10_000);
}
