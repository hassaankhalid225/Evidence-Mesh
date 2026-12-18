// F-EVD-10: the signing-keys page shows the publisher key history as the server checks it, and
// the raw signed file downloads byte for byte for offline checking.
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "@playwright/test";
import { api, env, expectNoSeriousA11yViolations, pageReady } from "./helpers";

interface KeyHistory {
  state: string;
  sha256: string;
  events: number;
  keys: { keyId: string }[];
}

test.describe("Signing keys (F-EVD-10)", () => {
  test("shows the server's check, the keys and events, and downloads the signed history", async ({ page, request }, testInfo) => {
    const h = await api<KeyHistory>(request, "/api/v1/keys/history");
    // The e2e store's publisher was created by emctl: one root key, one add event, a dev TSA root.
    expect(h.state).toBe("verified");
    expect(h.events).toBe(1);
    await page.goto("/keys");
    await pageReady(page, "Signing keys");
    await expect(page.getByText("Verified by the server")).toBeVisible();
    const keys = page.getByRole("region", { name: "Publisher keys (table)" });
    await expect(keys.getByRole("row")).toHaveCount(1 + h.keys.length);
    await expect(keys.getByText("root key (first in the history)")).toBeVisible();
    await expect(keys.getByText("active", { exact: true })).toBeVisible();
    const events = page.getByRole("region", { name: "Key events (table)" });
    await expect(events.getByRole("row")).toHaveCount(1 + h.events);
    await expect(events.getByText("root key created by emctl")).toBeVisible();

    const [download] = await Promise.all([
      page.waitForEvent("download"),
      page.getByRole("link", { name: "Download the signed key history (history.jsonl)" }).click(),
    ]);
    expect(download.suggestedFilename()).toBe("history.jsonl");
    const file = testInfo.outputPath("history.jsonl");
    await download.saveAs(file);
    const got = readFileSync(file);
    expect(got.equals(readFileSync(join(env("EM_E2E_STORE"), "keys", "history.jsonl")))).toBe(true);
    expect(createHash("sha256").update(got).digest("hex")).toBe(h.sha256);
    await expectNoSeriousA11yViolations(page, "signing keys");
  });
});
