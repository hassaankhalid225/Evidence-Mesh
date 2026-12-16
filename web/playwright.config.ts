// Browser end-to-end tests against a real emserver with the web app embedded. Run them with
// scripts/e2e.sh (or `make e2e` at the repository root), which builds everything, writes the
// simulated store, starts the server and sets EM_E2E_BASE_URL. See README.md, "E2E tests".
import { defineConfig, devices } from "@playwright/test";

const baseURL = process.env["EM_E2E_BASE_URL"];
if (!baseURL) {
  throw new Error("EM_E2E_BASE_URL is not set: run the E2E tests with scripts/e2e.sh (make e2e)");
}

export default defineConfig({
  testDir: "./e2e",
  outputDir: "./test-results",
  fullyParallel: true,
  forbidOnly: Boolean(process.env["CI"]),
  retries: 0,
  reporter: [["list"]],
  timeout: 30_000,
  expect: { timeout: 10_000 },
  use: {
    baseURL,
    trace: "off",
    screenshot: "off",
    video: "off",
    acceptDownloads: true,
    timezoneId: "UTC",
    locale: "en-GB",
    colorScheme: "light",
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"], viewport: { width: 1440, height: 900 } } }],
});
