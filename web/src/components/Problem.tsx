// Shows an API error (RFC 9457 problem document) clearly. Every error replaces the page's data:
// nothing from an earlier response is shown next to it.
import type { ReactNode } from "react";
import { ApiError } from "../api/client";
import { loginUrl } from "../lib/auth";
import { FailIcon, InfoIcon, ShieldOffIcon, WarnIcon } from "./icons";

interface Explanation {
  heading: string;
  body: ReactNode;
  tone: "fail" | "warn" | "info";
  /** Integrity failures are announced immediately (role="alert") and shown prominently. */
  integrity?: boolean;
}

function explain(err: ApiError): Explanation {
  switch (err.problemName) {
    case "ledger-unverified":
      return {
        heading: "The drift ledger does not verify. No data is shown.",
        tone: "fail",
        integrity: true,
        body: (
          <>
            <p>
              The server checks the whole ledger (hash chain, sequence, policy and replay) on every request. It failed,
              so the server serves <strong>no ledger data at all</strong>, and this app shows none either: no earlier or
              cached results are displayed.
            </p>
            <p>
              Ask the operator to compare the store&apos;s <code className="font-mono">ledger.jsonl</code> with a
              published ledger head or a backup, and to run <code className="font-mono">emctl drift --ledger</code> for
              the full error.
            </p>
          </>
        ),
      };
    case "watch-log-unverified":
      return {
        heading: "The provider change log does not verify. No entries are shown.",
        tone: "fail",
        integrity: true,
        body: (
          <p>
            The change watcher&apos;s hash-chained log failed verification on this request, so the server serves no
            change entries, and none are shown here.
          </p>
        ),
      };
    case "heads-unverified":
      return {
        heading: "The published ledger heads do not verify.",
        tone: "fail",
        integrity: true,
        body: (
          <p>
            A line of the store&apos;s heads file has an invalid signature or time-stamp, so no heads are shown and the
            ledger cannot be compared with what was published.
          </p>
        ),
      };
    case "trust-unavailable":
      return {
        heading: "Trust material is unavailable.",
        tone: "fail",
        integrity: true,
        body: (
          <p>
            A trust file (publisher key, TSA root or key history) is missing, unreadable or invalid. The server does not
            fall back silently to less independent trust, so this result is not served.
          </p>
        ),
      };
    case "ledger-changed":
      return {
        heading: "The ledger changed while this list was being loaded.",
        tone: "warn",
        body: (
          <p>
            The next page was asked for with a position in the ledger that the server no longer serves in the same form
            (the ledger was replaced or rebuilt, or, for drift issues, new runs were recorded). To show no mix of two
            ledger states, the pages loaded so far are not shown. Load the list again from the first page.
          </p>
        ),
      };
    case "pack-not-verified":
      return {
        heading: "The run pack does not verify.",
        tone: "fail",
        integrity: true,
        body: <p>The pack is missing, does not match the manifest hash in the ledger, or fails verification.</p>,
      };
    case "unauthenticated":
      return {
        heading: "Sign-in required.",
        tone: "info",
        body: (
          <p>
            This server requires you to sign in. If you were not taken to the sign-in page,{" "}
            <a href={loginUrl()}>sign in here</a>.
          </p>
        ),
      };
    case "forbidden":
      return {
        heading: "You do not have access to this.",
        tone: "info",
        body: (
          <p>
            You are signed in, but your role on this server does not allow this. The detail below says which permission
            is missing; ask the server&apos;s operator if you need it.
          </p>
        ),
      };
    case "not-found":
      return { heading: "Not found.", tone: "info", body: <p>The API has no such resource.</p> };
    case "bad-request":
      return { heading: "The request was refused.", tone: "warn", body: <p>A filter or parameter is not valid.</p> };
    case "busy":
      return { heading: "The server is busy.", tone: "warn", body: <p>Try again in a moment.</p> };
    case "csrf-refused":
      return {
        heading: "The change was refused as a possible cross-site request.",
        tone: "warn",
        body: (
          <p>
            Changes must come from this server&apos;s own pages with your session&apos;s security token. Reload the page
            and try again; if it keeps happening, sign in again.
          </p>
        ),
      };
    case "not-configured":
      return { heading: "Not set up on this server.", tone: "info", body: <p>The operator has not enabled this feature.</p> };
    case "conflict":
      return { heading: "That conflicts with what is stored.", tone: "warn", body: <p>Nothing was changed.</p> };
    case "immutable":
      return {
        heading: "That version is already registered with other content.",
        tone: "warn",
        body: <p>A registered fixture set version cannot change. Register the changed set under a new version.</p>,
      };
    case "precondition-failed":
      // A pack job's If-Match is the preview's ETag (ADR-0024); elsewhere it is the resource's version.
      if (err.path.includes("/packs/jobs")) {
        return {
          heading: "The preview has changed since you looked at it.",
          tone: "warn",
          body: <p>New results reached the ledger. Look at the preview again, then generate the pack from it.</p>,
        };
      }
      return {
        heading: "Someone changed this in the meantime.",
        tone: "warn",
        body: <p>Nothing was changed. Load it again to see the current version, then repeat your change.</p>,
      };
    case "idempotency-key-reused":
    case "idempotency-in-progress":
      return {
        heading: "The same request is already being handled.",
        tone: "warn",
        body: <p>Wait a moment and reload; nothing was applied twice.</p>,
      };
    case "signing-unavailable":
      return {
        heading: "This server cannot sign a pack now.",
        tone: "info",
        body: (
          <p>
            Generating a period pack needs the server&apos;s pack signing key, valid in the publisher key history. The
            preview and its <code className="font-mono">emctl bundle</code> command still work.
          </p>
        ),
      };
    case "too-many-jobs":
      return { heading: "Too many packs are being generated.", tone: "warn", body: <p>Try again in a minute.</p> };
    case "host-not-allowed":
      return {
        heading: "The server refused this host name.",
        tone: "warn",
        body: <p>Open the app with a host name the server allows (see emserver --allowed-host).</p>,
      };
    default:
      if (err.status === 0) {
        return {
          heading: "The API could not be reached.",
          tone: "warn",
          body: <p>Check that emserver is running and reachable from this page.</p>,
        };
      }
      return { heading: "The API answered with an error.", tone: "warn", body: null };
  }
}

const toneClass = {
  fail: "border-fail-border bg-fail-bg text-fail-fg",
  warn: "border-warn-border bg-warn-bg text-warn-fg",
  info: "border-info-border bg-info-bg text-info-fg",
};

export function ProblemAlert({ error, title }: { error: unknown; title?: string }) {
  const err =
    error instanceof ApiError
      ? error
      : new ApiError(error instanceof Error ? error.message : "Unknown error", 0, null, "");
  const ex = explain(err);
  const Icon = ex.integrity ? ShieldOffIcon : ex.tone === "info" ? InfoIcon : ex.tone === "fail" ? FailIcon : WarnIcon;
  return (
    <section
      role={ex.integrity ? "alert" : "status"}
      aria-labelledby={undefined}
      className={`rounded-md border-2 p-4 ${toneClass[ex.tone]} ${ex.integrity ? "border-l-8" : ""}`}
      data-problem={err.problemName || `http-${err.status}`}
    >
      <div className="flex items-start gap-3">
        <Icon className={ex.integrity ? "mt-0.5 h-7 w-7" : "mt-0.5 h-5 w-5"} />
        <div className="min-w-0 space-y-2">
          {title ? <p className="text-sm font-medium">{title}</p> : null}
          <h2 className={ex.integrity ? "text-xl font-bold" : "text-base font-semibold"}>{ex.heading}</h2>
          <div className="space-y-2 text-sm">{ex.body}</div>
          <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-sm">
            <dt className="font-semibold">HTTP status</dt>
            <dd>{err.status === 0 ? "no response" : err.status}</dd>
            {err.problem ? (
              <>
                <dt className="font-semibold">Problem type</dt>
                <dd>
                  <code className="font-mono break-all">{err.problem.type}</code>
                </dd>
                <dt className="font-semibold">Title</dt>
                <dd>{err.problem.title}</dd>
                <dt className="font-semibold">Detail (from the server)</dt>
                <dd className="break-words">{err.problem.detail}</dd>
              </>
            ) : (
              <>
                <dt className="font-semibold">Detail</dt>
                <dd className="break-words">{err.message}</dd>
              </>
            )}
            {err.requestId ? (
              <>
                <dt className="font-semibold">Request ID</dt>
                <dd>
                  <code className="font-mono break-all">{err.requestId}</code>
                </dd>
              </>
            ) : null}
            {err.path ? (
              <>
                <dt className="font-semibold">Request</dt>
                <dd>
                  <code className="font-mono break-all">
                    {err.method} {err.path}
                  </code>
                </dd>
              </>
            ) : null}
          </dl>
        </div>
      </div>
    </section>
  );
}
