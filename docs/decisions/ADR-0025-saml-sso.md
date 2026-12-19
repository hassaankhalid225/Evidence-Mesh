# ADR-0025 — SAML 2.0 single sign-on: SP-initiated only, signed assertions required, on goxmldsig

- **Status:** Accepted (delegated, see ADR-0000; GATE-LOG entry "SAML 2.0 SSO library and
  profile", 2026-12-18). Implemented: `internal/samlsp` (the service provider),
  `internal/api/saml.go` (routes), `cmd/emserver/saml.go` (flags), `web/src/routes/SignIn.tsx`,
  `internal/samlsp/samltest` (test IdP for Go tests and `emtestidp` for the browser E2E test).
- **Date:** 2026-12-18
- **Milestone:** M8.
- **Requirements:** PRD F-ADM-02 / FR-ADM-01 ("Should": SAML SSO next to OIDC). THREAT_MODEL
  §3.8 (sign-in) and the SAML rows added with this ADR.
- **Related:** ADR-0010 (OIDC backend-for-frontend sessions, which SAML reuses), ADR-0013 (roles
  file), ADR-0018 (organisations: which organisation a session binds to), ADR-0021 (audit log:
  sign-ins are recorded; this ADR adds the `reason` field), ADR-0002 (precedent for choosing a
  dependency by what our Go 1.24 toolchain can use).

All sources below were accessed on **2026-12-18** unless a different date is given.

## Context

Customers that standardise on SAML (some Entra ID and Okta tenants, Google Workspace custom apps)
asked for it in the PRD as a "Should" next to OIDC (ADR-0010). SAML is older and its security
record is mostly XML signature handling: **signature wrapping** (the verified element is not the
element the application reads), comment and canonicalisation tricks in NameID, multiple
assertions, unsolicited responses, replay. Any implementation has to be judged on those.

Constraints: the module builds with **Go 1.24.7 and `GOTOOLCHAIN=local`** (`go.mod` says `go
1.24`); CI runs `govulncheck` (v1.11.0) and fails on a reachable known vulnerability; results stay
deterministic; no secret in logs; least privilege.

## Options (library)

Evidence from the Go vulnerability database (https://pkg.go.dev/vuln/ and
https://vuln.go.dev/), the GitHub Security Advisories linked from it, and each version's `go.mod`
on proxy.golang.org:

| Option | Licence | Toolchain | Known advisories (Go vulndb) | Verdict |
|---|---|---|---|---|
| `github.com/crewjam/saml` (the most used Go SP library) | BSD-2-Clause | v0.5.1 (2025-04-14) declares `go 1.22`; **v0.5.2 declares `go 1.26.0`; v0.6.2 / v0.6.3 (2026-11-07 / 08) declare `go 1.25.0`** | [GO-2021-0058](https://pkg.go.dev/vuln/GO-2021-0058) (CVE-2020-27846, [GHSA-4hq8-gmxx-h6w9](https://github.com/advisories/GHSA-4hq8-gmxx-h6w9), signature verification bypass, fixed 0.4.3); [GO-2022-1129](https://pkg.go.dev/vuln/GO-2022-1129) (CVE-2022-41912, [GHSA-j2jp-wvqg-wc2g](https://github.com/advisories/GHSA-j2jp-wvqg-wc2g), authentication bypass with multiple Assertion elements, fixed 0.4.9); [GO-2023-1664](https://pkg.go.dev/vuln/GO-2023-1664) (CVE-2023-28119, [GHSA-5mqj-xc49-246p](https://github.com/advisories/GHSA-5mqj-xc49-246p), deflate bomb, fixed 0.4.13); [GO-2023-2114](https://pkg.go.dev/vuln/GO-2023-2114) (CVE-2023-45683, [GHSA-267v-3v32-g6q5](https://github.com/advisories/GHSA-267v-3v32-g6q5), XSS via the IdP-supplied URL, fixed 0.4.14); **[GO-2026-6909](https://pkg.go.dev/vuln/GO-2026-6909)** (no alias; nil-pointer panic after signature verification on an assertion without Subject/Conditions, and NameID matched in any XML namespace so a signed assertion can spoof `Subject.NameID`; affects `ServiceProvider.ParseResponse` before **v0.5.2**) | **Not usable now:** the last version our toolchain builds (v0.5.1) has GO-2026-6909 in exactly the function an SP calls, so govulncheck in CI would fail; every fixed version needs Go ≥ 1.25 |
| `github.com/russellhaering/gosaml2` | Apache-2.0 | v0.12.0 declares `go 1.25.0` | [GO-2020-0046](https://pkg.go.dev/vuln/GO-2020-0046), [GO-2021-0060](https://pkg.go.dev/vuln/GO-2021-0060) (CVE-2020-29509), [GO-2023-1602](https://pkg.go.dev/vuln/GO-2023-1602) (CVE-2023-26483), [GO-2026-4760](https://pkg.go.dev/vuln/GO-2026-4760) ([GHSA-hwqm-qvj9-4jr2](https://github.com/advisories/GHSA-hwqm-qvj9-4jr2)), [GO-2026-4764](https://pkg.go.dev/vuln/GO-2026-4764) ([GHSA-pcgw-qcv5-h8ch](https://github.com/advisories/GHSA-pcgw-qcv5-h8ch)), [GO-2026-6818](https://pkg.go.dev/vuln/GO-2026-6818) ([GHSA-5hj8-q7fv-qrj6](https://github.com/advisories/GHSA-5hj8-q7fv-qrj6)), [GO-2026-6819](https://pkg.go.dev/vuln/GO-2026-6819) ([GHSA-66r8-42f7-4q74](https://github.com/advisories/GHSA-66r8-42f7-4q74), allocation amplification in its XML round-trip validation), [GO-2026-6820](https://pkg.go.dev/vuln/GO-2026-6820) ([GHSA-vv4x-5gvr-chh8](https://github.com/advisories/GHSA-vv4x-5gvr-chh8)) | **Not usable now:** the fixed release needs Go 1.25 |
| `github.com/RobotsAndPencils/go-saml` | — | — | [GO-2020-0047](https://pkg.go.dev/vuln/GO-2020-0047), [GO-2024-3048](https://pkg.go.dev/vuln/GO-2024-3048) | Unmaintained; rejected |
| `github.com/moov-io/signedxml` (XML-DSig only) | — | — | [GO-2023-1826](https://pkg.go.dev/vuln/GO-2023-1826), [GO-2026-6826](https://pkg.go.dev/vuln/GO-2026-6826) | Less used than goxmldsig; rejected |
| **A small SP of our own (`internal/samlsp`) on `github.com/russellhaering/goxmldsig` v1.6.1 for XML-DSig and `github.com/beevik/etree` v1.8.1 for the tree** | goxmldsig: **Apache-2.0**; etree: **BSD-2-Clause**; goxmldsig's dependency `github.com/jonboulle/clockwork` v0.5.0: Apache-2.0 (LICENSE files of the module versions, read from the module cache) | goxmldsig v1.6.1 (2026-08-04) and etree v1.8.1 (2026-09-23) both declare **`go 1.23.0`** | goxmldsig: [GO-2020-0046](https://pkg.go.dev/vuln/GO-2020-0046) (fixed 1.1.1), [GO-2020-0050](https://pkg.go.dev/vuln/GO-2020-0050) (CVE-2020-15216, [GHSA-q547-gmf8-8jr7](https://github.com/advisories/GHSA-q547-gmf8-8jr7), signature validation bypass, fixed 1.1.0), [GO-2026-4753](https://pkg.go.dev/vuln/GO-2026-4753) (CVE-2026-33487, [GHSA-479m-364c-43vc](https://github.com/advisories/GHSA-479m-364c-43vc), loop-variable capture lets a signature verify against the wrong reference, fixed **1.6.0**), [GO-2026-6821](https://pkg.go.dev/vuln/GO-2026-6821) ([GHSA-qhrp-hfff-vphr](https://github.com/advisories/GHSA-qhrp-hfff-vphr), quadratic memory in non-exclusive canonicalisation, fixed **1.6.1**). etree: [GO-2026-6814](https://pkg.go.dev/vuln/GO-2026-6814), [GO-2026-6815](https://pkg.go.dev/vuln/GO-2026-6815), [GO-2026-6816](https://pkg.go.dev/vuln/GO-2026-6816) ([GHSA-2mj8-7fmf-pr7x](https://github.com/advisories/GHSA-2mj8-7fmf-pr7x), [GHSA-f965-f62m-c42m](https://github.com/advisories/GHSA-f965-f62m-c42m), [GHSA-qm2r-qg5g-crr3](https://github.com/advisories/GHSA-qm2r-qg5g-crr3): stack exhaustion on deep nesting and related, fixed 1.7.0), [GO-2026-6817](https://pkg.go.dev/vuln/GO-2026-6817) ([GHSA-x27v-cqwr-28jx](https://github.com/advisories/GHSA-x27v-cqwr-28jx), fixed 1.7.1). **All fixed in the pinned versions.** | **Chosen** |

`github.com/mattermost/xml-roundtrip-validator` (v0.1.0, 2020; used by crewjam/saml and gosaml2
against Go `encoding/xml` round-trip bugs) is not used: we never round-trip through
`encoding/xml` structs; `encoding/xml` is used only as a strict tokenizer before etree parses (see
§3 step 1), and every field is read from the etree of the verified element.

**govulncheck.** Not installed locally; `go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...`
(the CI command) was run on 2026-12-18 (it downloads a Go 1.26 toolchain to run itself; the module
still builds with 1.24.7): "Your code is affected by 0 vulnerabilities"; the 9 advisories it lists
for required modules are all in `golang.org/x/image` v0.36.0 (already in `go.mod` before this
change) and not called. None concerns goxmldsig, etree or clockwork.

**Why not wait for Go 1.25.** Same reason as `lib/pq` over pgx in ADR-0002: the toolchain move is a
separate decision. **Revisit trigger:** when the module moves to Go ≥ 1.25, compare
`internal/samlsp` with `crewjam/saml` ≥ v0.5.2 / v0.6.x (more eyes, metadata refresh, SLO); keep
ours only if it is still the smaller attack surface. Our SP is about 1 300 lines (without tests) over a
maintained XML-DSig library, and every rule below has a test.

**Pinned versions** (`go.mod`, `go.sum` committed): `github.com/russellhaering/goxmldsig v1.6.1`,
`github.com/beevik/etree v1.8.1`, indirect `github.com/jonboulle/clockwork v0.5.0`. Two test-only
indirect pins keep `go mod tidy` within Go 1.24: `github.com/rogpeppe/go-internal v1.9.0` and
`github.com/kr/text v0.2.0` (without them tidy selects go-internal v1.16.0, which needs Go ≥ 1.25,
through `gopkg.in/yaml.v3`'s test dependencies). Neither is linked into a binary.

## Decision

### 1. Profile: SP-initiated Web Browser SSO only

- **SP-initiated only.** The browser starts at `GET /auth/saml/login`; the server sends a signed
  AuthnRequest over **HTTP-Redirect** (DEFLATE, signature over
  `SAMLRequest=…&SigAlg=…`, RSA-SHA256; SAML bindings §3.4.4.1) and receives the Response over
  **HTTP-POST** at `POST /auth/saml/acs` (bindings §3.5.4; profiles §4.1.4.5: assertions over the
  POST binding MUST be signed).
- **IdP-initiated (unsolicited) sign-in is off and has no switch.** Profiles §4.1.5 allows
  unsolicited responses, but such a response has no `InResponseTo` to bind it to a request this
  browser made, so it cannot be told apart from a Response captured elsewhere and posted into a
  victim's browser (login CSRF / session fixation onto the attacker's account) or replayed within
  its validity window by anyone who saw it. SP-initiated sign-in binds each Response to one request
  ID that only this browser's cookie maps to. An IdP "app tile" can still work by pointing it at
  `https://<server>/auth/saml/login` (a bookmark-style start URL), which starts an SP-initiated
  sign-in. Revisit only on customer demand, and then as a separate ADR.
- **Not supported:** encrypted assertions, `EncryptedID`, `EncryptedAttribute` (refused with
  reason `unsupported`; TLS protects the POST, and assertion encryption would put an SP decryption
  key on the server), Single Logout, artifact binding, ECP, metadata signature checking or
  automatic metadata refresh (metadata is read once at start, from a file or URL the operator
  names), ECDSA keys.

### 2. Configuration (`emserver`)

Flags consistent with OIDC (ADR-0010):

| Flag | Meaning |
|---|---|
| `--saml-idp-metadata FILE\|URL` | The IdP's metadata: one EntityDescriptor (an EntitiesDescriptor is refused) with an IDPSSODescriptor for SAML 2.0, a signing certificate and an HTTP-Redirect SingleSignOnService (https unless loopback): a file, or an https URL (http on loopback only) fetched once at start (≤ 1 MiB, 15 s, redirects only within the same origin, at most 3). Enables SAML. Its `validUntil`, if present, must not have passed. |
| `--saml-acs-url URL` | This server's ACS URL as the IdP reaches it; path exactly `/auth/saml/acs`, no query; https unless loopback. |
| `--saml-entity-id ID` | This SP's entity ID. Default: the ACS URL's origin + `/auth/saml/metadata` (the SP metadata URL). |
| `--saml-sp-key KEY.pem`, `--saml-sp-cert CERT.pem` | RSA ≥ 2048 key (PKCS #1 or #8) that signs AuthnRequests, and its certificate (published in the SP metadata). The key is never logged; a key file others can read is warned about. |
| `--saml-email-attribute NAME` | The attribute holding the person's email, used for `email` entries of the roles file. |
| `--saml-name-attribute NAME` | The attribute holding the display name (optional). |

Rules checked at start (exit 2): the IdP signing certificates must be RSA ≥ 2048 bits; SAML needs
`--roles` (or `--orgs` with roles files); stray `--saml-*` flags without `--saml-idp-metadata` are
refused; `--no-auth-behind-proxy` cannot be combined with it.

### 3. What a Response must satisfy (`samlsp.ParseResponse`, in this order)

1. **Form:** base64, ≤ 256 KiB decoded; a strict prescan with `encoding/xml`: UTF-8 only, no
   DOCTYPE (no entities), no comments, no processing instructions other than the XML
   declaration, depth ≤ 24, ≤ 20 000 elements, ≤ 64 attributes per element, no repeated
   attribute, every `ID` unique, one root. Comments are refused outright, which removes the
   NameID comment-truncation class of attacks.
2. **Status** Success; no `EncryptedAssertion`.
3. **Structure (signature wrapping defence):** exactly **one** `Assertion` in the whole document,
   a direct child of the `Response`; `ds:Signature` elements only as at most one child of the
   `Response` and at most one child of the `Assertion`.
4. **The Assertion must be signed.** A signed Response with an unsigned Assertion is refused
   (`unsigned`). Reason: every mainstream IdP signs the assertion by default (Entra ID: "Sign SAML
   assertion" is the default; Google: "only the assertion within the response is signed" unless
   Signed response is ticked; see the operator guide), and requiring it means the element we read
   is always the element whose signature we verified.
5. **Signature shape** (SAML core §5.4): one `Reference` whose URI is `#` + the signed element's
   ID; transforms only enveloped-signature and exclusive canonicalisation (without comments);
   SignatureMethod RSA-SHA256/384/512; DigestMethod SHA-256/512 (**SHA-1 refused**). Then
   goxmldsig verifies it against the IdP metadata's certificates only (no certificate in the
   message is trusted), with the certificate validity checked at the current time. A signed
   Response is verified first; the Assertion is then taken from the verified Response, detached
   with every in-scope namespace, and verified itself. An Assertion of more than **900
   elements** is refused (`malformed`) before that step: goxmldsig v1.6.1 resolves namespaces
   with a 1000-node traversal limit (`etreeutils.NewDefaultNSContext`), so a larger one would
   fail there with an unclear error (§9). An attribute may have at most 800 values and an
   assertion at most 256 attributes. **Only the returned verified element is
   read.**
6. **Assertion checks** (core §2, profiles §4.1.4.2–4.1.4.3): Version 2.0; `Issuer` = the IdP
   entity ID; `IssueInstant` not in the future and not before the request; a `NameID`; every
   bearer `SubjectConfirmationData` has `Recipient` = our ACS URL, `InResponseTo` = the request
   ID, `NotOnOrAfter` not passed and no `NotBefore`; `Conditions` `NotBefore`/`NotOnOrAfter`
   hold; **every `AudienceRestriction` names our entity ID** (audience check); any other
   condition (except `OneTimeUse`/`ProxyRestriction`, which add nothing we rely on) is unknown →
   Indeterminate → refused (core §2.5.1.1); an `AuthnStatement` whose `SessionNotOnOrAfter`, if
   any, has not passed.
7. **Response checks:** Version 2.0; `Destination`, when present, = our ACS URL (required when the
   Response is signed, bindings §3.5.5.2); `InResponseTo`, when present, = the request ID;
   `Issuer`, when present, = the IdP.
8. **Replay cache:** the assertion ID is remembered until its bearer `NotOnOrAfter` + skew (at most
   24 h) and refused a second time (profiles §4.1.4.5). In memory, at most 100 000 IDs: when
   full, expired IDs are dropped, and if it is still full the sign-in is refused (the cache is
   never emptied to make room). A server restart empties it; the request
   binding below still makes a replayed Response fail (`no-request`).

**Clock skew:** 2 minutes on every time check.

### 4. Binding a Response to the browser that asked (InResponseTo)

`GET /auth/saml/login` makes a request ID (`_` + 40 hex digits, 160 random bits, core §1.3.4) and a
separate random value. The value goes into a cookie `__Host-em_saml` (Secure, HttpOnly, Path=/,
**SameSite=None** because the IdP's POST is a cross-site navigation, Max-Age 600 s); the server
keeps `{requestID, next, org, created}` under the SHA-256 of that value (at most 1 000 waiting, 10
minutes; per client at most 50, and starts are rate-limited, §9). The ACS **takes** the pending sign-in first (single use: any failure also uses it up),
and passes its request ID to `ParseResponse` as the only acceptable `InResponseTo`. A Response
without the browser's cookie (unsolicited, replayed, or posted into another browser) fails with
`no-request` or `in-response-to`. `next` is never taken from `RelayState` (none is sent; one of more
than 80 bytes is refused, bindings §3.5.3).

### 5. Who the person is, and roles (ADR-0013) and organisations (ADR-0018)

- **Subject** = `saml:` + NameID. The prefix keeps a SAML NameID from ever equalling an OIDC `sub`
  in the same roles file: OIDC sign-ins whose `sub` starts with `saml:` are refused, and so is
  `--oidc-allow-subject saml:…` (§9). The NameID's `Format` is neither requested nor checked
  (the AuthnRequest's `NameIDPolicy` sets only `AllowCreate`); the operator chooses it at the IdP. Use a NameID that does not change for a person (Persistent, or an email
  address the IdP controls); a Transient NameID would give a new subject at every sign-in.
- **Email** = the value of `--saml-email-attribute`, treated as verified (the IdP signed it), so
  `email` entries of the roles file work. Configure only an attribute the IdP's administrators
  control, never one a user can edit.
- **No allow-list:** a person may sign in only when the roles file (or, with `--orgs`, the
  organisation's roles file) names them; anyone else gets 403 "Not allowed" (`refused`,
  `not-allowed`). This is stricter than OIDC (whose allow-list may admit people with no role) on
  purpose: SAML has no other gate.
- **Organisation:** with `--orgs` the session binds as for OIDC (`/auth/saml/login?org=<id>`, then
  `sessionOrg` + membership check, ADR-0018 §3).
- **Session:** the existing BFF session (ADR-0010): a fresh opaque `__Host-em_session` cookie
  (SameSite=Lax), the old session of this browser ended, idle and absolute timeouts as for OIDC,
  and additionally capped by the assertion's `SessionNotOnOrAfter`.

### 6. Audit (ADR-0021) and logs

Routes and their audit actions: `GET /auth/saml/metadata` `auth.saml-metadata`,
`GET /auth/saml/login` `auth.saml-login`, `POST /auth/saml/acs` `auth.saml-sign-in`, and the new
`GET /api/v1/auth/methods` `auth.methods-read`. Every ACS answer is an audit entry: `ok`,
`refused` (not in a roles file) or `failed`, with a new optional **`reason`** field: the reason
category only (`malformed`, `unsupported`, `status`, `destination`, `issuer`, `unsigned`,
`signature`, `structure`, `audience`, `recipient`, `expired`, `not-yet-valid`, `in-response-to`,
`replay`, `subject`, `conditions`, `no-request`, `bad-form`, `not-allowed`). The field is omitted
when empty, so the canonical JSON of earlier entries, and their Merkle leaves, are unchanged.
**Never recorded or logged:** the SAMLResponse, assertion XML, signature values, attribute
values other than the email used as `email`, the request ID, cookies, the SP key
(`TestSAMLNothingSecretLogged`). The server log gets a fixed-text detail per failure, at most 200
printable ASCII bytes, naming no element, attribute or prefix taken from the Response (§9).

### 7. Web app

A sign-in page `/sign-in` (outside the app shell; it loads only the public
`GET /api/v1/auth/methods`) lists the server's methods: "Sign in with SSO (SAML)" first when
configured, then OpenID Connect, each a link to the server's login route with `next` (a local path
only) and `org`. A 401 now sends the browser there instead of straight to `/auth/login`; switching
organisation goes there too. Settings shows the SP entity ID, metadata URL and ACS URL read only.

### 8. Tests

- `internal/samlsp` (`TestValidResponse`, `TestRefused`, `TestTamperedAndWrapped`,
  `TestForeignNameIDSigned`, `TestMalformedInput`, `TestReplay`, `TestNoRequestID`,
  `TestSessionNotOnOrAfter`, `TestExpiredLater`, metadata and AuthnRequest tests): valid
  responses (assertion signed; Response and assertion signed; namespaces declared on the
  Response only; RSA-SHA512); refusals: unsigned assertion, only the Response signed, another
  key, SHA-1, wrong / missing audience, expired / not yet valid conditions, bearer expired,
  bearer NotBefore, wrong recipient, wrong / missing destination on a signed Response, wrong
  issuers, wrong / missing InResponseTo, IssueInstant before the request or in the future,
  unknown condition, error status, no AuthnStatement, empty NameID; content changed after
  signing (NameID, attribute, audience); signature wrapping (forged assertion before or after
  the signed one, the signed one moved into `Extensions` or a forged one's `Advice`, the
  signature placed deeper, a forged unsigned assertion alone); a comment inside the NameID;
  DOCTYPE; encrypted assertion; a foreign-namespace NameID (the GO-2026-6909 pattern); malformed
  input (not base64, too long, two roots, Latin-1, processing instruction, nesting depth,
  duplicate attribute, duplicate ID, an assertion over 900 elements: `TestAssertionElementLimit`);
  bounded error details (`TestErrorDetailBounded`); replay; metadata (weak IdP key, expired `validUntil`, no
  signing key, no HTTP-Redirect endpoint, http SSO URL, an EntitiesDescriptor); the replay cache
  bound.
- `internal/api`: `TestSAMLSignIn`, `TestSAMLEmailRole`, `TestSAMLRefusals` (unsigned, other key,
  wrong audience, expired, recipient, issuer, request ID, unknown person, signature wrapping, no
  cookie, another browser's cookie, after 10 minutes, not a form), `TestSAMLReplay`,
  `TestSAMLSessionNotOnOrAfter`, `TestSAMLNothingSecretLogged`, `TestSAMLMetadataAndMethods`,
  `TestSAMLConfigErrors`, `TestSAMLOrganisations`, `TestSAMLLoginLimits`,
  `TestSAMLLogDetailBounded`, `TestLoginStartLimits`, `TestPendingPerClient`, `TestLoginClient`,
  `TestLoginBucketTableBound`, `TestOIDCSubjectSAMLPrefixRefused`; route table, contract
  and organisation-isolation tests include the new routes.
- `cmd/emserver`: `TestSAMLFlagErrors`, `TestTrustedProxyFlag`, `TestServeWithSAML` (metadata from a file and from a
  loopback URL, PKCS #1 and #8 keys, key-permission warning, nothing secret logged).
- Browser E2E (`web/e2e/saml.spec.ts`, `scripts/e2e.sh`): sign-in through `emtestidp` on another
  site (`localhost` vs `127.0.0.1`), cookies' attributes, Settings, sign-out; an unsigned
  assertion refused and audited with reason `unsigned`.
- `emtestidp` lives under `internal/` (`internal/samlsp/samltest/emtestidp`), so `make build`
  (`./cmd/...`), `make release`, `make release-check` and `scripts/release.sh` never build it; it
  listens on loopback only and makes a fresh key at each start.

### 9. Hardening after the security review (2026-12-18)

An internal review of the first implementation found four issues; each is fixed with a test.

1. **Anonymous lockout through the login-start routes (medium).** `GET /auth/saml/login` and the
   OIDC `GET /auth/login` (ADR-0010, same design) needed no credential, so about 1000 cookieless
   requests filled the pending-sign-in table and nobody could sign in for 10 minutes; each SAML
   start also costs an RSA signature. **Both routes now share one limiter**
   (`internal/api/loginlimit.go`), checked before anything is signed or stored:
   - a **token bucket per client**: 20 starts at once, then one every 3 s (OIDC and SAML draw from
     the same bucket);
   - at most **50 pending sign-ins per client**, OIDC and SAML counted together;
   - beyond either: `429` problem `rate-limited` with `Retry-After` (seconds), an audit entry with
     outcome `rate-limited` (`auth.login` / `auth.saml-login`), and a warning in the server log;
   - at most 10 000 clients tracked; full, idle buckets are dropped to make room, and if none can
     be, `503 busy` (the table never grows without bound and is never emptied to make room).
   **Which client.** The audit log uses the TCP peer address (`auditlog.ClientIP`) and there was
   no trusted-proxy setting. Behind a TLS-terminating proxy every request has the proxy's
   address, which would turn a per-client limit into one global limit. So: the client is the TCP
   peer by default; IPv6 addresses are grouped by /64 (one host usually holds a whole /64);
   IPv4-mapped IPv6 is unmapped. A new repeatable `emserver --trusted-proxy ADDR|CIDR` names
   proxies; when the peer is one, the client is the **rightmost** `X-Forwarded-For` entry that is
   not itself a trusted proxy (all header lines read in order; a malformed entry stops the walk
   and the last trusted hop is used). Leftmost entries are never believed, because a client can
   write them. Only the sign-in limits use this; the audit log still records the TCP peer (making
   the audit log proxy-aware is a separate change). Residual: an attacker with more than 20
   addresses or /64s can still fill the 1000 pending sign-ins (THREAT_MODEL R25); rate-limit at
   the proxy as well.
2. **Attacker bytes in the server log (low).** The log detail of a failed sign-in could carry
   element and attribute names from the Response (prescan), `encoding/xml` and etree parser
   messages, and goxmldsig / etreeutils errors that quote prefixes. Now every detail is at most
   200 printable ASCII bytes (`samlsp.MaxDetailBytes`, longer ones cut with `...`); the prescan
   names element positions (“element number 12 repeats an attribute”) and, for a syntax error,
   only the line; element names are echoed only when they are the expected SAML names; namespace
   errors are a fixed text; goxmldsig messages pass only from an allow-list of its fixed texts
   (otherwise “XML signature library error not shown”).
3. **Subject collision (low).** SAML subjects are `saml:` + NameID, but OIDC used `sub` unchanged,
   so an IdP issuing `sub` `saml:alice@example.com` could match a roles-file or grant entry meant
   for a SAML user. **Choice:** refuse OIDC subjects that start with `saml:` (403 "Not allowed",
   audited `refused`) and refuse `--oidc-allow-subject saml:…` at start. Alternatives rejected:
   prefixing OIDC subjects (`oidc:`) would break every existing roles file, grant and allow rule
   that names a bare `sub`; a separate subject field per method would change the roles-file
   format. We expect no OIDC provider to issue subjects with this prefix (**UNVERIFIED**; not
   checked against provider documentation); one that did would be refused, never confused with
   a SAML user.
4. **Recorded limits (informational).**
   - **Certificate rollover.** With **two or more** signing certificates in the metadata (an IdP
     rollover), goxmldsig v1.6.1 needs the signature's `KeyInfo` to pick one; without it the
     sign-in fails with `signature` and the detail `Missing x509 Element` (`validate.go`,
     `verifyCertificate`). This fails closed. The `KeyInfo` certificate must equal one of the
     metadata's; any other is refused (“Could not verify certificate against trusted certs”).
   - **Element limits.** etreeutils caps namespace traversal at 1000 nodes
     (`etreeutils/namespace.go`, `NewDefaultNSContext`); measured: an assertion of about 1000
     elements failed there. The SP now refuses assertions over 900 elements by name and lowers
     the per-attribute value limit from 1000 to 800 so the documented limits are reachable; the
     20 000-element prescan limit applies to the whole document.
   - **Email** from `--saml-email-attribute` is trusted as verified (§5).
   - **NameID format** is not restricted (§5).
   - **Metadata `validUntil`** is checked only at start; a server that keeps running past it keeps
     the certificates until restarted (metadata is never refreshed, §1).

## Consequences

- One more sign-in method to keep correct; the SAML code is isolated in `internal/samlsp` and the
  ACS handler, and reuses the session, roles, organisation and audit machinery.
- Two new direct dependencies (goxmldsig, etree) and one indirect (clockwork), linked into
  `emserver` only: its release SBOM lists them (checked with `make release-check`, 2026-12-18);
  `emctl` and `emverify` do not link them.
- IdPs whose defaults differ from ours need a setting changed: assertion signing on (Okta must
  have "Assertion Signature: Signed"), encryption off, SHA-256 or better. The operator guide
  (`docs/user-guide/ACCESS.md`, "Sign-in with SAML 2.0") says where.
- No live IdP was used: Entra ID, Okta and Google Workspace behaviour is from their documentation
  and marked **UNVERIFIED** in the guide until tested against a real tenant.

## How to reverse

Remove the `--saml-*` flags and `internal/samlsp`; the session, roles and audit code paths are
shared with OIDC and stay. The `reason` field of audit entries stays (optional; old and new logs
verify either way). People whose roles-file entries start with `saml:` lose access until given an
OIDC subject or email entry.

## Sources (accessed 2026-12-18)

- OASIS SAML 2.0: Core https://docs.oasis-open.org/security/saml/v2.0/saml-core-2.0-os.pdf
  (§1.3.3 time values in UTC, §1.3.4 ID uniqueness, §2.5.1.1–2.5.1.4 Conditions, §5.4.2–5.4.3
  signature references and exclusive canonicalisation); Bindings
  https://docs.oasis-open.org/security/saml/v2.0/saml-bindings-2.0-os.pdf (§3.4.4.1
  HTTP-Redirect DEFLATE encoding and signature, §3.5.3 RelayState ≤ 80 bytes, §3.5.4 POST
  encoding, §3.5.5.2 Destination); Profiles
  https://docs.oasis-open.org/security/saml/v2.0/saml-profiles-2.0-os.pdf (§4.1.4.1
  AuthnRequest, §4.1.4.2 Response usage, §4.1.4.3 processing rules, §4.1.4.5 POST-specific rules
  and replay, §4.1.5 unsolicited responses); Metadata
  https://docs.oasis-open.org/security/saml/v2.0/saml-metadata-2.0-os.pdf.
- Go vulnerability database entries and GitHub advisories linked in the options table.
- goxmldsig v1.6.1 source read from the module cache: `validate.go` (`verifyCertificate`,
  “Missing x509 Element” when there is no `KeyInfo` and more than one root) and
  `etreeutils/namespace.go` (`NewDefaultNSContext`, `defaultLimit := 1000`);
  https://github.com/russellhaering/goxmldsig/tree/v1.6.1.
- Module versions and `go` directives: https://proxy.golang.org (`/@v/list` and `/@v/<v>.mod` of
  each module named above).
