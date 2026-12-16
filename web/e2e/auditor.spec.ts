// F-ADM-08 / FR-ADM-05: an External Auditor grant token opens one run (detail, report, pack) and
// nothing else. scripts/e2e.sh starts a second emserver over the same store with only a grants
// file, and mints a grant token for EM_E2E_AUDITOR_RUN with `emctl grants new --token`.
import { spawnSync } from "node:child_process";
import { writeFileSync } from "node:fs";
import path from "node:path";
import { expect, request as playwrightRequest, test } from "@playwright/test";
import { env, expectNoSeriousA11yViolations, pageReady } from "./helpers";

test.describe("External Auditor grant (F-ADM-08)", () => {
  test("opens only the granted run, whose pack verifies", async ({ browser }, testInfo) => {
    const base = env("EM_E2E_AUDITOR_URL");
    const run = env("EM_E2E_AUDITOR_RUN");
    const other = env("EM_E2E_AUDITOR_OTHER_RUN");
    const context = await browser.newContext({
      baseURL: base,
      extraHTTPHeaders: { Authorization: `Bearer ${env("EM_E2E_AUDITOR_TOKEN")}` },
    });
    try {
      const page = await context.newPage();
      await page.goto("/");
      const panel = page.getByRole("region", { name: "Your auditor access" });
      await expect(panel.getByText("e2e-auditor")).toBeVisible();
      await expect(page.getByRole("banner").getByText(/^Auditor grant/)).toBeVisible();
      // The pages a grant cannot open are not offered.
      await expect(page.getByRole("navigation", { name: "Main" })).toHaveCount(0);
      await expectNoSeriousA11yViolations(page, "auditor overview");

      await panel.getByRole("link", { name: run }).click();
      await pageReady(page, new RegExp(run));
      await expect(page.getByRole("heading", { name: "Verification", exact: true })).toBeVisible();
      // The page offers the pack. A browser download does not carry the test's bearer header (a
      // real auditor browser uses a session cookie), so the same URL is fetched with the token.
      const link = page.getByRole("link", { name: "Download evidence pack (ZIP)" });
      await expect(link).toHaveAttribute("href", `/api/v1/runs/${run}/pack`);
      const res = await context.request.get(`/api/v1/runs/${run}/pack`);
      expect(res.status()).toBe(200);
      const zip = testInfo.outputPath(`${run}.zip`);
      writeFileSync(zip, await res.body());
      const store = env("EM_E2E_STORE");
      const v = spawnSync(
        env("EM_E2E_EMVERIFY"),
        ["--key", path.join(store, "keys", "root-key.pub.pem"), "--tsa-root", path.join(store, "keys", "dev-tsa-root.pem"), zip],
        { encoding: "utf8" },
      );
      expect(v.status, `${v.stdout}${v.stderr}`).toBe(0);
      await expectNoSeriousA11yViolations(page, "auditor run page");

      // Another run is refused, in the app and over the API; so is every other endpoint.
      await page.goto(`/runs/${other}`);
      await expect(page.getByText("You do not have access to this.")).toBeVisible();
      await expect(page.getByText("your auditor grant does not cover this run")).toBeVisible();
      const api = context.request;
      for (const p of [`/api/v1/runs/${run}`, `/api/v1/runs/${run}/report`, `/api/v1/runs/${run}/pack`]) {
        expect((await api.get(p)).status(), p).toBe(200);
      }
      for (const p of [`/api/v1/runs/${other}`, `/api/v1/runs/${other}/pack`, "/api/v1/runs", "/api/v1/streams", "/api/v1/feed.atom"]) {
        expect((await api.get(p)).status(), p).toBe(403);
      }
    } finally {
      await context.close();
    }
    // Without the token, nothing but the public routes.
    const anonymous = await playwrightRequest.newContext({ baseURL: base });
    try {
      expect((await anonymous.get(`/api/v1/runs/${run}`)).status()).toBe(401);
      expect((await anonymous.get("/api/v1/health")).status()).toBe(200);
    } finally {
      await anonymous.dispose();
    }
  });
});
