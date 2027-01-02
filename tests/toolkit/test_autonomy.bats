#!/usr/bin/env bats
# Tests for scripts/lib/autonomy.sh and the guard's use of its record.
#
# Contract under test:
#   - ship needs both the config line and a ruleset check that passed.
#   - A ruleset the token can bypass does not count.
#   - A failing check, and a repository GitHub will not show, removes the record
#     and says why on stderr.
#   - When GitHub gives no answer, an earlier record stands; a stale or future
#     one does not count.
#   - The gh shim denies a merge in a configured repository that has no record.
#   - A ship-unprotected line naming the repository exactly is ship without
#     asking GitHub about rulesets; the gh shim then merges only a PR whose
#     checks passed. A glob does not count, and a ship line does not imply it.

bats_require_minimum_version 1.5.0

load ../test_env
load ../fake_bin

setup() {
  REPO_ROOT="$(cd "$BATS_TEST_DIRNAME/../.." && pwd)"
  AUTONOMY="$REPO_ROOT/scripts/lib/autonomy.sh"
  SHIMS="$REPO_ROOT/scripts/hooks/shims"
  TMP="$BATS_TEST_TMPDIR"
  REPO="$TMP/repo"
  git init -q -b main "$REPO"
  git -C "$REPO" remote add origin git@github.com:me/app.git
  export MY_AUTONOMY_CONF="$TMP/autonomy.conf"
  export MY_TOOLKIT_DATA="$TMP/data"
  RECORD="$MY_TOOLKIT_DATA/ship-ready/me__app"
  echo 'ship me/*' >"$MY_AUTONOMY_CONF"

  export GH_LOG="$TMP/gh.log"
  export GH_RULES="deletion pull_request required_status_checks"
  mkdir -p "$TMP/bin"
  fake_bin "$TMP/bin/gh" <<'STUB'
#!/bin/bash
echo "$*" >>"$GH_LOG"
case "${GH_FAIL:-}" in
  "") ;;
  404) echo "gh: Not Found (HTTP 404)" >&2; exit 1 ;;
  *) echo "gh: connection refused" >&2; exit 1 ;;
esac
case "$1 $2" in
  "pr view") echo "{\"headRefOid\":\"0123456789abcdef0123456789abcdef01234567\",\"statusCheckRollup\":[{\"__typename\":\"CheckRun\",\"name\":\"test\",\"status\":\"COMPLETED\",\"conclusion\":\"${GH_CONCLUSION:-SUCCESS}\"}]}"; exit 0 ;;
esac
case "$2" in
  repos/*/rules/branches/main) for rule in $GH_RULES; do echo "$rule 7"; done ;;
  repos/*/rulesets/7) echo "${GH_BYPASS:-never}" ;;
  repos/*) echo main ;;
esac
STUB
  PATH="$TMP/bin:$PATH"
}

record() {
  mkdir -p "${RECORD%/*}"
  echo "$1" >"$RECORD"
}

@test "a configured repository whose rulesets require a PR and status checks is ship" {
  run --separate-stderr bash "$AUTONOMY" "$REPO"
  [ "$status" -eq 0 ]
  [ "$output" = "ship me/app" ]
  [ -f "$RECORD" ]
}

@test "without a required_status_checks rule the repository is strict and the record is removed" {
  record "$(date +%s)"
  GH_RULES="deletion pull_request" run --separate-stderr bash "$AUTONOMY" "$REPO"
  [ "$output" = "strict me/app" ]
  [[ "$stderr" == *"required_status_checks"* ]]
  [[ "$stderr" != *"pull_request and"* ]]
  [ ! -e "$RECORD" ]
}

@test "a repository with no ruleset at all names both missing rules" {
  GH_RULES="" run --separate-stderr bash "$AUTONOMY" "$REPO"
  [ "$output" = "strict me/app" ]
  [[ "$stderr" == *"pull_request and required_status_checks"* ]]
}

@test "a repository the config does not name is strict without asking GitHub" {
  echo 'ship other/*' >"$MY_AUTONOMY_CONF"
  run --separate-stderr bash "$AUTONOMY" "$REPO"
  [ "$output" = "strict me/app" ]
  [ ! -e "$GH_LOG" ]
}

@test "a ruleset this token can bypass does not count" {
  GH_BYPASS=always run --separate-stderr bash "$AUTONOMY" "$REPO"
  [ "$output" = "strict me/app" ]
  [[ "$stderr" == *"cannot bypass"* ]]
  [ ! -e "$RECORD" ]
}

@test "when GitHub gives no answer, an earlier record stands and no record means strict" {
  GH_FAIL=1 run --separate-stderr bash "$AUTONOMY" "$REPO"
  [ "$output" = "strict me/app" ]
  [[ "$stderr" == *"connection refused"*"no record"* ]]

  record "$(date +%s)"
  GH_FAIL=1 run --separate-stderr bash "$AUTONOMY" "$REPO"
  [ "$output" = "ship me/app" ]
  [[ "$stderr" == *"earlier record stands"* ]]
}

@test "a repository GitHub will not show loses its record" {
  record "$(date +%s)"
  GH_FAIL=404 run --separate-stderr bash "$AUTONOMY" "$REPO"
  [ "$output" = "strict me/app" ]
  [[ "$stderr" == *"HTTP 404"* ]]
  [ ! -e "$RECORD" ]
}

@test "a record older than 7 days, or from the future, does not count" {
  record "$(( $(date +%s) - 700000 ))"
  GH_FAIL=1 run --separate-stderr bash "$AUTONOMY" "$REPO"
  [ "$output" = "strict me/app" ]

  record "$(( $(date +%s) + 700000 ))"
  GH_FAIL=1 run --separate-stderr bash "$AUTONOMY" "$REPO"
  [ "$output" = "strict me/app" ]
}

@test "guard: a configured repository without a record cannot merge, and the reason says how to check" {
  run --separate-stderr bash -c 'cd "$1" && PATH="$2:$PATH" gh pr merge 3 --squash' _ "$REPO" "$SHIMS"
  [ "$status" -eq 1 ]
  [[ "$stderr" == *"$(native "$REPO_ROOT")/scripts/lib/autonomy.sh \"$(native "$REPO")\" "* ]]
  [ ! -e "$GH_LOG" ]

  record "$(date +%s)"
  run --separate-stderr bash -c 'cd "$1" && PATH="$2:$PATH" gh pr merge 3 --squash' _ "$REPO" "$SHIMS"
  [ "$status" -eq 0 ]
  grep -qx 'pr merge 3 --squash' "$GH_LOG"
}

@test "a ship-unprotected repository is ship without a ruleset check" {
  echo 'ship-unprotected me/app' >"$MY_AUTONOMY_CONF"
  run --separate-stderr bash "$AUTONOMY" "$REPO"
  [ "$status" -eq 0 ]
  [ "$output" = "ship me/app" ]
  [[ "$stderr" == *"ship-unprotected"* ]]
  [ ! -e "$GH_LOG" ]
  [ ! -e "$RECORD" ]

  echo 'ship-unprotected me/*' >"$MY_AUTONOMY_CONF"
  run --separate-stderr bash "$AUTONOMY" "$REPO"
  [ "$output" = "strict me/app" ]
}

@test "a ship line does not make a repository without rulesets ship-unprotected" {
  GH_FAIL=404 run --separate-stderr bash "$AUTONOMY" "$REPO"
  [ "$output" = "strict me/app" ]
  [[ "$stderr" != *"ship-unprotected"* ]]
}

@test "guard: a ship-unprotected repository merges only a PR whose checks passed" {
  echo 'ship-unprotected me/app' >"$MY_AUTONOMY_CONF"
  GH_CONCLUSION=FAILURE run --separate-stderr bash -c 'cd "$1" && PATH="$2:$PATH" gh pr merge 3 --squash' _ "$REPO" "$SHIMS"
  [ "$status" -eq 1 ]
  [[ "$stderr" == *"ship-unprotected"* ]]
  ! grep -q 'pr merge' "$GH_LOG"

  run --separate-stderr bash -c 'cd "$1" && PATH="$2:$PATH" gh pr merge 3 --squash' _ "$REPO" "$SHIMS"
  [ "$status" -eq 0 ]
  grep -qx 'pr view --json headRefOid,statusCheckRollup 3' "$GH_LOG"
  grep -qx 'pr merge 3 --squash --match-head-commit 0123456789abcdef0123456789abcdef01234567' "$GH_LOG"
}
