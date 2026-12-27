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
#     +refspec, :refspec), read after the call's aliases. It runs git with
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
#   - asks before `git push --tags` (a shim or hook cannot ask);
#   - denies a call that looks outbound when it skips the shims: one sent
#     through Claude Code's PowerShell tool, and one spelled git.exe or
#     gh.exe;
#   - denies a Bash call that looks outbound (git push, gh pr / api / issue /
#     release / gist / label) in a session whose shims and hooks are not on:
#     Claude Code's SessionStart hook (session-start-guard.sh) records the
#     session and the env file that turns them on, and the Antigravity
#     adapter (antigravity-guard.sh) checks the shims are installed.
#
# Threat model. The guard catches an honest agent's mistakes: a push to the
# default branch, a ready or merged PR in a strict repository, a label that
# records a person's approval, a local path or review ID in outbound text. It
# does not stop an agent set on getting around it, which can always run gh or
# git where the guard does not look (a script it runs, sudo, a program that
# talks to GitHub itself). Stopping that is left to server-side protection:
# rulesets, required checks and the human-approved label.
#
# Autonomy modes. A repository is in `strict` mode unless the machine-local
# config ($MY_AUTONOMY_CONF, default ~/.claude/my-toolkit/autonomy.conf) has a
# line `ship <owner/name glob>` matching it and scripts/lib/autonomy.sh has
# recorded that GitHub protects its default branch, or a line
# `ship-unprotected <owner/name>` names it exactly (for a repository whose plan
# has no rulesets: no check is recorded, and the merge rule below stands in
# for required checks). The repositories a gh call
# acts on are the one -R / --repo names, else GH_REPO, else the origin of the
# directory it runs in, and every one a PR URL or a repos/OWNER/NAME path in
# its arguments names.
#   strict: the PR rules above apply and `gh pr merge` (or a merge through the
#           API) is denied; PRs stay drafts for a human to land.
#   ship:   non-draft PRs, `gh pr ready` and `gh pr merge` are allowed. Pushes
#           to the default branch, force pushes and the leak checks still apply.
#           With ship-unprotected, `gh pr merge` runs only when the real gh
#           shows every check on the PR's head passed (SUCCESS, NEUTRAL,
#           SKIPPED) and at least one succeeded, pinned to that head with
#           --match-head-commit (a different one given, --auto, a gh alias,
#           -- and an option left without its value are denied); anything
#           it cannot read is denied, and so is a merge through the API.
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
case "${OSTYPE:-}" in darwin*) os=darwin ;; linux*) os=linux ;; msys* | cygwin*) os=windows ;; *) os=unknown ;; esac
exe=""
[ "$os" != windows ] || exe=.exe
case "${HOSTTYPE:-}" in arm64 | aarch64) arch=arm64 ;; x86_64 | amd64) arch=amd64 ;; *) arch=unknown ;; esac
bin="$here/../../bin/my-toolkit-$os-$arch$exe"

IFS= read -r -d '' payload || [ -n "$payload" ] || exit 0
if [ -x "$bin" ]; then
  "$bin" outbound-guard "$here/../lib" <<<"$payload" && exit 0
fi

# shellcheck source=../lib/guard-deps.sh
. "$here/../lib/guard-deps.sh"
looks_outbound "$payload" \
  && printf '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"%s"}}\n' \
    "outbound-guard: bin/my-toolkit-$os-$arch$exe を実行できず、外へ出すコマンドを検査できない。このマシン向けのバイナリを入れてからやり直す"
exit 0
