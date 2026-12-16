// User control in a real browser: filter, search, sort and ticked runs kept in the URL across a
// reload; CSV export of the rows on screen; preferences (Settings) kept across a reload; saved views.
import { readFileSync } from "node:fs";
import { expect, test } from "@playwright/test";
import { allRuns, expectNoSeriousA11yViolations, MAIL, pageReady } from "./helpers";

test.describe("User control", () => {
  test("Runs: filters, search, sort and ticked runs survive a reload", async ({ page, request }) => {
    const fails = await allRuns(request, "verdict=FAIL");
    const [a, b] = fails;
    if (!a || !b) throw new Error("need two failing runs");
    await page.goto("/runs?verdict=FAIL");
    await pageReady(page, "Runs");
    const table = page.getByRole("region", { name: "Runs (table)" });
    await page.getByRole("checkbox", { name: `Compare ${a.runId}` }).check();
    await page.getByRole("checkbox", { name: `Compare ${b.runId}` }).check();
    // The runs search is a server filter: the API is asked for q=chat (every run, not this page).
    const searched = page.waitForRequest((r) => {
      const u = new URL(r.url());
      return u.pathname === "/api/v1/runs" && u.searchParams.get("q") === "chat";
    });
    await page.getByRole("searchbox", { name: "Search runs" }).fill("chat");
    await expect(page).toHaveURL(/q=chat/);
    await searched;
    await expect(page.getByText(/runs? on this page match “chat” \(the server searched every run\)/)).toBeVisible();
    await table.getByRole("button", { name: /^ledger entry$/i }).click();
    await expect(page).toHaveURL(/sort=seq/);
    await expect(page.getByText("2 runs ticked.")).toBeVisible();

    await page.reload();
    await pageReady(page, "Runs");
    await expect(page.getByLabel("Verdict", { exact: true })).toHaveValue("FAIL");
    await expect(page.getByRole("searchbox", { name: "Search runs" })).toHaveValue("chat");
    await expect(table.getByRole("columnheader", { name: /ledger entry/i })).toHaveAttribute("aria-sort", "ascending");
    await expect(page.getByText("2 runs ticked.")).toBeVisible();
    await expect(page.getByRole("link", { name: "Compare selected runs" })).toBeVisible();
    // Only chat runs are listed, in ledger order.
    const seqs = await table.locator("tbody tr td:last-child").allTextContents();
    expect(seqs.map(Number)).toEqual([...seqs.map(Number)].sort((x, y) => x - y));
    await expect(table.locator("tbody code").filter({ hasText: MAIL })).toHaveCount(0);
    await expectNoSeriousA11yViolations(page, "Runs with search and sort");
  });

  test("Export CSV downloads exactly the rows on screen", async ({ page, request }) => {
    const fails = await allRuns(request, "verdict=FAIL");
    await page.goto("/runs?verdict=FAIL");
    await pageReady(page, "Runs");
    const download = page.waitForEvent("download");
    await page.getByRole("button", { name: "Export CSV" }).click();
    const file = await download;
    expect(file.suggestedFilename()).toMatch(/^runs-\d{8}-\d{6}\.csv$/);
    const text = readFileSync(await file.path(), "utf8").replace(/^\uFEFF/, "");
    const lines = text.trimEnd().split("\r\n");
    expect(lines[0]).toBe('Run,"Time (manifest, RFC 3161)",Stream,Verdict,Drift signatures,Drift events,Ledger entry');
    expect(
      lines
        .slice(1)
        .map((l) => l.split(",")[0])
        .sort(),
    ).toEqual(fails.map((r) => r.runId).sort());
    await expect(page.getByRole("status", { name: "Notifications" })).toContainText(/Exported \d+ runs/);
  });

  test("Settings: theme, density and time display are kept across a reload", async ({ page }) => {
    await page.goto("/settings");
    await pageReady(page, "Settings");
    await expectNoSeriousA11yViolations(page, "Settings");
    await page.getByRole("radio", { name: "Dark" }).check();
    await page.getByRole("radio", { name: "Compact" }).check();
    await page.getByRole("radio", { name: /this browser's time zone/i }).check();
    await page.reload();
    await pageReady(page, "Settings");
    const html = page.locator("html");
    await expect(html).toHaveAttribute("data-theme", "dark");
    await expect(html).toHaveAttribute("data-density", "compact");
    await expect(page.getByRole("radio", { name: /this browser's time zone/i })).toBeChecked();
    await expectNoSeriousA11yViolations(page, "Settings (dark)");
    await page.goto("/runs");
    await pageReady(page, "Runs");
    // A local time always shows its offset.
    await expect(page.locator("tbody time").first()).toHaveText(/ UTC[+-]\d{2}:\d{2}$/);
    await page.goto("/settings");
    await page.getByRole("button", { name: "Reset to defaults" }).click();
    await expect(html).toHaveAttribute("data-density", "comfortable");
    await expect(page.getByRole("radio", { name: "UTC (default)" })).toBeChecked();
  });

  test("saved views: save the filters of a page, reopen them from Settings", async ({ page }) => {
    await page.goto(`/drift?status=all&stream=${encodeURIComponent(MAIL)}`);
    await pageReady(page, "Drift");
    await page.getByRole("button", { name: "Views" }).click();
    await page.getByLabel("Save the current view as").fill("Mail drift");
    await page.getByRole("button", { name: "Save", exact: true }).click();
    await page.goto("/settings");
    await pageReady(page, "Settings");
    await page.getByRole("region", { name: "Saved views" }).getByRole("link", { name: "Mail drift" }).click();
    await pageReady(page, "Drift");
    await expect(page).toHaveURL(/status=all/);
    await expect(page.getByLabel("Issue status")).toHaveValue("all");
  });
});
