// A small, deterministic line diff for showing two JSON records side by side. It only displays
// differences; it never decides anything (test results come from the server's rules).

/** JSON with object keys sorted (UTF-16 code unit order) and two-space indentation. */
export function canonicalJSON(value: unknown): string {
  const sortKeys = (v: unknown): unknown => {
    if (Array.isArray(v)) return v.map(sortKeys);
    if (v !== null && typeof v === "object") {
      const o = v as Record<string, unknown>;
      const out: Record<string, unknown> = {};
      for (const k of Object.keys(o).sort()) out[k] = sortKeys(o[k]);
      return out;
    }
    return v;
  };
  return JSON.stringify(sortKeys(value), null, 2) ?? "null";
}

export type DiffKind = "same" | "del" | "add";

export interface DiffOp {
  kind: DiffKind;
  text: string;
}

/** Above this many cells the LCS table is not built: the middle is shown as removed, then added. */
const MAX_CELLS = 4_000_000;

/**
 * Line diff from a to b: a longest common subsequence of lines, so unchanged lines stay aligned.
 * Ties are broken the same way every time (removals before additions), so equal inputs always
 * give the same output.
 */
export function diffLines(a: readonly string[], b: readonly string[]): DiffOp[] {
  let start = 0;
  while (start < a.length && start < b.length && a[start] === b[start]) start++;
  let endA = a.length;
  let endB = b.length;
  while (endA > start && endB > start && a[endA - 1] === b[endB - 1]) {
    endA--;
    endB--;
  }
  const ops: DiffOp[] = [];
  for (let i = 0; i < start; i++) ops.push({ kind: "same", text: a[i] as string });
  const ma = a.slice(start, endA);
  const mb = b.slice(start, endB);
  const n = ma.length;
  const m = mb.length;
  if (n * m > MAX_CELLS) {
    for (const t of ma) ops.push({ kind: "del", text: t });
    for (const t of mb) ops.push({ kind: "add", text: t });
  } else {
    // lcs[i][j] = length of the LCS of ma[i:] and mb[j:], stored row-major.
    const w = m + 1;
    const lcs = new Uint32Array((n + 1) * w);
    for (let i = n - 1; i >= 0; i--) {
      for (let j = m - 1; j >= 0; j--) {
        lcs[i * w + j] =
          ma[i] === mb[j]
            ? (lcs[(i + 1) * w + j + 1] as number) + 1
            : Math.max(lcs[(i + 1) * w + j] as number, lcs[i * w + j + 1] as number);
      }
    }
    let i = 0;
    let j = 0;
    while (i < n && j < m) {
      if (ma[i] === mb[j]) {
        ops.push({ kind: "same", text: ma[i] as string });
        i++;
        j++;
      } else if ((lcs[(i + 1) * w + j] as number) >= (lcs[i * w + j + 1] as number)) {
        ops.push({ kind: "del", text: ma[i] as string });
        i++;
      } else {
        ops.push({ kind: "add", text: mb[j] as string });
        j++;
      }
    }
    for (; i < n; i++) ops.push({ kind: "del", text: ma[i] as string });
    for (; j < m; j++) ops.push({ kind: "add", text: mb[j] as string });
  }
  for (let i = endA; i < a.length; i++) ops.push({ kind: "same", text: a[i] as string });
  return ops;
}

export interface DiffCell {
  /** 1-based line number on its side. */
  line: number;
  text: string;
  kind: DiffKind;
}

/** One row of a side-by-side view; a null side has no line in that row. */
export interface DiffRow {
  left: DiffCell | null;
  right: DiffCell | null;
}

/**
 * Lays a diff out in two columns: unchanged lines side by side, and each block of removed lines
 * next to the block of added lines that replaced it (row by row; the longer block continues
 * with an empty cell on the other side).
 */
export function sideBySide(ops: readonly DiffOp[]): DiffRow[] {
  const rows: DiffRow[] = [];
  let la = 0;
  let lb = 0;
  let k = 0;
  while (k < ops.length) {
    const op = ops[k] as DiffOp;
    if (op.kind === "same") {
      rows.push({
        left: { line: ++la, text: op.text, kind: "same" },
        right: { line: ++lb, text: op.text, kind: "same" },
      });
      k++;
      continue;
    }
    const dels: string[] = [];
    const adds: string[] = [];
    while (k < ops.length && (ops[k] as DiffOp).kind !== "same") {
      const o = ops[k] as DiffOp;
      (o.kind === "del" ? dels : adds).push(o.text);
      k++;
    }
    for (let r = 0; r < Math.max(dels.length, adds.length); r++) {
      const d = dels[r];
      const a = adds[r];
      rows.push({
        left: d === undefined ? null : { line: ++la, text: d, kind: "del" },
        right: a === undefined ? null : { line: ++lb, text: a, kind: "add" },
      });
    }
  }
  return rows;
}

/** Lines of a value's canonical JSON; no lines for null or undefined (no record on that side). */
export function jsonLines(value: unknown): string[] {
  return value === null || value === undefined ? [] : canonicalJSON(value).split("\n");
}
