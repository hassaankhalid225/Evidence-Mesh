# Releasing EvidenceMesh binaries (FR-CLI-02)

PRD FR-CLI-02: `emverify` "MUST be a standalone, open-source binary with no network or DB
dependency. Builds reproducibly; released with checksums and signatures and an SBOM."

This page describes what is built, how anyone can check a release, and what is still open.
**Publishing a release is a founder action** (ADR-0000: publishing externally). Nothing here
uploads anything.

## 1. Building a release

```
make release VERSION=v0.1.0          # or: scripts/release.sh --version v0.1.0 [--web]
```

`scripts/release.sh` writes into `dist/<version>/`:

| File | What it is |
|---|---|
| `emverify_<v>_<os>_<arch>[.exe]`, `emctl_…`, `emserver_…` | Binaries for linux, darwin and windows on amd64 and arm64 |
| `<binary>.cdx.json` | CycloneDX 1.6 SBOM for that binary (`tools/sbom`) |
| `SHA256SUMS` | SHA-256 of every file above, in `sha256sum` format, sorted by name |

How the binaries are built:
- **From the committed tree only** (`git archive HEAD`), never from uncommitted files. The
  script prints a note if the working tree has changes.
- `CGO_ENABLED=0`, `-trimpath`, `-buildvcs=false`, `GOFLAGS=-mod=readonly`, fixed `-ldflags`
  (`-s -w` and the version string). The Go blog ("Perfectly Reproducible, Verified Go
  Toolchains", https://go.dev/blog/rebuild, accessed 2026-12-15) says: "For Go programs that
  don't need cgo, a reproducible build is as simple as compiling with CGO_ENABLED=0 go build
  -trimpath." Disabling cgo removes the host C toolchain as an input; `-trimpath` removes the
  build directory.
- `--web` embeds the web app in `emserver` (`-tags webui`; run `make web-build` first). The web
  bundle comes from `npm ci` and Vite; its byte-for-byte reproducibility is **not** checked yet
  (`UNVERIFIED`). `emverify` never contains it.

### The SBOM

`tools/sbom` reads the build information the Go toolchain embeds in each binary
(`runtime/debug.BuildInfo`: "all the dependency modules, both direct and indirect, that
contributed packages to the build of this binary", https://pkg.go.dev/runtime/debug#BuildInfo,
accessed 2026-12-15). It lists what was actually linked, not what `go.mod` mentions.
- `metadata.component`: the binary (type `application`), its SHA-256, the Go version, the source
  commit and every build setting (GOOS, GOARCH, CGO_ENABLED, -trimpath, …) as properties.
- `components`: one `library` per linked module with a `pkg:golang/` Package URL and its
  `go.sum` hash (`h1:`) as a property; `dependencies` links them to the binary.
  Since 2026-12-16 `emctl` links the PostgreSQL driver for the job queue (`github.com/lib/pq`
  v1.12.3, no further modules; ADR-0002), so its SBOM lists it. `emverify` and `emserver` do not
  link it: `emverify` stays free of any database dependency.
  Since 2026-12-16 the **Windows** builds of all three binaries also link `golang.org/x/sys`
  v0.41.0 (only its `windows` package, for `LockFileEx` file locks; ADR-0014 addendum), so their
  SBOMs list it; the Linux and macOS builds do not link it.
- No `timestamp` and no `serialNumber` (both optional in CycloneDX 1.6; the spec says a serial
  number SHOULD be present). Leaving them out keeps the SBOM reproducible along with the binary.
- Sources: CycloneDX 1.6 JSON reference https://cyclonedx.org/docs/1.6/json/ (required top-level
  fields `bomFormat` and `specVersion`; components require `type` and `name`), Package URL golang
  type https://github.com/package-url/purl-spec/blob/main/docs/types/definitions/golang-definition.md
  (all accessed 2026-12-15). The purl spec asks for lowercased names; Go module paths are
  case-sensitive, and ours are all lowercase, so nothing is changed.

## 2. Reproducibility is checked on every pull request

`make release-check` (CI job `reproducible`) builds all 18 binaries twice, from two copies of
the commit extracted at **different paths**, and fails unless every binary is byte-identical.
Same commit plus same Go version (`go.mod`) gives the same bytes.

## 3. Checking a release you downloaded

1. **Checksums:** `sha256sum -c SHA256SUMS` (macOS: `shasum -a 256 -c SHA256SUMS`).
2. **Rebuild it yourself** (the strongest check; needs only Git and the Go version named in
   `go.mod`):
   ```
   git clone https://github.com/<publisher>/evidence-mesh && cd evidence-mesh
   git checkout <release tag>
   scripts/release.sh --version <release version> --out /tmp/rebuild
   diff /tmp/rebuild/SHA256SUMS SHA256SUMS
   ```
   Matching hashes mean the binary you downloaded was built from that source and nothing else.
3. **Signature:** see §4. Until releases are signed, steps 1 and 2 are the check.

A verifier you cannot trust undermines every pack it checks (THREAT_MODEL "Trojaned verifier
binary"). For the highest assurance, an expert builds `emverify` from source, or re-implements
the checks from `docs/methodology/VERIFYING_EVIDENCE.md`, which needs no EvidenceMesh code.

## 4. Open: signing releases (founder decision)

FR-CLI-02 also asks for signatures. The release key must be **separate** from the evidence
signing key (ADR-0004): a key that signs software should not also sign test results. Options
for the founder:
- Sigstore keyless signing from a release workflow (signatures and certificates in a public
  transparency log; no long-lived key to protect, but an external dependency and public records).
- A dedicated offline Ed25519 key, with the public key published next to the root evidence key,
  signing `SHA256SUMS`.

Until this is decided, releases are not published. Also open: where releases are published
(GitHub Releases on a public repository needs the licence and publication decisions in
STATUS "Founder actions").
