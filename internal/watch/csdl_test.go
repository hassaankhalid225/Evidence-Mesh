package watch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A synthetic CSDL document in the shape of an OData $metadata (not a copy of any provider's).
const csdlV1 = `<?xml version="1.0" encoding="utf-8"?><edmx:Edmx Version="4.0" xmlns:edmx="http://docs.oasis-open.org/odata/ns/edmx"><edmx:DataServices>
<Schema Namespace="example.api" xmlns="http://docs.oasis-open.org/odata/ns/edm">
 <EnumType Name="importance"><Member Name="low" Value="0" /><Member Name="high" Value="1" /></EnumType>
 <EntityType Name="message" OpenType="true"><Key><PropertyRef Name="id" /></Key>
  <Property Name="id" Type="Edm.String" Nullable="false" />
  <Property Name="subject" Type="Edm.String" />
  <Property Name="size" Type="Edm.Int32" />
  <NavigationProperty Name="attachments" Type="Collection(example.api.attachment)" ContainsTarget="true" />
 </EntityType>
 <EntityType Name="attachment"><Property Name="name" Type="Edm.String" /></EntityType>
 <Function Name="delta" IsBound="true"><Parameter Name="bindingParameter" Type="Collection(example.api.message)" /><ReturnType Type="Collection(example.api.message)" /></Function>
 <Function Name="delta" IsBound="true"><Parameter Name="bindingParameter" Type="Collection(example.api.attachment)" /><ReturnType Type="Collection(example.api.attachment)" /></Function>
 <Annotations Target="example.api.message/attachments">
  <Annotation Term="Org.OData.Core.V1.Description" String="Attachments of the message." />
  <Annotation Term="Org.OData.Core.V1.Permissions"><Collection><String>Read</String><String>Write</String></Collection></Annotation>
 </Annotations>
</Schema></edmx:DataServices></edmx:Edmx>`

func TestFlattenCSDLPaths(t *testing.T) {
	f, err := FlattenCSDL([]byte(csdlV1))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"Schema[example.api].EnumType[importance].Member[high].@Value":                                                                         "1",
		"Schema[example.api].EntityType[message].@OpenType":                                                                                    "true",
		"Schema[example.api].EntityType[message].Key.PropertyRef[id]":                                                                          "",
		"Schema[example.api].EntityType[message].Property[id].@Nullable":                                                                       "false",
		"Schema[example.api].EntityType[message].NavigationProperty[attachments].@Type":                                                        "Collection(example.api.attachment)",
		"Schema[example.api].Function[delta(Collection(example.api.message))].ReturnType.@Type":                                                "Collection(example.api.message)",
		"Schema[example.api].Function[delta(Collection(example.api.attachment))].ReturnType.@Type":                                             "Collection(example.api.attachment)",
		"Schema[example.api].Annotations[example.api.message/attachments].Annotation[Org.OData.Core.V1.Description].@String":                   "Attachments of the message.",
		"Schema[example.api].Annotations[example.api.message/attachments].Annotation[Org.OData.Core.V1.Permissions].Collection.String.#text":   "Read",
		"Schema[example.api].Annotations[example.api.message/attachments].Annotation[Org.OData.Core.V1.Permissions].Collection.String#2.#text": "Write",
	}
	for k, v := range want {
		if got, ok := f[k]; !ok || got != v {
			t.Errorf("%s = %q (present %v), want %q", k, got, ok, v)
		}
	}
	for k := range f {
		if strings.Contains(k, "Edmx") || strings.Contains(k, "DataServices") || strings.Contains(k, "xmlns") {
			t.Errorf("wrapper or namespace in path %s", k)
		}
	}

	// Reordering declarations and attributes changes nothing.
	reordered := strings.Replace(csdlV1, `<Property Name="subject" Type="Edm.String" />
  <Property Name="size" Type="Edm.Int32" />`, `<Property Name="size" Type="Edm.Int32" />
  <Property Type="Edm.String" Name="subject" />`, 1)
	g, err := FlattenCSDL([]byte(reordered))
	if err != nil || len(DiffSpecs(f, g)) != 0 {
		t.Errorf("reorder gave diffs: %v %+v", err, DiffSpecs(f, g))
	}
}

func TestFlattenCSDLRefuses(t *testing.T) {
	for name, doc := range map[string]string{
		"dtd":      `<?xml version="1.0"?><!DOCTYPE x [<!ENTITY e SYSTEM "file:///etc/passwd">]><edmx:Edmx xmlns:edmx="x"/>`,
		"not xml":  `{"a":1}`,
		"not csdl": `<rss><channel/></rss>`,
		"broken":   `<edmx:Edmx xmlns:edmx="x"><Schema></edmx:Edmx>`,
	} {
		if _, err := FlattenCSDL([]byte(doc)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestCSDLCandidates(t *testing.T) {
	base, _ := FlattenCSDL([]byte(csdlV1))
	cases := []struct{ name, from, to, want string }{
		{"enum", `<Member Name="high" Value="1" />`, `<Member Name="high" Value="1" /><Member Name="urgent" Value="2" />`, "enum value added: Schema[example.api].EnumType[importance].Member[urgent].@Value"},
		{"type", `<Property Name="size" Type="Edm.Int32" />`, `<Property Name="size" Type="Edm.Int64" />`, "property type changed: Schema[example.api].EntityType[message].Property[size].@Type"},
		{"removed", `<Property Name="subject" Type="Edm.String" />`, ``, "property removed: Schema[example.api].EntityType[message].Property[subject].@Type"},
		{"nullable", `<Property Name="subject" Type="Edm.String" />`, `<Property Name="subject" Type="Edm.String" Nullable="false" />`, "nullability changed: Schema[example.api].EntityType[message].Property[subject].@Nullable"},
		{"deprecation", `<Annotation Term="Org.OData.Core.V1.Description" String="Attachments of the message." />`,
			`<Annotation Term="Org.OData.Core.V1.Description" String="Attachments of the message." /><Annotation Term="Org.OData.Core.V1.Revisions"><Collection><Record><PropertyValue Property="Kind"><EnumMember>Org.OData.Core.V1.RevisionKind/Deprecated</EnumMember></PropertyValue></Record></Collection></Annotation>`,
			"deprecation: Schema[example.api].Annotations[example.api.message/attachments].Annotation[Org.OData.Core.V1.Revisions].Collection.Record.PropertyValue[Kind].EnumMember.#text"},
		{"capability", `<Annotation Term="Org.OData.Core.V1.Description" String="Attachments of the message." />`,
			`<Annotation Term="Org.OData.Core.V1.Description" String="Attachments of the message." /><Annotation Term="Org.OData.Capabilities.V1.TopSupported" Bool="false" />`,
			"query capability changed: Schema[example.api].Annotations[example.api.message/attachments].Annotation[Org.OData.Capabilities.V1.TopSupported].@Bool"},
		{"limit text", `String="Attachments of the message."`, `String="Attachments of the message; at most 250 are returned."`,
			"description text about a limit changed: Schema[example.api].Annotations[example.api.message/attachments].Annotation[Org.OData.Core.V1.Description].@String"},
	}
	for _, c := range cases {
		doc := strings.Replace(csdlV1, c.from, c.to, 1)
		if doc == csdlV1 {
			t.Fatalf("%s: replacement did nothing", c.name)
		}
		next, err := FlattenCSDL([]byte(doc))
		if err != nil {
			t.Fatal(err)
		}
		got := Candidates(DiffSpecs(base, next))
		if len(got) == 0 || got[0] != c.want {
			t.Errorf("%s: candidates %q, want %q", c.name, got, c.want)
		}
	}
	// Not candidates: a new entity type, an attribute added that no rule covers.
	doc := strings.Replace(csdlV1, `<EntityType Name="attachment">`, `<EntityType Name="draft"><Property Name="x" Type="Edm.String" /></EntityType><EntityType Name="attachment" Abstract="true">`, 1)
	next, _ := FlattenCSDL([]byte(doc))
	if d := DiffSpecs(base, next); len(d) != 2 || len(Candidates(d)) != 0 {
		t.Errorf("non-candidate change: %+v %q", d, Candidates(d))
	}
}

func TestPollCSDLWithFocus(t *testing.T) {
	dir := t.TempDir()
	const u = "https://example.test/$metadata"
	f := &fakeFetcher{docs: map[string]string{u: csdlV1}}
	w := &Watcher{Dir: dir, Fetcher: f}
	src := []Source{{ID: "example-csdl", Providers: []string{"m365"}, Kind: KindCSDL, URL: u, Focus: []string{"EntityType[attachment]"}}}
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	if res, err := w.Poll(ctx, src, now); err != nil || res[0].New != 0 || !res[0].Baseline {
		t.Fatalf("baseline %+v %v", res, err)
	}
	// Two changes: one outside the focus (message.size type), one inside (attachment.name type).
	f.docs[u] = strings.NewReplacer(`<Property Name="size" Type="Edm.Int32" />`, `<Property Name="size" Type="Edm.Int64" />`,
		`<Property Name="name" Type="Edm.String" />`, `<Property Name="name" Type="Edm.Guid" />`).Replace(csdlV1)
	res, err := w.Poll(ctx, src, now.Add(time.Hour))
	if err != nil || res[0].New != 1 || res[0].Candidates != 1 {
		t.Fatalf("change %+v %v", res, err)
	}
	c, _ := LoadChanges(dir)
	got := c[len(c)-1]
	if got.DiffCount != 2 || !strings.Contains(got.Diffs[0].Path, "EntityType[attachment]") || len(got.Candidate) != 1 ||
		!strings.HasPrefix(got.Candidate[0], "property type changed: Schema[example.api].EntityType[attachment]") || !strings.HasSuffix(got.Title, "2 change(s) in the API description, 1 in focus") {
		t.Errorf("focused change %+v", got)
	}
	// An unparseable document is an error for that source, and the stored copy stays.
	f.docs[u] = "<html>maintenance</html>"
	if res, _ := w.Poll(ctx, src, now.Add(2*time.Hour)); !strings.Contains(res[0].Err, "not a CSDL document") {
		t.Errorf("bad document %+v", res)
	}
}

func TestLoadSourcesFocus(t *testing.T) {
	for name, src := range map[string]string{
		"feed focus":  "    - {id: a, providers: [m365], kind: feed, url: \"https://x.test/rss\", focus: [x]}\n",
		"empty focus": "    - {id: a, providers: [m365], kind: csdl, url: \"https://x.test/m\", focus: [\" \"]}\n",
	} {
		if _, err := LoadSources(writeSources(t, src)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	s, err := LoadSources(writeSources(t, "    - {id: a, providers: [m365], kind: csdl, url: \"https://x.test/m\", focus: [\"EntityType[message]\"]}\n"))
	if err != nil || s[0].Kind != KindCSDL || s[0].Focus[0] != "EntityType[message]" {
		t.Errorf("csdl source: %+v %v", s, err)
	}
}

func writeSources(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "s.yaml")
	if err := os.WriteFile(p, []byte("apiVersion: evidencemesh.io/v1\nkind: WatchSources\nspec:\n  sources:\n"+body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}
