import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link, useNavigate } from "@tanstack/react-router";
import { ApiError, FEED_URL, JSON_FEED_URL, type Change, type ChangeList } from "../api/client";
import { changesQuery } from "../api/queries";
import { Badge } from "../components/Badge";
import { Hash } from "../components/Hash";
import { ExternalIcon, FeedIcon, InfoIcon } from "../components/icons";
import {
  buttonClass,
  Empty,
  inputClass,
  PageHeader,
  secondaryButtonClass,
  TableRegion,
  td,
  th,
} from "../components/Page";
import { ProblemAlert } from "../components/Problem";
import { QueryView } from "../components/QueryView";
import { field } from "../components/StreamFilter";
import { Time } from "../components/Time";
import { safeHttpUrl } from "../lib/format";

const route = getRouteApi("/changes");
const PAGE_SIZE = 50;

function NoWatcher() {
  return (
    <section role="status" className="rounded-md border-2 border-info-border bg-info-bg p-4 text-info-fg">
      <div className="flex items-start gap-3">
        <InfoIcon className="mt-0.5 h-5 w-5" />
        <div className="space-y-1 text-sm">
          <h2 className="text-base font-semibold">No change watcher configured.</h2>
          <p>
            The server was started without <code className="font-mono">--watch-dir</code>, so it has no provider change
            log to show (the API answers 404). Drift results do not depend on it; the watcher only adds context.
          </p>
        </div>
      </div>
    </section>
  );
}

function ChangeEntry({ c }: { c: Change }) {
  const href = safeHttpUrl(c.link);
  const isCandidate = c.candidate.length > 0;
  return (
    <article aria-labelledby={`change-${c.id}`} className="rounded-md border border-border bg-surface p-4">
      <div className="mb-2 flex flex-wrap items-center gap-2">
        {isCandidate ? <Badge tone="warn">Drift candidate</Badge> : <Badge tone="neutral">Not a candidate</Badge>}
        <span className="rounded border border-border-strong px-1.5 py-0.5 font-mono text-xs">{c.kind}</span>
        <span className="text-xs text-muted">
          entry {c.seq} · source <code className="font-mono">{c.source}</code>
          {c.providers.length > 0 ? <> · providers {c.providers.join(", ")}</> : null}
        </span>
      </div>
      <h3 id={`change-${c.id}`} className="text-base font-semibold">
        {href ? (
          <a href={href} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1">
            {c.title}
            <ExternalIcon />
            <span className="sr-only">(external site, opens in a new tab)</span>
          </a>
        ) : (
          c.title
        )}
      </h3>
      <dl className="mt-2 grid gap-x-6 gap-y-1 text-xs sm:grid-cols-[max-content_1fr]">
        {c.published ? (
          <>
            <dt className="font-semibold">Published (by the provider)</dt>
            <dd>
              <Time iso={c.published} />
            </dd>
          </>
        ) : null}
        <dt className="font-semibold">Observed by the watcher</dt>
        <dd>
          <Time iso={c.observedAt} />
        </dd>
        {c.revision ? (
          <>
            <dt className="font-semibold">Revision</dt>
            <dd>
              <code className="font-mono">{c.prevRevision || "(none)"}</code> →{" "}
              <code className="font-mono">{c.revision}</code>
            </dd>
          </>
        ) : null}
        {c.specSha256 ? (
          <>
            <dt className="font-semibold">Spec SHA-256</dt>
            <dd>
              <Hash value={c.specSha256} />
            </dd>
          </>
        ) : null}
        {c.categories && c.categories.length > 0 ? (
          <>
            <dt className="font-semibold">Categories</dt>
            <dd>{c.categories.join(", ")}</dd>
          </>
        ) : null}
      </dl>
      {c.summary ? <p className="mt-2 text-sm break-words">{c.summary}</p> : null}
      {isCandidate ? (
        <div className="mt-2 text-sm">
          <p className="font-semibold">Flagged by these fixed rules:</p>
          <ul className="list-disc pl-5">
            {c.candidate.map((r) => (
              <li key={r}>{r}</li>
            ))}
          </ul>
        </div>
      ) : null}
      {c.diffs && c.diffs.length > 0 ? (
        <details className="mt-3">
          <summary className="cursor-pointer text-sm font-semibold">
            API description differences ({c.diffs.length} listed
            {c.diffCount !== undefined && c.diffCount > c.diffs.length ? ` of ${c.diffCount}` : ""})
          </summary>
          <div className="mt-2">
            <TableRegion label={`Differences in ${c.title}`}>
              <table className="w-full border-collapse">
                <thead>
                  <tr>
                    <th scope="col" className={th}>
                      Change
                    </th>
                    <th scope="col" className={th}>
                      Path
                    </th>
                    <th scope="col" className={th}>
                      Old
                    </th>
                    <th scope="col" className={th}>
                      New
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {c.diffs.map((d, i) => (
                    <tr key={`${d.path}-${i}`}>
                      <td className={`${td} text-xs`}>{d.op}</td>
                      <td className={`${td} font-mono text-xs break-all`}>{d.path}</td>
                      <td className={`${td} font-mono text-xs break-all`}>{d.old ?? ""}</td>
                      <td className={`${td} font-mono text-xs break-all`}>{d.new ?? ""}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableRegion>
          </div>
        </details>
      ) : null}
    </article>
  );
}

function ChangesBody({ data, search }: { data: ChangeList; search: ReturnType<typeof route.useSearch> }) {
  return (
    <div className="space-y-3">
      <p className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted">
        <Badge tone="pass">Change log verified</Badge>
        <span>{data.log.entries} entries</span>
        <span className="min-w-0">
          head <Hash value={data.log.headHash} empty="(empty log)" />
        </span>
      </p>
      <h2 className="sr-only">Change entries</h2>
      {data.changes.length === 0 ? (
        <Empty>No change entries match these filters.</Empty>
      ) : (
        <ol className="space-y-3">
          {data.changes.map((c) => (
            <li key={c.id}>
              <ChangeEntry c={c} />
            </li>
          ))}
        </ol>
      )}
      <nav aria-label="Pages of change entries" className="flex flex-wrap items-center gap-3">
        {search.before !== undefined ? (
          <Link
            to="/changes"
            search={{ candidates: search.candidates, source: search.source }}
            className={secondaryButtonClass}
          >
            Newest entries
          </Link>
        ) : null}
        {data.nextBefore !== undefined ? (
          <Link
            to="/changes"
            search={{ candidates: search.candidates, source: search.source, before: data.nextBefore }}
            className={secondaryButtonClass}
          >
            Older entries
          </Link>
        ) : (
          <span className="text-sm text-muted">No older entries match.</span>
        )}
      </nav>
    </div>
  );
}

export function ChangesPage() {
  const search = route.useSearch();
  const navigate = useNavigate();
  const changes = useQuery(
    changesQuery({
      ...(search.candidates ? { candidates: search.candidates } : {}),
      ...(search.source ? { source: search.source } : {}),
      ...(search.before !== undefined ? { before: search.before } : {}),
      limit: PAGE_SIZE,
    }),
  );
  const filtered = Boolean(search.candidates || search.source);
  return (
    <>
      <PageHeader title="Provider changes">
        <p>
          What providers published about their APIs (changelog items and API description differences), recorded by the
          change watcher in a hash-chained log, newest first. A drift candidate is something for a person to read, not a
          finding: verdicts come only from the reconciliation rules.
        </p>
        <p className="mt-2">
          <a href={FEED_URL} className="inline-flex items-center gap-1">
            <FeedIcon /> Subscribe to the Atom drift feed
          </a>{" "}
          or the <a href={JSON_FEED_URL}>JSON Feed version</a> (the same items).
        </p>
      </PageHeader>
      <form
        role="search"
        aria-label="Filter provider changes"
        className="mb-4 flex flex-wrap items-end gap-3 rounded-md border border-border bg-surface p-3"
        key={`${search.candidates ?? ""}|${search.source ?? ""}`}
        onSubmit={(e) => {
          e.preventDefault();
          const source = field(e.currentTarget, "source");
          const candidates = field(e.currentTarget, "candidates") === "true" ? ("true" as const) : undefined;
          void navigate({ to: "/changes", search: { candidates, source: source || undefined } });
        }}
      >
        <div className="flex items-center gap-2 self-center pt-4">
          <input
            id="filter-candidates"
            name="candidates"
            type="checkbox"
            value="true"
            defaultChecked={search.candidates === "true"}
            className="h-4 w-4 accent-accent"
          />
          <label htmlFor="filter-candidates" className="text-sm">
            Drift candidates only
          </label>
        </div>
        <div className="flex flex-col gap-1">
          <label htmlFor="filter-source" className="text-xs font-semibold">
            Source ID (exact)
          </label>
          <input
            id="filter-source"
            name="source"
            type="text"
            maxLength={512}
            defaultValue={search.source ?? ""}
            className={`${inputClass} w-64 font-mono`}
          />
        </div>
        <button type="submit" className={buttonClass}>
          Apply filters
        </button>
        {filtered ? (
          <Link to="/changes" search={{}} className={secondaryButtonClass}>
            Clear filters
          </Link>
        ) : null}
      </form>
      <QueryView
        query={changes}
        label="provider changes"
        renderError={(e) =>
          e instanceof ApiError && e.status === 404 && e.problemName === "not-found" ? (
            <NoWatcher />
          ) : (
            <ProblemAlert error={e} />
          )
        }
      >
        {(data) => <ChangesBody data={data} search={search} />}
      </QueryView>
    </>
  );
}
