// A side-by-side line diff table (rows from lib/diff.ts sideBySide). Removed and added lines carry
// a "-" / "+" marker and a screen-reader word as well as their colour (WCAG 1.4.1).
import type { ReactNode } from "react";
import type { DiffCell, DiffRow } from "../lib/diff";
import { TableRegion, th, thNum } from "./Page";

const marker: Record<DiffCell["kind"], string> = { same: " ", del: "-", add: "+" };
const srMarker: Record<DiffCell["kind"], string> = { same: "", del: "removed:", add: "added:" };
const cellTone: Record<DiffCell["kind"], string> = {
  same: "",
  del: "bg-fail-bg text-fail-fg",
  add: "bg-pass-bg text-pass-fg",
};

function DiffSide({ cell }: { cell: DiffCell | null }) {
  if (!cell) {
    return (
      <>
        <td className="border-b border-border px-2 align-top" />
        <td className="border-b border-border px-2 align-top" />
      </>
    );
  }
  return (
    <>
      <td className="border-b border-border px-2 text-right align-top text-xs text-muted tabular-nums select-none">
        {cell.line}
      </td>
      <td
        className={`border-b border-border px-2 align-top font-mono text-xs whitespace-pre-wrap break-all ${cellTone[cell.kind]}`}
      >
        <span aria-hidden="true" className="select-none">
          {marker[cell.kind]}{" "}
        </span>
        {srMarker[cell.kind] ? <span className="sr-only">{srMarker[cell.kind]}</span> : null}
        {cell.text}
      </td>
    </>
  );
}

/** Counts of removed (left) and added (right) lines. */
export function diffCounts(rows: readonly DiffRow[]): { removed: number; added: number } {
  return {
    removed: rows.filter((r) => r.left?.kind === "del").length,
    added: rows.filter((r) => r.right?.kind === "add").length,
  };
}

export function LineDiffTable({
  label,
  caption,
  left,
  right,
  rows,
}: {
  /** Accessible name of the scrollable region (" (table)" is appended). */
  label: string;
  /** Screen-reader caption of the table. */
  caption: ReactNode;
  /** Column headings of the two sides. */
  left: ReactNode;
  right: ReactNode;
  rows: readonly DiffRow[];
}) {
  return (
    <TableRegion label={label}>
      <table className="w-full border-collapse">
        <caption className="sr-only">{caption}</caption>
        <thead>
          <tr>
            <th scope="col" className={thNum}>
              Line
            </th>
            <th scope="col" className={th}>
              {left}
            </th>
            <th scope="col" className={thNum}>
              Line
            </th>
            <th scope="col" className={th}>
              {right}
            </th>
          </tr>
        </thead>
        <tbody>
          {rows.map((r, k) => (
            <tr key={k}>
              <DiffSide cell={r.left} />
              <DiffSide cell={r.right} />
            </tr>
          ))}
        </tbody>
      </table>
    </TableRegion>
  );
}
