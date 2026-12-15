package scheduler

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

const (
	// APIVersion is the apiVersion of a schedule spec file.
	APIVersion = "evidencemesh.io/v1"
	// KindSchedule is the kind of a schedule spec file.
	KindSchedule = "Schedule"
	// MinInterval is the shortest allowed cadence of a stream.
	MinInterval = time.Minute
	// DefaultConfirmDelay is the wait before a confirmation run when no confirmDelay is given.
	DefaultConfirmDelay = 10 * time.Minute
	// DefaultProfile is the simulated behaviour profile used when a stream names none.
	DefaultProfile = "baseline"
	// DefaultMaxAttempts is the attempts per job when a stream names none.
	DefaultMaxAttempts = 3
	maxAttemptsLimit   = 10
)

// Providers lists the providers a schedule may name. Only the simulator can run offline today.
var Providers = []string{"sim"}

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)

// Spec is a parsed and checked schedule: which test streams run, how often, and under which tenant lock.
type Spec struct {
	Name         string
	ConfirmDelay time.Duration
	// Streams are sorted by name.
	Streams []StreamSpec
}

// StreamSpec is one scheduled test stream.
type StreamSpec struct {
	Name string
	// Fixture is the fixture set file, resolved against the spec file's directory.
	Fixture  string
	Provider string
	// Profile is the simulated provider behaviour after seeding (sim.ProfileNames).
	Profile  string
	Interval time.Duration
	// LockKey names the tenant: runs with the same key never overlap.
	LockKey     string
	MaxAttempts int
}

// Stream returns the stream with the given name.
func (s *Spec) Stream(name string) (StreamSpec, bool) {
	i, ok := slices.BinarySearchFunc(s.Streams, name, func(st StreamSpec, n string) int { return strings.Compare(st.Name, n) })
	if !ok {
		return StreamSpec{}, false
	}
	return s.Streams[i], true
}

// file mirrors the YAML document; every field is a string so durations keep their text.
type file struct {
	APIVersion string   `yaml:"apiVersion"`
	Kind       string   `yaml:"kind"`
	Metadata   metadata `yaml:"metadata"`
	Spec       body     `yaml:"spec"`
}

type metadata struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
}

type body struct {
	ConfirmDelay string       `yaml:"confirmDelay"`
	Streams      []streamFile `yaml:"streams"`
}

type streamFile struct {
	Name        string `yaml:"name"`
	Fixture     string `yaml:"fixture"`
	Provider    string `yaml:"provider"`
	Profile     string `yaml:"profile"`
	Interval    string `yaml:"interval"`
	LockKey     string `yaml:"lockKey"`
	MaxAttempts int    `yaml:"maxAttempts"`
}

// LoadSpec reads and strictly parses a schedule file and checks that every fixture file exists.
func LoadSpec(path string) (*Spec, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("schedule: %w", err)
	}
	s, err := ParseSpec(b, filepath.Dir(path))
	if err != nil {
		return nil, fmt.Errorf("schedule: %s: %w", path, err)
	}
	for _, st := range s.Streams {
		fi, err := os.Stat(st.Fixture)
		if err != nil {
			return nil, fmt.Errorf("schedule: %s: stream %s: fixture: %w", path, st.Name, err)
		}
		if !fi.Mode().IsRegular() {
			return nil, fmt.Errorf("schedule: %s: stream %s: fixture %s is not a file", path, st.Name, st.Fixture)
		}
	}
	return s, nil
}

// ParseSpec strictly decodes a schedule document: unknown fields and multiple documents are
// rejected. Relative fixture paths are resolved against baseDir.
func ParseSpec(b []byte, baseDir string) (*Spec, error) {
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	var f file
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("yaml: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err == nil {
		return nil, errors.New("yaml: multiple documents in one schedule file are not allowed")
	} else if !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("yaml: later document: %w", err)
	}
	return f.validate(baseDir)
}

func (f *file) validate(baseDir string) (*Spec, error) {
	if f.APIVersion != APIVersion || f.Kind != KindSchedule {
		return nil, fmt.Errorf("want apiVersion %s and kind %s, got %q and %q", APIVersion, KindSchedule, f.APIVersion, f.Kind)
	}
	if !namePattern.MatchString(f.Metadata.Name) {
		return nil, fmt.Errorf("metadata.name %q must match %s", f.Metadata.Name, namePattern)
	}
	s := &Spec{Name: f.Metadata.Name, ConfirmDelay: DefaultConfirmDelay}
	if f.Spec.ConfirmDelay != "" {
		d, err := time.ParseDuration(f.Spec.ConfirmDelay)
		if err != nil || d <= 0 {
			return nil, fmt.Errorf("spec.confirmDelay %q must be a positive Go duration such as 10m", f.Spec.ConfirmDelay)
		}
		s.ConfirmDelay = d
	}
	if len(f.Spec.Streams) == 0 {
		return nil, errors.New("spec.streams: at least one stream is required")
	}
	seen := map[string]bool{}
	for i, sf := range f.Spec.Streams {
		st, err := sf.validate(baseDir)
		if err != nil {
			return nil, fmt.Errorf("spec.streams[%d]: %w", i, err)
		}
		if seen[st.Name] {
			return nil, fmt.Errorf("spec.streams[%d]: duplicate stream name %q", i, st.Name)
		}
		seen[st.Name] = true
		s.Streams = append(s.Streams, st)
	}
	sort.Slice(s.Streams, func(i, j int) bool { return s.Streams[i].Name < s.Streams[j].Name })
	return s, nil
}

func (sf streamFile) validate(baseDir string) (StreamSpec, error) {
	st := StreamSpec{Name: sf.Name, Fixture: sf.Fixture, Provider: sf.Provider, Profile: sf.Profile,
		LockKey: sf.LockKey, MaxAttempts: sf.MaxAttempts}
	if !namePattern.MatchString(st.Name) {
		return st, fmt.Errorf("name %q must match %s", st.Name, namePattern)
	}
	if st.Fixture == "" {
		return st, fmt.Errorf("stream %s: fixture is required", st.Name)
	}
	if !filepath.IsAbs(st.Fixture) {
		st.Fixture = filepath.Join(baseDir, st.Fixture)
	}
	if !slices.Contains(Providers, st.Provider) {
		return st, fmt.Errorf("stream %s: provider %q is not supported (have %s)", st.Name, st.Provider, strings.Join(Providers, ", "))
	}
	if st.Profile == "" {
		st.Profile = DefaultProfile
	}
	if !slices.Contains(sim.ProfileNames(), st.Profile) {
		return st, fmt.Errorf("stream %s: unknown profile %q (have %s)", st.Name, st.Profile, strings.Join(sim.ProfileNames(), ", "))
	}
	d, err := time.ParseDuration(sf.Interval)
	if err != nil || d < MinInterval {
		return st, fmt.Errorf("stream %s: interval %q must be a Go duration of at least %s", st.Name, sf.Interval, MinInterval)
	}
	st.Interval = d
	if strings.TrimSpace(st.LockKey) == "" {
		return st, fmt.Errorf("stream %s: lockKey (the tenant) is required", st.Name)
	}
	if st.MaxAttempts == 0 {
		st.MaxAttempts = DefaultMaxAttempts
	}
	if st.MaxAttempts < 1 || st.MaxAttempts > maxAttemptsLimit {
		return st, fmt.Errorf("stream %s: maxAttempts must be between 1 and %d", st.Name, maxAttemptsLimit)
	}
	return st, nil
}
