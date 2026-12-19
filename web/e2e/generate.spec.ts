// ADR-0024 / FR-WEB-04 (ADR-0012 slice 2): "Generate pack" on the period pack preview. scripts/e2e.sh
// starts an emserver over the e2e store with the store's file key (`--pack-key`) and an API token
// scoped read + pack:generate. The test previews a period, generates the pack on the server, waits
// for the job, downloads the ZIP and checks it offline with emverify, as the page tells the user to.
import { spawnSync } from "node:child_process";
import { writeFileSync } from "node:fs";
import path from "node:path";
import { expect, test } from "@playwright/test";
import {
  env,
  expectNoSeriousA11yViolations,
  pageReady,
  runDays,
} from "./helpers";

/** The UTC midnight after a day (the period's end is exclusive). */
function dayAfter(day: string): string {
  const t = new Date(`${day}T00:00:00Z`);
  t.setUTCDate(t.getUTCDate() + 1);
  return t.toISOString().replace(".000Z", "Z");
}

test.describe("Generate pack (ADR-0024)", () => {
  test("generates the previewed period pack on the server; the download verifies with emverify", async ({
    browser,
  }, testInfo) => {
    test.setTimeout(90_000);
    const base = env("EM_E2E_GEN_URL");
    const token = env("EM_E2E_GEN_TOKEN");
    const context = await browser.newContext({
      baseURL: base,
      extraHTTPHeaders: { Authorization: `Bearer ${token}` },
    });
    try {
      const d = await runDays(context.request);
      const page = await context.newPage();
      await page.goto(`/packs?from=${d.first}&to=${d.last}`);
      await pageReady(page, "Period Validation Evidence Pack");
      await expect(
        page.getByRole("heading", { name: /^Runs \(\d+\)$/ }),
      ).toBeVisible();

      await page.getByRole("button", { name: "Generate pack" }).click();
      // The job runs: the page shows its progress, then the download and the emverify command.
      const download = page.getByRole("link", {
        name: /^Download bundle_[0-9a-f]{32}\.zip$/,
      });
      await expect(download).toBeVisible({ timeout: 60_000 });
      const command = page
        .getByText(
          /emverify --key "\$EM_PUBLISHER_KEY" --tsa-root "\$EM_TSA_ROOT"/,
        )
        .first();
      await expect(command).toBeVisible();
      await expectNoSeriousA11yViolations(
        page,
        "Packs preview with a finished job",
      );

      // The download: fetched with the token (a browser download would not carry the test's header).
      const href = await download.getAttribute("href");
      expect(href).toMatch(
        /^\/api\/v1\/packs\/jobs\/job_[0-9a-f]{24}\/download$/,
      );
      if (!href) throw new Error("the download link has no href");
      const res = await context.request.get(href);
      expect(res.status()).toBe(200);
      const body = await res.body();
      const name = (await download.getAttribute("download")) ?? "pack.zip";
      const file = testInfo.outputPath(name);
      writeFileSync(file, body);

      // The exact command the page shows, with the store's trust inputs for the two variables.
      const keys = path.join(env("EM_E2E_STORE"), "keys");
      const v = spawnSync(
        env("EM_E2E_EMVERIFY"),
        [
          "--key",
          path.join(keys, "root-key.pub.pem"),
          "--tsa-root",
          path.join(keys, "dev-tsa-root.pem"),
          file,
        ],
        { encoding: "utf8" },
      );
      expect(v.status, `${v.stdout}${v.stderr}`).toBe(0);

      // A second request for the same pack with a stale ETag is refused (412): the server builds
      // only the selection the caller saw.
      const stale = await context.request.post("/api/v1/packs/jobs", {
        data: {
          kind: "period-pack",
          from: `${d.first}T00:00:00Z`,
          to: dayAfter(d.last),
        },
        headers: { "If-Match": '"stale"', "Content-Type": "application/json" },
      });
      expect(stale.status()).toBe(412);
    } finally {
      await context.close();
    }
  });
});
