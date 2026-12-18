// The sign-in page (ADR-0025): lists how people sign in on this server (GET /api/v1/auth/methods,
// public) and links each method to the server's own login route, which does the whole exchange
// with the identity provider (backend-for-frontend: the app never sees a token or an assertion).
// It is shown outside the app shell and loads no other data. The page to return to (next) and,
// on a server with several organisations, the organisation (org) are passed on; the server
// checks both again.
import { useQuery } from "@tanstack/react-query";
import { getRouteApi } from "@tanstack/react-router";
import { ApiError, type AuthMethod } from "../api/client";
import { authMethodsQuery } from "../api/queries";
import { PageHeader, buttonClass, cardClass } from "../components/Page";
import { ProblemAlert } from "../components/Problem";
import { LoadingBlock } from "../components/QueryView";
import { LOGIN_PATHS, methodLoginUrl, type LoginPath } from "../lib/auth";

const route = getRouteApi("/sign-in");

const LABELS: Record<AuthMethod["method"], { button: string; hint: string }> = {
  saml: {
    button: "Sign in with SSO (SAML)",
    hint: "Your organisation's single sign-on (SAML 2.0). You are sent to its sign-in page and back.",
  },
  oidc: {
    button: "Sign in with OpenID Connect",
    hint: "Your organisation's identity provider (OpenID Connect). You are sent to its sign-in page and back.",
  },
};

/** SSO first: when both are configured, SAML is the organisation's chosen single sign-on. */
const ORDER: AuthMethod["method"][] = ["saml", "oidc"];

function isLoginPath(p: string): p is LoginPath {
  return (LOGIN_PATHS as readonly string[]).includes(p);
}

export function SignInPage() {
  const { next, org } = route.useSearch();
  const methods = useQuery(authMethodsQuery());
  // A server from before GET /api/v1/auth/methods (404) had OpenID Connect only.
  const legacy = methods.error instanceof ApiError && methods.error.status === 404;
  const list: AuthMethod[] | undefined = legacy
    ? [{ method: "oidc", loginPath: "/auth/login" }]
    : methods.data?.methods
        .filter((m) => isLoginPath(m.loginPath))
        .sort((a, b) => ORDER.indexOf(a.method) - ORDER.indexOf(b.method));
  return (
    <div className="mx-auto max-w-xl">
      <PageHeader title="Sign in" summary="This EvidenceMesh server asks you to sign in.">
        {org ? (
          <p>
            Organisation: <strong className="font-mono">{org}</strong>. The server checks that its roles file names you.
          </p>
        ) : null}
      </PageHeader>
      {methods.isError && !legacy ? (
        <ProblemAlert error={methods.error} />
      ) : list === undefined ? (
        <LoadingBlock label="Loading the sign-in methods" />
      ) : list.length === 0 ? (
        <div className={`${cardClass} p-4 text-sm`}>
          <p>
            This server has no sign-in for people: it is used with API tokens or auditor grant tokens. Ask its operator
            for access.
          </p>
        </div>
      ) : (
        <ul aria-label="Sign-in methods" className="space-y-3">
          {list.map((m) => (
            <li key={m.method} className={`${cardClass} p-4`}>
              <a className={buttonClass} href={methodLoginUrl(m.loginPath as LoginPath, next, org)}>
                {LABELS[m.method].button}
              </a>
              <p className="mt-2 text-sm text-muted">{LABELS[m.method].hint}</p>
            </li>
          ))}
        </ul>
      )}
      <p className="mt-6 text-sm text-muted">
        Signing in opens a session in this browser only. Which pages you can open depends on the role the server&apos;s
        operator gave you.
      </p>
    </div>
  );
}
