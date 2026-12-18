// Gaps, Weekly Drift Report, provider changes and alert deliveries, against the seeded store.
import { readFileSync } from "node:fs";
import { expect, test } from "@playwright/test";
import { CHAT, expectNoSeriousA11yViolations, FILES, isoWeek, MAIL, pageReady, streams } from "./helpers";

test.describe("Gaps", () => {
  test("the missed day is one gap slot per stream, with the reason in words", async ({ page }) => {
    await page.goto("/gaps");
    await pageReady(page, "Gaps");
    const table = page.getByRole("region", { name: "Gaps (table)" });
    await expect(table.getByRole("row")).toHaveCount(4); // header + one per stream
    for (const s of [CHAT, FILES, MAIL]) {
      await expect(table.getByText(s, { exact: true })).toBeVisible();
    }
    await expect(table.getByText("missed", { exact: true })).toHaveCount(3);
    await expect(table.getByText("the scheduler was not running", { exact: true })).toHaveCount(3);
    await expect(table.getByText(/2026-12-11/).first()).toBeVisible();
    await expectNoSeriousA11yViolations(page, "Gaps");
    // Rows per page: the selector asks the server for that many gaps, from the first page.
    const asked = page.waitForRequest((r) => {
      const u = new URL(r.url());
      return u.pathname === "/api/v1/gaps" && u.searchParams.get("limit") === "25" && !u.searchParams.has("cursor");
    });
    await page.getByLabel("Per page").selectOption("25");
    await asked;
    await expect(page).toHaveURL(/limit=25/);
    await expect(table.getByRole("row")).toHaveCount(4);
  });
});

test.describe("Weekly Drift Report", () => {
  test("the week of the runs: per-stream status as text and icon, the rules verbatim, PDF download", async ({
    page,
    request,
  }, testInfo) => {
    const s = await streams(request);
    const latest = s.flatMap((x) => (x.lastRun ? [x.lastRun.at] : [])).sort().pop();
    if (!latest) throw new Error("no runs");
    const week = isoWeek(latest);
    await page.goto(`/weekly?week=${week}`);
    await pageReady(page, "Weekly Drift Report");
    await expect(page.getByText(week).first()).toBeVisible();
    const table = page.getByRole("region", { name: "Weekly streams (table)" });
    const row = (stream: string) => table.getByRole("row", { name: new RegExp(stream.replaceAll("/", "\\/")) });
    // chat: an issue became confirmed during the week; files: every run passed; mail: suspected at the end.
    const expected: [string, string][] = [
      [CHAT, "drift detected"],
      [FILES, "pass"],
      [MAIL, "under confirmation"],
    ];
    for (const [stream, status] of expected) {
      const badge = row(stream).locator("span").filter({ hasText: new RegExp(`^${status}$`) });
      await expect(badge).toBeVisible();
      await expect(badge.locator("svg[aria-hidden='true']")).toHaveCount(1);
    }
    await expect(page.getByRole("heading", { name: "How statuses are assigned" })).toBeVisible();
    await expect(page.getByText(/^not-tested: /)).toBeVisible();

    const [download] = await Promise.all([page.waitForEvent("download"), page.getByRole("link", { name: /^Download PDF/ }).click()]);
    const pdf = testInfo.outputPath("weekly.pdf");
    await download.saveAs(pdf);
    expect(readFileSync(pdf).subarray(0, 5).toString("latin1")).toBe("%PDF-");
    await expectNoSeriousA11yViolations(page, "Weekly");
  });
});

test.describe("Provider changes", () => {
  test("the change log from the watcher, drift candidates flagged, candidate filter", async ({ page }) => {
    await page.goto("/changes");
    await pageReady(page, "Provider changes");
    const entries = page.getByRole("article");
    await expect(entries).toHaveCount(2);
    const candidate = entries.filter({ hasText: "Simulated chat: the edited flag is no longer returned" });
    await expect(candidate.getByText("Drift candidate", { exact: true })).toBeVisible();
    const other = entries.filter({ hasText: "Simulated files: new optional field" });
    await expect(other.getByText("Not a candidate", { exact: true })).toBeVisible();
    // External links open in a new tab and say so.
    await expect(candidate.getByRole("link", { name: /opens in a new tab/ })).toHaveAttribute("target", "_blank");

    await page.getByLabel("Drift candidates only").check();
    await page.getByRole("button", { name: "Apply filters" }).click();
    await expect(page).toHaveURL(/candidates=true/);
    await expect(entries).toHaveCount(1);
    await expect(entries.first()).toContainText("no longer returned");
    await expectNoSeriousA11yViolations(page, "Provider changes");
  });
});

test.describe("Alert deliveries", () => {
  test("a server without sign-in grants read only: the page explains the alerts:admin 403", async ({ page }) => {
    await page.goto("/alerts");
    await pageReady(page, "Alert deliveries");
    const note = page.getByRole("status").filter({ hasText: "This page needs the alerts:admin permission." });
    await expect(note).toBeVisible();
    await expect(note).toContainText("emctl alerts history");
    // The server's own detail is shown too.
    await expect(note).toContainText('needs the permission "alerts:admin"');
    await expect(page).toHaveURL(/\/alerts$/); // no redirect
    await expectNoSeriousA11yViolations(page, "Alert deliveries (403)");
  });

  test("the delivery detail page explains the 403 the same way", async ({ page }) => {
    await page.goto("/alerts/dlv_0000000000000000");
    await expect(page.getByText("This page needs the alerts:admin permission.")).toBeVisible();
  });
});

test.describe("Content-Security-Policy", () => {
  test("every page runs under the server's CSP without a violation or an uncaught error", async ({ page }) => {
    const problems: string[] = [];
    page.on("console", (m) => {
      if (/Content.Security.Policy/i.test(m.text())) problems.push(m.text());
    });
    page.on("pageerror", (e) => problems.push(e.message));
    const res = await page.goto("/");
    const csp = res?.headers()["content-security-policy"] ?? "";
    expect(csp).toContain("script-src 'self'");
    expect(csp).toContain("style-src 'self'");
    expect(csp).not.toContain("unsafe-inline");
    for (const [path, title] of [
      ["/", "Overview"],
      ["/runs", "Runs"],
      ["/drift", "Drift"],
      ["/gaps", "Gaps"],
      ["/weekly", "Weekly Drift Report"],
      ["/packs", "Period Validation Evidence Pack"],
      ["/changes", "Provider changes"],
      ["/alerts", "Alert deliveries"],
      ["/keys", "Signing keys"],
    ] as const) {
      await page.goto(path);
      await pageReady(page, title);
    }
    expect(problems).toEqual([]);
  });
});
