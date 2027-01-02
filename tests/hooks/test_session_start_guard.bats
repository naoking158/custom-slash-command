#!/usr/bin/env bats
# Tests for scripts/hooks/session-start-guard.sh and the guard-env.sh line it
# leaves in CLAUDE_ENV_FILE, which Claude Code runs before every Bash command
# in the user's shell.
#
# Contract under test:
#   - After the hook, a command run in bash or zsh finds the gh and git shims
#     first on PATH and the guard's hooks directory as core.hooksPath.
#   - Running the env file again, or a SessionStart again (resume, compact),
#     adds nothing twice; GIT_CONFIG settings the shell already has stay.
#   - The PreToolUse hook takes the session as guarded only after the hook ran.
#   - Without CLAUDE_ENV_FILE nothing is written or recorded.

load ../test_env

setup() {
  REPO_ROOT="$(cd "$BATS_TEST_DIRNAME/../.." && pwd)"
  HOOK="$REPO_ROOT/scripts/hooks/session-start-guard.sh"
  GUARD="$REPO_ROOT/scripts/hooks/outbound-guard.sh"
  TMP="$BATS_TEST_TMPDIR"
  export MY_TOOLKIT_DATA="$TMP/data" CLAUDE_ENV_FILE="$TMP/env.sh"
  : >"$CLAUDE_ENV_FILE"
}

teardown() {
  chmod -R u+w "$TMP" 2>/dev/null || true
}

start() {
  printf '{"session_id":"s1","hook_event_name":"SessionStart","source":"startup"}' | bash "$HOOK"
}

# in_shell SHELL CODE — run CODE in SHELL after the env file, as Claude Code does.
in_shell() {
  "$1" -c ". \"\$CLAUDE_ENV_FILE\"; $2"
}

guard_decision() {
  local out
  out="$(jq -cn --arg c "$1" '{tool_name:"Bash",cwd:"/",session_id:"s1",tool_input:{command:$c}}' | bash "$GUARD")"
  if [ -z "$out" ]; then echo allow; else printf '%s' "$out" | jq -r '.hookSpecificOutput.permissionDecision'; fi
}

@test "a command after the hook runs the shims and has the guard's hooks" {
  start
  for sh in bash /bin/bash zsh; do
    command -v "$sh" >/dev/null || continue
    run in_shell "$sh" 'command -v gh; command -v git; git config --get core.hooksPath'
    [ "$status" -eq 0 ]
    [ "${lines[0]}" = "$REPO_ROOT/scripts/hooks/shims/gh" ]
    [ "${lines[1]}" = "$REPO_ROOT/scripts/hooks/shims/git" ]
    [ "${lines[2]}" -ef "$MY_TOOLKIT_DATA/git-hooks" ]
  done
  [ -x "$MY_TOOLKIT_DATA/git-hooks/pre-push" ]
}

@test "running the env file or the hook again adds nothing twice and keeps the shell's settings" {
  start
  start
  run in_shell bash '. "$CLAUDE_ENV_FILE"; echo "$GIT_CONFIG_COUNT"; echo "$PATH" | tr : "\n" | grep -c "/scripts/hooks/shims$"'
  [ "${lines[0]}" = 1 ]
  [ "${lines[1]}" = 1 ]
  run env GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=user.name GIT_CONFIG_VALUE_0=someone \
    bash -c '. "$CLAUDE_ENV_FILE"; git config --get user.name; git config --get core.hooksPath; echo "$GIT_CONFIG_COUNT"'
  [ "${lines[0]}" = someone ]
  [ "${lines[1]}" -ef "$MY_TOOLKIT_DATA/git-hooks" ]
  [ "${lines[2]}" = 2 ]
}

@test "the PreToolUse hook takes the session as guarded only after the hook ran" {
  [ "$(guard_decision 'git push origin feature/x')" = deny ]
  start
  [ "$(guard_decision 'git push origin feature/x')" = allow ]
  [ "$(guard_decision 'git push --tags')" = ask ]
}

@test "without CLAUDE_ENV_FILE nothing is written or recorded" {
  unset CLAUDE_ENV_FILE
  run start
  [ "$status" -eq 0 ]
  [ ! -e "$MY_TOOLKIT_DATA/guard-sessions/s1" ]
}
