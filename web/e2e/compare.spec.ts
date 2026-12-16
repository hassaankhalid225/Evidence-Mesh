// FR-EVD-04: the configuration fingerprints of any two runs, compared component by component in
// the web app (runs list: tick two runs -> /runs/compare?a=&b=). Expectations are read from the API
// (run detail, manifest.configurationComponents), so the test follows the engine's components.
import { expect, test, type APIRequestContext } from "@playwright/test";
import { allRuns, api, CHAT, expectNoSeriousA11yViolations, MAIL, pageReady, tabTo } from "./helpers";

interface Component {
  name: string;
  sha256: string;
  described: boolean;
}
interface RunDetail {
  run: { runId: string; at: string; stream: string };
  manifest: { configurationFingerprint: string; configurationComponents: Component[] } | null;
}

async function components(request: APIRequestContext, runId: string): Promise<Map<string, Component>> {
  const d = await api<RunDetail>(request, `/api/v1/runs/${runId}`);
  if (!d.manifest) throw new Error(`run ${runId}: no manifest`);
  return new Map(d.manifest.configurationComponents.map((c) => [c.name, c]));
}

/** Names of the components whose hash differs or that one run lacks, sorted. */
function differing(a: Map<string, Component>, b: Map<string, Component>): string[] {
  const names = [...new Set([...a.keys(), ...b.keys()])].sort();
  return names.filter((n) => a.get(n)?.sha256 !== b.get(n)?.sha256);
}

test.describe("Compare runs (FR-EVD-04)", () => {
  test("tick a chat run and a mail run on the Runs page: configuration changed, values shown", async ({
    page,
    request,
  }) => {
    const [chat] = await allRuns(request, `stream=${encodeURIComponent(CHAT)}&verdict=PASS`);
    const [mail] = await allRuns(request, `stream=${encodeURIComponent(MAIL)}&verdict=PASS`);
    if (!chat || !mail) throw new Error("no passing chat or mail run");
    const ca = await components(request, chat.runId);
    const cb = await components(request, mail.runId);
    const diff = differing(ca, cb);
    expect(diff).toEqual(expect.arrayContaining(["fixture", "recipe"]));
    // Run A is the one recorded first in the ledger.
    const [a, b] = chat.seq < mail.seq ? [chat.runId, mail.runId] : [mail.runId, chat.runId];

    await page.goto("/runs");
    await pageReady(page, "Runs");
    await page.getByRole("checkbox", { name: `Compare ${chat.runId}` }).check();
    await expect(page.getByText("1 run ticked: tick one more to compare.")).toBeVisible();
    await page.getByRole("checkbox", { name: `Compare ${mail.runId}` }).check();
    await page.getByRole("link", { name: "Compare selected runs" }).click();
    await expect(page).toHaveURL(new RegExp(`/runs/compare\\?a=${a}&b=${b}$`));
    await pageReady(page, "Compare runs");
    // Focus moves to the page heading after client-side navigation.
    await expect(page.getByRole("heading", { level: 1, name: "Compare runs" })).toBeFocused();

    await expect(page.getByText("Configuration changed", { exact: true })).toBeVisible();
    const table = page.getByRole("region", { name: "Configuration fingerprint components (table)" });
    const names = [...new Set([...ca.keys(), ...cb.keys()])].sort();
    await expect(table.getByRole("rowheader")).toHaveText(names);
    for (const n of names) {
      const row = table.getByRole("row").filter({ has: page.getByRole("rowheader", { name: n, exact: true }) });
      await expect(row.getByRole("cell").first()).toHaveText(diff.includes(n) ? /changed|only in run/ : "same");
      const left = (a === chat.runId ? ca : cb).get(n)?.sha256 ?? "not recorded";
      const right = (a === chat.runId ? cb : ca).get(n)?.sha256 ?? "not recorded";
      await expect(row.getByRole("cell").nth(1)).toHaveText(left);
      await expect(row.getByRole("cell").nth(2)).toHaveText(right);
    }
    // The fixture's value, side by side: the two fixture set names.
    const fixture = page.getByRole("region", { name: "Values of component fixture (table)" });
    await expect(fixture).toContainText('"name": "sim-chat-core"');
    await expect(fixture).toContainText('"name": "sim-mail-core"');
    await expect(page.getByRole("heading", { name: "What changed" })).toBeVisible();
    await expectNoSeriousA11yViolations(page, "Compare runs, light");

    await page.getByLabel("Theme").selectOption("dark");
    await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
    await expectNoSeriousA11yViolations(page, "Compare runs, dark");

    // Swap A and B: the same components differ.
    await page.getByRole("link", { name: "Swap A and B" }).click();
    await expect(page).toHaveURL(new RegExp(`/runs/compare\\?a=${b}&b=${a}$`));
    await expect(page.getByText(`${diff.length} components of ${names.length} differ`, { exact: false })).toBeVisible();
  });

  test("two runs of one stream with the same configuration, entered from the keyboard", async ({ page, request }) => {
    const runs = await allRuns(request, `stream=${encodeURIComponent(CHAT)}&verdict=PASS`);
    const [newer, older] = runs;
    if (!newer || !older) throw new Error("fewer than two passing chat runs");
    expect(differing(await components(request, older.runId), await components(request, newer.runId))).toEqual([]);

    await page.goto("/runs/compare");
    await pageReady(page, "Compare runs");
    await expect(page.getByText(/^Choose two runs/)).toBeVisible();
    await tabTo(page, page.getByLabel("Run A"));
    await page.keyboard.type(older.runId);
    await tabTo(page, page.getByLabel("Run B"));
    await page.keyboard.type(newer.runId);
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(new RegExp(`/runs/compare\\?a=${older.runId}&b=${newer.runId}$`));
    await expect(page.getByText("Same configuration", { exact: true })).toBeVisible();
    await expect(page.getByRole("heading", { name: "What changed" })).toHaveCount(0);
    await expectNoSeriousA11yViolations(page, "Compare runs, same configuration");

    // From a run's page: compare it with another run (it is run A).
    await page.goto(`/runs/${older.runId}`);
    await tabTo(page, page.getByRole("link", { name: "Compare with another run" }));
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(new RegExp(`/runs/compare\\?a=${older.runId}$`));
    await expect(page.getByRole("heading", { level: 1, name: "Compare runs" })).toBeFocused();
    await expect(page.getByLabel("Run A")).toHaveValue(older.runId);
  });

  test("a malformed run ID is reported next to its field", async ({ page }) => {
    await page.goto("/runs/compare?a=run_x&b=run_y");
    await pageReady(page, "Compare runs");
    await expect(page.getByText("“run_x” is not a run ID.")).toBeVisible();
    await expect(page.getByLabel("Run B")).toHaveAttribute("aria-invalid", "true");
    await expectNoSeriousA11yViolations(page, "Compare runs, malformed IDs");
  });
});
