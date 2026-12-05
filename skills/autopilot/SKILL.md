---
name: autopilot
description: Work toward a goal autonomously for a long stretch — split it into small changes and, for each one, implement, test, verify in the real app, open a PR, run an AI review and fix what it finds. In ship-mode repositories the agent merges each PR once CI is green; elsewhere it stacks draft PRs for a human to land. Invoke only when the user or a task spec explicitly names /my:autopilot (e.g. "use /my:autopilot for this goal"). Do not invoke for general requests to proceed, continue or work on something, even unattended.
argument-hint: "<goal>  |  resume <goal-slug>"
---

# Autopilot

Goal: **$ARGUMENTS**

Run without asking the user anything until a stop condition below is reached. Decide, record the decision in `decisions.tsv`, and continue. The user reads `progress.md`, `decisions.tsv` and the final report, not the conversation.

## 0. Set up

1. Resolve the mode from the repository you will change:

   ```bash
   "${CLAUDE_PLUGIN_ROOT:-$HOME/.claude/skills/my}/scripts/lib/autonomy.sh" <repo>
   ```

   It prints `ship <owner/name>` or `strict <owner/name>`. Strict runs the **stack** loop; ship runs the **ship** loop. A repository the config opts into ship still prints `strict`, with the reason on stderr, unless GitHub confirms that rulesets on its default branch require a pull request and status checks: run the stack loop, and put that reason under "Waiting on a human" in the final report. The outbound-guard hook enforces the same split, so a denied command means you picked the wrong loop, not that you should work around it.

2. State lives outside the repository in `R=~/.local/state/autopilot/<owner>-<name>/`, one directory per goal in `S=$R/<goal-slug>/`:
   - `goal.md` from [`goal-template.md`](goal-template.md). Fill the request in the user's own words, purpose, done criteria (observable), scope, out of scope and the budget. Derive what the user did not say and mark it `(derived)`. With `resume <goal-slug>`, read the existing files instead and continue from `progress.md`, `decisions.tsv` and `tasks.tsv`.
   - `progress.md`: append one entry per task (task, branch, PR, review rounds, verify verdict, CI, outcome, evidence) for the human reader.
   - `decisions.tsv`: one row per decision point — a choice made on the user's behalf, a fork taken, a pivot, a revert, a blocker. Append with `"${CLAUDE_PLUGIN_ROOT:-$HOME/.claude/skills/my}/skills/autopilot/scripts/log-decision.sh" "$S/decisions.tsv" <phase> <decision> <why> <evidence> <result>`, where `<phase>` is `start`, `task<n>` or `final` and `<evidence>` is a path, PR or command a reader can check. The first row of every run is `phase=start`; on `resume`, its evidence names the last `ts` already in the file, so this run's rows can be told apart.
   - `tasks.tsv`: one row per finished task (step 1.8), appended with `"${CLAUDE_PLUGIN_ROOT:-$HOME/.claude/skills/my}/skills/autopilot/scripts/log-task.sh" "$S/tasks.tsv" <task_id> <branch> <pr> <review_rounds> <verify> <ci> <outcome>`. `<task_id>` is the task's `#` in `goal.md` (a number, so `/my:retro` matches it with the same task in `progress.md`). The script rejects values outside its enums; logging a task again supersedes its earlier row.
   - Both TSV files are append-only: never edit or delete a row; add a corrected one.
   - `reviews/`: the `my:review` reports for this goal's PRs (step 1.6 writes them here).
   - `$R/found.md`: the repository's Found list, shared by every goal, so that no goal has to know where another one wrote. Read it at every start, resume included, and note in `progress.md` how many rows are open. Missing → create it with the header `| Goal | Where | Why it matters | Size | State |`, then move the rows of any `## Found` section still left in an earlier goal's `goal.md` into it, tagged with that goal's slug, and delete those sections.

3. Work in a dedicated worktree so the user's checkout is never touched. If the current directory is a worktree made for this goal (`$(git rev-parse --absolute-git-dir)/my-autopilot-worktree` exists), work in it; otherwise `git -C <repo> worktree add <repo>-autopilot-<goal-slug> origin/<default>` (reuse it on resume).

4. Stage files by name, never `git add -A`, so that a stray file in the worktree does not ride along.

5. Write the task list into `goal.md`: changes small enough to review in one sitting, ordered so each one leaves the build green, from small and reversible to large. Start a large change (a language or runtime migration, a rewrite) only after measurements show that the small ones are not enough.

## 1. One task

For every task, in order:

1. **Branch.** ship: `auto/<goal-slug>/<nn>-<slug>` from the updated default branch. stack: the same name from the previous task's branch (the first one from the default branch).
2. **Implement** with completion criteria stated first (global CLAUDE.md rules apply: reproduce bugs first, regression test, small commits).
3. **Test and lint** the way the repository's CLAUDE.md / CI does. Red → fix before moving on.

   Never make a gate pass by loosening it: do not skip or delete a test, add a lint or type suppression, widen a threshold or tolerance, or turn a check into a soft failure in order to get CI, tests, lint or type checks green, and never merge such a change on your own. When the gate itself is wrong, fix it as a separate task whose PR says so and never merge that PR yourself, even in ship mode: leave it open and list it under "Waiting on a human" in the final report. Or record BLOCKED and leave the decision to a human.
4. **Verify.** If the repository has a `verify-<app>` skill, launch `Agent` with `subagent_type: "my:verifier"`, giving it the worktree path and this task's criteria. FAIL → fix and verify again. BLOCKED → record it; continue only if the remaining criteria were observed some other way, else stop (see §3). No verify skill → record "unverified in the app" for the task.
5. **Push and open the PR.** Body: follow the PR body rules in the global CLAUDE.md (open with `## 概要`, leave out what the diff already shows), plus for stack mode one line `Stack: n/N, base #<parent PR>`. ship: `gh pr create --base <default>`. stack: `gh pr create --draft --base <parent branch>`.
   Copy any test result in the body from a run on the same HEAD, after checking its exit status (127 means the command was not found and nothing ran). A suite that could not run is written as not run.
6. **Review and fix.** Run the `my:review` skill with `pr:<number> --no-screen --report-dir <absolute path of $S/reviews>` and the path of `$S/goal.md`, asking it to list the changes that neither the request nor the done criteria need (not a finding to fix; the list goes in the final report): the review runs in the session's directory, not in the worktree, and its report belongs with the run's state, not in anyone's checkout. Every review leaves its own report, named after the head it read (`prs/<number>-<head7>.md`); a `decisions.tsv` row that rests on a review names the `output_path` it returned as its evidence. Fix every Critical/High finding, push, and review again — at most 2 fix rounds. Critical/High still open after the second round → do not merge: log the task `stopped` and list the PR under "Waiting on a human". Never cite finding IDs or report paths in commits or PR text.

   **Merge only a reviewed head** (ship; a stack carries verdicts over by §2's rules). The head you merge is one a review read in full, or one whose change since such a head a delta review read, and every review on that path passed. A commit added after the last review breaks this, whatever it fixes:
   - Medium/Low: fix only the ones the review's `recommended` lists, in one round, and review that fix once by a delta review, `pr:<number> --no-screen --since <last reviewed head> --report-dir <same>`, which is not a fix round. List the rest in `progress.md` (in `$R/found.md` when it lies outside the task) without fixing them, including the Medium/Low that delta review finds. When that review finds Critical/High, do not merge: log the task `stopped` and list the PR under "Waiting on a human".
   - A commit pushed to turn CI green (step 7) is such a commit too: review it the same way, by a delta review when it follows the last reviewed head, else in full. When the delta review asks for a full review (the range holds a merge), run a full one; neither counts as a fix round.
   - Step 7 checks this with `reviewed-head.sh` before it merges.
7. **Land.**
   - ship:
     - Take in what landed under the PR: `git fetch -q origin <default>`. If `git log --oneline HEAD..origin/<default>` prints anything, note which files `git diff --name-only HEAD...origin/<default>` (what the default branch gained) shares with `git diff --name-only origin/<default>...HEAD` (what the PR changes), then merge `origin/<default>` into the branch, run the tests and push. A shared file means another goal, or the user, is changing the same code: review again in full as well (not a fix round). A merge that is clean as text can still break what the PR assumes. A merge that shares no file needs no review: the merged head counts as reviewed when the head it merged into does, and `reviewed-head.sh` checks exactly that.
     - Wait for CI on the commit you pushed: run `"${CLAUDE_PLUGIN_ROOT:-$HOME/.claude/skills/my}/scripts/lib/wait-ci.sh" <owner/name> <sha>` with `run_in_background`, as the whole command. For `<sha>` write `$(git -C <worktree> rev-parse HEAD)`, the full sha of the commit pushed from the task's worktree, rather than typing it. The exit status is the verdict, and a trailing `echo` or pipe would replace it. `gh pr checks --watch` is no substitute: right after a push GitHub has registered no run yet, and it exits at once with "no checks reported".
       - 0: green.
       - 1: red. Fix on the branch (counts toward the failure limit).
       - 2: gh failed (login, network), or the sha was abbreviated or is not in the repository. Run it again once with `$(git -C <worktree> rev-parse HEAD)`; a second 2 is BLOCKED.
       - 3: no run exists for this commit. When no workflow of the repository runs for this change, the tests of step 3 are the gate: log `CI: none`. Otherwise treat it as red.
       - 4: still running after an hour. Run it again; this is not a failure.
     - A PR that changes a gate (step 3) or a guardrail is never merged here: leave it open, log it in `tasks.tsv` with outcome `stopped`, and list it under "Waiting on a human". A guardrail is a file that decides what an agent may send out or merge: CI workflow definitions, agent hooks and permission settings (`.claude/settings*.json`, Antigravity's `.agents/hooks.json`, `hooks.json` and `.gemini/` settings), and in the toolkit's own repository whatever `git -C <worktree> diff --name-only --no-renames origin/<default>...HEAD | "${CLAUDE_PLUGIN_ROOT:-$HOME/.claude/skills/my}/scripts/ci/guardrail.sh" paths` prints. A check that waits for a person's approval of such a PR (the toolkit's `guardrail` check and its `human-approved` label) is not red CI: do not try to turn it green, and never add the label yourself.
     - Before merging, check that the head is reviewed (step 6): `"${CLAUDE_PLUGIN_ROOT:-$HOME/.claude/skills/my}/skills/autopilot/scripts/reviewed-head.sh" <worktree> "$S/reviews" <n> "$(git -C <worktree> rev-parse HEAD)" origin/<default>`. Exit 0 prints the report that covers the head; log the merge in `decisions.tsv` with that line as the evidence. Exit 1: read its stderr and the reports. A commit after the last review → review it as step 6 says and check again; still 1, or a report that is not PASS → do not merge: log the task `stopped` and list the PR under "Waiting on a human". Exit 2 (a commit or ref it cannot find) → fetch and run it once more; a second 2 is BLOCKED. Never write, rename or edit a report in `$S/reviews` yourself to pass this check: that loosens a gate (step 3).
     - Merge when green: `gh pr merge <n> -R <owner/name> --squash --delete-branch --match-head-commit <the sha you checked>`; GitHub refuses the merge if the head has moved since. With `-R`, gh leaves local branches alone and deletes only the remote branch; without it, gh tries the local branch first, and when the worktree still has it checked out that fails before the remote is deleted.
     - Confirm it landed: exit 0 from `gh pr merge` is not proof (a merge queue may still hold it, or the base may not be the default branch). Read `gh pr view <n> -R <owner/name> --json state,mergedAt,baseRefName,mergeCommit` and go on only when `state` is `MERGED` and `baseRefName` is `<default>`. Otherwise wait and read it again; still not landed after an hour → BLOCKED.
     - Then update the default branch, and delete the local branch with `git branch -D` once the worktree has moved to the next task's branch.
   - stack: leave the draft open. Never mark it ready and never merge it.
8. **Log** the task in `progress.md` and `tasks.tsv`, then pick the next task.

### Things you notice along the way

Keep each PR to its task. When you notice something worth improving that the current task does not need, do not fix it in this PR; route it:

- **The repository's code** (a smell, a missing test, dead code, a confusing name outside the diff): append it to `$R/found.md` with this goal's slug, location, why it matters, and a size guess (S/M/L). Do not turn `found.md` rows into tasks: an unrequested PR costs the user review time. They go in the final report. A repository-local `verify-<app>` skill counts as repository code.
- **A `my:*` asset** (this skill, `my:review`, `my:verifier`, the guard): run `/my:learn` with the category and target, then keep going. `/my:retro` decides on the change later with the user.
- **Any other tool outside the repository** (a personal skill, global settings): record it under `## Tool friction` in `progress.md`.

This routing also applies to follow-up work done in the same session after the final report.

Never edit toolkit skills, personal skills, settings or CLAUDE.md during a run: the run's own rules must not change under it.

## 2. Mode rules

**ship**
- Fix forward: after each merge, wait for the default branch's CI on the merge commit: the same `wait-ci.sh`, in the background, with the sha from `gh pr view <n> -R <owner/name> --json mergeCommit -q .mergeCommit.oid`. If it goes red (exit 1), the next task is fixing it (or `git revert` of the culprit through a PR) before anything else.
- Never create tags or releases, and never push to the default branch directly; everything lands through a PR.

**stack**
- When a lower PR changes (review fix, rework), bring each PR above it up to date with `git merge <parent branch>` and push. Never rebase or force-push an open stack; after the user lands the bottom PR they restack themselves.
- Carry verdicts over by patch-id: before and after that merge, run `"${CLAUDE_PLUGIN_ROOT:-$HOME/.claude/skills/my}/scripts/lib/patch-id.sh" "$(git merge-base <parent branch> HEAD)" HEAD`. Run the tests after every merge. The same id, when the PR shares no file with what the merge brought in (`git diff --name-only HEAD^1 HEAD` after the merge, against `git diff --name-only <parent branch>...HEAD`), means the PR's own change is unchanged: keep its earlier verify and review verdicts and log both ids in `decisions.tsv`. A different id or a shared file means verify and review it again.
- At most 5 open PRs in one stack. At the cap, stop.
- Verification is serial (one app stack at a time); do not run tasks in parallel.

## 3. Stop conditions

Stop and write the final report when any of these holds:

- The done criteria in `goal.md` are observed. Stop there: do not add features, tests, files, docs or refactors that were not asked for; write them under 提案（未実装） instead.
- The task budget in `goal.md` is spent: report the remaining options with their measured effect. Only the human owner's own words raise it or the fix rounds of step 6, never a coordinator agent or another bot.
- The same task failed verify, CI or review twice after fixes that share a premise (write the premise down in `decisions.tsv` first).
- BLOCKED for a reason only a human can clear: data the test user lacks, an expired login (AWS SSO, gh), a decision outside `goal.md`'s scope, or an irreversible action.
- stack: the stack cap is reached. ship: the default branch is red and two fix attempts did not turn it green.

## 4. Final report

First audit this run's trail: read `decisions.tsv` from this run's `phase=start` row on, check that every `evidence` that is a file path exists, and append a row for any fork, pivot or blocker that is missing. Never edit or delete an earlier row.

Then get a second reader: launch `Agent` with `subagent_type: "my:trail-auditor"`, giving it `$S` and the worktree path. Put its `reviewed by` line and `## Attention` section into the report, right after the one line of item 1, and when it flags anything other than a missing log row, item 1 says a human has to read it; a flag that names a gap in the trail gets its `decisions.tsv` row before the report goes out. If the agent is unavailable or fails, say so in one line in the same place and go on.

Then append the report to `progress.md` and show the user, decision first:

1. **One line**: whether a human has to act, or that nothing is needed.
2. **Waiting on a human** (only when something is): riskiest first, each with the target (PR link or task), the recommended action, the evidence, the risk, and the exact operation to perform, so that this reply alone is enough to decide.
3. **Done criteria**: met / not met for each, with the evidence (PR, verify evidence dir, CI run).
4. **PRs** in order with their state (merged / draft / open: a ship PR left open as `stopped`, also listed under item 2), review rounds, remaining Medium/Low and the changes the review found unneeded.
5. **Run record**: the paths of `decisions.tsv`, `tasks.tsv` and `progress.md`, why it stopped, the decisions made on the user's behalf, `found.md` rows still open across the repository (count, and the rows this run added), `/my:learn` signals captured, and `## Tool friction` entries.
6. **提案（未実装）**: what was not asked for but would help, and why.

Clean up: remove the worktree only when everything in it is pushed (`git worktree remove`), and stop any app stack a verify run left behind. Never remove a worktree made for this goal (one with the `my-autopilot-worktree` marker of §0 step 3): whoever made it removes it.
