#!/usr/bin/env bash
# autopilot-arm.sh — Claude Code PreToolUse hook for the Skill tool: when
# my:autopilot starts in a worktree Orca made for a worker, mark that worktree
# for autopilot as orca/bin/start-goal does, before the skill runs.
#
# The marker is my-autopilot-worktree in the worktree's Git dir, holding the
# skill's arguments (the goal). It makes autopilot work in that worktree
# instead of adding its own (§0 step 3), and goal-deny.sh then applies the
# goal deny rules to the session. Nothing is written unless all hold:
#   - the skill is my:autopilot;
#   - the session's project directory ($CLAUDE_PROJECT_DIR, else the call's
#     cwd) is a linked worktree with no marker yet (start-goal's is kept);
#   - `orca worktree show` says orchestration made it (workspaceLineage.origin
#     is "orchestration", as for `worker-start --worktree new-child`). Any
#     other worktree, such as the one a person works in, is left alone, and
#     autopilot adds its own worktree there as before.
# When the marker cannot be written, or jq is missing, the Skill call is
# denied: autopilot would otherwise run without the goal deny rules. Never
# exits non-zero.
# Dependencies: bash, jq, git, orca.
set -u
# jq.exe ends its lines with CRLF; -b makes it write LF.
if [[ "${OSTYPE:-}" =~ ^(msys|cygwin) ]] && command -v jq >/dev/null; then jq() { command jq -b "$@"; }; fi

deny() {
  printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"autopilot-arm: %s"}}\n' "$1"
  exit 0
}

payload="$(cat)"
if ! command -v jq >/dev/null 2>&1; then
  case "$payload" in *'my:autopilot"'*) deny "jq is required to mark the worktree" ;; esac
  exit 0
fi
[ "$(jq -r '.tool_input.skill // "" | ltrimstr("/")' <<<"$payload" 2>/dev/null)" = my:autopilot ] || exit 0
dir="${CLAUDE_PROJECT_DIR:-$(jq -r '.cwd // empty' <<<"$payload")}"
[ -n "$dir" ] || exit 0
top="$(git -C "$dir" rev-parse --show-toplevel 2>/dev/null)" || exit 0
git_dir="$(git -C "$top" rev-parse --absolute-git-dir 2>/dev/null)" || exit 0
common="$(git -C "$top" rev-parse --path-format=absolute --git-common-dir 2>/dev/null)" || exit 0
[ "$git_dir" != "$common" ] || exit 0
marker="$git_dir/my-autopilot-worktree"
[ -e "$marker" ] && exit 0
command -v orca >/dev/null 2>&1 || exit 0
[ "$(orca worktree show --worktree "path:$top" --json 2>/dev/null \
  | jq -r '.result.worktree.workspaceLineage.origin // empty' 2>/dev/null)" = orchestration ] || exit 0
{ jq -r '.tool_input.args // ""' <<<"$payload" >"$marker"; } 2>/dev/null \
  || deny "cannot write the marker, so the goal deny rules would not apply"
exit 0
