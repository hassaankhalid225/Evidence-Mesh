// F-ADM-06 / FR-ADM-04 (ADR-0018): one emserver, two organisations. scripts/e2e.sh starts it with
// --orgs: "alpha" serves the main E2E store, "beta" a second store with one files run; each has
// its own API token file. The organisation is taken from the token; nothing in a request selects
// it.
import {
  expect,
  request as playwrightRequest,
  test,
  type BrowserContext,
} from "@playwright/test";
import {
  allRuns,
  api,
  env,
  expectNoSeriousA11yViolations,
  FILES,
  pageReady,
  streams,
} from "./helpers";

interface Me {
  method: string;
  tokenName?: string;
  organisation?: { id: string; name: string };
}

test.describe("Two organisations on one server (F-ADM-06)", () => {
  test("each organisation's token reads its own store only, in the app and over the API", async ({
    browser,
  }) => {
    const base = env("EM_E2E_ORGS_URL");
    const open = (token: string): Promise<BrowserContext> =>
      browser.newContext({
        baseURL: base,
        extraHTTPHeaders: { Authorization: `Bearer ${token}` },
      });
    const alpha = await open(env("EM_E2E_ALPHA_TOKEN"));
    const beta = await open(env("EM_E2E_BETA_TOKEN"));
    // The single-store server over alpha's store (no authentication, loopback): the reference.
    const single = await playwrightRequest.newContext({
      baseURL: env("EM_E2E_BASE_URL"),
    });
    try {
      const meA = await api<Me>(alpha.request, "/api/v1/me");
      const meB = await api<Me>(beta.request, "/api/v1/me");
      expect(meA.organisation).toEqual({
        id: "alpha",
        name: "Alpha Lab (E2E)",
      });
      expect(meB.organisation).toEqual({ id: "beta", name: "Beta Lab (E2E)" });

      // Alpha reads exactly what a server over its store alone serves; beta reads its own store.
      expect(await (await alpha.request.get("/api/v1/streams")).text()).toBe(
        await (await single.get("/api/v1/streams")).text(),
      );
      expect((await streams(beta.request)).map((s) => s.stream)).toEqual([
        FILES,
      ]);
      const runsA = await allRuns(alpha.request);
      const runsB = await allRuns(beta.request);
      const [firstA] = runsA;
      const [firstB] = runsB;
      if (!firstA || !firstB)
        throw new Error("each organisation's store must hold a run");
      expect(runsA.length).toBeGreaterThan(runsB.length);
      const idsA = new Set(runsA.map((r) => r.runId));
      for (const r of runsB) expect(idsA.has(r.runId), r.runId).toBe(false);

      // The same URL names a run of the other organisation: not found for alpha, served to beta.
      const runB = firstB.runId;
      for (const p of [
        `/api/v1/runs/${runB}`,
        `/api/v1/runs/${runB}/pack`,
        `/api/v1/runs/${runB}/report`,
      ]) {
        expect((await alpha.request.get(p)).status(), p).toBe(404);
        expect((await beta.request.get(p)).status(), p).toBe(200);
      }
      // A client cannot pick the organisation: an org parameter is refused, a header is ignored.
      expect((await alpha.request.get("/api/v1/runs?org=beta")).status()).toBe(
        400,
      );
      const viaHeader = await alpha.request.get("/api/v1/streams", {
        headers: { "X-EvidenceMesh-Org": "beta" },
      });
      expect(await viaHeader.text()).toBe(
        await (await single.get("/api/v1/streams")).text(),
      );

      // In the app: the header names the organisation, the pages show its data only.
      const page = await beta.newPage();
      await page.goto("/");
      await pageReady(page, "Overview");
      await expect(
        page.getByRole("banner").getByText("Beta Lab (E2E)"),
      ).toBeVisible();
      const matrix = page
        .getByRole("region", { name: "Provider by evidence type (table)" })
        .getByRole("table");
      await expect(matrix.getByRole("columnheader")).toHaveText([
        "Provider",
        "files",
      ]);
      await expectNoSeriousA11yViolations(page, "beta overview");
      await page.goto(`/runs/${firstA.runId}`);
      await expect(page.getByText("Not found.")).toBeVisible();
      await page.goto(`/runs/${runB}`);
      await pageReady(page, new RegExp(runB));
      await expect(
        page.getByRole("heading", { name: "Verification", exact: true }),
      ).toBeVisible();
    } finally {
      await alpha.close();
      await beta.close();
      await single.dispose();
    }
    // Without a token there is no organisation: nothing but the public routes.
    const anonymous = await playwrightRequest.newContext({ baseURL: base });
    try {
      expect((await anonymous.get("/api/v1/streams")).status()).toBe(401);
      expect((await anonymous.get("/api/v1/streams?org=alpha")).status()).toBe(
        401,
      );
      expect((await anonymous.get("/api/v1/health")).status()).toBe(200);
    } finally {
      await anonymous.dispose();
    }
  });
});
