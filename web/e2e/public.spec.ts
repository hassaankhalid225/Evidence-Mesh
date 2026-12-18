// F-WEB-08, F-EVD-10: the public methodology, known-limitations and publisher key history pages
// (ADR-0016). scripts/e2e.sh writes
// them with `emctl public` into EM_E2E_PUBLIC_DIR; they are static files, opened here from disk
// (no server: they must work wherever they are hosted).
import { expect, test, type Page } from "@playwright/test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { env, expectNoSeriousA11yViolations } from "./helpers";

const PAGES = [
  ["methodology.html", "EvidenceMesh test methodology (v1)", "Test methodology"],
  ["limitations.html", "Known-limitations registry (F-ENG-04)", "Known limitations"],
  ["keys.html", "Publisher key history", "Publisher key history"],
] as const;

function pageURL(file: string): string {
  return pathToFileURL(join(env("EM_E2E_PUBLIC_DIR"), file)).href;
}

/** Opens a public page and collects console errors (a CSP violation is one). */
async function open(page: Page, file: string): Promise<string[]> {
  const errors: string[] = [];
  page.on("console", (m) => {
    if (m.type() === "error") errors.push(m.text());
  });
  page.on("pageerror", (e) => errors.push(e.message));
  await page.goto(pageURL(file));
  return errors;
}

for (const [file, title, navLabel] of PAGES) {
  test.describe(`Public page ${file}`, () => {
    test("one h1, the scope note, navigation, no console or CSP errors, axe in light and dark", async ({ page }) => {
      const errors = await open(page, file);
      await expect(page.getByRole("heading", { level: 1 })).toHaveCount(1);
      await expect(page.getByRole("heading", { level: 1, name: title })).toBeVisible();
      await expect(page.getByText("Validation evidence, not a verdict.")).toBeVisible();
      const nav = page.getByRole("navigation", { name: "Public pages" });
      await expect(nav.getByRole("link", { name: navLabel })).toHaveAttribute("aria-current", "page");
      // The style sheet applied under the page's own CSP (it would not if its hash were wrong).
      const header = page.locator("header.site");
      const bg = await header.evaluate((el) => getComputedStyle(el).backgroundColor);
      expect(bg).toBe("rgb(247, 248, 250)"); // --em-surface, light (#f7f8fa)
      await expect(page.locator("script")).toHaveCount(0);
      await expectNoSeriousA11yViolations(page, `${file}, light`);

      await page.emulateMedia({ colorScheme: "dark" });
      const bgDark = await header.evaluate((el) => getComputedStyle(el).backgroundColor);
      expect(bgDark).toBe("rgb(20, 28, 43)"); // --em-surface, dark (#141c2b)
      await expectNoSeriousA11yViolations(page, `${file}, dark`);
      expect(errors, "console errors").toEqual([]);
    });

    test("keyboard: the skip link is first, visible when focused, and moves focus to main", async ({ page }) => {
      await open(page, file);
      await page.keyboard.press("Tab");
      const skip = page.getByRole("link", { name: "Skip to main content" });
      await expect(skip).toBeFocused();
      await expect(skip).toBeVisible();
      const outline = await skip.evaluate((el) => parseFloat(getComputedStyle(el).outlineWidth));
      expect(outline).toBeGreaterThanOrEqual(2);
      await page.keyboard.press("Enter");
      await expect(page.locator("main")).toBeFocused();
    });
  });
}

test("the pages link to each other", async ({ page }) => {
  await open(page, "methodology.html");
  await page.getByRole("navigation", { name: "Public pages" }).getByRole("link", { name: "Known limitations" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Known-limitations registry (F-ENG-04)" })).toBeVisible();
  await page.getByRole("navigation", { name: "Public pages" }).getByRole("link", { name: "Test methodology" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "EvidenceMesh test methodology (v1)" })).toBeVisible();
});

test("methodology: the contents list jumps to each section", async ({ page }) => {
  await open(page, "methodology.html");
  const toc = page.getByRole("navigation", { name: "Contents" });
  const links = toc.getByRole("link");
  expect(await links.count()).toBeGreaterThanOrEqual(8);
  await toc.getByRole("link", { name: "5. What a PASS does not show" }).click();
  await expect(page).toHaveURL(/#5-what-a-pass-does-not-show$/);
  await expect(page.getByRole("heading", { level: 2, name: "5. What a PASS does not show" })).toBeInViewport();
});

test("limitations: every limitation and every provider cap shows its source link and access date", async ({ page }) => {
  await open(page, "limitations.html");
  const rows = page.locator('tr[id^="limitation-"]');
  expect(await rows.count()).toBeGreaterThanOrEqual(1);
  for (const row of await rows.all()) {
    await expect(row.locator('td.source a[href^="https://"]')).toHaveCount(1);
    await expect(row.locator("td.source")).toContainText(/\(accessed \d{4}-\d{2}-\d{2}\)/);
  }
  const caps = page.locator("article.cap");
  expect(await caps.count()).toBeGreaterThanOrEqual(1);
  for (const cap of await caps.all()) {
    const source = cap.locator("dd.source");
    if ((await source.locator("a").count()) > 0) {
      await expect(source.locator('a[href^="https://"]')).toHaveCount(1);
      await expect(source).toContainText(/\(accessed \d{4}-\d{2}-\d{2}\)/);
    } else {
      await expect(source).toContainText("a file of the EvidenceMesh repository");
    }
  }
  await expect(page.getByText(/^Registry lr-\d+\.\d+\.\d+, content hash sha256:[0-9a-f]{64}\.$/)).toBeVisible();
});

test("key history: the store's keys and events, and the published file is the store's history byte for byte", async ({ page }) => {
  await open(page, "keys.html");
  const keys = page.getByRole("region", { name: "Publisher keys table" });
  await expect(keys.locator("tbody tr")).toHaveCount(1);
  await expect(keys).toContainText("root key");
  await expect(keys).toContainText("active");
  const events = page.getByRole("region", { name: "Key events table" });
  await expect(events.locator("tbody tr")).toHaveCount(1);
  await expect(events).toContainText("root key created by emctl");
  const link = page.getByRole("link", { name: "history.jsonl" }).first();
  await expect(link).toHaveAttribute("href", "history.jsonl");
  const published = readFileSync(join(env("EM_E2E_PUBLIC_DIR"), "history.jsonl"));
  expect(published.equals(readFileSync(join(env("EM_E2E_STORE"), "keys", "history.jsonl")))).toBe(true);
  await page.getByRole("navigation", { name: "Public pages" }).getByRole("link", { name: "Test methodology" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "EvidenceMesh test methodology (v1)" })).toBeVisible();
});
