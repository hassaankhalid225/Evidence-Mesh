package api

import (
	"errors"
	"net/http"

	"github.com/hassaankhalid225/evidence-mesh/internal/fixture/registry"
)

// FixtureEntry is one registered fixture set version (PRD FR-FIX-04): its canonical content hash
// and the hash of its expanded expected state.
type FixtureEntry struct {
	Name         string `json:"name"`
	Version      string `json:"version"`
	Provider     string `json:"provider"`
	EvidenceType string `json:"evidenceType"`
	SourceHash   string `json:"sourceHash"`
	ExpectedHash string `json:"expectedHash"`
}

// FixturesResponse is GET /api/v1/fixtures.
type FixturesResponse struct {
	// Fixtures is empty when no set was registered (the store has no fixtures.jsonl).
	Fixtures []FixtureEntry `json:"fixtures"`
}

// handleFixtures lists the store's fixture registry (<store>/fixtures.jsonl), sorted by name and
// then numeric version. It reads only; registering is emctl's job (`emctl fixtures register`,
// and every run into the store registers its sets first). A registry file that does not read
// as valid, unique entries is 503 fixture-registry-unverified: the server never serves part of
// a registry it cannot trust.
func (s *orgServer) handleFixtures(w http.ResponseWriter, r *http.Request) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	es, err := registry.InStore(s.store.Root).List(r.Context())
	if errors.Is(err, registry.ErrCorrupt) {
		s.log.Error("fixture registry does not verify", "err", err)
		return newProblem(http.StatusServiceUnavailable, ProblemFixtureRegistryUnverified,
			"the store's fixture registry (fixtures.jsonl) does not read as valid, unique entries; see the server log")
	}
	if err != nil {
		s.log.Error("reading fixture registry", "err", err)
		return internalError()
	}
	resp := FixturesResponse{Fixtures: make([]FixtureEntry, 0, len(es))}
	for _, e := range es {
		resp.Fixtures = append(resp.Fixtures, FixtureEntry(e))
	}
	return writeJSONTagged(w, r, resp)
}
