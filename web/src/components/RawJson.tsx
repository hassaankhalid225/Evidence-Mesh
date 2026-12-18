// Raw provider JSON of one affected item, before and after (PRD F-WEB-02, FR-WEB-02), from
// GET /api/v1/drift/issues/raw. Loaded only when the reader asks for it (each side re-verifies a
// run pack on the server). The JSON is the provider's exact bytes, shown as text: React escapes
// it, it is never parsed into markup, and the indented view changes whitespace only
// (lib/jsonindent). The download saves the exact bytes, whose SHA-256 the table shows.
import { useQuery } from "@tanstack/react-query";
import { useId, useState } from "react";
import type { RawItem, RawItemQuery } from "../api/client";
import { rawItemQuery } from "../api/queries";
import { downloadText } from "../lib/csv";
import { diffLines, sideBySide } from "../lib/diff";
import { indentJson } from "../lib/jsonindent";
import { plural } from "../lib/format";
import { Hash } from "./Hash";
import { diffCounts, LineDiffTable } from "./LineDiff";
import { secondaryButtonClass, TableRegion, td, tdNum, th, thNum } from "./Page";
import { QueryView } from "./QueryView";
import { Time } from "./Time";
import { DownloadIcon } from "./icons";

type Side = "before" | "after";

const stateText: Record<RawItem["state"], string> = {
  located: "shown below",
  "no-run": "no baseline run",
  "pack-unusable": "the run's pack cannot be used",
  "no-item": "no collected item",
  "no-capture": "no raw capture recorded",
  "capture-unreadable": "the capture could not be read as verified",
  "capture-not-json": "the captured page is not searchable JSON",
  "not-located": "the item's ID is not in the captured page",
  "too-large": "over the server's inline size limit",
  "not-utf8": "not valid UTF-8 text",
};

const sideName: Record<Side, string> = { before: "Before (baseline run)", after: "After (first run that saw it)" };

function lines(raw: string): string[] {
  return indentJson(raw).split("\n");
}

/** The request metadata row and the item's location, one row per side. */
function RequestRows({ items, name }: { items: [Side, RawItem][]; name: string }) {
  return (
    <TableRegion label={`Raw requests of item ${name}`}>
      <table className="w-full border-collapse">
        <caption className="sr-only">
          The recorded request whose captured page holds item {name}, and where the item sits in that page, for each
          side
        </caption>
        <thead>
          <tr>
            <th scope="col" className={th}>
              Side
            </th>
            <th scope="col" className={th}>
              Raw JSON
            </th>
            <th scope="col" className={th}>
              Method and path template
            </th>
            <th scope="col" className={thNum}>
              Status
            </th>
            <th scope="col" className={thNum}>
              Page
            </th>
            <th scope="col" className={th}>
              Page token (SHA-256)
            </th>
            <th scope="col" className={th}>
              Started
            </th>
            <th scope="col" className={th}>
              Location in the page
            </th>
          </tr>
        </thead>
        <tbody>
          {items.map(([side, ri]) => {
            const r = ri.request;
            return (
              <tr key={side}>
                <th scope="row" className={`${td} text-left font-normal`}>
                  {sideName[side]}
                  {ri.run ? <div className="font-mono text-xs break-all text-muted">{ri.run.runId}</div> : null}
                </th>
                <td className={`${td} text-xs`}>
                  {stateText[ri.state]}
                  {ri.state !== "located" ? <div className="text-muted">{ri.detail}</div> : null}
                </td>
                <td className={`${td} font-mono text-xs break-all`}>
                  {r ? (
                    <>
                      {r.method} {r.pathTemplate ?? <span className="font-sans text-muted">(no allow-list entry)</span>}
                    </>
                  ) : (
                    <span className="font-sans text-muted">none</span>
                  )}
                </td>
                <td className={tdNum}>{r ? r.status : ""}</td>
                <td className={tdNum}>{r ? r.page : ""}</td>
                <td className={`${td} text-xs`}>
                  {r?.pageTokenSha256 ? (
                    <>
                      <span className="font-mono">{r.pageTokenParam}</span>{" "}
                      <Hash value={r.pageTokenSha256} what={`${side} page token SHA-256`} />
                    </>
                  ) : (
                    <span className="text-muted">none (first page)</span>
                  )}
                </td>
                <td className={`${td} text-xs`}>{r ? <Time iso={r.startedAt} /> : ""}</td>
                <td className={`${td} text-xs`}>
                  {ri.location ? (
                    <>
                      <code className="font-mono break-all">{ri.location.pointer || "(the whole page)"}</code>
                      <div className="text-muted">
                        by &ldquo;{ri.location.matchedBy}&rdquo;
                        {ri.location.matches > 1 ? `, ${ri.location.matches} objects carry this ID (first shown)` : ""}
                      </div>
                    </>
                  ) : (
                    <span className="text-muted">not located</span>
                  )}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </TableRegion>
  );
}

/** One side's raw JSON as text, in a labelled, focusable region (it can be wide). */
function RawText({ raw, label }: { raw: string; label: string }) {
  return (
    <div
      role="region"
      aria-label={label}
      tabIndex={0}
      className="max-h-[32rem] overflow-auto rounded-lg border border-border bg-surface p-3"
    >
      <pre className="font-mono text-xs whitespace-pre">{indentJson(raw)}</pre>
    </div>
  );
}

function fileSafe(s: string): string {
  return s.replace(/[^A-Za-z0-9_-]+/g, "-").slice(0, 80);
}

function RawBody({ before, after, name }: { before: RawItem; after: RawItem; name: string }) {
  const items: [Side, RawItem][] = [
    ["before", before],
    ["after", after],
  ];
  const located = items.flatMap(([side, ri]) => (ri.raw !== null ? [[side, ri, ri.raw] as const] : []));
  const rows = before.raw !== null && after.raw !== null ? sideBySide(diffLines(lines(before.raw), lines(after.raw))) : [];
  const both = rows.length > 0;
  const { removed, added } = diffCounts(rows);
  return (
    <div className="space-y-3">
      <RequestRows items={items} name={name} />
      {located.length > 0 ? (
        <div className="flex flex-wrap gap-2">
          {located.map(([side, ri, raw]) => (
            <button
              key={side}
              type="button"
              className={secondaryButtonClass}
              onClick={() =>
                downloadText(
                  `raw-${side}-${fileSafe(ri.providerId || name)}.json`,
                  raw,
                  "application/json;charset=utf-8",
                  false,
                )
              }
            >
              <DownloadIcon />
              Download raw JSON ({side})
            </button>
          ))}
        </div>
      ) : null}
      {located.map(([side, ri]) => (
        <p key={side} className="text-xs text-muted">
          {sideName[side]}: {plural(ri.rawBytes, "byte")} from the page{" "}
          <Hash value={ri.capture?.sha256 ?? ""} what={`${side} capture SHA-256`} copy={false} />, item SHA-256{" "}
          <Hash value={ri.rawSha256} what={`${side} raw JSON SHA-256`} />
        </p>
      ))}
      {both ? (
        <>
          <p className="text-sm">
            {removed === 0 && added === 0
              ? "The two raw objects are identical apart from layout."
              : `${plural(removed, "line")} removed, ${plural(added, "line")} added (marked - and +), after indenting both the same way.`}
          </p>
          <LineDiffTable
            label={`Raw JSON before and after of item ${name}`}
            caption={<>Raw provider JSON of item {name}: before and after, indented, line by line</>}
            left={<>Before: raw JSON</>}
            right={<>After: raw JSON</>}
            rows={rows}
          />
        </>
      ) : (
        located.map(([side, , raw]) => <RawText key={side} raw={raw} label={`Raw JSON ${side} of item ${name}`} />)
      )}
    </div>
  );
}

function RawLoaded({ base, name }: { base: Omit<RawItemQuery, "side">; name: string }) {
  const before = useQuery(rawItemQuery({ ...base, side: "before" }));
  const after = useQuery(rawItemQuery({ ...base, side: "after" }));
  // One view over both answers: an error of either is shown, as QueryView shows one query's.
  const both = {
    isError: before.isError || after.isError,
    error: before.error ?? after.error,
    data: before.data && after.data ? { before: before.data, after: after.data } : undefined,
    isFetchedAfterMount: before.isFetchedAfterMount && after.isFetchedAfterMount,
    refetch: () => Promise.all([before.refetch(), after.refetch()]),
    isFetching: before.isFetching || after.isFetching,
  };
  return (
    <QueryView query={both} label="the raw provider JSON">
      {(d) => <RawBody before={d.before} after={d.after} name={name} />}
    </QueryView>
  );
}

/**
 * The raw JSON of one affected item, behind a disclosure button. providerId is given only for an
 * item that matches no fixture item (the signature has no key).
 */
export function RawJson({
  stream,
  signature,
  providerId,
  name,
}: {
  stream: string;
  signature: string;
  providerId?: string | undefined;
  name: string;
}) {
  const [open, setOpen] = useState(false);
  const panel = useId();
  const base: Omit<RawItemQuery, "side"> = providerId ? { stream, signature, providerId } : { stream, signature };
  return (
    <div className="space-y-2">
      <button
        type="button"
        className={secondaryButtonClass}
        aria-expanded={open}
        aria-controls={panel}
        onClick={() => setOpen(!open)}
      >
        {open ? "Hide raw provider JSON" : "Show raw provider JSON"}
      </button>
      <div id={panel} hidden={!open} className="space-y-2">
        {open ? (
          <>
            <p className="max-w-3xl text-sm text-muted">
              The provider&apos;s own response bytes for this item, cut from the page the collector stored (found by
              the item&apos;s ID), as text. Only the layout is changed for reading; the download is the exact bytes.
              Raw differences are not test results by themselves: the findings above are.
            </p>
            <RawLoaded base={base} name={name} />
          </>
        ) : null}
      </div>
    </div>
  );
}
