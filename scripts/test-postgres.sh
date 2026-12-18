#!/usr/bin/env bash
# Run the PostgreSQL job-queue, fixture-registry and audit-log tests (ADR-0002, ADR-0021) against a
# throwaway local cluster.
#
# usage: scripts/test-postgres.sh [go test packages and flags]
#        (default: ./internal/queue/..., ./internal/fixture/registry/..., ./internal/auditlog/...
#        and the Postgres tests of ./cmd/emctl)
#
# The cluster lives in one new temporary directory, listens on a Unix socket inside it only (no
# TCP port), uses trust authentication (nothing else can reach the socket directory, mode 0700)
# and fsync=off (test data only). It is stopped and exactly that directory is removed on exit.
#
# Environment:
#   PG_BIN   PostgreSQL server binaries (default /usr/lib/postgresql/16/bin)
#   PG_USER  when run as root: the unprivileged account that runs the server (default postgres;
#            PostgreSQL refuses to run as root)
set -euo pipefail

PG_BIN="${PG_BIN:-/usr/lib/postgresql/16/bin}"
PG_USER="${PG_USER:-postgres}"
for b in initdb pg_ctl postgres; do
  if [[ ! -x "$PG_BIN/$b" ]]; then
    echo "test-postgres: $PG_BIN/$b not found; set PG_BIN" >&2
    exit 2
  fi
done
root="$(git rev-parse --show-toplevel)"

# as_pg CMD...: run CMD as the server account (directly when not root).
as_pg() {
  if [[ "$(id -u)" == 0 ]]; then
    (cd "$tmp" && runuser -u "$PG_USER" -- "$@")
  else
    (cd "$tmp" && "$@")
  fi
}

# A short fixed prefix keeps the socket path well under the 107-byte Unix socket limit.
tmp="$(mktemp -d /tmp/em-pgtest.XXXXXXXX)"
cleanup() {
  local status=$?
  if [[ -f "$tmp/data/postmaster.pid" ]]; then
    as_pg "$PG_BIN/pg_ctl" -D "$tmp/data" -m fast -w stop >/dev/null || true
  fi
  if [[ $status -ne 0 && -f "$tmp/server.log" ]]; then
    echo "test-postgres: server log (last 30 lines):" >&2
    tail -n 30 "$tmp/server.log" >&2 || true
  fi
  case "$tmp" in
    /tmp/em-pgtest.????????) rm -rf -- "$tmp" ;; # only the directory mktemp made above
  esac
  exit $status
}
trap cleanup EXIT
trap 'exit 130' INT TERM

mkdir "$tmp/sock"
if [[ "$(id -u)" == 0 ]]; then
  chown -R "$PG_USER" "$tmp"
fi
as_pg "$PG_BIN/initdb" -D "$tmp/data" -U evidencemesh --auth=trust --encoding=UTF8 --no-instructions >/dev/null
as_pg "$PG_BIN/pg_ctl" -D "$tmp/data" -l "$tmp/server.log" -w \
  -o "-c listen_addresses='' -k $tmp/sock -c fsync=off -c max_connections=100" start >/dev/null
"$PG_BIN/postgres" --version

export EVIDENCEMESH_TEST_POSTGRES_DSN="host=$tmp/sock dbname=postgres user=evidencemesh sslmode=disable"
export EVIDENCEMESH_TEST_POSTGRES_REQUIRED=1 # a test that would skip without the database fails
cd "$root"
if [[ $# -gt 0 ]]; then
  go test -race -count=1 "$@"
else
  go test -race -count=1 ./internal/queue/... ./internal/fixture/registry/... ./internal/auditlog/...
  go test -race -count=1 -run Postgres ./cmd/emctl/
fi
