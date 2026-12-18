#!/usr/bin/env bash
# Offline end-to-end demo and CI acceptance check:
#   pre-registered signed plan -> seed -> signed seed record -> collect -> reconcile -> signed,
#   timestamped pack -> verify
# then proves three things a reviewer cares about:
#   1. a clean run PASSes and verifies with independently supplied trust,
#   2. a single changed byte in a pack is detected, and one collected message is proven part of the
#      sealed run by an item inclusion proof, without the rest of the pack; a pack's timestamps are
#      renewed for the long-term archive and a change made after the renewal is detected,
#   3. a provider behaviour change after seeding is detected (FAIL) and the FAIL pack verifies,
#      while seeded data lost from the tenant is SEED_INCOMPLETE (seed verification), never FAIL,
#      eventual consistency inside the settle window is waited out, and data lost during
#      collection is tenant-instability-suspected (stability re-read),
#   4. the scheduler re-tests a suspected drift soon after, instead of a whole interval later.
# No network access and no credentials are needed.
#
# DEMO_ARTIFACTS=DIR keeps the report PDFs (DIR/pdf) and the drift and changelog feeds (DIR/feeds)
# for the external validators run in CI (scripts/verapdf.sh, scripts/feedvalidate.sh).
set -euo pipefail
cd "$(dirname "$0")/.."

BIN=${BIN:-bin}
if [[ ! -x "$BIN/emctl" || ! -x "$BIN/emverify" ]] || ! "$BIN/emctl" help 2>&1 | grep -q '^  archive ' || ! "$BIN/emctl" help 2>&1 | grep -q '^  tenant '; then
  make build >/dev/null # missing, or built before the archive or tenant command existed
fi
WORK=$(mktemp -d)
LOOPSERVE_PID=
trap '[[ -z "$LOOPSERVE_PID" ]] || kill "$LOOPSERVE_PID" 2>/dev/null; rm -rf "$WORK"' EXIT

step() { printf '\n== %s\n' "$*"; }
fail() { printf 'DEMO FAILED: %s\n' "$*" >&2; exit 1; }
verdict_of() { grep -o '"overallVerdict": *"[A-Z_]*"' "$1/summary.json" | grep -o '[A-Z_]*"$' | tr -d '"'; }
# keep KIND FILE...: copy files to $DEMO_ARTIFACTS/KIND when DEMO_ARTIFACTS is set.
keep() {
  [[ -n "${DEMO_ARTIFACTS:-}" ]] || return 0
  local kind=$1
  shift
  mkdir -p "$DEMO_ARTIFACTS/$kind"
  cp "$@" "$DEMO_ARTIFACTS/$kind/"
}

step "1. Validate fixtures"
"$BIN/emctl" fixtures validate fixtures/sim fixtures/m365 fixtures/slack fixtures/gmail \
  fixtures/probes/sim fixtures/probes/m365 fixtures/probes/slack fixtures/probes/gmail fixtures/canary

step "2. Clean run (provider behaves as at seeding time)"
"$BIN/emctl" demo --out "$WORK/clean"
[[ "$(verdict_of "$WORK/clean")" == PASS ]] || fail "clean run did not PASS"

step "2b. The same test one step at a time (F-CLI-01): seed -> collect -> reconcile, sharing a run directory"
STEPS="$WORK/steps"
"$BIN/emctl" seed --fixtures fixtures/sim/sim-mail-core.yaml --out "$STEPS" --drift page-off-by-one
[[ -f "$STEPS/sim-mail-core/plan.dsse.json" && ! -f "$STEPS/sim-mail-core/manifest.json" ]] || fail "seed did not stop after the signed plan"
if "$BIN/emctl" reconcile --out "$STEPS" 2>/dev/null; then fail "reconcile ran before collect"; fi
"$BIN/emctl" collect --out "$STEPS"
"$BIN/emctl" reconcile --out "$STEPS"
[[ "$(verdict_of "$STEPS")" == FAIL ]] || fail "step-by-step run did not detect the page boundary loss"
if "$BIN/emctl" collect --out "$STEPS" 2>/dev/null; then fail "a second collect of the same run was accepted"; fi
"$BIN/emverify" --key "$STEPS/keys/signing-key.pub.pem" --tsa-root "$STEPS/dev-tsa-root.pem" "$STEPS/sim-mail-core" >"$WORK/steps-verify.txt" \
  || { cat "$WORK/steps-verify.txt"; fail "the step-by-step pack does not verify"; }
tail -1 "$WORK/steps-verify.txt"
# The step-by-step run records the run record (V22) and the pre-registration (V23) too.
grep -E '^\[PASS\] V22' "$WORK/steps-verify.txt" || fail "V22: the step-by-step run has no valid run record"
grep -E '^\[PASS\] V23' "$WORK/steps-verify.txt" || fail "V23: the step-by-step run was not pre-registered"

step "3. Verify offline with independently supplied key and TSA root"
KEY="$WORK/clean/keys/signing-key.pub.pem"
ROOT="$WORK/clean/dev-tsa-root.pem"
for pack in "$WORK"/clean/sim-*; do
  "$BIN/emverify" --key "$KEY" --tsa-root "$ROOT" "$pack" | tail -1
done
# The run record is sealed and checked (V22), and the plan was pre-registered (signed and
# time-stamped) before the first seed request (V23, ADR-0026).
"$BIN/emverify" --key "$KEY" --tsa-root "$ROOT" "$WORK/clean/sim-mail-core" >"$WORK/clean-verify.txt" \
  || { cat "$WORK/clean-verify.txt"; fail "the clean mail pack does not verify"; }
grep -E '^\[PASS\] V22' "$WORK/clean-verify.txt" || fail "V22: the run record was not verified"
grep -E '^\[PASS\] V23' "$WORK/clean-verify.txt" || fail "V23: the plan was not shown to precede seeding"

step "4. Tamper with one byte of a collected record: verification must fail"
cp -r "$WORK/clean/sim-mail-core" "$WORK/tampered"
chmod -R u+w "$WORK/tampered"
sed -i '0,/"subject"/s/"subject"/"subjecT"/' "$WORK/tampered/collection.json"
if "$BIN/emverify" --key "$KEY" --tsa-root "$ROOT" "$WORK/tampered" >"$WORK/tampered.txt"; then
  fail "tampered pack verified"
fi
grep '^\[FAIL\]' "$WORK/tampered.txt" || true
echo "tampering detected (exit status 1), as required"

step "4b. Inclusion proof for one message: checked without the rest of the pack (FR-EVD-13)"
MAILPACK="$WORK/clean/sim-mail-core"
"$BIN/emctl" proof --pack "$MAILPACK" --index 3 --out "$WORK/item.proof.json" --key "$KEY" --tsa-root "$ROOT" | tee "$WORK/proof.out"
ITEM=$(sed -n 's/.*(item "\([^"]*\)".*/\1/p' "$WORK/proof.out")
[[ -n "$ITEM" ]] || fail "no item key in the proof export output"
grep -q 'captures/' "$WORK/item.proof.json" && fail "the proof carries raw captures"
"$BIN/emverify" --proof "$WORK/item.proof.json" --item "$ITEM" --key "$KEY" --tsa-root "$ROOT" | grep -E '^\[.*I1[12]|RESULT' \
  || fail "item proof did not verify"
sed '0,/"kind": "/s//"kind": "x/' "$WORK/item.proof.json" >"$WORK/item-tampered.proof.json"
if "$BIN/emverify" --proof "$WORK/item-tampered.proof.json" --key "$KEY" --tsa-root "$ROOT" >/dev/null; then
  fail "a proof with a changed item verified"
fi
OTHER_RUN=$(grep -o '"runId":"run_[0-9a-f]*"' "$WORK/clean/sim-chat-core/manifest.json" | cut -d'"' -f4)
if "$BIN/emverify" --proof "$WORK/item.proof.json" --run "$OTHER_RUN" --key "$KEY" --tsa-root "$ROOT" >/dev/null; then
  fail "a proof was accepted for another run"
fi
echo "changed item and wrong run rejected, as required"

step "4c. Long-term archive: renew a pack's timestamps without changing it (F-EVD-13, ADR-0022)"
# The demo's development TSA (kept in the output's keys directory) renews the pack, so the same --tsa-root
# covers the original and the renewal. A real archive renews with an external TSA (--tsa-url).
cp -r "$WORK/clean/sim-files-core" "$WORK/renewed"
chmod -R u+w "$WORK/renewed"
"$BIN/emctl" archive renew "$WORK/renewed" --dev-tsa "$WORK/clean/keys" --key "$KEY" --tsa-root "$ROOT" \
  || fail "archive renewal failed"
"$BIN/emverify" --key "$KEY" --tsa-root "$ROOT" "$WORK/renewed" | grep -E '^\[.*V21|RESULT' \
  || fail "renewed pack did not verify"
"$BIN/emctl" archive status "$WORK/renewed" --tsa-root "$ROOT" | grep 'renew before' || fail "no renew-before date"
echo "changed after renewal" >>"$WORK/renewed/VERIFY.md"
if "$BIN/emverify" --key "$KEY" --tsa-root "$ROOT" "$WORK/renewed" >"$WORK/renewed.txt"; then
  fail "a pack changed after renewal verified"
fi
grep '^\[FAIL\] V21' "$WORK/renewed.txt" || fail "V21 did not report the change"
echo "a change made after the renewal is detected (V21), as required"

step "5. Provider drift after seeding: edit flag silently removed from the API"
"$BIN/emctl" demo --out "$WORK/drift" --drift edit-flag-removed
[[ "$(verdict_of "$WORK/drift")" == FAIL ]] || fail "drift was not detected"
"$BIN/emverify" "$WORK/drift/sim-chat-core" | tail -1
"$BIN/emctl" report --pack "$WORK/drift/sim-chat-core" --out "$WORK/drift-report.html" \
  --key "$WORK/drift/keys/signing-key.pub.pem" --tsa-root "$WORK/drift/dev-tsa-root.pem" --pdf
[[ "$(head -c 5 "$WORK/drift-report.pdf")" == "%PDF-" ]] || fail "run report PDF not written"
if "$BIN/emctl" report --pack "$WORK/tampered" --out "$WORK/x.html" >/dev/null 2>&1; then
  fail "report produced for a tampered pack"
fi
echo "report refused for the tampered pack, as required"
if [[ -n "${DEMO_KEEP:-}" ]]; then cp "$WORK/drift-report.html" "$DEMO_KEEP"; fi
keep pdf "$WORK/drift-report.pdf"

step "5b. Seed verification: a seeded item lost from the tenant after seeding is SEED_INCOMPLETE, not FAIL"
"$BIN/emctl" demo --out "$WORK/seedlost" --drift seed-item-lost | grep -E '^run'
[[ "$(verdict_of "$WORK/seedlost")" == SEED_INCOMPLETE ]] || fail "lost seed data was not reported as SEED_INCOMPLETE"
"$BIN/emverify" "$WORK/seedlost/sim-chat-core" | tail -2

step "5c. Settle window and stability re-read (FR-SEED-02, FR-SEED-05)"
# Items readable only 1 s after they were written: the read-back waits inside the simulator's
# pre-registered 2 s settle window and the run is scored as usual.
"$BIN/emctl" demo --out "$WORK/lag" --drift visibility-lag-within-settle | grep -E '^(run|settle)'
[[ "$(verdict_of "$WORK/lag")" == PASS ]] || fail "eventual consistency inside the settle window was not scored normally"
# Seeded items lost from the tenant during collection: the re-read after collection does not find
# them either, so they are tenant-instability-suspected (SEED_INCOMPLETE), not provider drift.
"$BIN/emctl" demo --out "$WORK/unstable" --drift seed-item-lost-during-collection | grep -E '^(run|stability)'
[[ "$(verdict_of "$WORK/unstable")" == SEED_INCOMPLETE ]] || fail "tenant instability was not reported as SEED_INCOMPLETE"
"$BIN/emverify" "$WORK/unstable/sim-chat-core" | grep -q 'tenant-instability-suspected' || fail "verifier does not show the stability re-read"

echo "-- silent-cap probe (PRD FR-FIX-05): cap-1 and cap return everything; cap+1 loses one item silently,"
echo "   which the documented cap classes expected (FR-ENG-04, rule set rs-1.4.0): listed, not a failure"
"$BIN/emctl" probe caps --coverage | grep -c '^covered' | sed 's/^/caps with a probe crossing them: /'
"$BIN/emctl" probe caps || fail "the simulator's silent cap did not behave as the registry documents"
if "$BIN/emctl" probe caps --drift baseline >/dev/null 2>&1; then fail "a missing cap was not reported"; fi
echo "with the cap absent the probe reports a difference, as required"
"$BIN/emctl" demo --fixtures fixtures/probes/sim --out "$WORK/cap" --drift silent-listing-cap | grep -E '^(limits|run)'
[[ "$(verdict_of "$WORK/cap")" == PASS ]] || fail "the item beyond the documented cap failed the run"
grep -q '"COMP-001": 1' "$WORK/cap/summary.json" || fail "the item beyond the documented cap is not listed"
"$BIN/emverify" "$WORK/cap/sim-chat-listing-cap" | grep -q 'pack verified' || fail "the listing-cap pack does not verify"

step "6. Drift ledger: suspected -> confirmed -> resolved across runs (kept in a run store)"
STORE="$WORK/store"
L="$STORE/ledger.jsonl"
for profile in baseline edit-flag-removed edit-flag-removed baseline; do
  echo "-- run with provider behaviour: $profile"
  "$BIN/emctl" demo --out "$WORK/ledger-runs" --store "$STORE" --drift "$profile" | grep -E '^drift' || true
done
"$BIN/emctl" drift --ledger "$L"
grep -q '"to":"confirmed"' "$L" || fail "drift was never confirmed"
grep -q '"to":"resolved"' "$L" || fail "drift was never resolved"
cp "$L" "$WORK/ledger-edited.jsonl"
sed -i '0,/"verdict":"FAIL"/s//"verdict":"PASS"/' "$WORK/ledger-edited.jsonl"
if "$BIN/emctl" drift --ledger "$WORK/ledger-edited.jsonl" >/dev/null 2>&1; then fail "edited ledger accepted"; fi
echo "edited ledger rejected, as required"

step "7. Period Validation Evidence Pack: every run in the period, the ledger, one signed index"
"$BIN/emctl" bundle --store "$STORE" --out "$WORK/period"
"$BIN/emverify" --key "$STORE/keys/root-key.pub.pem" --tsa-root "$STORE/keys/dev-tsa-root.pem" "$WORK/period" \
  | grep -E '^\[|RESULT' || fail "period pack did not verify"
echo "-- hide a failing run from the period pack"
cp -r "$WORK/period" "$WORK/period-hidden"
FAILRUN=$(grep -l '"verdict": *"FAIL"' "$WORK"/period-hidden/runs/*/manifest.json | sed -n 1p | xargs dirname)
[[ -n "$FAILRUN" ]] || fail "no failing run found to hide"
rm -rf "$FAILRUN"
if "$BIN/emverify" --key "$STORE/keys/root-key.pub.pem" --tsa-root "$STORE/keys/dev-tsa-root.pem" "$WORK/period-hidden" >/dev/null; then
  fail "period pack with a hidden failing run verified"
fi
echo "period pack with a hidden failing run rejected, as required"
echo "-- publish today's ledger head (signed, time-stamped; NFR-REL-01)"
"$BIN/emctl" heads --store "$STORE" | sed -n 1p # sed reads all input: no SIGPIPE under pipefail
echo "-- the publisher rebuilds its ledger without the latest entries and signs a new pack: P11 catches it"
cp -r "$STORE" "$WORK/store-rebuilt"
head -n "$(( $(wc -l < "$STORE/ledger.jsonl") - 2 ))" "$STORE/ledger.jsonl" > "$WORK/store-rebuilt/ledger.jsonl"
"$BIN/emctl" bundle --store "$WORK/store-rebuilt" --out "$WORK/period-rebuilt" >/dev/null
"$BIN/emverify" --key "$STORE/keys/root-key.pub.pem" --tsa-root "$STORE/keys/dev-tsa-root.pem" "$WORK/period-rebuilt" >/dev/null \
  || fail "the rebuilt pack should pass P01-P09 on its own"
if REBUILT=$("$BIN/emverify" --key "$STORE/keys/root-key.pub.pem" --tsa-root "$STORE/keys/dev-tsa-root.pem" \
  --heads "$STORE/heads.jsonl" "$WORK/period-rebuilt"); then
  fail "a pack from a rebuilt ledger passed the published-head check"
fi
grep -E '^\[.*P11' <<<"$REBUILT" || fail "P11 not reported"
echo "pack from a rebuilt ledger rejected against the published head, as required"
echo "-- rotate the publisher key (signed key history); earlier packs stay verifiable"
sleep 1 # time-stamps have one-second resolution: keep the earlier runs clearly before the rotation
"$BIN/emctl" keys rotate --dir "$STORE/keys" --reason "demo rotation" | sed -n 1p
"$BIN/emctl" keys show --dir "$STORE/keys"
echo "-- next period: one more run with the new key, a second pack, and continuity with the first (P10)"
"$BIN/emctl" demo --out "$WORK/ledger-runs" --store "$STORE" --fixtures fixtures/sim >/dev/null
"$BIN/emctl" bundle --store "$STORE" --out "$WORK/period2" >/dev/null
"$BIN/emverify" --key "$STORE/keys/root-key.pub.pem" --tsa-root "$STORE/keys/dev-tsa-root.pem" \
  --key-history "$STORE/keys/history.jsonl" --previous "$WORK/period" --heads "$STORE/heads.jsonl" "$WORK/period2" \
  | grep -E '^\[.*(P02|P08|P10|P11)|RESULT' || fail "second period pack (runs signed by two keys) does not verify, continue the first or extend the published head"
"$BIN/emctl" report --period "$WORK/period2" --previous "$WORK/period" --heads "$STORE/heads.jsonl" --key "$STORE/keys/root-key.pub.pem" \
  --tsa-root "$STORE/keys/dev-tsa-root.pem" --key-history "$STORE/keys/history.jsonl" --pdf
grep -q "Period Validation Evidence Report" "$WORK/period2.report.html" || fail "period report not written"
grep -q "Published ledger heads checked (P11)" "$WORK/period2.report.html" || fail "period report lacks the P11 result"
[[ "$(head -c 5 "$WORK/period2.report.pdf")" == "%PDF-" ]] || fail "period report PDF not written"
keep pdf "$WORK/period2.report.pdf"

step "8. Scheduler: a suspected drift is re-collected 10 minutes later, not a day later (simulated clock)"
SSTORE="$WORK/sched-store"
cat >"$WORK/schedule.yaml" <<EOF
apiVersion: evidencemesh.io/v1
kind: Schedule
metadata:
  name: demo-drift
spec:
  confirmDelay: 10m
  streams:
    - name: chat
      fixture: "$PWD/fixtures/sim/sim-chat-core.yaml"
      provider: sim
      profile: edit-flag-removed
      interval: 24h
      lockKey: sim-tenant
EOF
echo "-- first pass at 09:00: the daily run suspects drift and schedules a confirmation run"
"$BIN/emctl" schedule --spec "$WORK/schedule.yaml" --store "$SSTORE" --once --now 2026-12-15T09:00:00Z \
  | grep -E '^(enqueue|done|drift)'
echo "-- second pass at 09:15: only the confirmation run is due"
"$BIN/emctl" schedule --spec "$WORK/schedule.yaml" --store "$SSTORE" --once --now 2026-12-15T09:15:00Z --alerts \
  | grep -E '^(start|done|drift|ALERT)' | tee "$WORK/sched2.out"
grep -q '^ALERT high' "$WORK/sched2.out" || fail "no high-severity alert for the confirmed drift"
grep -q '"to":"confirmed"' "$SSTORE/ledger.jsonl" || fail "the confirmation run did not confirm the drift"
[[ $(find "$SSTORE/runs" -mindepth 1 -maxdepth 1 | wc -l) -eq 2 ]] || fail "expected exactly 2 scheduled runs"
echo "drift confirmed by a scheduled confirmation run, 15 minutes after it was first suspected"
echo "-- weekly drift report for the week of the confirmation run (FR-ALR-04)"
LAST_AT=$(tail -1 "$SSTORE/ledger.jsonl" | grep -o '"observation":{"at":"[^"]*"' | cut -d'"' -f6)
WEEK=$(date -u -d "$LAST_AT" +%G-W%V 2>/dev/null || date -u -j -f '%Y-%m-%dT%H:%M:%SZ' "$LAST_AT" +%G-W%V) # GNU or BSD date
"$BIN/emctl" weekly --store "$SSTORE" --week "$WEEK" --out "$WORK/weekly"
grep -q '"status": "drift-detected"' "$WORK/weekly/weekly-$WEEK.json" || fail "weekly report does not show the confirmed drift"
[[ "$(head -c 5 "$WORK/weekly/weekly-$WEEK.pdf")" == "%PDF-" ]] || fail "weekly report PDF not written"
echo "-- the weekly PDF is deterministic: the same ledger gives a byte-identical file"
"$BIN/emctl" weekly --store "$SSTORE" --week "$WEEK" --out "$WORK/weekly-again" >/dev/null
cmp -s "$WORK/weekly/weekly-$WEEK.pdf" "$WORK/weekly-again/weekly-$WEEK.pdf" || fail "weekly PDF differs between two renders"
grep -aq '<pdfaid:part>2</pdfaid:part>' "$WORK/weekly/weekly-$WEEK.pdf" || fail "weekly PDF does not declare PDF/A-2"
keep pdf "$WORK/weekly/weekly-$WEEK.pdf"

step "9. Customer templates: separate, unsigned, to be completed and signed by the customer (FR-EVD-10)"
EVENT=$(grep -o '"signature":"[^"]*","stream":"[^"]*","to":"confirmed"' "$L" | sed -n 1p) # canonical JSON: sorted keys
SIG=$(cut -d'"' -f4 <<<"$EVENT")
STREAM=$(cut -d'"' -f8 <<<"$EVENT")
"$BIN/emctl" templates --out "$WORK/templates" --period "$WORK/period" --stream "$STREAM" --signature "$SIG" \
  --key "$STORE/keys/root-key.pub.pem" --tsa-root "$STORE/keys/dev-tsa-root.pem"
for t in end-user-requirements statement-of-completion impact-assessment reviewer-attestation; do
  grep -q 'To be completed and signed by the customer' "$WORK/templates/$t.md" || fail "$t.md lacks the customer notice"
  [[ "$(head -c 2 "$WORK/templates/$t.docx")" == PK ]] || fail "$t.docx is not a DOCX (zip) file"
done
grep -qF "### Recorded transitions" "$WORK/templates/impact-assessment.md" || fail "impact assessment not pre-filled with the drift issue"
if "$BIN/emctl" templates --out "$WORK/templates-bad" --pack "$WORK/tampered" >/dev/null 2>&1; then
  fail "templates pre-filled from a tampered pack"
fi
echo "templates refused for the tampered pack, as required"

step "9b. Change Event of the confirmed drift (FR-DRF-08): JSON + HTML, customer fields empty"
CE_TRUST=(--key "$STORE/keys/root-key.pub.pem" --tsa-root "$STORE/keys/dev-tsa-root.pem" --key-history "$STORE/keys/history.jsonl")
"$BIN/emctl" changeevent --store "$STORE" --stream "$STREAM" --signature "$SIG" --out "$WORK/change-event" "${CE_TRUST[@]}"
CE_JSON=$(ls "$WORK"/change-event/change-event-ce_*.json)
grep -q '"schema": "https://evidencemesh.io/schemas/change-event/v1"' "$CE_JSON" || fail "change event JSON has no schema"
[[ $(grep -c '"suppliedBy": "customer"' "$CE_JSON") -eq 8 && $(grep -c '"value": null' "$CE_JSON") -eq 8 ]] \
  || fail "change event customer-decision fields are not all present and empty"
[[ -s "${CE_JSON%.json}.html" ]] || fail "change event HTML not written"
"$BIN/emctl" changeevent --store "$STORE" --stream "$STREAM" --signature "$SIG" --out "$WORK/change-event-again" "${CE_TRUST[@]}" >/dev/null
cmp -s "$CE_JSON" "$WORK/change-event-again/$(basename "$CE_JSON")" || fail "change event JSON differs between two exports"
cp -r "$STORE" "$WORK/store-tampered"
sed -i '1s/"observation":{"at":"2/"observation":{"at":"1/' "$WORK/store-tampered/ledger.jsonl" # canonical JSON: sorted keys
cmp -s "$L" "$WORK/store-tampered/ledger.jsonl" && fail "the ledger was not changed for the tamper test"
if "$BIN/emctl" changeevent --store "$WORK/store-tampered" --stream "$STREAM" --signature "$SIG" --out "$WORK/ce-bad" "${CE_TRUST[@]}" >/dev/null 2>&1; then
  fail "change event exported from a tampered ledger"
fi
echo "change event deterministic, and refused for a tampered ledger, as required"

step "9c. Public methodology and known-limitations pages (F-WEB-08): generated, deterministic"
"$BIN/emctl" public --out "$WORK/public" | sed -n 1,2p
"$BIN/emctl" public --out "$WORK/public-again" >/dev/null
for page in methodology.html limitations.html; do
  cmp -s "$WORK/public/$page" "$WORK/public-again/$page" || fail "$page differs between two runs"
done
grep -q '(accessed 20[0-9][0-9]-[0-9][0-9]-[0-9][0-9])' "$WORK/public/limitations.html" || fail "the limitations page shows no access date"
echo "public pages written twice with the same bytes (not published: that is the founder's decision)"

step "9d. Drift feeds and the public changelog feeds (F-FEED-01/02): Atom, JSON Feed, RSS"
# A simulated provider changelog, served on the loopback interface (no network): the change
# watcher polls it, and a named analyst links its entry to the confirmed drift of step 6, so the
# feeds carry a linked change and the changelog an attributed entry.
mkdir -p "$WORK/notices" "$WORK/feeds"
cat >"$WORK/notices/changes.rss" <<'XML'
<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>Simulated provider changes (demo fixture)</title>
<link>https://example.com/sim/changes</link><description>Simulated provider notices for the offline demo.</description>
<item><guid>sim-change-1</guid><title>Simulated chat: the edited flag is no longer returned</title>
<link>https://example.com/sim/changes/1</link><pubDate>Tue, 15 Dec 2026 08:00:00 GMT</pubDate>
<description>Simulated provider change for the offline demo. Not a real provider announcement.</description></item>
</channel></rss>
XML
go run ./tools/loopserve "$WORK/notices" >"$WORK/loopserve.log" 2>&1 &
LOOPSERVE_PID=$!
for _ in $(seq 1 300); do grep -q 'listening on port' "$WORK/loopserve.log" && break; sleep 0.1; done
PORT=$(sed -n 's/^loopserve listening on port \([0-9]*\)$/\1/p' "$WORK/loopserve.log")
[[ -n "$PORT" ]] || fail "the loopback notice server did not start: $(cat "$WORK/loopserve.log")"
cat >"$WORK/sources.yaml" <<YAML
apiVersion: evidencemesh.io/v1
kind: WatchSources
spec:
  sources:
    - id: sim-changes
      providers: [sim]
      kind: feed
      url: "http://127.0.0.1:$PORT/changes.rss"
      citation: "demo fixture (scripts/demo.sh), simulated provider"
YAML
WATCH="$STORE/watch"
# --backfill 87600h (ten years): the fixed publication date is recorded whatever the machine's date.
"$BIN/emctl" watch poll --sources "$WORK/sources.yaml" --dir "$WATCH" --backfill 87600h
kill "$LOOPSERVE_PID" 2>/dev/null || true
wait "$LOOPSERVE_PID" 2>/dev/null || true
LOOPSERVE_PID=
CHANGE=$(grep -o '"id":"[^"]*"' "$WATCH/changes.jsonl" | head -n 1 | cut -d'"' -f4)
[[ -n "$CHANGE" ]] || fail "the change watcher recorded no change"
"$BIN/emctl" watch link --dir "$WATCH" --change "$CHANGE" --stream "$STREAM" --signature "$SIG" --type documented \
  --linker "Demo analyst" --rationale "The simulated notice describes the removed edited flag."
SITE=https://feeds.evidencemesh.example/demo/
# --app-url: each drift item links to its issue page in the web app (FR-ALR-02).
APP=https://app.evidencemesh.example
"$BIN/emctl" watch feed --dir "$WATCH" --ledger "$L" --name demo --link "$SITE" --self "${SITE}drift.atom" --app-url "$APP" --out "$WORK/feeds/drift.atom"
"$BIN/emctl" watch feed --dir "$WATCH" --ledger "$L" --name demo --format json --link "$SITE" --self "${SITE}drift.json" --app-url "$APP" --out "$WORK/feeds/drift.json"
"$BIN/emctl" watch feed --dir "$WATCH" --ledger "$L" --name demo --format rss --link "$SITE" --self "${SITE}drift.rss" --app-url "$APP" --out "$WORK/feeds/drift.rss"
# --delay 0s: publish the confirmed, attributed drift at once (the default waits 7 days).
"$BIN/emctl" changelog --store "$STORE" --out "$WORK/feeds/changelog" --delay 0s --site-url "${SITE}changelog/" | sed -n 1,2p
grep -q 'Drift confirmed' "$WORK/feeds/drift.atom" || fail "the Atom drift feed lacks the confirmed drift"
grep -q "$APP/drift/issue?stream=" "$WORK/feeds/drift.rss" || fail "the drift feed items lack their web app links"
grep -q '"attribution": "documented"' "$WORK/feeds/changelog/changelog.json" || fail "the changelog lacks the attributed drift"
for f in drift.atom drift.json drift.rss changelog/changelog.feed.json changelog/changelog.rss; do
  [[ -s "$WORK/feeds/$f" ]] || fail "$f not written"
done
keep feeds "$WORK/feeds/drift.atom" "$WORK/feeds/drift.json" "$WORK/feeds/drift.rss" \
  "$WORK/feeds/changelog/changelog.feed.json" "$WORK/feeds/changelog/changelog.rss"
echo "drift feeds (Atom 1.0, JSON Feed 1.1, RSS 2.0) and changelog feeds (JSON Feed 1.1, RSS 2.0) written"

step "10. Seeded defect suite (detection rate and control false alarms)"
"$BIN/emctl" defects --out "$WORK/defects" | tail -2

printf '\nDEMO OK: clean PASS verified, tampering detected, one message proven part of its sealed run by an item inclusion proof, pack timestamps renewed for the long-term archive (a later change detected), drift detected (FAIL) and its pack verified, lost seed data reported as SEED_INCOMPLETE (not FAIL), eventual consistency waited out inside the pre-registered settle window, data lost during collection labelled tenant-instability-suspected by the stability re-read, drift confirmed and resolved in a tamper-evident ledger, period pack verified, a hidden failing run detected, a rebuilt ledger caught by a published head, continuity between period packs proven across a key rotation, a period report written, and a suspected drift confirmed by a scheduled re-collection, with alerts, a weekly drift report (HTML, JSON and a deterministic PDF), customer templates written unsigned for the customer to complete, a deterministic Change Event exported with every customer-decision field empty, and the public methodology and limitations pages generated deterministically, and the drift and public changelog feeds written.\n'
