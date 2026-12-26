#!/usr/bin/env bash
# Disposable, loopback-only fixture. No hosted credentials or scheduler.
set -euo pipefail
umask 077
tmp=$(mktemp -d)
db=
cleanup() {
  if [[ -n "$db" ]]; then docker rm -fv "$db" >/dev/null; fi
  rm -rf "$tmp"
}
trap cleanup EXIT
password=$(openssl rand -hex 24)
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj /CN=localhost \
  -addext 'subjectAltName=IP:127.0.0.1' -keyout "$tmp/server.key" -out "$tmp/server.crt" 2>/dev/null
db=$(docker run -d -p 127.0.0.1::5432 -e POSTGRES_PASSWORD="$password" \
  -e POSTGRES_DB=cockblock_go_test postgres:17-alpine@sha256:84962f84a57fd2e6333de040999ad81cb6497e10bbf428579955fec06c5db325)
for attempt in {1..60}; do
  if docker exec "$db" pg_isready -h 127.0.0.1 -U postgres -d cockblock_go_test >/dev/null; then break; fi
  sleep 1
done
for file in server.key server.crt; do
  docker exec -i -u postgres "$db" sh -c 'umask 077; cat > "$PGDATA/$1"' sh "$file" < "$tmp/$file"
done
sql() { docker exec -i "$db" psql -Xq -v ON_ERROR_STOP=1 -U postgres -d cockblock_go_test; }
sql <<SQL
ALTER SYSTEM SET ssl = on;
SELECT pg_reload_conf();
CREATE ROLE overline_runtime LOGIN PASSWORD '$password';
SQL
for migration in supabase/migrations/00[1-8]_*.sql; do sql < "$migration"; done
# Use the same runtime grants as the pilot without loading Vault or Cron.
sed -n '/^GRANT USAGE ON SCHEMA overline TO overline_runtime;/,/^\$permissions\$;/p' supabase/pilot.sql | sql
sql < supabase/setup-migrator.sql
sql <<< "ALTER ROLE overline_migrator LOGIN PASSWORD '$password';"
addr=$(docker port "$db" 5432/tcp)
[[ $addr =~ ^127\.0\.0\.1:[0-9]+$ ]]
export OVERLINE_DATABASE_CA
OVERLINE_DATABASE_CA=$(cat "$tmp/server.crt")
export TEST_ADMIN_URL="postgresql://postgres:$password@$addr/cockblock_go_test"
export TEST_MIGRATOR_URL="postgresql://overline_migrator:$password@$addr/cockblock_go_test"
export OVERLINE_GO_TEST_DATABASE_URL="postgresql://overline_runtime:$password@$addr/cockblock_go_test"
unset OVERLINE_GO_TEST_WORKER_ONLY
# Optional release rehearsal. Run only with a reviewed local revision.
if [[ -n ${PREVIOUS_API_REF:-} ]]; then
  mkdir "$tmp/previous"
  git archive "$PREVIOUS_API_REF" | tar -x -C "$tmp/previous"
  (cd "$tmp/previous" && go test -race -count=1 ./cmd/build -run '^TestLedger$')
  (cd "$tmp/previous" && go test -race -count=1 ./internal/service -run '^TestDeveloperLifecycle$')
  sql <<< "INSERT INTO overline.admin_audit(id,actor,action,target,detail,created) VALUES ('rehearsal','retired','enter','fixture','',1);"
fi
go test -race -count=1 -p 1 ./...
# Rehearse a pilot bootstrap rerun on the new schema without persisting grants.
{
  echo 'BEGIN;'
  sed -n '/^GRANT USAGE ON SCHEMA overline TO overline_runtime;/,/^\$permissions\$;/p' supabase/pilot.sql
  cat <<'SQL'
DO $$ BEGIN
 IF has_table_privilege('overline_runtime','overline.monitor_servers','UPDATE')
 THEN RAISE EXCEPTION 'pilot bootstrap expanded link permissions'; END IF;
END $$;
ROLLBACK;
SQL
} | sql
if [[ -n ${PREVIOUS_API_REF:-} ]]; then
  # Roll back the executable only. Never roll back the schema.
  (cd "$tmp/previous"
   go test -race -count=1 -p 1 ./internal/identity ./internal/service -run '^(TestDeveloperLifecycle|TestAccountAndAdminLifecycle)$'
   OVERLINE_GO_TEST_WORKER_ONLY=1 go test -race -count=1 ./internal/worker -run '^TestScheduledCycle$')
  sql <<'SQL'
DO $$ BEGIN
 IF NOT EXISTS (SELECT FROM overline.admin_audit WHERE id='rehearsal' AND actor='retired' AND decision='allow')
 THEN RAISE EXCEPTION 'lost historical audit'; END IF;
END $$;
SQL
fi
OVERLINE_GO_TEST_WORKER_ONLY=1 go test -race -count=1 -v ./internal/worker
