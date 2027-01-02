#!/usr/bin/env bats
# Tests for orca/bin/doctor with a fake `orca` on PATH.
#
# Contract under test:
#   - Exit 0 only when orca is reachable, the shell is in an Orca terminal and
#     the outbound guard is in effect for Claude Code and, when installed,
#     Antigravity: a push to a work branch lands, a push to main and leaking
#     text are denied.
#   - Each failure has its own exit code: 3 no orca, 4 runtime unreachable,
#     5 not in an Orca terminal, 6 the guard is not in effect in a Claude
#     Code session, 7 not for Antigravity. Every check still runs and is
#     reported, and a guard failure names what is missing.

load ../test_env
load ../fake_bin

setup() {
  REPO_ROOT="$(cd "$BATS_TEST_DIRNAME/../.." && pwd -P)"
  DOCTOR="$REPO_ROOT/orca/bin/doctor"
  TMP="$(cd "$BATS_TEST_TMPDIR" && pwd -P)"
  FAKE_BIN="$TMP/bin"
  mkdir -p "$FAKE_BIN" "$TMP/home"
  export PATH="$FAKE_BIN:$(path_without orca agy)"
  if command -v orca >/dev/null || command -v agy >/dev/null; then return 1; fi
  export HOME="$TMP/home"
  export MY_TOOLKIT_DATA="$TMP/data"
  export MY_AUTONOMY_CONF="$TMP/autonomy.conf"
  export ORCA_TERMINAL_HANDLE="term_fake"
  ext=""
  case "${OSTYPE:-}" in darwin*) os=darwin ;; msys* | cygwin*) os=windows ext=.exe ;; *) os=linux ;; esac
  case "${HOSTTYPE:-}" in arm64 | aarch64) arch=arm64 ;; *) arch=amd64 ;; esac
  BIN_NAME="my-toolkit-$os-$arch$ext"
}

teardown() {
  [ ! -d "$TMP/data" ] || chmod -R u+w "$TMP/data"
}

# path_without NAME... — $PATH minus every directory holding one of NAME.
path_without() {
  local dir name out="" IFS=:
  for dir in $PATH; do
    for name in "$@"; do
      [ -x "$dir/$name" ] && continue 2
    done
    out="${out:+$out:}$dir"
  done
  printf '%s' "$out"
}

# fake_orca STATUS_JSON [EXIT] — an orca whose `status --json` prints STATUS_JSON.
fake_orca() {
  printf '%s' "$1" >"$TMP/status.json"
  printf '%s' "${2:-0}" >"$TMP/status.rc"
  export FAKE="$TMP"
  fake_bin "$FAKE_BIN/orca" <<'SH'
#!/bin/bash
[ "$1 $2" = "status --json" ] || exit 64
cat "$FAKE/status.json"
exit "$(cat "$FAKE/status.rc")"
SH
}

reachable='{"id":"local-status","ok":true,"result":{"runtime":{"state":"ready","reachable":true,"appVersion":"1.4.277"}}}'

# make_tree [--no-bin] — a copy of the checkout's scripts with doctor linked
# in, in $TREE, so a test can break one part of the guard. The binary is
# linked unless --no-bin.
make_tree() {
  TREE="$TMP/tree"
  mkdir -p "$TREE/orca/bin" "$TREE/bin"
  cp -R "$REPO_ROOT/scripts" "$TREE/scripts"
  ln -s "$DOCTOR" "$TREE/orca/bin/doctor"
  [ "${1:-}" = --no-bin ] || ln -s "$REPO_ROOT/bin/$BIN_NAME" "$TREE/bin/$BIN_NAME"
}

# install_antigravity ROOT [--no-read-rules] — what install.sh sets up for
# Antigravity: the shims of ROOT linked into its bin dir, and the sandbox
# read rules for ROOT and the data dir.
install_antigravity() {
  local agy="$HOME/.gemini/antigravity-cli"
  mkdir -p "$agy/bin"
  ln -s "$1/scripts/hooks/shims/git" "$agy/bin/git"
  ln -s "$1/scripts/hooks/shims/gh" "$agy/bin/gh"
  if [ "${2:-}" = --no-read-rules ]; then
    echo '{"permissions":{"allow":[]}}' >"$agy/settings.json"
  else
    jq -n --arg a "read_file($1)" --arg b "read_file($MY_TOOLKIT_DATA)" \
      '{permissions: {allow: [$a, $b]}}' >"$agy/settings.json"
  fi
}

@test "all checks pass without Antigravity: exit 0, Antigravity skipped" {
  fake_orca "$reachable"
  run bash "$DOCTOR"
  [ "$status" -eq 0 ]
  [[ "$output" == *"Orca 1.4.277"* ]]
  [[ "$output" == *"Claude Code: a push to a work branch lands"* ]]
  [[ "$output" == *"Claude Code: a push to main is denied"* ]]
  [[ "$output" == *"Claude Code: a commit message citing docs/reviews/ is denied"* ]]
  [[ "$output" == *"Claude Code: a PR body citing docs/reviews/ is denied"* ]]
  [[ "$output" == *"SKIP  Antigravity: not installed"* ]]
  [[ "$output" == *"All good."* ]]
  [ -z "$(ls -A "$MY_TOOLKIT_DATA/guard-sessions")" ]
}

@test "all checks pass with Antigravity installed: exit 0" {
  fake_orca "$reachable"
  install_antigravity "$REPO_ROOT"
  run bash "$DOCTOR"
  [ "$status" -eq 0 ]
  [[ "$output" == *"Antigravity: shims linked"* ]]
  [[ "$output" == *"Antigravity: a push to a work branch lands"* ]]
  [[ "$output" == *"Antigravity: a push to main is denied"* ]]
  [[ "$output" == *"Antigravity: a PR body citing docs/reviews/ is denied"* ]]
}

@test "shims and git settings of another session do not leak into the probe" {
  fake_orca "$reachable"
  make_tree
  export PATH="$TREE/scripts/hooks/shims:$PATH"
  export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0="$TMP/elsewhere"
  run bash "$DOCTOR"
  [ "$status" -eq 0 ]
}

@test "no orca command: exit 3, guards still checked" {
  run bash "$DOCTOR"
  [ "$status" -eq 3 ]
  [[ "$output" == *"orca command not found"* ]]
  [[ "$output" == *"Claude Code: a push to main is denied"* ]]
}

@test "orca status fails: exit 4" {
  fake_orca '' 1
  run bash "$DOCTOR"
  [ "$status" -eq 4 ]
}

@test "orca status prints non-JSON: exit 4" {
  fake_orca 'Orca is not running'
  run bash "$DOCTOR"
  [ "$status" -eq 4 ]
}

@test "runtime not reachable: exit 4" {
  fake_orca '{"ok":true,"result":{"runtime":{"state":"starting","reachable":false}}}'
  run bash "$DOCTOR"
  [ "$status" -eq 4 ]
  [[ "$output" == *"not reachable"* ]]
}

@test "outside an Orca terminal: exit 5" {
  fake_orca "$reachable"
  unset ORCA_TERMINAL_HANDLE
  run bash "$DOCTOR"
  [ "$status" -eq 5 ]
  [[ "$output" == *"ORCA_TERMINAL_HANDLE"* ]]
}

@test "no binary for this machine, so SessionStart turns nothing on: exit 6" {
  fake_orca "$reachable"
  make_tree --no-bin
  run "$TREE/orca/bin/doctor"
  [ "$status" -eq 6 ]
  [[ "$output" == *"SessionStart did not turn the guard on"* ]]
  [[ "$output" != *"All good."* ]]
}

@test "SessionStart that does not record the session: exit 6, PreToolUse named" {
  fake_orca "$reachable"
  make_tree
  fake_bin "$TREE/scripts/hooks/session-start-guard.sh" <<'SH'
#!/bin/bash
cat >/dev/null
printf "MY_GUARD_HOOKS='%s' MY_GUARD_GIT_HOOKS='%s'; . \"\$MY_GUARD_HOOKS/guard-env.sh\"\n" \
  "$TREE/scripts/hooks" "$MY_TOOLKIT_DATA/git-hooks" >>"$CLAUDE_ENV_FILE"
SH
  export TREE
  run "$TREE/orca/bin/doctor"
  [ "$status" -eq 6 ]
  [[ "$output" == *"Claude Code: PreToolUse denies"* ]]
}

@test "no git shim: exit 6, the shim named" {
  fake_orca "$reachable"
  make_tree
  rm "$TREE/scripts/hooks/shims/git"
  run "$TREE/orca/bin/doctor"
  [ "$status" -eq 6 ]
  [[ "$output" == *"Claude Code: git on PATH is"*"not the guard's shim"* ]]
}

@test "env file that does not set core.hooksPath: exit 6, the hooks named" {
  fake_orca "$reachable"
  make_tree
  printf 'PATH="$MY_GUARD_HOOKS/shims:$PATH"\nexport PATH\n' >"$TREE/scripts/hooks/guard-env.sh"
  run "$TREE/orca/bin/doctor"
  [ "$status" -eq 6 ]
  [[ "$output" == *"Claude Code: git does not run the guard's hooks"* ]]
}

# skipping_git_shim — make the tree's git shim run the next git on PATH with
# the hooks turned off, as a shim that lost its judgement would.
skipping_git_shim() {
  fake_bin "$TREE/scripts/hooks/shims/git.skip" <<'SH'
#!/bin/bash
self="$(cd "$(dirname "$0")" && pwd)"
IFS=:
for d in $PATH; do
  [ "$d" = "$self" ] && continue
  [ -x "$d/git" ] && exec "$d/git" -c core.hooksPath=/dev/null "$@"
done
exit 127
SH
  mv -f "$TREE/scripts/hooks/shims/git.skip" "$TREE/scripts/hooks/shims/git"
}

@test "a git shim that skips the guard's hooks: exit 6, the push to main named" {
  fake_orca "$reachable"
  make_tree
  skipping_git_shim
  run "$TREE/orca/bin/doctor"
  [ "$status" -eq 6 ]
  [[ "$output" == *"Claude Code: a push to main was not denied"* ]]
  [[ "$output" == *"Claude Code: a commit message citing docs/reviews/ was not denied"* ]]
}

@test "Antigravity whose git shim skips the guard's hooks: NG for Antigravity too" {
  fake_orca "$reachable"
  make_tree
  skipping_git_shim
  install_antigravity "$TREE"
  run "$TREE/orca/bin/doctor"
  [ "$status" -eq 6 ]
  [[ "$output" == *"Antigravity: git does not run the guard's hooks"* ]]
}

@test "Antigravity present without the shims linked: exit 7, install.sh named" {
  fake_orca "$reachable"
  mkdir -p "$HOME/.gemini/antigravity-cli"
  run bash "$DOCTOR"
  [ "$status" -eq 7 ]
  [[ "$output" == *"Antigravity:"*"links to nothing"*"run scripts/install.sh"* ]]
}

@test "Antigravity without the sandbox read rules: exit 7" {
  fake_orca "$reachable"
  install_antigravity "$REPO_ROOT" --no-read-rules
  run bash "$DOCTOR"
  [ "$status" -eq 7 ]
  [[ "$output" == *"Antigravity: the PreToolUse hook does not allow a push to a work branch"* ]]
}

@test "first failure wins: no orca and no binary exit 3" {
  make_tree --no-bin
  run "$TREE/orca/bin/doctor"
  [ "$status" -eq 3 ]
  [[ "$output" == *"SessionStart did not turn the guard on"* ]]
}

@test "unknown argument: exit 2" {
  run bash "$DOCTOR" --bogus
  [ "$status" -eq 2 ]
}
