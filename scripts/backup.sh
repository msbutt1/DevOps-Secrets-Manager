#!/usr/bin/env bash
# Dumps the database to a timestamped, compressed file with a SHA-256 checksum beside it, and
# keeps the newest KEEP dumps.
#
#   scripts/backup.sh [--compose] [output-directory]
#
# With --compose the dump is taken inside the Compose "db" service, using the database and role
# that container was set up with. Run it from the directory holding the Compose file, or set
# COMPOSE_FILE.
#
# The dump holds ciphertext only: without MASTER_KEK it cannot be decrypted. Keep the key
# somewhere else, or the backup and the key together are the whole system.
set -euo pipefail
umask 077

usage="usage: $0 [--compose] [output-directory]"
compose=false
out=""
for arg in "$@"; do
  case "$arg" in
    --compose) compose=true ;;
    -*) echo "$usage" >&2; exit 2 ;;
    *) [ -z "$out" ] || { echo "$usage" >&2; exit 2; }; out="$arg" ;;
  esac
done

OUT_DIR="${out:-${BACKUP_DIR:-$HOME/.local/share/devops-secrets-manager/backups}}"
KEEP="${KEEP:-14}"

# --no-owner keeps the dump restorable as a different role (managed databases rename it)
if $compose; then
  DB_NAME="${DB_NAME:-$(docker compose exec -T db printenv POSTGRES_DB </dev/null)}"
  PGUSER="${PGUSER:-$(docker compose exec -T db printenv POSTGRES_USER </dev/null)}"
  dump() {
    docker compose exec -T db pg_dump --no-owner --clean --if-exists -U "$PGUSER" "$DB_NAME" </dev/null
  }
else
  PGHOST="${PGHOST:-localhost}"
  PGPORT="${PGPORT:-5433}"
  PGUSER="${PGUSER:-postgres}"
  DB_NAME="${DB_NAME:-secrets_db}"
  dump() {
    pg_dump --no-owner --clean --if-exists -h "$PGHOST" -p "$PGPORT" -U "$PGUSER" "$DB_NAME"
  }
fi

mkdir -p "$OUT_DIR"
stamp="$(date -u +%Y%m%dT%H%M%SZ)"
file="$OUT_DIR/${DB_NAME}-${stamp}.sql.gz"
trap 'rm -f "$file.tmp"' EXIT

dump | gzip -9 > "$file.tmp"
mv "$file.tmp" "$file"
chmod 600 "$file"

# The same format sha256sum writes, so "sha256sum -c" works from the backup directory
if command -v sha256sum >/dev/null; then
  hash="$(sha256sum < "$file")"
else
  hash="$(shasum -a 256 < "$file")"
fi
printf '%s  %s\n' "${hash%% *}" "${file##*/}" > "$file.sha256"
echo "wrote $file ($(du -h "$file" | cut -f1)) and its checksum"

# Keep the newest $KEEP dumps
ls -1t "$OUT_DIR/${DB_NAME}-"*.sql.gz 2>/dev/null | tail -n "+$((KEEP + 1))" | while read -r old; do
  rm -f "$old" "$old.sha256"
  echo "removed $old"
done
