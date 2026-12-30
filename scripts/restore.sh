#!/usr/bin/env bash
# Restores a dump written by scripts/backup.sh, in one transaction: either all of it is applied
# or nothing changes.
#
#   scripts/restore.sh [--compose] [--force] <dump.sql.gz>
#
# The target is DB_NAME on PGHOST:PGPORT, connected to as PGUSER. Use the role the API connects
# with, so that it owns the restored tables. With --compose the restore runs inside the Compose
# "db" service, into the database and role that container was set up with.
#
# A database that already holds anything is refused. --force replaces it: the "public" schema
# is dropped, with everything in it, before the dump is loaded. Stop the API first.
#
# Afterwards run "keys verify-data" to prove the master key you hold decrypts what was restored.
set -euo pipefail
umask 077

usage="usage: $0 [--compose] [--force] <dump.sql.gz>"
die() { echo "restore: $*" >&2; exit 1; }

compose=false
force=false
file=""
for arg in "$@"; do
  case "$arg" in
    --compose) compose=true ;;
    --force) force=true ;;
    -*) echo "$usage" >&2; exit 2 ;;
    *) [ -z "$file" ] || { echo "$usage" >&2; exit 2; }; file="$arg" ;;
  esac
done
[ -n "$file" ] || { echo "$usage" >&2; exit 2; }
[ -f "$file" ] || die "no such file: $file"

# Check the file before touching the database
[ -f "$file.sha256" ] || die "no checksum file $file.sha256. For a dump made without one, and only
if you trust the file, create it with: sha256sum '$file' > '$file.sha256'"
if command -v sha256sum >/dev/null; then
  actual="$(sha256sum < "$file")"
else
  actual="$(shasum -a 256 < "$file")"
fi
read -r expected _ < "$file.sha256" || true
[ "${actual%% *}" = "$expected" ] || die "checksum mismatch: $file is not the file that was backed up"
gzip -t "$file" 2>/dev/null || die "$file is not a complete gzip file"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
gzip -dc "$file" > "$work/dump.sql"
tail -n 10 "$work/dump.sql" | grep -q 'PostgreSQL database dump complete' ||
  die "$file does not end like a finished pg_dump; it looks truncated"

if $compose; then
  DB_NAME="${DB_NAME:-$(docker compose exec -T db printenv POSTGRES_DB </dev/null)}"
  PGUSER="${PGUSER:-$(docker compose exec -T db printenv POSTGRES_USER </dev/null)}"
  where="the Compose db service"
  run_psql() {
    docker compose exec -T db psql -X -q -v ON_ERROR_STOP=1 -U "$PGUSER" -d "$DB_NAME" "$@"
  }
else
  PGHOST="${PGHOST:-localhost}"
  PGPORT="${PGPORT:-5433}"
  PGUSER="${PGUSER:-secrets_user}"
  DB_NAME="${DB_NAME:-secrets_db}"
  where="$PGHOST:$PGPORT"
  run_psql() {
    psql -X -q -v ON_ERROR_STOP=1 -h "$PGHOST" -p "$PGPORT" -U "$PGUSER" -d "$DB_NAME" "$@"
  }
fi

echo "Target: database \"$DB_NAME\" on $where, as role \"$PGUSER\""

# A superuser restoring another role's database leaves tables the API cannot read
wrong_role="$(run_psql -tAc "
  SELECT pg_get_userbyid(d.datdba) FROM pg_database d, pg_roles r
  WHERE d.datname = current_database() AND r.rolname = current_user
    AND r.rolsuper AND d.datdba <> r.oid" </dev/null)"
[ -z "$wrong_role" ] ||
  die "\"$DB_NAME\" belongs to \"$wrong_role\"; restore as that role (PGUSER), not as a superuser"

# What the restore would replace: everything but the system's own objects and those of extensions
objects_query="
  SELECT count(*) FROM (
    SELECT c.oid, c.relnamespace AS ns FROM pg_class c
    UNION ALL SELECT p.oid, p.pronamespace FROM pg_proc p
    UNION ALL SELECT t.oid, t.typnamespace FROM pg_type t WHERE t.typtype IN ('d', 'e')
  ) o
  JOIN pg_namespace n ON n.oid = o.ns
  WHERE n.nspname !~ '^pg_' AND n.nspname <> 'information_schema'
    AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.objid = o.oid AND d.deptype = 'e')"
# What CASCADE could take from other schemas: relations, columns, functions, types, constraints,
# defaults, triggers and policies
outside_query="
  SELECT count(*) FROM (
    SELECT relnamespace AS ns FROM pg_class
    UNION ALL SELECT c.relnamespace FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid WHERE NOT a.attisdropped
    UNION ALL SELECT pronamespace FROM pg_proc
    UNION ALL SELECT typnamespace FROM pg_type
    UNION ALL SELECT connamespace FROM pg_constraint
    UNION ALL SELECT c.relnamespace FROM pg_attrdef d JOIN pg_class c ON c.oid = d.adrelid
    UNION ALL SELECT c.relnamespace FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid
    UNION ALL SELECT c.relnamespace FROM pg_policy p JOIN pg_class c ON c.oid = p.polrelid
  ) o
  JOIN pg_namespace n ON n.oid = o.ns
  WHERE n.nspname NOT IN ('public', 'pg_catalog', 'information_schema') AND n.nspname !~ '^pg_(toast|temp)'"

objects="$(run_psql -tAc "$objects_query" </dev/null)"

# Two restores into one database take turns, and the checks are made again inside the transaction:
# what they found above may have changed by the time the lock is held
printf '%s\n' 'SET client_min_messages = warning;' \
  "SELECT pg_advisory_xact_lock(hashtext('devops-secrets-manager restore'));" > "$work/restore.sql"
if [ "$objects" != "0" ]; then
  $force || die "\"$DB_NAME\" is not empty ($objects objects); nothing was changed. Use --force to OVERWRITE it"
  echo "OVERWRITING database \"$DB_NAME\": everything in its public schema is replaced"
  # Dropped rather than left to the dump's --clean, which would keep tables the dump predates
  printf '%s\n' "SELECT set_config('restore.outside', ($outside_query)::text, true);" \
    'DROP SCHEMA IF EXISTS public CASCADE;' \
    "DO \$check\$ BEGIN
       IF ($outside_query)::text <> current_setting('restore.outside') THEN
         RAISE EXCEPTION 'something in another schema depends on the public schema and would be lost; remove it first';
       END IF;
     END \$check\$;" \
    'CREATE SCHEMA public;' 'GRANT USAGE ON SCHEMA public TO PUBLIC;' >> "$work/restore.sql"
else
  echo "Restoring into empty database \"$DB_NAME\""
  printf '%s\n' "DO \$check\$ BEGIN
    IF ($objects_query) <> 0 THEN
      RAISE EXCEPTION 'the database is no longer empty: something else wrote to it';
    END IF;
  END \$check\$;" >> "$work/restore.sql"
fi
cat "$work/dump.sql" >> "$work/restore.sql"

run_psql --single-transaction -f - < "$work/restore.sql" > /dev/null ||
  die "the restore failed and was rolled back; \"$DB_NAME\" is unchanged"

echo "Restored $file into \"$DB_NAME\""
if $compose; then
  echo "Now check the master key: docker compose run --rm --no-deps api ./keys verify-data"
else
  echo "Now check the master key: go run ./apps/api/cmd/keys verify-data (with APP_DATABASE_NAME=$DB_NAME)"
fi
