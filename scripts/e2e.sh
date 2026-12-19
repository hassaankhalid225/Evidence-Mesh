#!/usr/bin/env bash
# Browser end-to-end tests of the web app against the real server (see web/README.md, "E2E tests").
#
#   scripts/e2e.sh [-- PLAYWRIGHT ARGS...]   e.g. scripts/e2e.sh -- --grep packs
#
# 1. Builds the web app and emctl, emserver (-tags webui: the app embedded) and emverify.
# 2. Writes a simulated run store with fixed scheduler clocks (`emctl schedule --once --now`,
#    SIMULATED provider only, no network): a week of daily runs of three streams with
#    - one missed day (2026-12-11: a gap slot per stream),
#    - a chat drift that is suspected, confirmed and resolved (FAIL runs on 12-13 and 12-14),
#    - a mail drift that is still open (FAIL run on 12-16, suspected),
#    and a change watcher directory polled from a local feed (two provider changes, one a drift
#    candidate, linked to the chat drift issue).
#    It also writes the public methodology, limitations and key history pages (`emctl public`),
#    opened from disk.
# 3. Starts emserver on a free loopback port (no authentication: read permission only), and a
#    second emserver over the same store with an External Auditor grants file only (ADR-0013 §4):
#    `emctl grants new --token` grants one run, and the auditor test sends that token; a second
#    grant token includes the audit log (`--audit-log`), which this server keeps in a file and
#    signs exports of with the store's signing key (ADR-0021), and the audit log test sends it. A third
#    emserver serves two organisations (`--orgs`, ADR-0018): "alpha" over the same store and watch
#    directory, "beta" over a second, smaller store, each with its own API token file; the
#    organisations test sends each organisation's token. A fourth emserver over the same store
#    signs period packs it generates on request (ADR-0024) with the store's file key
#    (`--pack-key`, the key `emctl schedule` created) and the store's development TSA; its API
#    token file holds one token scoped read + pack:generate, which the generate test sends. A
#    fifth emserver over the same store has SAML 2.0 sign-in (ADR-0025) with a roles file: its
#    identity provider is emtestidp, a test IdP built from internal/samlsp/samltest/emtestidp
#    (never a release binary), on http://localhost while emserver is on http://127.0.0.1, so the
#    IdP's form POST to the ACS is cross-site as in production; the SP key and certificate are made
#    with openssl for this run only. A sixth emserver manages alert routes (ADR-0023, F-WEB-05):
#    an API token with read and alerts:admin, a routes file, plain-http webhooks to loopback
#    allowed (--alert-allow-loopback-webhooks, the one exception to the public-destinations
#    rule), an audit log file, and a local webhook receiver that checks each delivery's HMAC
#    signature. Runs the Playwright tests in web/e2e against them. The servers are always stopped
#    (trap).
#
# Run timestamps are the wall clock of the machine (only the scheduler clock is fixed), so the
# tests read dates and run IDs from the API instead of hard-coding them.
# Browser: Chromium from PLAYWRIGHT_BROWSERS_PATH (pre-installed, or `npx playwright install
# chromium` once). EM_E2E_KEEP=1 keeps the work directory for inspection.
set -euo pipefail
cd "$(dirname "$0")/.."
REPO=$PWD
PW_ARGS=()
if [[ $# -gt 0 ]]; then
  [[ $1 == "--" ]] || { echo "usage: $0 [-- PLAYWRIGHT ARGS...]" >&2; exit 2; }
  shift
  PW_ARGS=("$@")
fi
export GOTOOLCHAIN=${GOTOOLCHAIN:-local}

WORK=$(mktemp -d)
PIDS=()
cleanup() {
  local p
  for p in "${PIDS[@]}"; do kill "$p" 2>/dev/null || true; done
  for p in "${PIDS[@]}"; do wait "$p" 2>/dev/null || true; done
  if [[ ${EM_E2E_KEEP:-0} == 1 ]]; then echo "work directory kept: $WORK"; else rm -rf "$WORK"; fi
}
trap cleanup EXIT

# wait_for_line FILE REGEX: print the first match of REGEX in FILE, waiting up to 20 s for it.
wait_for_line() {
  local i m
  for ((i = 0; i < 200; i++)); do
    if m=$(grep -o -m1 -E "$2" "$1" 2>/dev/null); then
      echo "$m"
      return 0
    fi
    sleep 0.1
  done
  echo "timed out waiting for /$2/ in $1:" >&2
  cat "$1" >&2
  return 1
}

echo "== build the web app and the binaries (emserver with the web app embedded)"
(cd web && npm ci --no-audit --no-fund >/dev/null && npm run build >/dev/null)
mkdir -p "$WORK/bin"
CGO_ENABLED=0 go build -trimpath -tags webui -o "$WORK/bin/" ./cmd/emctl ./cmd/emserver ./cmd/emverify
EMCTL=$WORK/bin/emctl

echo "== simulated store: daily runs 2026-12-09..16, a missed day, a resolved and an open drift"
spec() { # $1 = file, $2 = chat profile, $3 = mail profile
  cat >"$1" <<YAML
apiVersion: evidencemesh.io/v1
kind: Schedule
metadata:
  name: e2e-week
spec:
  confirmDelay: 10m
  streams:
    - {name: sim-chat-core, fixture: "$REPO/fixtures/sim/sim-chat-core.yaml", provider: sim, profile: $2, interval: 24h, lockKey: sim-tenant}
    - {name: sim-files-core, fixture: "$REPO/fixtures/sim/sim-files-core.yaml", provider: sim, profile: baseline, interval: 24h, lockKey: sim-tenant}
    - {name: sim-mail-core, fixture: "$REPO/fixtures/sim/sim-mail-core.yaml", provider: sim, profile: $3, interval: 24h, lockKey: sim-tenant}
YAML
}
spec "$WORK/base.yaml" baseline baseline
spec "$WORK/chat-drift.yaml" edit-flag-removed baseline
spec "$WORK/mail-drift.yaml" baseline deleted-hidden
S=$WORK/store
sched() { "$EMCTL" schedule --spec "$1" --store "$S" --once --now "$2" >/dev/null; }
sched "$WORK/base.yaml" 2026-12-09T09:00:00Z
sched "$WORK/base.yaml" 2026-12-10T09:00:00Z
# no tick on 2026-12-11: one missed slot per stream
sched "$WORK/base.yaml" 2026-12-12T09:00:00Z
sched "$WORK/chat-drift.yaml" 2026-12-13T09:00:00Z # FAIL, drift suspected
sched "$WORK/chat-drift.yaml" 2026-12-13T09:15:00Z # confirmation run: confirmed
sched "$WORK/chat-drift.yaml" 2026-12-14T09:15:00Z # FAIL again
sched "$WORK/base.yaml" 2026-12-15T09:20:00Z       # PASS: resolved
sched "$WORK/mail-drift.yaml" 2026-12-16T09:20:00Z # mail FAIL, drift suspected (open)
for want in '"to":"confirmed"' '"to":"resolved"' '"to":"suspected"' '"reason":"missed"'; do
  grep -q "$want" "$S/ledger.jsonl" || { echo "the e2e store has no $want entry" >&2; exit 1; }
done

echo "== public methodology, known-limitations and key history pages (static files, F-WEB-08, F-EVD-10, ADR-0016)"
# The key history page shows the store's publisher history, checked against its root key and
# development TSA root (emctl created all three with the store's first run).
"$EMCTL" public --out "$WORK/public" --key-history "$S/keys/history.jsonl" --key "$S/keys/root-key.pub.pem" \
  --tsa-root "$S/keys/dev-tsa-root.pem" >/dev/null

echo "== change watcher: poll a local feed, link a change to the chat drift issue"
mkdir -p "$WORK/feed"
cat >"$WORK/feed/changes.xml" <<'XML'
<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>Simulated provider changes (E2E fixture)</title>
<item><guid>sim-change-2</guid><title>Simulated chat: the edited flag is no longer returned</title>
<link>https://example.com/sim/changes/2</link><pubDate>Sun, 13 Dec 2026 08:00:00 GMT</pubDate>
<description>Simulated provider change for the E2E test store. Not a real provider announcement.</description></item>
<item><guid>sim-change-1</guid><title>Simulated files: new optional field</title>
<link>https://example.com/sim/changes/1</link><pubDate>Thu, 10 Dec 2026 08:00:00 GMT</pubDate>
<description>Simulated provider change for the E2E test store. Not a real provider announcement.</description></item>
</channel></rss>
XML
node -e '
const http = require("http"), fs = require("fs");
const body = fs.readFileSync(process.argv[1]);
http.createServer((_, res) => { res.writeHead(200, {"Content-Type": "application/rss+xml"}); res.end(body); })
  .listen(0, "127.0.0.1", function () { console.log("feed listening on port " + this.address().port); });
' "$WORK/feed/changes.xml" >"$WORK/feed.log" 2>&1 &
PIDS+=($!)
FEED_PORT=$(wait_for_line "$WORK/feed.log" 'port [0-9]+' | cut -d' ' -f2)
cat >"$WORK/sources.yaml" <<YAML
apiVersion: evidencemesh.io/v1
kind: WatchSources
spec:
  sources:
    - id: sim-changelog
      providers: [sim]
      kind: feed
      url: "http://127.0.0.1:$FEED_PORT/changes.xml"
      citation: "E2E fixture (scripts/e2e.sh), simulated provider"
YAML
WATCH=$WORK/watch
# --backfill 87600h (ten years): the fixed publication dates are recorded whatever the machine's date.
"$EMCTL" watch poll --sources "$WORK/sources.yaml" --dir "$WATCH" --backfill 87600h >/dev/null
kill "${PIDS[-1]}" && wait "${PIDS[-1]}" 2>/dev/null || true
unset 'PIDS[-1]'
CHANGE=$(grep 'no longer returned' "$WATCH/changes.jsonl" | grep -o '"id":"[^"]*"' | head -n 1 | cut -d'"' -f4)
SIG=$(grep -o '"signature":"MEAN-002|general|m-edited||edited"' "$S/ledger.jsonl" | head -n 1 | cut -d'"' -f4)
[[ -n "$CHANGE" && -n "$SIG" ]] || { echo "no change or drift signature to link" >&2; exit 1; }
"$EMCTL" watch link --dir "$WATCH" --change "$CHANGE" --stream sim/chat/sim-chat-core/sim-list-all --signature "$SIG" \
  --type candidate --linker "E2E fixture" --rationale "Simulated change linked by scripts/e2e.sh" >/dev/null

echo "== start emserver (loopback, free port, no authentication)"
"$WORK/bin/emserver" --store "$S" --watch-dir "$WATCH" --addr 127.0.0.1:0 >"$WORK/emserver.log" 2>&1 &
PIDS+=($!)
BASE_URL=$(wait_for_line "$WORK/emserver.log" 'addr=http://127\.0\.0\.1:[0-9]+' | cut -d= -f2)
grep -q 'webApp=true' "$WORK/emserver.log" || { echo "emserver does not serve the web app" >&2; exit 1; }
echo "emserver at $BASE_URL"

echo "== auditor emserver: a grant token for one run (External Auditor grants, F-ADM-08)"
mapfile -t E2E_RUNS < <(grep -o '"runId":"run_[0-9a-f]*"' "$S/ledger.jsonl" | cut -d'"' -f4 | awk '!seen[$0]++' | head -n 2)
[[ ${#E2E_RUNS[@]} -eq 2 ]] || { echo "the e2e store has fewer than two runs" >&2; exit 1; }
AUDITOR_TOKEN=$("$EMCTL" grants new --name e2e-auditor --file "$WORK/grants.jsonl" --token --run "${E2E_RUNS[0]}" --store "$S" 2>/dev/null)
AUDIT_TOKEN=$("$EMCTL" grants new --name e2e-audit --file "$WORK/grants.jsonl" --token --audit-log 2>/dev/null)
"$WORK/bin/emserver" --store "$S" --auditor-grants "$WORK/grants.jsonl" --audit-log "$WORK/audit/audit.jsonl" \
  --audit-key "$S/keys/signing-key.pem" --addr 127.0.0.1:0 >"$WORK/emserver-auditor.log" 2>&1 &
PIDS+=($!)
AUDITOR_URL=$(wait_for_line "$WORK/emserver-auditor.log" 'addr=http://127\.0\.0\.1:[0-9]+' | cut -d= -f2)
echo "auditor emserver at $AUDITOR_URL (grant for ${E2E_RUNS[0]})"

echo "== two-organisation emserver (ADR-0018): alpha = this store, beta = a second store; one token each"
BETA=$WORK/beta-store
cat >"$WORK/beta.yaml" <<YAML
apiVersion: evidencemesh.io/v1
kind: Schedule
metadata:
  name: e2e-beta
spec:
  confirmDelay: 10m
  streams:
    - {name: sim-files-core, fixture: "$REPO/fixtures/sim/sim-files-core.yaml", provider: sim, profile: baseline, interval: 24h, lockKey: sim-tenant}
YAML
"$EMCTL" schedule --spec "$WORK/beta.yaml" --store "$BETA" --once --now 2026-12-14T10:00:00Z >/dev/null
mkdir -p "$WORK/orgs"
ALPHA_TOKEN=$("$EMCTL" tokens new --name alpha-e2e --file "$WORK/orgs/alpha-tokens.jsonl" 2>/dev/null)
BETA_TOKEN=$("$EMCTL" tokens new --name beta-e2e --file "$WORK/orgs/beta-tokens.jsonl" 2>/dev/null)
cat >"$WORK/orgs/orgs.json" <<JSON
{"version": 1, "organisations": [
  {"id": "alpha", "name": "Alpha Lab (E2E)", "store": "$S", "watchDir": "$WATCH", "apiTokens": "alpha-tokens.jsonl"},
  {"id": "beta", "name": "Beta Lab (E2E)", "store": "$BETA", "apiTokens": "beta-tokens.jsonl"}
]}
JSON
"$EMCTL" orgs check --config "$WORK/orgs/orgs.json" >/dev/null
"$WORK/bin/emserver" --orgs "$WORK/orgs/orgs.json" --addr 127.0.0.1:0 >"$WORK/emserver-orgs.log" 2>&1 &
PIDS+=($!)
ORGS_URL=$(wait_for_line "$WORK/emserver-orgs.log" 'addr=http://127\.0\.0\.1:[0-9]+' | cut -d= -f2)
echo "two-organisation emserver at $ORGS_URL"

echo "== pack generation emserver (ADR-0024): the store's file key, a token with pack:generate"
mkdir -p "$WORK/gen"
GEN_TOKEN=$("$EMCTL" tokens new --name e2e-generate --file "$WORK/gen/tokens.jsonl" --scope read --scope pack:generate 2>/dev/null)
"$WORK/bin/emserver" --store "$S" --api-tokens "$WORK/gen/tokens.jsonl" --pack-key "$S/keys/signing-key.pem" \
  --addr 127.0.0.1:0 >"$WORK/emserver-gen.log" 2>&1 &
PIDS+=($!)
GEN_URL=$(wait_for_line "$WORK/emserver-gen.log" 'addr=http://127\.0\.0\.1:[0-9]+' | cut -d= -f2)
echo "pack generation emserver at $GEN_URL"

echo "== SAML emserver (ADR-0025): test IdP on localhost, emserver on 127.0.0.1"
mkdir -p "$WORK/saml"
go build -trimpath -o "$WORK/bin/" ./internal/samlsp/samltest/emtestidp
openssl req -x509 -newkey rsa:2048 -nodes -sha256 -days 2 -subj "/CN=EvidenceMesh E2E SP (test only)" \
  -keyout "$WORK/saml/sp.key" -out "$WORK/saml/sp.crt" 2>/dev/null
chmod 600 "$WORK/saml/sp.key"
"$WORK/bin/emtestidp" --sp-cert "$WORK/saml/sp.crt" --metadata-out "$WORK/saml/idp.xml" --listen 127.0.0.1:0 --host localhost \
  --name-id alice@example.com --email alice@example.com --display-name "Alice Example" >"$WORK/emtestidp.log" 2>&1 &
PIDS+=($!)
SAML_IDP_URL=$(wait_for_line "$WORK/emtestidp.log" 'http://localhost:[0-9]+')
# emserver must know its own ACS URL before it listens: take a free loopback port first.
SAML_PORT=$(node -e 'const s = require("net").createServer().listen(0, "127.0.0.1", () => { console.log(s.address().port); s.close(); });')
cat >"$WORK/saml/roles.json" <<JSON
{"version": 1, "people": [{"subject": "saml:alice@example.com", "role": "Owner"}]}
JSON
"$WORK/bin/emserver" --store "$S" --watch-dir "$WATCH" --addr "127.0.0.1:$SAML_PORT" --roles "$WORK/saml/roles.json" \
  --saml-idp-metadata "$WORK/saml/idp.xml" --saml-acs-url "http://127.0.0.1:$SAML_PORT/auth/saml/acs" \
  --saml-sp-key "$WORK/saml/sp.key" --saml-sp-cert "$WORK/saml/sp.crt" \
  --saml-email-attribute urn:oid:0.9.2342.19200300.100.1.3 --saml-name-attribute urn:oid:2.16.840.1.113730.3.1.241 \
  >"$WORK/emserver-saml.log" 2>&1 &
PIDS+=($!)
SAML_URL=$(wait_for_line "$WORK/emserver-saml.log" 'addr=http://127\.0\.0\.1:[0-9]+' | cut -d= -f2)
grep -q 'SAML sign-in enabled' "$WORK/emserver-saml.log" || { echo "emserver did not enable SAML" >&2; exit 1; }
echo "SAML emserver at $SAML_URL, test IdP at $SAML_IDP_URL"

echo "== admin emserver (ADR-0023): alert routes managed in the app, a signed test alert to a local receiver"
ADMIN=$WORK/admin
mkdir -p "$ADMIN"
cp -R "$S" "$ADMIN/store" # the test alert's delivery history goes into this copy only
ADMIN_TOKEN=$("$EMCTL" tokens new --name e2e-admin --file "$ADMIN/tokens.jsonl" --scope read --scope alerts:admin 2>/dev/null)
# A random signing secret for this run only, in the environment variable the route names.
EVIDENCEMESH_ALERT_E2E_SECRET=$(node -e 'console.log(require("crypto").randomBytes(32).toString("hex"))')
export EVIDENCEMESH_ALERT_E2E_SECRET
# The receiver accepts POST /hook, checks X-EvidenceMesh-Signature (HMAC-SHA256 over
# "<timestamp>.<raw body>", ALERTS.md) and lists what it received at GET /received.
node -e '
const http = require("http"), crypto = require("crypto");
const secret = process.env.EVIDENCEMESH_ALERT_E2E_SECRET, got = [];
http.createServer((req, res) => {
  if (req.method === "GET" && req.url === "/received") {
    res.writeHead(200, {"Content-Type": "application/json"}); res.end(JSON.stringify(got)); return;
  }
  const chunks = [];
  req.on("data", (c) => chunks.push(c));
  req.on("end", () => {
    const body = Buffer.concat(chunks), ts = req.headers["x-evidencemesh-timestamp"] || "";
    const want = "v1=" + crypto.createHmac("sha256", secret).update(ts + ".").update(body).digest("hex");
    const sig = String(req.headers["x-evidencemesh-signature"] || "");
    const verified = sig.length === want.length && crypto.timingSafeEqual(Buffer.from(sig), Buffer.from(want));
    let kind = "";
    try { kind = JSON.parse(body.toString("utf8")).kind || ""; } catch {}
    got.push({path: req.url, verified, kind, alertId: req.headers["x-evidencemesh-alert-id"] || ""});
    res.writeHead(verified ? 204 : 401); res.end();
  });
}).listen(0, "127.0.0.1", function () { console.log("receiver listening on port " + this.address().port); });
' >"$ADMIN/receiver.log" 2>&1 &
PIDS+=($!)
RECEIVER_PORT=$(wait_for_line "$ADMIN/receiver.log" 'port [0-9]+' | cut -d' ' -f2)
"$WORK/bin/emserver" --store "$ADMIN/store" --api-tokens "$ADMIN/tokens.jsonl" --alert-routes "$ADMIN/alert-routes.yaml" \
  --alert-allow-loopback-webhooks --audit-log "$ADMIN/audit.jsonl" --addr 127.0.0.1:0 >"$WORK/emserver-admin.log" 2>&1 &
PIDS+=($!)
ADMIN_URL=$(wait_for_line "$WORK/emserver-admin.log" 'addr=http://127\.0\.0\.1:[0-9]+' | cut -d= -f2)
echo "admin emserver at $ADMIN_URL (receiver on port $RECEIVER_PORT)"

echo "== Playwright tests"
(
  cd web
  EM_E2E_BASE_URL=$BASE_URL EM_E2E_STORE=$S EM_E2E_EMVERIFY=$WORK/bin/emverify EM_E2E_PUBLIC_DIR=$WORK/public \
    EM_E2E_AUDITOR_URL=$AUDITOR_URL EM_E2E_AUDITOR_TOKEN=$AUDITOR_TOKEN EM_E2E_AUDITOR_RUN=${E2E_RUNS[0]} \
    EM_E2E_AUDITOR_OTHER_RUN=${E2E_RUNS[1]} EM_E2E_AUDIT_TOKEN=$AUDIT_TOKEN EM_E2E_ORGS_URL=$ORGS_URL EM_E2E_ALPHA_TOKEN=$ALPHA_TOKEN \
    EM_E2E_BETA_TOKEN=$BETA_TOKEN EM_E2E_BETA_STORE=$BETA EM_E2E_GEN_URL=$GEN_URL EM_E2E_GEN_TOKEN=$GEN_TOKEN \
    EM_E2E_SAML_URL=$SAML_URL EM_E2E_SAML_IDP_URL=$SAML_IDP_URL \
    EM_E2E_ADMIN_URL=$ADMIN_URL EM_E2E_ADMIN_TOKEN=$ADMIN_TOKEN \
    EM_E2E_RECEIVER_URL=http://127.0.0.1:$RECEIVER_PORT EM_E2E_ADMIN_AUDIT_LOG=$ADMIN/audit.jsonl \
    npx playwright test --trace off "${PW_ARGS[@]}"
)
echo "E2E OK"
