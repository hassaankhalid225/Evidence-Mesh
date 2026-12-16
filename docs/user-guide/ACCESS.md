# Who can do what: roles and API token scopes

_PRD FR-ADM-02, FR-API-04, the RBAC matrix (§9.11). ADR-0010 (sign-in), ADR-0013 (this
page). Commands: `emserver --roles`, `emctl tokens new --scope`. API: `GET /api/v1/me`._

`emserver` answers two questions for every request:

1. **Who is calling?** This is sign-in for people (OpenID Connect, with an allow-list) or an API
   token for scripts. See `docs/architecture/API.md`, "Authentication flags".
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
| `External Auditor` | **no**, not yet | read one pack for a limited time, once pack-scoped grants exist (FR-ADM-05) |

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

Start the server with it (OIDC is required, because roles are for signed-in people):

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

A token can carry one or more of three scopes:

| Scope | Allows |
|---|---|
| `read` | everything a Viewer can read (all current API endpoints) |
| `pack:generate` | generating packs, once the server can (not used yet) |
| `alerts:admin` | managing alert subscriptions, once the server can (not used yet) |

```
emctl tokens new --name ci --file /etc/evidencemesh/tokens.jsonl                  # scope read
emctl tokens new --name packer --file /etc/evidencemesh/tokens.jsonl \
  --scope read --scope pack:generate
emctl tokens list --file /etc/evidencemesh/tokens.jsonl                           # shows scopes
```

- **Without `--scope`**, a token has `read`. Scopes do not include one another: a token with only
  `pack:generate` cannot read.
- **Tokens created before scopes existed** keep working and have exactly `read`.
- **To change a token's scopes,** revoke it (`emctl tokens revoke`) and create a new one.
- A token without the scope an endpoint needs gets `403` with problem type `forbidden` and
  `WWW-Authenticate: Bearer error="insufficient_scope", scope="read"`.

## Check what you can do

`GET /api/v1/me` shows the caller, their role or scopes, and their permissions:

```
curl -s -H "Authorization: Bearer $TOKEN" https://em.example.com/api/v1/me
{"method":"token","subject":"token:packer","tokenName":"packer","scopes":["read","pack:generate"],"permissions":["read","pack:generate"]}
```

In the web app, a signed-in person's role is shown next to their name in the header.
