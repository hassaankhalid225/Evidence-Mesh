#!/usr/bin/env bash
# External validation of the feeds the demo writes (PRD F-FEED-02 / FR-FEED-02 acceptance: "Feeds
# validate with standard validators").
#
#   DEMO_ARTIFACTS=out ./scripts/demo.sh && scripts/feedvalidate.sh out/feeds
#
# DIR must hold the demo's drift.atom, drift.rss, drift.json, changelog.rss and changelog.feed.json
# (scripts/demo.sh step 9d). Two validators are installed, pinned, into $FEEDVALIDATE_HOME
# (default .em/tools/feedvalidate) and run offline, on the loopback interface only:
#
# 1. Atom 1.0 and RSS 2.0: the W3C Feed Validation Service's own code, https://github.com/w3c/feedvalidator
#    (the code behind https://validator.w3.org/feed/; "The Feed Validator ... is released under the
#    following license", an MIT-style licence, LICENSE of the pinned commit), at commit
#    e2700985840aedba33744317f0045dfecb7fd709 (main on 2026-12-16; the project has no release tags).
#    Its Python dependencies come from tools/feedvalidate/requirements.txt, pinned by SHA-256. The
#    driver tools/feedvalidate/w3c_feedvalidator.py fails a file on any error or warning, except
#    the warnings allowed below.
# 2. JSON Feed 1.1: the JSON Feed Validator linked from https://www.jsonfeed.org/code/ ("JSON Feed
#    Validator", https://validator.jsonfeed.org), source https://github.com/manton/jsonfeed-validator
#    (MIT licence), at commit 162ec51d2f9ddd66be07601d188510b731afe458 (main on 2026-12-16; no
#    release tags). It is a Sinatra app that fetches a feed by URL, checks it against its JSON
#    schema (config/schema.json, "Update schema with version 1.1 changes") and adds warnings for a
#    missing home_page_url or feed_url; a feed is valid only with no error and no warning. Its
#    Gemfile pins Ruby 3.2.8; its gems (Gemfile.lock) are checked against
#    tools/feedvalidate/jsonfeed-validator-gems.sha256 before they are installed.
#    The W3C validator does not check JSON Feed, and the JSON Feed validator only JSON Feed.
#
# Allowed W3C warning (the only one):
#   DuplicateUpdated ("Two entries with the same value for atom:updated", Atom drift feed): every
#   drift transition recorded by one run has that run's observation time, so entries of one run
#   share it. The validator's documentation says "If the two atom:entry elements in question were
#   updated at the same time, then no action is necessary"
#   (https://validator.w3.org/feed/docs/warning/DuplicateUpdated.html, accessed 2026-12-16).
#
# Needs git, curl, python3 (3.9+, with venv), Ruby 3.2.8 with Bundler, and Go (tools/loopserve).
set -euo pipefail
[[ $# -eq 1 && -d "$1" ]] || { echo "usage: scripts/feedvalidate.sh DIR" >&2; exit 2; }
FEEDS=$(cd "$1" && pwd)
cd "$(dirname "$0")/.."
ROOT=$PWD

W3C_REPO=https://github.com/w3c/feedvalidator.git
W3C_COMMIT=e2700985840aedba33744317f0045dfecb7fd709
JF_REPO=https://github.com/manton/jsonfeed-validator.git
JF_COMMIT=162ec51d2f9ddd66be07601d188510b731afe458
# The address the demo publishes the feeds at (scripts/demo.sh, SITE): the base for relative links
# and for the validators' self-link checks.
SITE=https://feeds.evidencemesh.example/demo/
TOOLS=${FEEDVALIDATE_HOME:-$ROOT/.em/tools/feedvalidate}
mkdir -p "$TOOLS"
export NO_PROXY=127.0.0.1,localhost no_proxy=127.0.0.1,localhost # loopback traffic never via a proxy

for f in drift.atom drift.rss drift.json changelog.rss changelog.feed.json; do
  [[ -s "$FEEDS/$f" ]] || { echo "$FEEDS/$f missing" >&2; exit 2; }
done

# checkout DIR REPO COMMIT: a clone of REPO at exactly COMMIT (git checks the object hashes).
checkout() {
  local dir=$1 repo=$2 commit=$3
  if [[ ! -d "$dir/.git" ]]; then
    git init -q "$dir"
    git -C "$dir" remote add origin "$repo"
  fi
  if [[ "$(git -C "$dir" rev-parse -q --verify HEAD 2>/dev/null || true)" != "$commit" ]]; then
    git -C "$dir" fetch -q --depth 1 origin "$commit"
    git -C "$dir" checkout -q --detach "$commit"
  fi
  [[ "$(git -C "$dir" rev-parse HEAD)" == "$commit" ]] || { echo "$repo: not at $commit" >&2; exit 1; }
  [[ -z "$(git -C "$dir" status --porcelain --untracked-files=no)" ]] || { echo "$dir has local changes" >&2; exit 1; }
}

sha256() { if command -v sha256sum >/dev/null; then sha256sum "$1"; else shasum -a 256 "$1"; fi | cut -d' ' -f1; }

status=0

echo "== Atom 1.0 and RSS 2.0: W3C Feed Validation Service code at $W3C_COMMIT"
checkout "$TOOLS/feedvalidator" "$W3C_REPO" "$W3C_COMMIT"
if [[ ! -x "$TOOLS/venv/bin/python" ]] || ! cmp -s "$ROOT/tools/feedvalidate/requirements.txt" "$TOOLS/venv/requirements.txt"; then
  rm -rf "$TOOLS/venv"
  python3 -m venv "$TOOLS/venv"
  "$TOOLS/venv/bin/python" -m pip install -q --disable-pip-version-check --require-hashes --no-deps \
    -r "$ROOT/tools/feedvalidate/requirements.txt"
  cp "$ROOT/tools/feedvalidate/requirements.txt" "$TOOLS/venv/requirements.txt"
fi
"$TOOLS/venv/bin/python" -I "$ROOT/tools/feedvalidate/w3c_feedvalidator.py" "$TOOLS/feedvalidator" \
  --allow=DuplicateUpdated \
  "$FEEDS/drift.atom=application/atom+xml=${SITE}drift.atom" \
  "$FEEDS/drift.rss=application/rss+xml=${SITE}drift.rss" \
  "$FEEDS/changelog.rss=application/rss+xml=${SITE}changelog/changelog.rss" || status=1

echo
echo "== JSON Feed 1.1: JSON Feed Validator (manton/jsonfeed-validator) at $JF_COMMIT"
checkout "$TOOLS/jsonfeed-validator" "$JF_REPO" "$JF_COMMIT"
JF=$TOOLS/jsonfeed-validator
# Download every locked gem, check its SHA-256, then install from those files only.
mkdir -p "$JF/vendor/cache"
grep -v '^#' "$ROOT/tools/feedvalidate/jsonfeed-validator-gems.sha256" | while read -r want gem; do
  if [[ ! -f "$JF/vendor/cache/$gem" ]]; then
    curl -fsSL --retry 3 -o "$JF/vendor/cache/$gem.part" "https://rubygems.org/gems/$gem"
    mv "$JF/vendor/cache/$gem.part" "$JF/vendor/cache/$gem"
  fi
  got=$(sha256 "$JF/vendor/cache/$gem")
  [[ "$got" == "$want" ]] || { echo "$gem: SHA-256 $got, want $want" >&2; rm -f "$JF/vendor/cache/$gem"; exit 1; }
done
(
  cd "$JF"
  export BUNDLE_PATH=vendor/bundle BUNDLE_FROZEN=true BUNDLE_DISABLE_SHARED_GEMS=true
  bundle install --local --quiet
)
free_port() { "$TOOLS/venv/bin/python" -I -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'; }
PIDS=()
trap 'for p in "${PIDS[@]}"; do kill "$p" 2>/dev/null || true; done' EXIT
LOG=$(mktemp -d)
# The feeds, served on the loopback interface with Content-Type application/feed+json.
go run ./tools/loopserve "$FEEDS" >"$LOG/loopserve.log" 2>&1 &
PIDS+=($!)
VPORT=$(free_port)
(cd "$JF" && BUNDLE_PATH=vendor/bundle exec bundle exec ruby "$JF/validator.rb" -o 127.0.0.1 -p "$VPORT" >"$LOG/validator.log" 2>&1) &
PIDS+=($!)
for _ in $(seq 1 300); do
  FPORT=$(sed -n 's/^loopserve listening on port \([0-9]*\)$/\1/p' "$LOG/loopserve.log")
  if [[ -n "$FPORT" ]] && curl -fs -o /dev/null "http://127.0.0.1:$VPORT/"; then break; fi
  sleep 0.2
done
curl -fs -o /dev/null "http://127.0.0.1:$VPORT/" || { echo "the JSON Feed validator did not start:" >&2; cat "$LOG/validator.log" >&2; exit 1; }
for f in drift.json changelog.feed.json; do
  # format=json: {"valid": true|false, "errors": [{"Error"|"Warning": text}, ...]}
  answer=$(curl -fsS -G "http://127.0.0.1:$VPORT/" --data-urlencode "format=json" --data-urlencode "url=http://127.0.0.1:$FPORT/$f")
  if "$TOOLS/venv/bin/python" -I -c 'import json, sys; a = json.loads(sys.argv[1]); sys.exit(0 if a["valid"] is True and not a["errors"] else 1)' "$answer"; then
    echo "PASS $FEEDS/$f (JSON Feed): no errors or warnings"
  else
    echo "FAIL $FEEDS/$f (JSON Feed): $answer"
    status=1
  fi
done

echo
if [[ $status -eq 0 ]]; then
  echo "feeds: all five files pass their external validators"
else
  echo "feeds: external validation FAILED" >&2
fi
exit $status
