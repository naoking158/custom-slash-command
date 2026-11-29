# test_env.bash — `load ../test_env` at the top of every bats file.
#
# Clears what a test would otherwise inherit from the shell that started it,
# so that a test gives the same result under bats, tests/parallel.sh, mise,
# CI, a Claude Code session and Antigravity:
#   - the variables the code under test reads (GIT_*, GH_*, MY_*, CLAUDE_*,
#     ORCA_*, AGY_*); a Claude Code session sets core.hooksPath through
#     GIT_CONFIG_COUNT, which would run the session's guard in a fixture.
#   - every PATH entry holding the outbound guard's git or gh shim, which
#     would judge a fixture's push to its default branch.
# A test of the guard names the shims and hooks it runs itself.
# Clears once per file run: bats sources the file again for each test, and
# what setup_file exports stays.

# test_env_clear — remove those variables and PATH entries.
test_env_clear() {
  [ -z "${BATS_FILE_TMPDIR:-}" ] || [ "${TEST_ENV_CLEARED:-}" != "$BATS_FILE_TMPDIR" ] || return 0
  local name dir kept="" cmd
  for name in $(compgen -e); do
    case "$name" in
      GIT_* | GH_* | MY_* | CLAUDE_* | ORCA_* | AGY_*) unset "$name" ;;
    esac
  done
  local IFS=:
  for dir in $PATH; do
    for cmd in git gh; do
      [ -f "$dir/$cmd" ] && [ "$(head -c 2 "$dir/$cmd" 2>/dev/null)" = '#!' ] &&
        head -c 4096 "$dir/$cmd" | grep -qF "$cmd-shim \"\$0\"" && continue 2
    done
    kept="${kept:+$kept:}$dir"
  done
  PATH="$kept"
  export PATH
  [ -z "${BATS_FILE_TMPDIR:-}" ] || export TEST_ENV_CLEARED="$BATS_FILE_TMPDIR"
}

test_env_clear
