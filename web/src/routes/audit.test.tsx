import { describe, expect, it } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import axe from "axe-core";
import { mockApi, renderApp } from "../test/render";
import * as fx from "../test/fixtures";
import type { AuditEntry, AuditPage } from "../api/client";

// The audit log page (ADR-0021): shown only with audit:read; lists entries newest first with
// server-side filters and paging; offers the signed export when the server can sign.

const health = { body: { status: "ok", version: "test", api: "v1" } };
const reviewer = {
  method: "session",
  subject: "qr",
  email: "qr@example.com",
  expiresAt: "2027-01-15T09:00:00Z",
  role: "Quality Reviewer",
  permissions: ["read", "pack:generate", "alerts:admin", "scenarios:request", "auditors:grant", "audit:read"],
};
const viewer = { ...reviewer, subject: "v", email: "v@example.com", role: "Viewer", permissions: ["read"] };

const entry = (seq: number, over: Partial<AuditEntry> = {}): AuditEntry => ({
  seq,
  time: `2026-12-18T10:00:0${seq % 10}.000Z`,
  org: "default",
  authMethod: "session",
  subject: "qr",
  email: "qr@example.com",
  role: "Quality Reviewer",
  action: "streams.list",
  method: "GET",
  route: "/api/v1/streams",
  clientIp: "192.0.2.1",
  userAgent: "Mozilla/5.0",
  status: 200,
  outcome: "ok",
  requestId: `req${seq}`,
  ...over,
});

const page1: AuditPage = {
  organisation: "default",
  treeSize: 4,
  signing: true,
  nextCursor: "2",
  entries: [
    entry(3, { action: "audit.list", route: "/api/v1/audit", status: 0, outcome: "started" }),
    entry(2, {
      authMethod: "none",
      subject: undefined,
      email: undefined,
      role: undefined,
      action: "run.read",
      route: "/api/v1/runs/{runId}",
      resources: { runId: fx.RUN_FAIL },
      status: 401,
      outcome: "unauthenticated",
    }),
  ],
};
const page2: AuditPage = {
  organisation: "default",
  treeSize: 4,
  signing: true,
  entries: [entry(1, { authMethod: "token", subject: "token:ci", email: undefined, role: undefined }), entry(0)],
};

function serve(me: unknown, opts: { signing?: boolean; forbid?: boolean } = {}) {
  return mockApi((url) => {
    if (url.pathname === "/api/v1/me") return { body: me };
    if (url.pathname === "/api/v1/health") return health;
    if (url.pathname === "/api/v1/audit") {
      if (opts.forbid) return { status: 403, body: fx.problem("forbidden", 403, 'the role "Viewer" does not have "audit:read"') };
      const p = url.searchParams.get("cursor") === "2" ? page2 : page1;
      return { body: { ...p, signing: opts.signing ?? true } };
    }
    return undefined;
  });
}

function defined<T>(v: T | undefined, what: string): T {
  if (v === undefined) throw new Error(`missing ${what}`);
  return v;
}
const row = (rows: HTMLElement[], i: number) => defined(rows[i], `row ${i}`);

const auditCalls = (fetchMock: ReturnType<typeof mockApi>) =>
  fetchMock.mock.calls
    .map((c) => new URL(String(c[0]), "http://localhost"))
    .filter((u) => u.pathname === "/api/v1/audit");

describe("Audit log", () => {
  it("is offered under Help and settings with audit:read, and lists entries newest first", async () => {
    const fetchMock = serve(reviewer);
    const { container } = renderApp("/audit");
    expect(await screen.findByRole("heading", { level: 1, name: "Audit log" })).toBeInTheDocument();
    const nav = screen.getByRole("navigation", { name: "Main" });
    expect(await within(nav).findByRole("link", { name: "Audit log" })).toHaveAttribute("href", "/audit");
    const table = await screen.findByRole("table", { name: /audit log entries, newest first/i });
    let rows = within(table).getAllByRole("row").slice(1);
    expect(rows).toHaveLength(2);
    expect(within(row(rows, 0)).getByText("audit.list")).toBeInTheDocument();
    expect(within(row(rows, 0)).getByText("started", { selector: "span" })).toBeInTheDocument();
    expect(within(row(rows, 1)).getByText(`runId=${fx.RUN_FAIL}`)).toBeInTheDocument();
    expect(within(row(rows, 1)).getByText("no credential")).toBeInTheDocument();
    // The export link and how to verify it.
    const exp = screen.getByRole("link", { name: "Export audit log (JSON)" });
    expect(exp).toHaveAttribute("href", "/api/v1/audit/export");
    expect(exp).toHaveAttribute("download");
    expect(screen.getByText(/emverify audit --key PUB.pem/)).toBeInTheDocument();
    // The next (older) page.
    fireEvent.click(screen.getByRole("button", { name: "Load more entries" }));
    await waitFor(() => expect(within(table).getAllByRole("row")).toHaveLength(5));
    rows = within(table).getAllByRole("row").slice(1);
    expect(within(row(rows, 2)).getByText("token:ci")).toBeInTheDocument();
    expect(auditCalls(fetchMock).map((u) => u.searchParams.get("cursor"))).toEqual([null, "2"]);
    expect(screen.getByText("Showing all 4 entries.")).toBeInTheDocument();
    const result = await axe.run(container, { rules: { "color-contrast": { enabled: false } } });
    expect(result.violations.map((v) => v.id)).toEqual([]);
  });

  it("sends the filters to the server", async () => {
    const fetchMock = serve(reviewer);
    renderApp("/audit");
    await screen.findByRole("table", { name: /audit log entries/i });
    fireEvent.change(screen.getByLabelText("Who (subject, exact)"), { target: { value: "token:ci" } });
    fireEvent.change(screen.getByLabelText(/^Action/), { target: { value: "run." } });
    fireEvent.change(screen.getByLabelText("Result"), { target: { value: "denied" } });
    fireEvent.change(screen.getByLabelText("From (UTC day)"), { target: { value: "2026-12-01" } });
    fireEvent.change(screen.getByLabelText("To (UTC day)"), { target: { value: "2026-12-18" } });
    fireEvent.click(screen.getByRole("button", { name: "Apply filter" }));
    await waitFor(() => expect(auditCalls(fetchMock).length).toBeGreaterThan(1));
    const last = defined(auditCalls(fetchMock).at(-1), "audit call");
    expect(last.searchParams.get("subject")).toBe("token:ci");
    expect(last.searchParams.get("action")).toBe("run.");
    expect(last.searchParams.get("outcome")).toBe("denied");
    expect(last.searchParams.get("from")).toBe("2026-12-01T00:00:00Z");
    expect(last.searchParams.get("to")).toBe("2026-12-18T23:59:59Z");
    expect(screen.getByRole("link", { name: "Clear filter" })).toBeInTheDocument();
  });

  it("says when the server cannot sign an export", async () => {
    serve(reviewer, { signing: false });
    renderApp("/audit");
    expect(await screen.findByText(/has no key to sign audit tree heads/)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Export audit log (JSON)" })).toBeNull();
  });

  it("is not offered without audit:read, and explains a 403", async () => {
    serve(viewer, { forbid: true });
    renderApp("/audit");
    expect(await screen.findByRole("heading", { name: /needs the audit:read permission/ })).toBeInTheDocument();
    const nav = screen.getByRole("navigation", { name: "Main" });
    expect(within(nav).queryByRole("link", { name: "Audit log" })).toBeNull();
    expect(within(nav).getByRole("link", { name: "Settings" })).toBeInTheDocument();
  });

  it("is offered to an auditor whose grant includes the audit log", async () => {
    serve({
      method: "grant",
      subject: "grant:audit-firm",
      grantName: "audit-firm",
      expiresAt: "2027-01-15T09:00:00Z",
      grants: [{ name: "audit-firm", runs: [], auditLog: true, expiresAt: "2027-01-15T09:00:00Z" }],
      permissions: ["audit:read"],
    });
    renderApp("/");
    const panel = await screen.findByRole("region", { name: "Your auditor access" });
    expect(within(panel).getByRole("link", { name: "audit log" })).toHaveAttribute("href", "/audit");
    const nav = await screen.findByRole("navigation", { name: "Help and settings" });
    expect(await within(nav).findByRole("link", { name: "Audit log" })).toBeInTheDocument();
    expect(within(nav).queryByRole("link", { name: "Runs" })).toBeNull();
  });
});
