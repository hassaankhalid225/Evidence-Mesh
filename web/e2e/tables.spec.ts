// FR-WEB-07: dense tables stay responsive with 10,000 rows (windowing in DataTable), keep the
// screen-reader row semantics and keyboard traversal, and export every row as CSV. The gap list
// is answered by a canned 10,000-gap page (page.route) so the size does not depend on the store.
import { readFileSync } from "node:fs";
import { expect, test } from "@playwright/test";
import { api, expectNoSeriousA11yViolations, pageReady } from "./helpers";

interface Gap {
  seq: number;
  stream: string;
  recordedAt: string;
  from: string;
  to: string;
  slots: number;
  reason: string;
  detail: string;
}

const N = 10_000;

test.describe("Large tables (FR-WEB-07)", () => {
  test("10,000 gaps: windowed, aria-rowcount / aria-rowindex, keyboard, CSV of all rows", async ({ page, request }, testInfo) => {
    const real = await api<{ ledger: unknown; gaps: Gap[] }>(request, "/api/v1/gaps?limit=1");
    const g = real.gaps[0];
    if (!g) throw new Error("the e2e store has no gap");
    const gaps: Gap[] = Array.from({ length: N }, (_, i) => ({ ...g, seq: i + 1, detail: `row ${i + 1}` }));
    await page.route("**/api/v1/gaps?*", (route) =>
      route.fulfill({ json: { ledger: real.ledger, gaps, nextCursor: null } }),
    );

    // The spacer rows get their height through the CSSOM (no style attribute): no CSP report may fire.
    const problems: string[] = [];
    page.on("console", (m) => {
      if (m.type() === "error") problems.push(m.text());
    });
    await page.addInitScript(() => {
      document.addEventListener("securitypolicyviolation", (e) => console.error(`CSP: ${e.violatedDirective}`));
    });
    const t0 = Date.now();
    await page.goto("/gaps");
    await pageReady(page, "Gaps");
    const region = page.getByRole("region", { name: "Gaps (table)" });
    const table = region.getByRole("table");
    await expect(table).toHaveAttribute("aria-rowcount", String(N + 1));
    const loadMs = Date.now() - t0;
    const drawn = table.locator("tbody tr[aria-rowindex]");
    const count = await drawn.count();
    expect(count).toBeGreaterThan(10);
    expect(count).toBeLessThan(200); // far fewer than 10,000 rows in the DOM
    await expect(drawn.first()).toHaveAttribute("aria-rowindex", "2");

    // Scrolling to the end draws the last rows, and does so promptly.
    const t1 = Date.now();
    await region.evaluate((el) => {
      el.scrollTop = el.scrollHeight;
    });
    await expect(table.getByRole("cell", { name: `row ${N}`, exact: true })).toBeVisible();
    const scrollMs = Date.now() - t1;
    await expect(drawn.last()).toHaveAttribute("aria-rowindex", String(N + 1));
    testInfo.annotations.push({ type: "timing", description: `first paint ${loadMs} ms, scroll to end ${scrollMs} ms` });
    expect(scrollMs).toBeLessThan(2000);
    // The spacers really stand for the rows not drawn: the scroll height is about N rows.
    const heights = await region.evaluate((el) => ({ scroll: el.scrollHeight, row: el.querySelector("tbody tr[aria-rowindex]")?.getBoundingClientRect().height ?? 0 }));
    expect(heights.scroll).toBeGreaterThan(heights.row * N * 0.9);

    // Keyboard: the scroll region takes focus; arrow keys / End scroll it; the header stays visible.
    await region.focus();
    await page.keyboard.press("Home");
    await expect(table.getByRole("cell", { name: "row 1", exact: true })).toBeVisible();
    await expect(region.getByRole("columnheader", { name: /Ledger entry/ })).toBeVisible();
    await page.keyboard.press("End");
    await expect(table.getByRole("cell", { name: `row ${N}`, exact: true })).toBeVisible();
    await expect(region.getByRole("columnheader", { name: /Ledger entry/ })).toBeVisible();

    // CSV: every row, not only the drawn ones.
    const [download] = await Promise.all([page.waitForEvent("download"), page.getByRole("button", { name: "Export CSV" }).click()]);
    const file = testInfo.outputPath("gaps.csv");
    await download.saveAs(file);
    const lines = readFileSync(file, "utf8").replace(/^\uFEFF/, "").trimEnd().split("\r\n");
    expect(lines).toHaveLength(N + 1);
    expect(lines[N]).toContain(`row ${N}`);

    // Search filters all rows; the count and aria-rowcount follow.
    await page.getByRole("searchbox").fill("row 9999");
    await expect(table).toHaveAttribute("aria-rowcount", "2");
    await expectNoSeriousA11yViolations(page, "gaps with 10,000 rows");
    expect(problems).toEqual([]);
  });
});
