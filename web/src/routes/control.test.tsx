// User control: search, sort, columns, CSV export, page size, saved views and settings. Filter
// state lives in the URL (so a reload or a shared link keeps it); preferences in localStorage.
import { afterEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { mockApi, renderApp } from "../test/render";
import * as fx from "../test/fixtures";

const twoRuns = { ...fx.runs, runs: [fx.runDetailPass().run, fx.runDetail().run], nextCursor: null };

/** The server's q search (GET /api/v1/runs?q=): every word in the run ID or the stream, any case. */
const serverSearch = (url: URL) => {
  const words = (url.searchParams.get("q") ?? "").toLowerCase().split(/\s+/).filter(Boolean);
  return {
    ...twoRuns,
    runs: twoRuns.runs.filter((r) => words.every((w) => `${r.runId}\u0000${r.stream}`.toLowerCase().includes(w))),
  };
};

const routes = (url: URL) => {
  switch (url.pathname) {
    case "/api/v1/health":
      return { body: { status: "ok", version: "test", api: "v1" } };
    case "/api/v1/streams":
      return { body: fx.streams };
    case "/api/v1/heads":
      return { body: fx.headsNone };
    case "/api/v1/runs":
      return { body: serverSearch(url) };
    case "/api/v1/drift/issues":
      return { body: fx.issues };
    case "/api/v1/drift/events":
      return { body: fx.events };
    case "/api/v1/changes":
      return { body: fx.changes };
    case "/api/v1/gaps":
      return { body: fx.gaps };
    default:
      return undefined;
  }
};

const runsTable = () => screen.findByRole("table", { name: /runs recorded in the ledger/i });
const runIdsInTable = (table: HTMLElement) =>
  within(table)
    .getAllByRole("rowheader")
    .map((th) => within(th).getByRole("link").textContent);

afterEach(() => {
  vi.useRealTimers();
});

describe("Runs list: URL-backed search, sort and selection", () => {
  it("restores search, sort and ticked runs from the URL (reload or shared link)", async () => {
    mockApi(routes);
    const { history } = renderApp(
      `/runs?q=${fx.RUN_PASS.slice(4, 12)}&sort=-at&sel=${fx.RUN_FAIL}~12,${fx.RUN_PASS}~14`,
    );
    const table = await runsTable();
    expect(runIdsInTable(table)).toEqual([fx.RUN_PASS]);
    expect(screen.getByRole("searchbox", { name: "Search runs" })).toHaveValue(fx.RUN_PASS.slice(4, 12));
    // Both ticks survive, though only one row matches the search.
    expect(screen.getByText("2 runs ticked.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Compare selected runs" })).toHaveAttribute(
      "href",
      `/runs/compare?a=${fx.RUN_FAIL}&b=${fx.RUN_PASS}`,
    );
    expect(within(table).getByRole("columnheader", { name: /time/i })).toHaveAttribute("aria-sort", "descending");
    // Clearing the search keeps the selection and the URL says so.
    fireEvent.click(screen.getByRole("button", { name: "Clear search and sort" }));
    await waitFor(() => expect(runIdsInTable(screen.getByRole("table", { name: /runs recorded/i }))).toHaveLength(2));
    expect(history.location.search).toContain("sel=");
    expect(history.location.search).not.toContain("q=");
  });

  it("ticking a run writes it to the URL", async () => {
    mockApi(routes);
    const { history } = renderApp("/runs");
    fireEvent.click(await screen.findByRole("checkbox", { name: `Compare ${fx.RUN_FAIL}` }));
    await waitFor(() => expect(decodeURIComponent(history.location.search)).toContain(`sel=${fx.RUN_FAIL}~12`));
  });

  it("sorts by a column header and cycles ascending, descending, off", async () => {
    mockApi(routes);
    const { history } = renderApp("/runs");
    const table = await runsTable();
    // The server sends the newest first: RUN_PASS (ledger entry 14), then RUN_FAIL (12).
    expect(runIdsInTable(table)).toEqual([fx.RUN_PASS, fx.RUN_FAIL]);
    const header = () =>
      within(screen.getByRole("table", { name: /runs recorded/i })).getByRole("button", { name: /^ledger entry$/i });
    fireEvent.click(header());
    await waitFor(() => expect(history.location.search).toContain("sort=seq"));
    expect(runIdsInTable(screen.getByRole("table", { name: /runs recorded/i }))).toEqual([fx.RUN_FAIL, fx.RUN_PASS]);
    expect(screen.getByRole("columnheader", { name: /ledger entry/i })).toHaveAttribute("aria-sort", "ascending");
    fireEvent.click(header());
    await waitFor(() => expect(history.location.search).toContain("sort=-seq"));
    expect(runIdsInTable(screen.getByRole("table", { name: /runs recorded/i }))).toEqual([fx.RUN_PASS, fx.RUN_FAIL]);
    fireEvent.click(header());
    await waitFor(() => expect(history.location.search).not.toContain("sort="));
    expect(screen.getByRole("columnheader", { name: /ledger entry/i })).not.toHaveAttribute("aria-sort");
  });

  it("typing in the search asks the server to search every run, from the first page", async () => {
    const fetchMock = mockApi(routes);
    const fragment = fx.RUN_FAIL.slice(4, 12).toUpperCase();
    const { history } = renderApp("/runs?cursor=b2xkZXI");
    await runsTable();
    fireEvent.change(screen.getByRole("searchbox", { name: "Search runs" }), { target: { value: fragment } });
    await waitFor(() => expect(history.location.search).toContain(`q=${fragment}`));
    // A new search starts again from the first page.
    expect(history.location.search).not.toContain("cursor=");
    await waitFor(() =>
      expect(runIdsInTable(screen.getByRole("table", { name: /runs recorded/i }))).toEqual([fx.RUN_FAIL]),
    );
    const call = fetchMock.mock.calls
      .map(([u]) => new URL(String(u), "http://localhost"))
      .find((u) => u.pathname === "/api/v1/runs" && u.searchParams.get("q"));
    expect(call?.searchParams.get("q")).toBe(fragment);
    expect(call?.searchParams.get("cursor")).toBeNull();
    expect(screen.getByText(/1 run on this page match .* \(the server searched every run\)/)).toBeInTheDocument();
  });

  it("a server search that finds nothing keeps the search field so it can be changed", async () => {
    mockApi(routes);
    renderApp("/runs?q=no-such-run");
    expect(await screen.findByText("No run matches the search and filters.")).toBeInTheDocument();
    expect(screen.getByRole("searchbox", { name: "Search runs" })).toHaveValue("no-such-run");
    expect(screen.queryByRole("table", { name: /runs recorded/i })).toBeNull();
  });

  it("sends the verdict and date filters to the server and keeps the page size", async () => {
    const fetchMock = mockApi(routes);
    renderApp("/runs?verdict=FAIL&from=2026-12-01&to=2026-12-15&limit=100");
    await runsTable();
    const call = fetchMock.mock.calls
      .map(([u]) => new URL(String(u), "http://localhost"))
      .find((u) => u.pathname === "/api/v1/runs" && u.searchParams.get("verdict"));
    expect(call?.searchParams.get("verdict")).toBe("FAIL");
    expect(call?.searchParams.get("from")).toBe("2026-12-01T00:00:00Z");
    expect(call?.searchParams.get("limit")).toBe("100");
    expect(screen.getByLabelText("Per page")).toHaveValue("100");
  });
});

describe("Tables: columns and CSV export", () => {
  it("hides a column and remembers it in this browser", async () => {
    mockApi(routes);
    renderApp("/runs");
    const table = await runsTable();
    expect(within(table).getByRole("columnheader", { name: /drift events/i })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Columns" }));
    fireEvent.click(screen.getByRole("checkbox", { name: /drift events/i }));
    expect(within(table).queryByRole("columnheader", { name: /drift events/i })).toBeNull();
    expect(JSON.parse(window.localStorage.getItem("em-columns") ?? "{}")).toMatchObject({
      runs: expect.arrayContaining(["driftEvents"]) as unknown,
    });
    // The run column names each row and cannot be hidden.
    expect(screen.getByRole("checkbox", { name: /^run \(always shown\)/i })).toBeDisabled();
  });

  it("exports exactly the rows and columns on screen as CSV", async () => {
    const blobs: Blob[] = [];
    const create = vi.fn((b: Blob) => {
      blobs.push(b);
      return "blob:test";
    });
    vi.stubGlobal("URL", Object.assign(URL, { createObjectURL: create, revokeObjectURL: vi.fn() }));
    const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => undefined);
    mockApi(routes);
    renderApp(`/runs?q=${fx.RUN_FAIL.slice(4, 12)}`);
    await runsTable();
    fireEvent.click(screen.getByRole("button", { name: "Export CSV" }));
    expect(click).toHaveBeenCalledTimes(1);
    const text = await defined(blobs[0]).text();
    const lines = text
      .replace(/^\uFEFF/, "")
      .trimEnd()
      .split("\r\n");
    expect(lines[0]).toBe('Run,"Time (manifest, RFC 3161)",Stream,Verdict,Drift signatures,Drift events,Ledger entry');
    expect(lines).toHaveLength(2);
    expect(lines[1]).toContain(fx.RUN_FAIL);
    expect(lines[1]).not.toContain(fx.RUN_PASS);
    expect(await screen.findByText(/^Exported 1 run to runs-\d{8}-\d{6}\.csv\.$/)).toBeInTheDocument();
    click.mockRestore();
  });
});

describe("Saved views", () => {
  it("saves the current filters under a name and lists them in Settings", async () => {
    mockApi(routes);
    renderApp("/runs?verdict=FAIL");
    await runsTable();
    fireEvent.click(screen.getByRole("button", { name: "Views" }));
    fireEvent.change(screen.getByLabelText("Save the current view as"), { target: { value: "Failing runs" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(JSON.parse(window.localStorage.getItem("em-views") ?? "{}")).toEqual({
      "/runs": [{ name: "Failing runs", search: { verdict: "FAIL" } }],
    });
    expect(screen.getByRole("button", { name: "Views (1)" })).toBeInTheDocument();
  });

  it("Settings lists saved views, opens and deletes them", async () => {
    window.localStorage.setItem(
      "em-views",
      JSON.stringify({ "/runs": [{ name: "Failing runs", search: { verdict: "FAIL" } }] }),
    );
    mockApi(routes);
    renderApp("/settings");
    const section = await screen.findByRole("region", { name: "Saved views" });
    expect(within(section).getByRole("link", { name: "Failing runs" })).toHaveAttribute("href", "/runs?verdict=FAIL");
    fireEvent.click(within(section).getByRole("button", { name: "Delete the view Failing runs" }));
    expect(within(section).getByText("No saved views yet.")).toBeInTheDocument();
    expect(JSON.parse(window.localStorage.getItem("em-views") ?? "{}")).toEqual({});
  });
});

describe("Settings", () => {
  it("is in the navigation and applies each choice at once, stored in this browser", async () => {
    mockApi(routes);
    renderApp("/settings");
    expect(await screen.findByRole("heading", { level: 1, name: "Settings" })).toBeInTheDocument();
    const nav = screen.getByRole("navigation", { name: "Main" });
    expect(within(nav).getByRole("link", { name: "Settings" })).toHaveAttribute("aria-current", "page");

    fireEvent.click(screen.getByRole("radio", { name: "Dark" }));
    expect(document.documentElement).toHaveAttribute("data-theme", "dark");
    expect(window.localStorage.getItem("em-theme")).toBe("dark");

    fireEvent.click(screen.getByRole("radio", { name: "Compact" }));
    expect(document.documentElement).toHaveAttribute("data-density", "compact");

    fireEvent.click(screen.getByRole("radio", { name: "Reduce motion" }));
    expect(document.documentElement).toHaveAttribute("data-motion", "reduce");

    fireEvent.click(screen.getByRole("radio", { name: /this browser's time zone/i }));
    fireEvent.click(screen.getByRole("radio", { name: "100" }));
    fireEvent.click(screen.getByRole("radio", { name: "Every minute" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "Use single-key shortcuts" }));
    expect(JSON.parse(window.localStorage.getItem("em-prefs") ?? "{}")).toMatchObject({
      density: "compact",
      motion: "reduce",
      time: "local",
      pageSize: 100,
      autoRefresh: 60,
      shortcuts: false,
    });
    // The top bar's auto-refresh control follows.
    expect(screen.getByRole("combobox", { name: "Auto-refresh" })).toHaveValue("60");

    fireEvent.click(screen.getByRole("button", { name: "Reset to defaults" }));
    expect(screen.getByRole("radio", { name: "System" })).toBeChecked();
    expect(screen.getByRole("radio", { name: "Comfortable" })).toBeChecked();
    expect(window.localStorage.getItem("em-prefs")).toBeNull();
    expect(document.documentElement).toHaveAttribute("data-density", "comfortable");
  });

  it("the default page size is used by the Runs list", async () => {
    window.localStorage.setItem("em-prefs", JSON.stringify({ pageSize: 25 }));
    const fetchMock = mockApi(routes);
    renderApp("/runs");
    await runsTable();
    const call = fetchMock.mock.calls
      .map(([u]) => new URL(String(u), "http://localhost"))
      .find((u) => u.pathname === "/api/v1/runs" && u.searchParams.get("limit") !== "200");
    expect(call?.searchParams.get("limit")).toBe("25");
  });

  it("shows times in the browser's zone when chosen, with the UTC time on hover", async () => {
    window.localStorage.setItem("em-prefs", JSON.stringify({ time: "local" }));
    mockApi(routes);
    renderApp("/runs");
    const table = await runsTable();
    const time = table.querySelector("time");
    expect(time?.textContent).toMatch(/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2} UTC[+-]\d{2}:\d{2}$/);
    expect(time).toHaveAttribute("title", expect.stringMatching(/UTC$/) as unknown as string);
  });
});

describe("Drift page: both tables keep their own search in the URL", () => {
  it("filters issues with q and events with eq", async () => {
    mockApi(routes);
    const { history } = renderApp("/drift?eq=nothing-matches-this");
    expect(await screen.findByRole("table", { name: /tracked drift issues/i })).toBeInTheDocument();
    expect(await screen.findByText("No loaded row matches the search.")).toBeInTheDocument();
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "Clear search and sort" }));
      await Promise.resolve();
    });
    await waitFor(() => expect(history.location.search).not.toContain("eq="));
    expect(await screen.findByRole("table", { name: /drift status transitions/i })).toBeInTheDocument();
  });
});

describe("Drift and Gaps: rows per page", () => {
  /** The limit of every request to path, in order. */
  const limits = (fetchMock: ReturnType<typeof mockApi>, path: string) =>
    fetchMock.mock.calls
      .map(([u]) => new URL(String(u), "http://localhost"))
      .filter((u) => u.pathname === path)
      .map((u) => u.searchParams.get("limit"));

  it("Drift asks for the Settings page size for both lists", async () => {
    window.localStorage.setItem("em-prefs", JSON.stringify({ pageSize: 25 }));
    const fetchMock = mockApi(routes);
    renderApp("/drift");
    expect(await screen.findByRole("table", { name: /tracked drift issues/i })).toBeInTheDocument();
    expect(await screen.findByRole("table", { name: /drift status transitions/i })).toBeInTheDocument();
    expect(limits(fetchMock, "/api/v1/drift/issues")).toContain("25");
    expect(limits(fetchMock, "/api/v1/drift/events")).toContain("25");
    expect(screen.getByLabelText("Issues per page")).toHaveValue("25");
    expect(screen.getByLabelText("Events per page")).toHaveValue("25");
  });

  it("Drift: each list's own selector wins, is kept in the URL and reloads that list", async () => {
    const fetchMock = mockApi(routes);
    const { history } = renderApp("/drift?limit=200&elimit=100");
    expect(await screen.findByRole("table", { name: /tracked drift issues/i })).toBeInTheDocument();
    expect(await screen.findByRole("table", { name: /drift status transitions/i })).toBeInTheDocument();
    expect(limits(fetchMock, "/api/v1/drift/issues")).toEqual(["200"]);
    expect(limits(fetchMock, "/api/v1/drift/events")).toEqual(["100"]);
    fireEvent.change(screen.getByLabelText("Issues per page"), { target: { value: "50" } });
    await waitFor(() => expect(history.location.search).toContain("limit=50"));
    expect(history.location.search).toContain("elimit=100");
    await waitFor(() => expect(limits(fetchMock, "/api/v1/drift/issues")).toContain("50"));
    // The other list keeps its size, and no request carries a cursor from the old size.
    expect(limits(fetchMock, "/api/v1/drift/events")).not.toContain("50");
    const cursors = fetchMock.mock.calls
      .map(([u]) => new URL(String(u), "http://localhost"))
      .filter((u) => u.pathname.startsWith("/api/v1/drift/"))
      .map((u) => u.searchParams.get("cursor"));
    expect(cursors.every((c) => c === null)).toBe(true);
  });

  it("Gaps asks for the Settings page size, and its selector overrides it", async () => {
    window.localStorage.setItem("em-prefs", JSON.stringify({ pageSize: 100 }));
    const fetchMock = mockApi(routes);
    const { history } = renderApp("/gaps");
    expect(await screen.findByRole("table", { name: /scheduled slots/i })).toBeInTheDocument();
    expect(limits(fetchMock, "/api/v1/gaps")).toEqual(["100"]);
    fireEvent.change(screen.getByLabelText("Per page"), { target: { value: "200" } });
    await waitFor(() => expect(history.location.search).toContain("limit=200"));
    await waitFor(() => expect(limits(fetchMock, "/api/v1/gaps")).toContain("200"));
  });

  it("an invalid limit in the URL falls back to the Settings page size", async () => {
    const fetchMock = mockApi(routes);
    renderApp("/gaps?limit=7");
    expect(await screen.findByRole("table", { name: /scheduled slots/i })).toBeInTheDocument();
    expect(limits(fetchMock, "/api/v1/gaps")).toEqual(["50"]);
  });
});

describe("Provider changes: search within the loaded entries", () => {
  it("keeps the search in the URL and says when nothing matches", async () => {
    const fetchMock = mockApi(routes);
    const { history } = renderApp("/changes?q=nothing-like-this");
    expect(await screen.findByText("No loaded entry matches the search.")).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "Harmless entry" })).toBeNull();
    // The search is not sent to the server; the page size is.
    const call = fetchMock.mock.calls
      .map(([u]) => new URL(String(u), "http://localhost"))
      .find((u) => u.pathname === "/api/v1/changes");
    expect(call?.searchParams.has("q")).toBe(false);
    expect(call?.searchParams.get("limit")).toBe("50");
    fireEvent.click(screen.getByRole("button", { name: "Clear search" }));
    expect(await screen.findByRole("heading", { name: "Harmless entry" })).toBeInTheDocument();
    await waitFor(() => expect(history.location.search).not.toContain("q="));
  });
});

function defined<T>(v: T | undefined): T {
  if (v === undefined) throw new Error("expected a value");
  return v;
}
