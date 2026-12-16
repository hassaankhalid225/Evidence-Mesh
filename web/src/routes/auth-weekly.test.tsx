import { describe, expect, it } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { nav, redirectToLogin } from "../lib/auth";
import { mockApi, renderApp } from "../test/render";
import * as fx from "../test/fixtures";

const ok = (url: URL) => {
  switch (url.pathname) {
    case "/api/v1/health":
      return { body: { status: "ok", version: "test", api: "v1" } };
    case "/api/v1/streams":
      return { body: fx.streams };
    case "/api/v1/heads":
      return { body: fx.headsNone };
    case "/api/v1/weekly":
      return { body: fx.weekly };
    default:
      return undefined;
  }
};
const unauth = { status: 401, body: fx.problem("unauthenticated", 401, "sign in first") };

describe("authentication", () => {
  it("sends the window to the server's login page once on 401", async () => {
    mockApi((url) => (url.pathname === "/api/v1/health" ? ok(url) : unauth));
    renderApp("/");
    await waitFor(() => expect(nav.assign).toHaveBeenCalled());
    // streams and heads both answered 401: still exactly one navigation
    await screen.findAllByText(/sign-in required/i);
    expect(nav.assign).toHaveBeenCalledTimes(1);
    expect(nav.assign).toHaveBeenCalledWith(`/auth/login?next=${encodeURIComponent("/")}`);
  });

  it("does not loop: a second 401 right after a login redirect is shown, not redirected", () => {
    expect(redirectToLogin(1_000_000)).toBe(true);
    expect(redirectToLogin(1_000_100)).toBe(false);
  });

  it("shows nothing for the user when /me is 404 (no auth) and does not redirect", async () => {
    mockApi(ok);
    renderApp("/");
    expect(await screen.findByRole("table", { name: /test results per stream/i })).toBeInTheDocument();
    expect(screen.queryByText(/signed in as/i)).toBeNull();
    expect(screen.queryByRole("button", { name: /sign out/i })).toBeNull();
    expect(nav.assign).not.toHaveBeenCalled();
  });

  it("shows nothing when the server reports no authentication ({method: none})", async () => {
    mockApi((url) => (url.pathname === "/api/v1/me" ? { body: { method: "none" } } : ok(url)));
    renderApp("/");
    expect(await screen.findByRole("table", { name: /test results per stream/i })).toBeInTheDocument();
    expect(screen.queryByText(/signed in as/i)).toBeNull();
    expect(screen.queryByRole("button", { name: /sign out/i })).toBeNull();
    expect(nav.assign).not.toHaveBeenCalled();
  });

  it("treats /me 401 as nobody to show, without redirecting", async () => {
    mockApi((url) => (url.pathname === "/api/v1/me" ? unauth : ok(url)));
    renderApp("/");
    expect(await screen.findByRole("table", { name: /test results per stream/i })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /sign out/i })).toBeNull();
    expect(nav.assign).not.toHaveBeenCalled();
  });

  it("shows the signed-in user and signs out with a same-origin POST", async () => {
    const fetchMock = mockApi((url) => {
      if (url.pathname === "/api/v1/me")
        return {
          body: { method: "session", subject: "u-1", email: "qa@example.com", role: "Quality Reviewer", permissions: ["read"] },
        };
      if (url.pathname === "/auth/logout") return { body: {} };
      return ok(url);
    });
    renderApp("/");
    expect(await screen.findByText("qa@example.com")).toBeInTheDocument();
    expect(screen.getByText("(Quality Reviewer)")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /sign out/i }));
    await waitFor(() => expect(nav.assign).toHaveBeenCalledWith("/"));
    const call = fetchMock.mock.calls.find((c) => String(c[0]) === "/auth/logout");
    expect(call?.[1]).toMatchObject({ method: "POST", credentials: "same-origin" });
  });
});

describe("Signed-in role", () => {
  it("says so when the roles file gives the person no role", async () => {
    mockApi((url) =>
      url.pathname === "/api/v1/me"
        ? { body: { method: "session", subject: "u-2", email: "new@example.com", permissions: [] } }
        : ok(url),
    );
    renderApp("/");
    expect(await screen.findByText("new@example.com")).toBeInTheDocument();
    expect(screen.getByText("(no role)")).toBeInTheDocument();
  });

  it("explains a 403 forbidden answer without redirecting to sign-in", async () => {
    const forbidden = {
      status: 403,
      body: fx.problem("forbidden", 403, "your account has no role on this server; ask the server's operator to give you one"),
    };
    mockApi((url) =>
      url.pathname === "/api/v1/me"
        ? { body: { method: "session", subject: "u-2", email: "new@example.com", permissions: [] } }
        : url.pathname.startsWith("/api/v1/") && url.pathname !== "/api/v1/health"
          ? forbidden
          : ok(url),
    );
    renderApp("/");
    expect((await screen.findAllByText("You do not have access to this.")).length).toBeGreaterThan(0);
    expect(screen.getAllByText(/no role on this server/).length).toBeGreaterThan(0);
    expect(nav.assign).not.toHaveBeenCalled();
  });

  it("shows no role when the server has no roles file (permissions: read)", async () => {
    mockApi((url) =>
      url.pathname === "/api/v1/me"
        ? { body: { method: "session", subject: "u-3", email: "any@example.com", permissions: ["read"] } }
        : ok(url),
    );
    renderApp("/");
    expect(await screen.findByText("any@example.com")).toBeInTheDocument();
    expect(screen.queryByText(/\(.*role.*\)/)).toBeNull();
  });
});

describe("Weekly", () => {
  it("shows the week, tiles, statuses, rules verbatim and the report link", async () => {
    const fetchMock = mockApi(ok);
    renderApp("/weekly?week=2026-W51");
    const table = await screen.findByRole("table", { name: /status of each test stream/i });
    expect(within(table).getByText("drift detected")).toBeInTheDocument();
    expect(within(table).getByText("PASS 4")).toBeInTheDocument();
    // Open issues link to their detail page.
    const issue = within(table).getByRole("link", { name: "MEAN-002|general|m-edited||edited" });
    const href = new URL(issue.getAttribute("href") ?? "", "http://localhost");
    expect(href.pathname).toBe("/drift/issue");
    expect(href.searchParams.get("signature")).toBe("MEAN-002|general|m-edited||edited");
    expect(href.searchParams.get("stream")).toBe("sim/chat/sim-chat-core/sim-list-all");
    expect(screen.getByText("drift-detected: a drift issue was confirmed or flaky.")).toBeInTheDocument();
    expect(screen.getByText(fx.weekly.note)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /printable weekly drift report/i })).toHaveAttribute(
      "href",
      "/api/v1/weekly/report?week=2026-W51",
    );
    const pdf = screen.getByRole("link", { name: /download pdf of the weekly drift report for 2026-W51/i });
    expect(pdf).toHaveAttribute("href", "/api/v1/weekly/report.pdf?week=2026-W51");
    expect(pdf).toHaveAttribute("download");
    pdf.focus();
    expect(pdf).toHaveFocus();
    expect(screen.getByRole("link", { name: /previous week \(2026-W50\)/i })).toHaveAttribute(
      "href",
      "/weekly?week=2026-W50",
    );
    expect(screen.getByText(/no change log was read/i)).toBeInTheDocument();
    expect(fetchMock.mock.calls.map((c) => String(c[0]))).toContain("/api/v1/weekly?week=2026-W51");
  });

  it("asks for the server's default week when none is chosen and ignores a malformed one", async () => {
    const fetchMock = mockApi(ok);
    renderApp("/weekly?week=2026-51");
    await screen.findByRole("table", { name: /status of each test stream/i });
    expect(fetchMock.mock.calls.map((c) => String(c[0]))).toContain("/api/v1/weekly");
  });

  it("shows an unverified ledger prominently", async () => {
    mockApi((url) =>
      url.pathname === "/api/v1/weekly"
        ? { status: 503, body: fx.problem("ledger-unverified", 503, "ledger line 2: bad hash") }
        : ok(url),
    );
    renderApp("/weekly");
    const alert = await screen.findByRole("alert");
    expect(within(alert).getByText(/no data is shown/i)).toBeInTheDocument();
  });
});
