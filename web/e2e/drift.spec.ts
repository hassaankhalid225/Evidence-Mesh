// FR-WEB-02: the drift detail shows the items affected, before/after, request metadata, the
// configuration fingerprint, linked change entries and the Change Event export.
import { readFileSync } from "node:fs";
import { expect, test } from "@playwright/test";
import { CHAT, expectNoSeriousA11yViolations, pageReady } from "./helpers";

const CHAT_SIGNATURE = "MEAN-002|general|m-edited||edited";

test.describe("Drift (FR-WEB-02)", () => {
  test("from the Overview to a Change Event download in 3 clicks", async ({ page }, testInfo) => {
    await page.goto("/");
    await pageReady(page, "Overview");
    // Click 1: the open drift issue of the mail cell.
    await page.getByRole("link", { name: "1 open drift issue for sim / mail" }).click();
    await pageReady(page, "Drift");
    const issues = page.getByRole("region", { name: "Drift issues (table)" });
    const sig = issues.getByRole("link", { name: /^COMP-/ });
    await expect(sig).toHaveCount(1);
    // Click 2: the issue.
    await sig.click();
    await pageReady(page, "Drift issue");
    await expect(page.getByRole("heading", { name: "Export Change Event" })).toBeVisible();
    // Click 3: the download.
    const [download] = await Promise.all([
      page.waitForEvent("download"),
      page.getByRole("link", { name: "Download Change Event (JSON)" }).click(),
    ]);
    const file = testInfo.outputPath("change-event.json");
    await download.saveAs(file);
    const ce = JSON.parse(readFileSync(file, "utf8")) as { schema: string; id: string; status: unknown };
    expect(ce.schema).toBe("https://evidencemesh.io/schemas/change-event/v1");
    expect(ce.id).toMatch(/^ce_[0-9a-f]{32}$/);
    expect(JSON.stringify(ce.status)).toContain("suspected");
  });

  test("from the Overview to the raw provider JSON in 3 clicks (FR-WEB-02)", async ({ page }) => {
    await page.goto("/");
    await pageReady(page, "Overview");
    // Click 1: the open drift issue of the mail cell.
    await page.getByRole("link", { name: "1 open drift issue for sim / mail" }).click();
    await pageReady(page, "Drift");
    // Click 2: the issue.
    await page.getByRole("region", { name: "Drift issues (table)" }).getByRole("link", { name: /^COMP-/ }).click();
    await pageReady(page, "Drift issue");
    // Click 3: the raw JSON of the first affected item.
    await page.getByRole("button", { name: "Show raw provider JSON" }).first().click();
    const req = page.getByRole("region", { name: /^Raw requests of item .* \(table\)$/ }).first();
    await expect(req).toBeVisible();
    // The request metadata row: method and allow-list path template, status, time.
    await expect(req.getByText(/GET \/api\/containers\/\{containerId\}\/items/).first()).toBeVisible();
    // The baseline run's raw item: the provider's bytes, as text.
    const raw = page.getByRole("region", { name: /^Raw JSON (before|after) of item / }).first();
    const diff = page.getByRole("region", { name: /^Raw JSON before and after of item / }).first();
    await expect(raw.or(diff)).toBeVisible();
    await expect(raw.or(diff)).toContainText('"id"');
    await expectNoSeriousA11yViolations(page, "drift issue with raw JSON");
  });

  test("a confirmed and resolved issue: what changed, before / after, configuration, linked change, history", async ({
    page,
  }, testInfo) => {
    await page.goto(`/drift?status=all&stream=${encodeURIComponent(CHAT)}`);
    await pageReady(page, "Drift");
    const issues = page.getByRole("region", { name: "Drift issues (table)" });
    await expect(issues.getByRole("link", { name: /^MEAN-002\|/ })).toHaveCount(3);
    await issues.getByRole("link", { name: CHAT_SIGNATURE, exact: true }).click();
    await pageReady(page, "Drift issue");

    for (const h of ["What changed", "Before / after", "Our configuration", "Linked provider changes", "State history"]) {
      await expect(page.getByRole("heading", { name: h, exact: true })).toBeVisible();
    }
    await expect(page.getByRole("region", { name: "Runs compared (table)" })).toBeVisible();
    await expect(page.getByRole("region", { name: "Affected items (table)" })).toBeVisible();
    // The before / after diff marks changed lines with text, not colour alone.
    await expect(page.getByText(/^(removed|added):/).first()).toBeAttached();
    await expect(page.getByText("Before: recorded request").first()).toBeVisible();
    await expect(page.getByRole("region", { name: "Configuration fingerprint (table)" })).toBeVisible();

    const linked = page.getByRole("list", { name: "Linked provider changes" });
    await expect(linked.getByRole("listitem")).toHaveCount(1);
    await expect(linked).toContainText("Simulated chat: the edited flag is no longer returned");
    await expect(linked).toContainText("E2E fixture");

    const history = page.getByRole("region", { name: "State history (table)" });
    await expect(history.getByRole("row")).toHaveCount(4); // header + suspected, confirmed, resolved
    for (const s of ["suspected", "confirmed", "resolved"]) {
      await expect(history.getByText(s, { exact: true }).first()).toBeVisible();
    }

    const [download] = await Promise.all([
      page.waitForEvent("download"),
      page.getByRole("link", { name: "Download Change Event (HTML)" }).click(),
    ]);
    const file = testInfo.outputPath("change-event.html");
    await download.saveAs(file);
    const html = readFileSync(file, "utf8");
    expect(html).toMatch(/^<!DOCTYPE html>/i);
    expect(html).toContain(CHAT_SIGNATURE);
    await expectNoSeriousA11yViolations(page, "Drift issue");
  });

  test("the Drift page lists issues and status transitions", async ({ page }) => {
    await page.goto("/drift?status=all");
    await pageReady(page, "Drift");
    await expect(page.getByRole("region", { name: "Drift issues (table)" }).getByRole("link", { name: /\|/ })).toHaveCount(4);
    await expect(page.getByRole("region", { name: "Drift events (table)" })).toBeVisible();
    await expectNoSeriousA11yViolations(page, "Drift");
  });

  test("rows per page: each list asks the server for its own page size", async ({ page }) => {
    const asked = (path: string, limit: string) =>
      page.waitForRequest((r) => {
        const u = new URL(r.url());
        return u.pathname === path && u.searchParams.get("limit") === limit && !u.searchParams.has("cursor");
      });
    // The Settings default (50) for both lists.
    const issues50 = asked("/api/v1/drift/issues", "50");
    const events50 = asked("/api/v1/drift/events", "50");
    await page.goto("/drift?status=all");
    await pageReady(page, "Drift");
    await Promise.all([issues50, events50]);
    // The events list's own selector: kept in the URL, the list reloaded from its first page.
    const events100 = asked("/api/v1/drift/events", "100");
    await page.getByLabel("Events per page").selectOption("100");
    await events100;
    await expect(page).toHaveURL(/elimit=100/);
    await expect(page.getByLabel("Issues per page")).toHaveValue("50");
    await expect(page.getByRole("region", { name: "Drift events (table)" })).toBeVisible();
    await expect(page.getByRole("region", { name: "Drift issues (table)" }).getByRole("link", { name: /\|/ })).toHaveCount(4);
  });
});
