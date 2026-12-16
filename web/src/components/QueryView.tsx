import type { ReactNode } from "react";
import { ProblemAlert } from "./Problem";
import { secondaryButtonClass } from "./Page";
import { RefreshIcon } from "./icons";

/** The parts of a query result (plain or infinite) that QueryView reads. */
export interface QueryState<T> {
  isError: boolean;
  error: unknown;
  data: T | undefined;
  isFetchedAfterMount: boolean;
  /** Asks the server again (the Try again button of an error). */
  refetch?: () => unknown;
  isFetching?: boolean;
}

/** Placeholder bars while a page's data loads; the text says what is loading. */
export function LoadingBlock({ label, rows = 3 }: { label: string; rows?: number }) {
  return (
    <div className="space-y-3" aria-busy="true">
      <p role="status" className="text-sm text-muted">
        Loading {label}…
      </p>
      <div aria-hidden="true" className="space-y-2">
        <div className="em-skeleton h-8 w-full" />
        {Array.from({ length: rows }, (_, i) => (
          <div key={i} className={`em-skeleton h-6 ${i % 2 === 0 ? "w-11/12" : "w-3/4"}`} />
        ))}
      </div>
    </div>
  );
}

/**
 * The placeholder of a page whose code is still loading (the router's pending component, see
 * src/router.tsx): a heading bar and the same skeleton rows as a page's data loading state.
 */
export function RoutePending() {
  return (
    <div className="space-y-6">
      <div aria-hidden="true" className="space-y-2">
        <div className="em-skeleton h-8 w-64 max-w-full" />
        <div className="em-skeleton h-5 w-96 max-w-full" />
      </div>
      <LoadingBlock label="this page" rows={5} />
    </div>
  );
}

/**
 * Renders a query's data, or its error, or a loading state. An error always wins over data:
 * TanStack Query keeps the last successful data when a refetch fails, and showing it next to (or
 * instead of) the error would present stale data as current. For the same reason a page never
 * shows cached data from before it was opened: it waits for the response to its own request
 * (`isFetchedAfterMount`), so every figure on screen was verified by the server after the page
 * appeared.
 */
export function QueryView<T>({
  query,
  label,
  children,
  renderError,
}: {
  query: QueryState<T>;
  label: string;
  children: (data: T) => ReactNode;
  renderError?: (error: unknown) => ReactNode;
}) {
  if (query.isError) {
    if (renderError) return <>{renderError(query.error)}</>;
    const { refetch } = query;
    return (
      <div className="space-y-3">
        <ProblemAlert error={query.error} />
        {refetch ? (
          <button
            type="button"
            className={secondaryButtonClass}
            disabled={query.isFetching}
            onClick={() => void refetch()}
          >
            <RefreshIcon />
            {query.isFetching ? "Trying again…" : "Try again"}
          </button>
        ) : null}
      </div>
    );
  }
  if (query.data === undefined || !query.isFetchedAfterMount) {
    return <LoadingBlock label={label} />;
  }
  return <>{children(query.data)}</>;
}
