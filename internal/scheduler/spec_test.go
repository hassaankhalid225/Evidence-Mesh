package scheduler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const goodSpec = `apiVersion: evidencemesh.io/v1
kind: Schedule
metadata:
  name: test
spec:
  confirmDelay: 15m
  streams:
    - name: chat
      fixture: chat.yaml
      provider: sim
      profile: edit-flag-removed
      interval: 24h
      lockKey: tenant-a
    - name: alpha
      fixture: /abs/alpha.yaml
      provider: sim
      interval: 1m
      lockKey: tenant-a
      maxAttempts: 5
`

func TestParseSpec(t *testing.T) {
	// An absolute fixture path must be kept as written. "/abs/alpha.yaml" is absolute on Unix but
	// not on Windows (no volume name), where filepath.Join would put it under the base directory,
	// so the test uses a path that is absolute on the platform it runs on. Single-quoted YAML keeps
	// Windows backslashes literal.
	abs := filepath.Join(t.TempDir(), "alpha.yaml")
	spec := strings.Replace(goodSpec, "fixture: /abs/alpha.yaml", "fixture: '"+abs+"'", 1)
	s, err := ParseSpec([]byte(spec), "/base")
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "test" || s.ConfirmDelay != 15*time.Minute || len(s.Streams) != 2 {
		t.Fatalf("spec %+v", s)
	}
	a, c := s.Streams[0], s.Streams[1]
	if a.Name != "alpha" || c.Name != "chat" {
		t.Fatalf("streams not sorted by name: %s, %s", a.Name, c.Name)
	}
	if a.Profile != DefaultProfile || a.MaxAttempts != 5 || a.Interval != time.Minute || a.Fixture != abs {
		t.Errorf("alpha %+v", a)
	}
	if c.Fixture != filepath.Join("/base", "chat.yaml") || c.MaxAttempts != DefaultMaxAttempts || c.Profile != "edit-flag-removed" {
		t.Errorf("chat %+v", c)
	}
	if got, ok := s.Stream("chat"); !ok || got.Name != "chat" {
		t.Error("Stream lookup failed")
	}
	if _, ok := s.Stream("nope"); ok {
		t.Error("Stream found an unknown name")
	}
	d, err := ParseSpec([]byte(strings.Replace(spec, "  confirmDelay: 15m\n", "", 1)), "/base")
	if err != nil || d.ConfirmDelay != DefaultConfirmDelay {
		t.Errorf("default confirmDelay: %v %v", d, err)
	}
}

func TestParseSpecRejects(t *testing.T) {
	cases := map[string][2]string{
		"unknown field":  {"lockKey: tenant-a\n      maxAttempts: 5", "lockKey: tenant-a\n      maxAttempts: 5\n      colour: red"},
		"api version":    {"evidencemesh.io/v1", "evidencemesh.io/v2"},
		"kind":           {"kind: Schedule", "kind: FixtureSet"},
		"name":           {"name: test", "name: Test Schedule"},
		"confirm delay":  {"confirmDelay: 15m", "confirmDelay: soon"},
		"zero confirm":   {"confirmDelay: 15m", "confirmDelay: 0s"},
		"short interval": {"interval: 1m", "interval: 59s"},
		"bad interval":   {"interval: 24h", "interval: daily"},
		"provider":       {"provider: sim\n      interval: 1m", "provider: m365\n      interval: 1m"},
		"profile":        {"profile: edit-flag-removed", "profile: no-such-profile"},
		"lock key":       {"interval: 24h\n      lockKey: tenant-a", "interval: 24h\n      lockKey: \" \""},
		"max attempts":   {"maxAttempts: 5", "maxAttempts: 11"},
		"negative max":   {"maxAttempts: 5", "maxAttempts: -1"},
		"duplicate":      {"name: alpha", "name: chat"},
		"stream name":    {"name: alpha", "name: Alpha!"},
		"no fixture":     {"fixture: chat.yaml\n", "fixture: \"\"\n"},
		"two documents":  {"maxAttempts: 5\n", "maxAttempts: 5\n---\nkind: x\n"},
		"bad yaml":       {"streams:", "streams: ["},
		"later document": {"maxAttempts: 5\n", "maxAttempts: 5\n---\n[\n"},
	}
	for name, c := range cases {
		doc := strings.Replace(goodSpec, c[0], c[1], 1)
		if doc == goodSpec {
			t.Fatalf("%s: replacement did not apply", name)
		}
		if _, err := ParseSpec([]byte(doc), "/base"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	empty := "apiVersion: evidencemesh.io/v1\nkind: Schedule\nmetadata: {name: e}\nspec: {streams: []}\n"
	if _, err := ParseSpec([]byte(empty), "/"); err == nil {
		t.Error("schedule without streams accepted")
	}
}

func TestLoadSpecChecksFixtures(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "s.yaml")
	if err := os.WriteFile(p, []byte(goodSpec), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSpec(p); err == nil || !strings.Contains(err.Error(), "fixture") {
		t.Errorf("missing fixture accepted: %v", err)
	}
	doc := strings.Replace(goodSpec, "/abs/alpha.yaml", "chat.yaml", 1)
	if err := os.WriteFile(p, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "chat.yaml"), 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSpec(p); err == nil || !strings.Contains(err.Error(), "not a file") {
		t.Errorf("directory accepted as fixture: %v", err)
	}
	if _, err := LoadSpec(filepath.Join(dir, "missing.yaml")); err == nil {
		t.Error("missing spec accepted")
	}
	if err := os.WriteFile(p, []byte("kind: ["), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSpec(p); err == nil {
		t.Error("bad spec accepted")
	}
}

// The sample schedule shipped in fixtures/schedules must load.
func TestSampleSchedule(t *testing.T) {
	s, err := LoadSpec(filepath.Join("..", "..", "fixtures", "schedules", "sim-daily.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Streams) == 0 {
		t.Fatal("sample has no streams")
	}
	for _, st := range s.Streams {
		if st.Interval != 24*time.Hour {
			t.Errorf("%s: interval %s, want 24h", st.Name, st.Interval)
		}
	}
}
