#!/usr/bin/env bash
# Full gate against an isolated, disposable PostgreSQL cluster. No existing DB is used.
set -euo pipefail
cd "$(dirname "$0")/.."
for tool in go initdb pg_ctl createdb psql python3; do
  command -v "$tool" >/dev/null || { echo "Required tool not found: $tool" >&2; exit 1; }
done
verification_root=$(mktemp -d /private/tmp/af-verify-XXXXXX)
verification_started=false
cleanup() {
  if [ "$verification_started" = true ]; then
    pg_ctl -D "$verification_root/data" -m fast -w stop >/dev/null || true
  fi
  rm -rf "$verification_root"
}
trap cleanup EXIT
initdb -D "$verification_root/data" -A trust --no-locale --encoding=UTF8 -U aetherflow_test >"$verification_root/init.log"
# Socket-only database: no network listener, unique socket directory, no port conflict.
pg_ctl -D "$verification_root/data" -l "$verification_root/postgres.log" \
  -o "-h '' -k '$verification_root' -p 5432" -w start
verification_started=true
createdb -h "$verification_root" -p 5432 -U aetherflow_test aetherflow_test
export AETHERFLOW_TEST_DATABASE_URL="postgresql://aetherflow_test@/aetherflow_test?host=$verification_root&port=5432"
go test -count=1 ./...
go vet ./...
go test -race -count=1 ./...

createdb -h "$verification_root" -p 5432 -U aetherflow_test aetherflow_smoke
go build -o "$verification_root/aetherflow" ./cmd/aetherflow
python3 scripts/runtime-smoke.py "$verification_root"
