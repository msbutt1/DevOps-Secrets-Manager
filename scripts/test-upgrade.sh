#!/usr/bin/env bash
# Upgrades a seeded database from the last release to this checkout, with both versions running for
# a while as in a rolling deploy, then goes back by restoring the backup. Every secret must have
# the same value at each step.
#
#   PGHOST=localhost PGPORT=5432 PGUSER=postgres PGPASSWORD=... scripts/test-upgrade.sh [tag]
#
# Needs Go, curl, openssl, git with the release's tag, and the PostgreSQL client tools matching the
# server. PGUSER must be able to create databases. It creates the databases ${DB_PREFIX}_live and
# ${DB_PREFIX}_back, refuses to run if one exists, and drops only those.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
export PGHOST="${PGHOST:-localhost}" PGPORT="${PGPORT:-5433}" PGUSER="${PGUSER:-postgres}"
export PGPASSWORD="${PGPASSWORD:-}"
prefix="${DB_PREFIX:-test_upgrade}"
live="${prefix}_live" back="${prefix}_back"
old_port="${OLD_API_PORT:-18090}" new_port="${API_PORT:-18091}"
old_url="http://127.0.0.1:$old_port" new_url="http://127.0.0.1:$new_port"
password="$(openssl rand -hex 12)Aa1!"

work="$(mktemp -d)"
created=()
pids=()
cleanup() {
  local pid db
  for pid in ${pids[@]+"${pids[@]}"}; do
    kill "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  done
  for db in ${created[@]+"${created[@]}"}; do
    dropdb --if-exists --force "$db" || true
  done
  cd "$root" && rm -rf "$work"
}
trap cleanup EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }
ok() { echo "  ok  $*"; }
sql() { psql -X -q -tA -v ON_ERROR_STOP=1 -d "$1" -c "$2" | tr -d '\r'; }
new_db() { createdb "$1"; created+=("$1"); }

# start old|new <database>: runs that version's server
start() {
  local version="$1" port="$new_port" migrations="$root/apps/api/migrations"
  if [ "$version" = old ]; then port="$old_port" migrations="$work/old/apps/api/migrations"; fi
  ! curl -fsS "http://127.0.0.1:$port/health" > /dev/null 2>&1 || fail "port $port is already in use"
  APP_DATABASE_NAME="$2" APP_DATABASE_MIGRATIONS_PATH="$migrations" APP_SERVER_PORT="$port" \
    "$bin/$version/server" >> "$work/$version.log" 2>&1 &
  pids+=("$!")
  for _ in $(seq 1 60); do
    curl -fsS "http://127.0.0.1:$port/health" > /dev/null 2>&1 && return
    kill -0 "$!" 2>/dev/null || break
    sleep 0.5
  done
  cat "$work/$version.log" >&2
  fail "the $version API did not start"
}
stop_all() {
  local pid
  for pid in "${pids[@]}"; do kill "$pid"; wait "$pid" 2>/dev/null || true; done
  pids=()
}

# post <url> <token> <json>: prints the body, and fails unless the status is 2xx
post() { curl -fsS -X POST "$1" -H "Authorization: Bearer $2" -H 'Content-Type: application/json' -d "$3"; }
field() { sed -nE "s/.*\"$1\":\"([^\"]*)\".*/\1/p"; }
refresh() { post "$new_url/auth/refresh" "" "{\"refresh_token\":\"$1\"}" | field refresh_token; }
login() { post "$1/auth/login" "" "{\"email\":\"$2\",\"password\":\"$password\"}"; }
# Every value of every environment, as the owner sees them through the given API
values() {
  local token env
  token="$(login "$1" "$owner" | field access_token)"
  for env in $(sql "$2" "SELECT id FROM environments WHERE deleted_at IS NULL ORDER BY id"); do
    echo "$env $(post "$1/envs/$env/export" "$token" '{}')"
  done
}
owner=salaar@demo.dev
member=priya@demo.dev

# From the parent commit: when a release is being tagged, HEAD has that release's own tag
tag="${1:-$(git -C "$root" describe --tags --abbrev=0 --match 'v*' HEAD^)}"
[ "$(git -C "$root" rev-parse "$tag^{commit}")" != "$(git -C "$root" rev-parse HEAD)" ] ||
  fail "$tag is this commit, so there would be nothing to upgrade"
echo "Building $tag and this checkout"
mkdir "$work/old"
git -C "$root" archive "$tag" go.mod go.sum apps/api | tar -x -C "$work/old"
bin="${BIN_DIR:-$work/bin}"
mkdir -p "$bin/old" "$bin/new"
(cd "$work/old" && go build -o "$bin/old/" ./apps/api/cmd/server ./apps/api/cmd/seed)
(cd "$root" && go build -o "$bin/new/" ./apps/api/cmd/server ./apps/api/cmd/keys)

new_db "$live"
new_db "$back"
# Run the binaries away from apps/api so no local .env or config file is picked up
cd "$work"
unset DATABASE_URL SEED_DATABASE_URL SEED_API_URL SEED_PASSWORD MASTER_KEK_VERSION MASTER_KEK_PREVIOUS SMTP_HOST
MASTER_KEK="$(openssl rand -hex 32)"
APP_JWT_SECRET="$(openssl rand -hex 32)"
export MASTER_KEK APP_JWT_SECRET APP_ENV=development APP_SERVER_HOST=127.0.0.1
export APP_DATABASE_HOST="$PGHOST" APP_DATABASE_PORT="$PGPORT" APP_DATABASE_USER="$PGUSER"
export APP_DATABASE_PASSWORD="${PGPASSWORD:-unused}" APP_DATABASE_SSLMODE=disable
keys() { APP_DATABASE_NAME="$live" "$bin/new/keys" "$@"; }

echo "Running $tag"
start old "$live"
"$bin/old/seed" --api-url "$old_url" --password "$password" --log old.log > /dev/null
values "$old_url" "$live" > before.txt
grep -q '"value"' before.txt || fail "nothing was seeded"
session="$(login "$old_url" "$member" | field refresh_token)"
DB_NAME="$live" "$root/scripts/backup.sh" "$work/backups" > /dev/null

echo "Starting this version beside it"
start new "$live"
values "$new_url" "$live" > after.txt
diff before.txt after.txt || fail "the upgrade changed a value"
ok "every secret has the same value after the upgrade"
session="$(refresh "$session")" && session="$(refresh "$session")" && [ -n "$session" ] || fail "no session after the upgrade"
ok "a session from before the upgrade goes on"
keys verify-data > /dev/null || fail "verify-data"
keys verify-audit > audit.log || { cat audit.log >&2; fail "the audit log does not verify after the upgrade"; }
ok "the data and the audit log verify"

values "$old_url" "$live" > overlap.txt
diff before.txt overlap.txt || fail "the old version reads another value during the deploy"
ok "$tag still works while both run"
sql "$live" "INSERT INTO user_mfa (user_id, encrypted_secret, kek_version, enabled_at)
  SELECT id, '\\x00', 1, now() FROM users WHERE email = '$member'"
if login "$old_url" "$member" > refused.txt 2>&1; then
  # A release that knows two-factor login asks for a code instead, and that is an error as well
  fail "the old version let an account with two-factor login in with a password"
fi
# Refused for that reason, and not because nobody can log in: 401 asks for the code
grep -Eq 'error: (500|401)' refused.txt || { cat refused.txt >&2; fail "refused, but not by the two-factor check"; }
login "$old_url" "$owner" > /dev/null || fail "an account without two-factor login cannot log in either"
ok "$tag cannot skip two-factor login"
stop_all

if keys verify-audit > audit.log; then
  ok "$tag wrote nothing outside the audit chain"
else
  code="$(keys accept-audit-gap | sed -nE 's/.*accept-audit-gap --yes ([^ ]+).*/\1/p')"
  [ -n "$code" ] || { cat audit.log >&2; fail "the audit log broke, and not because of the overlap"; }
  keys accept-audit-gap --yes "$code" > /dev/null
  keys verify-audit > audit.log || { cat audit.log >&2; fail "the audit log does not verify after accepting the gap"; }
  ok "the audit entries $tag wrote meanwhile can be accepted"
fi

echo "Going back to $tag"
DB_NAME="$back" "$root/scripts/restore.sh" "$work"/backups/*.sql.gz > /dev/null
start old "$back"
values "$old_url" "$back" > rollback.txt
diff before.txt rollback.txt || fail "the restored backup has another value"
ok "$tag runs on the backup from before the upgrade"

echo "All upgrade checks passed."
