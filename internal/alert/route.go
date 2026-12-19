package alert

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
)

// Alert routing (PRD UJ-5, FR-WEB-05 "subscriptions by provider, evidence type, severity and
// state"): a route sends the alerts that match its filter to one sink. The filter is a fixed
// rule over fields every alert carries; it decides who is told, never what is true.

// RoutesVersion is the routes file format version.
const RoutesVersion = 1

// Match selects alerts. An empty list matches everything; the lists are combined with AND.
type Match struct {
	// Providers and EvidenceTypes match the first two parts of the stream ID
	// (provider/evidenceType/fixture/recipe).
	Providers     []string `yaml:"providers,omitempty" json:"providers,omitempty"`
	EvidenceTypes []string `yaml:"evidenceTypes,omitempty" json:"evidenceTypes,omitempty"`
	// Streams are path.Match patterns over the whole stream ID; "*" does not cross a "/".
	Streams []string `yaml:"streams,omitempty" json:"streams,omitempty"`
	// Kinds: drift, gap, seed-incomplete, watch-source.
	Kinds []string `yaml:"kinds,omitempty" json:"kinds,omitempty"`
	// States restricts drift alerts to transitions into these states (suspected, confirmed,
	// flaky, resolved). Gap alerts have no state and are not affected.
	States []string `yaml:"states,omitempty" json:"states,omitempty"`
	// MinSeverity: info, low, medium or high (default: info, i.e. no extra filter).
	MinSeverity string `yaml:"minSeverity,omitempty" json:"minSeverity,omitempty"`
}

// Route is one entry of a routes file: a name, a filter and exactly one destination.
type Route struct {
	Name    string        `yaml:"name"`
	Match   Match         `yaml:"match"`
	Webhook *RouteWebhook `yaml:"webhook,omitempty"`
	Chat    *RouteChat    `yaml:"chat,omitempty"`
	Email   *RouteEmail   `yaml:"email,omitempty"`
}

// RouteWebhook is a signed-webhook destination. The secret is read from the named environment
// variable, never from the file.
type RouteWebhook struct {
	URL       string `yaml:"url"`
	SecretEnv string `yaml:"secretEnv,omitempty"`
}

// RouteChat is a Slack or Teams destination. The webhook URL is a credential, so the file names
// the environment variable that holds it.
type RouteChat struct {
	Format string `yaml:"format"`
	URLEnv string `yaml:"urlEnv"`
}

// RouteEmail is an email destination; the SMTP server and sender come from the command line.
type RouteEmail struct {
	To []string `yaml:"to"`
}

// Routes is a routes file.
type Routes struct {
	Version int     `yaml:"version"`
	Routes  []Route `yaml:"routes"`
}

var (
	routeNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	envNameRE   = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,127}$`)
	partRE      = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
)

// LoadRoutes reads and checks a routes file (YAML; unknown fields are refused).
func LoadRoutes(p string) (*Routes, error) {
	b, err := os.ReadFile(p) // #nosec G304 -- operator-chosen configuration file
	if err != nil {
		return nil, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	var r Routes
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("alert: routes %s: %w", p, err)
	}
	if err := r.Check(); err != nil {
		return nil, fmt.Errorf("alert: routes %s: %w", p, err)
	}
	return &r, nil
}

// Check validates the file: version, unique names, valid filters and exactly one destination
// per route.
func (r *Routes) Check() error { return r.check(false) }

// check is Check; allowEmpty accepts a file with no routes (one the HTTP API wrote after its last
// route was deleted, ADR-0023).
func (r *Routes) check(allowEmpty bool) error {
	if r.Version != RoutesVersion {
		return fmt.Errorf("version %d, want %d", r.Version, RoutesVersion)
	}
	if len(r.Routes) == 0 && !allowEmpty {
		return errors.New("no routes")
	}
	if len(r.Routes) > MaxRoutes {
		return fmt.Errorf("%d routes, at most %d", len(r.Routes), MaxRoutes)
	}
	seen := map[string]bool{}
	for i, rt := range r.Routes {
		if !routeNameRE.MatchString(rt.Name) {
			return fmt.Errorf("route %d: name %q: lower-case letters, digits and '-'", i+1, rt.Name)
		}
		if seen[rt.Name] {
			return fmt.Errorf("route %q: duplicate name", rt.Name)
		}
		seen[rt.Name] = true
		if _, err := rt.Match.compile(); err != nil {
			return fmt.Errorf("route %q: %w", rt.Name, err)
		}
		n := 0
		if rt.Webhook != nil {
			n++
			if rt.Webhook.URL == "" {
				return fmt.Errorf("route %q: webhook needs url", rt.Name)
			}
			if rt.Webhook.SecretEnv != "" && !envNameRE.MatchString(rt.Webhook.SecretEnv) {
				return fmt.Errorf("route %q: secretEnv %q is not an environment variable name", rt.Name, rt.Webhook.SecretEnv)
			}
		}
		if rt.Chat != nil {
			n++
			if rt.Chat.Format != ChatSlack && rt.Chat.Format != ChatTeams {
				return fmt.Errorf("route %q: chat format %q (use %s or %s)", rt.Name, rt.Chat.Format, ChatSlack, ChatTeams)
			}
			if !envNameRE.MatchString(rt.Chat.URLEnv) {
				return fmt.Errorf("route %q: chat needs urlEnv, the environment variable holding the webhook URL", rt.Name)
			}
		}
		if rt.Email != nil {
			n++
			if len(rt.Email.To) == 0 {
				return fmt.Errorf("route %q: email needs at least one address in to", rt.Name)
			}
			for _, to := range rt.Email.To {
				if err := bareAddress(to); err != nil {
					return fmt.Errorf("route %q: %w", rt.Name, err)
				}
			}
		}
		if n != 1 {
			return fmt.Errorf("route %q: give exactly one of webhook, chat or email", rt.Name)
		}
	}
	return nil
}

// matcher is a compiled Match.
type matcher struct {
	m   Match
	min Severity
}

func set(xs []string) map[string]bool {
	if len(xs) == 0 {
		return nil
	}
	s := make(map[string]bool, len(xs))
	for _, x := range xs {
		s[x] = true
	}
	return s
}

func (m Match) compile() (matcher, error) {
	c := matcher{m: m, min: Info}
	if m.MinSeverity != "" {
		s, err := ParseSeverity(m.MinSeverity)
		if err != nil {
			return c, err
		}
		c.min = s
	}
	for _, k := range m.Kinds {
		if k != KindDrift && k != KindGap && k != KindSeed && k != KindWatch {
			return c, fmt.Errorf("kind %q (use %s, %s, %s or %s)", k, KindDrift, KindGap, KindSeed, KindWatch)
		}
	}
	for _, s := range m.States {
		switch drift.Status(s) {
		case drift.Suspected, drift.Confirmed, drift.Flaky, drift.Resolved:
		default:
			return c, fmt.Errorf("state %q (use suspected, confirmed, flaky or resolved)", s)
		}
	}
	for _, p := range append(append([]string(nil), m.Providers...), m.EvidenceTypes...) {
		if !partRE.MatchString(p) {
			return c, fmt.Errorf("provider or evidence type %q: lower-case letters, digits and '-'", p)
		}
	}
	for _, p := range m.Streams {
		if _, err := path.Match(p, ""); err != nil || p == "" {
			return c, fmt.Errorf("stream pattern %q is not a valid pattern", p)
		}
	}
	return c, nil
}

// matches applies the filter to one alert.
func (c matcher) matches(a Alert) bool {
	if a.sev < c.min {
		return false
	}
	if k := set(c.m.Kinds); k != nil && !k[a.Kind] {
		return false
	}
	if st := set(c.m.States); st != nil && a.Drift != nil && !st[string(a.Drift.To)] {
		return false
	}
	parts := strings.SplitN(a.Stream, "/", 3)
	if a.Watch != nil {
		// A watch-source alert has no stream: it matches a provider filter through the providers
		// its source is about, and no evidence-type or stream filter.
		parts = []string{""}
		if p := set(c.m.Providers); p != nil {
			hit := false
			for _, x := range a.Watch.Providers {
				hit = hit || p[x]
			}
			if !hit {
				return false
			}
		}
	} else if p := set(c.m.Providers); p != nil && !p[parts[0]] {
		return false
	}
	if e := set(c.m.EvidenceTypes); e != nil && (len(parts) < 2 || !e[parts[1]]) {
		return false
	}
	if len(c.m.Streams) > 0 {
		for _, p := range c.m.Streams {
			if ok, _ := path.Match(p, a.Stream); ok {
				return true
			}
		}
		return false
	}
	return true
}

// Routed is a sink that passes on only the alerts that match its filter; the others are
// accepted and dropped (so they do not hold back the delivery cursor).
type Routed struct {
	name string
	m    matcher
	sink Sink
}

// NewRouted wraps sink with the filter m.
func NewRouted(name string, m Match, sink Sink) (*Routed, error) {
	c, err := m.compile()
	if err != nil {
		return nil, fmt.Errorf("alert: route %q: %w", name, err)
	}
	return &Routed{name: name, m: c, sink: sink}, nil
}

// Name implements Sink.
func (r *Routed) Name() string { return "route " + r.name + " (" + r.sink.Name() + ")" }

// Matches reports whether the route would deliver a.
func (r *Routed) Matches(a Alert) bool { return r.m.matches(a) }

// Destination returns the route's sink without the filter (for delivery tests).
func (r *Routed) Destination() Sink { return r.sink }

// Send implements Sink.
func (r *Routed) Send(ctx context.Context, a Alert) error {
	if !r.m.matches(a) {
		return nil
	}
	return r.sink.Send(ctx, a)
}
