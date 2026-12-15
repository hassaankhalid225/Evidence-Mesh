# ADR-0001 — Go as the single core language for engine, services, workers and CLI

- **Status:** Accepted (delegated, see ADR-0000)
- **Date:** 2026-12-15

## Context
A solo founder must maintain: a reconciliation engine, three provider integrations (seeders,
collectors, normalisers), a signing/evidence service, a scheduler, an HTTP API, a CLI and a
customer-run worker that must be easy to ship to Windows/Linux/macOS forensic workstations. The
brief suggests Go or Rust and asks to keep one main language.

## Options
| Option | Pros | Cons |
|---|---|---|
| **Go** | Single static binaries, trivial cross-compilation, strong stdlib (`crypto/ed25519`, `crypto/x509`, `encoding/asn1`, `net/http`), first-class Microsoft Graph and Google API client libraries, fast compile, easy to read for auditors, mature `pgx`. | Less expressive type system than Rust; generics are basic; no sum types (we emulate with tagged structs). |
| Rust | Memory safety + strongest typing; excellent for parsers. | Slower iteration for a solo dev; Graph/Google SDK coverage weaker; steeper hiring curve. |
| Python | Fastest to prototype; rich data tooling. | Packaging a customer-run worker is painful; weaker determinism guarantees (dict ordering is fine, but float/locale/timezone gotchas); runtime typing. |

## Decision
**Go 1.24+** for everything except the web UI (TypeScript/React, ADR-0005). Python allowed only in
`spikes/`. The **offline verifier** is also written in Go *and* has a tiny dependency-free reference
implementation documented in `docs/methodology/` so an independent expert can re-implement it.

## Consequences
- One toolchain (`go build`, `go test`, `go vet`, `staticcheck`) in CI.
- Determinism discipline: never range over maps for output; always sort; canonical JSON (ADR-0004).
- Provider SDKs: prefer raw HTTP clients we control over heavy generated SDKs, so we record exact
  request/response bytes for the capture store (and so SDK upgrades cannot silently change behaviour).
