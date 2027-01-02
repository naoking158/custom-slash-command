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
# Then puts tests/no-gh first on PATH: a test that did not put its own gh in
# front of it fails there instead of calling the real gh with the user's login.
# On Windows it also makes `ln -s` create links: Git Bash copies by default,
# and needs Developer Mode (or an administrator) for links.
# A test of the guard names the shims and hooks it runs itself.
# Clears once per file run: bats sources the file again for each test, and
# what setup_file exports stays.

# jq.exe ends its lines with CRLF; -b makes it write LF.
if [[ "${OSTYPE:-}" =~ ^(msys|cygwin) ]] && command -v jq >/dev/null; then jq() { command jq -b "$@"; }; fi

# native PATH — print PATH as git and other Windows programs write it
# (C:/x/y); PATH itself on other systems.
native() {
  case "${OSTYPE:-}" in msys* | cygwin*) cygpath -lm "$1" ;; *) printf '%s\n' "$1" ;; esac
}

# no_gh_path — print the PATH entries that stand in front of the real gh. On
# Windows a second one holds a gh.exe that only fails, for a program that
# looks for gh.exe and passes over the script.
no_gh_path() {
  local here exe_dir tmp
  here="$(cd "${BASH_SOURCE[0]%/*}" && pwd)"
  printf '%s' "$here/no-gh"
  case "${OSTYPE:-}" in msys* | cygwin*) ;; *) return 0 ;; esac
  exe_dir="${TMPDIR:-/tmp}"
  exe_dir="${exe_dir%/}/my-toolkit-test-no-gh.${UID:-0}"
  if [ ! -s "$exe_dir/gh.exe" ]; then
    mkdir -p "$exe_dir"
    tmp="$(mktemp -d "$exe_dir/tmp.XXXXXX")"
    cp "$(type -P false)" "$tmp/gh.exe"
    mv -f "$tmp/gh.exe" "$exe_dir/gh.exe" 2>/dev/null
    rm -rf "$tmp"
  fi
  [ -s "$exe_dir/gh.exe" ] || { echo "test_env: cannot make $exe_dir/gh.exe" >&2; return 1; }
  printf ':%s' "$exe_dir"
}

# test_env_clear — remove those variables and PATH entries, and put
# tests/no-gh first.
test_env_clear() {
  [ -z "${BATS_FILE_TMPDIR:-}" ] || [ "${TEST_ENV_CLEARED:-}" != "$BATS_FILE_TMPDIR" ] || return 0
  local name dir no_gh kept="" cmd
  for name in $(compgen -e); do
    case "$name" in
      GIT_* | GH_* | MY_* | CLAUDE_* | ORCA_* | AGY_*) unset "$name" ;;
    esac
  done
  no_gh="$(no_gh_path)" || exit 1
  case "${OSTYPE:-}" in msys* | cygwin*) export MSYS="${MSYS:+$MSYS }winsymlinks:nativestrict" ;; esac
  local IFS=:
  for dir in $PATH; do
    case ":$no_gh:" in *":$dir:"*) continue ;; esac
    for cmd in git gh; do
      [ -f "$dir/$cmd" ] && [ "$(head -c 2 "$dir/$cmd" 2>/dev/null)" = '#!' ] &&
        head -c 4096 "$dir/$cmd" | grep -qF "$cmd-shim \"\$0\"" && continue 2
    done
    kept="${kept:+$kept:}$dir"
  done
  PATH="$no_gh${kept:+:$kept}"
  export PATH
  [ -z "${BATS_FILE_TMPDIR:-}" ] || export TEST_ENV_CLEARED="$BATS_FILE_TMPDIR"
}

test_env_clear
