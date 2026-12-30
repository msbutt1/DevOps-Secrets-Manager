#!/usr/bin/env bash
# Tests scripts/check-versions.sh against made-up trees.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/apps/web" "$work/apps/cli"
failures=0

tree() { # tree <web> <cli> <changelog>
  printf '{\n  "name": "web",\n  "version": "%s",\n  "dependencies": {\n    "version": "9.9.9"\n  }\n}\n' "$1" > "$work/apps/web/package.json"
  printf '[package]\nname = "secrets"\nversion = "%s"\n\n[dependencies.clap]\nversion = "4.5"\n' "$2" > "$work/apps/cli/Cargo.toml"
  printf '# Changelog\n\n## [Unreleased]\n\n## [%s] - 2026-01-02\n\n## [0.9.0] - 2025-01-01\n' "$3" > "$work/CHANGELOG.md"
}
expect() { # expect <pass|fail> <description> [tag]
  local got=pass
  ROOT="$work" "$here/check-versions.sh" ${3+"$3"} > /dev/null 2>&1 || got=fail
  if [ "$got" = "$1" ]; then
    echo "  ok    $2"
  else
    echo "  FAIL  $2 (expected $1)"
    failures=$((failures + 1))
  fi
}

tree 1.2.0 1.2.0 1.2.0
expect pass "all agree, no tag"
expect pass "all agree with the tag" v1.2.0
expect fail "tag is newer" v1.3.0
expect fail "tag without v" 1.2.0
expect fail "not a version" vnext
tree 1.2.0-rc.1 1.2.0-rc.1 1.2.0-rc.1
expect pass "prerelease" v1.2.0-rc.1
expect fail "final tag on prerelease versions" v1.2.0
tree 1.1.0 1.2.0 1.2.0
expect fail "web is behind" v1.2.0
expect fail "web disagrees, no tag"
tree 1.2.0 1.1.0 1.2.0
expect fail "CLI is behind" v1.2.0
tree 1.2.0 1.2.0 1.1.0
expect fail "changelog is behind" v1.2.0

ROOT='' "$here/check-versions.sh" > /dev/null || { echo "  FAIL  this repository"; failures=$((failures + 1)); }
exit $((failures > 0))
