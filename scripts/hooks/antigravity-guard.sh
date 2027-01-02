#!/usr/bin/env bash
# antigravity-guard.sh — Antigravity PreToolUse hook: apply outbound-guard.sh
# to run_command calls and to the input manage_task sends to a background
# command (Action send_input), which a shell running there would execute.
#
# Antigravity sends {toolCall:{name, args}, cwd, workspacePaths}, where args is
# {CommandLine, Cwd} for run_command and {Action, Input, TaskId} for
# manage_task, and requires a {decision, reason} object on stdout with exit 0.
# This script converts the payload to the Claude Code shape outbound-guard.sh
# reads and converts its permissionDecision back. When the guard has no
# objection, or the payload cannot be read, it answers "allow", which hands the
# call to Antigravity's own permission policy. Without jq it cannot read the
# payload at all: it then denies a call that looks outbound (see
# scripts/lib/guard-deps.sh). The guard's "ask" becomes
# "force_ask": Antigravity's "ask" is skipped when the user has set "Always Allow".
# The guard's rules run in the gh and git shims, which install.sh links into
# $HOME/.gemini/antigravity-cli/bin, the first directory on the PATH of
# Antigravity's commands. The payload says the shims are on (guard_active)
# only when both links point at this toolkit's shims and the settings let
# sandboxed commands read this toolkit and its data directory (a shell skips a
# shim it cannot read); otherwise the guard denies a command that looks
# outbound.
# Dependencies: bash, jq, and those of outbound-guard.sh.
set -u
# jq.exe ends its lines with CRLF; -b makes it write LF.
if [[ "${OSTYPE:-}" =~ ^(msys|cygwin) ]] && command -v jq >/dev/null; then jq() { command jq -b "$@"; }; fi

allow() {
  printf '{"decision":"allow"}\n'
  exit 0
}

# shellcheck source=../lib/guard-deps.sh
. "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/../lib/guard-deps.sh"

payload="$(cat)" || allow
if [ -n "$(missing_dep jq)" ]; then
  looks_outbound "$payload" || allow
  printf '{"decision":"deny","reason":"%s"}\n' "$(missing_dep_reason jq)"
  exit 0
fi
hooks_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(cd "$hooks_dir/../.." && pwd)"
active=false
if [ "$(readlink "$HOME/.gemini/antigravity-cli/bin/git")" = "$hooks_dir/shims/git" ] \
  && [ "$(readlink "$HOME/.gemini/antigravity-cli/bin/gh")" = "$hooks_dir/shims/gh" ] \
  && jq -e --arg a "read_file($root)" --arg b "read_file(${MY_TOOLKIT_DATA:-$HOME/.claude/my-toolkit})" \
    '.permissions.allow as $r | ($r | index($a)) and ($r | index($b))' \
    "$HOME/.gemini/antigravity-cli/settings.json" >/dev/null 2>&1; then
  active=true
fi
claude_payload="$(printf '%s' "$payload" | jq -c --argjson active "$active" '
  .toolCall as $t
  | (if $t.name == "run_command" then $t.args.CommandLine
     elif $t.name == "manage_task" and $t.args.Action == "send_input" then $t.args.Input
     else null end) as $command
  | select(($command | type) == "string")
  | {tool_name: "Bash",
     cwd: ($t.args.Cwd // .cwd // .workspacePaths[0] // ""),
     guard_active: $active,
     tool_input: {command: $command}}' 2>/dev/null)"
[ -n "$claude_payload" ] || allow

guard="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/outbound-guard.sh"
verdict="$(printf '%s' "$claude_payload" | "$guard" 2>/dev/null | jq -c '
  .hookSpecificOutput
  | select(.permissionDecision == "deny" or .permissionDecision == "ask")
  | {decision: (if .permissionDecision == "ask" then "force_ask" else .permissionDecision end),
     reason: .permissionDecisionReason}' 2>/dev/null)"
[ -n "$verdict" ] || allow
printf '%s\n' "$verdict"
exit 0
