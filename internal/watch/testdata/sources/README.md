# Recorded watcher samples (F-WAT-02, FR-WAT-01)

The `*.excerpt.*` files are **real content, trimmed**: small excerpts of documents fetched on
2026-12-18 at about 20:15 UTC from the official locations below. The `*.changed.*` files are the
same excerpts with **synthetic edits** made by EvidenceMesh to exercise the differ and the drift
candidate rules; the edits do not describe any change the providers made. Tests serve both files
from `httptest` servers (`internal/watch/sources_test.go`); nothing is fetched from the network.

| File | Source (official location) | What was kept |
|---|---|---|
| `msgraph-openapi-v1.0.excerpt.yaml` | `https://raw.githubusercontent.com/microsoftgraph/msgraph-metadata/master/openapi/v1.0/openapi.yaml`, the file the repository's API registry `apis.yaml` names for "Microsoft Graph v1.0" (`X-openapi: openapi/v1.0/openapi.yaml`); repository https://github.com/microsoftgraph/msgraph-metadata (HEAD `3b4f454d217534ce29fe01d4132dd17a3ce3f415`, committed 2026-12-16T14:31:38-08:00) | The header (`openapi: 3.0.4`, `info`, `servers`); path `/me/messages` (its `get` operation only); schemas `microsoft.graph.importance`, `microsoft.graph.message` (first six properties) and `microsoft.graph.admin` (first two properties) |
| `msgraph-csdl-v1.0.excerpt.xml` | `https://raw.githubusercontent.com/microsoftgraph/msgraph-metadata/master/clean_v10_metadata/cleanMetadataWithDescriptionsv1.0.xml` (same commit) | `EnumType importance`; selected properties of `mailFolder`, `message`, `itemBody` and `accessReviewScheduleDefinition`, with their `Org.OData.Core.V1.Description` annotations |
| `admin-reports-v1.excerpt.json` | `https://www.googleapis.com/discovery/v1/apis/admin/reports_v1/rest` (Google API Discovery Service; the directory `https://www.googleapis.com/discovery/v1/apis?name=admin` lists it as `admin:reports_v1`, preferred, with `discoveryRestUrl` `https://admin.googleapis.com/$discovery/rest?version=reports_v1`, which returned the same document) | Top-level fields (revision `20261215`), method `activities.list` with five of its parameters, schema `Activities` |

SHA-256 of the full documents as fetched (for reproducing the excerpts):

| Document | Bytes | SHA-256 |
|---|---|---|
| `openapi/v1.0/openapi.yaml` | 45,284,989 | `6e5794f5885c391b0d3cee1d966451f55a283fbf947fcd2c51445ee9d8fe0497` |
| `clean_v10_metadata/cleanMetadataWithDescriptionsv1.0.xml` | 8,445,489 | `090c8fe03dba37166c837ff37f37fc2e06ca6d4cf261ab1d37dcfe27ce423e79` |
| Admin SDK `reports_v1` Discovery document | 95,247 | `2a022983eb53e51dfa6558e34fcb84d0b9ca2efa3a4d1bbbc025b7eed3e5282e` |

Synthetic edits in the `*.changed.*` files:

| File | Edit | Expected flag |
|---|---|---|
| `msgraph-openapi-v1.0.changed.yaml` | enum value `urgent` added to `microsoft.graph.importance` | enum value added |
| | query parameter `$skiptoken` added to `GET /me/messages` | paging introduced or extended |
| | `bodyPreview` description now states "up to a maximum of 255 characters" | description text about a limit changed |
| | a description in `microsoft.graph.admin` reworded (outside the focus) | recorded as a changed hash, not a candidate |
| `msgraph-csdl-v1.0.changed.xml` | `Member urgent` added to `EnumType importance` | enum value added |
| | the same `bodyPreview` description edit | description text about a limit changed |
| | `accessReviewScheduleDefinition` description "up to 256" → "up to 512" (outside the focus) | recorded, not a candidate |
| `admin-reports-v1.changed.json` | revision `20261215` → `20261216` | revision recorded |
| | `maxResults.maximum` `1000` → `500` | bound or default value changed |
| | `applicationName` enum value `example_synthetic_app` added | enum value added |

Licences: the msgraph-metadata repository is MIT-licensed ("Copyright (c) 2018 Microsoft Graph",
its `LICENSE` file). The Google Discovery document carries no licence statement of its own; the
excerpt is kept to a few kilobytes for interoperability testing (`UNVERIFIED`: whether Google's
site terms cover redistributing it; see `docs/legal/OPEN_QUESTIONS.md`).
