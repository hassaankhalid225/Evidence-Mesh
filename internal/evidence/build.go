package evidence

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"sync"
)

// BuildRecord identifies the build of the program that sealed a run (PRD FR-EVD-04: "collector
// name/version/build digest" and "SDK/client library versions"). It is read from the Go build
// information embedded in the running binary (runtime/debug.ReadBuildInfo; Go documentation of
// package runtime/debug, types BuildInfo, Module and BuildSetting, `go doc runtime/debug` for
// go1.24.7, accessed 2026-12-16) plus the SHA-256 of the running executable file.
//
// The executable digest is the build digest proper: release binaries are reproducible (CI job
// `reproducible`) and published with SHA256SUMS and a CycloneDX SBOM that carries the same digest
// (docs/RELEASING.md), so a reader can match a pack to a published binary. The module, Go version
// and settings make the record readable without that list. Build settings are allow-listed
// (BuildSettingKeys): flags that can carry free text, such as -ldflags, -gcflags and CGO_*FLAGS,
// are left out (they can name local paths); the executable digest covers their effect.
//
// The record is signed with the manifest and hashed into the configuration fingerprint as two
// components: "build" (everything but the dependencies) and "dependencies" (the module list). It
// never changes findings, the verdict or the result hash. The verifier checks that it is well
// formed (V16); it cannot check that the binary that ran had this digest: the publisher's
// signature attests that.
type BuildRecord struct {
	// Path is the package path of the main package (e.g. …/cmd/emctl).
	Path string `json:"path"`
	// Module is the main module: path, version ("(devel)" for a build that is not a module
	// download) and checksum (empty for the main module of a local build).
	Module BuildModule `json:"module"`
	// GoVersion is the toolchain that built the binary (BuildInfo.GoVersion).
	GoVersion string `json:"goVersion"`
	// Settings are the allow-listed build settings, sorted by key.
	Settings []BuildSetting `json:"settings"`
	// ExecutableSHA256 is the SHA-256 (hex) of the running executable file; empty when it could
	// not be read, and ExecutableNote then says so.
	ExecutableSHA256 string `json:"executableSha256"`
	ExecutableNote   string `json:"executableNote,omitempty"`
	// Dependencies are the modules that contributed packages to the binary (BuildInfo.Deps),
	// sorted by path. The connectors use no provider SDK (they call the providers' HTTP APIs with
	// the Go standard library, whose version is GoVersion), so this list is the binary's client
	// libraries: the RFC 3161 and CMS parsers, YAML, the PostgreSQL driver.
	Dependencies []BuildModule `json:"dependencies"`
}

// BuildModule is one Go module of a build (runtime/debug.Module).
type BuildModule struct {
	Path    string       `json:"path"`
	Version string       `json:"version"`
	Sum     string       `json:"sum,omitempty"`
	Replace *BuildModule `json:"replace,omitempty"`
}

// BuildSetting is one build setting (runtime/debug.BuildSetting).
type BuildSetting struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// BuildSettingKeys are the build settings a BuildRecord keeps: the keys the Go documentation
// defines that hold a mode, a flag or a target, never free text (runtime/debug.BuildSetting, plus
// the -race/-msan/-asan/-tags/-trimpath flags cmd/go records and GOEXPERIMENT/GOFIPS140).
var BuildSettingKeys = []string{
	"-asan", "-buildmode", "-compiler", "-msan", "-race", "-tags", "-trimpath",
	"CGO_ENABLED", "DefaultGODEBUG", "GO386", "GOAMD64", "GOARCH", "GOARM", "GOARM64", "GOEXPERIMENT",
	"GOFIPS140", "GOMIPS", "GOMIPS64", "GOOS", "GOPPC64", "GORISCV64", "GOWASM",
	"vcs", "vcs.modified", "vcs.revision", "vcs.time",
}

// ExecutableNoteUnreadable is the note recorded when the executable could not be hashed (a fixed
// text, so an error message never carries a local path).
const ExecutableNoteUnreadable = "the running executable could not be read, so its SHA-256 is not recorded"

var (
	currentBuildOnce sync.Once
	currentBuild     *BuildRecord
)

// CurrentBuild returns the build record of the running program, read once per process (the
// binary does not change while it runs). Nil when the binary carries no Go build information.
func CurrentBuild() *BuildRecord {
	currentBuildOnce.Do(func() {
		info, ok := debug.ReadBuildInfo()
		if !ok {
			return
		}
		sum, err := executableSHA256()
		if err != nil {
			sum = "" // NewBuildRecord records ExecutableNoteUnreadable
		}
		currentBuild = NewBuildRecord(info, sum)
	})
	if currentBuild == nil {
		return nil
	}
	cp := currentBuild.clone()
	return &cp
}

// NewBuildRecord builds the record from Go build information and the executable's SHA-256 (empty
// when unknown): settings allow-listed and sorted, dependencies sorted by path.
func NewBuildRecord(info *debug.BuildInfo, executableSHA256 string) *BuildRecord {
	allowed := map[string]bool{}
	for _, k := range BuildSettingKeys {
		allowed[k] = true
	}
	r := &BuildRecord{Path: info.Path, Module: buildModule(&info.Main), GoVersion: info.GoVersion,
		Settings: []BuildSetting{}, ExecutableSHA256: executableSHA256, Dependencies: []BuildModule{}}
	for _, s := range info.Settings {
		if allowed[s.Key] {
			r.Settings = append(r.Settings, BuildSetting{Key: s.Key, Value: s.Value})
		}
	}
	sort.SliceStable(r.Settings, func(i, j int) bool { return r.Settings[i].Key < r.Settings[j].Key })
	for _, d := range info.Deps {
		if d != nil {
			r.Dependencies = append(r.Dependencies, buildModule(d))
		}
	}
	sort.SliceStable(r.Dependencies, func(i, j int) bool { return r.Dependencies[i].Path < r.Dependencies[j].Path })
	if executableSHA256 == "" {
		r.ExecutableNote = ExecutableNoteUnreadable
	}
	return r
}

func buildModule(m *debug.Module) BuildModule {
	out := BuildModule{Path: m.Path, Version: m.Version, Sum: m.Sum}
	if m.Replace != nil {
		r := buildModule(m.Replace)
		out.Replace = &r
	}
	return out
}

// executableSHA256 hashes the running executable. On Linux it opens /proc/self/exe
// ("attempting to open it will open the executable", proc_pid_exe(5), man7.org, accessed
// 2026-12-16), not a path that may have been replaced since start-up; elsewhere it reads the file
// at os.Executable's path.
func executableSHA256() (string, error) {
	path := "/proc/self/exe"
	if runtime.GOOS != "linux" {
		p, err := os.Executable()
		if err != nil {
			return "", err
		}
		path = p
	}
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (r *BuildRecord) clone() BuildRecord {
	cp := *r
	cp.Settings = append([]BuildSetting{}, r.Settings...)
	cp.Dependencies = make([]BuildModule, len(r.Dependencies))
	for i, d := range r.Dependencies {
		cp.Dependencies[i] = d.clone()
	}
	cp.Module = r.Module.clone()
	return cp
}

func (m BuildModule) clone() BuildModule {
	if m.Replace != nil {
		r := m.Replace.clone()
		m.Replace = &r
	}
	return m
}

// buildPart is what the "build" fingerprint component hashes: the record without its
// dependencies (component "dependencies") and without the explanatory note.
func (r *BuildRecord) buildPart() any {
	return map[string]any{"path": r.Path, "module": r.Module, "goVersion": r.GoVersion,
		"settings": nonNilSettings(r.Settings), "executableSha256": r.ExecutableSHA256}
}

// dependenciesPart is what the "dependencies" fingerprint component hashes.
func (r *BuildRecord) dependenciesPart() any { return nonNilModules(r.Dependencies) }

func nonNilSettings(s []BuildSetting) []BuildSetting {
	if s == nil {
		return []BuildSetting{}
	}
	return s
}

func nonNilModules(m []BuildModule) []BuildModule {
	if m == nil {
		return []BuildModule{}
	}
	return m
}

// Problems lists what makes the record malformed: no Go version or main package path, a setting
// outside BuildSettingKeys or out of order, dependencies unsorted or repeated or without a path or
// version, an executable digest that is not 64 lowercase hex characters, or a missing digest
// without the note. Empty when well formed.
func (r *BuildRecord) Problems() []string {
	var out []string
	if r.GoVersion == "" {
		out = append(out, "build.goVersion is empty")
	}
	if r.Path == "" || r.Module.Path == "" {
		out = append(out, "build.path or build.module.path is empty")
	}
	allowed := map[string]bool{}
	for _, k := range BuildSettingKeys {
		allowed[k] = true
	}
	for i, s := range r.Settings {
		if !allowed[s.Key] {
			out = append(out, fmt.Sprintf("build setting %q is not one a build record keeps", s.Key))
		}
		if i > 0 && r.Settings[i-1].Key >= s.Key {
			out = append(out, "build settings are not sorted by key or repeat a key")
			break
		}
	}
	for i, d := range r.Dependencies {
		if d.Path == "" || d.Version == "" {
			out = append(out, fmt.Sprintf("dependency %d has no path or version", i))
		}
		if i > 0 && r.Dependencies[i-1].Path >= d.Path {
			out = append(out, "build dependencies are not sorted by path or repeat a module")
			break
		}
	}
	switch {
	case r.ExecutableSHA256 == "" && r.ExecutableNote == "":
		out = append(out, "build.executableSha256 is empty and no note says why")
	case r.ExecutableSHA256 != "" && !isLowerHex64(r.ExecutableSHA256):
		out = append(out, "build.executableSha256 is not a lowercase hex SHA-256")
	}
	return out
}

// Setting returns the value of a build setting ("" when absent).
func (r *BuildRecord) Setting(key string) string {
	for _, s := range r.Settings {
		if s.Key == key {
			return s.Value
		}
	}
	return ""
}

// Summary is a one-line description: main package, module version, Go version, VCS revision
// when recorded, and the executable digest.
func (r *BuildRecord) Summary() string {
	s := fmt.Sprintf("%s %s, %s", r.Path, r.Module.Version, r.GoVersion)
	if rev := r.Setting("vcs.revision"); rev != "" {
		s += ", revision " + rev
		if r.Setting("vcs.modified") == "true" {
			s += " (modified)"
		}
	}
	if r.ExecutableSHA256 != "" {
		s += ", executable sha256 " + r.ExecutableSHA256
	} else {
		s += ", executable not hashed"
	}
	return s
}

// String renders the module as path@version, with "=> replacement" when replaced.
func (m BuildModule) String() string {
	s := m.Path + "@" + m.Version
	if m.Replace != nil {
		s += " => " + m.Replace.String()
	}
	return s
}
