#!/usr/bin/env bash
# goal-deny.sh — Claude Code PreToolUse hook that applies the deny rules of a
# goal session (orca/settings/goal.deny.json) in a worktree marked for
# autopilot: one whose Git dir holds my-autopilot-worktree, the marker that
# orca/bin/start-goal and autopilot-arm.sh write.
#
# start-goal also writes the rules to the worktree's settings.local.json, but
# a worktree marked by autopilot-arm.sh has no such file, and one written
# while a session runs is not read in time for its next calls. This hook
# holds them from the first call after the marker appears. It applies them
# as Claude Code does:
#   - `mcp__<server>` denies every tool of that server (mcp__<server>__*), and
#     a rule naming one tool denies that tool.
#   - `Bash(<prefix>:*)` denies a Bash or PowerShell command that runs
#     <prefix> as a command anywhere in the line (goal_deny_runs in goal-deny.jq, which
#     antigravity-goal-deny.sh shares, says where). This is stricter than
#     Claude Code's own prefix rule, so it holds in start-goal sessions too.
# The worktree is the session's project directory ($CLAUDE_PROJECT_DIR) or
# the call's cwd; either one marked is enough. Outside a marked worktree it
# prints nothing. In one, input or rules it cannot read are denied. Never
# exits non-zero.
# Dependencies: bash, jq, git.
set -u
# jq.exe ends its lines with CRLF; -b makes it write LF.
if [[ "${OSTYPE:-}" =~ ^(msys|cygwin) ]] && command -v jq >/dev/null; then jq() { command jq -b "$@"; }; fi

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)"
rules="$here/../../orca/settings/goal.deny.json"

deny() {
  jq -cn --arg r "goal-deny: $1" \
    '{hookSpecificOutput: {hookEventName: "PreToolUse", permissionDecision: "deny", permissionDecisionReason: $r}}'
  exit 0
}

payload="$(cat)"
cwd="$(jq -r '.cwd // empty' <<<"$payload" 2>/dev/null)"
marked=""
for dir in "${CLAUDE_PROJECT_DIR:-}" "$cwd"; do
  [ -n "$dir" ] || continue
  git_dir="$(git -C "$dir" rev-parse --absolute-git-dir 2>/dev/null)" || continue
  if [ -e "$git_dir/my-autopilot-worktree" ]; then marked=1; break; fi
done
[ -n "$marked" ] || exit 0

command -v jq >/dev/null 2>&1 || {
  printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"goal-deny: jq is required"}}\n'
  exit 0
}
verdict="$(jq -c -L "$here" --slurpfile f "$rules" '
  include "goal-deny";
  . as $p
  | ($f[0].permissions.deny) as $deny
  | ($deny | goal_deny_prefixes) as $prefixes
  | ($p.tool_name // "") as $name
  | if any($deny[] | select(startswith("mcp__")); . as $r | $name == $r or ($name | startswith($r + "__"))) then
      "the goal session may not use " + $name
    elif ($name == "Bash" or $name == "PowerShell") and goal_deny_runs($p.tool_input.command; $prefixes) then
      "the goal session may not run " + ($prefixes | join(", "))
    else "" end' <<<"$payload" 2>/dev/null)" || deny "cannot read the hook input or $rules"
verdict="$(printf '%s' "$verdict" | jq -r .)"
[ -z "$verdict" ] || deny "$verdict"
exit 0
