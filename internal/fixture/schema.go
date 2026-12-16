package fixture

import (
	"bytes"
	_ "embed"
)

// SchemaURI is the $id of the FDL v1 JSON Schema.
const SchemaURI = "https://evidencemesh.io/schemas/fdl/v1"

//go:embed fdl-v1.schema.json
var schemaJSON []byte

// Schema returns the JSON Schema (draft 2020-12) of FDL v1, for editors and other tools
// (`emctl fixtures schema`). It describes the structure the loader accepts: a file the schema
// refuses is also refused by Parse and Expand, which check more (YAML anchors, tags and duplicate
// keys, synthetic content, references, the provider's kind catalogue). schema_test.go keeps the
// two in step. FIXTURE_LANGUAGE.md §1.3.
func Schema() []byte { return bytes.Clone(schemaJSON) }
