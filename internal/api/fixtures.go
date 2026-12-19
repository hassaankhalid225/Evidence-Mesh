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

// fixtureTarget names a fixture set version in the audit log's change record.
func fixtureTarget(e registry.Entry) string { return "fixture:" + e.Name + "@" + e.Version }

func fixtureHash(e registry.Entry) string {
	h, err := stateHash(FixtureEntry(e))
	if err != nil {
		panic(err) // strings only
	}
	return h
}

// handleFixture is GET /api/v1/fixtures/{name}/{version}: one registered version.
func (s *orgServer) handleFixture(w http.ResponseWriter, r *http.Request) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	e, err := registry.InStore(s.store.Root).Get(r.Context(), r.PathValue("name"), r.PathValue("version"))
	switch {
	case errors.Is(err, registry.ErrNotFound):
		return notFound("that fixture set version is not registered")
	case errors.Is(err, registry.ErrCorrupt):
		s.log.Error("fixture registry does not verify", "err", err)
		return newProblem(http.StatusServiceUnavailable, ProblemFixtureRegistryUnverified,
			"the store's fixture registry (fixtures.jsonl) does not read as valid, unique entries; see the server log")
	case err != nil:
		s.log.Error("reading fixture registry", "err", err)
		return internalError()
	}
	return writeJSONTagged(w, r, FixtureEntry(e))
}

// handleRegisterFixture is POST /api/v1/fixtures (PRD FR-FIX-04, ADR-0023 §7): register a fixture
// set version with its two hashes, as `emctl fixtures register` computes them. A new version is
// 201 Created; the same version with the same content is 200 (nothing changes); the same version
// with other content is 409 immutable and the registry is unchanged. The server does not see the
// fixture set itself, so it cannot recompute the hashes: the registry guards against reusing a
// version for different content, and each signed run manifest is what proves which content ran.
func (s *orgServer) handleRegisterFixture(w http.ResponseWriter, r *http.Request) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	var in FixtureEntry
	if p := decodeJSONBody(r, &in); p != nil {
		return p
	}
	e := registry.Entry(in)
	if err := registry.Validate(e); err != nil {
		return badRequest(err.Error())
	}
	stored, created, err := registry.InStore(s.store.Root).Register(r.Context(), e)
	var ie *registry.ImmutableError
	switch {
	case errors.As(err, &ie):
		h := fixtureHash(ie.Registered)
		setChange(r, fixtureTarget(e), h, h)
		s.log.Warn("fixture registration refused: immutable", "fixture", e.ID())
		return newProblem(http.StatusConflict, ProblemImmutable, ie.Error())
	case errors.Is(err, registry.ErrCorrupt):
		s.log.Error("fixture registry does not verify", "err", err)
		return newProblem(http.StatusServiceUnavailable, ProblemFixtureRegistryUnverified,
			"the store's fixture registry (fixtures.jsonl) does not read as valid, unique entries; see the server log")
	case errors.Is(err, registry.ErrInvalid):
		return badRequest(err.Error())
	case err != nil:
		s.log.Error("registering a fixture set", "err", err)
		return internalError()
	}
	h := fixtureHash(stored)
	w.Header().Set("Location", "/api/v1/fixtures/"+stored.Name+"/"+stored.Version)
	if !created {
		setChange(r, fixtureTarget(stored), h, h)
		return writeJSONStatus(w, http.StatusOK, FixtureEntry(stored))
	}
	setChange(r, fixtureTarget(stored), "", h)
	s.log.Info("fixture set registered", "fixture", stored.ID())
	return writeJSONStatus(w, http.StatusCreated, FixtureEntry(stored))
}
