// FR-WEB-07 (part): light/dark themes, keyboard operation of the main navigation, visible focus.
import { expect, test } from "@playwright/test";
import { expectNoSeriousA11yViolations, pageReady } from "./helpers";

const NAV = [
  ["Overview", "/", "Overview"],
  ["Runs", "/runs", "Runs"],
  ["Compare runs", "/runs/compare", "Compare runs"],
  ["Drift", "/drift", "Drift"],
  ["Gaps", "/gaps", "Gaps"],
  ["Weekly report", "/weekly", "Weekly Drift Report"],
  ["Period packs", "/packs", "Period Validation Evidence Pack"],
  ["Signing keys", "/keys", "Signing keys"],
  ["Provider changes", "/changes", "Provider changes"],
  ["Alert deliveries", "/alerts", "Alert deliveries"],
  ["Getting started", "/help", "Getting started"],
  ["Settings", "/settings", "Settings"],
] as const;

test.describe("Theme", () => {
  test("dark theme: chosen in the header, kept across a reload, no serious axe violations", async ({ page }) => {
    await page.goto("/");
    await pageReady(page, "Overview");
    const html = page.locator("html");
    await expect(html).toHaveAttribute("data-theme", "light"); // system preference: light (config)
    const bgLight = await page.evaluate(() => getComputedStyle(document.body).backgroundColor);

    await page.getByLabel("Theme").selectOption("dark");
    await expect(html).toHaveAttribute("data-theme", "dark");
    const bgDark = await page.evaluate(() => getComputedStyle(document.body).backgroundColor);
    expect(bgDark).not.toBe(bgLight);
    await expectNoSeriousA11yViolations(page, "Overview, dark");

    await page.reload();
    await pageReady(page, "Overview");
    await expect(html).toHaveAttribute("data-theme", "dark");
    await expect(page.getByLabel("Theme")).toHaveValue("dark");

    await page.getByLabel("Theme").selectOption("system");
    await expect(html).toHaveAttribute("data-theme", "light");
  });

  test("the system theme follows the browser's colour scheme", async ({ page }) => {
    await page.emulateMedia({ colorScheme: "dark" });
    await page.goto("/");
    await pageReady(page, "Overview");
    await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
    await expect(page.getByLabel("Theme")).toHaveValue("system");
  });
});

test.describe("Keyboard", () => {
  test("skip link, then every main navigation link in order, reachable with Tab and opened with Enter", async ({
    page,
  }) => {
    await page.goto("/");
    await pageReady(page, "Overview");

    await page.keyboard.press("Tab");
    const skip = page.getByRole("link", { name: "Skip to main content" });
    await expect(skip).toBeFocused();
    await expect(skip).toBeVisible(); // visible when focused
    await page.keyboard.press("Enter");
    await expect(page.locator("main")).toBeFocused();

    const nav = page.getByRole("navigation", { name: "Main" });
    for (const [label, path, title] of NAV) {
      await page.goto("/");
      await pageReady(page, "Overview");
      await page.keyboard.press("Tab"); // skip link
      await page.keyboard.press("Tab"); // EvidenceMesh home link
      const link = nav.getByRole("link", { name: label, exact: true });
      for (const [other] of NAV) {
        await page.keyboard.press("Tab");
        if (other === label) break;
      }
      await expect(link).toBeFocused();
      // Visible focus: a focus outline of at least 2 px.
      const outline = await link.evaluate((el) => parseFloat(getComputedStyle(el).outlineWidth));
      expect(outline).toBeGreaterThanOrEqual(2);
      await page.keyboard.press("Enter");
      await expect(page).toHaveURL(new RegExp(`${path === "/" ? "/" : path}(\\?.*)?$`));
      const h1 = page.getByRole("heading", { level: 1, name: title });
      await expect(h1).toBeVisible();
      if (path !== "/") {
        // After client-side navigation focus moves to the page heading.
        await expect(h1).toBeFocused();
      }
      await expect(link).toHaveAttribute("aria-current", "page");
    }
  });

  test("the theme selector is operable from the keyboard", async ({ page }) => {
    await page.goto("/");
    await pageReady(page, "Overview");
    const theme = page.getByLabel("Theme");
    await theme.focus();
    await expect(theme).toBeFocused();
    await page.keyboard.press("ArrowDown"); // system -> light
    await page.keyboard.press("ArrowDown"); // light -> dark
    await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
  });
});
