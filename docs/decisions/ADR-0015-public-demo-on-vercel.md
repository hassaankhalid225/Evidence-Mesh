# ADR-0015 — A public, read-only demo on Vercel, with simulated data only

- **Status:** Accepted (delegated, see ADR-0000). The founder asked for a Vercel deployment on
  2026-12-16; publishing a demo is the founder's decision, recorded here.
- **Date:** 2026-12-16
- **Related:** ADR-0005 (web app), ADR-0010 (authentication), ADR-0013 (authorisation),
  `docs/legal/OPEN_QUESTIONS.md` #12 (publishing the provider changelog).

## Context
People evaluating EvidenceMesh (prospects, reviewers, the founder's network) need to see the
product without installing Go or running `emserver`. `emserver` is a long-running Go server over
a run store on disk. Vercel runs a Go web server in "framework" mode: it builds
`cmd/server/main.go` (with `go.mod` at the root) and runs it with `$PORT`
(https://vercel.com/docs/functions/runtimes/go, accessed 2026-12-16). The docs do not say
whether Go 1.24 is supported, whether the filesystem is writable or where bundled files appear
at runtime (`UNVERIFIED`); the design below avoids depending on any of these.

## Decision
1. **Simulated data only.** The demo serves a run store produced by `emctl schedule` against
   the simulated provider (`scripts/vercel-demo.sh`: a week of daily runs of three simulated
   streams, with one drift that is suspected, confirmed and resolved). No tenant, credential,
   customer or case data can be in it.
2. **Enforced, not just intended.** The demo server (`deploy/vercel/server`) refuses to start
   unless the embedded ledger verifies, every entry and drift event belongs to a `sim/...`
   stream, and no file in the store contains a private key. The script copies only the public
   keys (`root-key.pub.pem`, `dev-tsa-root.pem`, `history.jsonl`) and fails if a private key
   reaches the staged project.
3. **No authentication, on purpose.** The data is simulated and meant to be public. This is the
   one place the "no authentication off loopback" rule of `emserver` does not apply, and the
   reason is item 2. The demo must never be pointed at a real store; there is no flag to do so.
4. **Self-contained.** The store and the built web app are embedded in the binary (`go:embed`).
   At start-up the store is copied once into a private temporary directory, because the API
   reads a directory; nothing is written back. No build tags or build-time environment are
   needed on Vercel.
5. **Labelled.** Every page of the web app shows a banner: simulated data from a simulated
   provider, no real tenant, no customer data, for illustration only.
6. **Not included:** the change watcher's log (it quotes third parties' changelog text; whether
   republishing it is fine is not settled), and the public provider changelog (legal question
   #12). `/api/v1/changes` therefore answers 404 on the demo.
7. **Staging, not the repository root.** The repository keeps `emserver` as the product. The
   script builds a staging directory in Vercel's layout (`go.mod`, `internal/`, `cmd/server`,
   `vercel.json`) and deploys that with a pinned Vercel CLI. The demo store (about 27 MB) is
   generated each time and never committed.

## Consequences
- Anyone with the URL sees the product working end to end: verified ledger, run packs verified on
  each request, drift issue detail with before/after, weekly report, pack preview, downloads.
- The demo shows the deploy time as run times, because runs record the real clock; the scheduler
  clock only sets which slots are due.
- A Vercel token is needed to deploy from a session (`VERCEL_TOKEN`, never printed or committed).
- If Vercel's Go runtime cannot build the project (Go version, layout), the same staging directory
  runs anywhere with `go build ./cmd/server && PORT=8080 ./server`.
