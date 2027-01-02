#!/usr/bin/env bash
# smoke.sh — Install the toolkit from Git Bash on Windows and drive the
# outbound guard the way a Claude Code session does: the SessionStart hook,
# the PreToolUse hook, the git and gh shims, the guard's git hooks and the
# repository's own hooks. CI runs it on windows-latest; it also runs on macOS
# and Linux, where the Windows-only checks are skipped.
#
#   tests/windows/smoke.sh
#   MY_TOOLKIT_NO_SYMLINKS=1 tests/windows/smoke.sh
#
# The second form installs as on a Windows machine without Developer Mode: the
# plugin becomes a junction and the rules files copies (on macOS and Linux it
# exits 0 without running, as there is no junction there).
#
# Exit status: 0 when every check passed, 1 otherwise.
# Dependencies: bash, git, jq; cygpath and cmd on Windows.
set -u

repo="$(cd "$(dirname "$0")/../.." && pwd -P)"
case "${OSTYPE:-}" in msys* | cygwin*) windows=1 ;; *) windows=0 ;; esac
no_symlinks=0
[ "${MY_TOOLKIT_NO_SYMLINKS:-}" != 1 ] || no_symlinks=1
if [ "$no_symlinks" -eq 1 ] && [ "$windows" -eq 0 ]; then
  echo "skip: MY_TOOLKIT_NO_SYMLINKS=1 needs Windows"
  exit 0
fi
failed=0

# check DESCRIPTION COMMAND... — run COMMAND and report it.
check() {
  local what="$1"
  shift
  if "$@"; then
    printf 'ok    %s\n' "$what"
  else
    printf 'FAIL  %s\n' "$what"
    failed=1
  fi
}

# denied COMMAND... — succeed when COMMAND exits 1 with the guard's reason.
denied() {
  local err rc
  err="$("$@" 2>&1 >/dev/null)"
  rc=$?
  printf '%s\n' "$err" | sed 's/^/      /'
  [ "$rc" -eq 1 ] && [[ "$err" == *"outbound-guard:"* ]]
}

# decision TOOL COMMAND SESSION — the permissionDecision the PreToolUse hook
# prints for the call, or "none".
decision() {
  local out
  out="$(jq -cn --arg t "$1" --arg c "$2" --arg s "$3" --arg d "$PWD" \
    '{tool_name: $t, tool_input: {command: $c}, session_id: $s, cwd: $d}' |
    "$hooks/outbound-guard.sh")"
  if [ -z "$out" ]; then echo none; else printf '%s' "$out" | jq -r .hookSpecificOutput.permissionDecision; fi
}

work="$(mktemp -d)"
export HOME="$work/home dir"
mkdir -p "$HOME"
unset MSYS MY_TOOLKIT_DATA
export MY_ORCA_PROFILE=work

echo "== install"
check "install.sh succeeds" "$repo/scripts/install.sh"
if [ "$no_symlinks" -eq 1 ]; then
  check "the plugin leads to the repository" test "$(cd "$HOME/.claude/skills/my" && pwd -P)" = "$repo"
  check "the plugin is a junction" \
    bash -c 'cmd //c dir /AL "$(cygpath -w "$1")" | grep -q "<JUNCTION> *my "' _ "$HOME/.claude/skills"
  check "a rules file is a copy" bash -c '[ ! -L "$1" ] && cmp -s "$1" "$2"' _ "$HOME/.claude/rules/principles.md" "$repo/rules/principles.md"
else
  check "the plugin is a symlink to the repository" test -L "$HOME/.claude/skills/my"
  check "a rules file is a symlink" test -L "$HOME/.claude/rules/principles.md"
  if [ "$windows" -eq 1 ]; then
    check "the plugin is a native Windows symlink" \
      bash -c 'cmd //c dir /AL "$(cygpath -w "$1")" | grep -q "<SYMLINKD> *my "' _ "$HOME/.claude/skills"
  fi
fi
check "install.sh --check passes" "$repo/scripts/install.sh" --check
check "a second install.sh succeeds" "$repo/scripts/install.sh"

echo "== SessionStart hook"
hooks="$HOME/.claude/skills/my/scripts/hooks"
env_file="$work/env file"
: >"$env_file"
CLAUDE_ENV_FILE="$env_file"
[ "$windows" -eq 0 ] || CLAUDE_ENV_FILE="$(cygpath -w "$env_file")"
export CLAUDE_ENV_FILE
echo '{"session_id":"smoke","hook_event_name":"SessionStart"}' | "$hooks/session-start-guard.sh"
check "the hook writes the guard's line to CLAUDE_ENV_FILE" grep -q 'guard-env.sh' "$env_file"
git_hooks="$HOME/.claude/my-toolkit/git-hooks"
check "the guard's git hooks directory holds pre-push" test -f "$git_hooks/pre-push"

echo "== PreToolUse hook"
check "a push in the recorded session is left to the shims" test "$(decision Bash 'git push origin feature/x' smoke)" = none
check "a push in a session the hook did not record is denied" test "$(decision Bash 'git push origin feature/x' other)" = deny
check "a PowerShell tool push is denied" test "$(decision PowerShell 'git push origin feature/x' smoke)" = deny
check "a git.exe push is denied" test "$(decision Bash 'git.exe push origin feature/x' smoke)" = deny
check "a command that sends nothing out passes" test "$(decision Bash 'git status' smoke)" = none

echo "== shims and git hooks"
# No check may reach GitHub: this gh stands in front of the real one.
PATH="$repo/tests/no-gh:$PATH"
# shellcheck disable=SC1090
. "$env_file"
check "git runs the guard's shim" test "$(command -v git)" = "$MY_GUARD_HOOKS/shims/git"
check "gh runs the guard's shim" test "$(command -v gh)" = "$MY_GUARD_HOOKS/shims/gh"
check "a gh call the guard allows runs the first gh after the shim, a script" \
  bash -c 'out="$(gh pr view 3 2>&1)"; [ $? -eq 97 ] && [[ "$out" == *"without a stub: gh pr view 3"* ]]'

remote="$work/remote.git"
w="$work/work tree"
git init -q --bare -b main "$remote"
git init -q -b main "$w"
cd "$w" || exit 1
git config user.name smoke
git config user.email smoke@example.com
git config core.autocrlf false
git remote add origin "$remote"
own_hooks="$(git rev-parse --git-common-dir)/hooks"
printf '#!/bin/sh\necho ran >"%s"\n' "$work/pre-commit ran" >"$own_hooks/pre-commit"
printf '#!/bin/sh\ncat >"%s"\n' "$work/pre-push stdin" >"$own_hooks/pre-push"
chmod +x "$own_hooks/pre-commit" "$own_hooks/pre-push"

echo a >a
git add a
check "a commit succeeds" git commit -q -m "first"
check "the repository's own pre-commit ran" test -f "$work/pre-commit ran"
echo b >b
git add b
check "a commit message read from standard input succeeds" bash -c 'printf "second\n" | git commit -q -F -'
echo c >c
git add c
check "a commit message with a Windows user path is denied" denied git commit -q -m 'see C:\Users\me\notes.md'
git reset -q c
check "a push to the default branch is denied" denied git push -q origin main
check "the pre-push hook denies a push to the default branch without the shim" \
  denied "$(PATH="${PATH#"$MY_GUARD_HOOKS/shims:"}" command -v git)" push -q origin main
git switch -q -c feature/x
check "a push of a work branch succeeds" git push -q origin feature/x
check "the repository's own pre-push got the ref lines" grep -q 'refs/heads/feature/x' "$work/pre-push stdin"
check "a force push is denied" denied git push -q --force origin feature/x
check "a --no-verify push is denied" denied git push -q --no-verify origin feature/x
check "gh pr create without --draft is denied" denied gh pr create --title t --body b
check "standard input passes through the git shim" bash -c 'printf "x\n" | git hash-object --stdin >/dev/null'

echo "== git hooks directory rebuilt for a moved binary"
bin="$(sed -n "s/^exec '\(.*\)' git-hook pre-push .*/\1/p" "$git_hooks/pre-push")"
moved="$work/moved bin"
mkdir -p "$moved"
cp "$bin" "$moved/"
check "the moved binary rebuilds the hooks directory" "$moved/${bin##*[/\\]}" git-hooks "$repo/scripts/lib"
check "pre-push now names the moved binary" grep -qF 'moved bin' "$git_hooks/pre-push"
check "a push to the default branch is still denied" denied git push -q origin main
check "the original binary rebuilds it back" "$bin" git-hooks "$repo/scripts/lib"
if [ "$windows" -eq 1 ]; then
  check "no old hooks directory is left behind" \
    test -z "$(find "$HOME/.claude/my-toolkit" -maxdepth 1 -name '.git-hooks-*' -print -quit)"
fi

cd "$repo" || exit 1
echo "== uninstall"
check "install.sh --uninstall succeeds" "$repo/scripts/install.sh" --uninstall
check "the plugin link is gone" test ! -e "$HOME/.claude/skills/my"
check "the rules file is gone" test ! -e "$HOME/.claude/rules/principles.md"
check "the repository is still there" test -f "$repo/scripts/install.sh"

exit "$failed"
