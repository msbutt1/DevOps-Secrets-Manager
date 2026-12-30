#!/usr/bin/env bash
# End-to-end check of scripts/backup.sh and scripts/restore.sh: migrate and seed a database,
# back it up, restore it into a fresh one, compare, and prove that the failures fail.
#
#   PGHOST=localhost PGPORT=5432 PGUSER=postgres PGPASSWORD=... scripts/test-backup-restore.sh
#
# Needs Go, curl, openssl and the PostgreSQL client tools matching the server. PGUSER must be
# able to create databases and roles. It creates the databases ${DB_PREFIX}_src, _dst, _bad,
# _own, _twice and _large and the role ${DB_PREFIX}_owner, refuses to run if one exists, and drops only those.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
export PGHOST="${PGHOST:-localhost}" PGPORT="${PGPORT:-5433}" PGUSER="${PGUSER:-postgres}"
export PGPASSWORD="${PGPASSWORD:-}"
prefix="${DB_PREFIX:-test_ops}"
port="${API_PORT:-18089}"
src="${prefix}_src" dst="${prefix}_dst" bad="${prefix}_bad" own="${prefix}_own" twice="${prefix}_twice" large="${prefix}_large"
owner="${prefix}_owner"

work="$(mktemp -d)"
created=()
created_role=""
server_pid=""
cleanup() {
  if [ -n "$server_pid" ]; then
    kill "$server_pid" 2>/dev/null || true
    wait "$server_pid" 2>/dev/null || true
  fi
  for db in ${created[@]+"${created[@]}"}; do
    dropdb --if-exists --force "$db" || true
  done
  [ -z "$created_role" ] || dropuser "$created_role" || true
  cd "$root" && rm -rf "$work"
}
trap cleanup EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }
ok() { echo "  ok  $*"; }
sql() { psql -X -q -tA -v ON_ERROR_STOP=1 -d "$1" -c "$2" | tr -d '\r'; }
new_db() { createdb "$1"; created+=("$1"); }
tables() { sql "$1" "SELECT count(*) FROM pg_tables WHERE schemaname = 'public'"; }
row_counts() {
  local table
  for table in $(sql "$1" "SELECT tablename FROM pg_tables WHERE schemaname = 'public' ORDER BY 1"); do
    echo "$table $(sql "$1" "SELECT count(*) FROM public.\"$table\"")"
  done
}
# Runs a command that has to fail, and shows why if it succeeds
refuses() {
  if "$@" > "$work/refused.log" 2>&1; then
    cat "$work/refused.log" >&2
    fail "succeeded but should have failed: $*"
  fi
}
checksum() { (cd "$(dirname "$1")" && sha256sum "$(basename "$1")" > "$(basename "$1").sha256"); }

new_db "$src"
new_db "$dst"
new_db "$bad"
owner_password="$(openssl rand -hex 16)"
sql postgres "CREATE ROLE $owner LOGIN PASSWORD '$owner_password'"
created_role="$owner"
createdb -O "$owner" "$own"
created+=("$own")

echo "Building"
for cmd in migrate server seed keys; do
  (cd "$root" && go build -o "$work/bin/$cmd" "./apps/api/cmd/$cmd")
done

# Run the binaries away from apps/api so no local .env or config file is picked up
cd "$work"
unset DATABASE_URL MASTER_KEK_VERSION MASTER_KEK_PREVIOUS SMTP_HOST
MASTER_KEK="$(openssl rand -hex 32)"
APP_JWT_SECRET="$(openssl rand -hex 32)"
export MASTER_KEK APP_JWT_SECRET APP_ENV=development
export APP_DATABASE_HOST="$PGHOST" APP_DATABASE_PORT="$PGPORT" APP_DATABASE_USER="$PGUSER"
export APP_DATABASE_PASSWORD="${PGPASSWORD:-unused}" APP_DATABASE_SSLMODE=disable
export APP_DATABASE_MIGRATIONS_PATH="$root/apps/api/migrations" APP_SERVER_PORT="$port"
export APP_SERVER_HOST=127.0.0.1

echo "Migrating and seeding $src"
APP_DATABASE_NAME="$src" bin/migrate up
! curl -fsS "http://127.0.0.1:$port/health" > /dev/null 2>&1 || fail "port $port is already in use; set API_PORT"
APP_DATABASE_NAME="$src" bin/server > server.log 2>&1 &
server_pid=$!
for _ in $(seq 1 60); do
  curl -fsS "http://127.0.0.1:$port/health" > /dev/null 2>&1 && break
  kill -0 "$server_pid" 2>/dev/null || { cat server.log >&2; fail "the API exited"; }
  sleep 0.5
done
bin/seed --api-url "http://127.0.0.1:$port" \
  --database-url "host=$PGHOST port=$PGPORT user=$PGUSER password=${PGPASSWORD:-unused} dbname=$src sslmode=disable"
kill "$server_pid"
wait "$server_pid" 2>/dev/null || true
server_pid=""

echo "Back up and restore"
export BACKUP_DIR="$work/backups"
DB_NAME="$src" "$root/scripts/backup.sh"
dump="$(ls "$BACKUP_DIR/$src"-*.sql.gz)"
(cd "$BACKUP_DIR" && sha256sum -c "$(basename "$dump").sha256") > /dev/null || fail "checksum file"
ok "backup written with a checksum"
DB_NAME="$dst" "$root/scripts/restore.sh" "$dump"
APP_DATABASE_NAME="$dst" bin/keys verify-data
ok "the restored data decrypts"
APP_DATABASE_NAME="$dst" bin/keys verify-audit > audit.log || { cat audit.log >&2; fail "the audit chain broke"; }
grep -q '^OK: [1-9]' audit.log || fail "no audit entries were chained"
ok "the restored audit log verifies"

row_counts "$src" > src.counts
row_counts "$dst" > dst.counts
diff src.counts dst.counts || fail "row counts differ"
grep -q '^secrets [1-9]' src.counts || fail "nothing was seeded"
cat dst.counts
ok "row counts match in every table"

echo "Failures that must fail"
refuses env MASTER_KEK="$(openssl rand -hex 32)" APP_DATABASE_NAME="$dst" bin/keys verify-data
grep -q 'cannot be decrypted' refused.log || fail "expected a decryption failure"
ok "a wrong master key fails verify-data"

mkdir corrupt
cp "$dump" corrupt/flipped.sql.gz
cp "$dump.sha256" corrupt/flipped.sql.gz.sha256
printf 'corrupted' | dd of=corrupt/flipped.sql.gz bs=1 seek=200 conv=notrunc 2>/dev/null
refuses env DB_NAME="$bad" "$root/scripts/restore.sh" corrupt/flipped.sql.gz
grep -q 'checksum mismatch' refused.log || fail "expected a checksum mismatch"
checksum corrupt/flipped.sql.gz
refuses env DB_NAME="$bad" "$root/scripts/restore.sh" corrupt/flipped.sql.gz
grep -q 'not a complete gzip' refused.log || fail "expected a gzip error"
ok "a corrupted dump is refused, by checksum and by gzip"

gzip -dc "$dump" | sed -n '1,40p' | gzip > corrupt/short.sql.gz
checksum corrupt/short.sql.gz
refuses env DB_NAME="$bad" "$root/scripts/restore.sh" corrupt/short.sql.gz
grep -q 'looks truncated' refused.log || fail "expected a truncation error"
ok "a truncated dump is refused"

{ gzip -dc "$dump"; printf 'SELECT 1/0;\n-- PostgreSQL database dump complete\n'; } | gzip > corrupt/error.sql.gz
checksum corrupt/error.sql.gz
refuses env DB_NAME="$bad" "$root/scripts/restore.sh" corrupt/error.sql.gz
grep -q 'rolled back' refused.log || fail "expected a rollback"
[ "$(tables "$bad")" = "0" ] || fail "a failed restore left tables behind"
ok "an error part-way leaves the target untouched"

sql "$dst" "CREATE TABLE added_later (user_id uuid REFERENCES users (id))"
refuses env DB_NAME="$dst" "$root/scripts/restore.sh" "$dump"
grep -q 'not empty' refused.log || fail "expected a non-empty refusal"
[ "$(sql "$dst" "SELECT to_regclass('public.added_later') IS NOT NULL")" = "t" ] || fail "refusal changed the target"
ok "a non-empty target is refused without --force"
DB_NAME="$dst" "$root/scripts/restore.sh" --force "$dump"
row_counts "$dst" > forced.counts
diff src.counts forced.counts || fail "--force did not leave exactly the backup"
APP_DATABASE_NAME="$dst" bin/keys verify-data > /dev/null
ok "--force replaces the database, including tables the dump does not have"

sql "$dst" "CREATE SCHEMA reports; CREATE VIEW reports.people AS SELECT id FROM users"
refuses env DB_NAME="$dst" "$root/scripts/restore.sh" --force "$dump"
grep -q 'also has schema reports' refused.log || fail "expected a refusal because of another schema"
[ "$(sql "$dst" "SELECT to_regclass('reports.people') IS NOT NULL")" = "t" ] || fail "a view in another schema was lost"
sql "$dst" "DROP SCHEMA reports CASCADE"
ok "--force does not reach into other schemas"

new_db "$large"
sql "$large" "SELECT lo_from_bytea(0, 'kept')" > /dev/null
refuses env DB_NAME="$large" "$root/scripts/restore.sh" "$dump"
refuses env DB_NAME="$large" "$root/scripts/restore.sh" --force "$dump"
[ "$(sql "$large" "SELECT count(*) FROM pg_largeobject_metadata")" = "1" ] || fail "a large object was lost"
ok "a database with large objects is refused"

# Two at once: the slower one must find the database taken, not replace what the first restored
new_db "$twice"
DB_NAME="$twice" "$root/scripts/restore.sh" "$dump" > first.log 2>&1 & first=$!
DB_NAME="$twice" "$root/scripts/restore.sh" "$dump" > second.log 2>&1 & second=$!
wins=0
wait "$first" && wins=$((wins + 1))
wait "$second" && wins=$((wins + 1))
[ "$wins" = "1" ] || { cat first.log second.log >&2; fail "$wins of two simultaneous restores succeeded"; }
row_counts "$twice" > twice.counts
diff src.counts twice.counts || fail "row counts differ after two simultaneous restores"
ok "of two restores at once, one is refused"

# The API's role is normally not a superuser: it must be able to restore and to overwrite
as_owner=(env "PGUSER=$owner" "PGPASSWORD=$owner_password" "DB_NAME=$own")
refuses env DB_NAME="$own" "$root/scripts/restore.sh" "$dump"
grep -q 'not as a superuser' refused.log || fail "expected a wrong-role refusal"
ok "a superuser is refused on a database another role owns"
"${as_owner[@]}" "$root/scripts/restore.sh" "$dump"
"${as_owner[@]}" "$root/scripts/restore.sh" --force "$dump"
[ "$(sql "$own" "SELECT count(*) FROM pg_tables WHERE schemaname = 'public' AND tableowner <> '$owner'")" = "0" ] ||
  fail "restored tables are not owned by the role that restored them"
row_counts "$own" > owner.counts
diff src.counts owner.counts || fail "row counts differ after restoring as the owner"
ok "an ordinary owning role can restore, and overwrite with --force"

DB_NAME="$src" "$root/scripts/backup.sh" > /dev/null & other=$!
DB_NAME="$src" "$root/scripts/backup.sh" > /dev/null
wait "$other"
(cd "$BACKUP_DIR" && sha256sum -c ./*.sha256) > /dev/null || fail "backups made at the same time disagree with their checksums"
[ "$(find "$BACKUP_DIR" -name '*.sql.gz' | wc -l | tr -d ' ')" = "3" ] || fail "a simultaneous backup was lost"
ok "two backups at once are both kept"

touch -d '2020-01-01' "$BACKUP_DIR/$src-other-20200101T000000Z.sql.gz" "$BACKUP_DIR/$src-other-20200101T000000Z.sql.gz.sha256" \
  "$BACKUP_DIR/$src-20200101T000000Z-20200101T000000Z-abcdefgh.sql.gz"
sleep 1
KEEP=1 DB_NAME="$src" "$root/scripts/backup.sh"
left="$(ls "$BACKUP_DIR" | wc -l | tr -d ' ')"
[ "$left" = "5" ] && [ ! -e "$dump.sha256" ] || fail "old dump or checksum not removed ($left files)"
ok "old dumps are removed with their checksums, and those of other databases kept"

echo "All backup and restore checks passed."
