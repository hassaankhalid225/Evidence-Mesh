# Collection recipe documents (`recipe/v1`)

A **recipe** is one collection method under test: which provider endpoint is read, with which page
size, ID type and settle window, and whether deleted items, history and content are asked for
(PRD F-REC-02, FR-REC-01). The plan of every run records the recipe it ran (`plan.recipe`,
EVIDENCE_PACK_SPEC.md §5), so the recipe is pre-registered and signed before collection starts.

Recipes used to exist only in Go code. They are now **versioned documents** with a JSON Schema,
loaded and validated by `emctl`, and the recipes the product ships are committed files with
golden hashes.

## Format

YAML or JSON, one document per file, in the same envelope as fixture sets:

```yaml
apiVersion: evidencemesh.io/v1
kind: Recipe
metadata:
  name: m365-mail-list          # ^[a-z0-9][a-z0-9-]{0,62}$; part of the drift stream's identity
  description: free text        # optional
spec:
  provider: m365                # sim | m365 | gmail | slack
  evidenceType: mail            # the fixture sets' metadata.evidenceType
  method: list                  # a collection method the provider declares
  endpoint: GET /users/{mailbox}/mailFolders/{folderId}/messages
  pageSize: 100                 # 1..the method's documented maximum; 0 for a method that does not page
  idType: ImmutableId           # the ID type the method returns
  settleMillis: 30000           # the provider's seed settle window, in ms
  includeDeleted: false
  includeHistory: false
  downloadContent: true
  containers: [inbox, archive]  # optional; absent = every container of the fixture set
  query: "…"                    # optional; refused by every method of this build (see below)
  dateRange: {from: "2026-01-01T00:00:00Z", to: "2026-02-01T00:00:00Z"}   # optional; refused likewise
```

Every key of `spec` except `containers`, `query` and `dateRange` is **required**, so a recipe
document always states its whole method. (Recipes built in Go code for tests may leave `endpoint`,
`idType` and `settleMillis` empty; the pack then simply does not declare them.)

JSON Schema (draft 2020-12): `internal/recipe/recipe-v1.schema.json`, `$id`
`https://evidencemesh.io/schemas/recipe/v1`, printed by `emctl recipes schema`.

## Validation

`recipe.Parse` (used by `emctl recipes validate` and `emctl demo --recipe`) refuses, besides
everything the schema refuses:

- YAML anchors, aliases, custom tags, duplicate keys, floats, nulls, unknown keys, and more than
  one document in a file;
- a provider this build does not have, or a method the provider does not declare
  (`provider.MethodDescriber`);
- an `endpoint` that is not the one the method reads, or that is not a `collect` entry of the
  provider's endpoint allow-list (PRD FR-REC-02; `provider.AllowList`);
- an `idType` that is not the method's;
- a `pageSize` outside `1..maxPageSize` of the method (or not `0` for a method that does not page);
- a `settleMillis` other than the provider's seed settle window (`provider.SeedSettler`);
- any `query` or `dateRange`.

The campaign checks the same constraints again before it commits the plan
(`provider.CheckRecipe`), whether the recipe came from a document or from code.

### Query and date range are not supported yet

The format declares `query` and `dateRange` because PRD FR-REC-01 lists them. No collection method
of this build supports either: a recipe that restricts what is collected needs a ground truth
restricted to the same semantics (which seeded items does a Gmail query or a date range select?),
or every item outside the restriction would be reported missing. Until that is specified per
provider, validation refuses both rather than run a test whose expected results would be wrong.

## Methods each provider declares

| Provider | Method | Endpoint | ID type | Max page size | Source (accessed) |
|---|---|---|---|---|---|
| `sim` | `list` | `GET /api/containers/{containerId}/items` | `item-id` | 100 (the simulator's default cap) | `internal/provider/sim` (the simulator is its own specification) |
| `sim` | `export` | `GET /api/containers/{containerId}/export` | `item-id` | 0 (does not page) | as above |
| `m365` | `list` | `GET /users/{mailbox}/mailFolders/{folderId}/messages` | `ImmutableId` | 1000 (`$top`) | <https://learn.microsoft.com/graph/api/mailfolder-list-messages?view=graph-rest-1.0> (the endpoint) and <https://learn.microsoft.com/graph/api/user-list-messages?view=graph-rest-1.0> (the `$top` range), both 2026-12-15 |
| `gmail` | `list`, `list-raw` | `GET /gmail/v1/users/{userId}/messages` | `message-id` | 500 (`maxResults`) | <https://developers.google.com/workspace/gmail/api/reference/rest/v1/users.messages/list> (2026-12-15) |
| `slack` | `history` | `GET /conversations.history` | `channel-ts` | 999 (`limit`) | <https://docs.slack.dev/reference/methods/conversations.history> (2026-12-15) |

The exact URLs and quotations are in the providers' `methods.go` and catalogue files and in
`docs/providers/`. The M365, Gmail and Slack methods have run only against contract fakes in this
repository, never against a live tenant.

## Built-in recipes

`internal/recipe/builtin/` holds the recipes the product ships (10 files: `sim-list-all-*` and
`sim-export-all-*` for each simulated evidence type, `m365-mail-list`, `gmail-messages-list`,
`gmail-messages-list-raw`, `slack-history`). They are embedded in the binary; `emctl demo` and
`emctl schedule` run `sim-list-all` (and `sim-export-all` as path B) from them. Each file's
canonical recipe hash (`recipe.Hash`: SHA-256 of the RFC 8785 canonical JSON of the
`provider.Recipe` the plan records) is pinned in `internal/recipe/recipe_test.go`, so a change to
a built-in recipe is a deliberate, reviewed change.

```
emctl recipes list                    # built-in recipes and their hashes
emctl recipes show sim-list-all mail  # the recipe as a plan records it
emctl recipes validate FILE...        # check recipe documents
emctl recipes schema                  # the JSON Schema
emctl demo --recipe FILE ...          # run the simulator demo with your own (sim) recipe
```

## What a pack records

The plan records the parsed recipe (`plan.recipe`; in a dual-path run also `plan.pathB`), not the
document's bytes. A recipe's `name` is part of its drift stream (`provider/evidenceType/fixture/recipe`),
and the canonical recipe is a component of the configuration fingerprint (`recipe`), so a changed
recipe is attributed to our side in drift tracking. The `endpoint`, `idType`, `query`,
`dateRange` and `settleMillis` fields exist in packs from rule set `rs-1.7.0`; V10 rejects them in
older packs, and V22 checks `settleMillis` against the plan's settle window.
