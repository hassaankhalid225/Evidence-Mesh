// Shared pieces for the paginated ledger lists (drift issues, drift events, gaps).
import { useQueryClient, type QueryKey } from "@tanstack/react-query";
import { ApiError } from "../api/client";
import { secondaryButtonClass } from "./Page";
import { ProblemAlert } from "./Problem";

/** All items of the loaded pages, in order, and the latest page (its ledger state is shown). */
export function flattenPages<P, I>(pages: P[], items: (p: P) => I[]): { items: I[]; last: P | undefined } {
  return { items: pages.flatMap(items), last: pages[pages.length - 1] };
}

/**
 * Says how many items are shown and, when the server has more, offers to load the next page. The
 * list never ends silently: "Load more" stays until the server answers with the last page.
 */
export function LoadMore({
  shown,
  noun,
  nounOne,
  hasNextPage,
  isFetchingNextPage,
  fetchNextPage,
}: {
  shown: number;
  /** Plural noun ("gaps"), and its singular ("gap") for a count of one. */
  noun: string;
  nounOne: string;
  hasNextPage: boolean;
  isFetchingNextPage: boolean;
  fetchNextPage: () => Promise<unknown>;
}) {
  return (
    <div className="flex flex-wrap items-center gap-3">
      <p className="text-sm text-muted" aria-live="polite">
        {hasNextPage
          ? `Showing the first ${shown} ${shown === 1 ? nounOne : noun}; more are recorded.`
          : `Showing all ${shown} ${shown === 1 ? nounOne : noun}.`}
      </p>
      {hasNextPage ? (
        <button
          type="button"
          className={secondaryButtonClass}
          disabled={isFetchingNextPage}
          onClick={() => void fetchNextPage()}
        >
          {isFetchingNextPage ? `Loading more ${noun}…` : `Load more ${noun}`}
        </button>
      ) : null}
    </div>
  );
}

/**
 * The error of a paginated list. When the ledger changed between pages (problem ledger-changed),
 * the pages loaded so far are not shown any more and the list can be loaded again from the start.
 */
export function PagedError({ error, queryKey }: { error: unknown; queryKey: QueryKey }) {
  const client = useQueryClient();
  const changed = error instanceof ApiError && error.problemName === "ledger-changed";
  return (
    <div className="space-y-3">
      <ProblemAlert error={error} />
      {changed ? (
        <button
          type="button"
          className={secondaryButtonClass}
          onClick={() => void client.resetQueries({ queryKey, exact: true })}
        >
          Load again from the first page
        </button>
      ) : null}
    </div>
  );
}
