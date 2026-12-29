#!/usr/bin/env bash
# Throwaway environment for security-standards end-to-end tests.
#   e2e_env.sh up     create scratch DB, migrate, build + start API on :8899 (mock AI)
#   e2e_env.sh down   stop server, drop scratch DB
# Never touches the DB in .env: the server is started from an empty directory
# (it would otherwise load ./.env and override DATABASE_URL), and the database
# name must contain "scratch".
set -euo pipefail
REPO="$(cd "$(dirname "$0")/../.." && pwd)"
WORK="${E2E_WORKDIR:-$REPO/../.lr-secstd-e2e}"
PORT="${E2E_PORT:-8899}"
DBNAME="lr_secstd_scratch"
BASE_URL="$(grep '^DATABASE_URL=' "$REPO/.env" | cut -d= -f2-)"; BASE_URL="${BASE_URL%%\?*}"
ADMIN_URL="${BASE_URL%/*}/postgres?sslmode=disable"
SCRATCH_URL="${BASE_URL%/*}/${DBNAME}?sslmode=disable"
mkdir -p "$WORK/run"; echo "$SCRATCH_URL" > "$WORK/db_url"

stop() { pkill -f "$WORK/livereview-e2e api" 2>/dev/null || true; }

case "${1:-}" in
up)
  stop
  psql "$ADMIN_URL" -qc "DROP DATABASE IF EXISTS $DBNAME" -c "CREATE DATABASE $DBNAME"
  DATABASE_URL="$SCRATCH_URL" dbmate --migrations-dir "$REPO/db/migrations" --no-dump-schema up >/dev/null
  river migrate-up --database-url "$SCRATCH_URL" >/dev/null
  (cd "$REPO" && GOMAXPROCS=3 nice -n 10 go build -o "$WORK/livereview-e2e" .)
  ln -sfn "$REPO/config" "$WORK/run/config"
  (cd "$WORK/run" && DATABASE_URL="$SCRATCH_URL" JWT_SECRET=scratch-only-jwt-secret ENCRYPTION_KEY=$(printf '0%.0s' $(seq 64)) LIVEREVIEW_MOCK_AI=true \
     LIVEREVIEW_BACKEND_PORT="$PORT" LIVEREVIEW_IS_CLOUD=false nohup "$WORK/livereview-e2e" api > "$WORK/server.log" 2>&1 &)
  for i in $(seq 1 60); do curl -sf "localhost:$PORT/api/v1/auth/setup-status" >/dev/null && break; sleep 1; done
  curl -sf "localhost:$PORT/api/v1/auth/setup-status" >/dev/null || { echo "server did not start; see $WORK/server.log"; exit 1; }
  grep -q "org_total=[0-9]\{1,2\} " "$WORK/server.log" || echo "WARNING: server may not be on the scratch DB"
  echo "up: http://localhost:$PORT  db=$DBNAME  log=$WORK/server.log"
  ;;
down)
  stop
  psql "$ADMIN_URL" -qc "DROP DATABASE IF EXISTS $DBNAME"
  echo "down"
  ;;
*) echo "usage: $0 up|down"; exit 2;;
esac
