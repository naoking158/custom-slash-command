#!/usr/bin/env bats
# Tests for how the toolkit's scripts run jq on Windows.
#
# Contract under test:
#   - jq.exe ends its lines with CRLF, and bash keeps the CR in the value it
#     reads. Every script that runs jq turns that off with the same two lines.

load ../test_env

setup() {
  REPO_ROOT="$(cd "$BATS_TEST_DIRNAME/../.." && pwd)"
}

@test "every script that runs jq makes it write LF on Windows" {
  local f n=0 missing=""
  # shellcheck disable=SC2016
  local line='if [[ "${OSTYPE:-}" =~ ^(msys|cygwin) ]] && command -v jq >/dev/null; then jq() { command jq -b "$@"; }; fi'
  while IFS= read -r f; do
    n=$((n + 1))
    grep -qxF "$line" "$f" || missing="$missing ${f#"$REPO_ROOT"/}"
  done < <(grep -rlE "^([^#]*[^#A-Za-z-])?jq (-|'|\"|\\.)" "$REPO_ROOT/scripts" "$REPO_ROOT/orca/bin" "$REPO_ROOT/skills" --exclude='*.md')
  [ "$n" -ge 18 ]
  [ -z "$missing" ] || { printf 'add this line after the first "set":\n%s\nto:%s\n' "$line" "$missing"; return 1; }
}
