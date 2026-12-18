import { describe, expect, it } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import axe from "axe-core";
import { mockApi, renderApp } from "../test/render";
import * as fx from "../test/fixtures";
import type { AlertRoute, AuditorGrant, RolesView } from "../api/client";

// Administration (ADR-0023, F-WEB-05, F-WEB-06, F-ADM-08): sections and pages follow the caller's
// permissions; writes send the session's CSRF token and an Idempotency-Key; deletes and revokes
// are confirmed; a webhook URL is never shown, a grant token once.

const CSRF = "csrf-token-of-this-session-0123456789abcdefghi";
const health = { body: { status: "ok", version: "test", api: "v1" } };
const owner = {
  method: "session",
  subject: "owner",
  email: "owner@example.com",
  expiresAt: "2027-01-15T09:00:00Z",
  role: "Owner",
  csrfToken: CSRF,
  permissions: [
    "read",
    "pack:generate",
    "alerts:admin",
    "scenarios:request",
    "auditors:grant",
    "users:admin",
    "audit:read",
    "billing:admin",
  ],
};
const analyst = { ...owner, subject: "an", role: "Analyst", permissions: ["read", "alerts:admin", "scenarios:request"] };
const viewer = { ...owner, subject: "v", role: "Viewer", permissions: ["read"] };

const ETAG = `"${"a".repeat(64)}"`;
const route = (over: Partial<AlertRoute> = {}): AlertRoute => ({
  name: "ops",
  match: { providers: ["m365"], evidenceTypes: [], streams: [], kinds: ["drift"], states: [], minSeverity: "medium" },
  destination: {
    kind: "webhook",
    urlFingerprint: "sha256:0123456789abcdef",
    urlLast4: "9876",
    secretEnv: "EVIDENCEMESH_ALERT_OPS",
  },
  etag: ETAG,
  ...over,
});
const grant = (over: Partial<AuditorGrant> = {}): AuditorGrant => ({
  name: "acme-q4",
  holder: "token",
  tokenFingerprint: "fedcba9876543210",
  runs: ["run_0123456789abcdef0123456789abcdef"],
  auditLog: false,
  created: "2026-12-18T10:00:00Z",
  expires: "2027-01-17T10:00:00Z",
  status: "active",
  ...over,
});
const roles: RolesView = {
  people: [
    { subject: "owner", role: "Owner" },
    { email: "qr@example.com", role: "Quality Reviewer" },
  ],
  roles: [
    { role: "Owner", permissions: ["read", "users:admin"] },
    { role: "External Auditor", permissions: [] },
  ],
};

interface Call {
  method: string;
  path: string;
  headers: Record<string, string>;
  body: unknown;
}

/** A small in-memory server for the admin endpoints; records every write. */
function server(me: unknown, opts: { routes?: AlertRoute[]; grants?: AuditorGrant[]; noRoutes?: boolean } = {}) {
  let routes = opts.routes ?? [route()];
  let grants = opts.grants ?? [grant()];
  const writes: Call[] = [];
  const fetchMock = mockApi((url, init) => {
    const method = init?.method ?? "GET";
    const headers = (init?.headers ?? {}) as Record<string, string>;
    if (method !== "GET") {
      writes.push({
        method,
        path: url.pathname,
        headers,
        body: typeof init?.body === "string" ? (JSON.parse(init.body) as unknown) : undefined,
      });
    }
    const p = url.pathname;
    if (p === "/api/v1/health") return health;
    if (p === "/api/v1/me") return { body: me };
    if (p === "/api/v1/alerts/routes") {
      if (opts.noRoutes) return { status: 404, body: fx.problem("not-configured", 404, "alert routes are not managed") };
      if (method === "POST") {
        const b = writes[writes.length - 1]?.body as { name: string };
        const r = route({ name: b.name });
        routes = [...routes, r];
        return { status: 201, body: r, headers: { ETag: ETAG } };
      }
      return { body: { routes } };
    }
    const one = /^\/api\/v1\/alerts\/routes\/([^/]+)(\/test)?$/.exec(p);
    if (one?.[1]) {
      const name = decodeURIComponent(one[1]);
      if (one[2]) {
        return {
          body: { route: name, alertId: "a".repeat(32), outcome: "delivered", httpStatus: 200 },
        };
      }
      if (method === "DELETE") {
        if (headers["If-Match"] !== ETAG) return { status: 412, body: fx.problem("precondition-failed", 412, "stale") };
        routes = routes.filter((r) => r.name !== name);
        return { status: 204, body: null };
      }
      if (method === "PUT") {
        if (headers["If-Match"] !== ETAG) return { status: 412, body: fx.problem("precondition-failed", 412, "stale") };
        return { body: route({ name }), headers: { ETag: ETAG } };
      }
    }
    if (p === "/api/v1/grants") {
      if (method === "POST") {
        const b = writes[writes.length - 1]?.body as { name: string };
        const g = grant({ name: b.name });
        grants = [...grants, g];
        return { status: 201, body: { grant: g, token: `ema_${"T".repeat(43)}` } };
      }
      return { body: { grants } };
    }
    const rv = /^\/api\/v1\/grants\/([^/]+)\/revoke$/.exec(p);
    if (rv?.[1]) {
      const name = decodeURIComponent(rv[1]);
      grants = grants.map((g) => (g.name === name ? { ...g, status: "revoked", revoked: "2026-12-18T11:00:00Z" } : g));
      return { body: grants.find((g) => g.name === name) };
    }
    if (p === "/api/v1/admin/roles") return { body: roles };
    return undefined;
  });
  return { fetchMock, writes };
}

async function expectNoAxeViolations(container: HTMLElement) {
  // jsdom cannot compute colours; contrast is checked in the browser (see README.md).
  const result = await axe.run(container, { rules: { "color-contrast": { enabled: false } } });
  expect(result.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`)).toEqual([]);
}

describe("Administration", () => {
  it("shows every section to an Owner, with the roles view, the keys link and the audit export", async () => {
    server(owner);
    const { container } = renderApp("/admin");
    expect(await screen.findByRole("heading", { level: 1, name: "Administration" })).toBeInTheDocument();
    for (const name of ["Auditor grants", "Alert routes", "Signing keys", "Audit log", "Roles"]) {
      expect(await screen.findByRole("heading", { level: 2, name })).toBeInTheDocument();
    }
    expect(screen.getByRole("link", { name: "Open signing keys" })).toHaveAttribute("href", "/keys");
    expect(screen.getByRole("link", { name: "Export the audit log" })).toHaveAttribute("href", "/api/v1/audit/export");
    const people = await screen.findByRole("table", { name: /people named in the roles file/i });
    expect(within(people).getByText("qr@example.com")).toBeInTheDocument();
    expect(await screen.findByText("1 active grant of 1 grant in total.")).toBeInTheDocument();
    expect(screen.getByText("1 alert route.")).toBeInTheDocument();
    const nav = screen.getByRole("navigation", { name: "Main" });
    expect(within(nav).getByRole("link", { name: "Administration" })).toHaveAttribute("href", "/admin");
    expect(within(nav).getByRole("link", { name: "Auditor grants" })).toHaveAttribute("href", "/admin/grants");
    expect(within(nav).getByRole("link", { name: "Alert routes" })).toHaveAttribute("href", "/admin/alert-routes");
    await expectNoAxeViolations(container);
  });

  it("shows an Analyst only the sections their role allows, and never asks for grants or roles", async () => {
    const { fetchMock } = server(analyst);
    renderApp("/admin");
    expect(await screen.findByRole("heading", { level: 2, name: "Alert routes" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { level: 2, name: "Signing keys" })).toBeInTheDocument();
    expect(screen.queryByRole("heading", { level: 2, name: "Auditor grants" })).toBeNull();
    expect(screen.queryByRole("heading", { level: 2, name: "Roles" })).toBeNull();
    expect(screen.queryByRole("heading", { level: 2, name: "Audit log" })).toBeNull();
    const nav = screen.getByRole("navigation", { name: "Main" });
    expect(within(nav).queryByRole("link", { name: "Auditor grants" })).toBeNull();
    await waitFor(() => expect(fetchMock).toHaveBeenCalled());
    const paths = fetchMock.mock.calls.map((c) => new URL(String(c[0]), "http://localhost").pathname);
    expect(paths).not.toContain("/api/v1/grants");
    expect(paths).not.toContain("/api/v1/admin/roles");
  });

  it("tells a Viewer they have no administration rights and hides the navigation entry", async () => {
    server(viewer);
    renderApp("/admin");
    expect(await screen.findByText("Your role has no administration rights on this server.")).toBeInTheDocument();
    const nav = screen.getByRole("navigation", { name: "Main" });
    expect(within(nav).queryByRole("link", { name: "Administration" })).toBeNull();
  });

  it("is linked from Settings only with an administration permission", async () => {
    server(owner);
    const { unmount } = renderApp("/settings");
    expect(await screen.findByRole("link", { name: "Open Administration" })).toHaveAttribute("href", "/admin");
    unmount();
    server(viewer);
    renderApp("/settings");
    expect(await screen.findByRole("heading", { level: 1, name: "Settings" })).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole("heading", { name: "Administration" })).toBeNull());
  });
});

describe("Alert routes", () => {
  it("lists routes without the webhook URL, only its last four characters and fingerprint", async () => {
    server(owner);
    const { container } = renderApp("/admin/alert-routes");
    const table = await screen.findByRole("table", { name: /alert routes, by name/i });
    const row = within(table).getByRole("row", { name: /ops/ });
    expect(within(row).getByText("…9876")).toBeInTheDocument();
    expect(within(row).getByText("sha256:0123456789abcdef")).toBeInTheDocument();
    expect(within(row).getByText(/providers: m365; kinds: drift; severity medium or higher/)).toBeInTheDocument();
    expect(container.textContent).not.toMatch(/https?:\/\//);
    // Breadcrumbs place the page under Administration.
    expect(screen.getByRole("navigation", { name: "Breadcrumb" })).toHaveTextContent(/Administration.*Alert routes/);
    await expectNoAxeViolations(container);
  });

  it("creates a route with the CSRF token and an Idempotency-Key, from an accessible form", async () => {
    const { writes } = server(owner, { routes: [] });
    renderApp("/admin/alert-routes");
    expect(await screen.findByText("No alert routes yet.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "New route" }));
    const form = await screen.findByRole("form", { name: "New alert route" });
    fireEvent.change(within(form).getByLabelText("Name"), { target: { value: "siem" } });
    fireEvent.change(within(form).getByLabelText("Webhook URL"), { target: { value: "https://siem.example/hook" } });
    fireEvent.change(within(form).getByLabelText("Providers"), { target: { value: "m365, gws" } });
    fireEvent.change(within(form).getByLabelText("Minimum severity"), { target: { value: "high" } });
    fireEvent.click(within(form).getByRole("button", { name: "Create route" }));
    await waitFor(() => expect(writes).toHaveLength(1));
    const w = writes[0];
    expect(w?.method).toBe("POST");
    expect(w?.path).toBe("/api/v1/alerts/routes");
    expect(w?.headers["X-CSRF-Token"]).toBe(CSRF);
    expect(w?.headers["Idempotency-Key"]).toMatch(/^"[0-9a-f-]{32,36}"$/);
    expect(w?.body).toEqual({
      name: "siem",
      match: { providers: ["m365", "gws"], evidenceTypes: [], streams: [], kinds: [], states: [], minSeverity: "high" },
      webhook: { url: "https://siem.example/hook" },
    });
    expect(await screen.findByRole("row", { name: /siem/ })).toBeInTheDocument();
  });

  it("edits with If-Match and leaves the write-only URL out when it is not retyped", async () => {
    const { writes } = server(owner);
    renderApp("/admin/alert-routes");
    fireEvent.click(await screen.findByRole("button", { name: "Edit ops" }));
    const form = await screen.findByRole("form", { name: /edit the alert route/i });
    expect(within(form).getByLabelText("Name")).toBeDisabled();
    expect(within(form).getByLabelText("Webhook URL")).toHaveValue("");
    expect(within(form).getByText(/Leave empty to keep the stored URL \(ending …9876\)/)).toBeInTheDocument();
    fireEvent.change(within(form).getByLabelText("Kinds"), { target: { value: "drift, gap" } });
    fireEvent.click(within(form).getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0]?.method).toBe("PUT");
    expect(writes[0]?.headers["If-Match"]).toBe(ETAG);
    expect(writes[0]?.body).toMatchObject({ webhook: { secretEnv: "EVIDENCEMESH_ALERT_OPS" } });
    expect((writes[0]?.body as { webhook: { url?: string } }).webhook.url).toBeUndefined();
    expect((writes[0]?.body as { name?: string }).name).toBeUndefined();
  });

  it("explains a stale edit (412) and keeps the form open", async () => {
    server(owner, { routes: [route({ etag: `"${"b".repeat(64)}"` })] });
    renderApp("/admin/alert-routes");
    fireEvent.click(await screen.findByRole("button", { name: "Edit ops" }));
    const form = await screen.findByRole("form", { name: /edit the alert route/i });
    fireEvent.click(within(form).getByRole("button", { name: "Save changes" }));
    expect(await within(form).findByText(/Someone changed this route after you opened it/)).toBeInTheDocument();
    expect(within(form).getByRole("alert")).toBeInTheDocument();
  });

  it("asks before deleting, sends If-Match, and cancelling sends nothing", async () => {
    const { writes } = server(owner);
    renderApp("/admin/alert-routes");
    fireEvent.click(await screen.findByRole("button", { name: "Delete ops" }));
    const dialog = await screen.findByRole("dialog", { name: "Delete this alert route?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(writes).toHaveLength(0);
    fireEvent.click(screen.getByRole("button", { name: "Delete ops" }));
    const again = await screen.findByRole("dialog", { name: "Delete this alert route?" });
    fireEvent.click(within(again).getByRole("button", { name: "Delete route" }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0]).toMatchObject({ method: "DELETE", path: "/api/v1/alerts/routes/ops" });
    expect(writes[0]?.headers["If-Match"]).toBe(ETAG);
    expect(await screen.findByText("No alert routes yet.")).toBeInTheDocument();
  });

  it("sends a test alert after confirmation and shows the outcome", async () => {
    const { writes } = server(owner);
    renderApp("/admin/alert-routes");
    fireEvent.click(await screen.findByRole("button", { name: "Send a test alert to ops" }));
    const dialog = await screen.findByRole("dialog", { name: "Send a test alert?" });
    expect(within(dialog).getByText(/It carries no test result/)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Send test alert" }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0]).toMatchObject({ method: "POST", path: "/api/v1/alerts/routes/ops/test" });
    expect(await screen.findAllByText("Test alert delivered to “ops” (HTTP 200).")).not.toHaveLength(0);
  });

  it("explains a server without a routes file", async () => {
    server(owner, { noRoutes: true });
    renderApp("/admin/alert-routes");
    expect(await screen.findByText("Not set up on this server.")).toBeInTheDocument();
    expect(screen.getByText("--alert-routes FILE")).toBeInTheDocument();
  });

  it("refuses the page to a caller without alerts:admin and asks the server nothing", async () => {
    const { fetchMock } = server(viewer);
    renderApp("/admin/alert-routes");
    expect(await screen.findByText("You cannot manage alert routes.")).toBeInTheDocument();
    const paths = fetchMock.mock.calls.map((c) => new URL(String(c[0]), "http://localhost").pathname);
    expect(paths).not.toContain("/api/v1/alerts/routes");
  });
});

describe("Auditor grants", () => {
  it("lists grants without tokens and with their status", async () => {
    server(owner, { grants: [grant(), grant({ name: "old", status: "revoked", revoked: "2026-12-01T00:00:00Z" })] });
    const { container } = renderApp("/admin/grants");
    const table = await screen.findByRole("table", { name: /auditor grants, by name/i });
    const active = within(table).getByRole("row", { name: /acme-q4/ });
    expect(within(active).getByText("active")).toBeInTheDocument();
    expect(within(active).getByText("fedcba9876543210")).toBeInTheDocument();
    expect(within(active).getByRole("link", { name: "run_0123456789abcdef0123456789abcdef" })).toBeInTheDocument();
    const revoked = within(table).getByRole("row", { name: /^old/ });
    expect(within(revoked).queryByRole("button", { name: /revoke/i })).toBeNull();
    expect(container.textContent).not.toMatch(/ema_/);
    await expectNoAxeViolations(container);
  });

  it("creates a token grant and shows the token once, in a dialog", async () => {
    const { writes } = server(owner, { grants: [] });
    renderApp("/admin/grants");
    fireEvent.click(await screen.findByRole("button", { name: "New grant" }));
    const form = await screen.findByRole("form", { name: "New auditor grant" });
    fireEvent.change(within(form).getByLabelText("Name"), { target: { value: "ext-2027" } });
    fireEvent.change(within(form).getByLabelText("Runs"), {
      target: { value: "run_0123456789abcdef0123456789abcdef\n" },
    });
    fireEvent.change(within(form).getByLabelText("Expires after (days)"), { target: { value: "14" } });
    fireEvent.click(within(form).getByRole("button", { name: "Create grant" }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0]?.headers["X-CSRF-Token"]).toBe(CSRF);
    expect(writes[0]?.body).toEqual({
      name: "ext-2027",
      runs: ["run_0123456789abcdef0123456789abcdef"],
      auditLog: false,
      expiresInDays: 14,
      token: true,
    });
    const dialog = await screen.findByRole("dialog", { name: "Grant token: shown once" });
    expect(within(dialog).getByLabelText(/Token for the grant “ext-2027”/)).toHaveValue(`ema_${"T".repeat(43)}`);
    fireEvent.click(within(dialog).getByRole("button", { name: "I have copied the token" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    // Gone for good: the list never shows it.
    expect(document.body.textContent).not.toContain(`ema_${"T".repeat(43)}`);
  });

  it("asks before revoking", async () => {
    const { writes } = server(owner);
    renderApp("/admin/grants");
    fireEvent.click(await screen.findByRole("button", { name: "Revoke acme-q4" }));
    const dialog = await screen.findByRole("dialog", { name: "Revoke this grant?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Revoke grant" }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0]).toMatchObject({ method: "POST", path: "/api/v1/grants/acme-q4/revoke" });
    await waitFor(() => expect(screen.queryByRole("button", { name: "Revoke acme-q4" })).toBeNull());
    expect(screen.getAllByText("revoked").length).toBeGreaterThan(0);
  });

  it("is refused to an Analyst", async () => {
    server(analyst);
    renderApp("/admin/grants");
    expect(await screen.findByText("You cannot manage auditor grants.")).toBeInTheDocument();
  });
});
