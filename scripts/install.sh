#!/usr/bin/env bash
# install.sh — Install this toolkit as a Claude Code skills-directory plugin
# and as an Antigravity plugin.
#
#   $HOME/.claude/skills/my -> <repo>   (single symlink; plugin is discovered
#                                        in place, so repo edits apply live)
#   $HOME/.gemini/config/plugins/my -> <repo>
#                                       (the same repo as an Antigravity plugin)
#   $HOME/.gemini/config/plugins/my-agents -> <repo>/antigravity-agents
#                                       (the agents as Antigravity subagents;
#                                        agents/ keeps Claude Code tool names)
#   $HOME/.claude/rules/<f>.md -> <repo>/rules/<f>.md
#                                       (plugins cannot ship rules, so each
#                                        file except the Antigravity-only
#                                        AGENTS.md and antigravity.md is
#                                        linked on its own)
#
# When an `orca` command is on PATH, install and --check also confirm that
# orca/bin/doctor is executable and point at it without running it, and that
# an Orca profile is selected ($MY_ORCA_PROFILE or `profile <name>` in
# ~/.claude/my-toolkit/orca.conf) and exists. Without `orca`, nothing about
# the Orca layer is done or printed.
#
# When Antigravity is present (`agy` on PATH or $HOME/.gemini/antigravity-cli),
# install also adds the allow rules of orca/settings/agy.permissions.json to
# permissions.allow in $HOME/.gemini/antigravity-cli/settings.json, keeping the
# rules already there, so ordinary commands (git status, tests, gh pr view) run
# without an approval prompt. Some rules depend on the machine and are added
# with them: write access to autopilot's state directory and to agy's own
# conversation folders (brain/, where it keeps scratch files such as a PR
# body), and on a nix machine read access to the nix store, where the shell
# the terminal sandbox starts lives. Without that grant every command fails in
# the sandbox and asks to run outside it. Read access to this repository and to
# the toolkit's data directory lets the outbound guard's shims run in the
# sandbox; without it the shell skips a shim it cannot read and runs the real
# git or gh. --check reports missing rules and
# --uninstall removes these rules, also when the user had added one of them by
# hand. Commands the rules do not cover still go to Antigravity's own check,
# and the outbound guard hook still denies what it denies.
#
# When Antigravity is present, install also links the outbound guard's shims
# where Antigravity puts them first on the PATH of its commands, and makes
# the guard's git hooks directory (Claude Code gets both from the SessionStart
# hook instead):
#   $HOME/.gemini/antigravity-cli/bin/git -> <repo>/scripts/hooks/shims/git
#   $HOME/.gemini/antigravity-cli/bin/gh  -> <repo>/scripts/hooks/shims/gh
# Without them the guard's Antigravity hook denies every command that looks
# outbound; --check reports them missing.
#
# Also cleans up symlinks from the pre-plugin layout when they point into
# this repo:
#   $HOME/.prompts, $HOME/.claude/commands, $HOME/.claude/agents
#
# Usage:
#   ./scripts/install.sh             # create the link, clean legacy links
#   ./scripts/install.sh --check     # report current state, no changes
#   ./scripts/install.sh --uninstall # remove only what we manage
#   ./scripts/install.sh --force     # replace a symlink that points elsewhere
#   ./scripts/install.sh --help
#
# The script never overwrites a real file/directory at a target path and never
# touches a symlink that points somewhere else (unless --force is given).
#
# On Windows, run it from Git Bash (scripts/install.ps1 finds Git Bash and runs
# this script from PowerShell). Git Bash's `ln -s` copies instead of linking by
# default, so the script asks it for native Windows symlinks
# (winsymlinks:nativestrict), which need Developer Mode or an administrator
# shell. Without them a directory gets an NTFS junction instead, which needs
# neither and follows the repository like a symlink, and a rules file gets a
# copy: install refreshes a copy whose content it wrote (recorded in
# $MY_TOOLKIT_DATA/install-copies) when the repository's file changes, --check
# reports a stale one, and an edited copy is left alone. The Antigravity shims
# have no fallback: they find the binary through their own link.
# MY_TOOLKIT_NO_SYMLINKS=1 skips the symlink and goes straight to these
# fallbacks (for tests; on macOS and Linux only the rules copy exists).

set -euo pipefail
# jq.exe ends its lines with CRLF; -b makes it write LF.
if [[ "${OSTYPE:-}" =~ ^(msys|cygwin) ]] && command -v jq >/dev/null; then jq() { command jq -b "$@"; }; fi

case "${BASH_SOURCE[0]}" in */*) self_dir="${BASH_SOURCE[0]%/*}" ;; *) self_dir=. ;; esac
SCRIPT_DIR="$(cd "$self_dir" && pwd -P)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd -P)"

CLAUDE_DIR="$HOME/.claude"
PLUGIN_LINK="$CLAUDE_DIR/skills/my"
ANTIGRAVITY_PLUGIN_LINK="$HOME/.gemini/config/plugins/my"
ANTIGRAVITY_AGENTS_LINK="$HOME/.gemini/config/plugins/my-agents"
RULES_DIR="$CLAUDE_DIR/rules"
AGY_SETTINGS="$HOME/.gemini/antigravity-cli/settings.json"
AGY_PERMISSIONS="$REPO_ROOT/orca/settings/agy.permissions.json"
AGY_BIN="$HOME/.gemini/antigravity-cli/bin"
COPIES="${MY_TOOLKIT_DATA:-$CLAUDE_DIR/my-toolkit}/install-copies"
ORCA_DOCTOR="$REPO_ROOT/orca/bin/doctor"
ORCA_PROFILE_LIB="$REPO_ROOT/orca/lib/profile.sh"

# Symlinks from the pre-plugin layout. Removed when they point into this repo
# (including dangling links left behind after the repo restructure).
LEGACY_LINKS=(
  "$HOME/.prompts"
  "$CLAUDE_DIR/commands"
  "$CLAUDE_DIR/agents"
)

MODE="install"
FORCE=0

ON_WINDOWS=0
case "$(uname -s)" in
  MINGW* | MSYS*)
    ON_WINDOWS=1
    export MSYS="${MSYS:+$MSYS }winsymlinks:nativestrict"
    ;;
esac

usage() {
  cat <<'EOF'
Usage: scripts/install.sh [--check | --uninstall] [--force] [-h|--help]

Creates these symlinks (idempotent):
  $HOME/.claude/skills/my -> <repo>
  $HOME/.gemini/config/plugins/my -> <repo>   (Antigravity plugin)
  $HOME/.gemini/config/plugins/my-agents -> <repo>/antigravity-agents
                                              (Antigravity subagents)
  $HOME/.claude/rules/<f>.md -> <repo>/rules/<f>.md   (one per rules file, except
                                                        AGENTS.md and antigravity.md)

and removes legacy symlinks ($HOME/.prompts, $HOME/.claude/commands,
$HOME/.claude/agents) when they point into this repo.

When Antigravity is present, install adds the allow rules of
orca/settings/agy.permissions.json (and, per machine, autopilot's state
directory and the nix store) to $HOME/.gemini/antigravity-cli/settings.json;
--check reports missing ones and --uninstall removes them (also a rule of the
same text the user added by hand).

When an `orca` command is on PATH, install and --check also confirm that
orca/bin/doctor is executable (run it from an Orca terminal yourself) and that
an Orca profile is selected: MY_ORCA_PROFILE, or a `profile <name>` line in
$HOME/.claude/my-toolkit/orca.conf (work on the work machine, private on the
private one).

Modes:
  (default)     Install the links if missing. Clean legacy links.
  --check       Report state and exit non-zero if anything is missing/wrong.
  --uninstall   Remove only the symlinks we manage. Never touch real files
                or symlinks pointing elsewhere.
  --force       When installing, replace a symlink that points to another
                location. Does NOT override the real-file safeguard.
EOF
}

# --- arg parsing -------------------------------------------------------------

while [ $# -gt 0 ]; do
  case "$1" in
    --check)     MODE=check ;;
    --uninstall) MODE=uninstall ;;
    --force)     FORCE=1 ;;
    -h|--help)   usage; exit 0 ;;
    *)
      printf 'install.sh: unknown argument: %s\n\n' "$1" >&2
      usage >&2
      exit 2
      ;;
  esac
  shift
done

# --- helpers -----------------------------------------------------------------

# parent_dir PATH — PATH without its last component, as dirname prints it for
# a path that does not end in /.
parent_dir() {
  case "$1" in
    */*) local p="${1%/*}"; printf '%s' "${p:-/}" ;;
    *) printf '.' ;;
  esac
}

# make_link WANT TARGET [copy] — create the symlink TARGET -> WANT, or explain
# why not and fail. Where no symlink can be made (Windows without Developer
# Mode, or MY_TOOLKIT_NO_SYMLINKS=1), a directory gets a junction on Windows
# and, given `copy`, a file gets a copy recorded in $COPIES.
make_link() {
  local want="$1" target="$2" allow_copy="${3:-}"
  if [ "${MY_TOOLKIT_NO_SYMLINKS:-}" != 1 ]; then
    if [ "$ON_WINDOWS" -eq 1 ]; then
      ln -s "$want" "$target" 2>/dev/null && return 0
    else
      ln -s "$want" "$target" && return 0
    fi
  fi
  if [ "$ON_WINDOWS" -eq 1 ] && [ -d "$want" ] &&
    MSYS2_ARG_CONV_EXCL='*' cmd /c mklink /J "$(cygpath -w "$target")" "$(cygpath -w "$want")" >/dev/null; then
    printf '  NOTE   no symlink allowed: made a junction at %s\n' "$target"
    return 0
  fi
  if [ "$allow_copy" = copy ] && [ -f "$want" ] && cp "$want" "$target" && record_copy "$target"; then
    printf '  NOTE   no symlink allowed: copied %s (run install again after git pull)\n' "$target"
    return 0
  fi
  if [ "$ON_WINDOWS" -eq 1 ]; then
    printf '  ERROR  cannot create a symlink at %s: turn on Developer Mode in the Windows settings\n' "$target" >&2
    printf '         (or run Git Bash as administrator), then re-run.\n' >&2
  else
    printf '  ERROR  cannot create a symlink at %s\n' "$target" >&2
  fi
  return 1
}

# copy_sum FILE — a checksum of FILE's content.
copy_sum() {
  local sum
  sum="$(cksum <"$1")" || return 1
  printf '%s' "${sum%% *}"
}

# copy_recorded TARGET — print the checksum recorded for the copy at TARGET,
# or fail when install made no copy there.
copy_recorded() {
  [ -f "$COPIES" ] || return 1
  awk -F '\t' -v t="$1" '$2 == t { s = $1; found = 1 } END { if (!found) exit 1; print s }' "$COPIES"
}

# forget_copy TARGET — drop TARGET from $COPIES.
forget_copy() {
  [ -f "$COPIES" ] || return 0
  awk -F '\t' -v t="$1" '$2 != t' "$COPIES" >"$COPIES.tmp" && mv "$COPIES.tmp" "$COPIES"
}

# record_copy TARGET — record the content install just copied to TARGET.
record_copy() {
  local sum
  sum="$(copy_sum "$1")" || return 1
  mkdir -p "$(parent_dir "$COPIES")" && forget_copy "$1" &&
    printf '%s\t%s\n' "$sum" "$1" >>"$COPIES"
}

# Resolve a possibly-relative symlink target to an absolute path.
abs_target() {
  local link="$1" target
  target="$(readlink "$link")"
  case "$target" in
    /*) printf '%s' "$target" ;;
    *)  printf '%s/%s' "$(cd "$(parent_dir "$link")" && pwd -P)" "$target" ;;
  esac
}

# Echo one of: absent | ok | wrong-symlink:<actual> | real-path
inspect_target() {
  local target="$1" want="$2"
  if [ -L "$target" ]; then
    local actual want_real actual_real
    actual="$(abs_target "$target")"
    want_real="$(cd "$want" && pwd -P)"
    if [ -d "$actual" ]; then
      actual_real="$(cd "$actual" && pwd -P)"
    else
      actual_real="$actual"
    fi
    if [ "$actual_real" = "$want_real" ]; then
      printf 'ok'
    else
      printf 'wrong-symlink:%s' "$actual_real"
    fi
  elif [ -e "$target" ]; then
    printf 'real-path'
  else
    printf 'absent'
  fi
}

install_plugin_link() {
  local target="$1" want="$2" state
  state="$(inspect_target "$target" "$want")"
  case "$state" in
    ok)
      printf '  OK     already linked: %s\n' "$target"
      ;;
    absent)
      mkdir -p "$(parent_dir "$target")"
      make_link "$want" "$target" || return 1
      printf '  OK     created:        %s -> %s\n' "$target" "$want"
      ;;
    wrong-symlink:*)
      local existing="${state#wrong-symlink:}"
      if [ "$FORCE" -eq 1 ]; then
        rm "$target"
        make_link "$want" "$target" || return 1
        printf '  OK     replaced:       %s -> %s (was: %s)\n' "$target" "$want" "$existing"
      else
        printf '  ERROR  points elsewhere: %s -> %s\n' "$target" "$existing" >&2
        printf '         re-run with --force to replace.\n' >&2
        return 1
      fi
      ;;
    real-path)
      printf '  ERROR  real file/dir at %s — refusing to touch.\n' "$target" >&2
      printf '         move or remove it manually, then re-run.\n' >&2
      return 1
      ;;
  esac
}

uninstall_plugin_link() {
  local target="$1" want="$2" state
  state="$(inspect_target "$target" "$want")"
  case "$state" in
    ok)
      rm "$target"
      printf '  OK     removed:        %s\n' "$target"
      ;;
    wrong-symlink:*)
      printf '  SKIP   not ours:       %s -> %s\n' "$target" "${state#wrong-symlink:}"
      ;;
    real-path)
      printf '  SKIP   real path:      %s\n' "$target"
      ;;
    absent)
      printf '  SKIP   absent:         %s\n' "$target"
      ;;
  esac
}

check_plugin_link() {
  local target="$1" want="$2" state
  state="$(inspect_target "$target" "$want")"
  case "$state" in
    ok)
      printf '  OK        %s -> %s\n' "$target" "$want"
      ;;
    absent)
      printf '  MISSING   %s\n' "$target"
      return 1
      ;;
    wrong-symlink:*)
      printf '  WRONG     %s -> %s\n' "$target" "${state#wrong-symlink:}"
      return 1
      ;;
    real-path)
      printf '  CONFLICT  %s (real file/dir)\n' "$target"
      return 1
      ;;
  esac
}

# Echo one of: absent | ok | wrong-symlink:<actual> | copy-ok | copy-stale |
# copy-edited | real-path (for files). The copy states are for a file install
# copied (see make_link): the same as WANT, still what install wrote but WANT
# has changed since, or changed by someone else.
inspect_file_link() {
  local target="$1" want="$2" recorded
  if [ -L "$target" ]; then
    local actual
    actual="$(abs_target "$target")"
    if [ "$actual" = "$want" ]; then printf 'ok'; else printf 'wrong-symlink:%s' "$actual"; fi
  elif [ -f "$target" ] && recorded="$(copy_recorded "$target")"; then
    if cmp -s "$target" "$want"; then
      printf 'copy-ok'
    elif [ "$(copy_sum "$target")" = "$recorded" ]; then
      printf 'copy-stale'
    else
      printf 'copy-edited'
    fi
  elif [ -e "$target" ]; then
    printf 'real-path'
  else
    printf 'absent'
  fi
}

# Usage: rule_link <install|uninstall|check> <target> <want> [copy] — with
# `copy`, a copy stands in for the symlink where none can be made.
rule_link() {
  local mode="$1" target="$2" want="$3" allow_copy="${4:-}" state
  state="$(inspect_file_link "$target" "$want")"
  case "$mode:$state" in
    install:ok)        printf '  OK     already linked: %s\n' "$target" ;;
    install:copy-ok)   printf '  OK     already copied: %s\n' "$target" ;;
    install:copy-stale)
      cp "$want" "$target" && record_copy "$target" || return 1
      printf '  OK     refreshed copy: %s\n' "$target" ;;
    install:absent)
      mkdir -p "$(parent_dir "$target")"
      make_link "$want" "$target" "$allow_copy" || return 1
      printf '  OK     created:        %s -> %s\n' "$target" "$want" ;;
    install:wrong-symlink:*)
      if [ "$FORCE" -eq 1 ]; then
        rm "$target"; make_link "$want" "$target" "$allow_copy" || return 1
        printf '  OK     replaced:       %s -> %s\n' "$target" "$want"
      else
        printf '  ERROR  points elsewhere: %s -> %s\n' "$target" "${state#wrong-symlink:}" >&2
        printf '         re-run with --force to replace.\n' >&2
        return 1
      fi ;;
    install:copy-edited)
      printf '  ERROR  the copy at %s was edited — refusing to overwrite.\n' "$target" >&2
      printf '         move or remove it manually, then re-run.\n' >&2
      return 1 ;;
    install:real-path)
      printf '  ERROR  real file at %s — refusing to touch.\n' "$target" >&2
      printf '         move or remove it manually, then re-run.\n' >&2
      return 1 ;;
    uninstall:ok)      rm "$target"; printf '  OK     removed:        %s\n' "$target" ;;
    uninstall:copy-ok | uninstall:copy-stale)
      rm "$target" && forget_copy "$target" || return 1
      printf '  OK     removed copy:   %s\n' "$target" ;;
    uninstall:copy-edited) printf '  SKIP   edited copy:    %s\n' "$target" ;;
    uninstall:*)       printf '  SKIP   not ours:       %s\n' "$target" ;;
    check:ok)          printf '  OK        %s -> %s\n' "$target" "$want" ;;
    check:copy-ok)     printf '  OK        %s (copy of %s)\n' "$target" "$want" ;;
    check:copy-stale)  printf '  STALE     %s (older copy of %s)\n' "$target" "$want"; return 1 ;;
    check:copy-edited) printf '  CONFLICT  %s (edited copy of %s)\n' "$target" "$want"; return 1 ;;
    check:absent)      printf '  MISSING   %s\n' "$target"; return 1 ;;
    check:wrong-symlink:*) printf '  WRONG     %s -> %s\n' "$target" "${state#wrong-symlink:}"; return 1 ;;
    check:real-path)   printf '  CONFLICT  %s (real file)\n' "$target"; return 1 ;;
  esac
}

for_each_rule() {
  local mode="$1" src rc=0
  for src in "$REPO_ROOT"/rules/*.md; do
    [ -e "$src" ] || continue
    case "${src##*/}" in AGENTS.md|antigravity.md) continue ;; esac
    rule_link "$mode" "$RULES_DIR/${src##*/}" "$src" copy || rc=1
  done
  return "$rc"
}

# Legacy links may dangle (their old targets under the repo no longer exist),
# so classify by literal target path instead of resolving directories.
legacy_points_into_repo() {
  local target="$1" actual
  [ -L "$target" ] || return 1
  actual="$(abs_target "$target")"
  case "$actual" in
    "$REPO_ROOT"|"$REPO_ROOT"/*) return 0 ;;
    *) return 1 ;;
  esac
}

cleanup_legacy() {
  local target="$1"
  if legacy_points_into_repo "$target"; then
    rm "$target"
    printf '  OK     legacy removed: %s\n' "$target"
  elif [ -L "$target" ] || [ -e "$target" ]; then
    printf '  SKIP   not ours:       %s\n' "$target"
  fi
}

check_legacy() {
  local target="$1"
  if legacy_points_into_repo "$target"; then
    printf '  LEGACY    %s (points into repo; run install to clean up)\n' "$target"
    return 1
  fi
  return 0
}

# agy_rules — print the allow rules this toolkit adds to Antigravity, as a
# JSON array.
agy_rules() {
  local extra=("write_file($HOME/.local/state/autopilot)" "write_file($HOME/.gemini/antigravity-cli/brain)"
    "read_file($REPO_ROOT)" "read_file(${MY_TOOLKIT_DATA:-$HOME/.claude/my-toolkit})")
  if [ -d /nix/store ]; then
    extra+=("read_file(/nix/store)" "read_file(/run/current-system)" "read_file(/etc/profiles)")
  fi
  jq -c '.permissions.allow + $ARGS.positional' "$AGY_PERMISSIONS" --args "${extra[@]}" </dev/null
}

# Usage: agy_permissions <install|check|uninstall> — keep the toolkit's allow
# rules in Antigravity's settings when Antigravity is present.
agy_permissions() {
  command -v agy >/dev/null 2>&1 || [ -d "$(parent_dir "$AGY_SETTINGS")" ] || return 0
  if ! command -v jq >/dev/null 2>&1; then
    printf '  ERROR  jq is required to update %s\n' "$AGY_SETTINGS" >&2
    return 1
  fi
  local rules current missing
  rules="$(agy_rules)" || return 1
  current='{}'
  if [ -f "$AGY_SETTINGS" ]; then
    if ! jq -e 'type == "object" and ((.permissions.allow // []) | type == "array")' "$AGY_SETTINGS" >/dev/null 2>&1; then
      printf '  ERROR  %s is not a JSON object with an allow array; not touching it\n' "$AGY_SETTINGS" >&2
      return 1
    fi
    current="$(cat "$AGY_SETTINGS")"
  fi
  missing="$(printf '%s' "$current" | jq -c --argjson r "$rules" '$r - (.permissions.allow // [])')"
  case "$1" in
    check)
      if [ "$missing" != '[]' ]; then
        printf '  MISSING   Antigravity allow rules in %s: %s\n' "$AGY_SETTINGS" "$(printf '%s' "$missing" | jq -r 'join(" ")')"
        return 1
      fi
      printf '  OK        Antigravity allow rules in %s\n' "$AGY_SETTINGS"
      ;;
    install)
      if [ "$missing" = '[]' ]; then
        printf '  OK     already allowed: Antigravity rules in %s\n' "$AGY_SETTINGS"
        return 0
      fi
      mkdir -p "$(parent_dir "$AGY_SETTINGS")"
      printf '%s' "$current" | jq --argjson add "$missing" \
        '.permissions = ((.permissions // {}) + {allow: ((.permissions.allow // []) + $add)})' \
        >"$AGY_SETTINGS.tmp" && chmod 600 "$AGY_SETTINGS.tmp" && mv "$AGY_SETTINGS.tmp" "$AGY_SETTINGS" || {
        printf '  ERROR  cannot write %s\n' "$AGY_SETTINGS" >&2
        return 1
      }
      printf '  OK     added %s Antigravity allow rules to %s\n' "$(printf '%s' "$missing" | jq length)" "$AGY_SETTINGS"
      ;;
    uninstall)
      [ -f "$AGY_SETTINGS" ] || return 0
      printf '%s' "$current" | jq --argjson r "$rules" \
        'if .permissions.allow then .permissions.allow -= $r else . end' \
        >"$AGY_SETTINGS.tmp" && chmod 600 "$AGY_SETTINGS.tmp" && mv "$AGY_SETTINGS.tmp" "$AGY_SETTINGS" || {
        printf '  ERROR  cannot write %s\n' "$AGY_SETTINGS" >&2
        return 1
      }
      printf '  OK     removed the Antigravity allow rules from %s\n' "$AGY_SETTINGS"
      ;;
  esac
}

# orca_problem MODE TEXT — report a missing piece of the Orca layer.
orca_problem() {
  if [ "$1" = install ]; then
    printf '  ERROR  %s\n' "$2" >&2
  else
    printf '  MISSING   %s\n' "$2"
  fi
}

# Usage: agy_shims <install|check|uninstall> — link the outbound guard's
# shims into the directory Antigravity puts first on its commands' PATH, and
# on install make the guard's git hooks directory, which a command in
# Antigravity's sandbox may not be able to write.
agy_shims() {
  command -v agy >/dev/null 2>&1 || [ -d "$(parent_dir "$AGY_SETTINGS")" ] || return 0
  local mode="$1" name rc=0 bin os arch dir
  printf 'Antigravity outbound guard shims (%s)\n' "$AGY_BIN"
  for name in git gh; do
    rule_link "$mode" "$AGY_BIN/$name" "$REPO_ROOT/scripts/hooks/shims/$name" || rc=1
  done
  if [ "$mode" = install ]; then
    case "$(uname -s)" in Darwin) os=darwin ;; Linux) os=linux ;; MINGW* | MSYS* | CYGWIN*) os=windows ;; *) os=unknown ;; esac
    case "$(uname -m)" in arm64 | aarch64) arch=arm64 ;; x86_64 | amd64) arch=amd64 ;; *) arch=unknown ;; esac
    bin="$REPO_ROOT/bin/my-toolkit-$os-$arch"
    [ "$os" != windows ] || bin="$bin.exe"
    if [ -x "$bin" ] && dir="$("$bin" git-hooks "$REPO_ROOT/scripts/lib")"; then
      printf '  OK     git hooks:      %s\n' "$dir"
    else
      printf '  ERROR  cannot make the guard'"'"'s git hooks directory with %s\n' "$bin" >&2
      rc=1
    fi
  fi
  return "$rc"
}

# Usage: orca_layer <install|check> — confirm orca/bin/doctor and the Orca
# profile when an orca command is on PATH.
orca_layer() {
  command -v orca >/dev/null 2>&1 || return 0
  if [ ! -x "$ORCA_DOCTOR" ] || [ ! -f "$ORCA_PROFILE_LIB" ]; then
    orca_problem "$1" "$ORCA_DOCTOR (orca found on PATH, but the Orca layer is not executable)"
    return 1
  fi
  printf '  OK        orca found; run %s from an Orca terminal\n' "$ORCA_DOCTOR"

  # shellcheck source=../orca/lib/profile.sh
  . "$ORCA_PROFILE_LIB"
  local name
  name="$(orca_profile_name)"
  if [ -z "$name" ]; then
    orca_problem "$1" "Orca profile not selected: write 'profile <name>' in $ORCA_CONF or set MY_ORCA_PROFILE (choices: $(orca_profile_choices)). Without it, start-goal cannot pick the harness and model of a goal"
    return 1
  fi
  if ! orca_profile_file "$name" >/dev/null; then
    orca_problem "$1" "Orca profile '$name' has no orca/profiles/$name.conf (choices: $(orca_profile_choices))"
    return 1
  fi
  printf '  OK        Orca profile: %s\n' "$name"
}

# --- main --------------------------------------------------------------------

case "$MODE" in
  install)   printf 'Installing plugin symlinks (repo: %s)\n' "$REPO_ROOT" ;;
  uninstall) printf 'Uninstalling plugin symlinks\n' ;;
  check)     printf 'Checking plugin symlinks (repo: %s)\n' "$REPO_ROOT" ;;
esac

failed=0
case "$MODE" in
  install)
    install_plugin_link "$PLUGIN_LINK" "$REPO_ROOT" || failed=1
    install_plugin_link "$ANTIGRAVITY_PLUGIN_LINK" "$REPO_ROOT" || failed=1
    install_plugin_link "$ANTIGRAVITY_AGENTS_LINK" "$REPO_ROOT/antigravity-agents" || failed=1
    for_each_rule install || failed=1
    for legacy in "${LEGACY_LINKS[@]}"; do
      cleanup_legacy "$legacy"
    done
    orca_layer install || failed=1
    agy_permissions install || failed=1
    agy_shims install || failed=1
    ;;
  uninstall)
    uninstall_plugin_link "$PLUGIN_LINK" "$REPO_ROOT" || failed=1
    uninstall_plugin_link "$ANTIGRAVITY_PLUGIN_LINK" "$REPO_ROOT" || failed=1
    uninstall_plugin_link "$ANTIGRAVITY_AGENTS_LINK" "$REPO_ROOT/antigravity-agents" || failed=1
    for_each_rule uninstall || failed=1
    agy_permissions uninstall || failed=1
    agy_shims uninstall || failed=1
    for legacy in "${LEGACY_LINKS[@]}"; do
      cleanup_legacy "$legacy"
    done
    ;;
  check)
    check_plugin_link "$PLUGIN_LINK" "$REPO_ROOT" || failed=1
    check_plugin_link "$ANTIGRAVITY_PLUGIN_LINK" "$REPO_ROOT" || failed=1
    check_plugin_link "$ANTIGRAVITY_AGENTS_LINK" "$REPO_ROOT/antigravity-agents" || failed=1
    for_each_rule check || failed=1
    for legacy in "${LEGACY_LINKS[@]}"; do
      check_legacy "$legacy" || failed=1
    done
    orca_layer check || failed=1
    agy_permissions check || failed=1
    agy_shims check || failed=1
    ;;
esac

if [ "$failed" -ne 0 ]; then
  case "$MODE" in
    install)   printf '\nDone with errors. Fix the issues above and re-run.\n' >&2 ;;
    check)     printf '\nCheck failed. Run ./scripts/install.sh to fix.\n' >&2 ;;
    uninstall) printf '\nUninstall finished with warnings.\n' >&2 ;;
  esac
  exit 1
fi

case "$MODE" in
  install)   printf '\nDone. Restart Claude Code (or run /reload-plugins) and start a new Antigravity conversation to pick up the plugin.\n' ;;
  uninstall) printf '\nDone.\n' ;;
  check)     printf '\nAll good.\n' ;;
esac
