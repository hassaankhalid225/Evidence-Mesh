package orgs

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/apitoken"
	"github.com/hassaankhalid225/evidence-mesh/internal/grant"
)

func TestParseValid(t *testing.T) {
	base := filepath.FromSlash("/srv/em")
	list, err := Parse([]byte(`{"version":1,"organisations":[
	  {"id":"acme","name":"Acme Forensics","store":"acme/store","apiTokens":"acme/tokens.jsonl","roles":"/etc/em/acme-roles.json",
	   "auditorGrants":"acme/grants.jsonl","watchDir":"acme/watch","keys":["shared/root.pub.pem"],"tsaRoots":["shared/tsa.pem"],"keyHistory":"acme/history.jsonl",
	   "auditLog":"acme/audit.jsonl"},
	  {"id":"b-2","name":"Beta","store":"beta/store","apiTokens":"beta/tokens.jsonl","keys":["shared/root.pub.pem"]}]}`), base)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != "acme" || list[1].ID != "b-2" {
		t.Fatalf("%+v", list)
	}
	a := list[0]
	if a.Store != filepath.Join(base, "acme", "store") || a.Roles != filepath.FromSlash("/etc/em/acme-roles.json") ||
		a.Keys[0] != filepath.Join(base, "shared", "root.pub.pem") || a.KeyHistory != filepath.Join(base, "acme", "history.jsonl") ||
		a.AuditLog != filepath.Join(base, "acme", "audit.jsonl") {
		t.Fatalf("paths not resolved: %+v", a)
	}
	if list[1].Roles != "" || list[1].WatchDir != "" || list[1].AuditLog != "" {
		t.Fatalf("empty optional fields must stay empty: %+v", list[1])
	}
}

func TestParseRefusals(t *testing.T) {
	org := func(id, name, store, extra string) string {
		return `{"id":"` + id + `","name":"` + name + `","store":"` + store + `","apiTokens":"` + id + `.jsonl"` + extra + `}`
	}
	file := func(orgs ...string) string {
		return `{"version":1,"organisations":[` + strings.Join(orgs, ",") + `]}`
	}
	for name, tc := range map[string]struct{ in, want string }{
		"not JSON":            {`{`, "malformed"},
		"unknown field":       {`{"version":1,"organisations":[],"extra":1}`, "malformed"},
		"unknown org field":   {file(org("a", "A", "a", `,"tenant":"x"`)), "malformed"},
		"trailing data":       {file(org("a", "A", "a", "")) + `{}`, "trailing data"},
		"version":             {`{"version":2,"organisations":[]}`, "version must be 1"},
		"no organisations":    {`{"version":1,"organisations":[]}`, "at least one"},
		"bad id upper":        {file(org("Acme", "A", "a", "")), "id"},
		"bad id slash":        {file(org("a/b", "A", "a", "")), "id"},
		"bad id dots":         {file(org("..", "A", "a", "")), "id"},
		"empty id":            {file(org("", "A", "a", "")), "id"},
		"duplicate id":        {file(org("a", "A", "a", ""), `{"id":"a","name":"B","store":"b","apiTokens":"b.jsonl"}`), "listed twice"},
		"no name":             {file(org("a", "", "a", "")), "name is required"},
		"name with spaces":    {file(org("a", " A", "a", "")), "name is required"},
		"name control char":   {file(org("a", `A\u0007`, "a", "")), "not printable"},
		"duplicate name":      {file(org("a", "Same", "a", ""), org("b", "Same", "b", "")), "name"},
		"no store":            {file(org("a", "A", "", "")), "store is required"},
		"no credential":       {file(`{"id":"a","name":"A","store":"a"}`), "nobody could reach"},
		"shared store":        {file(org("a", "A", "s", ""), org("b", "B", "s", "")), "already"},
		"shared store spelt":  {file(org("a", "A", "s", ""), org("b", "B", "x/../s", "")), "already"},
		"shared tokens":       {file(org("a", "A", "a", ""), `{"id":"b","name":"B","store":"b","apiTokens":"a.jsonl"}`), "already"},
		"shared roles":        {file(org("a", "A", "a", `,"roles":"r.json"`), org("b", "B", "b", `,"roles":"r.json"`)), "already"},
		"shared grants":       {file(org("a", "A", "a", `,"auditorGrants":"g"`), org("b", "B", "b", `,"auditorGrants":"g"`)), "already"},
		"shared watch":        {file(org("a", "A", "a", `,"watchDir":"w"`), org("b", "B", "b", `,"watchDir":"w"`)), "already"},
		"shared history":      {file(org("a", "A", "a", `,"keyHistory":"h"`), org("b", "B", "b", `,"keyHistory":"h"`)), "already"},
		"shared audit log":    {file(org("a", "A", "a", `,"auditLog":"l"`), org("b", "B", "b", `,"auditLog":"x/../l"`)), "already"},
		"audit log is tokens": {file(org("a", "A", "a", `,"auditLog":"b.jsonl"`), org("b", "B", "b", "")), "already"},
		"store is a file":     {file(org("a", "A", "a", ""), org("b", "B", "b", `,"roles":"a"`)), "already"},
		"store in store":      {file(org("a", "A", "a", ""), org("b", "B", "a/inner", "")), "lies inside"},
		"watch in store":      {file(org("a", "A", "a", ""), org("b", "B", "b", `,"watchDir":"a/watch"`)), "lies inside"},
		"store in watch":      {file(org("a", "A", "a", `,"watchDir":"w"`), org("b", "B", "w/store", "")), "lies inside"},
		"empty key path":      {file(org("a", "A", "a", `,"keys":[""]`)), "empty path"},
		"empty tsa path":      {file(org("a", "A", "a", `,"tsaRoots":[""]`)), "empty path"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(tc.in), "/srv")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err %v, want %q", err, tc.want)
			}
		})
	}
	big := make([]byte, MaxFileBytes+1)
	if _, err := Parse(big, "/"); err == nil || !strings.Contains(err.Error(), "larger") {
		t.Fatalf("oversized file: %v", err)
	}
}

func TestLoadChecksFilesOnDisk(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"a", "b"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write("a.jsonl", "")
	good := write("orgs.json", `{"version":1,"organisations":[
	  {"id":"a","name":"A","store":"a","apiTokens":"a.jsonl"},{"id":"b","name":"B","store":"b","apiTokens":"b.jsonl"}]}`)
	list, err := Load(good)
	if err != nil {
		t.Fatal(err)
	}
	if list[0].Store != filepath.Join(dir, "a") {
		t.Fatalf("store %s not resolved against the file's directory", list[0].Store)
	}

	// The same token file under another name (a hard link) is refused.
	if err := os.Link(filepath.Join(dir, "a.jsonl"), filepath.Join(dir, "b.jsonl")); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(good); err == nil || !strings.Contains(err.Error(), "same file") {
		t.Fatalf("hard-linked token file: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, "b.jsonl")); err != nil {
		t.Fatal(err)
	}

	// A store that is a symbolic link to another organisation's store is refused.
	if err := os.Symlink(filepath.Join(dir, "a"), filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	alias := write("alias.json", `{"version":1,"organisations":[
	  {"id":"a","name":"A","store":"a","apiTokens":"a.jsonl"},{"id":"b","name":"B","store":"alias","apiTokens":"b.jsonl"}]}`)
	if _, err := Load(alias); err == nil || !strings.Contains(err.Error(), "same file") {
		t.Fatalf("symlinked store: %v", err)
	}
	// A symbolic link that puts one store inside another is refused too.
	if err := os.Symlink(filepath.Join(dir, "a"), filepath.Join(dir, "b", "link")); err != nil {
		t.Fatal(err)
	}
	inner := write("inner.json", `{"version":1,"organisations":[
	  {"id":"a","name":"A","store":"a","apiTokens":"a.jsonl"},{"id":"b","name":"B","store":"b/link/sub","apiTokens":"b.jsonl"}]}`)
	if err := os.MkdirAll(filepath.Join(dir, "a", "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(inner); err == nil || !strings.Contains(err.Error(), "inside") {
		t.Fatalf("store inside another through a link: %v", err)
	}

	missing := write("missing.json", `{"version":1,"organisations":[{"id":"a","name":"A","store":"nope","apiTokens":"a.jsonl"}]}`)
	if _, err := Load(missing); err == nil || !strings.Contains(err.Error(), "store") {
		t.Fatalf("missing store: %v", err)
	}
	notDir := write("notdir.json", `{"version":1,"organisations":[{"id":"a","name":"A","store":"a.jsonl","apiTokens":"x.jsonl"}]}`)
	if _, err := Load(notDir); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("store is a file: %v", err)
	}
	if _, err := Load(filepath.Join(dir, "absent.json")); err == nil {
		t.Fatal("missing file accepted")
	}
}

func TestCheckCredentials(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	file := func(name string) string { return filepath.Join(dir, name) }
	if _, err := apitoken.Add(file("a-tokens"), "a-ci", now); err != nil {
		t.Fatal(err)
	}
	if _, err := apitoken.Add(file("b-tokens"), "b-ci", now); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file("a-roles"), []byte(`{"version":1,"people":[{"subject":"s","role":"Owner"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := grant.Add(file("a-grants"), grant.Request{Name: "g", Token: true, Runs: []string{"run_0123456789abcdef0123456789abcdef"},
		Now: now, Expires: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := grant.Add(file("a-grants"), grant.Request{Name: "p", Subject: "s", Runs: []string{"run_0123456789abcdef0123456789abcdef"},
		Now: now, Expires: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	list := []Organisation{
		{ID: "a", APITokens: file("a-tokens"), Roles: file("a-roles"), AuditorGrants: file("a-grants")},
		{ID: "b", APITokens: file("b-tokens")},
	}
	got, err := CheckCredentials(list)
	if err != nil {
		t.Fatal(err)
	}
	want := []Summary{{ID: "a", Tokens: 1, People: 1, Grants: 2, GrantTokens: 1, HasTokens: true, HasRoles: true, HasGrants: true},
		{ID: "b", Tokens: 1, HasTokens: true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	// The same token line in both organisations' files is refused; so is the same grant token.
	copyFile := func(from, to string) {
		b, err := os.ReadFile(file(from))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file(to), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	copyFile("a-tokens", "dup-tokens")
	copyFile("a-grants", "dup-grants")
	for name, l := range map[string][]Organisation{
		"token": {list[0], {ID: "b", APITokens: file("dup-tokens")}},
		"grant": {list[0], {ID: "b", AuditorGrants: file("dup-grants")}},
	} {
		if _, err := CheckCredentials(l); err == nil || !strings.Contains(err.Error(), "belongs to one organisation") {
			t.Errorf("%s in two organisations: %v", name, err)
		}
	}
	// A malformed or missing file is an error naming the organisation.
	if err := os.WriteFile(file("bad"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, l := range [][]Organisation{{{ID: "z", APITokens: file("bad")}}, {{ID: "z", Roles: file("bad")}}, {{ID: "z", AuditorGrants: file("bad")}},
		{{ID: "z", APITokens: file("missing")}}} {
		if _, err := CheckCredentials(l); err == nil || !strings.Contains(err.Error(), `"z"`) {
			t.Errorf("%+v: %v", l, err)
		}
	}
}
