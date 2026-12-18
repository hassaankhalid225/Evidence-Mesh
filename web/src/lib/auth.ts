// Authentication is handled entirely by emserver (backend-for-frontend: OIDC or SAML sign-in on
// the server, an opaque HttpOnly session cookie). The app never sees a token or an assertion. It
// only:
//  - sends the browser to its sign-in page (/sign-in) when an API call answers 401, once; that page
//    lists the server's sign-in methods (GET /api/v1/auth/methods) and links to the server's
//    /auth/login (OpenID Connect) or /auth/saml/login (SAML 2.0, ADR-0025);
//  - shows who is signed in (GET /api/v1/me) and signs out (POST /auth/logout);
//  - on a server with several organisations, switches organisation by signing in again.

/** Indirection so tests can observe navigation (jsdom does not implement location.assign). */
export const nav = {
  assign: (url: string) => window.location.assign(url),
};

const LAST_REDIRECT_KEY = "em-login-redirect-at";
/** A second 401 within this time after a login redirect is shown, not redirected again. */
const LOOP_GUARD_MS = 30_000;
let redirecting = false;

/** The app's sign-in page (outside the app shell: it needs no data). */
export const SIGN_IN_PATH = "/sign-in";

export function loginUrl(): string {
  return `${SIGN_IN_PATH}?next=${encodeURIComponent(window.location.pathname + window.location.search)}`;
}

/** The server routes that start a sign-in (GET /api/v1/auth/methods answers one per method). */
export const LOGIN_PATHS = ["/auth/login", "/auth/saml/login"] as const;
export type LoginPath = (typeof LOGIN_PATHS)[number];

/**
 * Where a sign-in method's button goes: the server's login route with the page to return to (a
 * local path; the server checks it again) and, on a server with several organisations, the
 * organisation to sign in to.
 */
export function methodLoginUrl(loginPath: LoginPath, next: string | undefined, org: string | undefined): string {
  const q = new URLSearchParams();
  if (org) q.set("org", org);
  q.set("next", next && next.startsWith("/") && !next.startsWith("//") ? next : "/");
  return `${loginPath}?${q.toString()}`;
}

/**
 * Sends the whole window to the sign-in page. Called once per page load at most (never on that page), and not
 * again within LOOP_GUARD_MS of the previous redirect (so a server that keeps answering 401 after
 * login shows the problem instead of looping). Returns whether it navigated.
 */
export function redirectToLogin(now = Date.now()): boolean {
  if (redirecting || window.location.pathname === SIGN_IN_PATH) return false;
  let last = 0;
  try {
    last = Number(window.sessionStorage.getItem(LAST_REDIRECT_KEY) ?? "0");
    window.sessionStorage.setItem(LAST_REDIRECT_KEY, String(now));
  } catch {
    // storage unavailable: the per-page-load guard still applies
  }
  if (last > 0 && now - last < LOOP_GUARD_MS) return false;
  redirecting = true;
  nav.assign(loginUrl());
  return true;
}

/** For tests only. */
export function resetAuthRedirectState(): void {
  redirecting = false;
  try {
    window.sessionStorage.removeItem(LAST_REDIRECT_KEY);
  } catch {
    // ignore
  }
}

/**
 * Where to send the window to switch organisation (ADR-0018): a new sign-in bound to that
 * organisation. The server checks that the organisation's roles file names the person; the next
 * page is the overview, because a path of the current organisation (a run, an issue) does not
 * exist in another. The full page load also drops every cached answer of the current one.
 */
export function switchOrganisationUrl(orgId: string): string {
  return `${SIGN_IN_PATH}?org=${encodeURIComponent(orgId)}&next=${encodeURIComponent("/")}`;
}

/** POST /auth/logout (same origin; the browser sends Origin), then go to "/". */
export async function signOut(): Promise<void> {
  const res = await fetch("/auth/logout", { method: "POST", credentials: "same-origin", redirect: "manual" });
  if (!(res.ok || res.type === "opaqueredirect" || (res.status >= 300 && res.status < 400))) {
    throw new Error(`Sign-out failed (HTTP ${res.status}).`);
  }
  nav.assign("/");
}
