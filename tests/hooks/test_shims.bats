#!/usr/bin/env bats
# Tests for the git and gh shims in scripts/hooks/shims when the shims of
# more than one checkout (a worktree, Antigravity's links) are on PATH.
#
# Contract under test:
#   - A shim runs the first git or gh on PATH that is no checkout's shim, with
#     or without a bin/my-toolkit for the machine.
#   - With no real one after the shims, the call is stopped (exit 127), not
#     run unjudged.

bats_require_minimum_version 1.5.0

load ../test_env
load ../fake_bin

setup() {
  REPO_ROOT="$(cd "$BATS_TEST_DIRNAME/../.." && pwd)"
  TMP="$BATS_TEST_TMPDIR"
  export HOME="$TMP/home" MY_TOOLKIT_DATA="$TMP/data"
  mkdir -p "$HOME" "$TMP/real" "$TMP/tools"
  local t
  for t in bash head grep readlink; do link_tool "$TMP/tools" "$t"; done
  TOOLS="$TMP/tools"
  # A Windows program finds no script: the shims' binary needs the real sh.exe,
  # in a directory that holds no git or gh.
  case "$OSTYPE" in msys* | cygwin*)
    TOOLS="$TOOLS:$(dirname "$(type -P sh)")"
    [ ! -e "${TOOLS##*:}/git" ] && [ ! -e "${TOOLS##*:}/gh" ] ;;
  esac
  printf '#!/bin/bash\necho "real gh $*"\n' | fake_bin "$TMP/real/gh"
  link_git
}

# link_git — the real git as $TMP/real/git.
link_git() {
  case "$OSTYPE" in
    msys* | cygwin*) link_tool "$TMP/real" git ;;
    *) ln -s "$(git --exec-path)/git" "$TMP/real/git" ;;
  esac
}

teardown() {
  chmod -R u+w "$TMP" 2>/dev/null || true
}

# checkout NAME [bin] — a copy of the shims at $TMP/NAME/scripts/hooks/shims,
# with this checkout's bin/ next to them when the second argument is bin.
checkout() {
  mkdir -p "$TMP/$1/scripts/hooks" "$TMP/$1/scripts/lib"
  cp -R "$REPO_ROOT/scripts/hooks/shims" "$TMP/$1/scripts/hooks/"
  [ "${2:-}" != bin ] || ln -s "$REPO_ROOT/bin" "$TMP/$1/bin"
  printf '%s' "$TMP/$1/scripts/hooks/shims"
}

# limited CMD... — run CMD, killed after 10 seconds (exit 124), so shims that
# call each other fail the test instead of hanging it.
limited() {
  local pid i=0
  "$@" &
  pid=$!
  while kill -0 "$pid" 2>/dev/null; do
    if [ "$i" -ge 100 ]; then
      kill -9 "$pid" 2>/dev/null
      wait "$pid" 2>/dev/null
      return 124
    fi
    sleep 0.1
    i=$((i + 1))
  done
  wait "$pid"
}

# shims_path [nobin] — the shims of this checkout (or, with nobin, of a
# checkout without bin/) and of another checkout first on PATH.
shims_path() {
  if [ "${1:-}" = nobin ]; then
    printf '%s:%s' "$(checkout co1)" "$(checkout co2)"
  else
    printf '%s:%s' "$REPO_ROOT/scripts/hooks/shims" "$(checkout co bin)"
  fi
}

@test "git runs the real git when the shims of two checkouts are on PATH" {
  run limited env PATH="$(shims_path):$TMP/real:$TOOLS" git --version
  [ "$status" -eq 0 ]
  [[ "$output" == "git version"* ]]
}

@test "gh runs the real gh when the shims of two checkouts are on PATH" {
  run limited env PATH="$(shims_path):$TMP/real:$TOOLS" gh --version
  [ "$status" -eq 0 ]
  [ "$output" = "real gh --version" ]
}

@test "git without a binary runs the real git when the shims of two checkouts are on PATH" {
  run limited env PATH="$(shims_path nobin):$TMP/real:$TOOLS" git --version
  [ "$status" -eq 0 ]
  [[ "$output" == "git version"* ]]
}

@test "git is stopped when only shims are on PATH" {
  run -127 limited env PATH="$(shims_path):$TOOLS" git --version
  [[ "$output" == *"git が shim の後の PATH にない"* ]]
}

@test "git without a binary is stopped when only shims are on PATH" {
  run -127 limited env PATH="$(shims_path nobin):$TOOLS" git --version
  [[ "$output" == *"git が shim の後の PATH にない"* ]]
}

@test "gh is stopped when no real gh is on PATH" {
  rm "$TMP/real/gh"
  run -127 limited env PATH="$(shims_path):$TMP/real:$TOOLS" gh --version
  [[ "$output" == *"gh が shim の後の PATH にない"* ]]
}

@test "gh is stopped when no real git is on PATH" {
  rm "$TMP/real/git"
  run -127 limited env PATH="$(shims_path):$TMP/real:$TOOLS" gh --version
  [[ "$output" == *"git が shim の後の PATH にない"* ]]
}
