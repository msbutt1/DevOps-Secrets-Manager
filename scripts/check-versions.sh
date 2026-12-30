#!/usr/bin/env bash
# Fails when the version in apps/web/package.json, apps/cli/Cargo.toml and the newest release in
# CHANGELOG.md differ from each other, or from the tag being released.
#
#   scripts/check-versions.sh            # the three agree
#   scripts/check-versions.sh v1.2.0     # and are all 1.2.0
set -euo pipefail

root="${ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
tag="${1:-}"

web="$(sed -n 's/^  "version": *"\([^"]*\)".*/\1/p' "$root/apps/web/package.json")"
cli="$(awk -F'"' '/^\[/ { package = ($0 ~ /^\[package\]/) } package && /^version *=/ { print $2; exit }' "$root/apps/cli/Cargo.toml")"
changelog="$(awk '/^## \[/ && !/^## \[Unreleased\]/ { gsub(/^## \[|\].*$/, ""); print; exit }' "$root/CHANGELOG.md")"

if [ -n "$tag" ]; then
  case "$tag" in
    v[0-9]*) want="${tag#v}" ;;
    *) echo "check-versions: \"$tag\" is not a version tag such as v1.2.0" >&2; exit 1 ;;
  esac
else
  want="$web"
fi

failed=0
for entry in "apps/web/package.json=$web" "apps/cli/Cargo.toml=$cli" "CHANGELOG.md=$changelog"; do
  name="${entry%%=*}" found="${entry#*=}"
  if [ -z "$found" ] || [ "$found" != "$want" ]; then
    echo "check-versions: $name has \"$found\", expected \"$want\"" >&2
    failed=1
  fi
done
[ "$failed" = 0 ] && echo "versions agree: $want"
exit "$failed"
