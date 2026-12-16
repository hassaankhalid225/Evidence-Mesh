import { describe, expect, it } from "vitest";
import { screen, within } from "@testing-library/react";
import { mockApi, renderApp } from "../test/render";
import * as fx from "../test/fixtures";

// External Auditor grants (ADR-0013 §4): the header and the auditor access panel follow /me.

const RUN = "run_0123456789abcdef0123456789abcdef";
const forbidden = {
  status: 403,
  body: fx.problem("forbidden", 403, "auditor access covers only the runs a grant names"),
};
const health = { body: { status: "ok", version: "test", api: "v1" } };

function serve(me: unknown) {
  return mockApi((url) => {
    if (url.pathname === "/api/v1/me") return { body: me };
    if (url.pathname === "/api/v1/health") return health;
    return forbidden;
  });
}

describe("External Auditor access", () => {
  it("lists a grant token's runs with their expiry, and hides the pages it cannot open", async () => {
    serve({
      method: "grant",
      subject: "grant:firm-x",
      grantName: "firm-x",
      expiresAt: "2027-01-15T09:00:00Z",
      grants: [{ name: "firm-x", runs: [RUN], expiresAt: "2027-01-15T09:00:00Z" }],
      permissions: [],
    });
    renderApp("/");
    const panel = await screen.findByRole("region", { name: "Your auditor access" });
    const link = within(panel).getByRole("link", { name: RUN });
    expect(link.getAttribute("href")).toBe(`/runs/${RUN}`);
    expect(within(panel).getByText("firm-x")).toBeInTheDocument();
    expect(within(panel).getByText("2027-01-15 09:00:00 UTC")).toBeInTheDocument();
    const header = screen.getByRole("banner");
    expect(within(header).getByText("firm-x")).toBeInTheDocument();
    expect(within(header).getByText(/^Auditor grant/)).toBeInTheDocument();
    expect(screen.queryByRole("navigation", { name: "Main" })).toBeNull();
    expect(screen.queryByRole("button", { name: /sign out/i })).toBeNull();
  });

  it("tells a signed-in auditor with no active grant to ask the operator", async () => {
    serve({
      method: "session",
      subject: "aud",
      expiresAt: "2026-12-16T10:00:00Z",
      role: "External Auditor",
      permissions: [],
      grants: [],
    });
    renderApp("/");
    const panel = await screen.findByRole("region", { name: "Your auditor access" });
    expect(within(panel).getByText(/no active auditor grant/)).toBeInTheDocument();
    expect(screen.getByText("(External Auditor)")).toBeInTheDocument();
    expect(screen.queryByRole("navigation", { name: "Main" })).toBeNull();
  });

  it("shows no auditor panel and the full navigation to anyone else", async () => {
    serve({ method: "session", subject: "v", expiresAt: "2026-12-16T10:00:00Z", role: "Viewer", permissions: ["read"] });
    renderApp("/");
    expect(await screen.findByText("(Viewer)")).toBeInTheDocument();
    expect(screen.getByRole("navigation", { name: "Main" })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Your auditor access" })).toBeNull();
  });
});
