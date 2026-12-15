# ADR-0003 — Repository layout: one Go module + one web app

- **Status:** Accepted (delegated, see ADR-0000)
- **Date:** 2026-12-15

## Context
The brief (§7) proposes `services/`, `providers/`, `engine/`, `cli/` top-level folders. With Go
(ADR-0001), many small modules make versioning painful; idiomatic Go uses one module with `cmd/`
for binaries and `internal/` for packages that must not be imported by third parties.

## Decision
```
go.mod                        module github.com/hassaankhalid225/evidence-mesh
cmd/
  emctl/                      CLI: fixtures, seed, collect, run, reconcile, report, demo
  emverify/                   standalone offline verifier (no network, no DB)
  emserver/                   HTTP API + scheduler + worker (single binary, roles by flag)
internal/
  canon/                      RFC 8785 canonical JSON
  merkle/                     RFC 6962-style Merkle tree + inclusion proofs
  fixture/                    fixture language: types, loader, validation, expansion, ground truth
  model/                      canonical evidence model (provider-neutral)
  provider/                   provider plugin interfaces (Seeder, Collector, Normaliser)
    sim/                      deterministic simulated provider (offline tests + demos)
    m365/ google/ slack/      real providers (official APIs only)
  capture/                    content-addressed raw capture store (SHA-256)
  faults/                     defect injection (HTTP transport + item-level mutators)
  reconcile/                  reconciliation rules (each with spec + tests)
  drift/                      drift classification, history, flakiness handling
  evidence/                   manifest, DSSE signing, keys, RFC 3161, verification
  report/                     HTML validation report rendering
  campaign/                   seed → settle → collect → reconcile → sign pipeline
  queue/                      job queue (memory + Postgres)
  store/                      Postgres persistence
  api/                        HTTP handlers (OpenAPI-documented)
  watcher/                    provider change watcher (changelogs, API descriptions)
fixtures/                     fixture sets (YAML) + JSON Schema
apps/web/                     TypeScript/React dashboard (ADR-0005)
deploy/                       Dockerfiles, compose, OpenTofu
spikes/                       throwaway experiments, labelled
docs/                         everything else
```
The brief's logical components map 1:1 onto these packages (see `docs/architecture/ARCHITECTURE.md`).

## Consequences
- `internal/` prevents accidental public API commitments.
- A public Go package may later be split out for the verifier (`pkg/verify`) if customers want it.
