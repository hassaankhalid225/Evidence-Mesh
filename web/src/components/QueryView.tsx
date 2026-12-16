import type { ReactNode } from "react";
import { ProblemAlert } from "./Problem";

/** The parts of a query result (plain or infinite) that QueryView reads. */
export interface QueryState<T> {
  isError: boolean;
  error: unknown;
  data: T | undefined;
  isFetchedAfterMount: boolean;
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
    return <>{renderError ? renderError(query.error) : <ProblemAlert error={query.error} />}</>;
  }
  if (query.data === undefined || !query.isFetchedAfterMount) {
    return (
      <p role="status" className="text-sm text-muted">
        Loading {label}…
      </p>
    );
  }
  return <>{children(query.data)}</>;
}
