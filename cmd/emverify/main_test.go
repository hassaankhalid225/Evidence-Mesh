package main

import (
	"bytes"
	"testing"
)

func TestExitCodes(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run(nil, &out, &errb); code != 2 {
		t.Errorf("no args: %d", code)
	}
	if code := run([]string{t.TempDir() + "/missing"}, &out, &errb); code != 2 {
		t.Errorf("missing dir: %d", code)
	}
	// An empty directory is not a valid pack: verification fails (1), not a usage error.
	if code := run([]string{t.TempDir()}, &out, &errb); code != 1 {
		t.Errorf("empty pack dir: %d", code)
	}
	if code := run([]string{"--key", "/nonexistent.pem", t.TempDir()}, &out, &errb); code != 2 {
		t.Errorf("unreadable key: %d", code)
	}
}
