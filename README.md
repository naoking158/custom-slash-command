# my — personal Claude Code toolkit

A Claude Code **plugin** for working with autonomous agents: a review skill
with a diff review screen, an independent verifier agent, adversarial and
trail-audit agents, code-reading skills (how / why / blast-radius), skills
for before (grill / architect) and after (babysit / interrogate) a change,
a generator and upkeep pass for app verification skills, an outbound guard
(git and gh shims and git hooks) for pushes and outbound text,
a session-knowledge loop (learn / retro / eval-skill), working principles,
and path-triggered language rules.
The same repository also loads in Google Antigravity as a plugin (see
[Antigravity](#antigravity)).

## How work flows

You decide what to work on and land the results; agents do the work in
between. Each goal runs as `/my:autopilot` in its own Orca worktree and
session, so several goals move at once. What goes wrong with the toolkit
along the way comes back as signals that `/my:retro` turns into edits of this
repository, with your approval.

```mermaid
flowchart TB
  you([You])
  goals["Goal sessions in Orca<br/>/my:autopilot, one worktree per goal,<br/>several goals in parallel"]
  gh[("GitHub<br/>small PRs")]
  signals["Signals<br/>hooks and /my:learn"]
  retro["/my:retro<br/>proposals and autopilot metrics"]
  toolkit[("This repository<br/>skills, agents, rules")]

  grill["/my:grill, /my:architect<br/>settle the goal, agree on the design"]

  you --> grill
  grill -->|"orca/bin/start-goal, once per goal"| goals
  goals -->|"ship: merged on green<br/>strict: draft stack"| gh
  gh -->|"strict: review and land<br/>(/my:babysit, /my:interrogate)"| you
  goals -.->|friction with my:* assets| signals
  signals --> retro
  you -->|approve| retro
  retro -->|PRs| toolkit
  toolkit -.->|loaded by every session| goals
```

Inside a goal, autopilot runs each task through the same loop and logs it in
`~/.local/state/autopilot/<owner>-<name>/<goal>/`: `progress.md` for the human
reader, `decisions.tsv` (one row per decision on your behalf) and `tasks.tsv`
(one row per finished task, read by `/my:retro`). Improvements noticed outside
a task go to the repository's shared `found.md`. It never asks; it stops on the
conditions in `skills/autopilot/SKILL.md` §3 (done criteria observed, budget
spent, the same failure twice, BLOCKED), has `my:trail-auditor` read the trail,
and writes a final report.

```mermaid
flowchart TD
  branch[Branch] --> impl[Implement with tests]
  impl --> test{Tests and lint}
  test -->|red| impl
  test -->|green| verify{"Verify in the real app<br/>my:verifier"}
  verify -->|FAIL| impl
  verify -->|"PASS, or no verify-&lt;app&gt; skill"| pr[Push and open a PR]
  pr --> review{"my:review<br/>Critical or High?"}
  review -->|"yes: fix and push, at most 2 rounds"| review
  review -->|no| mode{Autonomy mode}
  mode -->|ship| ci{CI green?}
  ci -->|yes| merge[Squash-merge]
  ci -->|red| impl
  mode -->|strict| draft[Leave the draft in the stack]
  merge --> log["Log in progress.md,<br/>tasks.tsv and decisions.tsv"]
  draft --> log
  log --> branch
  log -->|stop condition| audit["my:trail-auditor<br/>reads the trail"]
  audit --> report[Final report]
```

Where each role runs depends on the machine. `orca/profiles/<name>.conf`
picks the harness and model per role.

| Role | Work machine (Claude Code) | Private machine (Antigravity) |
|------|----------------------------|-------------------------------|
| implement | `start-goal` session | `start-goal` session |
| verify, review | Subagents of the goal's session | Subagents from the `my-agents` plugin |
| adversary, audit | Subagents (`my:adversary` for `/my:interrogate`, `my:trail-auditor` for autopilot's final report) | Subagents from the `my-agents` plugin |

Guardrails:

- The outbound guard denies pushes to the default branch and force-pushes
  (except `--force-with-lease` to a branch whose open PR is a draft), and
  keeps strict repositories to draft PRs ([Autonomy modes](#autonomy-modes)).
- A goal's session cannot reach Slack or Notion: `start-goal` denies them in
  the worktree's local settings, and for Antigravity also through a
  PreToolUse hook in the worktree's `.agents/hooks.json`.
- In a repository with a `verify-<app>` skill, start one goal at a time:
  verify runs one app stack, and nothing stops two goals from verifying at
  once.

## Skills

| Skill | Purpose | Output |
|-------|---------|--------|
| `/my:autopilot` | Work toward a goal unattended: small PRs, each verified, AI-reviewed and fixed; merged on green in ship mode, stacked as drafts otherwise | PRs + `~/.local/state/autopilot/` log |
| `/my:review` | Checklist review of specs/plans/code/commits/PRs | `docs/reviews/{type}/` |
| `/my:how` | Explain how part of a codebase works before changing it | answer with file references |
| `/my:why` | Explain why code is the way it is, from the commit and PR record | answer with citations |
| `/my:blast-radius` | Find what a change could break outside its diff, and prove it safe by running code | report |
| `/my:create-verification-skill` | Generate a `verify-<app>` skill that launches an app and drives it like a user | `.claude/skills/verify-<app>/` |
| `/my:maintain-verification-skill` | Check a `verify-<app>` skill and its feature map against the source and the live app, and fix the drift | one PR (repository skill) or a diff (personal skill) |
| `/my:grill` | Interview you one question at a time, each with a recommended answer, until a vague request has no open decision left; does not do the task | settled request, ready as a goal for `/my:autopilot` |
| `/my:architect` | Trace a boundary-crossing change, sketch two designs, compare them on state ownership and canonical paths; writes no code | design + recommendation |
| `/my:babysit` | Take an open PR to merge-ready: base drift, then review threads, then CI; never rebases, force-pushes or merges | report, fix commits, thread replies |
| `/my:interrogate` | Isolated `my:adversary` breakers attack a change in a throwaway worktree; only findings you rerun and reproduce survive | report |
| `/my:correct` | Turn mistakes agents keep repeating in a repository into structural checks (architecture, types, lint, tests) | PR in the target repository |
| `/my:worktree-cleanup` | Audit git and Orca worktrees and remove the merged or abandoned ones after your approval | audit table, removals |
| `/my:eval-skill` | Blind A/B evaluation of a skill, rule or agent change, judged against a hidden rubric and checked against the transcripts | Promote / Revise / Drop |
| `/my:learn` | Capture a toolkit improvement signal to the machine-local journal | `~/.claude/my-toolkit/journal/` |
| `/my:retro` | Cluster signals, propose toolkit edits, open a PR for each approved one | PRs to the toolkit repo (approval-gated) |

`/my:create-verification-skill`,
`/my:maintain-verification-skill`, `/my:grill`, `/my:architect`,
`/my:babysit`, `/my:interrogate`, `/my:correct`, `/my:worktree-cleanup`,
`/my:retro` and `/my:eval-skill` set `disable-model-invocation`:
the model never starts them on its own, so call them by name.
`/my:autopilot` can be started by the model, but only when the user or a
task spec (such as an Orca worker's) names `/my:autopilot` explicitly.
A run started that way gets neither the goal deny rules nor the worktree
marker that `orca/bin/start-goal` sets up, so it works in its own
`<repo>-autopilot-<goal-slug>` worktree; start unattended goals with
`start-goal`.

Language rules (`skills/rules-{go,rails,react,typescript}/`) load
automatically when matching files are read — no invocation needed.

## Agents

| Agent | Role |
|-------|------|
| `my:reviewer` | Runs `/my:review` in an isolated context |
| `my:diff-reviewer` | Plan-blind first pass of a two-pass diff review |
| `my:verifier` | Independent judge: runs the repo's `verify-<app>` skill against a checkout and returns PASS / FAIL / BLOCKED with evidence; never edits code |
| `my:adversary` | Breaker for `/my:interrogate`: runs commands in a throwaway worktree and returns `FINDINGS <n>` with only the bugs a command proved; never edits code |
| `my:trail-auditor` | Read-only audit of an autopilot run's `goal.md`, `decisions.tsv` and `tasks.tsv`: returns `reviewed by` and an `## Attention` section |

## Hooks

| Event | Script | Purpose |
|-------|--------|---------|
| `SessionStart` | `session-start-guard.sh` | Turns on the outbound guard for the session's Bash commands (see [Outbound guard](#outbound-guard)) |
| `PreToolUse` | `outbound-guard.sh` | The outbound guard's check before a call runs (see [Outbound guard](#outbound-guard)), and the leak check of Notion writes |
| `SessionEnd` | `session-end.sh` | Appends a session index for `/my:retro` |
| `UserPromptSubmit` | `prompt-capture.sh` | Queues corrections for `/my:retro` |

These are Claude Code hooks (`hooks/hooks.json`). Antigravity reads the root
`hooks.json` instead, which runs `outbound-guard.sh` through
`antigravity-guard.sh` on `run_command` and on the input `manage_task` sends
to a background command.

### Outbound guard

The guard judges `git` and `gh` where they run, with the arguments,
environment and directory they really get, so variables in their arguments,
`eval`, aliases and `GIT_DIR` do not hide what they do:

- A `gh` shim first on PATH keeps PRs drafts and unmerged in strict
  repositories ([Autonomy modes](#autonomy-modes)), denies adding the
  `human-approved` label, and blocks local paths, review IDs and untracked
  `docs/` paths in PR/issue text, release notes, gists and `gh api` writes,
  reading body files and standard input when the command runs.
- A `git` shim denies `--force` / `-f` / `+refspec`, delete, mirror and
  `--no-verify` pushes, and gives git the guard's hooks (`core.hooksPath`,
  made read-only in `~/.claude/my-toolkit/git-hooks`). Its `pre-push` denies
  what a push really sends to the default branch, a deleted branch, a rewound
  branch unless the push uses `--force-with-lease` and every open PR of the
  branch it updates is a draft (checked with `gh`; denied when that fails),
  and commit messages with the leaks above; its `commit-msg` checks the
  message. The repository's own hooks still run after them.
- The `PreToolUse` hook asks before `git push --tags`, and denies a
  `git push` or `gh` call spelled `git.exe` / `gh.exe` (it skips the shims)
  or sent through Claude Code's PowerShell tool (the shims and the guard's
  hooks are set up for Bash only).

The guard catches an honest agent's mistakes. An agent set on getting around
it can (a script it runs, `sudo`, a program that talks to GitHub itself);
stopping that is left to the server side (rulesets, required checks and the
`human-approved` label).

A denial by a shim or hook exits 1 with `outbound-guard:` and the reason on
stderr. The guard is on in a Claude Code session started after installing:
open a new session after `install.sh` or `git pull` (`/reload-plugins` does
not turn it on). A session where it is
not on gets every `git push` and `gh pr`/`api`/`issue`/`release`/`gist`/
`label` call denied. For Antigravity, `install.sh` puts the shims in place
([Antigravity](#antigravity)).

## Autonomy modes

Every repository is **strict** unless the machine-local
`~/.claude/my-toolkit/autonomy.conf` opts it into **ship** with a line
`ship <owner/name glob>` and GitHub rulesets on its default branch require a
pull request and status checks (`scripts/lib/autonomy.sh <dir>` checks and
records that for 7 days). Strict keeps PRs as drafts for a human to land;
ship lets the agent open normal PRs and merge them once CI is green.
`scripts/lib/autonomy.sh <dir>` prints a checkout's mode. The config stays
off the repository so it never names private repositories.

A repository whose plan has no rulesets (a private repository on GitHub
Free) can be opted in with a separate line instead, naming exactly one
repository (no glob):

```
ship-unprotected <owner/name>
```

It is ship without the ruleset check, and the gh shim stands in for the
required checks: `gh pr merge` runs only when every check on the PR's head
commit passed (success, neutral or skipped) and at least one succeeded, and
is denied when gh cannot show them; a merge through `gh api` is denied. The
shim pins the merge to the head it checked by adding `--match-head-commit
<sha>`, so GitHub refuses it if the head moved since; a different
`--match-head-commit`, `--auto`, a gh alias and `--` are denied there. Pushes to the default branch and force pushes stay
denied as in every mode. A `ship` line never implies `ship-unprotected`. The
guard catches mistakes, not a determined agent: with nothing on the server
side, only this guard stands between the agent and the default branch.

### Setup for `/my:autopilot`

1. Opt repositories into ship mode (skip for strict-only use):

   ```bash
   echo 'ship <your-github-user>/*' >> ~/.claude/my-toolkit/autonomy.conf
   ```

2. Allow the commands an unattended run needs, so it does not stall on a
   permission prompt. Put them in a **local, uncommitted** settings file:
   `~/.claude/settings.local.json` (every repository) or a repository's
   `.claude/settings.local.json` (that repository only). Never put them in a
   committed `.claude/settings.json`: that would let the agent merge PRs for
   everyone who clones the repository.

   ```json
   {
     "permissions": {
       "allow": [
         "Bash(gh pr create *)",
         "Bash(gh pr merge *)",
         "Bash(gh run list *)",
         "Bash(gh run watch *)",
         "Bash(gh run view *)",
         "Bash(git worktree *)"
       ]
     }
   }
   ```

   These allows are safe in strict repositories only because the outbound
   guard still denies merges and non-draft PRs there. With the allows at the
   user level, keep the plugin's hooks enabled.

3. Give the repository a `verify-<app>` skill (`/my:create-verification-skill`)
   on its default branch, so each task can be verified in the real app.
   Without one, autopilot records every task as unverified.

## Rules

`rules/*.md` are working principles that apply in every session. Plugins
cannot ship rules, so `install.sh` links each file into `~/.claude/rules/`,
except the two Antigravity-only files:

- `rules/AGENTS.md` is a copy of `principles.md` (a test compares them; a
  symlink would be checked out as a one-line file on Windows). Antigravity
  loads a plugin's `rules/AGENTS.md` as an always-on rule. The principles themselves
  carry no frontmatter, because Claude Code stops loading a rule whose
  frontmatter has no `paths`.
- `rules/antigravity.md` tells Antigravity how to read the Claude Code terms in
  the skills (`${CLAUDE_SKILL_DIR}`, `$ARGUMENTS`, tool names, agent launches).

## Installation

```bash
git clone https://github.com/naoking158/custom-slash-command.git
cd custom-slash-command
./scripts/install.sh
```

The installer creates these symlinks and cleans up symlinks from the old
(pre-plugin) layout:

| Path | State |
|------|-------|
| `~/.claude/skills/my` → `<repo>` | created (skills-directory plugin, referenced in place — repo edits apply live) |
| `~/.gemini/config/plugins/my` → `<repo>` | created (Antigravity plugin, referenced in place) |
| `~/.gemini/config/plugins/my-agents` → `<repo>/antigravity-agents` | created (the agents as Antigravity subagents) |
| `~/.gemini/antigravity-cli/settings.json` | when Antigravity is present, the allow rules of `orca/settings/agy.permissions.json` added to `permissions.allow` (see [Antigravity](#antigravity)) |
| `~/.gemini/antigravity-cli/bin/{git,gh}` → `<repo>/scripts/hooks/shims/{git,gh}` | when Antigravity is present: the outbound guard's shims, with `~/.claude/my-toolkit/git-hooks` |
| `~/.claude/rules/<f>.md` → `<repo>/rules/<f>.md` | created, one per rules file except `AGENTS.md` and `antigravity.md` |
| `~/.prompts`, `~/.claude/commands`, `~/.claude/agents` | removed if they point into this repo (legacy layout) |

Restart Claude Code and start a new Antigravity conversation after
installing (`/reload-plugins` loads the skills but does not turn on the
outbound guard, which a new session does). After `git pull`, run `install.sh` again: a
new link or rule takes effect only then. Verify with
`./scripts/install.sh --check`; remove with `--uninstall`. The installer
never overwrites real files or foreign symlinks (`--force` retargets a stray
symlink).

### Windows

Claude Code on Windows runs the plugin's hooks in Git Bash and falls back to
PowerShell without it, which cannot run these bash hooks, so these are
required:

- [Git for Windows](https://gitforwindows.org/) (Git Bash), and `jq` on its
  PATH (`winget install Git.Git` and `winget install jqlang.jq`, then open a
  new terminal).

Install from PowerShell (or run `./scripts/install.sh` from Git Bash; the
arguments are the same):

```powershell
git clone https://github.com/naoking158/custom-slash-command.git
cd custom-slash-command
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\install.ps1
```

`install.ps1` finds Git Bash (`CLAUDE_CODE_GIT_BASH_PATH`, the Git for Windows
of the `git` on PATH, then the usual install folders), warns when `jq` is
missing, and runs `install.sh` with it. `-ExecutionPolicy Bypass` is needed
because Windows does not run scripts by default.

- **Line endings.** `.gitattributes` keeps every text file LF, so a clone
  works with Git for Windows' default `core.autocrlf=true`. A checkout made
  before `.gitattributes` came in may have CRLF scripts that bash cannot run
  (`$'\r': command not found`); `install.ps1` stops on that. Clone again.
- **Symlinks.** With Developer Mode turned on in the Windows settings (or Git
  Bash run as administrator), the installer makes native Windows symlinks, as
  on macOS. Without either, it falls back and says so (`NOTE`): the plugin
  directories become NTFS junctions, which need no permission and follow the
  repository like a symlink; the rules files become copies, recorded in
  `~/.claude/my-toolkit/install-copies`. Run the installer again after
  `git pull` to refresh the copies; `--check` reports an outdated one as
  `STALE`, and a copy you edited is never overwritten or removed. The
  Antigravity shims have no fallback and still need Developer Mode. Git
  Bash's plain `ln -s` would copy the whole repository instead, which would
  not follow `git pull`, so the installer never uses it.

The outbound guard runs on x64 Windows (`bin/my-toolkit-windows-amd64.exe`);
CI checks the install and the guard on windows-latest with
`tests/windows/smoke.sh` (with symlinks, and again with
`MY_TOOLKIT_NO_SYMLINKS=1` for the junction and copies), and `install.ps1`
from Windows PowerShell and PowerShell 7, on a checkout made with
`core.autocrlf=true`. ARM64 Windows is not supported: without its binary
the guard denies every call that looks outbound. Claude Code turns on its
PowerShell tool by default on Windows with Git Bash for claude.ai and Console
accounts; the guard denies a `git push` or `gh` call sent through it, so run
them in the Bash tool. A `git.exe` or `gh.exe` that another program (node, a
script) starts does not go through the shims; git still runs the guard's
hooks for it unless told `--no-verify`.

Under WSL, run `./scripts/install.sh` in the WSL shell: it is Linux there
(the Linux binary, `ln -s`, no fallbacks), and CI's ubuntu-latest job covers
that path. It installs into the WSL home, which Claude Code started from
Windows does not read, so run Claude Code inside WSL as well. Clone into the
WSL file system (`~/...`) rather than under `/mnt/c`, so the scripts keep
their Linux permissions.

## Antigravity

The repository is also an Antigravity plugin: `.antigravity-plugin/plugin.json`
names it `my`, so the skills keep their `my:<skill>` names. `install.sh` links
it into `~/.gemini/config/plugins/`.

| Part | In Antigravity |
|------|----------------|
| Skills | Load from `skills/`; `rules/antigravity.md` maps the Claude Code terms |
| `rules/principles.md` | Always on, through `rules/AGENTS.md` |
| Outbound guard | The shims in `~/.gemini/antigravity-cli/bin`, which Antigravity puts first on its commands' PATH, and the git hooks they give git. Root `hooks.json` → `antigravity-guard.sh` runs the check before a call on `run_command` and on the input `manage_task` sends to a background command; without both shims and the read rules below it denies every command that looks outbound. The guard's `ask` becomes `force_ask`; the Notion write check is not wired |
| Agents | `agents/` keeps Claude Code tool names and stays hidden from Antigravity (`mainAgent: false`, `subagent: false`). `antigravity-agents/` (installed as the `my-agents` plugin) offers each one as an Antigravity subagent of the same name with Antigravity tool names, whose instructions are the `agents/` file; a step that launches an agent starts it with `invoke_subagent`. When the subagent cannot start, the step runs in the same conversation with the result marked `非隔離`, and diff-reviewer's plan-blind first pass is skipped |
| `/my:autopilot` | Runs on Antigravity, started by `start-goal` with an `antigravity` implement line |
| `/my:retro --deep` | `skills/retro/scripts/transcript-digest.sh` reads Antigravity transcripts as well as Claude Code ones |
| `/my:eval-skill` | Runs its variants with `agy -p --settings <allow rules>` in homes made by `scripts/lib/agy-home.sh` |
| Personal skills | Written to `~/.agents/skills/`, which Antigravity loads (it does not load `.claude/skills/`) |
| `SessionEnd` / `UserPromptSubmit` capture | Root `hooks.json` → `antigravity-stop.sh` on `Stop`: it indexes the conversation on its first turn and passes each new input to `prompt-capture.sh` |

Approvals. Antigravity asks before a command it cannot run inside its
terminal sandbox and before writing outside the workspace, which stops
unattended work. `install.sh` adds narrow allow rules for ordinary commands
(git, gh queries, draft PRs, test runners, read-only commands), for
autopilot's state directory and agy's own conversation folders, for reading
this repository and `~/.claude/my-toolkit` (the sandbox's shell skips a shim
it cannot read and runs the real git or gh), and on a nix machine for reading
the nix store (the sandbox's shell lives there; without it every command
leaves the sandbox). A hook's `allow` does not approve anything
in Antigravity, so these are settings rules. The outbound guard's deny and
`force_ask` still win over them, and commands outside the rules go to
Antigravity's own check.

Models. `orca/profiles/private.conf` gives the Antigravity models:
gemini-4-neon-medium for implementing and checking, gemini-4-hydrogen-high
for research and simple tasks (`scout`), and gemini-4-carbon-medium for a spot
consultation on a hard task (`consult`).

These were checked with agy 1.5.18 by running it.
`scripts/agy-smoke/run.sh` runs every skill once with `agy -p` against a
throwaway repository and lists the ones that stop, are denied a tool, or act
on Claude Code terms. To check the installation:

```bash
agy plugin validate ~/.gemini/config/plugins/my
agy plugin list        # my should be enabled, with my:* skills
```

## Orca

`orca/` runs roles in their own context through [Orca](https://orca.dev)
orchestration workers. Nothing here is needed without an `orca` command.
When `orca` is on PATH, `install.sh` and `--check` confirm that
`orca/bin/doctor` is executable and that a profile is selected, and fail
otherwise.

- `orca/bin/doctor`: run from an Orca terminal; checks that Orca is reachable
  and that the outbound guard is in effect for Claude Code and, when it is
  installed, Antigravity. In a throwaway repository with the shims and hooks
  a session gets, a push to a work branch must land, and a push to `main`, a
  commit message and a PR body citing `docs/reviews/` must be denied. A
  failure names what is missing (the binary, a shim, the hooks, or
  `install.sh` not run for Antigravity). It checks the scripts of the
  checkout it runs from, not whether Claude Code has the plugin enabled.
- `orca/bin/start-goal [--name <name>] [--profile <profile>] <repo> "<goal>"`: creates an Orca
  worktree of `<repo>` from origin's default branch, adds the deny rules of
  `orca/settings/goal.deny.json` to its `.claude/settings.local.json` (the
  Slack and Notion MCP servers it names, and `orca slack`), marks it as the
  goal's worktree for autopilot, and then launches `/my:autopilot <goal>` there
  with the profile's `implement` agent and model. The `implement` harness is
  `claude` or `antigravity`; for Antigravity it also registers
  `scripts/hooks/antigravity-goal-deny.sh`, which applies the same deny rules,
  in the worktree's `.agents/hooks.json`. `--profile` picks the profile for
  this goal only. Run one per goal to
  work on several goals at once. Start at most one goal at a time in a
  repository with a `verify-<app>` skill: verify runs one app stack, and
  nothing stops two goals from verifying at once. `<repo>` must be registered
  in Orca (`orca repo add --path <repo>`). Exit codes: 0 launched and the
  prompt started a turn, 2 configuration error, 3 Orca unusable or no turn
  seen to start. In that last exit-3 case the worktree and session are kept,
  and stderr names the terminal handle and the command that sends the
  prompt by hand; in the others a worktree already made is removed.
- `orca/profiles/<name>.conf`: the harness and model per role, one
  `<role> <harness> <model>` line each. start-goal reads the `implement`
  line; the agents run as subagents of the goal's session and use its model,
  so the other lines record the intended model for each role. The values for
  each machine are in `orca/profiles/work.conf` and
  `orca/profiles/private.conf`; read the comments in each file before relying
  on a model choice.
- A profile must be selected on any machine with `orca` on PATH: set
  `MY_ORCA_PROFILE`, or write a `profile <name>` line in
  `~/.claude/my-toolkit/orca.conf` (`profile work` on the work machine,
  `profile private` on the private one). Without one, start-goal cannot pick
  the harness and model of a goal; `install.sh --check` reports it.

## Usage

### Review

```bash
/my:review spec:20260705-user-auth      # → docs/reviews/specs/20260705-user-auth.md
/my:review be:plan:20260705-user-auth   # → docs/reviews/plans/20260705-user-auth--be.md
/my:review code:20260705-user-auth      # reviews the diff for that work
/my:review commit:abc1234
/my:review pr:current
/my:review code:20260705-user-auth --no-screen   # markdown only
```

Perspectives: `fe:` `be:` `security:` `perf:` `doc:` `maint:`.
Severity scale (toolkit-wide): **Critical / High / Medium / Low**; only
Critical/High gate the assessment. Assessment is PASS or NEEDS_REVISION.

**Diff targets** (`code:` / `commit:` / `pr:`) additionally produce
`{id}.html` — a self-contained review screen you open with `file://` — and
`{id}.json`, the data both it and the report are generated from. The screen
shows the diff grouped by intent in risk order, with an explanation per group;
you approve group by group, triage each finding as 採用 / 却下, comment on any
line, and then generate one Markdown to paste back into the session that wrote
the code. Approval state lives in `localStorage` and is discarded when the
diff changes.

When the target has something to be deferential to — a plan, a spec, a commit
message, a PR body — the review runs **two passes**: a subagent reviews the
diff blind to all of it, then the main pass reconciles those findings against
the plan. A first-pass finding can be downgraded or marked as intentional, but
never dropped; that is machine-checked. Without such context there is nothing
to defer to, so it runs a single pass.

`--no-screen` restores the markdown-only behavior. Doc targets are unchanged.
`{id}.html` and `{id}.json` are gitignored as regenerable build artifacts.

### Improvement loop (learn / retro)

The toolkit improves itself through a capture-then-promote loop. Capture is
cheap and automatic; promotion is deliberate and approval-gated.

**Division of labor with native features** — project knowledge (facts about
the codebase you're working in) belongs to Claude Code's native auto memory;
`/insights` covers monthly workflow retrospectives. This loop handles the one
thing native features don't: **evidence that this toolkit's own assets should
change**, promoted into real edits of this repo.

```
[hooks]      SessionEnd → session index; UserPromptSubmit → correction queue
[/my:learn]  explicit capture: "this my:* asset misbehaved / is missing X"
[/my:retro]  cluster → classify (skill edit / rule / new skill / hook /
             CLAUDE.md) → propose diffs → open a PR per approved one →
             archive promoted signals, prune stale ones
```

```bash
/my:learn --category mistake --target skills/review "Medium の指摘を落とした"
/my:retro                 # cluster + propose + PRs (with approval)
/my:retro --dry-run       # report only: fetches origin, moves no checkout
/my:retro --deep          # also mine transcripts before their ~30-day expiry
```

`/my:retro` also reports autopilot metrics for the last 28 days (review rounds per change, verify outcomes, human pushback on `auto/` PRs, reverts of `auto/` PRs), counted by `skills/retro/scripts/autopilot-metrics.sh`.

All captured data is machine-local under `~/.claude/my-toolkit/` (journal
entries, `sessions.jsonl`, `corrections.jsonl`) and never enters a project
tree. `/my:retro` resolves the toolkit repo via `$CLAUDE_TOOLKIT_REPO`,
plugin env vars, or the `~/.claude/skills/my` symlink — never the current
directory. Text promoted into the repo passes `redact.sh` first.

## Repository structure

```
custom-slash-command/
├── .claude-plugin/plugin.json     # plugin manifest (namespace "my")
├── .antigravity-plugin/plugin.json # Antigravity plugin manifest (name "my")
├── skills/                        # one directory per skill (SKILL.md + assets)
│   ├── review/                    # + template.md, checklists/, review-json.md,
│   │                              #   scripts/ (diff-hunks, build-screen, render-report),
│   │                              #   assets/review-screen.html
│   ├── autopilot/                 # + goal-template.md, scripts/ (log-decision, log-task)
│   ├── how/  why/  blast-radius/
│   ├── grill/  architect/         # before a change
│   ├── babysit/  interrogate/     # after a change; babysit + references/bot-triage.md
│   ├── create-verification-skill/ # + references/
│   ├── maintain-verification-skill/  correct/  worktree-cleanup/  eval-skill/
│   ├── learn/
│   ├── retro/                     # + scripts/redact.sh, redact.denylist
│   └── rules-{go,rails,react,typescript}/          # SKILL.md index + references/
├── agents/                        # reviewer, diff-reviewer, verifier, adversary, trail-auditor
├── rules/                         # working principles, linked into ~/.claude/rules/;
│                                  #   AGENTS.md, antigravity.md for Antigravity only
├── hooks/hooks.json               # SessionStart and PreToolUse guard, SessionEnd index, UserPromptSubmit capture
├── hooks.json                     # Antigravity: PreToolUse guard on run_command and manage_task
├── orca/                          # bin/doctor, bin/start-goal, lib/profile.sh, profiles/ (work, private), settings/goal.deny.json
├── scripts/                       # install.sh, install.ps1, lib/, hooks/
└── tests/                         # bats: hooks / install / orca / redact / review-screen / toolkit
```

Design rules the repo follows:

- **One source of truth per skill**: all behavior lives in the skill's
  `SKILL.md`; agents are thin shells that preload the skill and define the
  return contract; templates/checklists sit next to their skill.
- **Naming**: outputs are `YYYYMMDD-{kebab-case-identifier}.md`; placeholders
  are single-brace `{id}`.
- Forked skills (review) never ask questions and record assumptions instead.
- Third-party content keeps its license notice in `THIRD_PARTY_NOTICES.md`.

## Development

The tests come in two parts. The bats suites under `tests/` test the scripts and hooks as processes. The Go tests in `internal/outboundguard/` test the outbound guard's rules: each case runs a command in bash with the shims and git hooks on, against a bare repository and a stub `gh`; bats alone does not check them. The tools (bats, Go, shellcheck) are pinned in `mise.toml`. No test reaches the real `gh`: `tests/no-gh/gh` fails every call a test did not stub.

```bash
tests/all-parallel.sh       # every test once: bats suites in parallel and go test at the same time
tests/run.sh                # the CI gate: bats under the bash on PATH and under /bin/bash, then go test
tests/parallel.sh [FILE]... # bats suites only, in parallel (default: tests/)
go test ./...               # Go tests only
mise run lint               # scripts/lint.sh: shellcheck, go vet, gofmt, and a check that bin/ is built from the source
./scripts/install.sh --check
```

`tests/all-parallel.sh` is for iterating; it uses only the bash on PATH. Run `tests/run.sh` (or `mise run test`) before a pull request: macOS hooks run under `/bin/bash` 3.2, and only that script runs the bats suites under it. After changing `cmd/` or `internal/`, rebuild the committed binaries with `scripts/build-bin.sh`.

On Windows, `mise run test`, `mise run test:parallel` and `mise run lint` work from PowerShell and Git Bash: they run the scripts in the bash of Git for Windows. bats has no Windows build, so `tests/run.sh` runs the suites with `tests/parallel.sh` there. The tests make symlinks, so turn on Developer Mode.

## License

MIT
