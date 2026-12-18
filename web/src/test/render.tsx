import { render } from "@testing-library/react";
import { createMemoryHistory } from "@tanstack/react-router";
import { vi } from "vitest";
import { App } from "../App";
import { createQueryClient } from "../api/queries";

export type Route = (
  url: URL,
  init?: RequestInit,
) => { status?: number; body: unknown; contentType?: string; headers?: Record<string, string> } | undefined;

/** Stubs fetch with a router of canned responses; unknown URLs get a 404 problem. */
export function mockApi(route: Route, delayMs = 0) {
  const fn = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    if (delayMs > 0) await new Promise((r) => setTimeout(r, delayMs));
    const url = new URL(String(input), "http://localhost");
    const r = route(url, init);
    const status = r?.status ?? (r ? 200 : 404);
    const body =
      r?.body ??
      ({
        type: "https://evidencemesh.io/problems/not-found",
        title: "Not Found",
        status: 404,
        detail: "no route",
      } as const);
    const contentType = r?.contentType ?? (status >= 400 ? "application/problem+json" : "application/json");
    if (status === 204) return new Response(null, { status, headers: r?.headers ?? {} });
    return new Response(JSON.stringify(body), { status, headers: { "Content-Type": contentType, ...(r?.headers ?? {}) } });
  });
  vi.stubGlobal("fetch", fn);
  return fn;
}

export function renderApp(path: string, prepare?: (client: ReturnType<typeof createQueryClient>) => void) {
  const queryClient = createQueryClient();
  prepare?.(queryClient);
  queryClient.setDefaultOptions({ queries: { ...queryClient.getDefaultOptions().queries, retry: false } });
  const history = createMemoryHistory({ initialEntries: [path] });
  const utils = render(<App history={history} queryClient={queryClient} />);
  return { ...utils, queryClient, history };
}
