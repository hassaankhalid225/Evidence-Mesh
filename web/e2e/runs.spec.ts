// FR-WEB-03: the run explorer lists all runs with filters and allows the signed pack to be
// downloaded; the downloaded ZIP verifies with emverify (and a changed copy does not).
import { spawnSync } from "node:child_process";
import { copyFileSync, readFileSync, writeFileSync } from "node:fs";
import path from "node:path";
import { expect, test } from "@playwright/test";
import { allRuns, env, expectNoSeriousA11yViolations, pageReady } from "./helpers";

function emverify(zip: string): { status: number | null; out: string } {
  const store = env("EM_E2E_STORE");
  const r = spawnSync(
    env("EM_E2E_EMVERIFY"),
    ["--key", path.join(store, "keys", "root-key.pub.pem"), "--tsa-root", path.join(store, "keys", "dev-tsa-root.pem"), zip],
    { encoding: "utf8" },
  );
  return { status: r.status, out: `${r.stdout}${r.stderr}` };
}

test.describe("Runs (FR-WEB-03)", () => {
  test("lists every run, newest first, and filters by verdict and stream", async ({ page, request }) => {
    const runs = await allRuns(request);
    expect(runs.length).toBeGreaterThan(20);
    await page.goto("/runs");
    await pageReady(page, "Runs");
    const table = page.getByRole("region", { name: "Runs (table)" });
    const newest = runs[0];
    if (!newest) throw new Error("no run");
    await expect(table.getByRole("link", { name: newest.runId })).toBeVisible();

    const fails = await allRuns(request, "verdict=FAIL");
    expect(fails.length).toBe(4); // three chat runs during the drift, one mail run
    await page.getByLabel("Verdict", { exact: true }).selectOption("FAIL");
    await page.getByRole("button", { name: "Apply filters" }).click();
    await expect(page).toHaveURL(/verdict=FAIL/);
    await expect(table.getByRole("link", { name: /^run_[0-9a-f]{32}$/ })).toHaveCount(fails.length);
    await expect(table.locator("tbody span").filter({ hasText: /^(PASS|WARN|INCONCLUSIVE)$/ })).toHaveCount(0);
    await expect(table.locator("tbody span").filter({ hasText: /^FAIL$/ })).toHaveCount(fails.length);

    await page.getByLabel("Stream").selectOption("sim/mail/sim-mail-core/sim-list-all");
    await page.getByRole("button", { name: "Apply filters" }).click();
    await expect(table.getByRole("link", { name: /^run_[0-9a-f]{32}$/ })).toHaveCount(1);
    await page.getByRole("link", { name: "Clear filters" }).click();
    await expect(page).toHaveURL(/\/runs$/);
    await expectNoSeriousA11yViolations(page, "Runs");
  });

  test("run detail: verdicts, verification and the signed manifest", async ({ page, request }) => {
    const [fail] = await allRuns(request, "verdict=FAIL&stream=sim%2Fmail%2Fsim-mail-core%2Fsim-list-all");
    if (!fail) throw new Error("no failing mail run");
    await page.goto(`/runs/${fail.runId}`);
    await expect(page.getByRole("heading", { level: 1 })).toContainText(fail.runId);
    await expect(page.getByText("Ledger verdict:")).toBeVisible();
    await expect(page.getByText("Pack verifies", { exact: true })).toBeVisible();
    await expect(page.getByRole("heading", { name: "Verification", exact: true })).toBeVisible();
    await expect(page.getByRole("heading", { name: "Signed manifest" })).toBeVisible();
    await expect(page.getByRole("link", { name: "Download evidence pack (ZIP)" })).toBeVisible();
    await expectNoSeriousA11yViolations(page, "Run detail");
  });

  test("download the evidence pack (ZIP) from the run page: emverify passes; a changed copy fails", async ({
    page,
  }, testInfo) => {
    await page.goto("/runs?verdict=FAIL");
    await pageReady(page, "Runs");
    const first = page.getByRole("region", { name: "Runs (table)" }).getByRole("link", { name: /^run_[0-9a-f]{32}$/ }).first();
    const runId = (await first.textContent())?.trim() ?? "";
    await first.click();
    await expect(page.getByRole("heading", { level: 1 })).toContainText(runId);

    const [download] = await Promise.all([
      page.waitForEvent("download"),
      page.getByRole("link", { name: "Download evidence pack (ZIP)" }).click(),
    ]);
    expect(download.suggestedFilename()).toBe(`${runId}.zip`);
    const zip = testInfo.outputPath(`${runId}.zip`);
    await download.saveAs(zip);

    const ok = emverify(zip);
    expect(ok.out).toContain("RESULT: pack verified.");
    expect(ok.out).toContain("Recorded test verdict: FAIL");
    expect(ok.status, ok.out).toBe(0);

    // Not a vacuous check: one changed byte in a copy of the same ZIP is refused.
    const bad = testInfo.outputPath(`${runId}-changed.zip`);
    copyFileSync(zip, bad);
    const bytes = readFileSync(bad);
    const at = Math.floor(bytes.length / 2);
    bytes[at] = (bytes[at] ?? 0) ^ 0xff;
    writeFileSync(bad, bytes);
    const changed = emverify(bad);
    expect(changed.status, changed.out).not.toBe(0);
    expect(changed.out).not.toContain("RESULT: pack verified.");
  });

  test("download the run report (PDF)", async ({ page, request }, testInfo) => {
    const [run] = await allRuns(request, "verdict=PASS");
    if (!run) throw new Error("no passing run");
    await page.goto(`/runs/${run.runId}`);
    await expect(page.getByRole("heading", { level: 1 })).toContainText(run.runId);
    const [download] = await Promise.all([
      page.waitForEvent("download"),
      page.getByRole("link", { name: "Download report (PDF)" }).click(),
    ]);
    const pdf = testInfo.outputPath("report.pdf");
    await download.saveAs(pdf);
    expect(readFileSync(pdf).subarray(0, 5).toString("latin1")).toBe("%PDF-");
  });
});
