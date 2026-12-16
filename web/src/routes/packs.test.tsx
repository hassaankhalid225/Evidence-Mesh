import { describe, expect, it, vi } from "vitest";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import axe from "axe-core";
import { mockApi, renderApp } from "../test/render";
import * as fx from "../test/fixtures";

const routes =
  (preview = fx.packPreview()) =>
  (url: URL) => {
    switch (url.pathname) {
      case "/api/v1/health":
        return { body: { status: "ok", version: "test", api: "v1" } };
      case "/api/v1/streams":
        return { body: fx.streams };
      case "/api/v1/packs/preview":
        return { body: preview };
      default:
        return undefined;
    }
  };

const previewCalls = (fetchMock: ReturnType<typeof mockApi>) =>
  fetchMock.mock.calls
    .map((c) => new URL(String(c[0]), "http://localhost"))
    .filter((u) => u.pathname === "/api/v1/packs/preview");

function defined<T>(v: T | undefined, what: string): T {
  if (v === undefined) throw new Error(`missing ${what}`);
  return v;
}

async function expectNoAxeViolations(container: HTMLElement) {
  const result = await axe.run(container, { rules: { "color-contrast": { enabled: false } } });
  expect(result.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`)).toEqual([]);
}

describe("Packs", () => {
  it("is in the main navigation and asks for a period before requesting anything", async () => {
    const fetchMock = mockApi(routes());
    const { container } = renderApp("/packs");
    expect(
      await screen.findByRole("heading", { level: 1, name: /period validation evidence pack/i }),
    ).toBeInTheDocument();
    const nav = screen.getByRole("navigation", { name: "Main" });
    expect(within(nav).getByRole("link", { name: "Period packs" })).toHaveAttribute("href", "/packs");
    expect(screen.getByText(/choose the first and the last day/i)).toBeInTheDocument();
    expect(await screen.findByRole("checkbox", { name: /sim\/chat\/sim-chat-core/ })).toBeInTheDocument();
    expect(previewCalls(fetchMock)).toEqual([]);
    await expectNoAxeViolations(container);
  });

  it("shows every run with its verdict; failing and flaky runs are marked and cannot be removed", async () => {
    const fetchMock = mockApi(routes());
    const { container } = renderApp("/packs?from=2026-12-01&to=2026-12-01");
    const table = await screen.findByRole("table", { name: /every run the pack would contain/i });
    // Whole UTC days: the period ends at midnight after the last day, both ends inclusive.
    const call = defined(previewCalls(fetchMock)[0], "preview request");
    expect(call.searchParams.get("from")).toBe("2026-12-01T00:00:00Z");
    expect(call.searchParams.get("to")).toBe("2026-12-02T00:00:00Z");
    expect([...call.searchParams.keys()].sort()).toEqual(["from", "to"]);

    const rows = within(table).getAllByRole("row").slice(1);
    expect(rows).toHaveLength(3);
    const row = (runId: string) =>
      defined(
        rows.find((r) => within(r).queryByRole("link", { name: runId })),
        runId,
      );
    const fail = row(fx.RUN_FAIL);
    expect(within(fail).getByText("FAIL", { selector: "span" })).toBeInTheDocument();
    expect(within(fail).getByText("Included, cannot be excluded")).toBeInTheDocument();
    const flaky = row(fx.RUN_FLAKY);
    expect(within(flaky).getByText("flaky")).toBeInTheDocument();
    expect(within(flaky).getByText("Included, cannot be excluded")).toBeInTheDocument();
    const pass = row(fx.RUN_PASS);
    expect(within(pass).getByText("Included")).toBeInTheDocument();
    // Marks carry an icon as well as text (never colour alone).
    expect(within(fail).getByText("Included, cannot be excluded").querySelector("svg")).not.toBeNull();
    // Nothing on the page removes a run: no checkbox or button in the run list.
    expect(within(table).queryAllByRole("checkbox")).toHaveLength(0);
    expect(within(table).queryAllByRole("button")).toHaveLength(0);
    expect(screen.getByRole("heading", { name: /every run in the period is in the pack/i })).toBeInTheDocument();
    expect(screen.getByText(/cannot be excluded \(PRD FR-EVD-07\)/)).toBeInTheDocument();
    expect(
      screen.getByText(/1 run that did not pass and 1 flaky run\. None of them can be removed/),
    ).toBeInTheDocument();
    // A stream with no run in the period is still listed.
    expect(screen.getByText(/no run in the period \(the stream is still listed\)/)).toBeInTheDocument();
    expect(screen.getByText("lr-1.0.0")).toBeInTheDocument();
    await expectNoAxeViolations(container);
  });

  it("shows the commands with a copy button that reports the result", async () => {
    mockApi(routes());
    const writeText = vi.fn(async (_text: string) => {});
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
    renderApp("/packs?from=2026-12-01&to=2026-12-01");
    const p = fx.packPreview();
    expect(await screen.findByText(p.commands.bundle)).toBeInTheDocument();
    expect(screen.getByText(p.commands.verify)).toBeInTheDocument();
    expect(screen.getByText("EM_PACK_DIR")).toBeInTheDocument();
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /copy build \(emctl bundle\)/i }));
    });
    expect(writeText).toHaveBeenCalledWith(p.commands.bundle);
    expect(await screen.findByText("Copied.")).toBeInTheDocument();
    writeText.mockRejectedValueOnce(new Error("denied"));
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /copy check \(emverify\)/i }));
    });
    expect(writeText).toHaveBeenLastCalledWith(p.commands.verify);
    expect(await screen.findByText(/copy failed/i)).toBeInTheDocument();
    Object.defineProperty(navigator, "clipboard", { value: undefined, configurable: true });
  });

  it("narrows by streams through the form and sends them to the API", async () => {
    const fetchMock = mockApi(routes());
    renderApp("/packs");
    fireEvent.change(await screen.findByLabelText("First day (UTC)"), { target: { value: "2026-12-01" } });
    fireEvent.change(screen.getByLabelText("Last day (UTC, included)"), { target: { value: "2026-12-31" } });
    fireEvent.click(await screen.findByRole("checkbox", { name: /sim\/mail\/sim-mail-core/ }));
    fireEvent.click(screen.getByRole("button", { name: "Preview the pack" }));
    await screen.findByRole("table", { name: /every run the pack would contain/i });
    const last = defined(previewCalls(fetchMock).at(-1), "preview request");
    expect(last.searchParams.get("from")).toBe("2026-12-01T00:00:00Z");
    expect(last.searchParams.get("to")).toBe("2027-01-01T00:00:00Z");
    expect(last.searchParams.get("streams")).toBe("sim/mail/sim-mail-core/sim-list-all");
  });

  it("refuses a last day before the first without asking the server", async () => {
    const fetchMock = mockApi(routes());
    renderApp("/packs");
    fireEvent.change(await screen.findByLabelText("First day (UTC)"), { target: { value: "2026-12-02" } });
    fireEvent.change(screen.getByLabelText("Last day (UTC, included)"), { target: { value: "2026-12-01" } });
    fireEvent.click(screen.getByRole("button", { name: "Preview the pack" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/same day or later/);
    expect(previewCalls(fetchMock)).toEqual([]);
  });

  it("says when emctl bundle would refuse the selection", async () => {
    const p = fx.packPreview();
    p.blockers = ["emctl bundle refuses this selection: there are no runs in the selected period and streams."];
    mockApi(routes(p));
    renderApp("/packs?from=2026-12-01&to=2026-12-01");
    const alert = await screen.findByRole("alert");
    expect(within(alert).getByRole("heading", { name: /cannot be built as it is/i })).toBeInTheDocument();
    expect(within(alert).getByText(/no runs in the selected period/)).toBeInTheDocument();
  });

  it("shows no preview when the ledger does not verify", async () => {
    mockApi((url) =>
      url.pathname === "/api/v1/packs/preview"
        ? { status: 503, body: fx.problem("ledger-unverified", 503, "the drift ledger does not verify") }
        : routes()(url),
    );
    renderApp("/packs?from=2026-12-01&to=2026-12-01");
    const alert = await screen.findByRole("alert");
    expect(within(alert).getByRole("heading", { name: /no data is shown/i })).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole("table")).toBeNull());
  });
});
