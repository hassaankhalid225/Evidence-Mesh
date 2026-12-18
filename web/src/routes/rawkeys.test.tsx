// Raw provider JSON on a drift issue (FR-WEB-02), the run's drift list, and the signing-keys page
// (F-EVD-10): what each view shows for each server answer.
import { fireEvent, screen, within } from "@testing-library/react";
import axe from "axe-core";
import { afterEach, describe, expect, it, vi } from "vitest";
import { mockApi, renderApp } from "../test/render";
import * as fx from "../test/fixtures";

const base = (url: URL) => {
  switch (url.pathname) {
    case "/api/v1/health":
      return { body: { status: "ok", version: "test", api: "v1" } };
    case "/api/v1/streams":
      return { body: fx.streams };
    case "/api/v1/heads":
      return { body: fx.headsNone };
    case `/api/v1/runs/${fx.RUN_FAIL}`:
      return { body: fx.runDetail(true) };
    case "/api/v1/drift/issues/detail":
      return { body: fx.issueDetail() };
    default:
      return undefined;
  }
};

async function noAxe(container: HTMLElement) {
  const result = await axe.run(container, { rules: { "color-contrast": { enabled: false } } });
  expect(result.violations.map((v) => v.id)).toEqual([]);
}

const issuePath = `/drift/issue?stream=${encodeURIComponent(fx.issueDetail().issue.stream)}&signature=${encodeURIComponent(
  fx.issueDetail().issue.signature,
)}`;

afterEach(() => vi.unstubAllGlobals());

describe("Raw provider JSON on a drift issue", () => {
  it("loads only on request, shows the request row and the before / after JSON as text", async () => {
    const fetchMock = mockApi((url) =>
      url.pathname === "/api/v1/drift/issues/raw"
        ? { body: fx.rawItem(url.searchParams.get("side") === "before" ? "before" : "after") }
        : base(url),
    );
    const { container } = renderApp(issuePath);
    const button = await screen.findByRole("button", { name: "Show raw provider JSON" });
    const rawCalls = () =>
      fetchMock.mock.calls
        .map((c) => new URL(String(c[0]), "http://localhost"))
        .filter((u) => u.pathname === "/api/v1/drift/issues/raw");
    expect(rawCalls()).toHaveLength(0);
    expect(button).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(button);
    expect(screen.getByRole("button", { name: "Hide raw provider JSON" })).toHaveAttribute("aria-expanded", "true");

    const req = await screen.findByRole("table", { name: /recorded request whose captured page holds item/i });
    const rows = within(req).getAllByRole("row");
    expect(rows).toHaveLength(3);
    expect(within(req).getAllByText("/api/containers/{containerId}/items", { exact: false })).toHaveLength(2);
    expect(within(req).getByText("none (first page)")).toBeInTheDocument();
    expect(within(req).getByText("cursor")).toBeInTheDocument();
    expect(within(req).getAllByText("/items/0")).toHaveLength(2);

    // Both sides located: a line diff of the indented JSON; the markup inside the JSON stays text.
    const diff = await screen.findByRole("table", { name: /raw provider json of item .*before and after/i });
    expect(within(diff).getAllByText(/"edited": true/).length).toBeGreaterThan(0);
    expect(within(diff).getAllByText(/"edited": false/).length).toBeGreaterThan(0);
    expect(container.querySelector("b")).toBeNull();
    expect(screen.getByText(/1 line removed, 1 line added/)).toBeInTheDocument();

    const calls = rawCalls();
    expect(calls.map((u) => u.searchParams.get("side")).sort()).toEqual(["after", "before"]);
    expect(calls[0]?.searchParams.get("signature")).toBe("MEAN-002|general|m-edited||edited");
    expect(calls[0]?.searchParams.has("providerId")).toBe(false);
    await noAxe(container);
  });

  it("downloads the exact bytes without a byte-order mark", async () => {
    const blobs: Blob[] = [];
    vi.stubGlobal(
      "URL",
      Object.assign(URL, {
        createObjectURL: vi.fn((b: Blob) => {
          blobs.push(b);
          return "blob:test";
        }),
        revokeObjectURL: vi.fn(),
      }),
    );
    const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => undefined);
    mockApi((url) =>
      url.pathname === "/api/v1/drift/issues/raw"
        ? { body: fx.rawItem(url.searchParams.get("side") === "before" ? "before" : "after") }
        : base(url),
    );
    renderApp(issuePath);
    fireEvent.click(await screen.findByRole("button", { name: "Show raw provider JSON" }));
    fireEvent.click(await screen.findByRole("button", { name: "Download raw JSON (after)" }));
    expect(await (blobs[0] as Blob).text()).toBe(fx.rawItem("after").raw);
    click.mockRestore();
  });

  it("says why a side has no JSON and shows the other side alone", async () => {
    mockApi((url) =>
      url.pathname === "/api/v1/drift/issues/raw"
        ? {
            body:
              url.searchParams.get("side") === "before" ? fx.rawItem("before", "not-located") : fx.rawItem("after"),
          }
        : base(url),
    );
    renderApp(issuePath);
    fireEvent.click(await screen.findByRole("button", { name: "Show raw provider JSON" }));
    expect(await screen.findByText("the item's ID is not in the captured page", { selector: "td" })).toBeTruthy();
    const after = screen.getByRole("region", { name: /^Raw JSON after of item/ });
    expect(after.textContent).toContain('"edited": false');
    expect(screen.queryByRole("region", { name: /^Raw JSON before of item/ })).toBeNull();
    expect(screen.queryByRole("button", { name: "Download raw JSON (before)" })).toBeNull();
  });

  it("shows the server's problem when the request fails", async () => {
    mockApi((url) =>
      url.pathname === "/api/v1/drift/issues/raw"
        ? { status: 404, body: fx.problem("not-found", 404, "no drift issue with this signature") }
        : base(url),
    );
    renderApp(issuePath);
    fireEvent.click(await screen.findByRole("button", { name: "Show raw provider JSON" }));
    expect(await screen.findByText(/no drift issue with this signature/)).toBeInTheDocument();
  });
});

describe("Run detail: drift recorded by this run", () => {
  it("links each signature to its drift issue", async () => {
    mockApi(base);
    const { container } = renderApp(`/runs/${fx.RUN_FAIL}`);
    const table = await screen.findByRole("table", { name: /finding signatures this run/i });
    const link = within(table).getByRole("link", { name: "COMP-004|general|m-reacted|r-thumbs|" });
    const href = new URL(link.getAttribute("href") ?? "", "http://localhost");
    expect(href.pathname).toBe("/drift/issue");
    expect(href.searchParams.get("signature")).toBe("COMP-004|general|m-reacted|r-thumbs|");
    expect(href.searchParams.get("stream")).toBe(fx.runDetail(true).run.stream);
    expect(within(table).getByText("not tracked → suspected")).toBeInTheDocument();
    await noAxe(container);
  });

  it("says so when the run recorded none", async () => {
    mockApi((url) =>
      url.pathname === `/api/v1/runs/${fx.RUN_FAIL}` ? { body: { ...fx.runDetail(true), drift: [] } } : base(url),
    );
    renderApp(`/runs/${fx.RUN_FAIL}`);
    const heading = await screen.findByRole("heading", { name: "Drift recorded by this run" });
    expect(heading).toBeInTheDocument();
    expect(screen.queryByRole("table", { name: /finding signatures this run/i })).toBeNull();
  });
});

describe("Signing keys", () => {
  const withKeys = (body: unknown, status = 200) => (url: URL) =>
    url.pathname === "/api/v1/keys/history" ? { status, body } : base(url);

  it("shows the server check, the keys, every event and the download", async () => {
    mockApi(withKeys(fx.keyHistory()));
    const { container } = renderApp("/keys");
    expect(await screen.findByText("Verified by the server")).toBeInTheDocument();
    // Store trust is marked as not independent of the store.
    expect(screen.getAllByText("store", { selector: "span" }).length).toBe(2);
    expect(screen.getByText(/Only operator-supplied trust is independent of the store/)).toBeInTheDocument();
    const keys = screen.getByRole("table", { name: /every key the history added/i });
    expect(within(keys).getAllByRole("row")).toHaveLength(3);
    expect(within(keys).getByText("retired")).toBeInTheDocument();
    expect(within(keys).getByText("active")).toBeInTheDocument();
    expect(within(keys).getByText("root key (first in the history)")).toBeInTheDocument();
    const events = screen.getByRole("table", { name: /every signed event/i });
    expect(within(events).getAllByRole("row")).toHaveLength(4);
    expect(within(events).getByText("retire")).toBeInTheDocument();
    expect(within(events).getByText("rotation done")).toBeInTheDocument();
    const dl = screen.getByRole("link", { name: /download the signed key history/i });
    expect(dl).toHaveAttribute("href", "/api/v1/keys/history.jsonl");
    expect(dl).toHaveAttribute("download", "history.jsonl");
    expect(screen.getByRole("link", { name: /signing keys/i, current: "page" })).toBeInTheDocument();
    await noAxe(container);
  });

  it("marks integrity-only and still lists the events", async () => {
    mockApi(withKeys(fx.keyHistory("integrity-only")));
    renderApp("/keys");
    expect(await screen.findByText("Integrity only")).toBeInTheDocument();
    expect(screen.getByRole("table", { name: /every signed event/i })).toBeInTheDocument();
  });

  it.each([
    ["unverified", "Does not verify", "No key or event is shown: the history does not verify."],
    ["not-configured", "No key history", /This server has no publisher key history/],
  ] as const)("shows no keys when the history is %s", async (state, badge, text) => {
    mockApi(withKeys(fx.keyHistory(state)));
    renderApp("/keys");
    expect(await screen.findByText(badge)).toBeInTheDocument();
    expect(screen.getByText(text)).toBeInTheDocument();
    expect(screen.queryByRole("table")).toBeNull();
    expect(screen.queryByRole("link", { name: /download the signed key history/i })).toBeNull();
  });
});
