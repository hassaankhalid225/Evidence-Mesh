// Command sbom writes a CycloneDX 1.6 JSON software bill of materials for one Go binary, from the
// build information the Go toolchain embeds in it (runtime/debug.BuildInfo): the main module,
// every linked module with its version and go.sum hash, the Go version and the build settings.
// It reads the binary, not go.mod, so the SBOM lists what was actually linked.
//
// The output is deterministic: no timestamp and no random serial number, so rebuilding a release
// gives the same SBOM bytes. Used by scripts/release.sh.
//
//	go run ./tools/sbom --version v0.1.0 --commit <sha> path/to/binary > binary.cdx.json
package main

import (
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type property struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type hash struct {
	Alg     string `json:"alg"`
	Content string `json:"content"`
}

type component struct {
	Type       string     `json:"type"`
	BOMRef     string     `json:"bom-ref,omitempty"`
	Name       string     `json:"name"`
	Version    string     `json:"version,omitempty"`
	PURL       string     `json:"purl,omitempty"`
	Hashes     []hash     `json:"hashes,omitempty"`
	Properties []property `json:"properties,omitempty"`
}

type dependency struct {
	Ref       string   `json:"ref"`
	DependsOn []string `json:"dependsOn"`
}

type bom struct {
	BOMFormat   string `json:"bomFormat"`
	SpecVersion string `json:"specVersion"`
	Version     int    `json:"version"`
	Metadata    struct {
		Tools struct {
			Components []component `json:"components"`
		} `json:"tools"`
		Component component `json:"component"`
	} `json:"metadata"`
	Components   []component  `json:"components"`
	Dependencies []dependency `json:"dependencies"`
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "sbom:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("sbom", flag.ContinueOnError)
	version := fs.String("version", "", "release version of the binary")
	commit := fs.String("commit", "", "source commit the binary was built from")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 || *version == "" {
		return errors.New("usage: sbom --version V [--commit SHA] BINARY")
	}
	b, err := build(fs.Arg(0), *version, *commit)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(b)
}

// purl returns the Package URL of a Go module version: type golang, the module path as namespace
// and name, the module version as version (purl-spec, golang type definition, accessed
// 2026-12-15). The spec says namespace and name "shall be lowercased", but Go module paths are
// case-sensitive and the spec predates modules; paths are kept as they are (all of ours are
// lowercase).
func purl(path, version string) string {
	return "pkg:golang/" + path + "@" + version
}

func build(binary, version, commit string) (*bom, error) {
	info, err := buildinfo.ReadFile(binary)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", binary, err)
	}
	f, err := os.Open(filepath.Clean(binary))
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return nil, err
	}

	var b bom
	b.BOMFormat, b.SpecVersion, b.Version = "CycloneDX", "1.6", 1
	b.Metadata.Tools.Components = []component{{Type: "application", Name: "evidencemesh-sbom"}}

	mainRef := purl(info.Main.Path, version) + "#" + strings.TrimPrefix(info.Path, info.Main.Path+"/")
	props := []property{{Name: "evidencemesh:go:version", Value: info.GoVersion}}
	if commit != "" {
		props = append(props, property{Name: "evidencemesh:source:commit", Value: commit})
	}
	settings := append(info.Settings[:0:0], info.Settings...)
	sort.Slice(settings, func(i, j int) bool { return settings[i].Key < settings[j].Key })
	for _, s := range settings {
		props = append(props, property{Name: "evidencemesh:go:build:" + s.Key, Value: s.Value})
	}
	b.Metadata.Component = component{
		Type: "application", BOMRef: mainRef, Name: filepath.Base(info.Path), Version: version, PURL: mainRef,
		Hashes:     []hash{{Alg: "SHA-256", Content: hex.EncodeToString(h.Sum(nil))}},
		Properties: props,
	}

	deps := []string{}
	for _, d := range info.Deps {
		m := d
		if d.Replace != nil {
			m = d.Replace
		}
		ref := purl(m.Path, m.Version)
		c := component{Type: "library", BOMRef: ref, Name: m.Path, Version: m.Version, PURL: ref}
		if m.Sum != "" {
			c.Properties = append(c.Properties, property{Name: "evidencemesh:go:module:sum", Value: m.Sum})
		}
		if d.Replace != nil {
			c.Properties = append(c.Properties, property{Name: "evidencemesh:go:module:replaces", Value: d.Path + "@" + d.Version})
		}
		b.Components = append(b.Components, c)
		deps = append(deps, ref)
	}
	sort.Slice(b.Components, func(i, j int) bool { return b.Components[i].BOMRef < b.Components[j].BOMRef })
	sort.Strings(deps)
	if b.Components == nil {
		b.Components = []component{}
	}
	b.Dependencies = []dependency{{Ref: mainRef, DependsOn: deps}}
	return &b, nil
}
