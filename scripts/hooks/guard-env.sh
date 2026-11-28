# shellcheck shell=sh
# guard-env.sh — sourced before every Bash command of a Claude Code session
# (session-start-guard.sh names it in CLAUDE_ENV_FILE, with MY_GUARD_HOOKS
# set to this directory and MY_GUARD_GIT_HOOKS to the guard's git hooks
# directory). It puts the gh and git shims first on PATH and, for a git that
# does not go through the shim, adds core.hooksPath to the GIT_CONFIG_COUNT
# settings, which win over the repository's own config.
# Runs in the user's shell (bash or zsh); POSIX only.
case ":$PATH:" in
  ":$MY_GUARD_HOOKS/shims:"*) ;;
  *) PATH="$MY_GUARD_HOOKS/shims:$PATH" ;;
esac
export PATH
_my_guard_n="${GIT_CONFIG_COUNT:-0}"
_my_guard_i=0
_my_guard_set=""
_my_guard_k=""
_my_guard_v=""
while [ "$_my_guard_i" -lt "$_my_guard_n" ]; do
  eval "_my_guard_k=\${GIT_CONFIG_KEY_$_my_guard_i-} _my_guard_v=\${GIT_CONFIG_VALUE_$_my_guard_i-}"
  [ "$_my_guard_k" = core.hooksPath ] && [ "$_my_guard_v" = "$MY_GUARD_GIT_HOOKS" ] && _my_guard_set=1
  _my_guard_i=$((_my_guard_i + 1))
done
if [ -z "$_my_guard_set" ]; then
  export "GIT_CONFIG_KEY_$_my_guard_n=core.hooksPath" "GIT_CONFIG_VALUE_$_my_guard_n=$MY_GUARD_GIT_HOOKS"
  export GIT_CONFIG_COUNT=$((_my_guard_n + 1))
fi
unset _my_guard_n _my_guard_i _my_guard_set _my_guard_k _my_guard_v
