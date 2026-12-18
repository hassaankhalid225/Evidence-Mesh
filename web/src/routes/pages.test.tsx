import { describe, expect, it } from "vitest";
import {
  act,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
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
  const result = await axe.run(container, {
    rules: { "color-contrast": { enabled: false } },
  });
  expect(
    result.violations.map(
      (v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`,
    ),
  ).toEqual([]);
}

describe("Overview", () => {
  it("shows per-stream results with verdict text and the ledger state", async () => {
    mockApi(defaultRoutes);
    const { container } = renderApp("/");
    const table = await screen.findByRole("table", {
      name: /test results per stream/i,
    });
    expect(
      within(table).getByText("FAIL", { selector: "span" }),
    ).toBeInTheDocument();
    expect(
      within(table).getByText("PASS", { selector: "span" }),
    ).toBeInTheDocument();
    // Verdict badges carry an icon as well as text (never colour alone).
    expect(
      within(table)
        .getByText("FAIL", { selector: "span" })
        .querySelector("svg"),
    ).not.toBeNull();
    expect(within(table).getByText("1 open")).toBeInTheDocument();
    expect(within(table).getByText("2 slots")).toBeInTheDocument();
    expect(screen.getByText(fx.ledger.headHash)).toBeInTheDocument();
    expect(
      await screen.findByText(/no published ledger heads/i),
    ).toBeInTheDocument();
    await expectNoAxeViolations(container);
  });

  it("shows the provider × evidence-type matrix with status text and icon, links, and not tested cells", async () => {
    const withM365 = {
      ...fx.streams,
      streams: [
        ...fx.streams.streams,
        {
          stream: "m365/mail/m365-mail-core/graph-delta",
          runs: 0,
          pass: 0,
          warn: 0,
          fail: 0,
          inconclusive: 0,
          firstRunAt: null,
          lastRun: null,
          lastPass: null,
          openIssues: 0,
          gapSlots: 0,
        },
      ],
    };
    mockApi((url) =>
      url.pathname === "/api/v1/streams"
        ? { body: withM365 }
        : defaultRoutes(url),
    );
    const { container } = renderApp("/");
    const table = await screen.findByRole("table", {
      name: /latest test result per provider \(rows\) and evidence type/i,
    });
    // Rows are providers, columns evidence types, both as headers.
    expect(
      within(table)
        .getAllByRole("columnheader")
        .map((h) => h.textContent),
    ).toEqual(["Provider", "chat", "mail"]);
    expect(
      within(table)
        .getAllByRole("rowheader")
        .map((h) => h.textContent),
    ).toEqual(["m365", "sim"]);
    // The cell of a provider (row) and evidence type (column).
    const cell = (provider: string, column: number) => {
      const c = within(table)
        .getByRole("rowheader", { name: provider })
        .parentElement?.querySelectorAll("td")[column];
      if (!c) throw new Error(`no cell ${provider} ${column}`);
      return c;
    };
    const [m365Chat, m365Mail, simChat, simMail] = [
      cell("m365", 0),
      cell("m365", 1),
      cell("sim", 0),
      cell("sim", 1),
    ];
    // A combination without a test stream says "not tested"; so does a stream without a run.
    expect(m365Chat).toHaveTextContent(
      /^not tested \(no test stream for m365 \/ chat\)$/,
    );
    expect(
      within(m365Mail)
        .getByText("Not tested", { selector: "span" })
        .querySelector("svg"),
    ).not.toBeNull();
    expect(m365Mail).toHaveTextContent("no run recorded");
    // Status is text plus an icon, never colour alone.
    const fail = within(simChat).getByText("FAIL", { selector: "span" });
    expect(fail.querySelector("svg")).not.toBeNull();
    expect(
      within(simMail)
        .getByText("PASS", { selector: "span" })
        .querySelector("svg"),
    ).not.toBeNull();
    // Last run, last PASS, open drift issues and gaps link to their pages.
    expect(
      within(simChat).getByRole("link", {
        name: /^Run details\s*for sim \/ chat$/,
      }),
    ).toHaveAttribute("href", `/runs/${fx.RUN_FAIL}`);
    expect(
      within(simChat).getByRole("link", {
        name: /^PASS run\s*for sim \/ chat$/,
      }),
    ).toHaveAttribute("href", `/runs/${fx.RUN_PASS}`);
    expect(
      within(simChat).getByRole("link", {
        name: /^1 open drift issue\s*for sim \/ chat$/,
      }),
    ).toHaveAttribute(
      "href",
      "/drift?stream=sim%2Fchat%2Fsim-chat-core%2Fsim-list-all",
    );
    expect(
      within(simChat).getByRole("link", {
        name: /^2 gap slots\s*for sim \/ chat$/,
      }),
    ).toHaveAttribute(
      "href",
      "/gaps?stream=sim%2Fchat%2Fsim-chat-core%2Fsim-list-all",
    );
    expect(simMail).toHaveTextContent("no open drift issues");
    expect(screen.getByText(/most severe latest verdict/)).toBeInTheDocument();
    await expectNoAxeViolations(container);
  });

  it("shows when each stream last passed, linking an older PASS run", async () => {
    const neverPassed = {
      ...fx.streams,
      streams: [
        { ...fx.streams.streams[0], lastPass: null },
        fx.streams.streams[1],
      ],
    };
    mockApi((url) =>
      url.pathname === "/api/v1/streams"
        ? { body: fx.streams }
        : defaultRoutes(url),
    );
    const { unmount } = renderApp("/");
    const table = await screen.findByRole("table", {
      name: /test results per stream/i,
    });
    expect(
      within(table).getByRole("columnheader", { name: "Last PASS" }),
    ).toBeInTheDocument();
    // The failing stream's last PASS is an older run: it gets its own link. The passing stream's
    // last PASS is its last run, already linked.
    const passLinks = within(table).getAllByRole("link", { name: /^PASS run/ });
    expect(passLinks).toHaveLength(1);
    expect(passLinks[0]).toHaveAttribute("href", `/runs/${fx.RUN_PASS}`);
    unmount();
    mockApi((url) =>
      url.pathname === "/api/v1/streams"
        ? { body: neverPassed }
        : defaultRoutes(url),
    );
    renderApp("/");
    const again = await screen.findByRole("table", {
      name: /test results per stream/i,
    });
    expect(within(again).getByText("never passed")).toBeInTheDocument();
  });

  it("shows the ledger-unverified problem prominently and no data", async () => {
    mockApi((url) =>
      url.pathname === "/api/v1/health" ? defaultRoutes(url) : ledgerBroken,
    );
    renderApp("/");
    const alert = await screen.findByRole("alert");
    expect(
      within(alert).getByRole("heading", {
        name: /drift ledger does not verify\. no data is shown/i,
      }),
    ).toBeInTheDocument();
    expect(
      within(alert).getByText(/entry content does not match its hash/),
    ).toBeInTheDocument();
    expect(
      within(alert).getByText(
        "https://evidencemesh.io/problems/ledger-unverified",
      ),
    ).toBeInTheDocument();
    expect(screen.queryByRole("table")).toBeNull();
    // The heads check would fail for the same reason; it is not shown twice.
    expect(screen.getAllByRole("alert")).toHaveLength(1);
  });

  it("drops data it showed before once the ledger stops verifying (never stale data)", async () => {
    let broken = false;
    mockApi((url) =>
      broken && url.pathname !== "/api/v1/health"
        ? ledgerBroken
        : defaultRoutes(url),
    );
    const { queryClient } = renderApp("/");
    expect(
      await screen.findByRole("table", { name: /test results per stream/i }),
    ).toBeInTheDocument();
    broken = true;
    await act(async () => {
      await queryClient.refetchQueries();
    });
    await waitFor(() => expect(screen.queryByRole("table")).toBeNull());
    expect(screen.queryByText("sim / chat")).toBeNull();
    expect(
      screen.getByRole("heading", { name: /no data is shown/i }),
    ).toBeInTheDocument();
    // Every other cached ledger response is gone too.
    expect(
      queryClient
        .getQueryCache()
        .findAll({ queryKey: ["ledger"] })
        .filter((q) => q.state.status === "success"),
    ).toEqual([]);
  });

  it("never shows cached data from before the page was opened", async () => {
    mockApi(
      (url) =>
        url.pathname === "/api/v1/health" ? defaultRoutes(url) : ledgerBroken,
      100,
    );
    renderApp("/runs", (client) => {
      client.setQueryData(["ledger", "runs", { limit: 50 }], fx.runs);
      client.setQueryData(["ledger", "streams"], fx.streams);
    });
    expect(
      await screen.findByRole("heading", { name: "Runs" }),
    ).toBeInTheDocument();
    // While the page's own request is in flight, the cached runs are not shown.
    expect(screen.getByText(/loading runs/i)).toBeInTheDocument();
    expect(screen.queryByRole("table")).toBeNull();
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    expect(screen.queryByRole("table")).toBeNull();
    expect(screen.queryByText(fx.RUN_FAIL)).toBeNull();
  });

  it("flags published heads that the served ledger does not contain", async () => {
    mockApi((url) =>
      url.pathname === "/api/v1/heads"
        ? { body: fx.headsInconsistent }
        : defaultRoutes(url),
    );
    renderApp("/");
    const alert = await screen.findByRole("alert");
    expect(
      within(alert).getByText(/does not contain every published head/i),
    ).toBeInTheDocument();
    expect(
      within(alert).getByText(/ledger entry 9 has a different hash/),
    ).toBeInTheDocument();
  });

  it("shows a heads problem without hiding the stream results", async () => {
    mockApi((url) =>
      url.pathname === "/api/v1/heads"
        ? {
            status: 503,
            body: fx.problem(
              "heads-unverified",
              503,
              "heads.jsonl line 1: bad signature",
            ),
          }
        : defaultRoutes(url),
    );
    renderApp("/");
    expect(
      await screen.findByRole("table", { name: /test results per stream/i }),
    ).toBeInTheDocument();
    const alert = await screen.findByRole("alert");
    expect(
      within(alert).getByText(/published ledger heads do not verify/i),
    ).toBeInTheDocument();
  });
});

describe("Navigation", () => {
  it("moves focus to the new page's heading after client-side navigation, not on first load", async () => {
    mockApi(defaultRoutes);
    renderApp("/");
    const overview = await screen.findByRole("heading", {
      level: 1,
      name: "Overview",
    });
    expect(overview).not.toHaveFocus();
    const nav = screen.getByRole("navigation", { name: "Main" });
    fireEvent.click(within(nav).getByRole("link", { name: "Gaps" }));
    const gaps = await screen.findByRole("heading", { level: 1, name: "Gaps" });
    await waitFor(() => expect(gaps).toHaveFocus());
  });
});

describe("Runs", () => {
  it("lists runs, pages with the cursor and applies filters", async () => {
    const fetchMock = mockApi(defaultRoutes);
    renderApp("/runs");
    const table = await screen.findByRole("table", { name: /runs recorded/i });
    expect(
      within(table).getByRole("link", { name: fx.RUN_FAIL }),
    ).toHaveAttribute("href", `/runs/${fx.RUN_FAIL}`);
    expect(screen.getByRole("link", { name: /next page/i })).toHaveAttribute(
      "href",
      `/runs?cursor=${encodeURIComponent(fx.runs.nextCursor ?? "")}`,
    );

    const verdict = screen.getByLabelText("Verdict");
    fireEvent.change(verdict, { target: { value: "FAIL" } });
    fireEvent.click(screen.getByRole("button", { name: /apply filters/i }));
    await waitFor(() =>
      expect(fetchMock.mock.calls.map((c) => String(c[0]))).toContain(
        "/api/v1/runs?verdict=FAIL&limit=50",
      ),
    );
  });
});

describe("Run detail", () => {
  it("shows the verifier's checks and links the report in a new tab", async () => {
    mockApi(defaultRoutes);
    const { container } = renderApp(`/runs/${fx.RUN_FAIL}`);
    const checks = await screen.findByRole("table", {
      name: /checks of the offline verifier/i,
    });
    expect(within(checks).getByText("V12")).toBeInTheDocument();
    expect(within(checks).getByText("PASS with caveat")).toBeInTheDocument();
    const report = screen.getByRole("link", {
      name: /validation evidence report/i,
    });
    expect(report).toHaveAttribute(
      "href",
      `/api/v1/runs/${fx.RUN_FAIL}/report`,
    );
    expect(report).toHaveAttribute("target", "_blank");
    expect(report).toHaveAttribute("rel", "noopener noreferrer");
    expect(container.querySelector("iframe")).toBeNull();
    expect(
      screen.getByText(/only operator-supplied trust is independent/i),
    ).toBeInTheDocument();
    await expectNoAxeViolations(container);
  });

  it("offers the evidence pack and the PDF report as plain download links", async () => {
    const fetchMock = mockApi(defaultRoutes);
    renderApp(`/runs/${fx.RUN_FAIL}`);
    const pack = await screen.findByRole("link", {
      name: "Download evidence pack (ZIP)",
    });
    expect(pack).toHaveAttribute("href", `/api/v1/runs/${fx.RUN_FAIL}/pack`);
    expect(pack).toHaveAttribute("download");
    expect(pack).not.toHaveAttribute("target");
    const pdf = screen.getByRole("link", { name: "Download report (PDF)" });
    expect(pdf).toHaveAttribute(
      "href",
      `/api/v1/runs/${fx.RUN_FAIL}/report.pdf`,
    );
    expect(pdf).toHaveAttribute("download");
    // Keyboard: both are ordinary links in the tab order.
    for (const link of [pack, pdf]) {
      expect(link.tabIndex).toBe(0);
      link.focus();
      expect(link).toHaveFocus();
    }
    expect(
      screen.getByText(
        new RegExp(
          `emverify --key root.pub.pem --tsa-root tsa-root.pem ${fx.RUN_FAIL}`,
        ),
      ),
    ).toBeInTheDocument();
    // The app never fetches the downloads itself; the browser does, with the session cookie.
    const fetched = fetchMock.mock.calls.map((c) => String(c[0]));
    expect(fetched.some((u) => u.endsWith("/pack") || u.endsWith(".pdf"))).toBe(
      false,
    );
  });

  it("states clearly when the pack does not verify and offers no report", async () => {
    mockApi((url) =>
      url.pathname.startsWith("/api/v1/runs/run_")
        ? { body: fx.runDetail(false) }
        : defaultRoutes(url),
    );
    renderApp(`/runs/${fx.RUN_FAIL}`);
    const alert = await screen.findByRole("alert");
    expect(
      within(alert).getByText("The pack does not verify."),
    ).toBeInTheDocument();
    expect(within(alert).getByText(/1 of 3 checks failed/)).toBeInTheDocument();
    expect(
      screen.queryByRole("link", { name: /validation evidence report/i }),
    ).toBeNull();
    expect(screen.queryByRole("link", { name: /download/i })).toBeNull();
    expect(
      screen.getByText(/no report and no evidence pack download/i),
    ).toBeInTheDocument();
    expect(screen.queryByText(/emverify --key/)).toBeNull();
  });

  it("names the seeded items a SEED_INCOMPLETE run could not read back", async () => {
    const d = fx.runDetail(true);
    if (d.manifest === null) throw new Error("fixture has no manifest");
    const seedIncomplete = {
      ...d,
      run: { ...d.run, verdict: "SEED_INCOMPLETE" as const },
      manifest: {
        ...d.manifest,
        verdict: "SEED_INCOMPLETE" as const,
        seedCheck: {
          method: "GET /api/items/{id}",
          items: 65,
          verified: 63,
          complete: false,
          missing: ["m-original", "m-thread-root"],
          mismatched: [],
        },
      },
      verification: {
        ...d.verification,
        recomputedVerdict: "SEED_INCOMPLETE" as const,
      },
    };
    mockApi((url) =>
      url.pathname.startsWith("/api/v1/runs/run_")
        ? { body: seedIncomplete }
        : defaultRoutes(url),
    );
    const { container } = renderApp(`/runs/${fx.RUN_FAIL}`);
    const note = await screen.findByRole("note");
    expect(within(note).getByText(/SEED_INCOMPLETE/)).toBeInTheDocument();
    expect(
      within(note).getByText("m-original, m-thread-root"),
    ).toBeInTheDocument();
    expect(
      screen.getByText(/63 of 65 seeded items read back as planted/),
    ).toBeInTheDocument();
    expect(
      screen.getAllByText("SEED_INCOMPLETE", { selector: "span" }).length,
    ).toBeGreaterThan(0);
    await expectNoAxeViolations(container);
  });

  it("shows the assessment of compliance with the pre-registered acceptance criteria", async () => {
    mockApi(defaultRoutes);
    renderApp(`/runs/${fx.RUN_FAIL}`);
    expect(
      await screen.findByText(/1 of 17 pre-registered criteria not met/),
    ).toBeInTheDocument();
    expect(screen.getByText("AC-COMP-004")).toBeInTheDocument();
  });

  it("shows each path and the cross-path comparison of a dual-path run", async () => {
    const d = fx.runDetail(true);
    if (d.manifest === null) throw new Error("fixture has no manifest");
    const dual = {
      ...d,
      manifest: {
        ...d.manifest,
        ruleSet: "rs-1.5.0",
        dualPath: {
          paths: [
            {
              path: "A",
              recipe: "sim-list-all",
              method: "list",
              verdict: "PASS" as const,
              expectedItems: 5,
              collectedItems: 5,
              matchedItems: 5,
              findings: 0,
              findingsByRule: [],
              signatures: [],
            },
            {
              path: "B",
              recipe: "sim-export-all",
              method: "export",
              verdict: "FAIL" as const,
              expectedItems: 5,
              collectedItems: 4,
              matchedItems: 4,
              findings: 1,
              findingsByRule: [{ rule: "COMP-001", count: 1 }],
              signatures: ["COMP-001|general|f-5|||B"],
            },
          ],
          crossPath: {
            itemsCompared: 5,
            inBoth: 4,
            onlyA: 1,
            onlyB: 0,
            childrenCompared: 0,
            valuesCompared: 40,
            disagreements: 1,
            verdict: "FAIL" as const,
            signatures: ["XPATH-001|general|f-5||"],
          },
        },
      },
    };
    mockApi((url) =>
      url.pathname.startsWith("/api/v1/runs/run_")
        ? { body: dual }
        : defaultRoutes(url),
    );
    const { container } = renderApp(`/runs/${fx.RUN_FAIL}`);
    const table = await screen.findByRole("table", {
      name: /each path reconciled against the ground truth/i,
    });
    expect(within(table).getByText("sim-export-all")).toBeInTheDocument();
    expect(
      within(table).getByText("PASS", { selector: "span" }),
    ).toBeInTheDocument();
    expect(
      within(table).getByText("COMP-001|general|f-5|||B"),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        /4 of 5 items in scope returned by both paths, 1 only by path A, 0 only by path B/,
      ),
    ).toBeInTheDocument();
    expect(screen.getByText("XPATH-001|general|f-5||")).toBeInTheDocument();
    await expectNoAxeViolations(container);
  });

  it("says when a run's plan pre-registers no acceptance criteria", async () => {
    const d = fx.runDetail(true);
    if (d.manifest === null) throw new Error("fixture has no manifest");
    const older = {
      ...d,
      manifest: { ...d.manifest, criteriaAssessment: null },
    };
    mockApi((url) =>
      url.pathname.startsWith("/api/v1/runs/run_")
        ? { body: older }
        : defaultRoutes(url),
    );
    renderApp(`/runs/${fx.RUN_FAIL}`);
    expect(await screen.findByText(/none pre-registered/)).toBeInTheDocument();
  });

  it("shows a 404 problem for a run the ledger does not record", async () => {
    mockApi((url) =>
      url.pathname.startsWith("/api/v1/runs/run_")
        ? {
            status: 404,
            body: fx.problem("not-found", 404, "the ledger has no run run_00"),
          }
        : defaultRoutes(url),
    );
    renderApp("/runs/run_00000000000000000000000000000000");
    expect(
      await screen.findByText("the ledger has no run run_00"),
    ).toBeInTheDocument();
  });
});

describe("Drift and gaps", () => {
  it("shows issues and events with status text", async () => {
    const fetchMock = mockApi(defaultRoutes);
    const { container } = renderApp("/drift");
    const issues = await screen.findByRole("table", {
      name: /tracked drift issues/i,
    });
    expect(within(issues).getByText("suspected")).toBeInTheDocument();
    expect(
      within(issues).getByText("present in 1 of the last 2"),
    ).toBeInTheDocument();
    const events = await screen.findByRole("table", {
      name: /drift status transitions/i,
    });
    expect(within(events).getByText("new")).toBeInTheDocument();
    expect(fetchMock.mock.calls.map((c) => String(c[0]))).toContain(
      "/api/v1/drift/issues?status=open&limit=50",
    );
    await expectNoAxeViolations(container);
  });

  it("lists gaps with their reason in words", async () => {
    mockApi(defaultRoutes);
    renderApp("/gaps");
    const table = await screen.findByRole("table", {
      name: /scheduled slots/i,
    });
    expect(within(table).getByText("missed")).toBeInTheDocument();
    expect(
      within(table).getByText("the scheduler was not running"),
    ).toBeInTheDocument();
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
    const { container } = renderApp(
      "/gaps?stream=sim%2Fchat%2Fsim-chat-core%2Fsim-list-all",
    );
    const table = await screen.findByRole("table", {
      name: /scheduled slots/i,
    });
    expect(within(table).getAllByRole("row")).toHaveLength(2); // header + one gap
    expect(
      screen.getByText(/showing the first 1 gap; more are recorded/i),
    ).toBeInTheDocument();
    await expectNoAxeViolations(container);
    fireEvent.click(screen.getByRole("button", { name: /load more gaps/i }));
    expect(
      await within(table).findByText("attempts used up"),
    ).toBeInTheDocument();
    expect(within(table).getAllByRole("row")).toHaveLength(3);
    expect(screen.getByText(/showing all 2 gaps/i)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /load more/i })).toBeNull();
    // The filter goes with every page; the cursor is passed back unchanged.
    expect(fetchMock.mock.calls.map((c) => String(c[0]))).toContain(
      "/api/v1/gaps?stream=sim%2Fchat%2Fsim-chat-core%2Fsim-list-all&limit=50&cursor=c1",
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
      planChanged: null,
    };
    const fetchMock = mockApi((url) => {
      const cursor = url.searchParams.get("cursor");
      if (url.pathname === "/api/v1/drift/events") {
        return cursor === "e1"
          ? { body: { ...fx.events, events: [event2], nextCursor: null } }
          : { body: { ...fx.events, nextCursor: "e1" } };
      }
      if (url.pathname === "/api/v1/drift/issues")
        return { body: { ...fx.issues, nextCursor: "i1" } };
      return defaultRoutes(url);
    });
    renderApp("/drift");
    const events = await screen.findByRole("table", {
      name: /drift status transitions/i,
    });
    await screen.findByRole("button", { name: /load more issues/i });
    fireEvent.click(screen.getByRole("button", { name: /load more events/i }));
    await waitFor(() =>
      expect(within(events).getAllByRole("row")).toHaveLength(3),
    );
    expect(
      screen.queryByRole("button", { name: /load more events/i }),
    ).toBeNull();
    expect(
      screen.getByRole("button", { name: /load more issues/i }),
    ).toBeInTheDocument();
    const urls = fetchMock.mock.calls.map((c) => String(c[0]));
    expect(urls).toContain("/api/v1/drift/events?limit=50&cursor=e1");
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
    expect(
      await screen.findByText(
        /ledger changed while this list was being loaded/i,
      ),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("table", { name: /tracked drift issues/i }),
    ).toBeNull();
    // The events list is not affected.
    expect(
      screen.getByRole("table", { name: /drift status transitions/i }),
    ).toBeInTheDocument();
    fireEvent.click(
      screen.getByRole("button", { name: /load again from the first page/i }),
    );
    const issues = await screen.findByRole("table", {
      name: /tracked drift issues/i,
    });
    expect(within(issues).getAllByRole("row")).toHaveLength(2);
    expect(screen.getByText(/showing all 1 issue\./i)).toBeInTheDocument();
  });
});

/** The first element; fails the test when there is none (no non-null assertions). */
function first<T>(list: readonly T[]): T {
  const v = list[0];
  if (v === undefined) throw new Error("empty list");
  return v;
}

describe("Drift issue detail", () => {
  const issuePath = `/drift/issue?stream=${encodeURIComponent(fx.issueDetail().issue.stream)}&signature=${encodeURIComponent(
    fx.issueDetail().issue.signature,
  )}`;
  const withDetail =
    (detail: unknown, status = 200) =>
    (url: URL) =>
      url.pathname === "/api/v1/drift/issues/detail"
        ? { status, body: detail }
        : defaultRoutes(url);

  it("is linked from the drift page's issues and events", async () => {
    mockApi(defaultRoutes);
    renderApp("/drift");
    const issues = await screen.findByRole("table", {
      name: /tracked drift issues/i,
    });
    const link = within(issues).getByRole("link", {
      name: first(fx.issues.issues).signature,
    });
    const href = new URL(link.getAttribute("href") ?? "", "http://localhost");
    expect(href.pathname).toBe("/drift/issue");
    expect(href.searchParams.get("stream")).toBe(
      first(fx.issues.issues).stream,
    );
    expect(href.searchParams.get("signature")).toBe(
      first(fx.issues.issues).signature,
    );
    const events = await screen.findByRole("table", {
      name: /drift status transitions/i,
    });
    expect(
      within(events).getByRole("link", {
        name: first(fx.events.events).signature,
      }),
    ).toHaveAttribute("href", link.getAttribute("href"));
  });

  it("shows what changed, since when, before / after and our configuration", async () => {
    const fetchMock = mockApi(withDetail(fx.issueDetail()));
    const { container } = renderApp(issuePath);
    expect(
      await screen.findByText(
        "Fires when: The edit flag or prior versions the provider is declared to expose are missing or wrong.",
      ),
    ).toBeInTheDocument();
    const call = fetchMock.mock.calls
      .map((c) => new URL(String(c[0]), "http://localhost"))
      .find((u) => u.pathname === "/api/v1/drift/issues/detail");
    expect(call?.searchParams.get("signature")).toBe(
      "MEAN-002|general|m-edited||edited",
    );
    expect(call?.searchParams.get("stream")).toBe(
      "sim/chat/sim-chat-core/sim-list-all",
    );

    // Header: status in words, open since with an age.
    expect(screen.getByText("Open since")).toBeInTheDocument();
    expect(
      screen.getAllByText("2026-12-15 22:51:59 UTC").length,
    ).toBeGreaterThan(0);
    expect(
      screen.getByText(
        /\(\d+ (day|hour|minute)s? .*ago\)|\(\d+ (day|hour|minute)s? ago\)/,
      ),
    ).toBeInTheDocument();
    expect(screen.getByText("critical, meaning")).toBeInTheDocument();

    // Runs compared and findings.
    const runs = screen.getByRole("table", {
      name: /runs this page compares/i,
    });
    expect(within(runs).getAllByText("pack verified")).toHaveLength(3);
    const findings = screen.getByRole("table", {
      name: /findings with this signature/i,
    });
    expect(
      within(findings).getAllByText(/collection does not show it as edited/),
    ).toHaveLength(1);
    // Each finding names its category, request rows and raw capture (FR-ENG-06).
    expect(
      within(findings).getByText(
        "misinterpretation; request 3; capture 939393939393…",
      ),
    ).toBeInTheDocument();
    const items = screen.getByRole("table", { name: /items the issue names/i });
    expect(
      within(items).getByText("EM1-ae843708-m-edited"),
    ).toBeInTheDocument();

    // Before / after: changed lines carry - and + as text, and words for screen readers.
    const diff = screen.getByRole("table", {
      name: /canonical record of item m-edited/i,
    });
    const cells = within(diff).getAllByRole("cell");
    const removed = cells.filter((c) =>
      c.textContent?.includes('"edited": true'),
    );
    const added = cells.filter((c) =>
      c.textContent?.includes('"edited": false'),
    );
    expect(removed).toHaveLength(1);
    expect(added).toHaveLength(1);
    expect(first(removed).textContent?.startsWith("-")).toBe(true);
    expect(first(added).textContent?.startsWith("+")).toBe(true);
    expect(first(removed).textContent).toContain("removed:");
    expect(first(added).textContent).toContain("added:");
    expect(
      screen.getByText("2 lines removed, 2 lines added (marked - and +)."),
    ).toBeInTheDocument();
    expect(
      screen.getByText("GET /api/containers/c_1/items?limit=10"),
    ).toBeInTheDocument();

    // Our configuration: plainly says nothing on our side changed.
    expect(screen.getByText("No change on our side")).toBeInTheDocument();
    const config = screen.getByRole("table", {
      name: /configuration fingerprint components/i,
    });
    expect(within(config).getAllByText("same")).toHaveLength(9);

    // State history.
    const history = screen.getByRole("table", {
      name: /status transitions of this issue/i,
    });
    expect(within(history).getByText("new")).toBeInTheDocument();
    expect(within(history).getAllByText("confirmed").length).toBeGreaterThan(0);
    await expectNoAxeViolations(container);
  });

  it("says when our configuration changed", async () => {
    const d = fx.issueDetail();
    d.configuration.firstSeen = {
      ...d.configuration.firstSeen,
      sha256: "d6".repeat(32),
    };
    d.configuration.firstSeen.components = {
      ...d.configuration.firstSeen.components,
      collector: "c9".repeat(32),
    };
    d.configuration.changed = ["collector"];
    mockApi(withDetail(d));
    renderApp(issuePath);
    const section = await screen.findByRole("region", {
      name: "Our configuration",
    });
    expect(
      within(section).getByText("Our configuration changed"),
    ).toBeInTheDocument();
    expect(
      within(section).getByText(/may come from our side/),
    ).toBeInTheDocument();
    const config = within(section).getByRole("table", {
      name: /configuration fingerprint components/i,
    });
    const row = within(config).getByRole("row", { name: /collector/ });
    expect(within(row).getByText("changed")).toBeInTheDocument();
  });

  it("shows nothing it cannot back: no baseline, an unverified pack, a resolved issue", async () => {
    const d = fx.issueDetail();
    d.issue.status = "resolved";
    d.openSince = null;
    d.resolvedAt = "2026-12-16T01:00:00Z";
    d.baseline = null;
    d.configuration = {
      baseline: null,
      firstSeen: d.configuration.firstSeen,
      compared: false,
      changed: [],
    };
    d.firstSeenRun = {
      ...d.firstSeenRun,
      pack: {
        state: "unverified",
        detail: "the pack does not verify (failed: V12 Collection integrity)",
      },
      findings: [],
    };
    d.lastSeenRun = d.firstSeenRun;
    d.items = [{ ...first(d.items), before: null, after: null }];
    d.rule = null;
    const { container } = (mockApi(withDetail(d)), renderApp(issuePath));
    expect(await screen.findByText("Resolved")).toBeInTheDocument();
    expect(screen.queryByText("Open since")).toBeNull();
    expect(screen.getByText(/rule catalogue has no rule/)).toBeInTheDocument();
    const runs = screen.getByRole("table", {
      name: /runs this page compares/i,
    });
    expect(
      within(runs).getByText(/none: the stream has no PASS run/),
    ).toBeInTheDocument();
    expect(within(runs).getAllByText("pack does not verify")).toHaveLength(2);
    expect(
      screen.getByText(/no pack of a run that saw the issue verified/i),
    ).toBeInTheDocument();
    expect(screen.getByText(/No record to compare/)).toBeInTheDocument();
    expect(
      screen.queryByRole("table", { name: /canonical record/i }),
    ).toBeNull();
    expect(
      screen.getByText(/Not compared: there is no baseline run/),
    ).toBeInTheDocument();
    expect(screen.queryByText("No change on our side")).toBeNull();
    await expectNoAxeViolations(container);
  });

  it("shows linked provider changes with who linked them, and says when there are none", async () => {
    const d = fx.issueDetail();
    d.changeLinks = {
      state: "verified",
      links: [
        {
          type: "candidate",
          linker: "A. Analyst",
          rationale: "enum change in the same week as the drift",
          at: "2026-12-16T09:00:00Z",
          fromSuggestion: true,
          changeId: "000000000000000000000002",
          change: {
            seq: 1,
            id: "000000000000000000000002",
            source: "example-rss",
            providers: ["sim"],
            kind: "feed-item",
            title: "Edit flag no longer returned",
            link: "https://example.test/notes",
            candidate: [],
            observedAt: "2026-12-16T08:00:00Z",
          },
        },
        {
          type: "documented",
          linker: "B. Analyst",
          rationale: "entry was removed from the change log later",
          at: "2026-12-16T10:00:00Z",
          fromSuggestion: false,
          changeId: "0000000000000000000000ff",
          change: null,
        },
      ],
    } as typeof d.changeLinks;
    const { container, unmount } =
      (mockApi(withDetail(d)), renderApp(issuePath));
    const section = await screen.findByRole("region", {
      name: "Linked provider changes",
    });
    const link = within(section).getByRole("link", {
      name: /Edit flag no longer returned/,
    });
    expect(link).toHaveAttribute("href", "https://example.test/notes");
    expect(link).toHaveAttribute("rel", "noopener noreferrer");
    expect(within(section).getByText(/A\. Analyst/)).toBeInTheDocument();
    expect(
      within(section).getByText(/confirming a machine suggestion/),
    ).toBeInTheDocument();
    expect(
      within(section).getByText(/not in the change log/),
    ).toBeInTheDocument();
    await expectNoAxeViolations(container);
    unmount();

    for (const [state, text] of [
      ["not-configured", /no change watcher/],
      [
        "unverified",
        /Links are not shown: the change watcher's link log does not verify/,
      ],
      ["verified", /No provider change has been linked/],
    ] as const) {
      const e = fx.issueDetail();
      e.changeLinks = {
        state,
        links: [],
        ...(state === "unverified"
          ? { detail: "the change watcher's link log does not verify" }
          : {}),
      };
      const r = (mockApi(withDetail(e)), renderApp(issuePath));
      const s = await screen.findByRole("region", {
        name: "Linked provider changes",
      });
      expect(within(s).getByText(text)).toBeInTheDocument();
      r.unmount();
    }
  });

  it("offers the Change Event as JSON and HTML downloads, and none when its input does not verify", async () => {
    const d = fx.issueDetail();
    const { container, unmount } =
      (mockApi(withDetail(d)), renderApp(issuePath));
    const section = await screen.findByRole("region", {
      name: "Export Change Event",
    });
    for (const [name, format] of [
      [/Download Change Event \(JSON\)/, "json"],
      [/Download Change Event \(HTML\)/, "html"],
    ] as const) {
      const link = within(section).getByRole("link", { name });
      expect(link).toHaveAttribute("download");
      const href = new URL(link.getAttribute("href") ?? "", "http://localhost");
      expect(href.pathname).toBe("/api/v1/drift/issues/change-event");
      expect(href.searchParams.get("stream")).toBe(d.issue.stream);
      expect(href.searchParams.get("signature")).toBe(d.issue.signature);
      expect(href.searchParams.get("format")).toBe(format);
    }
    expect(
      within(section).getByText(/potential to influence results\?/),
    ).toBeInTheDocument();
    expect(screen.queryByText(/not shown on this page yet/)).toBeNull();
    await expectNoAxeViolations(container);
    unmount();

    // A run pack that does not verify, or change watcher logs that do not verify: no download.
    const unverifiedPack = fx.issueDetail();
    unverifiedPack.lastSeenRun = {
      ...unverifiedPack.lastSeenRun,
      pack: { state: "unverified", detail: "the pack does not verify" },
    };
    const unverifiedLinks = fx.issueDetail();
    unverifiedLinks.changeLinks = {
      state: "unverified",
      detail: "the link log does not verify",
      links: [],
    };
    for (const [e, text] of [
      [unverifiedPack, /run pack of a run that recorded a transition/],
      [unverifiedLinks, /change watcher's logs do not verify/],
    ] as const) {
      const r = (mockApi(withDetail(e)), renderApp(issuePath));
      const s = await screen.findByRole("region", {
        name: "Export Change Event",
      });
      expect(within(s).getByText(text)).toBeInTheDocument();
      expect(
        within(s).queryByRole("link", { name: /Download Change Event/ }),
      ).toBeNull();
      r.unmount();
    }
  });

  it("shows the server's 404 problem and asks for an issue when none is selected", async () => {
    const fetchMock = mockApi(
      withDetail(
        fx.problem(
          "not-found",
          404,
          "the ledger tracks no drift issue with this signature",
        ),
        404,
      ),
    );
    const { unmount } = renderApp(issuePath);
    expect(
      await screen.findByText(
        "the ledger tracks no drift issue with this signature",
      ),
    ).toBeInTheDocument();
    unmount();
    fetchMock.mockClear();
    renderApp("/drift/issue");
    expect(await screen.findByText(/No issue selected/)).toBeInTheDocument();
    expect(
      fetchMock.mock.calls
        .map((c) => String(c[0]))
        .some((u) => u.includes("/drift/issues/detail")),
    ).toBe(false);
  });
});

describe("Provider changes", () => {
  it("says when no change watcher is configured (404)", async () => {
    mockApi((url) =>
      url.pathname === "/api/v1/changes"
        ? {
            status: 404,
            body: fx.problem(
              "not-found",
              404,
              "no change watcher is configured on this server (emserver --watch-dir)",
            ),
          }
        : defaultRoutes(url),
    );
    renderApp("/changes");
    expect(
      await screen.findByRole("heading", {
        name: /no change watcher configured/i,
      }),
    ).toBeInTheDocument();
    expect(
      screen.getAllByRole("link", { name: /atom drift feed/i })[0],
    ).toHaveAttribute("href", "/api/v1/feed.atom");
    expect(
      screen.getByRole("link", { name: /json feed version/i }),
    ).toHaveAttribute("href", "/api/v1/feed.json");
  });

  it("never renders a non-http link and pages with nextBefore", async () => {
    mockApi(defaultRoutes);
    renderApp("/changes");
    const title = await screen.findByRole("heading", {
      name: "Harmless entry",
    });
    expect(within(title).queryByRole("link")).toBeNull();
    expect(screen.getByText("Drift candidate")).toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: /older entries/i }),
    ).toHaveAttribute("href", "/changes?before=1");
  });

  it("shows an unverified change log prominently", async () => {
    mockApi((url) =>
      url.pathname === "/api/v1/changes"
        ? {
            status: 503,
            body: fx.problem(
              "watch-log-unverified",
              503,
              "changes.jsonl line 3: hash mismatch",
            ),
          }
        : defaultRoutes(url),
    );
    renderApp("/changes");
    const alert = await screen.findByRole("alert");
    expect(
      within(alert).getByText(/change log does not verify/i),
    ).toBeInTheDocument();
  });
});

describe("Layout", () => {
  it("has landmarks, a skip link and a theme switch", async () => {
    mockApi(defaultRoutes);
    renderApp("/");
    expect(await screen.findByRole("banner")).toBeInTheDocument();
    expect(screen.getByRole("main")).toBeInTheDocument();
    expect(screen.getByRole("contentinfo")).toBeInTheDocument();
    expect(
      screen.getByRole("navigation", { name: "Main" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: /skip to main content/i }),
    ).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Theme"), {
      target: { value: "dark" },
    });
    expect(document.documentElement.getAttribute("data-theme")).toBe("dark");
    expect(window.localStorage.getItem("em-theme")).toBe("dark");
    fireEvent.change(screen.getByLabelText("Theme"), {
      target: { value: "system" },
    });
    expect(window.localStorage.getItem("em-theme")).toBeNull();
    expect(await screen.findByText("test")).toBeInTheDocument();
  });

  it("shows a not-found page for unknown client routes", async () => {
    mockApi(defaultRoutes);
    renderApp("/no/such/page");
    expect(
      await screen.findByRole("heading", { name: "Page not found" }),
    ).toBeInTheDocument();
  });
});
