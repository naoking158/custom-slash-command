#!/usr/bin/env bash
# outbound-guard.sh — PreToolUse hook in front of the outbound guard, which
# keeps what leaves the machine reviewable.
#
# The rules are judged where git and gh run, with the arguments, environment
# and directory they really get, so variables, eval, functions, aliases,
# GIT_DIR and cd are already resolved:
#   - The gh shim (scripts/hooks/shims/gh):
#     - `gh pr create` must open a draft (--draft / -d). Draft PRs skip the
#       reviewer auto-assignment, so the author can self-review first.
#     - `gh pr ready`, `gh pr merge`, and API calls that mark a PR ready or
#       merge it are denied in strict repositories (below).
#     - Adding the label `human-approved` with `gh pr` / `gh issue`, renaming a
#       label to it, and every label write through `gh api` are denied in
#       every mode: the label records a person's approval of a guardrail change.
#     - `gh api` writes to git refs (git/refs, createRef / updateRef) are
#       denied: a branch moves through git push.
#     - Outbound text must not cite local working artifacts: review finding IDs
#       (C001, H012 ...), docs/reviews/ paths, absolute local paths, or docs/
#       paths that git does not track. The text of a PR / issue create, edit,
#       comment, review, close or reopen, `gh pr merge`, a release and its
#       asset labels, a gist, and a `gh api` write is checked with the files
#       and standard input it reads. --attach images are not read; their alt
#       text and file name, which go in the body, are.
#     - A gh alias is expanded first; a shell alias runs gh through the shim.
#   - The git shim (scripts/hooks/shims/git) denies push options that force
#     without a lease, delete, push every branch or skip the hooks (--force,
#     -f, --mirror, --all, --branches, --delete, --prune, --no-verify,
#     +refspec, :refspec), read after the call's aliases, and send-pack /
#     http-push, which push without the hooks. It runs git with
#     core.hooksPath set to the guard's hooks directory after the call's own
#     -c options, and with MY_GUARD_FORCE_WITH_LEASE=1 when the push is given
#     --force-with-lease.
#   - git's pre-push hook denies what the push really sends: a deleted branch,
#     a branch of the default name (main, master, refs/remotes/<remote>/HEAD),
#     a ref the remote has that the push would rewind unless the push is
#     given --force-with-lease, and a commit message, of a commit no
#     remote-tracking branch holds yet, that cites local artifacts as above.
#     A push given --force-with-lease goes only to branches (never tags)
#     whose open pull requests in the repository of the URL the push goes to
#     (for a local path, the remote's configured URL), asked of the real gh
#     by the branch the push updates, are all drafts, at least one; it is
#     denied when gh fails or the repository is unknown.
#   - git's commit-msg hook applies the same leak check to the message.
#   The repository's own hook of each name runs after the guard's, with the
#   same arguments and input. The guard's hooks directory is made read-only
#   in $MY_TOOLKIT_DATA/git-hooks; reference-transaction and post-index-change
#   are not passed on.
#
# This hook itself:
#   - checks Notion MCP writes for the same leaks (without the git-tracked
#     test);
#   - denies, reading the raw call (and again with continuation lines
#     joined) and erring toward denying, the ways a call may skip the shims;
#     each part may be on any line of the call: a path ending in /gh and a gh
#     group word (pr, api, issue, release, gist, label); a path ending in
#     /git and push, send-pack or http-push; and a change to how names are
#     found (PATH=, also inside quotes; zsh path=(...); hash; command -p) or
#     a way to clear the environment or move the search through env (the
#     word env with a flag holding i or P, or a lone -; -u PATH; exec -c)
#     with gh, or with git and that or a way to skip the hooks
#     (--no-verify, core.hooksPath, send-pack, http-push, GIT_CONFIG_*) or
#     --force-with-lease, whose pre-push check trusts the gh on PATH.
#     Text that only mentions these (a body saying "set PATH=/x",
#     `ls ~/.config/gh && gh pr list`, `env | grep -i proxy && git push`) is
#     denied too: split such a call, or pass the body with --body-file;
#   - asks before `git push --tags` (a shim or hook cannot ask);
#   - denies a Bash call that looks outbound (git push, gh pr / api / issue /
#     release / gist / label) in a session whose shims and hooks are not on:
#     Claude Code's SessionStart hook (session-start-guard.sh) records the
#     session and the env file that turns them on, and the Antigravity
#     adapter (antigravity-guard.sh) checks the shims are installed.
#
# Not stopped: a gh started through a path the line does not show ("$G" pr
# merge with G a path, $(command -v -a gh | tail -1), a PATH set by a script
# the line runs or through read, for, printf -v or zsh's path=<dir>); a git
# started that way, or through git's own programs
# ("$(git --exec-path)"/git-push), that also skips the hooks (--no-verify,
# -c core.hooksPath=), or under Antigravity, where the hooks come only
# through the shim, any git push started that way; sudo; and a program that
# talks to GitHub itself (gh extensions, gh auth token with curl).
#
# Autonomy modes. A repository is in `strict` mode unless the machine-local
# config ($MY_AUTONOMY_CONF, default ~/.claude/my-toolkit/autonomy.conf) has a
# line `ship <owner/name glob>` matching it and scripts/lib/autonomy.sh has
# recorded that GitHub protects its default branch. The repositories a gh call
# acts on are the one -R / --repo names, else GH_REPO, else the origin of the
# directory it runs in, and every one a PR URL or a repos/OWNER/NAME path in
# its arguments names.
#   strict: the PR rules above apply and `gh pr merge` (or a merge through the
#           API) is denied; PRs stay drafts for a human to land.
#   ship:   non-draft PRs, `gh pr ready` and `gh pr merge` are allowed. Pushes
#           to the default branch, force pushes and the leak checks still apply.
#   Both modes allow --force-with-lease to a branch whose PR is a draft.
#
# Emits a PreToolUse permissionDecision JSON on stdout when it objects;
# stays silent (allow by default) otherwise. Never exits non-zero. A shim or
# hook that denies exits 1 with the reason on stderr and appends it to
# outbound-guard.log in $MY_TOOLKIT_DATA (default ~/.claude/my-toolkit).
#
# The rules run in bin/my-toolkit-<os>-<arch> (built from cmd/my-toolkit and
# internal/outboundguard). Without a binary for this machine, or when it does
# not run, the hook cannot read the call: it then denies a call that looks
# outbound (see scripts/lib/guard-deps.sh) and stays silent for the rest.
# Dependencies: bash, git; grep when the binary is missing.
set -u

here="${BASH_SOURCE[0]%/*}"
[ "$here" != "${BASH_SOURCE[0]}" ] || here=.
case "${OSTYPE:-}" in darwin*) os=darwin ;; linux*) os=linux ;; *) os=unknown ;; esac
case "${HOSTTYPE:-}" in arm64 | aarch64) arch=arm64 ;; x86_64 | amd64) arch=amd64 ;; *) arch=unknown ;; esac
bin="$here/../../bin/my-toolkit-$os-$arch"

IFS= read -r -d '' payload || [ -n "$payload" ] || exit 0
if [ -x "$bin" ]; then
  "$bin" outbound-guard "$here/../lib" <<<"$payload" && exit 0
fi

# shellcheck source=../lib/guard-deps.sh
. "$here/../lib/guard-deps.sh"
looks_outbound "$payload" \
  && printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"%s"}}\n' \
    "outbound-guard: bin/my-toolkit-$os-$arch を実行できず、外へ出すコマンドを検査できない。このマシン向けのバイナリを入れてからやり直す"
exit 0
