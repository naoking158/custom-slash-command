#!/usr/bin/env bats
# Tests for the Claude Code hooks that give a goal session its deny rules when
# autopilot starts in an Orca worktree: scripts/hooks/autopilot-arm.sh (Skill)
# and scripts/hooks/goal-deny.sh (Bash and MCP tools).
#
# Contract under test:
#   - autopilot-arm.sh writes my-autopilot-worktree, holding the goal, into the
#     Git dir of a linked worktree that Orca made for a worker when
#     my:autopilot starts there; it never marks a main checkout, a worktree
#     Orca did not make for a worker, another skill's call, or a worktree
#     already marked. When it cannot write the marker, the Skill call is
#     denied.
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
  mkdir -p "$TMP/bin"
  cat >"$TMP/bin/orca" <<'SH'
#!/usr/bin/env bash
printf '%s\n' "$*" >>"$FAKE_ORCA_LOG"
printf '{"ok":true,"result":{"worktree":{"workspaceLineage":%s}}}\n' "${FAKE_LINEAGE:-null}"
SH
  chmod +x "$TMP/bin/orca"
  export PATH="$TMP/bin:$PATH" FAKE_ORCA_LOG="$TMP/orca.log"
  export FAKE_LINEAGE='{"origin":"orchestration","taskId":"task_1"}'
}

skill_payload() { jq -cn --arg s "$1" --arg cwd "$2" '{tool_name: "Skill", tool_input: {skill: $s, args: "ship the thing"}, cwd: $cwd}'; }
# The command goes through stdin: Git Bash rewrites an argument like /opt/x.
bash_payload() { printf '%s' "$1" | jq -Rsc --arg cwd "$2" '{tool_name: "Bash", tool_input: {command: .}, cwd: $cwd}'; }
mcp_payload() { jq -cn --arg n "$1" --arg cwd "$2" '{tool_name: $n, tool_input: {}, cwd: $cwd}'; }

# decision HOOK PAYLOAD — the permissionDecision the hook prints, or "none".
decision() {
  run bash "$1" < <(printf '%s' "$2")
  [ "$status" -eq 0 ] || return 1
  if [ -z "$output" ]; then echo none; else printf '%s' "$output" | jq -r .hookSpecificOutput.permissionDecision; fi
}

@test "arm: my:autopilot in a worktree Orca made for a worker marks it with the goal" {
  CLAUDE_PROJECT_DIR="$TMP/wt" run bash "$ARM" < <(skill_payload my:autopilot "$TMP/wt")
  [ "$status" -eq 0 ]
  [ -z "$output" ]
  [ "$(cat "$MARKER")" = "ship the thing" ]
  grep -q "worktree show --worktree path:.*/wt --json" "$FAKE_ORCA_LOG"
}

@test "arm: the call's cwd stands in for the project directory, and a leading slash is ignored" {
  run bash "$ARM" < <(skill_payload /my:autopilot "$TMP/wt")
  [ -f "$MARKER" ]
}

@test "arm: a worktree Orca did not make for a worker is not marked" {
  FAKE_LINEAGE=null CLAUDE_PROJECT_DIR="$TMP/wt" run bash "$ARM" < <(skill_payload my:autopilot "$TMP/wt")
  [ ! -e "$MARKER" ]
  PATH="${PATH#"$TMP/bin:"}" CLAUDE_PROJECT_DIR="$TMP/wt" run bash "$ARM" < <(skill_payload my:autopilot "$TMP/wt")
  [ ! -e "$MARKER" ]
}

@test "arm: a main checkout and another skill are not marked" {
  CLAUDE_PROJECT_DIR="$TMP/repo" run bash "$ARM" < <(skill_payload my:autopilot "$TMP/repo")
  [ ! -e "$TMP/repo/.git/my-autopilot-worktree" ]
  CLAUDE_PROJECT_DIR="$TMP/wt" run bash "$ARM" < <(skill_payload my:review "$TMP/wt")
  [ ! -e "$MARKER" ]
}

@test "arm: a marker start-goal wrote is kept" {
  printf 'the start-goal goal\n' >"$MARKER"
  CLAUDE_PROJECT_DIR="$TMP/wt" run bash "$ARM" < <(skill_payload my:autopilot "$TMP/wt")
  [ "$(cat "$MARKER")" = "the start-goal goal" ]
}

@test "arm: a marker it cannot write denies the Skill call" {
  # A link into no directory: nothing can be written there, whoever runs this.
  ln -s "$TMP/no-such-dir/marker" "$MARKER"
  CLAUDE_PROJECT_DIR="$TMP/wt" run bash "$ARM" < <(skill_payload my:autopilot "$TMP/wt")
  [ "$status" -eq 0 ]
  [ "$(printf '%s' "$output" | jq -r .hookSpecificOutput.permissionDecision)" = deny ]
}

@test "deny: a marked worktree denies the goal rules' MCP servers and orca slack, and nothing else" {
  : >"$MARKER"
  export CLAUDE_PROJECT_DIR="$TMP/wt"
  [ "$(decision "$DENY" "$(bash_payload 'orca slack --help' "$TMP/wt")")" = deny ]
  local c
  for c in 'git status && orca  slack x' '{ orca slack; }' 'FOO=1 orca slack' 'env orca slack' '/opt/orca/bin/orca slack' 'orca --json slack'; do
    [ "$(decision "$DENY" "$(bash_payload "$c" "$TMP/wt")")" = deny ] || { echo "allowed: $c"; return 1; }
  done
  [ "$(decision "$DENY" "$(mcp_payload mcp__claude_ai_Slack__slack_send_message "$TMP/wt")")" = deny ]
  [ "$(decision "$DENY" "$(mcp_payload mcp__notion__notion-search "$TMP/wt")")" = deny ]
  [ "$(decision "$DENY" "$(mcp_payload mcp__notion-calendar__list "$TMP/wt")")" = none ]
  [ "$(decision "$DENY" "$(mcp_payload mcp__github__get_pr "$TMP/wt")")" = none ]
  [ "$(decision "$DENY" "$(bash_payload 'echo orca slacking' "$TMP/wt")")" = none ]
  [ "$(decision "$DENY" "$(bash_payload "grep -rn 'orca slack' docs" "$TMP/wt")")" = deny ]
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

@test "hooks.json runs autopilot-arm.sh on Skill, and goal-deny.sh and outbound-guard.sh on Bash, PowerShell and MCP tools" {
  local hooks="$REPO_ROOT/hooks/hooks.json"
  jq -e '[.hooks.PreToolUse[] | select(.matcher == "Skill") | .hooks[].command | select(endswith("/scripts/hooks/autopilot-arm.sh\""))] | length == 1' "$hooks"
  local script tool
  for script in goal-deny.sh outbound-guard.sh; do
    for tool in Bash PowerShell mcp__notion__notion-update-page; do
      jq -e --arg s "scripts/hooks/$script\"" --arg t "$tool" \
        '[.hooks.PreToolUse[] | select(.matcher as $m | $t | test("^(" + $m + ")$")) | .hooks[].command | select(endswith("/" + $s))] | length == 1' \
        "$hooks" >/dev/null || { echo "$script does not run on $tool"; return 1; }
    done
  done
}

@test "deny: a PowerShell command in a marked worktree is judged like a Bash one" {
  : >"$MARKER"
  export CLAUDE_PROJECT_DIR="$TMP/wt"
  local p
  p="$(jq -cn --arg cwd "$TMP/wt" '{tool_name: "PowerShell", tool_input: {command: "orca slack x"}, cwd: $cwd}')"
  [ "$(decision "$DENY" "$p")" = deny ]
  p="$(jq -cn --arg cwd "$TMP/wt" '{tool_name: "PowerShell", tool_input: {command: "Get-ChildItem"}, cwd: $cwd}')"
  [ "$(decision "$DENY" "$p")" = none ]
}
