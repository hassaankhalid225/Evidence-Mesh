#!/usr/bin/env bash
# Prepare (and optionally deploy) the public EvidenceMesh demo on Vercel. See deploy/vercel/README.md.
#
#   scripts/vercel-demo.sh --out DIR            # stage only: DIR is what Vercel would build
#   scripts/vercel-demo.sh --out DIR --deploy   # stage, then `vercel deploy --prod` from DIR
#
# The staged project holds: go.mod/go.sum, internal/, cmd/server (deploy/vercel/server) with an
# embedded demo store and the built web app, and vercel.json. The demo store is produced here by
# `emctl schedule` against the SIMULATED provider only (a week of daily runs with one drift that
# is suspected, confirmed and resolved). Only public keys are copied; private keys stay behind.
# Deploying needs a Vercel token in $VERCEL_TOKEN (never printed). Where a proxy injects the
# token for api.vercel.com, any placeholder value works, but the CLI only accepts letters and
# digits (a "-" is refused), e.g. VERCEL_TOKEN=proxyinjected.
set -euo pipefail
cd "$(dirname "$0")/.."
REPO=$PWD

OUT="" DEPLOY=0 PROJECT=${VERCEL_PROJECT:-evidencemesh-demo}
VERCEL_CLI_VERSION=69.2.0 # pinned; checked with `npm view vercel version` on 2026-12-16
while [[ $# -gt 0 ]]; do
  case $1 in
    --out) OUT=$2; shift 2 ;;
    --deploy) DEPLOY=1; shift ;;
    --project) PROJECT=$2; shift 2 ;;
    *) echo "usage: $0 --out DIR [--deploy] [--project NAME]" >&2; exit 2 ;;
  esac
done
[[ -n "$OUT" ]] || { echo "usage: $0 --out DIR [--deploy] [--project NAME]" >&2; exit 2; }
[[ ! -e "$OUT" ]] || { echo "refusing to write into existing $OUT" >&2; exit 2; }

WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT
export GOTOOLCHAIN=${GOTOOLCHAIN:-local}

echo "== build emctl and emverify"
go build -o "$WORK/emctl" ./cmd/emctl
go build -o "$WORK/emverify" ./cmd/emverify

echo "== simulated demo store: one week of daily runs, one drift suspected -> confirmed -> resolved"
spec() { # $1 = file, $2 = chat profile
  cat >"$1" <<YAML
apiVersion: evidencemesh.io/v1
kind: Schedule
metadata:
  name: demo-week
spec:
  confirmDelay: 10m
  streams:
    - {name: sim-chat-core, fixture: "$REPO/fixtures/sim/sim-chat-core.yaml", provider: sim, profile: $2, interval: 24h, lockKey: sim-tenant}
    - {name: sim-files-core, fixture: "$REPO/fixtures/sim/sim-files-core.yaml", provider: sim, profile: baseline, interval: 24h, lockKey: sim-tenant}
    - {name: sim-mail-core, fixture: "$REPO/fixtures/sim/sim-mail-core.yaml", provider: sim, profile: baseline, interval: 24h, lockKey: sim-tenant}
YAML
}
spec "$WORK/base.yaml" baseline
spec "$WORK/drift.yaml" edit-flag-removed
S="$WORK/store"
sched() { "$WORK/emctl" schedule --spec "$1" --store "$S" --once --now "$2" >/dev/null; }
for d in 09 10 11 12; do sched "$WORK/base.yaml" "2026-12-${d}T09:00:00Z"; done
sched "$WORK/drift.yaml" 2026-12-13T09:00:00Z
sched "$WORK/drift.yaml" 2026-12-13T09:15:00Z
sched "$WORK/drift.yaml" 2026-12-14T09:15:00Z
for d in 15 16; do sched "$WORK/base.yaml" "2026-12-${d}T09:20:00Z"; done
grep -q '"to":"confirmed"' "$S/ledger.jsonl" || { echo "demo drift was not confirmed" >&2; exit 1; }
grep -q '"to":"resolved"' "$S/ledger.jsonl" || { echo "demo drift was not resolved" >&2; exit 1; }
echo "-- the period pack of the demo store verifies"
"$WORK/emctl" bundle --store "$S" --out "$WORK/period" >/dev/null
"$WORK/emverify" --key "$S/keys/root-key.pub.pem" --tsa-root "$S/keys/dev-tsa-root.pem" "$WORK/period" | tail -1

echo "== web app"
(cd web && npm ci --no-audit --no-fund >/dev/null && npm run build >/dev/null)

echo "== stage $OUT"
mkdir -p "$OUT/cmd"
cp go.mod go.sum "$OUT/"
cp -r internal "$OUT/internal"
rm -rf "$OUT/internal/webui/dist" # the demo embeds its own copy; emserver's build tag is unused
cp -r deploy/vercel/server "$OUT/cmd/server"
D="$OUT/cmd/server/demo"
mkdir -p "$D/store/keys" "$D/web"
cp "$S/ledger.jsonl" "$S/fixtures.jsonl" "$D/store/"
cp -r "$S/runs" "$D/store/runs"
find "$D/store/runs" -name '.pending-*' -prune -exec rm -rf {} + # never a half-written pack
for k in root-key.pub.pem dev-tsa-root.pem history.jsonl; do cp "$S/keys/$k" "$D/store/keys/"; done
cp -r internal/webui/dist/. "$D/web/"
if grep -rl "PRIVATE KEY" "$D" >/dev/null; then echo "a private key reached the staged demo store" >&2; exit 1; fi
cat >"$OUT/vercel.json" <<'JSON'
{
  "$schema": "https://openapi.vercel.sh/vercel.json",
  "framework": "go"
}
JSON
echo "-- the staged server builds"
(cd "$OUT" && go build -o /dev/null ./cmd/server)
du -sh "$OUT" | cut -f1 | sed 's/^/staged size: /'

if [[ $DEPLOY -eq 1 ]]; then
  [[ -n "${VERCEL_TOKEN:-}" ]] || { echo "--deploy needs VERCEL_TOKEN" >&2; exit 2; }
  echo "== deploy to Vercel (project $PROJECT)"
  cd "$OUT"
  npx --yes "vercel@$VERCEL_CLI_VERSION" link --yes --project "$PROJECT" --token "$VERCEL_TOKEN"
  # One tgz archive instead of one upload per file: the staged project has about 6,000 files and
  # the free plan refuses more than 5,000 file uploads a day (error code api-upload-free,
  # observed 2026-12-16).
  npx --yes "vercel@$VERCEL_CLI_VERSION" deploy --prod --yes --archive=tgz --token "$VERCEL_TOKEN"
fi
