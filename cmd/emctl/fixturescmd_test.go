package main

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
)

func TestFixturesSchema(t *testing.T) {
	code, out, e := runCLI("fixtures", "schema")
	if code != 0 {
		t.Fatalf("code %d: %s", code, e)
	}
	if !bytes.Equal([]byte(out), fixture.Schema()) {
		t.Error("emctl fixtures schema does not print the embedded schema")
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(out), &doc); err != nil || doc["$id"] != fixture.SchemaURI {
		t.Errorf("not the FDL schema: %v %v", err, doc["$id"])
	}
	for _, args := range [][]string{{"fixtures"}, {"fixtures", "schema", "extra"}, {"fixtures", "nope"}} {
		if code, _, _ := runCLI(args...); code != 2 {
			t.Errorf("%v: code %d, want 2", args, code)
		}
	}
}
