// ADR-0021 / PRD FR-ADM-03, F-ADM-05: the tamper-evident audit log. scripts/e2e.sh gives the
// auditor emserver an audit log file and a tree head signing key, and mints a second grant token
// that includes the audit log (`emctl grants new --token --audit-log`). Requests made with the
// run-only grant are on the record; the export verifies offline with `emverify audit`.
import { spawnSync } from "node:child_process";
import { readFileSync, writeFileSync } from "node:fs";
import path from "node:path";
import { expect, test } from "@playwright/test";
import { env, expectNoSeriousA11yViolations, pageReady } from "./helpers";

test.describe("Audit log (ADR-0021)", () => {
  test("records requests, shows them to an auditor with the audit log, and exports a log that verifies", async ({
    browser,
    playwright,
  }, testInfo) => {
    const base = env("EM_E2E_AUDITOR_URL");
    const runToken = env("EM_E2E_AUDITOR_TOKEN");
    const auditToken = env("EM_E2E_AUDIT_TOKEN");
    // Some history: a run read with the run-only grant (with a secret-looking query string that
    // must never be recorded), a refused request, and a request with no credential.
    const other = await playwright.request.newContext({ baseURL: base, extraHTTPHeaders: { Authorization: `Bearer ${runToken}` } });
    try {
      expect((await other.get(`/api/v1/runs/${env("EM_E2E_AUDITOR_RUN")}?x=e2e-secret-query`)).status()).toBe(400);
      expect((await other.get(`/api/v1/runs/${env("EM_E2E_AUDITOR_RUN")}`)).status()).toBe(200);
      expect((await other.get("/api/v1/streams")).status()).toBe(403);
      expect((await other.get("/api/v1/audit")).status()).toBe(403);
    } finally {
      await other.dispose();
    }
    const context = await browser.newContext({ baseURL: base, extraHTTPHeaders: { Authorization: `Bearer ${auditToken}` } });
    try {
      const page = await context.newPage();
      await page.goto("/");
      const panel = page.getByRole("region", { name: "Your auditor access" });
      await expect(panel.getByText("e2e-audit")).toBeVisible();
      await panel.getByRole("link", { name: "audit log" }).click();
      await pageReady(page, "Audit log");
      const table = page.getByRole("table", { name: /audit log entries, newest first/i });
      await expect(table).toBeVisible();
      await expect(table.getByText("grant:e2e-auditor").first()).toBeVisible();
      await expect(table.getByText("run.read").first()).toBeVisible();
      await expect(table.getByText("denied").first()).toBeVisible();
      await expect(page.getByRole("link", { name: "Export audit log (JSON)" })).toHaveAttribute("href", "/api/v1/audit/export");
      await expectNoSeriousA11yViolations(page, "audit log page");

      // The export: fetched with the token (a browser download would not carry the test's header).
      const res = await context.request.get("/api/v1/audit/export");
      expect(res.status()).toBe(200);
      const body = await res.body();
      const text = body.toString("utf8");
      for (const secret of [runToken, auditToken, "e2e-secret-query"]) {
        expect(text.includes(secret), `the export holds ${secret.slice(0, 8)}…`).toBe(false);
      }
      const file = testInfo.outputPath("audit-export.json");
      writeFileSync(file, body);
      const keys = path.join(env("EM_E2E_STORE"), "keys");
      const verify = (...args: string[]) =>
        spawnSync(
          env("EM_E2E_EMVERIFY"),
          [
            "audit",
            "--key",
            path.join(keys, "root-key.pub.pem"),
            "--key-history",
            path.join(keys, "history.jsonl"),
            "--tsa-root",
            path.join(keys, "dev-tsa-root.pem"),
            ...args,
          ],
          { encoding: "utf8" },
        );
      let v = verify(file);
      expect(v.status, `${v.stdout}${v.stderr}`).toBe(0);
      expect(v.stdout).toContain("RESULT: audit export verified");

      // A later export extends the first; an edited copy of the first does not verify.
      const later = testInfo.outputPath("audit-export-later.json");
      writeFileSync(later, await (await context.request.get("/api/v1/audit/export")).body());
      v = verify("--previous", file, later);
      expect(v.status, `${v.stdout}${v.stderr}`).toBe(0);
      const edited = testInfo.outputPath("audit-export-edited.json");
      writeFileSync(edited, readFileSync(file, "utf8").replace('"status": 403', '"status": 200'));
      v = verify(edited);
      expect(v.status, v.stdout).toBe(1);
    } finally {
      await context.close();
    }
  });
});
