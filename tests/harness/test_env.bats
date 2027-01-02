#!/usr/bin/env bats
# Tests for tests/test_env.bash, which every bats file loads first.
#
# Contract under test:
#   - After it, no GIT_*, GH_*, MY_*, CLAUDE_*, ORCA_* or AGY_* variable is
#     left, and no PATH entry holds the guard's git or gh shim, linked or not;
#     the other PATH entries stay in order, after tests/no-gh.
#   - A gh call reaches the stub the test put on PATH, through the shim or not;
#     without a stub it fails, and the real gh is never run.
#   - What setup_file exports reaches every test of the file.
#   - Every bats file under tests/ loads it.

load ../test_env

setup_file() {
  export MY_TOOLKIT_DATA="$BATS_FILE_TMPDIR/data"
}

setup() {
  REPO_ROOT="$(cd "$BATS_TEST_DIRNAME/../.." && pwd)"
  TMP="$BATS_TEST_TMPDIR"
}

@test "a session's shims and git settings are gone after it, and the rest of PATH stays" {
  mkdir -p "$TMP/agy-bin" "$TMP/other"
  ln -s "$REPO_ROOT/scripts/hooks/shims/gh" "$TMP/agy-bin/gh"
  printf '#!/bin/sh\necho other\n' >"$TMP/other/git"
  chmod +x "$TMP/other/git"
  run env -u TEST_ENV_CLEARED PATH="$REPO_ROOT/scripts/hooks/shims:$TMP/agy-bin:$TMP/other:$PATH" \
    GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0="$TMP/hooks" \
    GH_REPO=me/x MY_TOOLKIT_DATA="$TMP/data" CLAUDE_ENV_FILE="$TMP/env" ORCA_TERMINAL_HANDLE=t AGY_BIN="$TMP/agy-bin" \
    bash -c '. "$1/tests/test_env.bash"; env | grep -E "^(GIT|GH|MY|CLAUDE|ORCA|AGY)_" ; echo "PATH=$PATH"' _ "$REPO_ROOT"
  [ "$status" -eq 0 ]
  [ "${#lines[@]}" -eq 1 ]
  no_gh="$(no_gh_path)"
  [ "${lines[0]}" = "PATH=$no_gh:$TMP/other:${PATH#"$no_gh:"}" ]
}

@test "a variable setup_file exports stays in the test" {
  [ "$MY_TOOLKIT_DATA" = "$BATS_FILE_TMPDIR/data" ]
}

@test "every bats file loads it" {
  local f missing=""
  while IFS= read -r f; do
    grep -qx 'load ../test_env' "$f" || missing="$missing $f"
  done < <(find "$REPO_ROOT/tests" -name '*.bats' -type f)
  [ -z "$missing" ] || { echo "not loading tests/test_env.bash:$missing"; return 1; }
}

@test "gh reaches the test's stub through the shim, with its arguments as given" {
  mkdir -p "$TMP/stub"
  printf '#!/bin/sh\nprintf "stub:"\nprintf "[%%s]" "$@"\n' >"$TMP/stub/gh"
  chmod +x "$TMP/stub/gh"
  cd "$TMP"
  PATH="$REPO_ROOT/scripts/hooks/shims:$TMP/stub:$PATH" run gh pr view 3 '*' "it's" 'a "b" \c' ''
  [ "$status" -eq 0 ]
  [ "$output" = "stub:[pr][view][3][*][it's][a \"b\" \\c][]" ]
}

@test "gh without a stub fails, through the shim or not, and the real gh is not run" {
  run gh --version
  [ "$status" -eq 97 ]
  PATH="$REPO_ROOT/scripts/hooks/shims:$PATH" run gh --version
  [ "$status" -eq 97 ]
  [[ "$output" == *"no-gh: a test called gh without a stub"* ]]
}

@test "on Windows a program that looks for gh.exe finds one that only fails" {
  case "$OSTYPE" in msys* | cygwin*) ;; *) skip "gh has no .exe here" ;; esac
  PATH="${PATH#*:}" run gh pr view 3
  [ "$status" -ne 0 ]
  [ -z "$output" ]
}
