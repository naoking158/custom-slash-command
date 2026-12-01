#!/usr/bin/env bash
# autopilot-arm.sh — Claude Code PreToolUse hook for the Skill tool: when an
# agent Orca launched starts my:autopilot in a linked worktree, mark that
# worktree for autopilot as orca/bin/start-goal does, before the skill runs.
#
# The marker is my-autopilot-worktree in the worktree's Git dir, holding the
# skill's arguments (the goal). It makes autopilot work in that worktree
# instead of adding its own (§0 step 3), and goal-deny.sh then applies the
# goal deny rules to the session. Nothing is written unless all hold:
#   - the skill is my:autopilot;
#   - ORCA_TERMINAL_HANDLE is set (the session runs in Orca: a worker, or an
#     agent Orca launched in a terminal);
#   - the session's project directory ($CLAUDE_PROJECT_DIR, else the call's
#     cwd) is a linked worktree, so a main checkout is never marked;
#   - the worktree has no marker yet (start-goal's is kept).
# When the marker cannot be written the Skill call is denied: autopilot would
# otherwise run without the goal deny rules. Never exits non-zero.
# Dependencies: bash, jq, git.
set -u

payload="$(cat)"
[ "$(jq -r '.tool_input.skill // empty' <<<"$payload" 2>/dev/null)" = my:autopilot ] || exit 0
[ -n "${ORCA_TERMINAL_HANDLE:-}" ] || exit 0
dir="${CLAUDE_PROJECT_DIR:-$(jq -r '.cwd // empty' <<<"$payload")}"
[ -n "$dir" ] || exit 0
git_dir="$(git -C "$dir" rev-parse --absolute-git-dir 2>/dev/null)" || exit 0
common="$(git -C "$dir" rev-parse --path-format=absolute --git-common-dir 2>/dev/null)" || exit 0
[ "$git_dir" != "$common" ] || exit 0
marker="$git_dir/my-autopilot-worktree"
[ -e "$marker" ] && exit 0
{ jq -r '.tool_input.args // ""' <<<"$payload" >"$marker"; } 2>/dev/null && exit 0
jq -cn --arg r "autopilot-arm: cannot write $marker, so the goal deny rules would not apply" \
  '{hookSpecificOutput: {hookEventName: "PreToolUse", permissionDecision: "deny", permissionDecisionReason: $r}}'
exit 0
