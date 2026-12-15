#!/usr/bin/env bash
# Build EvidenceMesh release binaries reproducibly, with SHA256SUMS and one CycloneDX SBOM per
# binary (FR-CLI-02). Publishing and signing the result are founder actions (docs/RELEASING.md).
#
# usage: scripts/release.sh --version V [--out DIR] [--platforms "linux/amd64 darwin/arm64 ..."]
#                           [--web] [--verify]
#
#   --version V   version string stamped into the binaries (required; e.g. v0.1.0)
#   --out DIR     output directory (default dist/V)
#   --platforms   GOOS/GOARCH pairs (default: linux, darwin, windows on amd64 and arm64)
#   --web         embed the web app in emserver (-tags webui; run `make web-build` first)
#   --verify      build twice, from two copies of the committed tree at different paths, and
#                 fail unless every binary is byte-identical (the reproducibility check CI runs)
#
# Binaries are built from the committed tree (git archive HEAD), never from uncommitted files,
# with CGO_ENABLED=0, -trimpath, -buildvcs=false and fixed -ldflags, so the same commit and the
# same Go toolchain give the same bytes on any machine and in any directory.
set -euo pipefail

version="" out="" web=0 verify=0
platforms="linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --version) version="$2"; shift 2 ;;
    --out) out="$2"; shift 2 ;;
    --platforms) platforms="$2"; shift 2 ;;
    --web) web=1; shift ;;
    --verify) verify=1; shift ;;
    *) echo "release: unknown argument $1" >&2; exit 2 ;;
  esac
done
if [[ ! "$version" =~ ^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$ ]]; then
  echo "release: --version is required (letters, digits, . _ + -)" >&2
  exit 2
fi
root="$(git rev-parse --show-toplevel)"
out="${out:-$root/dist/$version}"
module="github.com/hassaankhalid225/evidence-mesh"
ldflags="-s -w -X $module/internal/version.Version=$version"
commit="$(git -C "$root" rev-parse HEAD)"
if ! git -C "$root" diff --quiet HEAD -- || [[ -n "$(git -C "$root" status --porcelain --untracked-files=no)" ]]; then
  echo "release: note: uncommitted changes are NOT in the build (it uses commit $commit)" >&2
fi

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# build SRC DEST: build every binary for every platform from the source tree SRC into DEST.
build() {
  local src="$1" dest="$2" p goos goarch ext tags bin
  mkdir -p "$dest"
  for p in $platforms; do
    goos="${p%/*}" goarch="${p#*/}" ext=""
    [[ "$goos" == windows ]] && ext=".exe"
    for bin in emverify emctl emserver; do
      tags=""
      if [[ "$bin" == emserver && "$web" == 1 ]]; then
        tags="webui"
        if [[ ! -f "$root/internal/webui/dist/index.html" ]]; then
          echo "release: --web needs the built web app; run make web-build first" >&2
          return 1
        fi
        mkdir -p "$src/internal/webui/dist"
        cp -R "$root/internal/webui/dist/." "$src/internal/webui/dist/"
      fi
      (cd "$src" && CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" GOFLAGS=-mod=readonly \
        go build -trimpath -buildvcs=false -tags "$tags" -ldflags "$ldflags" \
        -o "$dest/${bin}_${version}_${goos}_${goarch}${ext}" "./cmd/$bin")
    done
  done
}

# tree DIR: extract the committed tree into DIR.
tree() { mkdir -p "$1" && git -C "$root" archive --format=tar HEAD | tar -x -C "$1"; }

tree "$work/a/src"
build "$work/a/src" "$work/a/bin"
if [[ "$verify" == 1 ]]; then
  tree "$work/second-copy/elsewhere/src"
  build "$work/second-copy/elsewhere/src" "$work/b/bin"
  if ! diff <(cd "$work/a/bin" && sha256sum -- * | sort -k2) <(cd "$work/b/bin" && sha256sum -- * | sort -k2); then
    echo "release: NOT reproducible: the two builds differ (see above)" >&2
    exit 1
  fi
  echo "release: reproducible: $(ls "$work/a/bin" | wc -l | tr -d ' ') binaries byte-identical across two build paths"
fi

mkdir -p "$out"
cp "$work/a/bin/"* "$out/"
for f in "$work/a/bin/"*; do
  name="$(basename "$f")"
  (cd "$root" && go run ./tools/sbom --version "$version" --commit "$commit" "$f") >"$out/$name.cdx.json"
done
(cd "$out" && sha256sum -- $(ls | grep -v '^SHA256SUMS$' | sort) >SHA256SUMS)
echo "release: wrote $(ls "$out" | wc -l | tr -d ' ') files to $out (commit $commit)"
