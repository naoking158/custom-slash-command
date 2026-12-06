#!/usr/bin/env bash
# session-start-guard.sh — Claude Code SessionStart hook: turn on the git and
# gh checks for the session's Bash commands. The binary makes the guard's git
# hooks directory and records the session id with its CLAUDE_ENV_FILE, which
# the PreToolUse hook reads: a Bash call that looks outbound is denied in a
# session without the record. This script appends to CLAUDE_ENV_FILE a line
# that sources guard-env.sh before every command (shims first on PATH,
# core.hooksPath for git). Without CLAUDE_ENV_FILE or a binary for this
# machine nothing is recorded. Never exits non-zero.
set -u
src="$(readlink -f "${BASH_SOURCE[0]}" 2>/dev/null)" || src="${BASH_SOURCE[0]}"
here="$(cd "${src%/*}" && pwd)"
case "${OSTYPE:-}" in darwin*) os=darwin ;; linux*) os=linux ;; msys* | cygwin*) os=windows ;; *) os=unknown ;; esac
exe=""; [ "$os" = windows ] && exe=.exe
case "${HOSTTYPE:-}" in arm64 | aarch64) arch=arm64 ;; x86_64 | amd64) arch=amd64 ;; *) arch=unknown ;; esac
bin="$here/../../bin/my-toolkit-$os-$arch$exe"

payload="$(cat)"
[ -n "${CLAUDE_ENV_FILE:-}" ] && [ -x "$bin" ] || exit 0
hooks="$("$bin" session-start "$here/../lib" <<<"$payload")" || exit 0
quote() { printf "'%s'" "${1//\'/\'\\\'\'}"; }
printf 'MY_GUARD_HOOKS=%s MY_GUARD_GIT_HOOKS=%s; . "$MY_GUARD_HOOKS/guard-env.sh"\n' \
  "$(quote "$here")" "$(quote "$hooks")" >>"$CLAUDE_ENV_FILE"
exit 0
