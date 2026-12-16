import { describe, expect, it } from "vitest";
import { fireEvent, screen, within } from "@testing-library/react";
import { nav } from "../lib/auth";
import { mockApi, renderApp } from "../test/render";
import * as fx from "../test/fixtures";

// Several organisations on one server (ADR-0018): the header names the caller's organisation and
// lets a person named by several organisations switch by signing in again.

const health = { body: { status: "ok", version: "test", api: "v1" } };

function serve(me: unknown) {
  return mockApi((url) => {
    switch (url.pathname) {
      case "/api/v1/me":
        return { body: me };
      case "/api/v1/health":
        return health;
      case "/api/v1/streams":
        return { body: fx.streams };
      case "/api/v1/heads":
        return { body: fx.headsNone };
      default:
        return undefined;
    }
  });
}

const session = {
  method: "session",
  subject: "both",
  expiresAt: "2026-12-16T10:00:00Z",
  role: "Viewer",
  permissions: ["read"],
};

describe("organisations", () => {
  it("lets a person in several organisations switch by signing in to the other one", async () => {
    serve({
      ...session,
      organisation: { id: "acme", name: "Acme Forensics" },
      organisations: [
        { id: "acme", name: "Acme Forensics" },
        { id: "beta", name: "Beta Lab" },
      ],
    });
    renderApp("/runs");
    const header = await screen.findByRole("banner");
    const select = await within(header).findByRole("combobox", { name: "Organisation" });
    expect((select as HTMLSelectElement).value).toBe("acme");
    const button = within(header).getByRole("button", { name: /switch/i });
    expect(button).toBeDisabled();
    fireEvent.change(select, { target: { value: "beta" } });
    expect(button).toBeEnabled();
    expect(nav.assign).not.toHaveBeenCalled(); // choosing alone does not navigate (WCAG 3.2.2)
    fireEvent.click(button);
    expect(nav.assign).toHaveBeenCalledWith("/auth/login?org=beta&next=%2F");
  });

  it("names the organisation of a token or of a person in one organisation, with no switcher", async () => {
    serve({
      method: "token",
      subject: "token:ci",
      tokenName: "ci",
      scopes: ["read"],
      permissions: ["read"],
      organisation: { id: "acme", name: "Acme Forensics" },
    });
    renderApp("/");
    const header = await screen.findByRole("banner");
    expect(await within(header).findByText("Acme Forensics")).toBeInTheDocument();
    expect(within(header).getByText(/^Organisation:/)).toBeInTheDocument();
    expect(within(header).queryByRole("combobox", { name: "Organisation" })).toBeNull();
  });

  it("shows nothing about organisations on a single-store server", async () => {
    serve(session);
    renderApp("/");
    expect(await screen.findByText("(Viewer)")).toBeInTheDocument();
    expect(within(screen.getByRole("banner")).queryByText(/Organisation/)).toBeNull();
  });
});
