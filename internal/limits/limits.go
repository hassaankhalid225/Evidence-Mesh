// Package limits is the known-limitations registry (PRD F-ENG-04, FR-ENG-04): every documented
// provider behaviour that makes a reconciliation rule fire although collection behaves as
// documented. A finding that matches an entry is reclassified as "expected" (never dropped) and
// listed in the pack's limitations section with its source.
//
// The entries themselves live next to each provider's catalogue (m365.Limitations,
// gmail.Limitations, slack.Limitations), so a connector and its limitations change together. This
// package gathers them, checks them against the rule and kind catalogues, and gives the registry
// a version and a content hash. docs/methodology/LIMITATIONS.md is generated from it (emctl
// limitations --write) and a test keeps the document identical to the code.
//
// Each run's signed plan embeds the full list of limitations it applied (evidence.Plan), so a
// pack is self-contained; the registry hash lets a reader check which registry state that list
// came from.
package limits

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/gmail"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/m365"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/slack"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// Version is the registry version. Bump it whenever an entry is added, removed or changed; the
// generated document and a test pin it together with the content hash. lr-1.2.0 added each
// entry's API path, access date and first-observed date (PRD FR-ENG-05). A run's signed plan
// records the version and hash it used (plan.limitationsRegistry, rule set rs-1.7.0).
const Version = "lr-1.2.0"

// Provider is one provider's part of the registry.
type Provider struct {
	Name        string
	Catalogue   model.Catalogue
	Limitations []reconcile.Limitation
	// Caveats points to the provider document that lists documented caveats which were
	// deliberately not made limitations (and why).
	Caveats string
}

// Providers returns the registry, sorted by provider name.
func Providers() []Provider {
	ps := []Provider{
		{Name: gmail.Name, Catalogue: gmail.Catalogue(), Limitations: gmail.Limitations(), Caveats: "docs/providers/gmail-messages.md"},
		{Name: m365.Name, Catalogue: m365.Catalogue(), Limitations: m365.Limitations(), Caveats: "docs/providers/m365-mail.md"},
		{Name: slack.Name, Catalogue: slack.Catalogue(), Limitations: slack.Limitations(), Caveats: "docs/providers/slack-messages.md"},
	}
	sort.Slice(ps, func(i, j int) bool { return ps[i].Name < ps[j].Name })
	return ps
}

// All returns every entry, sorted by ID.
func All() []reconcile.Limitation {
	var out []reconcile.Limitation
	for _, p := range Providers() {
		out = append(out, p.Limitations...)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Hash is "sha256:" + the SHA-256 of the RFC 8785 canonical JSON of {version, limitations, caps}
// (caps since lr-1.1.0).
func Hash() (string, error) {
	caps := Caps()
	if caps == nil {
		caps = []model.CountCap{}
	}
	b, err := canon.Marshal(struct {
		Version     string                 `json:"version"`
		Limitations []reconcile.Limitation `json:"limitations"`
		Caps        []model.CountCap       `json:"caps"`
	}{Version, nonNil(All()), caps})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

func nonNil(l []reconcile.Limitation) []reconcile.Limitation {
	if l == nil {
		return []reconcile.Limitation{}
	}
	return l
}

var idRE = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)+$`)

// Check validates every entry: a unique ID that starts with its provider's name, a rule that
// exists in the catalogue, a kind (when given) and a field (when given) that the provider's kind
// catalogue declares, a reason, and an https source on a host other than ours. A limitation that
// matched a rule for every kind of every provider would hide real drift, so a provider entry
// must name a kind.
//
// Entries of type cap (Caps) are checked by checkCaps.
func Check() error {
	return errors.Join(check(Providers()), checkCaps(Caps(), catalogues(), limitationIDs()))
}

func limitationIDs() map[string]bool {
	ids := map[string]bool{}
	for _, l := range All() {
		ids[l.ID] = true
	}
	return ids
}

func check(ps []Provider) error {
	var errs []error
	seen := map[string]bool{}
	for _, p := range ps {
		for _, l := range p.Limitations {
			bad := func(format string, a ...any) {
				errs = append(errs, fmt.Errorf("limitation %q: %s", l.ID, fmt.Sprintf(format, a...)))
			}
			if !idRE.MatchString(l.ID) || !strings.HasPrefix(l.ID, p.Name+"-") {
				bad("ID must be lower-case words joined by '-', starting with %q", p.Name+"-")
			}
			if seen[l.ID] {
				bad("duplicate ID")
			}
			seen[l.ID] = true
			if l.Provider != p.Name {
				bad("provider %q, listed under %q", l.Provider, p.Name)
			}
			if _, ok := reconcile.RuleByID(l.Rule); !ok {
				bad("rule %q is not in rule set %s", l.Rule, reconcile.RuleSetVersion)
			}
			if l.Kind == "" {
				bad("names no kind: it would apply to every kind of the provider")
			} else if spec, ok := p.Catalogue[l.Kind]; !ok {
				bad("kind %q is not in the %s catalogue", l.Kind, p.Name)
			} else if l.Field != "" && !hasField(spec, l.Field) {
				bad("field %q is not declared for kind %q", l.Field, l.Kind)
			}
			if strings.TrimSpace(l.Reason) == "" {
				bad("no reason")
			}
			if u, err := url.Parse(l.Source); err != nil || u.Scheme != "https" || u.Host == "" || strings.HasSuffix(u.Host, "evidencemesh.io") {
				bad("source %q must be the provider's https documentation", l.Source)
			}
			// PRD FR-ENG-05: every entry names the API path it is about, when its source was read
			// and when the behaviour was first observed in a live tenant (or that it was not).
			if strings.TrimSpace(l.APIPath) == "" {
				bad("no API path")
			}
			if _, err := time.Parse(time.DateOnly, l.AccessDate); err != nil {
				bad("access date %q is not YYYY-MM-DD", l.AccessDate)
			}
			if !validFirstObserved(l.FirstObserved) {
				bad("first-observed %q is not YYYY-MM-DD or %q", l.FirstObserved, model.NotObserved)
			}
		}
	}
	return errors.Join(errs...)
}

// validFirstObserved reports whether s is a first-observed value: a date or model.NotObserved.
func validFirstObserved(s string) bool {
	if s == model.NotObserved {
		return true
	}
	_, err := time.Parse(time.DateOnly, s)
	return err == nil
}

func hasField(spec model.KindSpec, name string) bool {
	for _, f := range spec.Fields {
		if f.Name == name {
			return true
		}
	}
	return false
}
