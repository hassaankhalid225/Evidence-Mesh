# ADR-0010 — API authentication: OIDC sign-in with server-side sessions, and hashed API tokens

- **Status:** Accepted (delegated, see ADR-0000). Implemented: `internal/oidc`,
  `internal/apitoken`, `internal/api/auth.go`, `emserver` flags, `emctl tokens`.
- **Date:** 2026-12-15
- **Requirements:** PRD F-ADM-01 (OIDC SSO), F-ADM-03 (MFA for non-SSO accounts), FR-ADM-01,
  FR-WEB-06 (API keys in admin); THREAT_MODEL §3.8 and §3.8b.

## Context
`emserver` (the read-only HTTP API, and soon the host of the web app, ADR-0005) had no
authentication. It listened on loopback by default and only warned on any other address. The web
app needs sign-in for people, and automation (scripts, CI, monitoring) needs a credential that is
not a person's session. The API serves the customer's stream names, drift history and run
verification results, so nothing but health and the contract itself should be public.

Constraints: three Go dependencies today (`go.mod`), and supply-chain risk is in the threat model
(§3.9), so no OIDC or JWT library. Results must stay deterministic; authentication must never
change what an authenticated caller sees.

## Options
| Option | Pros | Cons |
|---|---|---|
| Keep "loopback or authenticating proxy" | Nothing to build | Every self-hosted customer must build an auth proxy; a mistaken `--addr` exposes everything |
| SPA does OIDC itself (tokens in the browser) | No server state | Tokens reachable by any script that runs in the page (XSS, a compromised dependency) |
| **Backend-for-frontend: the server runs the code flow and keeps a session; the browser holds an opaque cookie** | Tokens never reach the browser; one place to validate | Server-side state (sessions); the server must implement OIDC correctly |
| OIDC/JWT library (e.g. go-oidc, go-jose) | Less code to get right | New dependencies and their transitive tree; we use a small, fixed subset |
| API tokens as signed JWTs | Stateless | Revocation needs a list anyway; signing key to protect; more to get wrong |
| **API tokens as random secrets, server stores SHA-256** | Simple, revocable by deleting a line, a leaked file reveals no token | File must be distributed to the server |

## Decision
1. **Two methods, both optional, either or both:**
   - **OIDC sign-in for people**, backend-for-frontend pattern (RFC 10017 §6.1): `emserver` runs
     the authorization code flow with PKCE S256 (RFC 7636 §4.1–4.2), `state` and `nonce`
     (OpenID Connect Core 1.0 §3.1.2.1), validates the ID token, and keeps a **server-side
     session**. The browser gets only the opaque `__Host-em_session` cookie, never a token. The
     access token is discarded; no refresh token is requested.
   - **API tokens for automation:** `Authorization: Bearer emt_<43 base64url chars>` (32 random
     bytes from crypto/rand). The server holds only the SHA-256 of the token string.
2. **Standard library only.** `internal/oidc` is written by hand:
   - discovery from `<issuer>/.well-known/openid-configuration` (Discovery 1.0 §4, a trailing `/`
     removed first, §4.1); the document's `issuer` must equal the configured issuer exactly
     (§4.3);
   - every endpoint https, except loopback hosts (tests);
   - the discovery document must not exclude `client_secret_basic` (the default when the list is
     omitted, Discovery 1.0 §3), RS256/ES256, or S256 when it lists them;
   - JWKS fetched once and cached; an unknown `kid` triggers at most one refetch per minute;
   - token request with `client_secret_basic`, both values form-urlencoded first (RFC 6749
     §2.3.1), plus `code_verifier`;
   - every response body capped at 1 MiB, 10 s per request, redirects followed only to the same
     scheme and host (at most 3).
   ID token validation (OpenID Connect Core 1.0 §3.1.3.7), `oidc.VerifyIDToken`:
   - `alg` allow-list **RS256 and ES256 only**: `none`, every HS* (including an HMAC "signed" with
     the RSA public key) and everything else are refused, as is a header alg that does not match
     the JWK (RSA keys verify RS256 only, P-256 keys ES256 only), a JWK `alg` that differs, and
     any `crit` header;
   - RSA keys of at least 2048 bits with an odd exponent ≥ 3; EC points checked on the curve
     (crypto/ecdh) before use;
   - signature verified with crypto/rsa (PKCS #1 v1.5, SHA-256) or crypto/ecdsa (R||S, SHA-256)
     **before** the claims are parsed;
   - `iss` exact; `aud` contains the client ID; several audiences require `azp`, and any `azp`
     must equal the client ID;
   - `exp` in the future and `iat` not in the future, each with 2 minutes of skew;
   - `sub` present; `nonce` equal to the one stored for this login (constant-time compare).
   - `email_verified` counts only as the JSON boolean `true` (a string `"true"` does not).
3. **Authorization is an explicit allow-list.** No "any signed-in user" default: with Google or
   Entra multi-tenant apps that default would admit anyone with an account.
   `--oidc-allow-email` (exact, ASCII case-insensitive), `--oidc-allow-domain` (the email's
   domain after the last `@`, exact: `evil.example.com` does not match `example.com`),
   `--oidc-allow-subject` (the `sub` claim, exact). Email and domain rules require
   `email_verified: true`. Case folding is ASCII only, so a look-alike such as U+212A KELVIN SIGN
   does not match `k` (Go's `strings.EqualFold` would). OIDC with no allow rule is a startup usage
   error (exit 2).
4. **Flags** (`emserver`): `--oidc-issuer`, `--oidc-client-id`, `--oidc-redirect-url` (path must
   be `/auth/callback`; https unless loopback), `--oidc-client-secret-env NAME` (default
   `EVIDENCEMESH_OIDC_CLIENT_SECRET`; the secret is read from that variable, never from a flag
   value, never logged), the three allow flags (repeatable), `--api-tokens FILE` (JSON Lines
   `{"name","sha256","created"}`; malformed lines, duplicate names and duplicate hashes are
   refused at start), `--no-auth-behind-proxy`.
5. **Fail closed on exposure.** A non-loopback `--addr` with no auth method is refused (exit 2)
   unless `--no-auth-behind-proxy` acknowledges an authenticating reverse proxy in front.
   Loopback with no auth keeps the earlier behaviour (tests and the demo rely on it).
   `--no-auth-behind-proxy` together with an auth method is a usage error (contradictory).
6. **Public endpoints:** `/api/v1/health`, `/api/v1/openapi.yaml` and `/auth/*`. Everything else,
   including unknown paths (so routes cannot be enumerated) and the drift feed (it names the
   customer's streams), needs a valid session or token once any method is configured.
7. **Sessions:** in memory, one process. **A restart signs everyone out.** The ID is 32 random
   bytes; the map is keyed by its SHA-256. Cookie `__Host-em_session`: Secure, HttpOnly,
   SameSite=Lax, Path=/, no Domain, Max-Age 12 h. Idle timeout 1 h, absolute 12 h, both on
   `Options.Now`. Signing in again in the same browser ends the earlier session and issues a new
   ID (no session fixation). At most 1000 pending logins, each expiring after 10 minutes
   (expired ones are purged when the cap is hit); at most 10 000 sessions.
8. **Routes:**
   - `GET /auth/login?next=/path`. `next` must be a local path: one leading `/`, not `//`, no
     backslash, no control character (browsers strip tab and newline, turning `/\t/x` into
     `//x`), no scheme or host after parsing, at most 2048 bytes; otherwise `/`. `next`, the
     nonce and the PKCE verifier are kept server-side under the state.
   - `GET /auth/callback`. The state is single use (deleted on first sight), at most 10 minutes
     old, and **bound to the browser** that started the flow by a second cookie,
     `__Host-em_login` (32 random bytes; the server stores its SHA-256 with the state). This is
     what RFC 9700 §2.1 asks of a `state` CSRF token ("securely bound to the user agent"); without
     it an attacker could complete a login with their own account in the victim's browser. If the
     response carries `iss` (RFC 9207 §2.4), it must equal the issuer (mix-up defence).
   - `POST /auth/logout`. CSRF defence: the `Origin` header must be one of the server's origins
     (the redirect URL's origin, and each `--allowed-host` as https, plus http for loopback hosts).
     Answers 204 and clears the cookie. It does not end the session at the IdP.
   - `GET /api/v1/me` → `{method: "session"|"token"|"none", subject, email?, name?, tokenName?,
     expiresAt?}` (in `openapi.yaml`).
9. **Errors and logging.** Unauthenticated requests get RFC 9457 `401`, type
   `https://evidencemesh.io/problems/unauthenticated`, and `WWW-Authenticate: Bearer` with no
   parameters. A login refused by the allow-list gets a fixed HTML "Not allowed" page (403) that
   says nothing about the rules; the reason is logged. Any other callback failure gets a fixed
   "Sign-in failed" page; nothing from the request is reflected. New problem types:
   `unauthenticated`, `origin-not-allowed` (logout), `idp-unavailable` (discovery failed at
   login). `openapi.yaml` declares `securitySchemes` (`sessionCookie`, `bearerToken`), `security`
   on every operation (empty on the public ones) and `401` on every protected one; the contract
   test checks that this matches what the server enforces.
10. **Audit** (slog): `sign-in succeeded` (subject, email, which kind of rule), `sign-in refused`
    (reason, subject, email), `sign-in failed` (reason), `signed out`, `session expired`,
    `api token used` (token name, method, path), `api token rejected` (reason). Never logged:
    tokens, cookie values, codes, state, nonce, client secret, ID tokens (tested).
11. **CLI:** `emctl tokens new --name NAME --file FILE [--expires 90d|12h|never]` (crypto/rand;
    the file is rewritten atomically with mode 0600; the token is printed once on stdout, the
    warning on stderr; tokens expire after 90 days unless `--expires` says otherwise, and the
    expiry is stored in the file as `expires`, so the server refuses the token from that instant
    with the log reason `expired token`), `emctl tokens list --file FILE` (names, created and
    expiry times), `emctl tokens revoke --name NAME
    --file FILE`. The server re-reads the file when its size, modification time or identity
    changes, so a revocation takes effect on the next request; a file that becomes unreadable or
    malformed refuses every token (fail closed).

### Where the implementation goes beyond or differs from the brief
- **Login-binding cookie** `__Host-em_login` (item 8): added; the brief's state + nonce + PKCE do
  not by themselves bind the callback to the browser that started the flow.
- **RFC 9207 `iss` check** on the callback: added.
- **`/api/v1/me` answers `{"method":"none"}`** when no auth method is configured (loopback or
  behind a proxy), so a client can tell "no auth here" from "not signed in". The web app at the
  time of writing expected 404 in that case and needs to treat `none` the same way.
- **SameSite=Lax, not Strict.** RFC 10017 §6.1.3.2 says a BFF SHOULD use `SameSite=Strict`. A
  Strict cookie is not sent on a navigation that a different site started, which includes the
  redirect from the IdP back through `/auth/callback` to `next` and every link to a run page from
  email or chat, so users would land signed-out. Lax is acceptable here because no GET changes
  state (the API is read-only), the only state-changing route (`POST /auth/logout`) checks
  `Origin`, and RFC 10017 §6.1.3.3.1 itself treats SameSite as enough only when no other application is
  same-site with the BFF. (The Strict behaviour on redirect chains is from the cookie specification; it was not
  tested in a browser here: UNVERIFIED in practice.)
- **`__Host-` rather than `__Host-Http-`.** RFC 10017 §6.1.3.2 gives `__Host-Http-` as an example
  prefix. Browser support for it was not checked (UNVERIFIED); `__Host-` is the brief's choice.

## Consequences
- **Restart signs everyone out**; sessions are not shared between processes, so `emserver` must
  run as one instance until sessions move to Postgres (ADR-0002).
- **TLS is not terminated by `emserver`.** With OIDC on a non-loopback address the redirect URL
  must be https, so a TLS-terminating proxy is required in front. The `__Host-` cookie is Secure;
  whether browsers store and send Secure cookies on plain `http://127.0.0.1` / `http://localhost`
  during local development varies by browser (UNVERIFIED; Go's cookie jar does not send them over
  http, so the end-to-end test runs the server on TLS).
- **Microsoft Entra ID:** the multi-tenant (`/common`) discovery document has
  `"issuer": "https://login.microsoftonline.com/{tenantid}/v2.0"` (fetched 2026-12-15), which can
  never equal a configured issuer, so only a tenant-specific issuer works. Its `claims_supported`
  lists `email` but not `email_verified` (same fetch), so email and domain rules will normally not
  match Entra users: use `--oidc-allow-subject` with the `sub` values from the server's
  `sign-in refused` log lines. Google's discovery document lists `email_verified`, S256 and
  `client_secret_basic` (fetched 2026-12-15).
- **MFA (F-ADM-03)** is the identity provider's job: there are no local accounts. The server does
  not check `amr`/`acr`. **No roles (FR-ADM-02)**: every allowed person and token sees the same
  read-only data. _Superseded by ADR-0013 (2026-12-16): roles come from `emserver --roles`;
  without a roles file every allowed person still reads everything._
- **API tokens have no scopes** (FR-API-04 asks for scopes as well as expiry). Every token can
  read everything; there is nothing else to do yet. Scopes come with the write endpoints.
  Expiry is built (default 90 days, item 11); revocation is immediate. _Superseded by ADR-0013
  (2026-12-16): tokens carry scopes (`read`, `pack:generate`, `alerts:admin`); a token line
  without `scopes` has exactly `read`._
- **One sign-in at a time per browser:** the login-binding cookie is per browser, so starting a
  second sign-in in another tab before the first finishes makes the first one fail ("Sign-in
  failed", start again).
- **Audit log** is slog output, not the tamper-evident audit log of FR-ADM-03 (planned).
- Two new internal packages (`internal/oidc`, `internal/apitoken`) and a fake IdP for tests
  (`internal/oidc/oidctest`); no new module dependency.

## References (accessed 2026-12-15)
- OpenID Connect Core 1.0, §3.1.2.1 (Authentication Request), §3.1.3.7 (ID Token Validation):
  https://openid.net/specs/openid-connect-core-1_0.html
- OpenID Connect Discovery 1.0, §3 (metadata; `client_secret_basic` default), §4.1, §4.3:
  https://openid.net/specs/openid-connect-discovery-1_0.html
- RFC 7636, Proof Key for Code Exchange, §4.1, §4.2, §4.6, Appendix B (test vector used in
  `TestPKCEKnownAnswer`): https://www.rfc-editor.org/rfc/rfc7636
- RFC 9700, Best Current Practice for OAuth 2.0 Security (January 2025), §2.1, §2.1.1 (PKCE
  RECOMMENDED for confidential clients), §4.5.3 (code injection), §4.7.1 (CSRF), §4.11.1
  (clients MUST NOT expose open redirectors): https://www.rfc-editor.org/rfc/rfc9700
- OAuth 2.0 for Browser-Based Applications, the IETF browser-based-apps draft, published as
  RFC 10017 (BCP 212, August 2026) according to its Datatracker page, whose last draft was
  draft-ietf-oauth-browser-based-apps-27: §6.1 (Backend for Frontend), §6.1.3.2 (cookie
  security), §6.1.3.3 (CSRF). https://www.rfc-editor.org/rfc/rfc10017 and
  https://datatracker.ietf.org/doc/draft-ietf-oauth-browser-based-apps/
- RFC 9207, OAuth 2.0 Authorization Server Issuer Identification, §2.4:
  https://www.rfc-editor.org/rfc/rfc9207
- RFC 6749 §2.3.1 (client password, form-urlencoded before HTTP Basic):
  https://www.rfc-editor.org/rfc/rfc6749#section-2.3.1
- Provider metadata checked: https://login.microsoftonline.com/common/v2.0/.well-known/openid-configuration,
  https://accounts.google.com/.well-known/openid-configuration

## Note (2026-12-18): SAML 2.0 — ADR-0025
SAML 2.0 sign-in (PRD F-ADM-02) is a second way for people to sign in, decided in ADR-0025. It
reuses this ADR's server-side sessions and `__Host-em_session` cookie, `next` handling, session
limits and sign-out; only the exchange with the identity provider differs (SP-initiated, signed
AuthnRequest, signed assertion required). The web app's 401 now goes to its `/sign-in` page,
which lists the configured methods.

## Note (2026-12-18): sign-in start limits and the `saml:` subject prefix
A security review of the SAML change found that `GET /auth/login` (and `GET /auth/saml/login`)
could be called without any credential until the 1000 pending logins of item 7 were taken,
locking everyone out for up to 10 minutes. Both routes now share one limiter (ADR-0025 §9): a
token bucket per client (20 starts, then one every 3 s) and at most 50 pending sign-ins per client;
beyond either, `429` problem `rate-limited` with `Retry-After`, audited with outcome
`rate-limited`. The client is the TCP peer address (IPv6 grouped by /64). Behind a reverse proxy
every client has the proxy's address, so `emserver --trusted-proxy ADDR|CIDR` (repeatable) names
proxies whose rightmost untrusted `X-Forwarded-For` entry is used instead, for these limits only.
OIDC subjects that start with `saml:` are refused at the callback (403, `refused`) and in
`--oidc-allow-subject`, so they can never match a roles-file entry meant for a SAML NameID
(ADR-0025 §5); all other OIDC subjects are used unchanged, as before.
