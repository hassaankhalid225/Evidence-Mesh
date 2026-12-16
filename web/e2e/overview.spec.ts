// FR-WEB-01: the Overview shows the provider × evidence-type matrix with status text and icon,
// last run, last PASS, open drift issues and gaps; status is never conveyed by colour alone.
import { expect, test, type Locator } from "@playwright/test";
import { expectNoSeriousA11yViolations, pageReady, STATUS_WORDS } from "./helpers";

const statusRe = new RegExp(`^(${STATUS_WORDS.join("|")})$`);

function matrix(page: import("@playwright/test").Page): Locator {
  return page.getByRole("region", { name: "Provider by evidence type (table)" }).getByRole("table");
}

/** The status badge of a matrix cell: the first span whose whole text is a status word. */
function badge(cell: Locator): Locator {
  return cell.locator("span").filter({ hasText: statusRe }).first();
}

test.describe("Overview (FR-WEB-01)", () => {
  test.beforeEach(async ({ page }) => {
    await page.goto("/");
    await pageReady(page, "Overview");
  });

  test("matrix: one row per provider, one column per evidence type, every cell with status text and icon", async ({
    page,
  }) => {
    const table = matrix(page);
    await expect(table.getByRole("columnheader")).toHaveText(["Provider", "chat", "files", "mail"]);
    await expect(table.getByRole("rowheader")).toHaveText(["sim"]);
    const cells = table.getByRole("row", { name: /^sim/ }).getByRole("cell");
    await expect(cells).toHaveCount(3);
    for (let i = 0; i < 3; i++) {
      const cell = cells.nth(i);
      const b = badge(cell);
      await expect(b).toBeVisible();
      await expect(b).toHaveText(statusRe);
      // The icon is part of the badge and hidden from assistive technology: the text carries the meaning.
      await expect(b.locator("svg[aria-hidden='true']")).toHaveCount(1);
      await expect(cell.getByText("Last run:")).toBeVisible();
      await expect(cell.getByText("Last PASS:")).toBeVisible();
    }
  });

  test("matrix: the seeded results (chat and files PASS, mail FAIL with an open drift issue, a gap slot each)", async ({
    page,
  }) => {
    const cells = matrix(page).getByRole("row", { name: /^sim/ }).getByRole("cell");
    await expect(badge(cells.nth(0))).toHaveText("PASS");
    await expect(badge(cells.nth(1))).toHaveText("PASS");
    await expect(badge(cells.nth(2))).toHaveText("FAIL");
    await expect(cells.nth(0).getByText("no open drift issues")).toBeVisible();
    await expect(cells.nth(2).getByRole("link", { name: "1 open drift issue for sim / mail" })).toBeVisible();
    for (const [i, t] of ["chat", "files", "mail"].entries()) {
      await expect(cells.nth(i).getByRole("link", { name: `1 gap slot for sim / ${t}` })).toBeVisible();
      await expect(cells.nth(i).getByRole("link", { name: `Run details for sim / ${t}` })).toBeVisible();
    }
    // mail's latest run failed, so its last PASS is an earlier run than its last run.
    const mail = cells.nth(2);
    const lastRun = await mail.getByRole("link", { name: "Run details for sim / mail" }).getAttribute("href");
    const lastPass = await mail.getByRole("link", { name: "PASS run for sim / mail" }).getAttribute("href");
    expect(lastRun).toMatch(/^\/runs\/run_[0-9a-f]{32}$/);
    expect(lastPass).toMatch(/^\/runs\/run_[0-9a-f]{32}$/);
    expect(lastPass).not.toBe(lastRun);
  });

  test("status is never conveyed by colour alone: text plus an icon whose shape differs per status", async ({
    page,
  }) => {
    const cells = matrix(page).getByRole("row", { name: /^sim/ }).getByRole("cell");
    const passIcon = await badge(cells.nth(0)).locator("svg").innerHTML();
    const failIcon = await badge(cells.nth(2)).locator("svg").innerHTML();
    expect(passIcon).not.toBe(failIcon);
    // With every colour removed (forced colours, as in Windows High Contrast), the words remain.
    await page.emulateMedia({ forcedColors: "active" });
    await expect(badge(cells.nth(0))).toHaveText("PASS");
    await expect(badge(cells.nth(2))).toHaveText("FAIL");
    // The per-stream table carries a verdict badge with text and an icon for each stream's last run.
    const lastRunBadges = page
      .getByRole("region", { name: "Test streams (table)" })
      .locator("tbody span")
      .filter({ hasText: statusRe });
    await expect(lastRunBadges).toHaveText(["PASS", "PASS", "FAIL"]);
    await expect(lastRunBadges.locator("svg[aria-hidden='true']")).toHaveCount(3);
  });

  test("the matrix links lead to the run, drift and gap pages", async ({ page }) => {
    const mail = matrix(page).getByRole("row", { name: /^sim/ }).getByRole("cell").nth(2);
    await mail.getByRole("link", { name: "1 gap slot for sim / mail" }).click();
    await expect(page).toHaveURL(/\/gaps\?stream=sim%2Fmail%2F/);
    await pageReady(page, "Gaps");
    await page.goBack();
    await pageReady(page, "Overview");
    await matrix(page).getByRole("link", { name: "Run details for sim / mail" }).click();
    await expect(page).toHaveURL(/\/runs\/run_[0-9a-f]{32}$/);
    await expect(page.getByRole("heading", { level: 1 })).toContainText("run_");
  });

  test("axe: no serious or critical violations (light theme)", async ({ page }) => {
    await expectNoSeriousA11yViolations(page, "Overview, light");
  });
});
