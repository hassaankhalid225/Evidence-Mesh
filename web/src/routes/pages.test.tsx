import { describe, expect, it } from "vitest";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import axe from "axe-core";
import { mockApi, renderApp } from "../test/render";
import * as fx from "../test/fixtures";

const defaultRoutes = (url: URL) => {
  switch (url.pathname) {
    case "/api/v1/health":
      return { body: { status: "ok", version: "test", api: "v1" } };
    case "/api/v1/streams":
      return { body: fx.streams };
    case "/api/v1/heads":
      return { body: fx.headsNone };
    case "/api/v1/runs":
      return { body: fx.runs };
    case `/api/v1/runs/${fx.RUN_FAIL}`:
      return { body: fx.runDetail(true) };
    case "/api/v1/drift/issues":
      return { body: fx.issues };
    case "/api/v1/drift/events":
      return { body: fx.events };
    case "/api/v1/gaps":
      return { body: fx.gaps };
    case "/api/v1/changes":
      return { body: fx.changes };
    default:
      return undefined;
  }
};

const ledgerBroken = {
  status: 503,
  body: fx.problem(
    "ledger-unverified",
    503,
    "the drift ledger does not verify: ledger line 2: entry content does not match its hash",
  ),
};

async function expectNoAxeViolations(container: HTMLElement) {
  // jsdom cannot compute colours; contrast is checked in the browser (see README.md).
  const result = await axe.run(container, { rules: { "color-contrast": { enabled: false } } });
  expect(result.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`)).toEqual([]);
}

describe("Overview", () => {
  it("shows per-stream results with verdict text and the ledger state", async () => {
    mockApi(defaultRoutes);
    const { container } = renderApp("/");
    const table = await screen.findByRole("table", { name: /test results per stream/i });
    expect(within(table).getByText("FAIL", { selector: "span" })).toBeInTheDocument();
    expect(within(table).getByText("PASS", { selector: "span" })).toBeInTheDocument();
    // Verdict badges carry an icon as well as text (never colour alone).
    expect(within(table).getByText("FAIL", { selector: "span" }).querySelector("svg")).not.toBeNull();
    expect(within(table).getByText("1 open")).toBeInTheDocument();
    expect(within(table).getByText("2 slots")).toBeInTheDocument();
    expect(screen.getByText(fx.ledger.headHash)).toBeInTheDocument();
    expect(await screen.findByText(/no published ledger heads/i)).toBeInTheDocument();
    await expectNoAxeViolations(container);
  });

  it("shows when each stream last passed, linking an older PASS run", async () => {
    const neverPassed = {
      ...fx.streams,
      streams: [{ ...fx.streams.streams[0], lastPass: null }, fx.streams.streams[1]],
    };
    mockApi((url) => (url.pathname === "/api/v1/streams" ? { body: fx.streams } : defaultRoutes(url)));
    const { unmount } = renderApp("/");
    const table = await screen.findByRole("table", { name: /test results per stream/i });
    expect(within(table).getByRole("columnheader", { name: "Last PASS" })).toBeInTheDocument();
    // The failing stream's last PASS is an older run: it gets its own link. The passing stream's
    // last PASS is its last run, already linked.
    const passLinks = within(table).getAllByRole("link", { name: /^PASS run/ });
    expect(passLinks).toHaveLength(1);
    expect(passLinks[0]).toHaveAttribute("href", `/runs/${fx.RUN_PASS}`);
    unmount();
    mockApi((url) => (url.pathname === "/api/v1/streams" ? { body: neverPassed } : defaultRoutes(url)));
    renderApp("/");
    const again = await screen.findByRole("table", { name: /test results per stream/i });
    expect(within(again).getByText("never passed")).toBeInTheDocument();
  });

  it("shows the ledger-unverified problem prominently and no data", async () => {
    mockApi((url) => (url.pathname === "/api/v1/health" ? defaultRoutes(url) : ledgerBroken));
    renderApp("/");
    const alert = await screen.findByRole("alert");
    expect(
      within(alert).getByRole("heading", { name: /drift ledger does not verify\. no data is shown/i }),
    ).toBeInTheDocument();
    expect(within(alert).getByText(/entry content does not match its hash/)).toBeInTheDocument();
    expect(within(alert).getByText("https://evidencemesh.io/problems/ledger-unverified")).toBeInTheDocument();
    expect(screen.queryByRole("table")).toBeNull();
    // The heads check would fail for the same reason; it is not shown twice.
    expect(screen.getAllByRole("alert")).toHaveLength(1);
  });

  it("drops data it showed before once the ledger stops verifying (never stale data)", async () => {
    let broken = false;
    mockApi((url) => (broken && url.pathname !== "/api/v1/health" ? ledgerBroken : defaultRoutes(url)));
    const { queryClient } = renderApp("/");
    expect(await screen.findByRole("table", { name: /test results per stream/i })).toBeInTheDocument();
    broken = true;
    await act(async () => {
      await queryClient.refetchQueries();
    });
    await waitFor(() => expect(screen.queryByRole("table")).toBeNull());
    expect(screen.queryByText("sim / chat")).toBeNull();
    expect(screen.getByRole("heading", { name: /no data is shown/i })).toBeInTheDocument();
    // Every other cached ledger response is gone too.
    expect(
      queryClient
        .getQueryCache()
        .findAll({ queryKey: ["ledger"] })
        .filter((q) => q.state.status === "success"),
    ).toEqual([]);
  });

  it("never shows cached data from before the page was opened", async () => {
    mockApi((url) => (url.pathname === "/api/v1/health" ? defaultRoutes(url) : ledgerBroken), 100);
    renderApp("/runs", (client) => {
      client.setQueryData(["ledger", "runs", { limit: 50 }], fx.runs);
      client.setQueryData(["ledger", "streams"], fx.streams);
    });
    expect(await screen.findByRole("heading", { name: "Runs" })).toBeInTheDocument();
    // While the page's own request is in flight, the cached runs are not shown.
    expect(screen.getByText(/loading runs/i)).toBeInTheDocument();
    expect(screen.queryByRole("table")).toBeNull();
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    expect(screen.queryByRole("table")).toBeNull();
    expect(screen.queryByText(fx.RUN_FAIL)).toBeNull();
  });

  it("flags published heads that the served ledger does not contain", async () => {
    mockApi((url) => (url.pathname === "/api/v1/heads" ? { body: fx.headsInconsistent } : defaultRoutes(url)));
    renderApp("/");
    const alert = await screen.findByRole("alert");
    expect(within(alert).getByText(/does not contain every published head/i)).toBeInTheDocument();
    expect(within(alert).getByText(/ledger entry 9 has a different hash/)).toBeInTheDocument();
  });

  it("shows a heads problem without hiding the stream results", async () => {
    mockApi((url) =>
      url.pathname === "/api/v1/heads"
        ? { status: 503, body: fx.problem("heads-unverified", 503, "heads.jsonl line 1: bad signature") }
        : defaultRoutes(url),
    );
    renderApp("/");
    expect(await screen.findByRole("table", { name: /test results per stream/i })).toBeInTheDocument();
    const alert = await screen.findByRole("alert");
    expect(within(alert).getByText(/published ledger heads do not verify/i)).toBeInTheDocument();
  });
});

describe("Runs", () => {
  it("lists runs, pages with the cursor and applies filters", async () => {
    const fetchMock = mockApi(defaultRoutes);
    renderApp("/runs");
    const table = await screen.findByRole("table", { name: /runs recorded/i });
    expect(within(table).getByRole("link", { name: fx.RUN_FAIL })).toHaveAttribute("href", `/runs/${fx.RUN_FAIL}`);
    expect(screen.getByRole("link", { name: /next page/i })).toHaveAttribute(
      "href",
      `/runs?cursor=${encodeURIComponent(fx.runs.nextCursor ?? "")}`,
    );

    const verdict = screen.getByLabelText("Verdict");
    fireEvent.change(verdict, { target: { value: "FAIL" } });
    fireEvent.click(screen.getByRole("button", { name: /apply filters/i }));
    await waitFor(() =>
      expect(fetchMock.mock.calls.map((c) => String(c[0]))).toContain("/api/v1/runs?verdict=FAIL&limit=50"),
    );
  });
});

describe("Run detail", () => {
  it("shows the verifier's checks and links the report in a new tab", async () => {
    mockApi(defaultRoutes);
    const { container } = renderApp(`/runs/${fx.RUN_FAIL}`);
    const checks = await screen.findByRole("table", { name: /checks of the offline verifier/i });
    expect(within(checks).getByText("V12")).toBeInTheDocument();
    expect(within(checks).getByText("PASS with caveat")).toBeInTheDocument();
    const report = screen.getByRole("link", { name: /validation evidence report/i });
    expect(report).toHaveAttribute("href", `/api/v1/runs/${fx.RUN_FAIL}/report`);
    expect(report).toHaveAttribute("target", "_blank");
    expect(report).toHaveAttribute("rel", "noopener noreferrer");
    expect(container.querySelector("iframe")).toBeNull();
    expect(screen.getByText(/only operator-supplied trust is independent/i)).toBeInTheDocument();
    await expectNoAxeViolations(container);
  });

  it("states clearly when the pack does not verify and offers no report", async () => {
    mockApi((url) =>
      url.pathname.startsWith("/api/v1/runs/run_") ? { body: fx.runDetail(false) } : defaultRoutes(url),
    );
    renderApp(`/runs/${fx.RUN_FAIL}`);
    const alert = await screen.findByRole("alert");
    expect(within(alert).getByText("The pack does not verify.")).toBeInTheDocument();
    expect(within(alert).getByText(/1 of 3 checks failed/)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /validation evidence report/i })).toBeNull();
  });

  it("shows a 404 problem for a run the ledger does not record", async () => {
    mockApi((url) =>
      url.pathname.startsWith("/api/v1/runs/run_")
        ? { status: 404, body: fx.problem("not-found", 404, "the ledger has no run run_00") }
        : defaultRoutes(url),
    );
    renderApp("/runs/run_00000000000000000000000000000000");
    expect(await screen.findByText("the ledger has no run run_00")).toBeInTheDocument();
  });
});

describe("Drift and gaps", () => {
  it("shows issues and events with status text", async () => {
    const fetchMock = mockApi(defaultRoutes);
    const { container } = renderApp("/drift");
    const issues = await screen.findByRole("table", { name: /tracked drift issues/i });
    expect(within(issues).getByText("suspected")).toBeInTheDocument();
    expect(within(issues).getByText("present in 1 of the last 2")).toBeInTheDocument();
    const events = await screen.findByRole("table", { name: /drift status transitions/i });
    expect(within(events).getByText("new")).toBeInTheDocument();
    expect(fetchMock.mock.calls.map((c) => String(c[0]))).toContain("/api/v1/drift/issues?status=open");
    await expectNoAxeViolations(container);
  });

  it("lists gaps with their reason in words", async () => {
    mockApi(defaultRoutes);
    renderApp("/gaps");
    const table = await screen.findByRole("table", { name: /scheduled slots/i });
    expect(within(table).getByText("missed")).toBeInTheDocument();
    expect(within(table).getByText("the scheduler was not running")).toBeInTheDocument();
  });

  it("loads more gaps with the cursor until the last page", async () => {
    const second = {
      seq: 9,
      stream: "sim/chat/sim-chat-core/sim-list-all",
      recordedAt: "2026-12-03T09:00:05Z",
      from: "2026-12-03T09:00:00Z",
      to: "2026-12-03T09:00:00Z",
      slots: 1,
      reason: "failed" as const,
      detail: "attempts used up",
    };
    const fetchMock = mockApi((url) => {
      if (url.pathname !== "/api/v1/gaps") return defaultRoutes(url);
      return url.searchParams.get("cursor") === "c1"
        ? { body: { ...fx.gaps, gaps: [second], nextCursor: null } }
        : { body: { ...fx.gaps, nextCursor: "c1" } };
    });
    const { container } = renderApp("/gaps?stream=sim%2Fchat%2Fsim-chat-core%2Fsim-list-all");
    const table = await screen.findByRole("table", { name: /scheduled slots/i });
    expect(within(table).getAllByRole("row")).toHaveLength(2); // header + one gap
    expect(screen.getByText(/showing the first 1 gap; more are recorded/i)).toBeInTheDocument();
    await expectNoAxeViolations(container);
    fireEvent.click(screen.getByRole("button", { name: /load more gaps/i }));
    expect(await within(table).findByText("attempts used up")).toBeInTheDocument();
    expect(within(table).getAllByRole("row")).toHaveLength(3);
    expect(screen.getByText(/showing all 2 gaps/i)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /load more/i })).toBeNull();
    // The filter goes with every page; the cursor is passed back unchanged.
    expect(fetchMock.mock.calls.map((c) => String(c[0]))).toContain(
      "/api/v1/gaps?stream=sim%2Fchat%2Fsim-chat-core%2Fsim-list-all&cursor=c1",
    );
  });

  it("loads more drift events and issues independently", async () => {
    const event2 = {
      seq: 13,
      stream: "sim/chat/sim-chat-core/sim-list-all",
      signature: "COMP-004|general|m-reacted|r-thumbs|",
      rule: "COMP-004",
      from: "suspected" as const,
      to: "confirmed" as const,
      runId: fx.RUN_FAIL,
      at: "2026-12-16T09:00:00Z",
      configChanged: [],
    };
    const fetchMock = mockApi((url) => {
      const cursor = url.searchParams.get("cursor");
      if (url.pathname === "/api/v1/drift/events") {
        return cursor === "e1"
          ? { body: { ...fx.events, events: [event2], nextCursor: null } }
          : { body: { ...fx.events, nextCursor: "e1" } };
      }
      if (url.pathname === "/api/v1/drift/issues") return { body: { ...fx.issues, nextCursor: "i1" } };
      return defaultRoutes(url);
    });
    renderApp("/drift");
    const events = await screen.findByRole("table", { name: /drift status transitions/i });
    await screen.findByRole("button", { name: /load more issues/i });
    fireEvent.click(screen.getByRole("button", { name: /load more events/i }));
    await waitFor(() => expect(within(events).getAllByRole("row")).toHaveLength(3));
    expect(screen.queryByRole("button", { name: /load more events/i })).toBeNull();
    expect(screen.getByRole("button", { name: /load more issues/i })).toBeInTheDocument();
    const urls = fetchMock.mock.calls.map((c) => String(c[0]));
    expect(urls).toContain("/api/v1/drift/events?cursor=e1");
    expect(urls.filter((u) => u.includes("cursor=i1"))).toEqual([]);
  });

  it("shows no earlier pages when the ledger changed between pages, and starts again on request", async () => {
    let changed = false;
    mockApi((url) => {
      if (url.pathname !== "/api/v1/drift/issues") return defaultRoutes(url);
      if (url.searchParams.get("cursor") === "i1") {
        changed = true;
        return {
          status: 409,
          body: fx.problem(
            "ledger-changed",
            409,
            "the ledger has 1 new entries since the first page, so the drift issues may have changed state; start again from the first page (without cursor)",
          ),
        };
      }
      return { body: { ...fx.issues, nextCursor: changed ? null : "i1" } };
    });
    renderApp("/drift");
    await screen.findByRole("table", { name: /tracked drift issues/i });
    fireEvent.click(screen.getByRole("button", { name: /load more issues/i }));
    expect(await screen.findByText(/ledger changed while this list was being loaded/i)).toBeInTheDocument();
    expect(screen.queryByRole("table", { name: /tracked drift issues/i })).toBeNull();
    // The events list is not affected.
    expect(screen.getByRole("table", { name: /drift status transitions/i })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /load again from the first page/i }));
    const issues = await screen.findByRole("table", { name: /tracked drift issues/i });
    expect(within(issues).getAllByRole("row")).toHaveLength(2);
    expect(screen.getByText(/showing all 1 issue\./i)).toBeInTheDocument();
  });
});

describe("Provider changes", () => {
  it("says when no change watcher is configured (404)", async () => {
    mockApi((url) =>
      url.pathname === "/api/v1/changes"
        ? {
            status: 404,
            body: fx.problem("not-found", 404, "no change watcher is configured on this server (emserver --watch-dir)"),
          }
        : defaultRoutes(url),
    );
    renderApp("/changes");
    expect(await screen.findByRole("heading", { name: /no change watcher configured/i })).toBeInTheDocument();
    expect(screen.getAllByRole("link", { name: /atom drift feed/i })[0]).toHaveAttribute("href", "/api/v1/feed.atom");
  });

  it("never renders a non-http link and pages with nextBefore", async () => {
    mockApi(defaultRoutes);
    renderApp("/changes");
    const title = await screen.findByRole("heading", { name: "Harmless entry" });
    expect(within(title).queryByRole("link")).toBeNull();
    expect(screen.getByText("Drift candidate")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /older entries/i })).toHaveAttribute("href", "/changes?before=1");
  });

  it("shows an unverified change log prominently", async () => {
    mockApi((url) =>
      url.pathname === "/api/v1/changes"
        ? { status: 503, body: fx.problem("watch-log-unverified", 503, "changes.jsonl line 3: hash mismatch") }
        : defaultRoutes(url),
    );
    renderApp("/changes");
    const alert = await screen.findByRole("alert");
    expect(within(alert).getByText(/change log does not verify/i)).toBeInTheDocument();
  });
});

describe("Layout", () => {
  it("has landmarks, a skip link and a theme switch", async () => {
    mockApi(defaultRoutes);
    renderApp("/");
    expect(await screen.findByRole("banner")).toBeInTheDocument();
    expect(screen.getByRole("main")).toBeInTheDocument();
    expect(screen.getByRole("contentinfo")).toBeInTheDocument();
    expect(screen.getByRole("navigation", { name: "Main" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /skip to main content/i })).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Theme"), { target: { value: "dark" } });
    expect(document.documentElement.getAttribute("data-theme")).toBe("dark");
    expect(window.localStorage.getItem("em-theme")).toBe("dark");
    fireEvent.change(screen.getByLabelText("Theme"), { target: { value: "system" } });
    expect(window.localStorage.getItem("em-theme")).toBeNull();
    expect(await screen.findByText("test")).toBeInTheDocument();
  });

  it("shows a not-found page for unknown client routes", async () => {
    mockApi(defaultRoutes);
    renderApp("/no/such/page");
    expect(await screen.findByRole("heading", { name: "Page not found" })).toBeInTheDocument();
  });
});
