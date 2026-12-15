package fixture_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

const validYAML = `apiVersion: evidencemesh.io/v1
kind: FixtureSet
metadata:
  name: unit-chat
  version: 1.0.0
  provider: sim
  evidenceType: chat
  description: unit test set
spec:
  seed: 42
  containers:
    - {key: general, kind: chat.channel, name: general}
  items:
    - key: m1
      kind: chat.message
      container: general
      fields: {text: hello, author: alice}
`

func TestParseValid(t *testing.T) {
	s, err := fixture.Parse([]byte(validYAML))
	if err != nil {
		t.Fatal(err)
	}
	if s.APIVersion != fixture.APIVersion || s.Kind != "FixtureSet" || s.Metadata.Name != "unit-chat" || s.Spec.Seed != 42 {
		t.Errorf("header: %+v", s)
	}
	if len(s.Spec.Items) != 1 || s.Spec.Items[0].Fields["text"] != "hello" {
		t.Errorf("items: %+v", s.Spec.Items)
	}
}

func TestParseRejects(t *testing.T) {
	cases := []struct {
		name, yaml, want string
	}{
		{"unknown top-level field", validYAML + "colour: red\n", "field colour not found"},
		{"unknown metadata field", strings.Replace(validYAML, "  provider: sim\n", "  provider: sim\n  owner: bob\n", 1), "field owner not found"},
		{"unknown item field", strings.Replace(validYAML, "      container: general\n", "      container: general\n      colour: red\n", 1), "field colour not found"},
		{"unknown op field", validYAML + "      lifecycle: [{op: edit, fields: {text: x}, when: now}]\n", "field when not found"},
		{"anchor", strings.Replace(validYAML, "    - {key: general", "    - &g {key: general", 1), "anchors and aliases"},
		{"anchor on a scalar", strings.Replace(validYAML, "  seed: 42\n", "  seed: &s 42\n", 1), "anchors and aliases"},
		{"anchor and alias", strings.Replace(validYAML, "{text: hello, author: alice}", "{text: &t hello, author: *t}", 1), "anchors and aliases"},
		{"custom tag", strings.Replace(validYAML, "text: hello", "text: !secret hello", 1), "custom tag \"!secret\""},
		{"multiple documents", validYAML + "---\n" + validYAML, "multiple documents"},
		{"empty second document", validYAML + "---\n", "multiple documents"},
		{"malformed second document", validYAML + "---\n: : [\n", "later document"},
		{"duplicate mapping key", strings.Replace(validYAML, "  version: 1.0.0\n", "  version: 1.0.0\n  version: 2.0.0\n", 1), "already defined"},
		{"duplicate key inside flow mapping", strings.Replace(validYAML, "{text: hello, author: alice}", "{text: hello, text: bye}", 1), "already defined"},
		{"syntax error", "apiVersion: [\n", "yaml"},
		{"wrong scalar type", strings.Replace(validYAML, "seed: 42", "seed: forty-two", 1), "cannot unmarshal"},
		{"not a mapping", "- a\n- b\n", "cannot unmarshal"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := fixture.Parse([]byte(tc.yaml))
			if err == nil {
				t.Fatal("accepted")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not mention %q", err, tc.want)
			}
		})
	}
}

// An unquoted value that YAML would resolve as a timestamp must reach a string field exactly as
// written; time-typed fields are canonicalised to UTC by Expand.
func TestParseKeepsTimestampLiterals(t *testing.T) {
	y := `apiVersion: evidencemesh.io/v1
kind: FixtureSet
metadata: {name: unit-mail, version: 1.0.0, provider: sim, evidenceType: mail}
spec:
  seed: 1
  containers: [{key: inbox, kind: mail.folder}]
  items:
    - key: m1
      kind: mail.message
      container: inbox
      fields:
        subject: 2026-01-01
        body: 2026-03-29T02:59:59+02:00
        sentAt: 2026-03-29T02:59:59.5+02:00
    - key: m2
      kind: mail.message
      container: inbox
      fields: {subject: tagged, sentAt: !!timestamp 2026-03-29T02:59:59+02:00}
`
	s, err := fixture.Parse([]byte(y))
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Spec.Items[0].Fields["subject"]; got != "2026-01-01" {
		t.Errorf("parsed subject %#v, want the literal string", got)
	}
	x, err := fixture.Expand(s, sim.Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	m1, m2 := x.Items[0], x.Items[1]
	if want := "2026-01-01 [" + m1.Marker + "]"; m1.Fields["subject"] != want {
		t.Errorf("subject %q, want %q", m1.Fields["subject"], want)
	}
	if m1.Fields["body"] != "2026-03-29T02:59:59+02:00" {
		t.Errorf("body %q rewritten", m1.Fields["body"])
	}
	if m1.Fields["sentAt"] != "2026-03-29T00:59:59.5Z" || m2.Fields["sentAt"] != "2026-03-29T00:59:59Z" {
		t.Errorf("sentAt %q / %q not canonical UTC", m1.Fields["sentAt"], m2.Fields["sentAt"])
	}

	// A date without a time is not an RFC 3339 timestamp.
	bad := strings.Replace(y, "sentAt: 2026-03-29T02:59:59.5+02:00", "sentAt: 2026-03-29", 1)
	s, err = fixture.Parse([]byte(bad))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.Expand(s, sim.Catalogue()); err == nil || !strings.Contains(err.Error(), "RFC 3339") {
		t.Errorf("date-only sentAt: %v", err)
	}
}

func TestLoadFileAndDir(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("b.yml", strings.Replace(validYAML, "unit-chat", "set-b", 1))
	write("a.yaml", strings.Replace(validYAML, "unit-chat", "set-a", 1))
	write("notes.txt", "not a fixture")
	if err := os.Mkdir(filepath.Join(dir, "sub.yaml"), 0o700); err != nil {
		t.Fatal(err)
	}

	sets, err := fixture.LoadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(sets) != 2 || sets[0].Metadata.Name != "set-a" || sets[1].Metadata.Name != "set-b" {
		t.Fatalf("LoadDir: %d sets", len(sets))
	}
	s, err := fixture.LoadFile(filepath.Join(dir, "a.yaml"))
	if err != nil || s.Metadata.Name != "set-a" {
		t.Fatalf("LoadFile: %v", err)
	}

	if _, err := fixture.LoadFile(filepath.Join(dir, "missing.yaml")); err == nil {
		t.Error("missing file accepted")
	}
	if _, err := fixture.LoadDir(filepath.Join(dir, "missing")); err == nil {
		t.Error("missing dir accepted")
	}
	write("c.yaml", validYAML+"colour: red\n")
	_, err = fixture.LoadDir(dir)
	if err == nil || !strings.Contains(err.Error(), "c.yaml") {
		t.Errorf("bad file error should name the file: %v", err)
	}
}
