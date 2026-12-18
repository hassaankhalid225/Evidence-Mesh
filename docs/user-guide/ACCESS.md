# Who can do what: roles and API token scopes

_PRD FR-ADM-02, FR-ADM-03, FR-ADM-05, FR-API-04, the RBAC matrix (§9.11). ADR-0010 (sign-in),
ADR-0013 (this page), ADR-0018 (several organisations), ADR-0021 (audit log), ADR-0025 (SAML
sign-in). Commands: `emserver
--roles`, `emserver --auditor-grants`, `emserver --orgs`, `emserver --audit-log`, `emctl tokens
new --scope`, `emctl grants`, `emctl orgs check`, `emctl audit`, `emverify audit`. API:
`GET /api/v1/me`, `GET /api/v1/audit`._

`emserver` answers two questions for every request:

1. **Who is calling?** This is sign-in for people (OpenID Connect with an allow-list, or SAML 2.0;
   see "Sign-in with SAML 2.0" below) or an API token for scripts. See `docs/architecture/API.md`, "Authentication flags".
2. **What may they do?** People get this from their **role** and tokens from their **scopes**.
   This page covers it.

Today the API only reads, so the only permission any page or endpoint needs is `read`. The other
permissions exist so that future actions, such as generating a period pack on the server, can be
granted to the right people only.

## Roles for people

A role is one of the six from the PRD, spelled exactly like this:

| Role | Can read (overview, runs, drift, reports, packs, feeds) | Will be able to (once built) |
|---|---|---|
| `Owner` | yes | generate packs, manage alert subscriptions, request scenarios, grant auditor access, manage users and keys, read the audit log, billing |
| `Admin` | yes | as Owner, except billing |
| `Quality Reviewer` | yes | generate packs, manage alert subscriptions, request scenarios, grant auditor access, read the audit log |
| `Analyst` | yes | manage alert subscriptions, request scenarios |
| `Viewer` | yes | nothing more |

Owner and Admin can also read the vendor feed preview, on a server started with `--vendor-feed`
(`docs/architecture/FEEDS.md` §4).
| `External Auditor` | **only the runs an active grant names**, until it expires (see "Give an external auditor access" below) | nothing more |

### Give people roles
Write a roles file, for example `/etc/evidencemesh/roles.json`, readable only by the server's
user:

```json
{"version": 1, "people": [
  {"subject": "248289761001", "role": "Owner"},
  {"email": "qa.lead@example.com", "role": "Quality Reviewer"},
  {"email": "analyst@example.com", "role": "Analyst"}
]}
```

- Each entry names a person by **`subject`** (the `sub` value of their ID token, exactly) or by
  **`email`**, never both.
- An `email` entry only works when the identity provider says the address is verified. Microsoft
  Entra ID normally does not say so, so **use `subject` entries for Entra**. The server's log
  shows the `subject` of everyone who signs in.
- If a person matches both a `subject` entry and an `email` entry, the `subject` entry wins.
- Unknown fields, unknown roles, misspelled roles (`viewer`) and people listed twice are errors.

Start the server with it (OIDC or SAML is required, because roles are for signed-in people):

```
emserver --store /srv/store --oidc-issuer ... --oidc-allow-domain example.com \
  --roles /etc/evidencemesh/roles.json
```

- **Changes apply on the next request:** the server re-reads the file when it changes. A person
  whose role you change or remove does not need to sign in again.
- **A broken file locks people out, not in.** If the file is invalid when the server starts,
  the server does not start. If it becomes invalid while the server runs, nobody has a role until
  you fix it, and the server logs `roles file cannot be used`.
- **People the file does not name** can still sign in when the allow-list admits them, but they
  can do nothing. The header shows "(no role)" next to their name, and every page shows a 403
  "no role on this server" message. Add them to the file to give them access.
- **Without `--roles`**, everyone the allow-list admits can read, as before this feature.

The allow-list (`--oidc-allow-email`, `--oidc-allow-domain`, `--oidc-allow-subject`) still
decides who may sign in. The roles file decides what they may do once signed in.

## Scopes for API tokens

A token can carry one or more of five scopes:

| Scope | Allows |
|---|---|
| `read` | everything a Viewer can read (all current read endpoints, the drift feeds included) |
| `pack:generate` | generating packs, once the server can (not used yet) |
| `alerts:admin` | the alert delivery history (`GET /api/v1/alerts/deliveries`) |
| `feed:read` | the authenticated drift feeds (`/api/v1/feed.atom`, `.json`, `.rss`) and nothing else: the token to put in a feed reader |
| `feed:vendor` | the vendor feed preview (`/api/v1/vendor-feed.json`) and nothing else, on a server started with `--vendor-feed` |

```
emctl tokens new --name ci --file /etc/evidencemesh/tokens.jsonl                  # scope read
emctl tokens new --name packer --file /etc/evidencemesh/tokens.jsonl \
  --scope read --scope pack:generate
emctl tokens new --name feedreader --file /etc/evidencemesh/tokens.jsonl --scope feed:read
emctl tokens list --file /etc/evidencemesh/tokens.jsonl                           # shows scopes
```

- **Without `--scope`**, a token has `read`. Only one scope includes another: `read` includes
  `feed:read` (the drift feed shows what a reader already sees). A token with only
  `pack:generate` cannot read, and a token with only `feed:read` reads the feeds and nothing else.
  `feed:vendor` is never included in another scope.
- **Tokens created before scopes existed** keep working and have exactly `read`.
- **To change a token's scopes,** revoke it (`emctl tokens revoke`) and create a new one.
- A token without the scope an endpoint needs gets `403` with problem type `forbidden` and
  `WWW-Authenticate: Bearer error="insufficient_scope", scope="<the scope it needs>"`.

## Give an external auditor access to some runs

An External Auditor reads only what you grant: the named runs, until an expiry time. For each
run they can open its page, its Validation Evidence Report (HTML and PDF) and its evidence pack
(ZIP), which they can check with `emverify`. Every other page and endpoint is refused.

1. Start the server with a grants file (it can be empty at first; create it with
   `touch grants.jsonl && chmod 600 grants.jsonl`, or let `emctl grants new` create it):

   ```
   emserver --store /srv/store ... --auditor-grants /etc/evidencemesh/grants.jsonl
   ```

2. Grant the runs, either to a person who signs in or as a token:

   ```
   # A person who signs in: the roles file must give them the role External Auditor.
   emctl grants new --name lab-audit-2026 --file /etc/evidencemesh/grants.jsonl \
     --subject 248289761001 --run run_… --run run_… --store /srv/store

   # A token for an auditor who does not sign in (printed once):
   emctl grants new --name firm-x --file /etc/evidencemesh/grants.jsonl \
     --token --run run_… --expires 14d --store /srv/store
   ```

   - **Expiry:** a grant lasts 30 days unless you pass `--expires` (days such as `14d`, or a
     duration such as `72h`). The maximum is `365d`; there is no `never`.
   - **`--store`** checks that the store's verified ledger records every run, so a typo is
     caught now and not by the auditor.
   - **A person grant** needs `--roles` with an entry giving that person `External Auditor`
     (for example `{"subject": "248289761001", "role": "External Auditor"}`). A grant gives
     nothing to a person with another role or with no role.
   - **A token** is shown once. Send it to the auditor over a secure channel. They use it as
     `Authorization: Bearer ema_…`. It does not need OIDC or a roles file.
3. See and revoke grants:

   ```
   emctl grants list --file /etc/evidencemesh/grants.jsonl     # name, active/expired/revoked, holder, runs
   emctl grants revoke --name firm-x --file /etc/evidencemesh/grants.jsonl
   ```

   Revoking takes effect on the server's next request. The grant stays in the list as
   `revoked`, and its name cannot be used again.

What to know:
- **Expiry is checked on every request.** An expired or revoked token gets `401`. A signed-in
  auditor whose grants have all expired still sees who they are, but every run answers `403`.
- **Every view is on the audit log.** Each request of a grant holder, opened or refused, is an
  entry in the organisation's tamper-evident audit log (see "The audit log" below).
- **Letting an auditor see the audit log:** add `--audit-log` to `emctl grants new`. The grant
  then also opens the organisation's audit log (`audit:read`: the Audit log page, and the
  export they can check with `emverify audit`). A grant with `--audit-log` may name no run:

  ```
  emctl grants new --name firm-x-log --file /etc/evidencemesh/grants.jsonl --token --audit-log
  ```
- **Not built yet:**
  - Grants are edited on the server host. Granting from the web app comes later.
  - Period packs cannot be granted, because the server does not store them. Grant the runs of
    the period, or send the auditor the period pack you built with `emctl bundle`.
- **What the auditor sees besides the runs:** the run page shows the ledger's entry count and
  head hash (not its content).
- In the web app, an auditor sees "Your auditor access" with the granted runs and their expiry,
  and no main navigation except the Audit log page when a grant has `--audit-log`.

## The audit log

`emserver` records every request (refused ones too), sign-in and sign-out in an append-only,
tamper-evident audit log per organisation: who, what, when, from where, the result and the
request ID. It never records request bodies, query strings, cookies or tokens. Details:
`docs/architecture/API.md`, "Audit log", and ADR-0021.

- **Who can read it:** Owner, Admin and Quality Reviewer, and External Auditor grants made with
  `--audit-log`. API tokens cannot. The web app shows the Audit log page only to them.
- **Keep it on disk.** Without a flag the log is in memory and is lost on restart (the server
  warns at start). Use one of:

  ```
  emserver ... --audit-log /var/lib/evidencemesh/audit.jsonl --audit-key /etc/evidencemesh/audit-key.pem
  emserver ... --audit-dsn-env EM_AUDIT_DSN --audit-key /etc/evidencemesh/audit-key.pem
  ```

  With `--orgs`, give each organisation an `"auditLog"` file in the organisations file;
  `--audit-log` is then the server's own log (requests refused before an organisation is known).
- **Writes fail closed.** A request other than `GET`/`HEAD`, and every audit log request, is
  refused with `503 audit-unavailable` when it cannot be recorded first.
- **Signed exports.** `--audit-key` (Ed25519 PEM, for example from `emctl keygen`) or
  `--audit-kms-key` signs a tree head over the whole log when someone exports it (the Export
  button, `GET /api/v1/audit/export`, or `emctl audit export --log FILE --key KEY.pem`). Heads
  are signed only when asked for. `emctl audit head` signs one now, so you can hand it to a
  customer or auditor.
- **Checking an export:**

  ```
  emverify audit --key audit-key.pub.pem audit-default-42.json
  emverify audit --key audit-key.pub.pem --previous head-last-month.json audit-default-42.json
  ```

  An edited, deleted, reordered or missing entry fails the check. `--previous` also proves that
  the new export extends an earlier head, which is what shows a rewrite by whoever runs the
  server. Keep earlier heads somewhere the operator cannot change them.

## Sign-in with SAML 2.0

_ADR-0025. Flags: `emserver --saml-*`. Routes: `/auth/saml/metadata`, `/auth/saml/login`,
`/auth/saml/acs`._

Use this when your organisation's single sign-on is SAML rather than OpenID Connect. Both can be
enabled together; the sign-in page then offers both.

**What EvidenceMesh does and does not accept.** Sign-in always starts at EvidenceMesh (the web
app's "Sign in with SSO (SAML)" button, or `https://<server>/auth/saml/login`). Starting from the
identity provider's portal (IdP-initiated sign-in) is **not supported**: such a response is
refused, because it cannot be tied to a sign-in this browser started. If your portal shows an app
tile, point it at `https://<server>/auth/saml/login`. The identity provider must:

- **sign the assertion** (signing only the response is not enough; signing both is fine), with an
  RSA key of 2048 bits or more and SHA-256 or better (SHA-1 is refused);
- **not encrypt** the assertion;
- send the response to the ACS URL by HTTP POST, with the audience set to EvidenceMesh's entity ID;
- give each person a NameID that does not change between sign-ins (persistent, or an email
  address the IdP controls). The person's subject is `saml:` followed by the NameID.
  EvidenceMesh does not ask for or check a NameID format (the request only sets
  `AllowCreate="true"`): whatever the IdP sends is used, so choose the format at the IdP. A
  transient NameID gives a new subject at every sign-in, so such people can only be matched by
  email.
- keep each assertion under 900 elements (an assertion with, say, a thousand group values is
  refused as `malformed`; EvidenceMesh does not read groups, so send only the attributes below).

### 1. Make the SP key and certificate

The key signs EvidenceMesh's sign-in requests; the IdP can check them with the certificate.

```
openssl req -x509 -newkey rsa:3072 -nodes -sha256 -days 730 -subj "/CN=EvidenceMesh SAML SP" \
  -keyout /etc/evidencemesh/saml-sp.key -out /etc/evidencemesh/saml-sp.crt
chmod 600 /etc/evidencemesh/saml-sp.key
```

### 2. Register EvidenceMesh at the identity provider

Values to enter (the server's own, shown read-only in the web app under **Settings → Single sign-on
(SAML)** once SAML is on):

| What the IdP asks for | Value |
|---|---|
| Entity ID / Identifier / Audience URI | `https://em.example.com/auth/saml/metadata` (or your `--saml-entity-id`) |
| ACS URL / Reply URL / Single sign-on URL | `https://em.example.com/auth/saml/acs` |
| SP metadata (if the IdP can read it) | `https://em.example.com/auth/saml/metadata` |
| Sign-on URL / Start URL (optional) | `https://em.example.com/auth/saml/login` |

Then get the IdP's **metadata** (an XML file or URL). Vendor notes follow. **No live Entra ID,
Okta or Google Workspace tenant was used to test this**: the steps below are from the vendors'
documentation (accessed 2026-12-18), and everything they do not state exactly is marked
**UNVERIFIED**. Please report what you find.

**Microsoft Entra ID** — *Enterprise apps → (your app) → Single sign-on → SAML*
([Enable SAML single sign-on for an enterprise application](https://learn.microsoft.com/en-us/entra/identity/enterprise-apps/add-application-portal-setup-sso)):
- In **Basic SAML Configuration** enter **Identifier (Entity ID)** and **Reply URL (Assertion
  Consumer Service URL)**; optionally **Sign on URL**. The page notes SAML SSO is configurable only
  on single-tenant or gallery applications.
- **SAML Signing Certificate → Signing Option**: keep **Sign SAML assertion** (the documented
  default) or choose **Sign SAML response and assertion**; **not** "Sign SAML response" alone.
  **Signing Algorithm**: SHA-256 (the default)
  ([Certificate signing options](https://learn.microsoft.com/en-us/entra/identity/enterprise-apps/certificate-signing-options)).
- **Attributes & Claims**: by default the NameID is the user principal name and the token also
  carries the user's email address, first and last name
  ([Customize SAML token claims](https://learn.microsoft.com/en-us/entra/identity-platform/saml-claims-customization)).
  The email claim's name is commonly `http://schemas.xmlsoap.org/ws/2005/05/identity/claims/emailaddress`;
  that exact URI is **UNVERIFIED** here: copy the claim name shown in **Attributes & Claims** into
  `--saml-email-attribute`.
- Metadata: the page downloads **Certificate (Raw)**; the location of the federation metadata XML
  or URL in the SAML page is **UNVERIFIED** in the cited pages. Use it with `--saml-idp-metadata`.
- Whether Entra checks the signature of EvidenceMesh's sign-in request (it is always signed) is
  **UNVERIFIED**; EvidenceMesh's security does not depend on it.

**Okta** — *Applications → Create App Integration → SAML 2.0*
([Application Integration Wizard SAML field reference](https://help.okta.com/en-us/content/topics/apps/aiw-saml-reference.htm)):
- **Single sign-on URL** = the ACS URL (keep **Use this for Recipient URL and Destination URL**
  selected, the default); **Audience URI (SP Entity ID)** = the entity ID.
- **Name ID format**: choose EmailAddress or Persistent rather than Unspecified (Okta's default
  when nothing is specified); **Application username** should not be a field users can edit.
- **Assertion Signature**: must be **Signed**. **Response** may be signed or unsigned. **Assertion
  Encryption**: Unencrypted. Okta's defaults for these fields are not stated in the reference
  (**UNVERIFIED**). **Signature Algorithm** RSA-SHA256.
- Optional: upload `saml-sp.crt` as **Signature Certificate** and select **Signed Requests**;
  Okta then validates every request and requires a `NameIDPolicy`, which EvidenceMesh sends.
  Tested only against the local test IdP (**UNVERIFIED** against Okta).
- **Attribute Statements**: add one for the email (for example `email` → `user.email`) and use
  that name with `--saml-email-attribute`.
- Where Okta shows the IdP metadata URL is **UNVERIFIED** in the cited page (the app's **Sign On**
  tab is expected).

**Google Workspace** — *Admin console → Apps → Web and mobile apps → Add App → Add custom SAML
app* ([Set up your own custom SAML app](https://knowledge.workspace.google.com/admin/apps/set-up-your-own-custom-saml-app)):
- Download the **IDP metadata** on the Google Identity Provider details page.
- **ACS URL** (Google requires `https://`), **Entity ID**, optional **Start URL**.
- **Signed response**: optional. Unchecked (the default) "only the assertion within the response
  is signed", which EvidenceMesh accepts; checked, the whole response is signed too, also
  accepted.
- **Name ID**: the default is the primary email. Add an **attribute mapping** for the email (for
  example Primary email → `email`) and use that name with `--saml-email-attribute`.
- Turn the app **On** for the users or organisational units that should use it (**User
  access**); Google says changes can take up to 24 hours.
- If the IdP's SSO URL carries a query string (expected for Google, **UNVERIFIED**), EvidenceMesh
  adds its parameters after it (unit-tested only).

### 3. Start the server

SAML needs a roles file: **only people the roles file names can sign in** (there is no
allow-list, unlike OIDC). Name them by subject (`saml:` + NameID) or, with
`--saml-email-attribute`, by email:

```json
{"version": 1, "people": [
  {"subject": "saml:qa.lead@example.com", "role": "Quality Reviewer"},
  {"email": "analyst@example.com", "role": "Analyst"}
]}
```

```
emserver --store /srv/store --addr 0.0.0.0:8080 --allowed-host em.example.com \
  --roles /etc/evidencemesh/roles.json \
  --saml-idp-metadata /etc/evidencemesh/idp-metadata.xml \
  --saml-acs-url https://em.example.com/auth/saml/acs \
  --saml-sp-key /etc/evidencemesh/saml-sp.key --saml-sp-cert /etc/evidencemesh/saml-sp.crt \
  --saml-email-attribute email
```

- `--saml-idp-metadata` may be an https URL instead of a file; it is read once at start, and its
  `validUntil` is checked only then (a server that keeps running past it keeps accepting the
  certificates; restart with fresh metadata). When the IdP's signing certificate changes, update
  the metadata and restart.
- **Certificate rollover.** If the metadata lists two signing certificates (old and new, during a
  rollover), the IdP must include its certificate in each signature (`KeyInfo`); a signature
  without it is refused with reason `signature` and the log detail `Missing x509 Element`,
  because EvidenceMesh will not guess which certificate signed. Most IdPs include it by default
  (**UNVERIFIED** for Entra ID, Okta and Google). With one certificate, `KeyInfo` is optional. The
  certificate in `KeyInfo` is only used to pick one of the metadata's certificates; any other is
  refused.
- **The email attribute is trusted as verified.** `--saml-email-attribute` must name an attribute
  only the IdP's administrators can set (for example the directory's primary email), never one a
  user can edit in their own profile; otherwise a person could claim another person's `email`
  role entry.
- **Behind a reverse proxy, name it.** Starting a sign-in (`/auth/saml/login` and `/auth/login`)
  is limited per client: 20 starts at once, then one every 3 seconds, and at most 50 unfinished
  sign-ins per client; beyond that the browser gets `429` and the audit log an `auth.login` or
  `auth.saml-login` entry with outcome `rate-limited`. EvidenceMesh tells clients apart by their
  network address; behind a proxy every request comes from the proxy, so pass
  `--trusted-proxy 10.0.0.5` (an address or CIDR range, repeatable) and the limits use the
  address the proxy appends to `X-Forwarded-For` instead. Name only proxies you run: a trusted
  proxy's `X-Forwarded-For` is believed. The audit log still records the proxy's address.
- Put a TLS-terminating proxy in front (the ACS URL must be https except on loopback; the cookies
  are `Secure`).
- The log line `SAML sign-in enabled` shows the entity ID, SP metadata URL and ACS URL.

### 4. When sign-in fails

The browser sees a short "Sign-in failed" or "Not allowed" page. The reason is in the server log
and in the audit log entry (`auth.saml-sign-in`, field `reason`), never the assertion itself:

| `reason` | Usually means |
|---|---|
| `unsigned` | The IdP signs only the response, or nothing: turn on assertion signing |
| `signature` | Wrong or rotated IdP certificate (update the metadata), or SHA-1 |
| `audience`, `recipient`, `destination` | The entity ID or ACS URL registered at the IdP differs from the server's |
| `issuer` | The metadata is for another IdP or app |
| `expired`, `not-yet-valid` | Clocks differ by more than 2 minutes, or the browser took too long |
| `no-request`, `in-response-to` | Sign-in started at the IdP portal (not supported), took more than 10 minutes, or the form was posted twice |
| `replay` | The same response was posted again |
| `unsupported` | The assertion is encrypted: turn encryption off |
| `not-allowed` | No roles file names this person (or not in the organisation asked for) |
| `malformed`, `structure`, `subject`, `conditions`, `status`, `bad-form` | The response does not have the form EvidenceMesh accepts; the server log has the detail |

## Several organisations on one server

One `emserver` can serve several organisations, for example several customers or several labs.
Each organisation has its **own run store and its own token, roles and grants files**. Nobody in
one organisation can see another organisation's runs, packs, reports, drift, gaps, alert
deliveries or change log.

1. Give each organisation a directory with its store and files, and list them in an
   organisations file, for example `/etc/evidencemesh/orgs.json`:

   ```json
   {"version": 1, "organisations": [
     {"id": "acme", "name": "Acme Forensics", "store": "acme/store",
      "apiTokens": "acme/tokens.jsonl", "roles": "acme/roles.json", "auditorGrants": "acme/grants.jsonl",
      "watchDir": "acme/watch"},
     {"id": "beta", "name": "Beta Labs", "store": "beta/store",
      "apiTokens": "beta/tokens.jsonl", "roles": "beta/roles.json"}
   ]}
   ```

   - `id` is short, lower case, letters, digits and `-` (it appears in logs and in the sign-in
     link). `name` is what people see.
   - Paths are relative to the organisations file's directory.
   - The other fields mean what the `emserver` flag of the same name means: `keys` (`--key`),
     `tsaRoots` (`--tsa-root`), `keyHistory` (`--key-history`), `watchDir` (`--watch-dir`).
   - Two organisations may not use the same store, watcher directory or token, roles, grants or
     key-history file, and one store may not lie inside another. Public keys and TSA roots may be
     shared.
   - Create tokens and grants as usual, each into its organisation's file:
     `emctl tokens new --name ci --file /etc/evidencemesh/acme/tokens.jsonl`.

2. Check the file before you start or restart the server:

   ```
   emctl orgs check --config /etc/evidencemesh/orgs.json
   ```

   It prints each organisation with its store and how many tokens, people and grants its files
   hold, or the first problem it finds (including a token or grant that is in two organisations'
   files).

3. Start the server with `--orgs` instead of `--store`. The sign-in flags stay as they are; the
   per-organisation flags (`--key`, `--tsa-root`, `--key-history`, `--watch-dir`, `--api-tokens`,
   `--roles`, `--auditor-grants`) go into the file and cannot be given as well:

   ```
   emserver --orgs /etc/evidencemesh/orgs.json --addr 0.0.0.0:8080 --allowed-host em.example.com \
     --oidc-issuer ... --oidc-allow-domain example.com --oidc-allow-domain beta.example
   ```

What to know:
- **The organisation comes from how someone signs in, never from the address.**
  - A token belongs to the organisation whose token file holds it (a grant token: whose grants
    file holds it).
  - A person signs in to one organisation at a time. They must be **named in that
    organisation's roles file** (any role). With several organisations, the rule "everyone the
    allow-list admits can read" does not apply: an organisation without a roles file admits no
    one by sign-in.
  - The allow-list flags are shared: they still decide who may sign in at all.
- **People in more than one organisation** sign in to the first one in the file that names them.
  The header shows the organisation's name and, when they belong to several, a list to switch.
  Switching signs them in again (a link `/auth/login?org=<id>` does the same). Someone who is
  not in the organisation they ask for sees "Not allowed", whether the organisation exists or
  not.
- **Authentication is required** with `--orgs`: there must be a way to sign in, or tokens, and
  `--no-auth-behind-proxy` cannot be used.
- **Run one scheduler per store** (`emctl schedule --store acme/store ...`), as before.
- **What the organisations share:** the server process and its user account, the sign-in
  settings, and the server's capacity. If a customer needs separate processes or user accounts,
  run one `emserver --store` per organisation instead; that still works as before.
- **Not built yet:** each organisation's own identity provider or allow-list, and managing
  organisations from the web app. Edit the file and restart the server to add or remove an
  organisation (token, roles and grants files are re-read without a restart, as before).

## Check what you can do

`GET /api/v1/me` shows the caller, their role or scopes, and their permissions:

```
curl -s -H "Authorization: Bearer $TOKEN" https://em.example.com/api/v1/me
{"method":"token","subject":"token:packer","tokenName":"packer","scopes":["read","pack:generate"],"permissions":["read","pack:generate"]}
```

With a grant token, `/me` shows the grant:

```
{"method":"grant","subject":"grant:firm-x","grantName":"firm-x","expiresAt":"2027-01-15T09:00:00Z","grants":[{"name":"firm-x","runs":["run_…"],"expiresAt":"2027-01-15T09:00:00Z"}],"permissions":[]}
```

In the web app, a signed-in person's role is shown next to their name in the header.

On a server with several organisations, `/me` also names the caller's organisation and, for a
person, every organisation they belong to:

```
{"method":"session",...,"organisation":{"id":"beta","name":"Beta Labs"},"organisations":[{"id":"acme","name":"Acme Forensics"},{"id":"beta","name":"Beta Labs"}]}
```
