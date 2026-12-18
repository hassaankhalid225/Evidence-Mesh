// FR-WEB-07 (part): the journeys the app has today, keyboard only (Tab, Enter, typing; no mouse).
// UJ-1 overview -> UJ-2 drift detail and Change Event download; the main path Overview -> Runs ->
// run detail -> drift issue -> raw provider JSON; UJ-3 run filter and pack download; UJ-4 pack
// preview. UJ-5 (alert subscriptions) and UJ-6 (admin) are not built yet.
import { expect, test } from "@playwright/test";
import { allRuns, MAIL, pageReady, runDays, tabTo } from "./helpers";

test.describe("Keyboard-only journeys (FR-WEB-07)", () => {
  test.use({ locale: "en-US" }); // fixes the field order of <input type="date"> typed in UJ-4
  test("UJ-1 to UJ-2: Overview -> open drift issue -> issue detail -> Change Event download", async ({ page }) => {
    await page.goto("/");
    await pageReady(page, "Overview");
    await tabTo(page, page.getByRole("link", { name: "1 open drift issue for sim / mail" }));
    await page.keyboard.press("Enter");
    await pageReady(page, "Drift");
    await expect(page.getByRole("heading", { level: 1, name: "Drift" })).toBeFocused();
    await tabTo(page, page.getByRole("region", { name: "Drift issues (table)" }).getByRole("link", { name: /^COMP-/ }));
    await page.keyboard.press("Enter");
    await pageReady(page, "Drift issue");
    await tabTo(page, page.getByRole("link", { name: "Download Change Event (JSON)" }));
    const [download] = await Promise.all([page.waitForEvent("download"), page.keyboard.press("Enter")]);
    expect(download.suggestedFilename()).toMatch(/\.json$/);
  });

  test("main path: Overview -> Runs -> run detail -> drift issue -> raw provider JSON", async ({ page, request }) => {
    // The mail FAIL run that opened the mail drift issue (scripts/e2e.sh); run IDs are not fixed.
    const [mailFail] = await allRuns(request, `verdict=FAIL&stream=${encodeURIComponent(MAIL)}`);
    if (!mailFail) throw new Error("the e2e store has no failing mail run");
    await page.goto("/");
    await pageReady(page, "Overview");
    // Runs, from the main navigation.
    await tabTo(page, page.getByRole("navigation", { name: "Main" }).getByRole("link", { name: "Runs", exact: true }));
    await page.keyboard.press("Enter");
    await pageReady(page, "Runs");
    await expect(page.getByRole("heading", { level: 1, name: "Runs" })).toBeFocused();
    const run = page.getByRole("region", { name: "Runs (table)" }).getByRole("link", { name: mailFail.runId, exact: true });
    await expect(run).toBeVisible();
    await tabTo(page, run);
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(new RegExp(`/runs/${mailFail.runId}$`));
    // The drift this run recorded, linked to its issue.
    const issue = page.getByRole("region", { name: "Drift recorded by this run (table)" }).getByRole("link", { name: /^COMP-/ });
    await expect(issue).toHaveCount(1);
    await tabTo(page, issue, 300);
    await page.keyboard.press("Enter");
    await pageReady(page, "Drift issue");
    const show = page.getByRole("button", { name: "Show raw provider JSON" }).first();
    await tabTo(page, show, 300);
    await page.keyboard.press("Enter");
    await expect(page.getByRole("button", { name: "Hide raw provider JSON" }).first()).toBeFocused();
    const raw = page.getByRole("region", { name: /^Raw JSON (before|after|before and after) of item / }).first();
    await expect(raw).toContainText('"id"');
    // The raw JSON region is itself reachable by keyboard (it scrolls when wide).
    await tabTo(page, raw, 60);
  });

  test("UJ-3: filter runs by verdict, open a run, download its evidence pack", async ({ page }) => {
    await page.goto("/runs");
    await pageReady(page, "Runs");
    const verdict = page.getByLabel("Verdict", { exact: true });
    await tabTo(page, verdict);
    await page.keyboard.type("FAIL"); // type-ahead selects the option
    await expect(verdict).toHaveValue("FAIL");
    await tabTo(page, page.getByRole("button", { name: "Apply filters" }));
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(/verdict=FAIL/);
    const first = page.getByRole("region", { name: "Runs (table)" }).getByRole("link", { name: /^run_[0-9a-f]{32}$/ }).first();
    await expect(first).toBeVisible();
    await tabTo(page, first);
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(/\/runs\/run_[0-9a-f]{32}$/);
    await tabTo(page, page.getByRole("link", { name: "Download evidence pack (ZIP)" }));
    const [download] = await Promise.all([page.waitForEvent("download"), page.keyboard.press("Enter")]);
    expect(download.suggestedFilename()).toMatch(/^run_[0-9a-f]{32}\.zip$/);
  });

  test("UJ-4: choose the period and preview the pack", async ({ page, request }) => {
    const { first, last } = await runDays(request);
    await page.goto("/packs");
    await pageReady(page, "Period Validation Evidence Pack");
    // Date fields take the digits of the day in the locale's order: en-US (this describe block), mm dd yyyy.
    const typeDay = async (iso: string) => {
      const [y, m, d] = iso.split("-");
      await page.keyboard.type(`${m}${d}${y}`);
    };
    await tabTo(page, page.getByLabel("First day (UTC)"));
    await typeDay(first);
    await expect(page.getByLabel("First day (UTC)")).toHaveValue(first);
    await tabTo(page, page.getByLabel("Last day (UTC, included)"));
    await typeDay(last);
    await expect(page.getByLabel("Last day (UTC, included)")).toHaveValue(last);
    await tabTo(page, page.getByRole("button", { name: "Preview the pack" }));
    await page.keyboard.press("Enter");
    await expect(page.getByRole("heading", { name: /^Runs \(\d+\)$/ })).toBeVisible();
    await expect(page.getByText("Included, cannot be excluded", { exact: true }).first()).toBeVisible();
  });
});
