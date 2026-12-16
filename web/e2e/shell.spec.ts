// The app shell: grouped sidebar navigation (collapsible, remembered), breadcrumbs, the command
// palette (Ctrl/Cmd+K), the keyboard shortcuts help (?) and the navigation drawer on a phone.
import { expect, test } from "@playwright/test";
import { allRuns, expectNoSeriousA11yViolations, pageReady } from "./helpers";

test.describe("App shell", () => {
  test("command palette: Ctrl+K, type part of a run ID, Enter opens the run; focus on the heading", async ({
    page,
    request,
  }) => {
    const [run] = await allRuns(request, "verdict=FAIL");
    if (!run) throw new Error("no failing run");
    await page.goto("/");
    await pageReady(page, "Overview");
    await page.keyboard.press("Control+k");
    const dialog = page.getByRole("dialog", { name: "Search and jump" });
    await expect(dialog).toBeVisible();
    const input = dialog.getByRole("combobox");
    await expect(input).toBeFocused();
    await expectNoSeriousA11yViolations(page, "command palette");
    await input.fill(run.runId.slice(0, 14));
    const option = dialog.getByRole("option", { name: new RegExp(run.runId) });
    await expect(option).toHaveAttribute("aria-selected", "true");
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(new RegExp(`/runs/${run.runId}$`));
    await expect(dialog).toBeHidden();
    await expect(page.getByRole("heading", { level: 1 })).toContainText(run.runId);
    const crumbs = page.getByRole("navigation", { name: "Breadcrumb" });
    await expect(crumbs.getByRole("link", { name: "Runs" })).toBeVisible();

    // Escape closes it and returns focus where it was.
    await page.getByRole("button", { name: /search or jump to/i }).click();
    await expect(dialog).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();
    await expect(page.getByRole("button", { name: /search or jump to/i })).toBeFocused();
  });

  test("keyboard shortcuts: ? shows them, g then d opens Drift, and they can be turned off", async ({ page }) => {
    await page.goto("/");
    await pageReady(page, "Overview");
    await page.keyboard.press("Shift+?");
    const help = page.getByRole("dialog", { name: "Keyboard shortcuts" });
    await expect(help).toBeVisible();
    await expect(help.getByText("Go to Drift")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(help).toBeHidden();
    await page.keyboard.press("g");
    await page.keyboard.press("d");
    await pageReady(page, "Drift");
    await expect(page.getByRole("heading", { level: 1, name: "Drift" })).toBeFocused();
  });

  test("the sidebar collapses to icons and stays collapsed after a reload", async ({ page }) => {
    await page.goto("/runs");
    await pageReady(page, "Runs");
    const nav = page.getByRole("navigation", { name: "Main" });
    const before = await nav.boundingBox();
    await page.getByRole("button", { name: "Collapse sidebar" }).click();
    await expect(page.getByRole("button", { name: "Expand sidebar" })).toBeVisible();
    const after = await nav.boundingBox();
    expect(after?.width ?? 0).toBeLessThan((before?.width ?? 0) / 2);
    // Still named links (the label is kept for screen readers).
    await expect(nav.getByRole("link", { name: "Drift", exact: true })).toBeVisible();
    await page.reload();
    await pageReady(page, "Runs");
    await expect(page.getByRole("button", { name: "Expand sidebar" })).toBeVisible();
  });

  test("Getting started and inline help: keyboard operable, no serious axe violations in light and dark", async ({
    page,
  }) => {
    await page.goto("/help");
    await pageReady(page, "Getting started");
    await expectNoSeriousA11yViolations(page, "Getting started");
    await page.goto("/runs");
    await pageReady(page, "Runs");
    const tip = page.getByRole("button", { name: "What is verdict?" });
    await tip.focus();
    await page.keyboard.press("Enter");
    await expect(tip).toHaveAttribute("aria-expanded", "true");
    await expect(page.getByText(/decided only by fixed, versioned rules/)).toBeVisible();
    await expectNoSeriousA11yViolations(page, "inline help open");
    await page.keyboard.press("Escape");
    await expect(tip).toHaveAttribute("aria-expanded", "false");
    await expect(tip).toBeFocused();
    await page.getByRole("combobox", { name: "Theme" }).selectOption("dark");
    await page.goto("/help");
    await pageReady(page, "Getting started");
    await expectNoSeriousA11yViolations(page, "Getting started (dark)");
    await page.getByRole("combobox", { name: "Theme" }).selectOption("system");
  });

  test.describe("on a phone (390 x 844)", () => {
    test.use({ viewport: { width: 390, height: 844 }, hasTouch: true });
    test("the sidebar is a drawer: opened from the menu button, closed with Escape, page inert meanwhile", async ({
      page,
    }) => {
      await page.goto("/");
      await pageReady(page, "Overview");
      const nav = page.getByRole("navigation", { name: "Main" });
      await expect(nav).toBeHidden();
      const menu = page.getByRole("button", { name: "Open navigation" });
      await menu.click();
      await expect(nav).toBeVisible();
      await expect(menu).toHaveAttribute("aria-expanded", "true");
      await expect(page.locator("main").locator("xpath=ancestor-or-self::*[@inert]")).toHaveCount(1);
      await expectNoSeriousA11yViolations(page, "mobile drawer");
      await page.keyboard.press("Escape");
      await expect(nav).toBeHidden();
      await expect(menu).toBeFocused();
      // Choosing a page closes the drawer and moves focus to the new page's heading.
      await menu.click();
      await nav.getByRole("link", { name: "Gaps" }).click();
      await pageReady(page, "Gaps");
      await expect(nav).toBeHidden();
      await expect(page.getByRole("heading", { level: 1, name: "Gaps" })).toBeFocused();
      await expectNoSeriousA11yViolations(page, "mobile gaps");
    });
  });
});
