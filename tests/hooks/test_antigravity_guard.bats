#!/usr/bin/env bats
# Tests for scripts/hooks/antigravity-guard.sh, the root hooks.json that
# registers it as an Antigravity PreToolUse hook, and the shims install.sh
# links into $HOME/.gemini/antigravity-cli/bin, which Antigravity puts first
# on its commands' PATH.
#
# Contract under test:
#   - Without both shims linked, or without the settings that let sandboxed
#     commands read this toolkit and its data directory, a run_command call,
#     or a manage_task send_input whose Input is a command, that looks
#     outbound is denied.
#   - With them, a call outbound-guard.sh objects to gets its decision and
#     reason back in Antigravity's {decision, reason} shape; "ask" becomes
#     "force_ask" so an "Always Allow" setting cannot skip it. The rules run
#     when the command runs, in the shims and git hooks it reaches through
#     that PATH.
#   - Every other call, and unreadable input, gets {"decision":"allow"}.
#   - The hook always exits 0 (Antigravity ignores a failing hook).

load ../test_env

bats_require_minimum_version 1.5.0

setup() {
  export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.com GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.com
  REPO_ROOT="$(cd "$BATS_TEST_DIRNAME/../.." && pwd)"
  HOOK="$REPO_ROOT/scripts/hooks/antigravity-guard.sh"
  TMP="$BATS_TEST_TMPDIR"
  REPO="$TMP/repo"
  git init -q --bare -b main "$TMP/remote.git"
  git init -q -b main "$REPO"
  git -C "$REPO" -c user.email=t@example.com -c user.name=t commit -q --allow-empty -m init
  git -C "$REPO" remote add origin "$TMP/remote.git"
  git -C "$REPO" checkout -q -b feature/x
  export MY_AUTONOMY_CONF="$TMP/autonomy.conf"
  export MY_TOOLKIT_DATA="$TMP/data"
  mkdir -p "$MY_TOOLKIT_DATA/ship-ready"
  date +%s >"$MY_TOOLKIT_DATA/ship-ready/me__app"
  AGY_BIN="$TMP/home/.gemini/antigravity-cli/bin"
  mkdir -p "$AGY_BIN" "$TMP/stub"
  printf '#!/bin/sh\necho "$*" >>"%s/gh.log"\n' "$TMP" >"$TMP/stub/gh"
  chmod +x "$TMP/stub/gh"
}

teardown() {
  chmod -R u+w "$TMP" 2>/dev/null || true
}

link_shims() {
  ln -s "$REPO_ROOT/scripts/hooks/shims/git" "$AGY_BIN/git"
  ln -s "$REPO_ROOT/scripts/hooks/shims/gh" "$AGY_BIN/gh"
  jq -n --arg a "read_file($REPO_ROOT)" --arg b "read_file($MY_TOOLKIT_DATA)" \
    '{permissions: {allow: ["command(git status)", $a, $b]}}' >"$AGY_BIN/../settings.json"
}

# run_command_payload CMD — the PreToolUse payload Antigravity documents.
run_command_payload() {
  jq -cn --arg c "$1" --arg d "$REPO" '{
    toolCall: {name: "run_command", args: {CommandLine: $c, Cwd: $d, WaitMsBeforeAsync: 5000}},
    stepIdx: 19,
    conversationId: "ec33ebf9-0cba-4100-8142-c61503f6c587",
    workspacePaths: [$d],
    modelName: "gemini-3.6-flash-medium"
  }'
}

run_hook() {
  run env HOME="$TMP/home" bash "$HOOK" < <(printf '%s' "$1")
  [ "$status" -eq 0 ]
}

# run_as_agy CMD — run CMD in REPO with the PATH Antigravity gives its
# commands: its bin directory first, then a stub gh standing in for GitHub.
run_as_agy() {
  run --separate-stderr env HOME="$TMP/home" PATH="$AGY_BIN:$TMP/stub:$PATH" bash -c "cd \"$REPO\" && $1"
}

@test "without the shims a command that looks outbound is denied with the guard's reason" {
  run_hook "$(run_command_payload 'git push -u origin feature/x')"
  [ "$(printf '%s' "$output" | jq -r .decision)" = "deny" ]
  [[ "$(printf '%s' "$output" | jq -r .reason)" == outbound-guard:*shim* ]]
  ln -s /elsewhere/git "$AGY_BIN/git"
  ln -s "$REPO_ROOT/scripts/hooks/shims/gh" "$AGY_BIN/gh"
  run_hook "$(run_command_payload 'gh pr view 3')"
  [ "$(printf '%s' "$output" | jq -r .decision)" = "deny" ]
  run_hook "$(run_command_payload 'ls -la')"
  [ "$output" = '{"decision":"allow"}' ]
  rm "$AGY_BIN/git" "$AGY_BIN/gh"
  link_shims
  run_hook "$(run_command_payload 'git push -u origin feature/x')"
  [ "$output" = '{"decision":"allow"}' ]
  jq -n '{permissions: {allow: ["command(git status)"]}}' >"$AGY_BIN/../settings.json"
  run_hook "$(run_command_payload 'git push -u origin feature/x')"
  [ "$(printf '%s' "$output" | jq -r .decision)" = "deny" ]
}

@test "with the shims a push to the default branch is stopped when it runs" {
  link_shims
  run_hook "$(run_command_payload 'git push origin main')"
  [ "$output" = '{"decision":"allow"}' ]
  run_as_agy 'git push origin main'
  [ "$status" -ne 0 ]
  [[ "$stderr" == *"outbound-guard: 既定の branch（main）"* ]]
  [ -z "$(git -C "$TMP/remote.git" for-each-ref)" ]
  run_as_agy 'X=push; git ${X} -u origin feature/x'
  [ "$status" -eq 0 ]
  [ -n "$(git -C "$TMP/remote.git" for-each-ref refs/heads/feature/x)" ]
}

@test "with the shims a non-draft PR in a strict repository is stopped when it runs" {
  link_shims
  run_as_agy 'gh pr create --title t --body b'
  [ "$status" -eq 1 ]
  [[ "$stderr" == *"draft"* ]]
  [ ! -e "$TMP/gh.log" ]
}

@test "tag push always asks" {
  link_shims
  run_hook "$(run_command_payload 'git push --tags')"
  [ "$(printf '%s' "$output" | jq -r .decision)" = "force_ask" ]
}

@test "the repository is taken from where the command runs, so ship mode allows merging" {
  link_shims
  git -C "$REPO" remote set-url origin git@github.com:me/app.git
  echo 'ship me/*' >"$MY_AUTONOMY_CONF"
  run_as_agy 'gh pr merge 3 --squash'
  [ "$status" -eq 0 ]
  grep -qx 'pr merge 3 --squash' "$TMP/gh.log"
}

@test "input sent to a background command is checked like a command" {
  run_hook "$(jq -cn --arg d "$REPO" '{
    toolCall: {name: "manage_task", args: {Action: "send_input", Input: "git push origin main\n", TaskId: "c/task-5"}},
    cwd: $d, workspacePaths: [$d]}')"
  [ "$(printf '%s' "$output" | jq -r .decision)" = "deny" ]
}

@test "manage_task actions other than send_input are allowed" {
  run_hook '{"toolCall":{"name":"manage_task","args":{"Action":"kill","TaskId":"c/task-5"}}}'
  [ "$output" = '{"decision":"allow"}' ]
}

@test "other tools are allowed" {
  run_hook '{"toolCall":{"name":"view_file","args":{"AbsolutePath":"/etc/hosts"}}}'
  [ "$output" = '{"decision":"allow"}' ]
}

@test "unreadable input is allowed and exits 0" {
  run_hook 'not json'
  [ "$output" = '{"decision":"allow"}' ]
  run_hook ''
  [ "$output" = '{"decision":"allow"}' ]
}

@test "hooks.json registers the hook on run_command and manage_task with a plugin-relative command" {
  local cmd
  [ "$(jq -c '[."outbound-guard".PreToolUse[].matcher]' "$REPO_ROOT/hooks.json")" = '["run_command","manage_task"]' ]
  for cmd in $(jq -r '."outbound-guard".PreToolUse[].hooks[].command' "$REPO_ROOT/hooks.json"); do
    [[ "$cmd" == ./* ]]
    [ -x "$REPO_ROOT/$cmd" ]
  done
}

@test "the Antigravity manifest names the plugin my and keeps to the schema's keys" {
  local m="$REPO_ROOT/.antigravity-plugin/plugin.json"
  [ "$(jq -r .name "$m")" = "my" ]
  [ "$(jq -r '[keys[] | select(IN("$schema","name","displayName","description","version","disabled","logo","suggestedPrompts","skills","author","homepage","repository","license","keywords","extensions") | not)] | length' "$m")" = "0" ]
}
