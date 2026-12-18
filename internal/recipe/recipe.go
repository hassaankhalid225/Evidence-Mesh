// Package recipe loads and validates collection recipe documents (PRD F-REC-02, FR-REC-01): a
// versioned YAML (or JSON) file that declares one collection method under test with every
// parameter the PRD names: provider, evidence type, official endpoint, scope (containers), date
// range, query, page size, ID type and expected settle time. A recipe document becomes the
// provider.Recipe that the signed plan embeds; its canonical hash (Hash) is the plan's and
// manifest's "recipe" fingerprint component, so a changed parameter shows as our change in drift
// attribution.
//
// The format mirrors the fixture language (apiVersion evidencemesh.io/v1, kind, metadata, spec)
// and is described by the JSON Schema recipe-v1.schema.json (Schema). Parse is strict in the same
// way the fixture loader is: unknown keys, YAML anchors, aliases, custom tags, floats, nulls,
// duplicate keys and multiple documents are refused, so what a reviewer reads in the file is what
// runs. Validate then checks the document against the provider's declared collection methods
// (provider.MethodSpec), its endpoint allow-list (PRD FR-REC-02) and its seed settle window.
//
// The built-in recipes (Builtin) are committed files under builtin/, embedded in the binary;
// builtin_test.go pins each one's canonical hash.
package recipe

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/gmail"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/m365"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/slack"
)

// Document format identifiers.
const (
	APIVersion = "evidencemesh.io/v1"
	Kind       = "Recipe"
)

// Document is one recipe file.
type Document struct {
	APIVersion string   `yaml:"apiVersion" json:"apiVersion"`
	Kind       string   `yaml:"kind" json:"kind"`
	Metadata   Metadata `yaml:"metadata" json:"metadata"`
	Spec       Spec     `yaml:"spec" json:"spec"`
}

// Metadata names the recipe. Name becomes provider.Recipe.Name, which is part of a drift stream's
// identity (provider/evidenceType/fixture/recipe), so several documents may share a name when
// they declare different evidence types (the simulator's sim-list-all exists for mail, chat and
// files).
type Metadata struct {
	Name        string `yaml:"name" json:"name"`
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
}

// Spec holds the parameters of PRD FR-REC-01. Required keys are pointers so that a missing key is
// told apart from a zero value.
type Spec struct {
	Provider        string              `yaml:"provider" json:"provider"`
	EvidenceType    string              `yaml:"evidenceType" json:"evidenceType"`
	Method          string              `yaml:"method" json:"method"`
	Endpoint        string              `yaml:"endpoint" json:"endpoint"`
	Containers      []string            `yaml:"containers,omitempty" json:"containers,omitempty"`
	DateRange       *provider.DateRange `yaml:"dateRange,omitempty" json:"dateRange,omitempty"`
	Query           string              `yaml:"query,omitempty" json:"query,omitempty"`
	PageSize        *int                `yaml:"pageSize" json:"pageSize"`
	IDType          string              `yaml:"idType" json:"idType"`
	SettleMillis    *int64              `yaml:"settleMillis" json:"settleMillis"`
	IncludeDeleted  *bool               `yaml:"includeDeleted" json:"includeDeleted"`
	IncludeHistory  *bool               `yaml:"includeHistory" json:"includeHistory"`
	DownloadContent *bool               `yaml:"downloadContent" json:"downloadContent"`
}

// ProviderInfo is what Validate checks a recipe against for one provider.
type ProviderInfo struct {
	Methods   []provider.MethodSpec
	Endpoints provider.AllowList
	// Settle is the provider's seed settle window (nil: none declared).
	Settle *provider.SeedSettle
}

// Providers returns the providers recipes can name, by name.
func Providers() map[string]ProviderInfo {
	settle := func(s provider.SeedSettle) *provider.SeedSettle { return &s }
	return map[string]ProviderInfo{
		"sim":      {Methods: sim.Methods(), Endpoints: sim.Endpoints(), Settle: settle(sim.SeedSettle)},
		m365.Name:  {Methods: m365.Methods(), Endpoints: m365.Endpoints(), Settle: settle(m365.SeedSettle)},
		gmail.Name: {Methods: gmail.Methods(), Endpoints: gmail.Endpoints(), Settle: settle(gmail.SeedSettle)},
		slack.Name: {Methods: slack.Methods(), Endpoints: slack.Endpoints(), Settle: settle(slack.SeedSettle)},
	}
}

var (
	nameRE      = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	typeRE      = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	endpointRE  = regexp.MustCompile(`^[A-Z]+ /\S*$`)
	errMultiDoc = errors.New("recipe: more than one YAML document in one file is not allowed")
)

// Parse strictly decodes one recipe document (YAML, or JSON, which is YAML) and validates it
// (Validate).
func Parse(b []byte) (*Document, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(b, &root); err != nil {
		return nil, fmt.Errorf("recipe: %w", err)
	}
	if err := checkPlain(&root); err != nil {
		return nil, err
	}
	if len(root.Content) == 1 {
		if err := checkTypes(root.Content[0], reflect.TypeOf(Document{}), ""); err != nil {
			return nil, err
		}
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	var d Document
	if err := dec.Decode(&d); err != nil {
		return nil, fmt.Errorf("recipe: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err == nil || !errors.Is(err, io.EOF) {
		return nil, errMultiDoc
	}
	if err := Validate(&d); err != nil {
		return nil, err
	}
	return &d, nil
}

// LoadFile reads and parses one recipe file.
func LoadFile(path string) (*Document, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("recipe: read %s: %w", path, err)
	}
	d, err := Parse(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return d, nil
}

// checkPlain refuses YAML features a recipe never needs: anchors, aliases, custom tags, floats
// (the canonical JSON of a plan has integers only) and nulls.
func checkPlain(n *yaml.Node) error {
	switch {
	case n.Kind == yaml.AliasNode || n.Anchor != "":
		return fmt.Errorf("recipe: line %d: YAML anchors and aliases are not allowed", n.Line)
	case n.Tag != "" && !strings.HasPrefix(n.Tag, "!!"):
		return fmt.Errorf("recipe: line %d: custom tag %q not allowed", n.Line, n.Tag)
	case n.Kind == yaml.ScalarNode && n.Tag == "!!float":
		return fmt.Errorf("recipe: line %d: float %q not allowed (quote it if it is text)", n.Line, n.Value)
	case n.Kind == yaml.ScalarNode && n.Tag == "!!null":
		return fmt.Errorf("recipe: line %d: empty value (null); leave the key out or give a value", n.Line)
	}
	for _, c := range n.Content {
		if err := checkPlain(c); err != nil {
			return err
		}
	}
	return nil
}

// checkTypes refuses a scalar of the wrong YAML type for its key (yaml.v3 would decode `name: 123`
// into a string field as "123", and an unquoted 2026-01-01 as a time), so that a value means what
// its YAML type says, as the JSON Schema requires. Duplicate keys are refused too.
func checkTypes(n *yaml.Node, t reflect.Type, path string) error {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	want := map[reflect.Kind]string{reflect.String: "!!str", reflect.Int: "!!int", reflect.Int64: "!!int", reflect.Bool: "!!bool"}
	switch t.Kind() {
	case reflect.String, reflect.Int, reflect.Int64, reflect.Bool:
		if n.Kind != yaml.ScalarNode || n.Tag != want[t.Kind()] {
			return fmt.Errorf("recipe: line %d: %s: %s %q where %s is expected", n.Line, path, strings.TrimPrefix(n.Tag, "!!"), n.Value, strings.TrimPrefix(want[t.Kind()], "!!"))
		}
	case reflect.Slice:
		if n.Kind != yaml.SequenceNode {
			return fmt.Errorf("recipe: line %d: %s: a list is expected", n.Line, path)
		}
		for i, c := range n.Content {
			if err := checkTypes(c, t.Elem(), fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	case reflect.Struct:
		if n.Kind != yaml.MappingNode {
			return fmt.Errorf("recipe: line %d: %s: a mapping is expected", n.Line, path)
		}
		seen := map[string]bool{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			key := n.Content[i].Value
			if seen[key] {
				return fmt.Errorf("recipe: line %d: duplicate key %q", n.Content[i].Line, key)
			}
			seen[key] = true
			f, ok := field(t, key)
			if !ok {
				continue // the strict decoder reports unknown keys
			}
			p := key
			if path != "" {
				p = path + "." + key
			}
			if err := checkTypes(n.Content[i+1], f.Type, p); err != nil {
				return err
			}
		}
	}
	return nil
}

func field(t reflect.Type, key string) (reflect.StructField, bool) {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if name, _, _ := strings.Cut(f.Tag.Get("yaml"), ","); name == key {
			return f, true
		}
	}
	return reflect.StructField{}, false
}

// Validate checks a decoded document: the format identifiers, a name, every required key, the
// shape of each value, and the recipe against its provider (provider.CheckRecipe with the
// endpoint, ID type and settle time required): the method is one the provider declares, the
// endpoint is the one the method reads and is a collect entry of the provider's allow-list, the ID
// type is the method's, the page size is within the documented bound, the settle time is the
// provider's seed settle window, and no query or date range is set (no method supports one yet).
func Validate(d *Document) error {
	var why []string
	bad := func(f string, a ...any) { why = append(why, fmt.Sprintf(f, a...)) }
	if d.APIVersion != APIVersion {
		bad("apiVersion must be %q", APIVersion)
	}
	if d.Kind != Kind {
		bad("kind must be %q", Kind)
	}
	if !nameRE.MatchString(d.Metadata.Name) {
		bad("metadata.name %q must be lower-case letters, digits and '-' (at most 63)", d.Metadata.Name)
	}
	s := d.Spec
	if !typeRE.MatchString(s.EvidenceType) {
		bad("spec.evidenceType %q must be a lower-case word", s.EvidenceType)
	}
	if !endpointRE.MatchString(s.Endpoint) {
		bad("spec.endpoint %q must be \"<HTTP method> <path template>\"", s.Endpoint)
	}
	if s.IDType == "" {
		bad("spec.idType is required")
	}
	for _, req := range []struct {
		name string
		set  bool
	}{{"pageSize", s.PageSize != nil}, {"settleMillis", s.SettleMillis != nil}, {"includeDeleted", s.IncludeDeleted != nil},
		{"includeHistory", s.IncludeHistory != nil}, {"downloadContent", s.DownloadContent != nil}} {
		if !req.set {
			bad("spec.%s is required", req.name)
		}
	}
	seen := map[string]bool{}
	for _, c := range s.Containers {
		if !nameRE.MatchString(c) || seen[c] {
			bad("spec.containers: %q must be a unique fixture container key", c)
		}
		seen[c] = true
	}
	if r := s.DateRange; r != nil {
		for _, t := range []string{r.From, r.To} {
			if _, err := time.Parse(time.RFC3339, t); t != "" && (err != nil || !strings.HasSuffix(t, "Z")) {
				bad("spec.dateRange: %q must be an RFC 3339 UTC time", t)
			}
		}
		if r.From == "" && r.To == "" {
			bad("spec.dateRange: give from, to or both (leave dateRange out for no restriction)")
		}
	}
	p, ok := Providers()[s.Provider]
	if !ok {
		bad("spec.provider %q is not a provider of this build (%s)", s.Provider, strings.Join(providerNames(), ", "))
	}
	if len(why) > 0 {
		return fmt.Errorf("recipe %q: %s", d.Metadata.Name, strings.Join(why, "; "))
	}
	if !OnAllowList(p.Endpoints, s.Endpoint) {
		return fmt.Errorf("recipe %q: spec.endpoint %q is not a collect endpoint of the %s allow-list (PRD FR-REC-02)", d.Metadata.Name, s.Endpoint, s.Provider)
	}
	if err := provider.CheckRecipe(d.Recipe(), p.Methods, p.Settle); err != nil {
		return err
	}
	// A provider with a settle window must have it declared, not left at 0.
	if p.Settle != nil && *s.SettleMillis != p.Settle.WindowMillis {
		return fmt.Errorf("recipe %q: spec.settleMillis %d is not the %s seed settle window (%d ms)", d.Metadata.Name, *s.SettleMillis, s.Provider, p.Settle.WindowMillis)
	}
	return nil
}

// OnAllowList reports whether endpoint ("<HTTP method> <path template>") is, verbatim, a collect
// entry of the allow-list a.
func OnAllowList(a provider.AllowList, endpoint string) bool {
	for _, e := range a.Endpoints {
		if e.Role == provider.RoleCollect && e.Method+" "+e.Path == endpoint {
			return true
		}
	}
	return false
}

func providerNames() []string {
	var out []string
	for n := range Providers() {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Recipe is the provider.Recipe the document declares, as the plan embeds it. Containers are kept
// in file order (the collectors sort them); an empty list means every container of the fixture set.
func (d *Document) Recipe() provider.Recipe {
	s := d.Spec
	r := provider.Recipe{Name: d.Metadata.Name, Provider: s.Provider, EvidenceType: s.EvidenceType, Method: s.Method,
		Endpoint: s.Endpoint, IDType: s.IDType, Query: s.Query}
	if len(s.Containers) > 0 {
		r.Containers = append([]string(nil), s.Containers...)
	}
	if s.DateRange != nil {
		dr := *s.DateRange
		r.DateRange = &dr
	}
	if s.PageSize != nil {
		r.PageSize = *s.PageSize
	}
	if s.SettleMillis != nil {
		r.SettleMillis = *s.SettleMillis
	}
	r.IncludeDeleted = s.IncludeDeleted != nil && *s.IncludeDeleted
	r.IncludeHistory = s.IncludeHistory != nil && *s.IncludeHistory
	r.DownloadContent = s.DownloadContent != nil && *s.DownloadContent
	return r
}

// Hash is the hex SHA-256 of the canonical JSON (RFC 8785, internal/canon) of a recipe: the value
// of the "recipe" component of a run's configuration fingerprint (EVIDENCE_PACK_SPEC §6).
func Hash(r provider.Recipe) (string, error) {
	b, err := canon.Marshal(r)
	if err != nil {
		return "", err
	}
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:]), nil
}

//go:embed builtin/*.yaml
var builtinFS embed.FS

// BuiltinFile is one committed built-in recipe document.
type BuiltinFile struct {
	File     string // file name under internal/recipe/builtin
	Document *Document
}

// Builtin parses every built-in recipe file, sorted by file name. A built-in file that does not
// validate is a build defect, reported as an error.
func Builtin() ([]BuiltinFile, error) {
	names, err := fs.Glob(builtinFS, "builtin/*.yaml")
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	var out []BuiltinFile
	for _, n := range names {
		b, err := builtinFS.ReadFile(n)
		if err != nil {
			return nil, err
		}
		d, err := Parse(b)
		if err != nil {
			return nil, fmt.Errorf("built-in %s: %w", n, err)
		}
		out = append(out, BuiltinFile{File: strings.TrimPrefix(n, "builtin/"), Document: d})
	}
	return out, nil
}

// BuiltinFileBytes returns the bytes of a built-in recipe file (as Builtin names it).
func BuiltinFileBytes(file string) ([]byte, error) { return builtinFS.ReadFile("builtin/" + file) }

// Lookup returns the built-in recipe of provider p called name for evidence type evidenceType.
func Lookup(p, name, evidenceType string) (provider.Recipe, error) {
	bs, err := Builtin()
	if err != nil {
		return provider.Recipe{}, err
	}
	for _, b := range bs {
		r := b.Document.Recipe()
		if r.Provider == p && r.Name == name && r.EvidenceType == evidenceType {
			return r, nil
		}
	}
	return provider.Recipe{}, fmt.Errorf("recipe: no built-in recipe %s/%s for evidence type %q", p, name, evidenceType)
}

// SchemaURI is the $id of the recipe v1 JSON Schema.
const SchemaURI = "https://evidencemesh.io/schemas/recipe/v1"

//go:embed recipe-v1.schema.json
var schemaJSON []byte

// Schema returns the JSON Schema (draft 2020-12) of recipe documents, for editors and other tools
// (`emctl recipes schema`). A file the schema refuses is also refused by Parse, which checks more
// (the provider's methods, allow-list and settle window); schema_test.go keeps the two in step.
func Schema() []byte { return bytes.Clone(schemaJSON) }
