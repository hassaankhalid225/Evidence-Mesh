package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// The test binary itself carries Go build information, so it serves as the input.
func TestSBOM(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var a, b bytes.Buffer
	if err := run([]string{"--version", "v1.2.3", "--commit", "abc123", exe}, &a); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"--version", "v1.2.3", "--commit", "abc123", exe}, &b); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Fatal("SBOM is not deterministic")
	}
	var m map[string]any
	if err := json.Unmarshal(a.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if m["bomFormat"] != "CycloneDX" || m["specVersion"] != "1.6" || m["version"] != float64(1) {
		t.Errorf("header: %v %v %v", m["bomFormat"], m["specVersion"], m["version"])
	}
	if _, ok := m["serialNumber"]; ok {
		t.Error("a random serial number would break reproducibility")
	}
	md := m["metadata"].(map[string]any)
	if _, ok := md["timestamp"]; ok {
		t.Error("a timestamp would break reproducibility")
	}
	c := md["component"].(map[string]any)
	if c["type"] != "application" || c["version"] != "v1.2.3" || !strings.HasPrefix(c["purl"].(string), "pkg:golang/") {
		t.Errorf("main component: %v", c)
	}
	h := c["hashes"].([]any)[0].(map[string]any)
	if h["alg"] != "SHA-256" || len(h["content"].(string)) != 64 {
		t.Errorf("hash: %v", h)
	}
	props := map[string]string{}
	for _, p := range c["properties"].([]any) {
		pm := p.(map[string]any)
		props[pm["name"].(string)] = pm["value"].(string)
	}
	if props["evidencemesh:source:commit"] != "abc123" || !strings.HasPrefix(props["evidencemesh:go:version"], "go1.") || props["evidencemesh:go:build:GOOS"] == "" {
		t.Errorf("properties: %v", props)
	}
	// Every component is a library with a golang purl, listed in the main component's
	// dependencies, in sorted order.
	deps := m["dependencies"].([]any)[0].(map[string]any)
	if deps["ref"] != c["bom-ref"] {
		t.Errorf("dependency ref %v", deps["ref"])
	}
	var refs []string
	for _, x := range m["components"].([]any) {
		lib := x.(map[string]any)
		if lib["type"] != "library" || lib["purl"] != lib["bom-ref"] || !strings.HasPrefix(lib["purl"].(string), "pkg:golang/") {
			t.Errorf("component %v", lib)
		}
		refs = append(refs, lib["bom-ref"].(string))
	}
	if got := deps["dependsOn"].([]any); len(got) != len(refs) {
		t.Errorf("%d dependsOn for %d components", len(got), len(refs))
	}
	for i := 1; i < len(refs); i++ {
		if refs[i-1] >= refs[i] {
			t.Errorf("components not sorted: %s, %s", refs[i-1], refs[i])
		}
	}
}

func TestSBOMErrors(t *testing.T) {
	var out bytes.Buffer
	for _, args := range [][]string{{}, {"--version", "v1"}, {"some-binary"}, {"--version", "v1", "/nonexistent/binary"}, {"--bogus"}} {
		if err := run(args, &out); err == nil {
			t.Errorf("%v: no error", args)
		}
	}
	f, _ := os.CreateTemp(t.TempDir(), "notgo")
	_, _ = f.WriteString("not a Go binary")
	_ = f.Close()
	if err := run([]string{"--version", "v1", f.Name()}, &out); err == nil {
		t.Error("non-Go file accepted")
	}
}
