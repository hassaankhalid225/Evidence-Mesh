package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/apitoken"
)

func TestOrgsCheckCommand(t *testing.T) {
	dir := t.TempDir()
	for _, id := range []string{"acme", "beta"} {
		if err := os.MkdirAll(filepath.Join(dir, id, "store"), 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := apitoken.Add(filepath.Join(dir, id, "tokens.jsonl"), id+"-ci", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	good := write("orgs.json", `{"version":1,"organisations":[
	  {"id":"acme","name":"Acme","store":"acme/store","apiTokens":"acme/tokens.jsonl","watchDir":"acme/watch"},
	  {"id":"beta","name":"Beta","store":"beta/store","apiTokens":"beta/tokens.jsonl"}]}`)
	code, out, e := runCLI("orgs", "check", "--config", good)
	if code != 0 || !strings.Contains(out, "2 organisation(s): OK") || !strings.Contains(out, "acme") || !strings.Contains(out, "Beta") {
		t.Fatalf("good: %d %q %q", code, out, e)
	}
	// The same token file under two names (a hard link) is refused, and so is a token line copied.
	if err := os.Link(filepath.Join(dir, "acme", "tokens.jsonl"), filepath.Join(dir, "linked.jsonl")); err != nil {
		t.Fatal(err)
	}
	linked := write("linked.json", `{"version":1,"organisations":[
	  {"id":"acme","name":"Acme","store":"acme/store","apiTokens":"acme/tokens.jsonl"},
	  {"id":"beta","name":"Beta","store":"beta/store","apiTokens":"linked.jsonl"}]}`)
	if code, _, e := runCLI("orgs", "check", "--config", linked); code != 1 || !strings.Contains(e, "same file") {
		t.Fatalf("linked: %d %q", code, e)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "acme", "tokens.jsonl")) // #nosec G304 -- test temp dir
	write("copied.jsonl", string(b))
	copied := write("copied.json", `{"version":1,"organisations":[
	  {"id":"acme","name":"Acme","store":"acme/store","apiTokens":"acme/tokens.jsonl"},
	  {"id":"beta","name":"Beta","store":"beta/store","apiTokens":"copied.jsonl"}]}`)
	if code, _, e := runCLI("orgs", "check", "--config", copied); code != 1 || !strings.Contains(e, "belongs to one organisation") {
		t.Fatalf("copied: %d %q", code, e)
	}
	for _, args := range [][]string{{"orgs"}, {"orgs", "list"}, {"orgs", "check"}, {"orgs", "check", "--config", good, "x"}} {
		if code, _, _ := runCLI(args...); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
}
