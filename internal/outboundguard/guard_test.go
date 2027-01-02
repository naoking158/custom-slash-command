package outboundguard

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Tests for the outbound guard as a session runs it. Each command is first
// judged by the PreToolUse hook (Run); unless it is denied there, it then
// runs in bash with the session's environment: the gh and git shims first on
// PATH and the guard's git hooks set, a stub gh after them that only records
// its call, and a bare repository standing in for GitHub. The verdict is
// deny when the hook denied the call or a shim or git hook logged a denial
// while it ran, ask when the hook asked, and allow otherwise.
//
// Contract under test:
//   - PRs are created as drafts only and never marked ready.
//   - git push never deletes or targets the default branch, and rewinds only
//     a branch whose open PR is a draft, with --force-with-lease.
//   - Outbound text never cites review IDs, local absolute paths, or untracked docs/.
//   - Allowed commands run as they would without the guard.

var (
	setupOnce sync.Once
	setupDir  string
	setupErr  error
)

// toolkit is a copy of the parts of this repository a session runs (the
// shims, guard-env.sh and the binary built from this package), made once
// per test binary.
func toolkit(t *testing.T) string {
	setup(t)
	return join(setupDir, "toolkit")
}

// template is the repository every test copies: main with an empty commit and
// a commit adding docs/log/tracked.md, and feature/x checked out, both pushed
// to the bare repository ../remote.git and tracking it, then each one empty
// commit ahead of it; origin is
// git@github.com:me/template.git, which the test's git config sends to that
// bare repository.
func template(t *testing.T) string {
	setup(t)
	return join(setupDir, "repo")
}

func setup(t *testing.T) {
	setupOnce.Do(func() {
		dir, err := os.MkdirTemp("", "guard-template")
		if err == nil {
			dir, err = filepath.EvalSymlinks(dir)
		}
		if err != nil {
			setupErr = err
			return
		}
		setupDir = filepath.ToSlash(dir)
		dir = setupDir
		if setupErr = buildToolkit(join(dir, "toolkit")); setupErr != nil {
			return
		}
		repo, remote := join(dir, "repo"), join(dir, "remote.git")
		steps := [][]string{
			{"init", "-q", "--bare", "-b", "main", remote},
			{"init", "-q", "--template=", "-b", "main", repo},
			{"-C", repo, "commit", "-q", "--allow-empty", "-m", "init"},
		}
		for _, s := range steps {
			if setupErr = gitRun(s...); setupErr != nil {
				return
			}
		}
		if setupErr = os.MkdirAll(join(repo, "docs/log"), 0o755); setupErr != nil {
			return
		}
		if setupErr = os.WriteFile(join(repo, "docs/log/tracked.md"), []byte("x\n"), 0o644); setupErr != nil {
			return
		}
		for _, s := range [][]string{
			{"-C", repo, "add", "docs/log/tracked.md"},
			{"-C", repo, "commit", "-q", "-m", "docs"},
			{"-C", repo, "remote", "add", "origin", remote},
			{"-C", repo, "push", "-q", "-u", "origin", "main"},
			{"-C", repo, "checkout", "-q", "-b", "feature/x"},
			{"-C", repo, "push", "-q", "-u", "origin", "feature/x"},
			{"-C", repo, "commit", "-q", "--allow-empty", "-m", "feature work"},
			{"-C", repo, "checkout", "-q", "main"},
			{"-C", repo, "commit", "-q", "--allow-empty", "-m", "main work"},
			{"-C", repo, "checkout", "-q", "feature/x"},
			{"-C", repo, "remote", "set-url", "origin", "git@github.com:me/template.git"},
		} {
			if setupErr = gitRun(s...); setupErr != nil {
				return
			}
		}
	})
	if setupErr != nil {
		t.Fatalf("test setup: %v", setupErr)
	}
}

// buildToolkit lays out dir as this repository: scripts/hooks with the shims
// and guard-env.sh, and bin/ with the binary for this machine.
func buildToolkit(dir string) error {
	src, err := filepath.Abs("../..")
	if err != nil {
		return err
	}
	hooks := join(dir, "scripts", "hooks")
	if err := os.MkdirAll(hooks, 0o755); err != nil {
		return err
	}
	for _, f := range []string{"shims", "guard-env.sh"} {
		if err := exec.Command("cp", "-R", join(src, "scripts/hooks", f), hooks).Run(); err != nil {
			return err
		}
	}
	arch := runtime.GOARCH
	out := join(dir, "bin", ExeName("my-toolkit-"+runtime.GOOS+"-"+arch))
	cmd := exec.Command("go", "build", "-o", out, "./cmd/my-toolkit")
	cmd.Dir = src
	if b, err := cmd.CombinedOutput(); err != nil {
		return &gitError{[]string{"go build"}, string(b), err}
	}
	return nil
}

func gitRun(args ...string) error {
	cmd := exec.Command("git", args...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		return &gitError{args, string(out), err}
	}
	return nil
}

type gitError struct {
	args []string
	out  string
	err  error
}

func (e *gitError) Error() string {
	return "git " + strings.Join(e.args, " ") + ": " + e.err.Error() + ": " + e.out
}

func TestMain(m *testing.M) {
	clearInheritedEnv()
	code := m.Run()
	if setupDir != "" {
		_ = filepath.WalkDir(setupDir, func(p string, d fs.DirEntry, err error) error {
			if err == nil {
				_ = os.Chmod(p, 0o755)
			}
			return nil
		})
		_ = os.RemoveAll(setupDir)
	}
	os.Exit(code)
}

// clearInheritedEnv removes what the tests would otherwise take from the
// shell that started them, as tests/test_env.bash does for the bats tests:
// the GIT_*, GH_*, MY_*, CLAUDE_*, ORCA_* and AGY_* variables, and every PATH
// entry holding the guard's git or gh shim. It puts tests/no-gh first, so that
// a gh without a stub in front of it fails instead of reaching GitHub.
func clearInheritedEnv() {
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		for _, p := range []string{"GIT_", "GH_", "MY_", "CLAUDE_", "ORCA_", "AGY_"} {
			if strings.HasPrefix(k, p) {
				os.Unsetenv(k)
			}
		}
	}
	noGh, err := filepath.Abs("../../tests/no-gh")
	if err != nil {
		panic(err)
	}
	kept := []string{noGh}
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		if !isShim(join(d, "git"), "git") && !isShim(join(d, "gh"), "gh") {
			kept = append(kept, d)
		}
	}
	os.Setenv("PATH", strings.Join(kept, string(os.PathListSeparator)))
}

// shellPath is p as it stands in bash's PATH, where the colon of C:/x would
// end the entry: /c/x on Windows, p elsewhere.
func shellPath(p string) string {
	if v := filepath.VolumeName(p); len(v) == 2 {
		return "/" + strings.ToLower(v[:1]) + filepath.ToSlash(p[2:])
	}
	return p
}

// join is filepath.Join with forward slashes, which bash, git and the git
// config take on every system: a backslash is an escape in all three.
func join(elem ...string) string { return filepath.ToSlash(filepath.Join(elem...)) }

func copyTree(src, dst string) error {
	return exec.Command("cp", "-R", src, dst).Run()
}

// fx is one test's fixture: REPO is its copy of the template at TMP/repo,
// with the bare repository at TMP/remote.git; TMP holds the files the test
// writes. The autonomy config is absent until a test writes it, and the
// ship-ready record of me/app is fresh.
type fx struct {
	t                *testing.T
	tmp, repo, wt    string
	env              Env
	out, lastCommand string
	verdict          string
	n                int
	extraEnv         []string
}

func newFx(t *testing.T) *fx {
	t.Helper()
	t.Parallel()
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tmp = filepath.ToSlash(tmp)
	f := &fx{t: t, tmp: tmp, repo: join(tmp, "repo")}
	if err := copyTree(template(t), f.repo); err != nil {
		t.Fatal(err)
	}
	if err := copyTree(join(filepath.Dir(template(t)), "remote.git"), join(tmp, "remote.git")); err != nil {
		t.Fatal(err)
	}
	home := os.Getenv("HOME")
	f.env = Env{
		Home:         &home,
		AutonomyConf: join(tmp, "autonomy.conf"),
		ToolkitData:  join(tmp, "data"),
		LibDir:       "/toolkit/scripts/lib",
		Now:          time.Now().Unix(),
	}
	f.write("data/ship-ready/me__app", strconv.FormatInt(f.env.Now, 10)+"\n")
	f.write("session.env", "MY_GUARD_HOOKS=/toolkit/scripts/hooks; . \"$MY_GUARD_HOOKS/guard-env.sh\"\n")
	if err := RecordSession(f.env, "test-session", join(tmp, "session.env")); err != nil {
		t.Fatal(err)
	}
	remote := join(tmp, "remote.git")
	var cfg strings.Builder
	cfg.WriteString("[user]\n\tname = t\n\temail = t@example.com\n[init]\n\tdefaultBranch = main\n")
	cfg.WriteString("[url \"" + remote + "\"]\n")
	for _, slug := range []string{"me/template", "me/app", "work/app"} {
		cfg.WriteString("\tpushInsteadOf = git@github.com:" + slug + ".git\n\tpushInsteadOf = https://github.com/" + slug + ".git\n")
	}
	f.write("gitconfig", cfg.String())
	f.write("stub/gh", "#!/bin/sh\nprintf '%s\\n' \"$*\" >>\""+tmp+"/gh.log\"\n"+
		"if [ \"$1 $2\" = \"pr list\" ]; then [ -e \""+tmp+"/gh.fail\" ] && exit 1; cat \""+tmp+"/prs.json\" 2>/dev/null || echo '[]'; exit 0; fi\n"+
		"if [ \"$1 $2\" = \"pr view\" ]; then [ -e \""+tmp+"/gh.fail\" ] && exit 1; cat \""+tmp+"/checks.json\" 2>/dev/null || echo '{}'; exit 0; fi\n"+
		"cat >>\""+tmp+"/gh.stdin\" 2>/dev/null || true\n")
	f.write("stub/sudo", "#!/bin/sh\necho 'sudo is not run in the tests' >&2\nexit 1\n")
	for _, s := range []string{"stub/gh", "stub/sudo"} {
		if err := os.Chmod(join(tmp, s), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := EnsureHooksDir(f.env, join(toolkit(t), "bin", ExeName("my-toolkit-"+runtime.GOOS+"-"+runtime.GOARCH))); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = filepath.WalkDir(f.env.ToolkitData, func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				_ = os.Chmod(p, 0o755)
			}
			return nil
		})
	})
	return f
}

// write puts content in name, relative to TMP unless absolute.
func (f *fx) write(name, content string) {
	f.t.Helper()
	if !filepath.IsAbs(name) {
		name = join(f.tmp, name)
	}
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fx) git(args ...string) {
	f.t.Helper()
	if err := gitRun(args...); err != nil {
		f.t.Fatal(err)
	}
}

// shipRepo opts REPO into ship mode as me/app.
func (f *fx) shipRepo() {
	f.git("-C", f.repo, "remote", "set-url", "origin", "git@github.com:me/app.git")
	f.write("autonomy.conf", "ship me/*\n")
}

// unprotectedRepo opts REPO into ship mode as work/app with a
// ship-unprotected line; work/app has no ship-ready record.
func (f *fx) unprotectedRepo() {
	f.git("-C", f.repo, "remote", "set-url", "origin", "git@github.com:work/app.git")
	f.write("autonomy.conf", "ship-unprotected work/app\n")
}

// checks makes the stub gh answer gh pr view with a PR whose head has the
// given statusCheckRollup.
func (f *fx) checks(rollup string) {
	f.write("checks.json", `{"headRefOid":"`+headSHA+`","statusCheckRollup":`+rollup+`}`)
}

const (
	headSHA      = "0123456789abcdef0123456789abcdef01234567"
	checkPassed  = `{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"SUCCESS"}`
	checkSkipped = `{"__typename":"CheckRun","name":"windows","status":"COMPLETED","conclusion":"SKIPPED"}`
	checkFailed  = `{"__typename":"CheckRun","name":"lint","status":"COMPLETED","conclusion":"FAILURE"}`
	checkRunning = `{"__typename":"CheckRun","name":"test","status":"IN_PROGRESS","conclusion":""}`
	statusPassed = `{"__typename":"StatusContext","context":"ci/x","state":"SUCCESS"}`
	statusWaits  = `{"__typename":"StatusContext","context":"ci/x","state":"PENDING"}`
)

// mainAndWorktree puts REPO on main and adds WT, a worktree on feature/x.
func (f *fx) mainAndWorktree() {
	f.git("-C", f.repo, "checkout", "-q", "main")
	f.wt = join(f.tmp, "wt")
	f.git("-C", f.repo, "worktree", "add", "-q", f.wt, "feature/x")
}

// prs makes `gh pr list` answer with the open pull requests given as
// "<owner/name>:<head branch>:draft|ready", whatever it is asked.
func (f *fx) prs(list ...string) {
	var out []map[string]any
	for _, p := range list {
		parts := strings.Split(p, ":")
		out = append(out, map[string]any{"isDraft": parts[2] == "draft", "headRefName": parts[1],
			"headRepository": map[string]any{"nameWithOwner": parts[0]}})
	}
	data, err := json.Marshal(out)
	if err != nil {
		f.t.Fatal(err)
	}
	f.write("prs.json", string(data))
}

// rewound moves REPO's feature/x off what the remote has, as a rebase does.
func (f *fx) rewound() {
	f.n++
	f.git("-C", f.repo, "reset", "-q", "--hard", "origin/feature/x~1")
	f.git("-C", f.repo, "commit", "-q", "--allow-empty", "-m", "rebased work "+strconv.Itoa(f.n))
}

// newRepo makes a repository at TMP/name on main with origin url.
func (f *fx) newRepo(name, url string) string {
	dir := join(f.tmp, name)
	f.git("init", "-q", "-b", "main", dir)
	f.git("-C", dir, "remote", "add", "origin", url)
	return dir
}

func (f *fx) runPayload(p map[string]any) {
	data, err := json.Marshal(p)
	if err != nil {
		f.t.Fatal(err)
	}
	f.out = Run(data, f.env)
	f.verdict = decisionOf(f.t, f.out)
}

func decisionOf(t *testing.T, out string) string {
	var v struct {
		H struct {
			D string `json:"permissionDecision"`
		} `json:"hookSpecificOutput"`
	}
	if out == "" {
		return ""
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("output is not JSON: %q", out)
	}
	return v.H.D
}

// in judges a Bash call of command whose session cwd is dir, then runs it
// there unless the hook denied it.
func (f *fx) in(dir, command string) *fx {
	f.t.Helper()
	f.lastCommand = command
	f.runPayload(map[string]any{"tool_name": "Bash", "cwd": dir, "session_id": "test-session",
		"tool_input": map[string]any{"command": command}})
	if f.verdict == "deny" {
		return f
	}
	f.stage()
	logFile := join(f.env.ToolkitData, "outbound-guard.log")
	before, _ := os.ReadFile(logFile)
	f.exec(dir, command)
	after, _ := os.ReadFile(logFile)
	if denied := strings.TrimPrefix(string(after), string(before)); denied != "" {
		f.verdict, f.out = "deny", f.out+denied
	}
	return f
}

// stage adds a new file to REPO's index, so that a commit the command makes
// has something to commit.
func (f *fx) stage() {
	f.n++
	name := "staged-" + strconv.Itoa(f.n) + ".txt"
	if err := os.WriteFile(join(f.repo, name), []byte(name+"\n"), 0o644); err != nil {
		return
	}
	_ = gitRun("-C", f.repo, "add", name)
}

// exec runs command in bash in dir with the session's environment.
func (f *fx) exec(dir, command string) {
	f.t.Helper()
	tk := toolkit(f.t)
	env := []string{
		"HOME=" + *f.env.Home,
		"PATH=" + join(f.tmp, "stub") + string(os.PathListSeparator) + os.Getenv("PATH"),
		"MY_GUARD_HOOKS=" + shellPath(join(tk, "scripts", "hooks")),
		"MY_GUARD_GIT_HOOKS=" + HooksDir(f.env),
		"MY_AUTONOMY_CONF=" + f.env.AutonomyConf,
		"MY_TOOLKIT_DATA=" + f.env.ToolkitData,
		"GIT_CONFIG_GLOBAL=" + join(f.tmp, "gitconfig"),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_SSH_COMMAND=false",
		"GIT_ALLOW_PROTOCOL=file",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_EDITOR=true",
		"TMPDIR=" + f.tmp,
	}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if k == "LANG" || k == "LC_ALL" || k == "USER" || k == "LOGNAME" {
			env = append(env, kv)
		}
	}
	env = append(env, f.extraEnv...)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "-c", `. "$MY_GUARD_HOOKS/guard-env.sh"`+"\n"+command)
	cmd.Dir = dir
	if _, err := os.Stat(dir); err != nil {
		cmd.Dir = "/"
	}
	cmd.Env = env
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	_ = cmd.Run()
	f.t.Logf("ran %q:\n%s", command, out.String())
	if ctx.Err() != nil {
		f.t.Fatalf("command %q did not finish: %s", command, out.String())
	}
}

// guard judges a Bash call of command run from REPO.
func (f *fx) guard(command string) *fx { return f.in(f.repo, command) }

func (f *fx) want(kind string) {
	f.t.Helper()
	if f.verdict != kind {
		f.t.Errorf("command %q: want %s, got %q (output %q)", f.lastCommand, kind, f.verdict, f.out)
	}
}

func (f *fx) deny() { f.t.Helper(); f.want("deny") }
func (f *fx) ask()  { f.t.Helper(); f.want("ask") }

func (f *fx) allow() { f.t.Helper(); f.want("") }

var guardTests = []struct {
	name string
	body func(f *fx)
}{
	// --- PR state ---------------------------------------------------------------
	{"gh pr create without --draft is denied", func(f *fx) {
		f.guard(`gh pr create --title t --body b`).deny()
	}},
	{"gh pr create --draft is allowed", func(f *fx) {
		f.guard(`gh pr create --draft --title t --body b`).allow()
	}},
	{"gh pr create -d is allowed", func(f *fx) {
		f.guard(`gh pr create -d --title t --body b`).allow()
	}},
	{"gh pr create --draft=false is denied", func(f *fx) {
		f.guard(`gh pr create --draft=false --title t --body b`).deny()
		f.guard(`gh pr create -d=false --title t --body b`).deny()
		f.guard(`gh pr create --draft=FALSE --title t --body b`).deny()
		f.guard(`gh pr create -d --draft=0 --title t --body b`).deny()
		f.guard(`gh pr create --draft=false -d --title t --body b`).deny()
	}},
	{"gh pr create -d bundled with other short options is a draft", func(f *fx) {
		f.guard(`gh pr create -fd --title t`).allow()
	}},
	{"gh pr ready is denied", func(f *fx) {
		f.guard(`gh pr ready 12`).deny()
	}},
	{"gh api markPullRequestReadyForReview is denied", func(f *fx) {
		f.guard(`gh api graphql -f query="mutation { markPullRequestReadyForReview(input:{pullRequestId:\"x\"}) { clientMutationId } }"`).deny()
	}},
	{"read-only gh pr commands pass", func(f *fx) {
		f.guard(`gh pr view 12 --json isDraft`).allow()
	}},
	{"a read-only API query for the ready-for-review event passes", func(f *fx) {
		f.guard(`gh api graphql -f query='{ repository(owner:"o",name:"r") { pullRequest(number:1) { timelineItems(itemTypes:[READY_FOR_REVIEW_EVENT], first:5) { nodes { __typename } } } } }'`).allow()
	}},

	// --- git push ---------------------------------------------------------------
	{"push of a feature branch is allowed", func(f *fx) {
		f.guard(`git push -u origin feature/x`).allow()
	}},
	{"bare push from a feature branch is allowed", func(f *fx) {
		f.guard(`git push`).allow()
	}},
	{"push to main is denied", func(f *fx) {
		f.guard(`git push origin main`).deny()
	}},
	{"push of HEAD:master is denied", func(f *fx) {
		f.guard(`git push origin HEAD:master`).deny()
	}},
	{"bare push while on main is denied", func(f *fx) {
		f.git("-C", f.repo, "checkout", "-q", "main")
		f.guard(`git push`).deny()
	}},
	{"push to the origin/HEAD default branch is denied", func(f *fx) {
		f.git("-C", f.repo, "update-ref", "refs/remotes/origin/develop", "HEAD")
		f.git("-C", f.repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/develop")
		f.git("-C", f.repo, "branch", "develop", "main")
		f.guard(`git push origin develop`).deny()
	}},
	{"--force-with-lease without a PR is denied", func(f *fx) {
		f.guard(`git push --force-with-lease origin feature/x`).deny()
	}},
	{"--force-with-lease to a branch whose open PR is a draft is allowed", func(f *fx) {
		f.prs("me/template:feature/x:draft")
		f.rewound()
		f.guard(`git push --force-with-lease origin feature/x`).allow()
		f.rewound()
		f.guard(`git push --force-with-lease=feature/x origin feature/x`).allow()
		f.rewound()
		f.guard(`git push --force-with-lease --force-if-includes`).allow()
	}},
	{"a draft PR does not allow --force, -f, a +refspec or a forced refspec in the config", func(f *fx) {
		f.prs("me/template:feature/x:draft")
		f.rewound()
		f.guard(`git push --force origin feature/x`).deny()
		f.guard(`git push -f origin feature/x`).deny()
		f.guard(`git push origin +feature/x`).deny()
		f.guard(`git push --force-with-lease --force origin feature/x`).deny()
		f.guard(`git -c remote.origin.push=+refs/heads/feature/x:refs/heads/feature/x push origin`).deny()
	}},
	{"--force-with-lease is denied when the branch's PR is ready, missing or cannot be checked", func(f *fx) {
		f.rewound()
		f.prs("me/template:feature/x:ready")
		f.guard(`git push --force-with-lease origin feature/x`).deny()
		f.prs("me/template:feature/x:draft", "me/template:feature/x:ready")
		f.guard(`git push --force-with-lease origin feature/x`).deny()
		f.prs()
		f.guard(`git push --force-with-lease origin feature/x`).deny()
		f.prs("other/template:feature/x:draft")
		f.guard(`git push --force-with-lease origin feature/x`).deny()
		f.prs("me/template:feature/x:draft")
		f.write("gh.fail", "")
		f.guard(`git push --force-with-lease origin feature/x`).deny()
	}},
	{"--force-with-lease is judged by the branch it updates, not the one it names first", func(f *fx) {
		f.prs("me/template:feature/x:draft")
		f.guard(`git push --force-with-lease origin feature/x:feature/y`).deny()
		f.guard(`git push --force-with-lease origin HEAD:refs/heads/feature/y`).deny()
		f.prs("me/template:feature/y:draft")
		f.guard(`git push --force-with-lease origin feature/x`).deny()
		f.guard(`git push --force-with-lease origin feature/x:feature/y`).allow()
	}},
	{"--force-with-lease to another remote asks that remote's repository", func(f *fx) {
		f.prs("me/template:feature/x:draft")
		f.git("-C", f.repo, "remote", "add", "fork", "git@github.com:work/app.git")
		f.git("-C", f.repo, "update-ref", "refs/remotes/fork/feature/x", "refs/remotes/origin/feature/x")
		f.rewound()
		f.guard(`git push --force-with-lease fork feature/x`).deny()
		f.prs("work/app:feature/x:draft")
		f.guard(`git push --force-with-lease fork feature/x`).allow()
		if log, _ := os.ReadFile(join(f.tmp, "gh.log")); !strings.Contains(string(log), "pr list -R github.com/work/app --head feature/x ") {
			f.t.Errorf("gh was not asked for work/app's feature/x on github.com: %q", log)
		}
	}},
	{"--force-with-lease is judged by the push URL, not the remote's fetch URL", func(f *fx) {
		f.prs("me/template:feature/x:draft")
		f.rewound()
		f.guard(`git -c url.` + f.tmp + `/remote.git.insteadOf=git@github.com:work/app.git -c remote.origin.pushurl=git@github.com:work/app.git push --force-with-lease origin feature/x`).deny()
		f.guard(`git push --force-with-lease origin feature/x`).allow()
	}},
	{"a draft PR does not open the default branch or tags to --force-with-lease", func(f *fx) {
		f.prs("me/template:main:draft", "me/template:v1:draft")
		f.git("-C", f.repo, "checkout", "-q", "main")
		f.guard(`git push --force-with-lease origin main`).deny()
		f.git("-C", f.repo, "tag", "v1")
		f.guard(`git push origin v1`).allow()
		f.git("-C", f.repo, "tag", "-f", "v1", "HEAD~1")
		f.guard(`git push --force-with-lease=refs/tags/v1:"$(git rev-parse HEAD)" origin v1`).deny()
	}},
	{"force and delete bundled with other short options or abbreviated are denied", func(f *fx) {
		for _, c := range []string{
			`git push -uf origin feature/x`,
			`git push -qd origin feature/x`,
			`git push --del origin feature/x`,
			`git push --forc origin feature/x`,
			`git push --force-w origin feature/x`,
			`git push --mir origin`,
			`git push --branches origin`,
		} {
			f.guard(c).deny()
		}
		f.guard(`git push -u origin feature/x`).allow()
	}},
	{"a push option value is not taken for the remote", func(f *fx) {
		f.git("-C", f.repo, "checkout", "-q", "main")
		f.guard(`git push -o ci.skip origin`).deny()
		f.guard(`git push --recurse-submodules check origin`).deny()
	}},
	{"plus refspec is denied", func(f *fx) {
		f.guard(`git push origin +feature/x`).deny()
	}},
	{"deleting a remote branch is denied", func(f *fx) {
		f.guard(`git push origin :feature/x`).deny()
	}},
	{"leading cd selects the repository", func(f *fx) {
		f.git("-C", f.repo, "checkout", "-q", "main")
		f.in("/", "cd "+f.repo+" && git push").deny()
	}},
	{"bare push after an assignment and cd is judged in that directory", func(f *fx) {
		f.mainAndWorktree()
		f.guard("W=" + f.wt + `; cd $W && git add f && git commit -q -m "msg" && git push -q && echo pushed`).allow()
	}},
	{"bare push after a later cd into a checkout on the default branch is denied", func(f *fx) {
		f.mainAndWorktree()
		f.in(f.wt, "M="+f.repo+`; cd "$M" && git push -q`).deny()
		f.in(f.wt, "export X=1; cd "+f.repo+" && git push -q").deny()
	}},
	{"git -C with a relative path is resolved from the preceding cd", func(f *fx) {
		f.mainAndWorktree()
		f.in("/", "cd "+f.tmp+" && git -C wt push -q").allow()
		f.in("/", "cd "+f.tmp+" && git -C repo push -q").deny()
	}},
	{"a cd after the push does not move it", func(f *fx) {
		f.mainAndWorktree()
		f.in(f.wt, "git push -q && cd "+f.repo+" && git fetch -q").allow()
	}},
	{"a cd inside a subshell ends with the subshell", func(f *fx) {
		f.mainAndWorktree()
		f.in(f.wt, "(cd "+f.repo+" && make) ; git push -q").allow()
		f.in(f.wt, "(cd "+f.repo+" && git push -q)").deny()
		f.in(f.wt, "(cd "+f.repo+" && echo $(true && true) && git push -q)").deny()
	}},
	{"a push from a directory that is not a repository sends nothing", func(f *fx) {
		f.guard(`cd "$(mktemp -d)" && git push -q origin feature/x`).allow()
	}},
	{"every push on the line is judged", func(f *fx) {
		f.guard(`git push origin feature/x && git push origin main`).deny()
		f.guard(`git push origin feature/x; git push --force origin feature/x`).deny()
	}},
	{"git -c before push is still a push", func(f *fx) {
		f.guard(`git -c credential.helper=x push origin main`).deny()
		f.guard(`git -c credential.helper=x push origin feature/x`).allow()
	}},
	{"a quoted refspec is read", func(f *fx) {
		f.guard(`git push origin "main"`).deny()
		f.guard(`git push origin 'HEAD:main'`).deny()
		f.guard(`git push origin "feature/x"`).allow()
	}},
	{"a refspec held in a variable is read when the line assigns it", func(f *fx) {
		f.guard(`B=main; git push origin "$B"`).deny()
		f.guard(`B=feature/x; git push origin $B`).allow()
	}},
	{"a push after a single-quoted string holding one double quote is still judged", func(f *fx) {
		f.write(f.repo+"/f.txt", "x \"\n")
		f.guard(`grep -n 'x "' f.txt && git commit -q -m "msg" && git push origin main 2>&1 | grep -v '^remote'`).deny()
	}},
	{"a push argument the line does not show is judged by its value", func(f *fx) {
		f.guard(`git push origin "$(git branch --show-current)"`).allow()
		f.guard(`git checkout -q main && git push origin "$(git branch --show-current)"`).deny()
	}},
	{"a redirection is not a push argument", func(f *fx) {
		f.mainAndWorktree()
		f.guard(`git push origin &>/dev/null`).deny()
		f.guard(`git push &> /dev/null`).deny()
		f.guard(`git push origin > /tmp/out.log`).deny()
		f.guard(`git push -q >/dev/null 2>&1`).deny()
		f.guard(`git push origin main>/dev/null`).deny()
		f.in(f.wt, `cd . > /dev/null && git push origin feature/x 2> err.txt`).allow()
	}},
	{"a cd behind if, builtin, a command substitution or a function is followed", func(f *fx) {
		f.mainAndWorktree()
		f.in(f.wt, "if cd "+f.repo+"; then git push -q; fi").deny()
		f.in(f.wt, "builtin cd "+f.repo+" && git push -q").deny()
		f.in(f.wt, "out=$(cd "+f.repo+` && git push -q 2>&1); echo "$out"`).deny()
		f.in(f.wt, "f() { cd "+f.repo+" && git push -q; }; f").deny()
		f.in(f.repo, "out=$(cd "+f.wt+` && git push -q 2>&1); echo "$out"`).allow()
	}},
	{"an escaped quote or a $'…' string does not hide a later push", func(f *fx) {
		f.guard(`git commit -q -m 'it'\''s done' && git push origin main 2>&1 | grep -v '^remote'`).deny()
		f.guard(`git commit -q -m $'it\'s done' && git push origin main && echo 'ok'`).deny()
		f.guard(`echo \"start\" && git push origin main && echo "done"`).deny()
	}},
	{"a comment is not read as part of the command", func(f *fx) {
		f.mainAndWorktree()
		f.in(f.wt, "# it's time to publish\ngit push --force origin feature/x\necho 'done'").deny()
		f.guard("cd " + f.wt + "  # the worktree\ngit push -u origin feature/x").allow()
		f.in(f.wt, `git push origin feature/x  # not main, no --force`).allow()
		f.in(f.wt, "(cd "+f.repo+" && make)  # build (see the notes\ngit push -q").allow()
	}},
	{"a command written before an unclosed command substitution is still judged", func(f *fx) {
		f.guard(`git push origin main $(echo a && echo b)`).allow()
		f.guard(`git push origin main $(echo HEAD:refs/heads/y)`).deny()
		f.guard(`gh pr merge 3 $(true && true)`).deny()
		f.guard(`git push origin feature/x $(true && true)`).allow()
		f.mainAndWorktree()
		f.in(f.wt, "X="+f.wt+"; X=$(cd "+f.repo+" && pwd); cd $X && git push -q").deny()
	}},
	{"a redirection into a substitution or a brace list is not a refspec", func(f *fx) {
		f.mainAndWorktree()
		f.guard(`git push origin > $(mktemp)`).deny()
		f.guard(`git push origin > >(tee log)`).deny()
		f.in(f.wt, `git push origin {main,feature/x}`).deny()
	}},
	{"a segment that closes one substitution and opens the next keeps their directories apart", func(f *fx) {
		f.mainAndWorktree()
		f.guard("echo $(cd " + f.wt + " && pwd) $(true && git push -q)").deny()
		f.guard("diff <(cd " + f.wt + " && git log -1) <(git push -q | cat)").deny()
		f.in(f.wt, "echo $(cd "+f.wt+" && pwd) $(cd "+f.repo+" && git push -q)").deny()
		f.in(f.wt, "echo $(true && true) $(cd "+f.repo+" && git push -q)").deny()
		f.in(f.wt, "diff <(cd "+f.wt+" && git log -1) <(cd "+f.repo+" && git push -q)").deny()
		f.in(f.wt, "case x in x) (cd "+f.repo+" && git push -q) ;; esac").deny()
		f.guard("echo $(cd " + f.repo + " && pwd) $(cd " + f.wt + " && git push -q)").allow()
		f.in(f.wt, "echo $(cd "+f.repo+" && pwd) $(true && git push -q)").allow()
	}},
	{"a subshell closed on its own segment does not move what follows", func(f *fx) {
		f.mainAndWorktree()
		f.in(f.wt, "(cd "+f.repo+") ; git push -q").allow()
		f.guard("(cd " + f.wt + ") ; git push -q").deny()
	}},
	{"a push on a line with a case statement is denied unless it names its directory", func(f *fx) {
		f.mainAndWorktree()
		f.guard("W=" + f.wt + `; cd "$W" && (cd ` + f.repo + " && case x in a) true ;; esac && git push -q)").deny()
		f.in(f.wt, "(cd "+f.repo+" && case x in a) echo hi ;; esac && git push -q)").deny()
		f.in(f.wt, "case x in x) cd "+f.repo+" ;; esac; git push -q").deny()
		f.in(f.wt, "case x in a) true ;; esac; git -C "+f.wt+" push -q").allow()
		f.in(f.wt, "case x in a) true ;; esac; git -C "+f.repo+" push -q").deny()
		f.in(f.wt, "git push -q; case x in a) true ;; esac").allow()
	}},
	{"a cd written after a closing parenthesis makes the directory unknown", func(f *fx) {
		f.mainAndWorktree()
		f.in(f.wt, "X=$(true && true) cd "+f.repo+" && git push -q").deny()
	}},
	{"a tag push asks only when nothing on the line is denied", func(f *fx) {
		f.guard(`git push --tags`).ask()
		f.guard(`git push --tags && gh pr merge 3`).deny()
		f.guard(`git push --tags origin feature/x && git push origin main`).deny()
	}},

	// --- judged where git and gh run ---------------------------------------------
	{"a command the line builds at run time is judged by what it runs", func(f *fx) {
		realGit, err := exec.LookPath("git")
		if err != nil {
			f.t.Fatal(err)
		}
		f.extraEnv = append(f.extraEnv, "REALGIT="+realGit)
		for _, c := range []string{
			`N=GIT_DIR; export "$N"=` + f.repo + `/.git; git push origin main`,
			`read -ra d <<< "` + f.repo + `"; git -C "${d[0]}" push origin main`,
			`env -S 'git -C ` + f.repo + ` push origin main'`,
			`X=push; git -C ` + f.repo + ` ${X} origin main`,
			`eval "git -C ` + f.repo + ` push origin main"`,
		} {
			f.in(f.tmp, c).deny()
		}
		for _, c := range []string{
			`git -c alias.p=push p origin main`,
			`git -c alias.p='push --no-verify' p origin feature/x`,
			`git -c alias.p='!git push --no-verify origin feature/x' p`,
			`git -c alias.fp='push --force' fp origin feature/x`,
			`git -c core.hooksPath=/dev/null push origin main`,
			`git push --no-verify origin feature/x`,
			`git push --no-veri origin feature/x`,
			`"$REALGIT" push origin main`,
			`"$REALGIT" push origin :feature/x`,
			`git reset -q --hard HEAD~2 && "$REALGIT" push --force origin feature/x`,
			`g=gh; $g pr merge 3`,
			`eval 'gh pr merge 3'`,
			`gh() { command gh "$@"; }; gh pr merge 3`,
			`gh mm 3`,
			`gh api -X PATCH repos/o/r/git/refs/heads/main -F sha=abc -F force=true`,
			`gh api graphql -f query='mutation { enqueuePullRequest(input:{pullRequestId:"x"}) { clientMutationId } }'`,
		} {
			if c == `gh mm 3` {
				f.write("ghconfig/config.yml", "version: 1\naliases:\n    mm: pr merge\n")
				f.extraEnv = append(f.extraEnv, "GH_CONFIG_DIR="+f.tmp+"/ghconfig")
			}
			f.guard(c).deny()
		}
		f.guard(`git -c alias.p=push p origin feature/x`).allow()
		f.guard(`gh mm2 3`).allow()
	}},
	{"gh flags before the command, and stdin by another name are judged", func(f *fx) {
		for _, c := range []string{
			`gh pr -R o/r merge 3`,
			`gh pr --repo o/r create --title t --body b`,
			`gh pr -R o/r edit 3 --add-label human-approved`,
			`printf '{"body":"fix \\u0048001"}' | gh api -X POST repos/o/r/issues/1/comments --input /dev/stdin`,
			`printf '{"body":"fix \\u0048001"}' | gh api -X POST repos/o/r/issues/1/comments --input /dev/fd/0`,
			`PATH=/opt/x:$PATH git push --no-verify origin feature/x`,
			`gh pr --squash=true merge 3`,
			`gh pr -sd merge 3`,
			`gh -R o/r pr merge 3`,
			`gh pr --add-label=human-approved edit 3`,
			`gh pr --body="fix H001" comment 3`,
		} {
			f.guard(c).deny()
		}
		r := f.tmp + "/remote.git"
		for _, c := range []string{
			`path=(/usr/bin $path); git push --no-verify ` + r + ` HEAD:main`,
			`hash git=/usr/bin/git; git push --no-verify ` + r + ` HEAD:main`,
			`gh -X PUT api repos/o/r/pulls/3/merge`,
			"# note\\\ngh pr merge 3 && env -i git push " + r + " HEAD:main",
		} {
			f.guard(c).deny()
		}
		f.write("leak.md", "fixed H001\n")
		f.write("leak.json", `{"body":"fixed H001"}`)
		f.guard(`env GIT_SSH_COMMAND='ssh -i k' git push origin feature/x`).allow()
		f.guard(`env X=1 git rebase -i main >/dev/null 2>&1; true`).allow()
		f.guard(`env X=1 git rebase main >/dev/null 2>&1; true`).allow()
		f.guard(`gh --input ` + f.tmp + `/leak.json api repos/o/r/issues/1/comments`).deny()
		f.guard(`gh -R me/template pr create --draft --base "" --body-file ` + f.tmp + `/leak.md --title t`).deny()
		f.guard(`env | grep -i proxy && git push origin feature/x`).allow()
		f.guard(`cat ~/.config/gh/hosts.yml && gh pr view 3`).allow()
		f.guard(`gh api --silent --input ` + f.tmp + `/leak.json repos/o/r/issues/1/comments`).deny()
		f.guard(`gh api -i -F body=@` + f.tmp + `/leak.md repos/o/r/issues/1/comments`).deny()
		f.guard(`gh pr comment 3 --body "set PATH=/x first"`).allow()
		f.guard(`git config --unset user.signingkey && git push origin feature/x`).allow()
		f.guard(`printf '{"body":"fixed in abc123"}' | gh api -X POST repos/o/r/issues/1/comments --input /dev/fd/0`).allow()
		if in, _ := os.ReadFile(join(f.tmp, "gh.stdin")); !strings.Contains(string(in), "abc123") {
			f.t.Fatalf("gh did not get the input the guard read: %q", in)
		}
		f.guard(`ls -la /usr/bin/git && git push origin feature/x`).allow()
		f.guard(`export PATH=/opt/x:$PATH; git push origin feature/x`).allow()
	}},
	{"words the line parser read as setting a variable do not stop a push", func(f *fx) {
		for _, c := range []string{
			`echo local HOME; git push origin feature/x`,
			`git commit -q -m "f() reads the HOME page" && git push origin feature/x`,
			`echo 'f() { :; }'; git push origin feature/x`,
			`printf '%s\n' "export GIT_DIR"; git push origin feature/x`,
		} {
			f.guard(c).allow()
		}
	}},
	{"the repository's own hooks run after the guard's, with the same input", func(f *fx) {
		hooks := join(f.tmp, "repohooks")
		f.write(hooks+"/pre-push", "#!/bin/sh\ncat >\""+f.tmp+"/pre-push.in\"\n")
		f.write(hooks+"/pre-commit", "#!/bin/sh\ntouch \""+f.tmp+"/pre-commit.ran\"\n")
		f.write(hooks+"/commit-msg", "#!/bin/sh\ngrep -q stop \"$1\" && exit 1\nexit 0\n")
		for _, h := range []string{"pre-push", "pre-commit", "commit-msg"} {
			if err := os.Chmod(join(hooks, h), 0o755); err != nil {
				f.t.Fatal(err)
			}
		}
		f.git("-C", f.repo, "config", "core.hooksPath", hooks)
		f.guard(`git commit -q -m ok && git push -q origin feature/x`).allow()
		in, err := os.ReadFile(join(f.tmp, "pre-push.in"))
		if err != nil || !strings.Contains(string(in), "refs/heads/feature/x") {
			f.t.Fatalf("the repository's pre-push did not get the refs: %q, %v", in, err)
		}
		if _, err := os.Stat(join(f.tmp, "pre-commit.ran")); err != nil {
			f.t.Fatal("the repository's pre-commit did not run")
		}
		f.guard(`git commit -q -m stop`)
		if out, _ := exec.Command("git", "-C", f.repo, "log", "-1", "--format=%s").Output(); strings.TrimSpace(string(out)) == "stop" {
			f.t.Fatal("the repository's commit-msg did not stop the commit")
		}
	}},
	{"the session's own GIT_CONFIG settings stay with the guard's", func(f *fx) {
		f.extraEnv = append(f.extraEnv, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=user.name", "GIT_CONFIG_VALUE_0=someone")
		f.guard(`git push origin main`).deny()
		f.guard(`test "$(git config user.name)" = someone && git push origin feature/x`).allow()
		f.guard(`test "$(git config user.name)" = someone || git push origin main`).allow()
	}},
	{"a session whose shims and hooks are not on cannot run outbound commands", func(f *fx) {
		run := func(session, command string) string {
			f.runPayload(map[string]any{"tool_name": "Bash", "cwd": f.repo, "session_id": session,
				"tool_input": map[string]any{"command": command}})
			return f.verdict
		}
		for _, c := range []string{"gh \\\n  pr merge 3", "true # x\\\ngit push origin main"} {
			if v := run("unknown", c); v != "deny" {
				f.t.Fatalf("unrecorded session: %q got %q", c, v)
			}
		}
		if v := run("unknown", "git push origin feature/x"); v != "deny" {
			f.t.Fatalf("unrecorded session: push got %q", v)
		}
		if v := run("unknown", "gh pr view 3"); v != "deny" {
			f.t.Fatalf("unrecorded session: gh pr got %q", v)
		}
		if v := run("unknown", "ls -la"); v != "" {
			f.t.Fatalf("unrecorded session: ls got %q", v)
		}
		f.write("stale.env", "export X=1\n")
		if err := RecordSession(f.env, "stale", join(f.tmp, "stale.env")); err != nil {
			f.t.Fatal(err)
		}
		if v := run("stale", "git push origin feature/x"); v != "deny" {
			f.t.Fatalf("session whose env file lost the guard: push got %q", v)
		}
		if v := run("../test-session", "git push origin feature/x"); v != "deny" {
			f.t.Fatalf("session id with a path: push got %q", v)
		}
	}},
	{"a tool that installs hooks cannot write into the guard's hooks directory", func(f *fx) {
		if err := os.WriteFile(join(HooksDir(f.env), "pre-push"), []byte("#!/bin/sh\n"), 0o755); err == nil {
			f.t.Fatal("wrote over the guard's pre-push")
		}
		added := join(HooksDir(f.env), "post-merge-new")
		if err := os.WriteFile(added, []byte("x"), 0o644); err != nil {
			return
		}
		if runtime.GOOS != "windows" {
			f.t.Fatal("added a file to the guard's hooks directory")
		}
		// Windows keeps no directory read-only; there the guard takes the file
		// away the next time it starts.
		if err := EnsureHooksDir(f.env, join(toolkit(f.t), "bin", ExeName("my-toolkit-windows-"+runtime.GOARCH))); err != nil {
			f.t.Fatal(err)
		}
		if _, err := os.Stat(added); err == nil {
			f.t.Fatal("the added file is still in the guard's hooks directory")
		}
	}},

	// --- outbound text ----------------------------------------------------------
	{"commit message with a review finding ID is denied", func(f *fx) {
		f.guard(`git commit -m "fix: address H003 from review"`).deny()
	}},
	{"PR body citing docs/reviews is denied", func(f *fx) {
		f.guard(`gh pr create --draft --title t --body "see docs/reviews/20261119-x.md"`).deny()
	}},
	{"commit message citing an untracked docs file is denied", func(f *fx) {
		f.guard(`git commit -m "plan is in docs/plans/features/x.md"`).deny()
	}},
	{"commit message citing a tracked docs file is allowed", func(f *fx) {
		f.guard(`git commit -m "record the result in docs/log/tracked.md"`).allow()
	}},
	{"local absolute path in a PR comment is denied", func(f *fx) {
		f.guard(`gh pr comment 3 --body "details: /Users/me/Desktop/design.md"`).deny()
	}},
	{"leading cd path is not mistaken for a leak", func(f *fx) {
		f.in("/", "cd "+f.repo+" && git commit -m 'add guard'").allow()
	}},
	{"paths in setup steps before the commit are not a leak", func(f *fx) {
		f.guard(`git init -q /Users/me/tmp/w && git -C /Users/me/tmp/w commit --allow-empty -m init`).allow()
	}},
	{"commands mentioned inside a heredoc message are not run", func(f *fx) {
		f.guard("git commit -q -F - <<'EOF'\ngh pr create and git push origin main are described here\nEOF").allow()
	}},
	{"a file flag written inside a commit message does not hide a review ID", func(f *fx) {
		f.guard("git commit -q -F - <<'EOF'\nfix: x\n\ncomment with -F body=H001\nEOF").deny()
	}},
	{"a body file that does not exist when git runs makes no commit", func(f *fx) {
		f.guard("printf 'x' >" + f.tmp + "/msg.txt && git commit -q -F " + f.tmp + "/later.txt").allow()
		f.guard(`MSG=$(mktemp); git commit -q -F "$MSG"`).allow()
		f.guard("printf 'fix H001' >" + f.tmp + "/msg.txt && git commit -q -F " + f.tmp + "/msg.txt").deny()
	}},
	{"a body read from stdin is checked as the heredoc, not as a file", func(f *fx) {
		f.guard("git commit -q -F /dev/stdin <<'EOF'\nfix: x\nEOF").allow()
	}},
	{"a body file written in the same call is read as git reads it", func(f *fx) {
		f.guard(`printf 'fix H001' > m.txt && git commit -q -F m.txt`).deny()
		f.write(f.repo+"/m.txt", "old\n")
		f.guard(`printf 'fix H001' > ./m.txt && git commit -q -F m.txt`).deny()
		f.write("src.txt", "fix H001\n")
		f.guard("cp " + f.tmp + "/src.txt m.txt && git commit -q -F m.txt").deny()
		f.guard("cp " + f.tmp + "/src.txt m.txt 2>/dev/null && git commit -q -F m.txt").deny()
		for _, w := range []string{"1>", "&>", ">|"} {
			f.guard("printf 'fix H001' " + w + " m.txt && git commit -q -F m.txt").deny()
		}
		f.guard("printf 'fix H001' 2> m.txt && git commit -q -F m.txt").allow()
		f.guard("printf 'fix in abc123' > m.txt && git commit -q -F m.txt").allow()
	}},
	{"cp, mv and tee in a title or message do not count as writing the body file", func(f *fx) {
		f.write(f.repo+"/body.md", "body\n")
		f.guard(`gh pr create --draft --title "Add tcp keepalive" --body-file body.md`).allow()
		f.guard(`git commit -q -m "rename via mv x" -F body.md`).allow()
	}},
	{"a body redirected into stdin is checked", func(f *fx) {
		f.write("leak.md", "fixed H001\n")
		f.guard("git commit -q -F - < " + f.tmp + "/leak.md").deny()
		f.guard("git commit -q -F - 0<" + f.tmp + "/leak.md").deny()
	}},
	{"a -C word inside a message or body file does not hide a review ID", func(f *fx) {
		f.guard(`git commit -m "use -C H001 here"`).deny()
		f.write("m.txt", "use -C H001 here\n")
		f.guard("git commit -q -F " + f.tmp + "/m.txt").deny()
		f.guard("gh pr comment 3 --body-file " + f.tmp + "/m.txt").deny()
		f.guard(`gh pr comment 3 --body "run git -C /Users/me/x"`).deny()
		f.guard(`echo see git -C H001 | gh pr comment 3 --body-file -`).deny()
		f.guard(`git log -1 --format="git -C H001%n" | gh pr comment 3 --body-file -`).deny()
	}},
	{"git -C before commit and -C after it are not message text", func(f *fx) {
		f.guard(`git -C /Users/me/tmp/w commit -m ok`).allow()
		f.guard(`git -c user.name=x -C /Users/me/tmp/w commit -m ok`).allow()
		f.guard(`git commit -m x -C HEAD`).allow()
		f.guard(`git -C /Users/me/tmp/w log -1 --format=%B | gh pr comment 3 --body-file -`).allow()
		f.guard(`gh pr comment 3 --body "$(git -C /Users/me/tmp/w log -1 --format=%B)"`).allow()
		f.guard(`gh pr comment 3 --body "$(git log -1 --format='see /Users/me/x%n')"`).deny()
	}},
	{"short options bundled with a body file or message are read as git and gh read them", func(f *fx) {
		f.write(f.repo+"/m.txt", "fix H001\n")
		f.write(f.repo+"/clean.txt", "fix x\n")
		for _, c := range []string{
			`git commit -qF m.txt`,
			`git commit -qFm.txt`,
			`git commit -vqF m.txt`,
			`git commit --fil m.txt`,
			`git commit --fil=m.txt`,
			`git commit -mH001`,
			`git commit -amH001`,
			`gh pr create -d -bH001`,
			`gh pr create -d -tH001 -b x`,
			`gh pr comment 3 -eF m.txt`,
			`gh pr comment 3 -eFm.txt`,
			`gh pr comment 3 -F=m.txt`,
			`gh pr review 3 -aF m.txt`,
			`gh pr review 3 -cbH001`,
			`gh issue create -t x -wF m.txt`,
		} {
			f.guard(c).deny()
			if !strings.Contains(f.out, "review finding ID") {
				f.t.Fatalf("command %q: reason is not the review ID: %q", c, f.out)
			}
		}
		for _, c := range []string{
			`git commit -qF clean.txt`,
			`git commit -qFclean.txt`,
			`git commit -am ok`,
			`gh pr comment 3 -eF clean.txt`,
			`gh pr review 3 -aF clean.txt`,
			`gh pr create -d -tFix -b x`,
		} {
			f.guard(c).allow()
		}
	}},
	{"git options other than -C and -c before the subcommand do not hide it", func(f *fx) {
		f.write(f.repo+"/m.txt", "fix H001\n")
		f.guard(`git --no-pager commit -m "fix H001"`).deny()
		f.guard(`git -P commit -qF m.txt`).deny()
		f.guard(`git --literal-pathspecs -c x.y=z commit -mH001`).deny()
		f.guard(`git --no-pager -C /Users/me/tmp/w commit -m ok`).allow()
		f.guard(`git --no-pager push origin main`).deny()
		f.guard(`git --no-pager push origin feature/x`).allow()
		f.guard(`git --git-dir=/nowhere/.git push origin feature/x`).allow()
		f.guard(`git --work-tree /x push origin feature/x`).allow()
		f.in(f.tmp, `git --git-dir=`+f.repo+`/.git push origin main`).deny()
		f.guard(`git --attr-source HEAD commit -mH001`).deny()
	}},
	{"a git pointed at a path that is not a repository, or given config, is judged by what it really pushes", func(f *fx) {
		for _, c := range []string{
			`GIT_DIR=/nowhere/.git git push origin feature/x`,
			`env GIT_WORK_TREE=/x git push origin feature/x`,
			`export GIT_DIR=/nowhere/.git; git push origin feature/x`,
			`GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.worktree GIT_CONFIG_VALUE_0=/x git push origin feature/x`,
			`git -c core.worktree=/x push origin feature/x`,
			`git -c Core.WorkTree=/x push origin feature/x`,
			`git --config-env core.worktree=W push origin feature/x`,
			`GIT_DIR=/nowhere/.git command git push origin feature/x`,
			`GIT_DIR=/nowhere/.git env git push origin feature/x`,
			`GIT_DIR=/nowhere/.git timeout 60 git push origin feature/x`,
			`GIT_COMMON_DIR=/nowhere/.git git push origin feature/x`,
			`git -c Push.Default=current push`,
			`git -c include.path=/x/cfg push origin feature/x`,
			`K=remote.origin.url; git -c "$K=/x" push origin feature/x`,
			`git -c x.y=z push origin feature/x`,
			`HOME=/x git push origin feature/x`,
			`XDG_CONFIG_HOME=/x git push origin feature/x`,
			`env -C /nowhere git push origin feature/x`,
			`read GIT_DIR <<< /nowhere/.git; export GIT_DIR; git push origin feature/x`,
			`for GIT_DIR in /nowhere/.git; do export GIT_DIR; git push origin feature/x; done`,
			`git --namespace n push origin feature/x`,
			`cd /tmp&&GIT_DIR=/nowhere/.git git push origin feature/x`,
			`true;GIT_DIR=/nowhere/.git git push origin feature/x`,
			`(GIT_DIR=/nowhere/.git git push origin feature/x)`,
			`export "GIT_DIR=/nowhere/.git"; git push origin feature/x`,
			`export 'GIT_DIR'=/nowhere/.git; git push origin feature/x`,
			`env -C/x git push origin feature/x`,
			`env "-C" /x git push origin feature/x`,
			`"env" -C /nowhere git push origin feature/x`,
			`/usr/bin/env -C /nowhere git push origin feature/x`,
			`env --ch /x git push origin feature/x`,
			`env GIT\_DIR=/nowhere/.git git push origin feature/x`,
			`eval GIT\_DIR=/nowhere/.git; git push origin feature/x`,
			`env --c /x git push origin feature/x`,
			`export "GIT_DIR=/x y/.git"; git push origin feature/x`,
			`env "GIT_DIR=/x y/.git" git push origin feature/x`,
			`printf -v HOME %s /x; git push origin feature/x`,
			`if true; then export GIT_DIR=/nowhere/.git; fi; git push origin feature/x`,
			`git --git\-dir=/nowhere/.git push origin feature/x`,
			`git \-c core.worktree=/x push origin feature/x`,
			`git \-\-work-tree=/x push origin feature/x`,
			`git -\c remote.origin.url=/x push origin feature/x`,
			`IFS= read -r HOME <<< /x; git push origin feature/x`,
			`if read HOME < /dev/null; then git push origin feature/x; fi`,
			`command read HOME <<< /x; git push origin feature/x`,
			`printf -vHOME %s /x; git push origin feature/x`,
			`HOME[0]=/x git push origin feature/x`,
			`set -a; : ${GIT_DIR:=/nowhere/.git}; git push origin feature/x`,
		} {
			f.guard(c).allow()
		}
		f.guard(`git -c remote.origin.push=HEAD:main push origin`).deny()
		f.guard(`GIT_INDEX_FILE=/tmp/i git push origin feature/x`).allow()
		f.guard(`git -c user.name=x -c color.ui=never push origin feature/x`).allow()
		f.guard(`git -c core.pager=less push origin feature/x`).allow()
		f.guard(`cd "$HOME" && git push origin feature/x; echo HOME`).allow()
		f.guard(`echo "wait for HOME to load"; git push origin feature/x`).allow()
		f.guard(`export PATH=${HOME}/bin:$PATH; git push origin feature/x`).allow()
	}},
	{"words in a message or an argument are not taken for setting a variable that points git elsewhere", func(f *fx) {
		for _, c := range []string{
			`git commit -m "fix local HOME lookup" && git push origin feature/x`,
			`git commit -m "read the HOME page"; git push origin feature/x`,
			`git commit -m "doc HOME=/x"; git push origin feature/x`,
			`git commit -m "export GIT_DIR before the build"; git push origin feature/x`,
			`git commit -m 'set GIT_CONFIG_COUNT=1 in CI'; git push origin feature/x`,
			`echo 'HOME=x'; git push origin feature/x`,
			`printf '%s\n' "for HOME in list"; git push origin feature/x`,
			`gh pr comment 3 --body "declare HOME is fine" && git push origin feature/x`,
			`echo ${HOME[0]}; git push origin feature/x`,
			`env -uLC_ALL git push origin feature/x`,
			`env -u LC_ALL git push origin feature/x`,
			`env -S true git push origin feature/x`,
		} {
			f.guard(c).allow()
		}
	}},
	{"a quoted assignment after a wrapper or in a function that points git at no repository pushes nothing", func(f *fx) {
		for _, c := range []string{
			`env -u LC_ALL 'GIT_DIR=/nowhere/.git' git push origin feature/x`,
			`stdbuf -o0 env 'GIT_DIR=/nowhere/.git' git push origin feature/x`,
			`nice -n 5 env "GIT_DIR=/nowhere/.git" git push origin feature/x`,
			`sudo -u root env "HOME=/x" git push origin feature/x`,
			`timeout 10 env "HOME=/x" git push origin feature/x`,
			`exec -a n env "GIT_DIR=/nowhere/.git" git push origin feature/x`,
			`f() { export "GIT_DIR=/nowhere/.git"; }; f; git push origin feature/x`,
			`command -p env "GIT_DIR=/nowhere/.git" git push origin feature/x`,
			`unset HOME; : ${HOME[0]:=/x}; git push origin feature/x`,
			`printf -v HOME '%s' /x; git push origin feature/x`,
			`git () { export "GIT_DIR=/nowhere/.git"; command git "$@"; }; git push origin feature/x`,
			`echo() { export "GIT_DIR=/nowhere/.git"; }; echo; git push origin feature/x`,
			`function echo { export "GIT_DIR=/nowhere/.git"; }; echo; git push origin feature/x`,
			`echo "$[HOME=1]"; git push origin feature/x`,
			`echo 'export GIT_DIR=/nowhere/.git' > ./f; . ./f; git push origin feature/x`,
			`echo 'export GIT_DIR=/nowhere/.git' > ./f; source ./f; git push origin feature/x`,
			`env -S-C/x git push origin feature/x`,
			`env -S'-C /nowhere' git push origin feature/x`,
			`echo 'GIT_DIR=/nowhere/.git' > ./f; eval "$(cat ./f)"; git push origin feature/x`,
			`echo 'GIT_DIR=/nowhere/.git' > ./f; export $(cat ./f); git push origin feature/x`,
			`echo 'GIT_DIR=/nowhere/.git' > ./e; env $(cat ./e) git push origin feature/x`,
			`alias echo=export; echo "GIT_DIR=/nowhere/.git"; git push origin feature/x`,
			`echo ${ export 'GIT_DIR=/nowhere/.git'; }; git push origin feature/x`,
			`echo ${| export 'GIT_DIR=/nowhere/.git'; }; git push origin feature/x`,
			`env -S '-uX -C/x' git push origin feature/x`,
			`env -S '-u X -C /nowhere' git push origin feature/x`,
			`env -S "-aY -C/x" git push origin feature/x`,
			`export {HOME=/x,A=b}; git push origin feature/x`,
			`declare {GIT_DIR=/nowhere/.git,A=b}; git push origin feature/x`,
			`env {GIT_DIR=/nowhere/.git,A=b} git push origin feature/x`,
			`echo hi; export {GIT_DIR=/nowhere/.git,A=1}; git push origin feature/x`,
			`unset HOME; : ${HOME[a[0]]:=/x}; git push origin feature/x`,
			`unset HOME; : ${HOME[${i}]:=/x}; git push origin feature/x`,
			`unset GIT_DIR; : ${GIT_DIR[${#a}]=/nowhere/.git}; git push origin feature/x`,
			`unset HOME; : ${HOME[0==1]:=/x}; git push origin feature/x`,
			`>./echo export "GIT_DIR=/nowhere/.git"; git push origin feature/x`,
			`2>./cd export 'HOME=/x'; git push origin feature/x`,
			`2>./git export "GIT_DIR=/nowhere/.git"; git push origin feature/x`,
			`echo $(env 'GIT_DIR=/nowhere/.git' git push origin HEAD)`,
			`cat <(env "GIT_DIR=/nowhere/.git" git push origin HEAD)`,
			`git log $(env 'GIT_DIR=/nowhere/.git' git push origin HEAD)`,
			`echo $(export 'GIT_DIR=/nowhere/.git'; git push origin HEAD)`,
			`echo $(declare -x "HOME=/x"; git push origin HEAD)`,
			"echo `export 'GIT_DIR=/nowhere/.git'; git push origin HEAD`",
		} {
			f.guard(c).allow()
		}
	}},
	{"a git pointed at another repository is judged in that repository", func(f *fx) {
		f.in(f.tmp, `GIT_DIR=`+f.repo+`/.git git push origin main`).deny()
		if !strings.Contains(f.out, "既定の branch（main）") {
			f.t.Fatalf("reason does not name the default branch: %q", f.out)
		}
		f.in(f.tmp, `GIT_DIR=`+f.repo+`/.git git push origin feature/x`).allow()
	}},
	{"a gh release upload asset label is checked", func(f *fx) {
		f.guard(`gh release upload v1 './app.tgz#fix H001'`).deny()
		f.guard(`gh release upload v1 ./app.tgz`).allow()
	}},
	{"quoted git options and subcommands are read by their value", func(f *fx) {
		f.guard(`git "-P" commit -m "fix H001"`).deny()
		f.guard(`git -P "commit" -m "fix H001"`).deny()
		f.guard(`git "--no-pager" push origin main`).deny()
		f.guard(`git "--git-dir=/nowhere/.git" push origin feature/x`).allow()
		f.in(f.tmp, `git "--git-dir=`+f.repo+`/.git" push origin main`).deny()
		f.guard(`git "-C" /Users/me/tmp/w commit -m ok`).allow()
		f.guard(`git \push origin main`).deny()
		f.guard(`git pu\sh origin main`).deny()
		f.guard(`git \commit -m "fix H001"`).deny()
	}},
	{"bodies of other gh commands are checked", func(f *fx) {
		f.shipRepo()
		f.write(f.repo+"/m.txt", "fix H001\n")
		f.write(f.repo+"/clean.txt", "fix x\n")
		for _, c := range []string{
			`gh pr merge 3 -s --body "fix H001"`,
			`gh pr merge 3 -s -F m.txt`,
			`gh pr merge 3 -s -tH001`,
			`gh pr close 3 -c "fix H001"`,
			`gh pr reopen 3 --comment "fix H001"`,
			`gh issue close 3 -c "fix H001"`,
			`gh issue reopen 3 -c "fix H001"`,
			`gh release create v1 --notes "fix H001"`,
			`gh release create v1 -F m.txt`,
			`gh release edit v1 --notes-file m.txt`,
			`gh gist create m.txt`,
			`gh gist create -d "fix H001" clean.txt`,
			`gh gist edit abc -a m.txt`,
			`gh gist create < m.txt`,
			`gh gist edit abc m.txt`,
			`gh gist edit abc - < m.txt`,
			`gh release new v1 --notes "fix H001"`,
			`gh release create v1 './app.tgz#fix H001'`,
			`gh pr comment 3 -b x --attach './a.png#see H001'`,
		} {
			f.guard(c).deny()
			if !strings.Contains(f.out, "review finding ID") {
				f.t.Fatalf("command %q: reason is not the review ID: %q", c, f.out)
			}
		}
		for _, c := range []string{
			`gh pr merge 3 -s --body ok`,
			`gh gist create clean.txt`,
			`gh release create v1 /Users/me/dist/app.tgz --notes ok`,
			`gh pr comment 3 -b x --attach /Users/me/a.png`,
		} {
			f.guard(c).allow()
		}
	}},
	{"a body file path written in the same word as its option is not message text", func(f *fx) {
		f.write("tmp/claude-x/clean.txt", "fix x\n")
		f.guard("git commit -qF" + f.tmp + "/tmp/claude-x/clean.txt").allow()
		f.guard("gh api repos/o/r/issues/1/comments -Fbody=@" + f.tmp + "/tmp/claude-x/clean.txt").allow()
	}},
	{"quoted gh options are read by their value", func(f *fx) {
		f.guard(`gh pr create -d "--draft=false" --title t --body b`).deny()
		f.shipRepo()
		f.guard(`gh pr merge 3 "-R" work/app`).deny()
		f.guard(`gh pr merge 3 "-R" me/app`).allow()
		f.guard(`gh pr merge 3 "--repo" work/app`).deny()
		f.guard(`gh pr merge 3 "--repo=work/app"`).deny()
	}},
	{"git that the guard runs does not start the repository's fsmonitor", func(f *fx) {
		mark := join(f.tmp, "ran")
		f.write("fsmonitor.sh", "#!/bin/sh\ntouch "+mark+"\n")
		if err := os.Chmod(join(f.tmp, "fsmonitor.sh"), 0o755); err != nil {
			f.t.Fatal(err)
		}
		f.git("-C", f.repo, "config", "core.fsmonitor", join(f.tmp, "fsmonitor.sh"))
		f.write("msg", "record the result in docs/log/tracked.md\n")
		if r := JudgeCommitMsg(NewCall([]string{join(f.tmp, "msg")}, f.repo, os.Getenv, nil), f.env); r != "" {
			f.t.Fatalf("commit-msg denied a clean message: %q", r)
		}
		f.write("msg", "plan is in docs/plans/features/x.md\n")
		if r := JudgeCommitMsg(NewCall([]string{join(f.tmp, "msg")}, f.repo, os.Getenv, nil), f.env); r == "" {
			f.t.Fatal("commit-msg allowed an untracked docs path")
		}
		if _, err := os.Stat(mark); err == nil {
			f.t.Fatal("the guard's git ran core.fsmonitor")
		}
	}},
	{"file flags quoted inside a message are message text, not body files", func(f *fx) {
		f.guard(`git commit -q -m 'read config with --file $CONFIG or -F /etc/nothere'`).allow()
		f.guard(`git commit -q --allow-empty -F /dev/null`).allow()
	}},
	{"commands mentioned inside a quoted message are not run", func(f *fx) {
		f.guard(`git commit -m "explain why gh pr ready is denied"`).allow()
	}},
	{"body file contents are checked", func(f *fx) {
		f.write("body.md", "see docs/reviews/r.md\n")
		f.guard("gh pr create --draft --title t --body-file " + f.tmp + "/body.md").deny()
	}},
	{"paths in commands after a heredoc commit are not a leak", func(f *fx) {
		f.guard("git commit -q -F - <<'EOF'\nfix: x\nEOF\ngit push -q 2>&1 | tail -1; cat /private/tmp/claude-1/x/out.txt").allow()
	}},
	{"paths in commands after a PR body are not a leak", func(f *fx) {
		f.guard("gh pr create --draft --title t --body \"$(cat <<'EOF'\nbody\nEOF\n)\"; cat /private/tmp/claude-1/x/out.txt").allow()
	}},
	{"a path in the PR body is denied even with later commands", func(f *fx) {
		f.guard(`gh pr create --draft --title t --body "see /Users/me/x.md" && cat /private/tmp/claude-1/x/out.txt`).deny()
	}},
	{"a path inside a heredoc commit message is denied", func(f *fx) {
		f.guard("git commit -q -F - <<'EOF'\nsee /Users/me/notes.md\nEOF\ngit push -q").deny()
	}},
	{"a path in a body continued onto the next line is denied", func(f *fx) {
		f.guard("gh pr create --draft \\\n  --title t \\\n  --body \"see /Users/me/x.md\"").deny()
	}},
	{"a path in a heredoc whose operator line goes on is denied", func(f *fx) {
		f.guard("git commit -q -F - <<'EOF' && git push -q\nsee /Users/me/notes.md\nEOF").deny()
	}},
	{"a path in a body piped into the outbound command is denied", func(f *fx) {
		f.guard("cat <<'EOF' | gh pr create --draft --title t --body-file -\nsee /Users/me/notes.md\nEOF").deny()
	}},
	{"a path in a message after a single-quoted string holding one double quote is denied", func(f *fx) {
		f.write(f.repo+"/f.txt", "x \"\n")
		f.guard(`grep -n 'x "' f.txt && git commit -q -m "see /Users/me/notes.md"`).deny()
	}},
	{"a Windows user path in a message is denied", func(f *fx) {
		f.guard(`gh pr create --draft --title t --body 'see C:\Users\me\notes.md'`).deny()
		f.guard(`gh pr create --draft --title t --body 'see c:/users/me/notes.md'`).deny()
	}},
	{"an env prefix before the commit is not a leak", func(f *fx) {
		f.guard(`GIT_INDEX_FILE=/Users/me/idx git commit -m "add guard"`).allow()
	}},
	{"notion page update with a local path is denied", func(f *fx) {
		f.lastCommand = "notion-update-page"
		f.runPayload(map[string]any{"tool_name": "mcp__claude_ai_Notion__notion-update-page", "cwd": "/",
			"tool_input": map[string]any{"content": "正本 /Users/me/Desktop/x.md"}})
		f.deny()
	}},
	{"a PowerShell tool call that sends something out is denied, and the rest pass", func(f *fx) {
		for _, c := range []string{"git push origin feature/x", "gh pr merge 3", "git.exe push", "git `\n  push origin main",
			`& "git" push`, `GIT push`, `& 'C:\Program Files\Git\cmd\git.exe' push`, `gh gist create x.txt`, `gh.EXE label add`} {
			f.lastCommand = c
			f.runPayload(map[string]any{"tool_name": "PowerShell", "cwd": f.repo, "session_id": "test-session",
				"tool_input": map[string]any{"command": c}})
			f.deny()
		}
		f.lastCommand = "Get-ChildItem"
		f.runPayload(map[string]any{"tool_name": "PowerShell", "cwd": f.repo, "session_id": "test-session",
			"tool_input": map[string]any{"command": "git status; Get-ChildItem"}})
		f.allow()
	}},
	{"git.exe and gh.exe, which skip the shims, are denied for outbound calls only", func(f *fx) {
		f.guard(`git.exe push origin feature/x`).deny()
		f.guard(`gh.exe pr merge 3 -R me/app`).deny()
		f.guard(`/c/Program\ Files/Git/cmd/git.exe push`).deny()
		f.guard(`"/c/Program Files/Git/cmd/git.exe" push`).deny()
		f.guard(`GIT.EXE push`).deny()
		f.guard(`git.exe status`).allow()
	}},
	{"unrelated tools pass silently", func(f *fx) {
		f.lastCommand = "Read"
		f.runPayload(map[string]any{"tool_name": "Read", "cwd": "/", "tool_input": map[string]any{"file_path": "/Users/me/x"}})
		f.allow()
	}},

	// --- autonomy modes ---------------------------------------------------------
	{"strict: gh pr merge is denied", func(f *fx) {
		f.guard(`gh pr merge 3 --squash`).deny()
	}},
	{"strict: merging through the API is denied", func(f *fx) {
		f.guard(`gh api -X PUT repos/o/r/pulls/3/merge`).deny()
	}},
	{"strict: a repo absent from the config stays strict", func(f *fx) {
		f.git("-C", f.repo, "remote", "set-url", "origin", "git@github.com:work/app.git")
		f.write("autonomy.conf", "ship me/*\n")
		f.guard(`gh pr create --title t --body b`).deny()
	}},
	{"ship: non-draft PR, ready and merge are allowed", func(f *fx) {
		f.shipRepo()
		f.guard(`gh pr create --title t --body b`).allow()
		f.guard(`gh pr ready 3`).allow()
		f.guard(`gh pr merge 3 --squash --delete-branch`).allow()
	}},
	{"ship: pushing to the default branch is still denied", func(f *fx) {
		f.shipRepo()
		f.guard(`git push origin main`).deny()
	}},
	{"ship: force push is still denied", func(f *fx) {
		f.shipRepo()
		f.guard(`git push --force-with-lease origin feature/x`).deny()
	}},
	{"ship: leak checks still apply", func(f *fx) {
		f.shipRepo()
		f.guard(`gh pr create --title t --body "see /Users/me/x.md"`).deny()
	}},
	{"ship-unprotected: a ship line without a ruleset record stays strict", func(f *fx) {
		f.git("-C", f.repo, "remote", "set-url", "origin", "git@github.com:work/app.git")
		f.write("autonomy.conf", "ship work/*\n")
		f.checks("[" + checkPassed + "]")
		f.guard(`gh pr merge 3 --squash`).deny()
		f.guard(`gh pr create --title t --body b`).deny()
	}},
	{"ship-unprotected: a line for another repository, or a glob, leaves this one strict", func(f *fx) {
		f.git("-C", f.repo, "remote", "set-url", "origin", "git@github.com:work/app.git")
		f.checks("[" + checkPassed + "]")
		for _, line := range []string{"ship-unprotected work/other", "ship-unprotected work/*", "ship-unprotected *"} {
			f.write("autonomy.conf", line+"\n")
			f.guard(`gh pr merge 3 --squash`).deny()
		}
	}},
	{"ship-unprotected: non-draft PR, ready and a merge whose checks passed are allowed", func(f *fx) {
		f.unprotectedRepo()
		f.checks("[" + checkPassed + "," + checkSkipped + "," + statusPassed + "]")
		f.guard(`gh pr create --title t --body b`).allow()
		f.guard(`gh pr ready 3`).allow()
		f.guard(`gh pr merge 3 --squash --delete-branch`).allow()
		f.guard(`gh pr merge https://github.com/work/app/pull/3 --squash`).allow()
		f.guard(`gh pr merge --squash`).allow()
		f.guard(`gh pr merge 4 -R work/app --squash`).allow()
		log, _ := os.ReadFile(join(f.tmp, "gh.log"))
		pin := " --match-head-commit " + headSHA + "\n"
		for _, want := range []string{"pr view --json headRefOid,statusCheckRollup 3\n", "pr merge 3 --squash --delete-branch" + pin,
			"pr view --json headRefOid,statusCheckRollup\n", "pr merge --squash" + pin,
			"pr view --json headRefOid,statusCheckRollup 4 -R work/app\n", "pr merge 4 -R work/app --squash" + pin} {
			if !strings.Contains(string(log), want) {
				f.t.Fatalf("gh.log lacks %q:\n%s", want, log)
			}
		}
	}},
	{"ship-unprotected: a merge is denied unless every check passed", func(f *fx) {
		f.unprotectedRepo()
		for _, rollup := range []string{
			"[" + checkPassed + "," + checkFailed + "]",
			"[" + checkRunning + "]",
			"[" + checkPassed + "," + statusWaits + "]",
			"[]",
			"[" + checkSkipped + "]",
			`[{"__typename":"Other","name":"x"}]`,
		} {
			f.checks(rollup)
			f.guard(`gh pr merge 3 --squash`).deny()
			f.guard(`gh pr merge 3 --auto --squash`).deny()
		}
		f.checks("[" + checkFailed + "]")
		f.guard(`gh pr merge 3 --squash`).deny()
		if !strings.Contains(f.out, "lint") {
			f.t.Fatalf("the reason does not name the failed check: %q", f.out)
		}
		f.guard(`gh pr merge 3 --disable-auto=false --squash`).deny()
	}},
	{"ship-unprotected: the merge is pinned to the head whose checks passed", func(f *fx) {
		f.unprotectedRepo()
		f.checks("[" + checkPassed + "]")
		f.guard(`gh pr merge 3 --squash --match-head-commit ` + headSHA).allow()
		f.guard(`gh pr merge 3 --squash --match-head-commit=` + headSHA).allow()
		log, _ := os.ReadFile(join(f.tmp, "gh.log"))
		if strings.Count(string(log), headSHA) != 2 || !strings.Contains(string(log), "pr merge 3 --squash --match-head-commit "+headSHA+"\n") {
			f.t.Fatalf("a given --match-head-commit is not passed on as it is:\n%s", log)
		}
		f.guard(`gh pr merge 3 --squash --match-head-commit ffffffffffffffffffffffffffffffffffffffff`).deny()
		f.guard(`gh pr merge 3 --squash --match-head-commit ` + headSHA[:7]).deny()
		f.guard(`gh pr merge --squash -- 3`).deny()
		f.guard(`gh pr merge 3 --squash --auto`).deny()
		f.guard(`gh pr merge 3 --squash --subject`).deny()
		f.guard(`gh pr merge 3 --squash -t`).deny()
		f.write("home/.config/gh/config.yml", "aliases:\n    m: pr merge -t $1 -b $2\n    sq: pr merge --squash\n")
		home := join(f.tmp, "home")
		f.env.Home = &home
		f.extraEnv = append(f.extraEnv, "GH_CONFIG_DIR="+join(home, ".config/gh"))
		f.guard(`gh m`).deny()
		f.guard(`gh sq 3`).deny()
		f.write("checks.json", `{"statusCheckRollup":[`+checkPassed+`]}`)
		f.guard(`gh pr merge 3 --squash`).deny()
		f.write("checks.json", `{"headRefOid":"abc","statusCheckRollup":[`+checkPassed+`]}`)
		f.guard(`gh pr merge 3 --squash`).deny()
	}},
	{"ship-unprotected: a merge is denied when the checks cannot be read", func(f *fx) {
		f.unprotectedRepo()
		f.checks("[" + checkPassed + "]")
		f.write("gh.fail", "")
		f.guard(`gh pr merge 3 --squash`).deny()
		f.write("checks.json", "not json")
		_ = os.Remove(join(f.tmp, "gh.fail"))
		f.guard(`gh pr merge 3 --squash`).deny()
	}},
	{"ship-unprotected: merging through the API is denied", func(f *fx) {
		f.unprotectedRepo()
		f.checks("[" + checkPassed + "]")
		f.guard(`gh api -X PUT repos/work/app/pulls/3/merge`).deny()
		f.guard(`gh api graphql -f query='mutation { mergePullRequest(input: {pullRequestId: "x"}) { clientMutationId } }'`).deny()
	}},
	{"ship-unprotected: pushing to the default branch and force pushes are still denied", func(f *fx) {
		f.unprotectedRepo()
		f.checks("[" + checkPassed + "]")
		f.guard(`git push origin main`).deny()
		f.guard(`git push --force origin feature/x`).deny()
		f.guard(`git push origin +feature/x`).deny()
		f.guard(`git push --force-with-lease origin feature/x`).deny()
	}},
	{"ship cwd: gh -R naming another repo is judged as that repo", func(f *fx) {
		f.shipRepo()
		f.guard(`gh pr merge 3 -R work/app`).deny()
		f.guard(`gh pr merge 3 -sR work/app`).deny()
		f.guard(`gh pr merge 3 -sdR work/app`).deny()
		f.guard(`gh pr merge 3 -sR me/app`).allow()
	}},
	{"ship cwd: cd into a strict repo is judged as that repo", func(f *fx) {
		f.shipRepo()
		work := f.newRepo("work", "https://github.com/work/app.git")
		f.guard("cd " + work + " && gh pr merge 3").deny()
	}},
	{"ship cwd: a later cd into a strict repo is judged as that repo", func(f *fx) {
		f.shipRepo()
		work := f.newRepo("work", "https://github.com/work/app.git")
		f.guard("S=" + work + "; cd $S && gh pr merge 3").deny()
		f.guard("export X=1; cd " + work + " && gh pr create --title t --body b").deny()
	}},
	{"strict cwd: a later cd into a ship repo is judged as that repo", func(f *fx) {
		ship := f.newRepo("ship", "git@github.com:me/app.git")
		f.write("autonomy.conf", "ship me/*\n")
		f.guard("S=" + ship + "; cd $S && gh pr merge 3 --squash").allow()
	}},
	{"a PR command whose repository cannot be followed is denied unless -R names it", func(f *fx) {
		f.shipRepo()
		f.guard(`cd "$(mktemp -d)" && gh pr merge 3`).deny()
		f.guard(`cd "$(mktemp -d)" && gh pr merge 3 -R me/app`).allow()
		f.guard(`cd "$(mktemp -d)" && gh pr view 3`).allow()
	}},
	{"strict: every PR command on the line is judged", func(f *fx) {
		f.guard(`gh pr create --title a --body b; gh pr create --draft --title c --body d`).deny()
	}},
	{"a commit in a directory that cannot be followed is not denied for that", func(f *fx) {
		f.guard(`D="$(mktemp -d)"; cd "$D" && git init -q && git commit -q --allow-empty -m init`).allow()
	}},
	{"the tracked-docs test runs where the commit runs", func(f *fx) {
		f.in("/", "X=1; cd "+f.repo+` && git commit -m "plan is in docs/plans/features/x.md"`).deny()
		f.in("/", "X=1; cd "+f.repo+` && git commit -m "record the result in docs/log/tracked.md"`).allow()
	}},
	{"strict: a PR command closed by a parenthesis or followed by a redirection is judged", func(f *fx) {
		f.guard(`(gh pr merge)`).deny()
		f.guard(`out=$(gh pr ready)`).deny()
		f.guard(`gh pr merge>/dev/null`).deny()
		f.guard(`gh pr new --title t --body b`).deny()
	}},
	{"ship cwd: a cd inside a command substitution into a strict repo is followed", func(f *fx) {
		f.shipRepo()
		work := f.newRepo("work", "https://github.com/work/app.git")
		f.guard("url=$(cd " + work + " && gh pr create --title t --body b)").deny()
		f.guard("if cd " + work + "; then gh pr merge 3 --squash; fi").deny()
	}},
	{"a gh message command whose directory cannot be followed is denied", func(f *fx) {
		f.write(f.repo+"/body.md", "see docs/reviews/r.md\n")
		f.guard(`W=$(pwd); cd "$W" && gh pr create --draft --title t --body-file body.md`).deny()
		f.guard(`W=$(pwd); cd "$W" && gh pr comment 3 --body "plan is in docs/plans/features/x.md"`).deny()
	}},
	{"the hint for gh api does not offer -R", func(f *fx) {
		f.shipRepo()
		f.guard(`cd "$(mktemp -d)" && gh api -X PUT repos/{owner}/{repo}/pulls/3/merge`).deny()
		if strings.Contains(f.out, "-R") {
			f.t.Fatalf("the hint offers -R: %q", f.out)
		}
	}},
	{"ship cwd: -R after a command substitution still names the repository", func(f *fx) {
		f.shipRepo()
		f.guard(`gh pr merge $(gh pr view 3 --json number -q .number) -R work/app`).deny()
		f.guard(`gh pr ready $(gh pr view --json number -q .number) -R work/app`).deny()
		f.guard(`gh pr merge $(gh pr view 3 --json number -q .number) -R me/app`).allow()
		f.guard(`gh api x $(gh pr merge 3 -R work/app)`).deny()
	}},
	{"ship cwd: a substitution inside a subshell does not hide where the subshell opens", func(f *fx) {
		f.shipRepo()
		f.guard(`(gh pr merge $(gh pr view 3 --json number -q .number) -R me/app | cat)`).allow()
		f.guard(`(gh pr merge $(gh pr view 3 --json number -q .number) -R work/app | cat)`).deny()
		f.guard(`(echo $(date) && gh pr merge 3 -R work/app)`).deny()
	}},
	{"a PR command whose arguments are cut by a pipe inside a substitution is denied", func(f *fx) {
		f.shipRepo()
		f.guard(`gh pr merge $(gh pr list --json number -q '.[0].number' | head -1) -R work/app --squash`).deny()
		f.guard(`echo $(gh pr merge 3 -R me/app) $(true && true)`).allow()
	}},
	{"strict: --draft after a command substitution is seen", func(f *fx) {
		f.guard(`gh pr create --title $(echo t) --body b --draft`).allow()
	}},
	{"ship cwd: a strict directory entered in one substitution does not carry into the next, nor is the next one's own lost", func(f *fx) {
		ship := f.newRepo("ship", "git@github.com:me/app.git")
		f.write("autonomy.conf", "ship me/*\n")
		f.guard("echo $(cd " + ship + " && pwd) $(true && gh pr merge 3)").deny()
		f.guard("echo $(cd " + ship + " && pwd) $(true && gh pr create --title t --body b)").deny()
		f.in(ship, "echo $(true && true) $(cd "+f.repo+" && gh pr merge 3)").deny()
		f.in(ship, "echo $(cd "+f.repo+" && pwd) $(true && gh pr merge 3)").allow()
	}},
	{"ship cwd: a PR command inside a case statement is judged where it runs", func(f *fx) {
		f.shipRepo()
		f.guard(`case x in x) gh pr merge 3 -R work/app ;; esac`).deny()
		f.guard(`case x in x) gh pr merge 3 -R me/app ;; esac`).allow()
		f.guard(`case x in x) gh pr merge 3 ;; esac`).allow()
	}},

	// --- gh api writes carry outbound text --------------------------------------
	{"api: a read-only gh api call is allowed", func(f *fx) {
		f.guard(`gh api repos/o/r/pulls/1/comments`).allow()
		f.guard(`gh api --paginate repos/o/r/pulls/1/comments --jq '.[] | select(.body | test("H001"))'`).allow()
	}},
	{"a file read into a message written after -m is checked as the file, not as its path", func(f *fx) {
		f.write("home/clean.md", "fix x\n")
		f.write("home/leak.md", "fix H001\n")
		home := join(f.tmp, "home")
		f.env.Home = &home
		f.guard(`git commit -m"$(cat ~/clean.md)"`).allow()
		f.guard(`git commit -m"$(cat ~/leak.md)"`).deny()
	}},
	{"api: fields bundled after a boolean short option are checked", func(f *fx) {
		f.write("body.md", "fixed H001\n")
		f.guard("gh api repos/o/r/issues/1/comments -iF body=@" + f.tmp + "/body.md").deny()
		f.guard("gh api repos/o/r/issues/1/comments -iFbody=@" + f.tmp + "/body.md").deny()
		f.guard(`gh api repos/o/r/issues/1/comments -iFbody=H001`).deny()
		f.guard(`gh api repos/o/r/issues/1/comments -if body=H001`).deny()
		f.guard(`gh api -X GET -XPOST repos/o/r/issues/1/comments -f body=H001`).deny()
		f.guard(`gh api -XPOST -X GET repos/o/r/issues/1/comments -f body=H001`).deny()
		f.write("clean.md", "fixed in abc123\n")
		f.guard("gh api repos/o/r/issues/1/comments -iF body=@" + f.tmp + "/clean.md").allow()
	}},
	{"api: GET with query fields is not a write", func(f *fx) {
		f.guard(`gh api -X GET search/issues -f q="repo:o/r H001"`).allow()
	}},
	{"api: a field with a local path is denied", func(f *fx) {
		f.guard(`gh api --method POST repos/o/r/issues/1/comments -f body="see /Users/alice/foo"`).deny()
	}},
	{"api: a typed field with a review ID is denied", func(f *fx) {
		f.guard(`gh api repos/o/r/issues/1/comments -F body=H001`).deny()
		f.guard(`gh api repos/o/r/issues/1/comments -F body="H001 fixed"`).deny()
		f.guard(`gh api repos/o/r/issues/1/comments --raw-field=body=H001`).deny()
	}},
	{"api: a clean field is allowed", func(f *fx) {
		f.guard(`gh api --method POST repos/o/r/issues/1/comments -f body="fixed in abc123"`).allow()
	}},
	{"api: an input file citing a review ID, a local path or docs/reviews is denied", func(f *fx) {
		f.write("a.json", `{"body":"fixed H001"}`)
		f.guard("gh api --method POST repos/o/r/pulls/1/comments/9/replies --input " + f.tmp + "/a.json").deny()
		f.write("b.json", `{"body":"see /Users/alice/x.md"}`)
		f.guard("gh api -XPOST repos/o/r/pulls/1/comments/9/replies --input=" + f.tmp + "/b.json").deny()
		f.write("c.json", `{"body":"see docs/reviews/r.md"}`)
		f.guard("gh api --method=post repos/o/r/pulls/1/comments/9/replies --input '" + f.tmp + "/c.json'").deny()
	}},
	{"api: a review ID after a JSON newline escape is denied", func(f *fx) {
		f.write("a.json", `{"body":"done\nH001"}`)
		f.guard("gh api --method POST repos/o/r/issues/1/comments --input " + f.tmp + "/a.json").deny()
	}},
	{"api: an input file citing an untracked docs path is denied", func(f *fx) {
		f.write(f.repo+"/a.json", `{"body":"see docs/plan/x.md"}`)
		f.guard(`gh api --method POST repos/o/r/issues/1/comments --input a.json`).deny()
		f.write(f.repo+"/b.json", `{"body":"see docs/log/tracked.md"}`)
		f.guard(`gh api --method POST repos/o/r/issues/1/comments --input b.json`).allow()
	}},
	{"api: a clean input file under a local path is allowed", func(f *fx) {
		f.write("home/reply.json", `{"body":"fixed in abc123"}`)
		home := join(f.tmp, "home")
		f.env.Home = &home
		f.guard(`gh api --method POST repos/o/r/pulls/1/comments/9/replies --input ~/reply.json`).allow()
	}},
	{"api: an input file written in the same call is read when gh runs", func(f *fx) {
		f.guard(`jq -n '{body:"x"}' >` + f.tmp + "/new.json && gh api --method POST repos/o/r/issues/1/comments --input " + f.tmp + "/new.json").allow()
		f.guard(`jq -n '{body:"fixed H001"}' >` + f.tmp + "/new.json && gh api --method POST repos/o/r/issues/1/comments --input " + f.tmp + "/new.json").deny()
	}},
	{"api: a field read from a file is checked", func(f *fx) {
		f.write("body.md", "fixed H001\n")
		f.guard("gh api repos/o/r/issues/1/comments -F body=@" + f.tmp + "/body.md").deny()
		f.write("clean.md", "fixed in abc123\n")
		f.guard("gh api repos/o/r/issues/1/comments -F body=@" + f.tmp + "/clean.md").allow()
	}},
	{"api: a body piped into --input - is checked", func(f *fx) {
		f.guard(`jq -n --arg b 'fixed H001' '{body:$b}' | gh api --method POST repos/o/r/issues/1/comments --input -`).deny()
		f.guard(`jq -n --arg b 'fixed in abc123' '{body:$b}' | gh api --method POST repos/o/r/issues/1/comments --input -`).allow()
	}},
	{"api: the word --input inside a quoted body is not a flag", func(f *fx) {
		f.guard(`gh api --method POST repos/o/r/issues/1/comments -f body="pass --input reply.json"`).allow()
	}},
	{"api: a field read from stdin is checked through its pipe", func(f *fx) {
		f.guard(`printf 'fixed H001' | gh api repos/o/r/issues/1/comments -F body=@-`).deny()
		f.guard(`printf 'fixed in abc123' | gh api repos/o/r/issues/1/comments -F body=@-`).allow()
		f.write("body.md", "fixed H001\n")
		f.guard("gh api repos/o/r/issues/1/comments -F body=@- <" + f.tmp + "/body.md").deny()
	}},
	{"api: a relative input file is read from the directory its own gh api runs in", func(f *fx) {
		f.write("a/body.json", `{"body":"fixed H001"}`)
		f.write("b/body.json", `{"body":"fixed in abc123"}`)
		f.in("/", "cd "+f.tmp+"/b && gh api repos/o/r/pulls/1; cd "+f.tmp+"/a && gh api --method POST repos/o/r/issues/1/comments --input body.json").deny()
		f.in("/", "cd "+f.tmp+"/a && gh api repos/o/r/pulls/1; cd "+f.tmp+"/b && gh api --method POST repos/o/r/issues/1/comments --input body.json").allow()
		f.in(f.tmp+"/b", `cd "$(mktemp -d)" && gh api --method POST repos/o/r/issues/1/comments --input body.json`).allow()
		f.in("/", "cd "+f.tmp+"/a && gh api repos/o/r/pulls/1; cd "+f.tmp+"/b && gh api --method POST repos/o/r/issues/1/comments --input body.json -f who=$(gh api user -q .login)").allow()
		f.in("/", "cd "+f.tmp+"/b && gh api repos/o/r/pulls/1; cd "+f.tmp+"/a && gh api --method POST repos/o/r/issues/1/comments --input body.json -f who=$(gh api user -q .login)").deny()
	}},
	{"api: an output redirection is not part of what is sent", func(f *fx) {
		f.guard(`gh api graphql -f query='{ viewer { login } }' > /Users/alice/out.json`).allow()
		f.guard(`gh api --method POST repos/o/r/issues/1/comments -f body="fixed in abc123" >/Users/alice/out.json 2>> /Users/alice/err.log`).allow()
		f.guard(`gh pr comment 3 --body "fixed in abc123" &> /Users/alice/out.log`).allow()
		f.guard(`gh api --method POST repos/o/r/issues/1/comments -f body="see /Users/alice/x" > out.json`).deny()
		f.guard("gh pr comment 3 --body-file - > " + f.tmp + "/out.log <<'EOF'\nsee /Users/me/notes.md\nEOF").deny()
		f.guard(`gh api --method POST repos/o/r/issues/1/comments --input - <<< '{"body":"fixed H001"}' > ` + f.tmp + `/out.json`).deny()
	}},
	{"a body read through cat or a substitution is checked", func(f *fx) {
		f.write("leak.md", "see /Users/alice/x\n")
		f.write("clean.md", "fixed in abc123\n")
		f.write("leak.json", `{"body":"fixed H001"}`)
		f.write("clean.json", `{"body":"fixed in abc123"}`)
		f.guard(`gh pr comment 3 --body "$(cat ` + f.tmp + `/leak.md)"`).deny()
		f.guard(`gh pr comment 3 --body "$(cat ` + f.tmp + `/clean.md)"`).allow()
		f.guard(`gh pr comment 3 --body "$(<` + f.tmp + `/leak.md)"`).deny()
		f.guard("gh pr comment 3 --body \"`cat " + f.tmp + "/leak.md`\"").deny()
		f.guard(`cat ` + f.tmp + `/leak.md | gh pr comment 3 --body-file -`).deny()
		f.guard(`cat ` + f.tmp + `/clean.md | gh pr comment 3 --body-file -`).allow()
		f.guard(`cat ` + f.tmp + `/leak.json | gh api --method POST repos/o/r/issues/1/comments --input -`).deny()
		f.guard(`cat ` + f.tmp + `/clean.json | gh api --method POST repos/o/r/issues/1/comments --input -`).allow()
		f.guard(`gh api --method POST repos/o/r/issues/1/comments -f body="$(cat ` + f.tmp + `/leak.md)"`).deny()
		f.guard(`gh api --method POST repos/o/r/issues/1/comments -f body="$(cat ` + f.tmp + `/clean.md)"`).allow()
		f.in(f.tmp, `gh pr comment 3 --body "$(cat leak.md)"`).deny()
		f.guard(`gh pr comment 3 --body 'run $(cat nofile) to see it'`).allow()
		f.guard(`gh pr comment 3 --body "$(cat "$F")"`).allow()
		f.guard(`F=` + f.tmp + `/leak.md; gh pr comment 3 --body "$(cat "$F")"`).deny()
		f.guard(`echo x > ` + f.tmp + `/clean.md && gh pr comment 3 --body "$(cat ` + f.tmp + `/clean.md)"`).allow()
		f.guard(`echo H001 > ` + f.tmp + `/fresh.md && gh pr comment 3 --body "$(cat ` + f.tmp + `/fresh.md)"`).deny()
		f.guard(`echo x > ` + f.tmp + `/clean.json && cat ` + f.tmp + `/clean.json | gh api --method POST repos/o/r/issues/1/comments --input -`).allow()
		f.guard(`gh pr create --draft --title $(echo t) --body "$(git log -1 --format=%b)"`).allow()
		f.guard(`gh pr comment 3 --body "run \$(cat nofile) to see it"`).allow()
		f.guard("gh pr comment 3 --body \"run \\`cat nofile\\` to see it\"").allow()
		f.guard(`gh pr comment 3 --body "$(cat '` + f.tmp + `/clean.md')"`).allow()
		f.guard(`gh pr comment 3 --body "$(cat '` + f.tmp + `/leak.md')"`).deny()
	}},
	{"a clean body read through cat from a local path is allowed", func(f *fx) {
		f.write("home/clean.md", "fixed in abc123\n")
		f.write("home/leak.md", "fixed H001\n")
		home := join(f.tmp, "home")
		f.env.Home = &home
		f.guard(`gh pr comment 3 --body "$(cat ~/clean.md)"`).allow()
		f.guard(`cat ~/clean.md | gh pr comment 3 --body-file -`).allow()
		f.guard(`gh api --method POST repos/o/r/issues/1/comments -F body=@- < ~/clean.md`).allow()
		f.guard(`gh pr comment 3 --body "$(cat ~/leak.md)"`).deny()
		f.guard(`< ~/leak.md gh pr comment 3 --body-file -`).deny()
		f.guard(`< ~/clean.md gh pr comment 3 --body-file -`).allow()
		f.guard(`< ~/leak.md gh api --method POST repos/o/r/issues/1/comments -F body=@-`).deny()
	}},
	{"ship cwd: a repository named by an attached -R, a PR URL, GH_REPO or an API path is judged as that repo", func(f *fx) {
		f.shipRepo()
		f.guard(`gh pr merge 3 -Rwork/app`).deny()
		f.guard(`gh pr merge https://github.com/work/app/pull/3 --squash`).deny()
		f.guard(`GH_REPO=work/app gh pr merge 3`).deny()
		f.guard(`export GH_REPO=work/app; gh pr merge 3`).deny()
		f.guard(`gh api -X PUT repos/work/app/pulls/3/merge`).deny()
		f.guard(`gh api -X PUT /repos/work/app/pulls/3/merge`).deny()
		f.guard(`GH_REPO=work/app; gh pr merge 3`).allow()
		f.guard(`gh pr merge 3 --subject https://github.com/work/app/pull/9`).deny()
		f.guard(`gh pr merge https://github.com/work/app/pull/3 -R me/app`).deny()
		f.guard(`gh pr merge "https://github.com/work/app/pull/3"`).deny()
		f.guard(`gh api -X PUT "repos/work/app/pulls/3/merge"`).deny()
		f.guard(`GH_REPO="work/app" gh pr merge 3`).deny()
		f.guard(`gh api -X PATCH repos/work/app/pulls/3 -F draft=false`).deny()
		f.guard(`gh pr merge 3 -R "$R"`).deny()
		f.guard(`gh api -X PATCH repos/me/app/pulls/3 -F draft=false`).allow()
		f.guard(`gh pr merge 3 -Rme/app`).allow()
		f.guard(`gh pr merge https://github.com/me/app/pull/3 --squash`).allow()
		f.guard(`GH_REPO=me/app gh pr merge 3`).allow()
		f.guard(`gh api -X PUT repos/me/app/pulls/3/merge`).allow()
		f.guard(`gh api -X PUT repos/{owner}/{repo}/pulls/3/merge`).allow()
	}},
	{"strict cwd: only -R and the GH_REPO gh runs with stand in for the directory's repo", func(f *fx) {
		f.write("autonomy.conf", "ship me/*\n")
		f.guard(`gh pr merge https://github.com/me/app/pull/3`).deny()
		f.guard(`gh api -X PUT repos/me/app/pulls/3/merge`).deny()
		f.guard(`gh pr merge 3 --subject https://github.com/me/app/pull/9`).deny()
		f.guard(`echo GH_REPO=me/app; gh pr merge 3`).deny()
		f.guard(`GH_REPO=me/app true; gh pr merge 3`).deny()
		f.guard(`GH_REPO=me/app; gh pr merge 3`).deny()
		f.guard(`gh api -X PUT repos/{owner}/{repo}/pulls/3/merge -f x=/repos/me/app`).deny()
		f.guard(`gh api graphql -f query='mutation{mergePullRequest(input:{pullRequestId:"x"}){clientMutationId}}' -f n=/repos/me/app`).deny()
		f.guard(`gh pr create --title https://github.com/me/app/pull/1 --body b`).deny()
		f.guard(`gh pr merge 3 -R me/app`).allow()
		f.guard(`GH_REPO=me/app gh pr merge 3`).allow()
		f.guard(`export GH_REPO=me/app; gh pr merge 3`).allow()
		f.guard(`export GH_REPO=me/app; unset GH_REPO; gh pr merge 3`).deny()
		f.guard(`export GH_REPO=me/app; env -u GH_REPO gh pr merge 3`).deny()
		f.guard(`false && export GH_REPO=me/app; gh pr merge 3`).deny()
		f.guard(`if false; then export GH_REPO=me/app; fi; gh pr merge 3`).deny()
		f.guard(`gh pr merge 3 -Rme/app`).allow()
		f.guard(`gh pr merge 3 --subject -Rme/app`).deny()
		f.guard(`gh api -X PUT repos/{owner}/{repo}/pulls/3/merge -q -Rme/app`).deny()
	}},
	{"ship: a protection record older than 7 days or dated in the future is strict", func(f *fx) {
		f.shipRepo()
		record := func(at int64) { f.write("data/ship-ready/me__app", strconv.FormatInt(at, 10)+"\n") }
		record(f.env.Now - 604801)
		f.guard(`gh pr merge 3`).deny()
		record(f.env.Now + 3600)
		f.guard(`gh pr merge 3`).deny()
		record(f.env.Now - 604800 + 3600)
		f.guard(`gh pr merge 3`).allow()
	}},
}

func TestNULInCommandIsDropped(t *testing.T) {
	f := newFx(t)
	done := make(chan struct{})
	go func() {
		f.guard("gh pr comment 1 --body \"\x000\x00\"")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the guard did not return for a command holding NULs")
	}
	f.allow()
}

func TestGuard(t *testing.T) {
	seen := map[string]bool{}
	for _, tc := range guardTests {
		if seen[tc.name] {
			t.Fatalf("two tests named %q", tc.name)
		}
		seen[tc.name] = true
		tc := tc
		t.Run(tc.name, func(t *testing.T) { tc.body(newFx(t)) })
	}
}
