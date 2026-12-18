// F-ADM-02 / FR-ADM-01 (ADR-0025): SAML 2.0 single sign-on. scripts/e2e.sh starts an emserver
// with SAML sign-in and a roles file (alice@example.com is an Owner) on http://127.0.0.1, and its
// identity provider, emtestidp (a test IdP, never a release binary), on http://localhost: a
// different site, so the IdP's form POST to the assertion consumer service is cross-site, as with
// a real identity provider.
//
// API calls go through the page's own fetch: the session cookie is Secure (and __Host-), which
// Chromium accepts and sends on http://127.0.0.1 (a potentially trustworthy origin), while
// Playwright's request API does not send Secure cookies over http.
import { expect, test, type Page } from "@playwright/test";
import { env, expectNoSeriousA11yViolations, pageReady } from "./helpers";

async function browserGet(page: Page, path: string): Promise<{ status: number; body: unknown }> {
  return page.evaluate(async (p) => {
    const res = await fetch(p, { credentials: "same-origin" });
    const text = await res.text();
    let body: unknown = text;
    try {
      body = JSON.parse(text);
    } catch {
      // not JSON
    }
    return { status: res.status, body };
  }, path);
}

async function browserApi<T>(page: Page, path: string): Promise<T> {
  const r = await browserGet(page, path);
  expect(r.status, `${path}: ${JSON.stringify(r.body)}`).toBe(200);
  return r.body as T;
}

async function cookies(page: Page) {
  const host = new URL(env("EM_E2E_SAML_URL")).hostname;
  return (await page.context().cookies()).filter((c) => c.domain === host);
}

interface AuditEntry {
  action: string;
  outcome: string;
  reason?: string;
  subject?: string;
}

test.describe("SAML single sign-on (F-ADM-02)", () => {
  test("a person signs in with SSO from the sign-in page and lands on the page they asked for", async ({ browser }) => {
    const base = env("EM_E2E_SAML_URL");
    const idp = env("EM_E2E_SAML_IDP_URL");
    const context = await browser.newContext({ baseURL: base });
    const page = await context.newPage();
    try {
      // A data page answers 401: the app sends the window to its sign-in page, once.
      await page.goto("/drift");
      await expect(page).toHaveURL(/\/sign-in\?next=%2Fdrift/);
      await pageReady(page, "Sign in");
      await expect(page.getByRole("navigation")).toHaveCount(0);
      await expectNoSeriousA11yViolations(page, "sign-in page");
      await page.getByRole("link", { name: "Sign in with SSO (SAML)" }).click();

      // The identity provider checked the signed AuthnRequest and shows its sign-in page.
      await expect(page).toHaveURL(new RegExp(`^${idp}/sso\\?SAMLRequest=`));
      await page.getByRole("button", { name: "Sign in as alice@example.com" }).click();

      // The ACS checked the signed assertion, started a session and went back to /drift.
      await expect(page).toHaveURL(`${base}/drift`);
      await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
      await expect(page.getByText("alice@example.com", { exact: true })).toBeVisible();
      await expect(page.getByText("(Owner)")).toBeVisible();
      const me = await browserApi<{ method: string; subject: string; email: string; name: string; role: string }>(
        page,
        "/api/v1/me",
      );
      expect(me).toMatchObject({
        method: "session",
        subject: "saml:alice@example.com",
        email: "alice@example.com",
        name: "Alice Example",
        role: "Owner",
      });
      const jar = await cookies(page);
      const session = jar.find((c) => c.name === "__Host-em_session");
      expect(session).toMatchObject({ httpOnly: true, secure: true, sameSite: "Lax", path: "/" });
      // The single-use SAML binding cookie is gone after the sign-in.
      expect(jar.find((c) => c.name === "__Host-em_saml")).toBeUndefined();

      // Settings shows the SP details read only.
      await page.goto("/settings");
      const saml = page.getByRole("region", { name: "Single sign-on (SAML)" });
      await expect(saml.getByText(`${base}/auth/saml/metadata`).first()).toBeVisible();
      await expect(saml.getByText(`${base}/auth/saml/acs`)).toBeVisible();

      // Sign out: the session ends.
      const out = page.waitForResponse((r) => r.url() === `${base}/auth/logout`);
      await page.getByRole("button", { name: "Sign out" }).click();
      expect((await out).status()).toBe(204);
      await expect(page.getByRole("button", { name: "Sign out" })).toHaveCount(0);
      expect((await browserGet(page, "/api/v1/streams")).status).toBe(401);
    } finally {
      await context.close();
    }
  });

  test("an unsigned assertion gets no session, and the refusal is in the audit log with its reason", async ({
    browser,
  }) => {
    const base = env("EM_E2E_SAML_URL");
    const context = await browser.newContext({ baseURL: base });
    const page = await context.newPage();
    try {
      await page.goto("/sign-in?next=%2Fruns");
      await page.getByRole("link", { name: "Sign in with SSO (SAML)" }).click();
      const answer = page.waitForResponse((r) => r.url() === `${base}/auth/saml/acs`);
      await page.getByRole("button", { name: "Send an unsigned assertion" }).click();
      expect((await answer).status()).toBe(400);
      await expect(page.getByText("Sign-in failed")).toBeVisible();
      expect((await cookies(page)).find((c) => c.name === "__Host-em_session")).toBeUndefined();

      // Sign in properly (an Owner may read the audit log) and find the refusal: a reason
      // category only, never assertion content.
      await page.goto("/sign-in?next=%2Faudit");
      expect((await browserGet(page, "/api/v1/streams")).status).toBe(401);
      await page.getByRole("link", { name: "Sign in with SSO (SAML)" }).click();
      await page.getByRole("button", { name: "Sign in as alice@example.com" }).click();
      await expect(page).toHaveURL(`${base}/audit`);
      expect((await browserGet(page, "/api/v1/streams")).status).toBe(200);
      const log = await browserApi<{ entries: AuditEntry[] }>(page, "/api/v1/audit?action=auth.saml-sign-in");
      expect(log.entries.some((e) => e.outcome === "failed" && e.reason === "unsigned")).toBe(true);
      expect(log.entries.some((e) => e.outcome === "ok" && e.subject === "saml:alice@example.com")).toBe(true);
    } finally {
      await context.close();
    }
  });
});
