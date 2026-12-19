// Administration and alert routes (ADR-0023; PRD F-WEB-05, F-WEB-06, FR-WEB-05, FR-WEB-06).
// scripts/e2e.sh starts an emserver with an API token (read, alerts:admin), an alert routes file,
// plain-http webhooks to loopback allowed and an audit log file, plus a local webhook receiver
// that checks each delivery's HMAC signature. The browser sends the token as a header, so it has
// exactly those permissions: the Auditor grants and Roles sections stay hidden (this E2E setup has
// no identity provider for a signed-in Owner; those are covered by the unit and Go tests).
import { readFileSync } from "node:fs";
import { expect, test, type BrowserContext } from "@playwright/test";
import { env, expectNoSeriousA11yViolations, pageReady } from "./helpers";

interface Received {
  path: string;
  verified: boolean;
  kind: string;
  alertId: string;
}

interface AuditLine {
  action: string;
  status: number;
  outcome: string;
  subject?: string;
  change?: { target: string; before?: string; after?: string };
}

test.describe.serial("Administration: alert routes (F-WEB-05, F-WEB-06)", () => {
  let ctx: BrowserContext;
  test.beforeAll(async ({ browser }) => {
    ctx = await browser.newContext({
      baseURL: env("EM_E2E_ADMIN_URL"),
      extraHTTPHeaders: { Authorization: `Bearer ${env("EM_E2E_ADMIN_TOKEN")}` },
    });
  });
  test.afterAll(async () => {
    await ctx.close();
  });

  test("the Administration area shows only the sections the token may use", async () => {
    const page = await ctx.newPage();
    await page.goto("/admin");
    await pageReady(page, "Administration");
    await expect(page.getByRole("heading", { level: 2, name: "Alert routes" })).toBeVisible();
    await expect(page.getByRole("heading", { level: 2, name: "Signing keys" })).toBeVisible();
    await expect(page.getByRole("heading", { level: 2, name: "Auditor grants" })).toHaveCount(0);
    await expect(page.getByRole("heading", { level: 2, name: "Roles" })).toHaveCount(0);
    await expect(page.getByRole("link", { name: "Open signing keys" })).toHaveAttribute("href", "/keys");
    // The server enforces it too: the grants and roles endpoints refuse this token.
    expect((await ctx.request.get("/api/v1/grants")).status()).toBe(403);
    expect((await ctx.request.get("/api/v1/admin/roles")).status()).toBe(403);
    await expectNoSeriousA11yViolations(page, "the Administration page");
  });

  test("create, test-send (HMAC verified by the receiver), edit and delete a route; every change audited", async () => {
    const receiver = env("EM_E2E_RECEIVER_URL");
    const hook = `${receiver}/hook`;
    const page = await ctx.newPage();
    await page.goto("/admin/alert-routes");
    await pageReady(page, "Alert routes");
    await expect(page.getByText("No alert routes yet.")).toBeVisible();

    // Create.
    await page.getByRole("button", { name: "New route" }).click();
    const form = page.getByRole("form", { name: "New alert route" });
    await form.getByLabel("Name").fill("e2e-hook");
    await form.getByLabel("Webhook URL").fill(hook);
    await form.getByLabel("Signing secret variable (optional)").fill("EVIDENCEMESH_ALERT_E2E_SECRET");
    await form.getByLabel("Providers").fill("sim");
    await expectNoSeriousA11yViolations(page, "the new alert route form");
    await form.getByRole("button", { name: "Create route" }).click();
    const row = page.getByRole("row", { name: /e2e-hook/ });
    await expect(row).toBeVisible();
    await expect(row.getByText("…hook")).toBeVisible();
    // Write-only: the URL is never shown again, in the page or in the API's answer.
    await expect(page.locator("body")).not.toContainText(receiver.replace(/^http:\/\//, ""));
    expect(await (await ctx.request.get("/api/v1/alerts/routes")).text()).not.toContain(hook);

    // Test-send, after confirmation; the receiver checked the signature.
    await row.getByRole("button", { name: "Send a test alert to e2e-hook" }).click();
    const dialog = page.getByRole("dialog", { name: "Send a test alert?" });
    await expect(dialog.getByText(/It carries no test result/)).toBeVisible();
    await dialog.getByRole("button", { name: "Send test alert" }).click();
    await expect(page.getByRole("status").getByText("Test alert delivered to “e2e-hook”.").first()).toBeVisible();
    const received = (await (await ctx.request.get(`${receiver}/received`)).json()) as Received[];
    expect(received).toHaveLength(1);
    expect(received[0]).toMatchObject({ path: "/hook", verified: true, kind: "test" });

    // Edit (If-Match from the list's etag); the URL is kept without retyping it.
    await row.getByRole("button", { name: "Edit e2e-hook" }).click();
    const edit = page.getByRole("form", { name: /edit the alert route/i });
    await expect(edit.getByLabel("Webhook URL")).toHaveValue("");
    await edit.getByLabel("Kinds").fill("drift, gap");
    await edit.getByRole("button", { name: "Save changes" }).click();
    await expect(page.getByRole("row", { name: /e2e-hook/ }).getByText(/kinds: drift, gap/)).toBeVisible();

    // Delete, after confirmation.
    await page.getByRole("button", { name: "Delete e2e-hook" }).click();
    await page.getByRole("dialog", { name: "Delete this alert route?" }).getByRole("button", { name: "Delete route" }).click();
    await expect(page.getByText("No alert routes yet.")).toBeVisible();

    // FR-WEB-06: each action is in the audit log, with the target and state hashes, and never the URL.
    const raw = readFileSync(env("EM_E2E_ADMIN_AUDIT_LOG"), "utf8");
    expect(raw).not.toContain(hook);
    const lines = raw
      .split("\n")
      .filter((l) => l.trim() !== "")
      .map((l) => JSON.parse(l) as AuditLine)
      .filter((e) => e.outcome === "ok" && e.change?.target === "alert-route:e2e-hook");
    expect(lines.map((e) => e.action)).toEqual([
      "alerts.route-create",
      "alerts.route-test",
      "alerts.route-update",
      "alerts.route-delete",
    ]);
    for (const e of lines) expect(e.subject).toBe("token:e2e-admin");
    expect(lines[0]?.change?.before).toBeUndefined();
    expect(lines[3]?.change?.after).toBeUndefined();
  });
});
