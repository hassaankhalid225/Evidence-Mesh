//go:build race

package fixture_test

// raceDetector is true in a -race build: TestSchemaMutationsAgreeWithLoader then mutates the
// kitchen sinks only (each mutant is parsed and expanded on one goroutine, so the detector adds
// cost, not coverage). The full run is in CI job fixture-golden, without -race.
const raceDetector = true
