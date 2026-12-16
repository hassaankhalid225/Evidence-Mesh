// FR-WEB-04 (FR-EVD-05/07): the period pack preview lists every run of the period and streams;
// an attempt to exclude a FAIL run is refused (there is no control for it in the app, the app
// drops an `exclude` parameter, and the API answers 400).
import { expect, test, type Page } from "@playwright/test";
import { allRuns, expectNoSeriousA11yViolations, FILES, pageReady, runDays } from "./helpers";

/** The pack period: the scheduler's first slot day (2026-12-09) or the first run day if earlier, to the last run day. */
async function period(request: import("@playwright/test").APIRequestContext) {
  const d = await runDays(request);
  const from = d.first < "2026-12-09" ? d.first : "2026-12-09";
  return { from, to: d.last };
}

function dayAfter(day: string): string {
  const d = new Date(`${day}T00:00:00Z`);
  d.setUTCDate(d.getUTCDate() + 1);
  return d.toISOString().slice(0, 10);
}

async function previewFromForm(page: Page, from: string, to: string) {
  await page.goto("/packs");
  await pageReady(page, "Period Validation Evidence Pack");
  await page.getByLabel("First day (UTC)").fill(from);
  await page.getByLabel("Last day (UTC, included)").fill(to);
  await page.getByRole("button", { name: "Preview the pack" }).click();
  await expect(page).toHaveURL(new RegExp(`from=${from}&to=${to}`));
  await expect(page.getByRole("heading", { name: /^Runs \(\d+\)$/ })).toBeVisible();
}

test.describe("Packs (FR-WEB-04)", () => {
  test("preview: every run is included; failing runs are marked and cannot be excluded", async ({ page, request }) => {
    const { from, to } = await period(request);
    const runs = await allRuns(request);
    const fails = runs.filter((r) => r.verdict === "FAIL");
    await previewFromForm(page, from, to);

    await expect(page.getByRole("heading", { name: `Runs (${runs.length})` })).toBeVisible();
    await expect(page.getByText(/cannot be excluded/).first()).toBeVisible();
    const table = page.getByRole("region", { name: "Runs in the pack (table)" });
    await expect(table.getByRole("row")).toHaveCount(runs.length + 1);
    // No checkbox, switch or button in the run list: nothing to untick.
    await expect(table.getByRole("checkbox")).toHaveCount(0);
    await expect(table.getByRole("button")).toHaveCount(0);
    await expect(table.getByRole("switch")).toHaveCount(0);
    await expect(table.getByText("Included, cannot be excluded", { exact: true })).toHaveCount(fails.length);
    for (const f of fails) {
      const row = table.getByRole("row", { name: new RegExp(f.runId) });
      await expect(row.getByText("FAIL", { exact: true })).toBeVisible();
      await expect(row.getByText("Included, cannot be excluded", { exact: true })).toBeVisible();
    }
    await expect(page.getByRole("heading", { name: "Build (emctl bundle)" })).toBeVisible();
    await expect(page.getByText(/emctl bundle/).first()).toBeVisible();
    await expectNoSeriousA11yViolations(page, "Packs preview");
  });

  test("an attempt to exclude a FAIL run is refused", async ({ page, request }) => {
    const { from, to } = await period(request);
    const runs = await allRuns(request);
    const fail = runs.find((r) => r.verdict === "FAIL");
    if (!fail) throw new Error("no FAIL run in the store");

    // 1. Through the app's URL: the app knows no such parameter; the FAIL run stays in the preview.
    await page.goto(`/packs?from=${from}&to=${to}&exclude=${fail.runId}`);
    await expect(page.getByRole("heading", { name: `Runs (${runs.length})` })).toBeVisible();
    const row = page.getByRole("region", { name: "Runs in the pack (table)" }).getByRole("row", { name: new RegExp(fail.runId) });
    await expect(row.getByText("Included, cannot be excluded", { exact: true })).toBeVisible();

    // 2. Through the API, as a hand-made request from the same browser session: refused with 400.
    const q = `from=${from}T00:00:00Z&to=${dayAfter(to)}T00:00:00Z`;
    const ok = await page.request.get(`/api/v1/packs/preview?${q}`);
    expect(ok.status()).toBe(200);
    const res = await page.request.get(`/api/v1/packs/preview?${q}&exclude=${fail.runId}`);
    expect(res.status()).toBe(400);
    expect(res.headers()["content-type"]).toContain("application/problem+json");
    const problem = (await res.json()) as { detail: string };
    expect(problem.detail).toContain("There is no parameter that excludes a run");
    expect(problem.detail).toContain("FR-EVD-07");
  });

  test("narrowing by stream is the only way to change the content, and it is stated", async ({ page, request }) => {
    const { from, to } = await period(request);
    await page.goto("/packs");
    await pageReady(page, "Period Validation Evidence Pack");
    await page.getByLabel("First day (UTC)").fill(from);
    await page.getByLabel("Last day (UTC, included)").fill(to);
    await page.getByRole("checkbox", { name: FILES }).check();
    await page.getByRole("button", { name: "Preview the pack" }).click();
    const files = (await allRuns(request, `stream=${encodeURIComponent(FILES)}`)).length;
    await expect(page.getByRole("heading", { name: `Runs (${files})` })).toBeVisible();
    await expect(page.getByText(/Left out by this choice/)).toContainText("sim/chat/sim-chat-core/sim-list-all");
    await expect(page.getByText(/Left out by this choice/)).toContainText("sim/mail/sim-mail-core/sim-list-all");
    await expect(
      page.getByRole("region", { name: "Runs in the pack (table)" }).getByText("Included, cannot be excluded"),
    ).toHaveCount(0);
  });
});
