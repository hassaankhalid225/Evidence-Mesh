import { describe, expect, it } from "vitest";
import { screen, within } from "@testing-library/react";
import { mockApi, renderApp } from "../test/render";
import * as fx from "../test/fixtures";

const health = { body: { status: "ok", version: "test", api: "v1" } };
const both = {
  body: {
    methods: [
      { method: "oidc", loginPath: "/auth/login" },
      {
        method: "saml",
        loginPath: "/auth/saml/login",
        entityId: "https://em.example/auth/saml/metadata",
        metadataUrl: "https://em.example/auth/saml/metadata",
        acsUrl: "https://em.example/auth/saml/acs",
      },
    ],
  },
};

describe("sign-in page (ADR-0025)", () => {
  it("offers SSO (SAML) first and OpenID Connect, passing next and org on, outside the app shell", async () => {
    const fetch = mockApi((url) =>
      url.pathname === "/api/v1/auth/methods" ? both : url.pathname === "/api/v1/health" ? health : undefined,
    );
    renderApp("/sign-in?next=%2Fdrift%3Fstatus%3Dall&org=beta");
    const list = await screen.findByRole("list", { name: /sign-in methods/i });
    const links = within(list).getAllByRole("link");
    expect(links.map((l) => l.textContent)).toEqual(["Sign in with SSO (SAML)", "Sign in with OpenID Connect"]);
    expect(links[0]).toHaveAttribute("href", "/auth/saml/login?org=beta&next=%2Fdrift%3Fstatus%3Dall");
    expect(links[1]).toHaveAttribute("href", "/auth/login?org=beta&next=%2Fdrift%3Fstatus%3Dall");
    expect(screen.getByRole("heading", { level: 1, name: "Sign in" })).toBeInTheDocument();
    // No navigation and no data: nothing else is open before signing in.
    expect(screen.queryByRole("navigation")).toBeNull();
    const paths = fetch.mock.calls.map(([u]) => new URL(String(u), "http://localhost").pathname);
    expect(paths.every((p) => p === "/api/v1/auth/methods")).toBe(true);
  });

  it("never sends the browser to another site: a next that is not a local path becomes /", async () => {
    mockApi((url) => (url.pathname === "/api/v1/auth/methods" ? both : undefined));
    renderApp("/sign-in?next=%2F%2Fevil.example%2F");
    const links = within(await screen.findByRole("list", { name: /sign-in methods/i })).getAllByRole("link");
    expect(links[0]).toHaveAttribute("href", "/auth/saml/login?next=%2F");
  });

  it("offers OpenID Connect on an older server without the methods route (404)", async () => {
    mockApi(() => undefined);
    renderApp("/sign-in");
    const links = within(await screen.findByRole("list", { name: /sign-in methods/i })).getAllByRole("link");
    expect(links).toHaveLength(1);
    expect(links[0]).toHaveAttribute("href", "/auth/login?next=%2F");
  });

  it("says so when the server has no sign-in for people", async () => {
    mockApi((url) => (url.pathname === "/api/v1/auth/methods" ? { body: { methods: [] } } : undefined));
    renderApp("/sign-in");
    expect(await screen.findByText(/no sign-in for people/i)).toBeInTheDocument();
  });

  it("shows a server error as a problem", async () => {
    mockApi((url) =>
      url.pathname === "/api/v1/auth/methods" ? { status: 500, body: fx.problem("internal", 500, "boom") } : undefined,
    );
    renderApp("/sign-in");
    expect(await screen.findByText(/boom/)).toBeInTheDocument();
  });
});

describe("settings: SAML service provider details", () => {
  it("shows the SP entity ID, metadata URL and ACS read only when SAML is configured", async () => {
    mockApi((url) => (url.pathname === "/api/v1/auth/methods" ? both : undefined));
    renderApp("/settings");
    const section = await screen.findByRole("region", { name: "Single sign-on (SAML)" });
    expect(within(section).getAllByText("https://em.example/auth/saml/metadata")).toHaveLength(2);
    expect(within(section).getByText("https://em.example/auth/saml/acs")).toBeInTheDocument();
    expect(within(section).queryByRole("textbox")).toBeNull();
  });

  it("has no SAML section without SAML", async () => {
    mockApi((url) =>
      url.pathname === "/api/v1/auth/methods" ? { body: { methods: [{ method: "oidc", loginPath: "/auth/login" }] } } : undefined,
    );
    renderApp("/settings");
    await screen.findByRole("heading", { level: 1, name: "Settings" });
    await new Promise((r) => setTimeout(r, 50));
    expect(screen.queryByRole("region", { name: "Single sign-on (SAML)" })).toBeNull();
  });
});
