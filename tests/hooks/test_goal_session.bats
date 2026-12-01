#!/usr/bin/env bats
# Tests for the Claude Code hooks that give a goal session its deny rules when
# autopilot starts in an Orca worktree: scripts/hooks/autopilot-arm.sh (Skill)
# and scripts/hooks/goal-deny.sh (Bash and MCP tools).
#
# Contract under test:
#   - autopilot-arm.sh writes my-autopilot-worktree, holding the goal, into the
#     Git dir of a linked worktree when an Orca-launched session starts
#     my:autopilot; it never marks a main checkout, a session Orca did not
#     launch, another skill, or a worktree already marked. When it cannot
#     write the marker, the Skill call is denied.
#   - goal-deny.sh denies, in a marked worktree only, the tools of the MCP
#     servers and the Bash commands that orca/settings/goal.deny.json names.
#   - hooks/hooks.json registers both.

load ../test_env

setup() {
  REPO_ROOT="$(cd "$BATS_TEST_DIRNAME/../.." && pwd)"
  ARM="$REPO_ROOT/scripts/hooks/autopilot-arm.sh"
  DENY="$REPO_ROOT/scripts/hooks/goal-deny.sh"
  TMP="$BATS_TEST_TMPDIR"
  git init -q -b main "$TMP/repo"
  git -C "$TMP/repo" -c user.name=t -c user.email=t@t commit -q --allow-empty -m init
  git -C "$TMP/repo" worktree add -q "$TMP/wt" -b work
  MARKER="$(git -C "$TMP/wt" rev-parse --absolute-git-dir)/my-autopilot-worktree"
}

skill_payload() { jq -cn --arg s "$1" --arg cwd "$2" '{tool_name: "Skill", tool_input: {skill: $s, args: "ship the thing"}, cwd: $cwd}'; }
bash_payload() { jq -cn --arg c "$1" --arg cwd "$2" '{tool_name: "Bash", tool_input: {command: $c}, cwd: $cwd}'; }
mcp_payload() { jq -cn --arg n "$1" --arg cwd "$2" '{tool_name: $n, tool_input: {}, cwd: $cwd}'; }

# decision HOOK PAYLOAD — the permissionDecision the hook prints, or "none".
decision() {
  run bash "$1" < <(printf '%s' "$2")
  [ "$status" -eq 0 ] || return 1
  if [ -z "$output" ]; then echo none; else printf '%s' "$output" | jq -r .hookSpecificOutput.permissionDecision; fi
}

@test "arm: an Orca session starting my:autopilot in a linked worktree marks it with the goal" {
  ORCA_TERMINAL_HANDLE=t1 CLAUDE_PROJECT_DIR="$TMP/wt" run bash "$ARM" < <(skill_payload my:autopilot "$TMP/wt")
  [ "$status" -eq 0 ]
  [ -z "$output" ]
  [ "$(cat "$MARKER")" = "ship the thing" ]
}

@test "arm: the project directory falls back to the call's cwd" {
  ORCA_TERMINAL_HANDLE=t1 run bash "$ARM" < <(skill_payload my:autopilot "$TMP/wt")
  [ -f "$MARKER" ]
}

@test "arm: a main checkout, a session Orca did not launch, and another skill are not marked" {
  ORCA_TERMINAL_HANDLE=t1 CLAUDE_PROJECT_DIR="$TMP/repo" run bash "$ARM" < <(skill_payload my:autopilot "$TMP/repo")
  [ ! -e "$TMP/repo/.git/my-autopilot-worktree" ]
  CLAUDE_PROJECT_DIR="$TMP/wt" run bash "$ARM" < <(skill_payload my:autopilot "$TMP/wt")
  [ ! -e "$MARKER" ]
  ORCA_TERMINAL_HANDLE=t1 CLAUDE_PROJECT_DIR="$TMP/wt" run bash "$ARM" < <(skill_payload my:review "$TMP/wt")
  [ ! -e "$MARKER" ]
}

@test "arm: a marker start-goal wrote is kept" {
  printf 'the start-goal goal\n' >"$MARKER"
  ORCA_TERMINAL_HANDLE=t1 CLAUDE_PROJECT_DIR="$TMP/wt" run bash "$ARM" < <(skill_payload my:autopilot "$TMP/wt")
  [ "$(cat "$MARKER")" = "the start-goal goal" ]
}

@test "arm: a marker it cannot write denies the Skill call" {
  local git_dir="${MARKER%/*}"
  chmod a-w "$git_dir"
  ORCA_TERMINAL_HANDLE=t1 CLAUDE_PROJECT_DIR="$TMP/wt" run bash "$ARM" < <(skill_payload my:autopilot "$TMP/wt")
  chmod u+w "$git_dir"
  [ "$status" -eq 0 ]
  [ "$(printf '%s' "$output" | jq -r .hookSpecificOutput.permissionDecision)" = deny ]
}

@test "deny: a marked worktree denies the goal rules' MCP servers and orca slack, and nothing else" {
  : >"$MARKER"
  export CLAUDE_PROJECT_DIR="$TMP/wt"
  [ "$(decision "$DENY" "$(bash_payload 'orca slack --help' "$TMP/wt")")" = deny ]
  [ "$(decision "$DENY" "$(bash_payload 'git status && orca  slack x' "$TMP/wt")")" = deny ]
  [ "$(decision "$DENY" "$(mcp_payload mcp__claude_ai_Slack__slack_send_message "$TMP/wt")")" = deny ]
  [ "$(decision "$DENY" "$(mcp_payload mcp__notion__notion-search "$TMP/wt")")" = deny ]
  [ "$(decision "$DENY" "$(mcp_payload mcp__notion-calendar__list "$TMP/wt")")" = none ]
  [ "$(decision "$DENY" "$(mcp_payload mcp__github__get_pr "$TMP/wt")")" = none ]
  [ "$(decision "$DENY" "$(bash_payload 'echo orca slacking' "$TMP/wt")")" = none ]
}

@test "deny: a worktree without the marker gets no decision" {
  CLAUDE_PROJECT_DIR="$TMP/wt" run bash "$DENY" < <(bash_payload 'orca slack --help' "$TMP/wt")
  [ "$status" -eq 0 ]
  [ -z "$output" ]
}

@test "deny: a session cwd in a marked worktree is enough" {
  : >"$MARKER"
  CLAUDE_PROJECT_DIR="$TMP/repo" run bash "$DENY" < <(bash_payload 'orca slack x' "$TMP/wt")
  [ "$(printf '%s' "$output" | jq -r .hookSpecificOutput.permissionDecision)" = deny ]
}

@test "deny: a marked worktree whose rules cannot be read denies" {
  local kit="$TMP/kit"
  mkdir -p "$kit/scripts/hooks"
  cp "$DENY" "$REPO_ROOT/scripts/hooks/goal-deny.jq" "$kit/scripts/hooks/"
  : >"$MARKER"
  [ "$(CLAUDE_PROJECT_DIR="$TMP/wt" decision "$kit/scripts/hooks/goal-deny.sh" "$(bash_payload 'git status' "$TMP/wt")")" = deny ]
}

@test "hooks.json runs autopilot-arm.sh on Skill and goal-deny.sh on Bash and MCP tools" {
  local hooks="$REPO_ROOT/hooks/hooks.json"
  jq -e '[.hooks.PreToolUse[] | select(.matcher == "Skill") | .hooks[].command | select(endswith("/scripts/hooks/autopilot-arm.sh\""))] | length == 1' "$hooks"
  jq -e '[.hooks.PreToolUse[] | select(.matcher == "Bash|mcp__.*") | .hooks[].command | select(endswith("/scripts/hooks/goal-deny.sh\""))] | length == 1' "$hooks"
}
