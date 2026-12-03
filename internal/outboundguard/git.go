package outboundguard

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// gitValued are git's global options that take the next word as their value
// when they are not written --name=value.
var gitValued = map[string]bool{"-C": true, "-c": true, "--git-dir": true, "--work-tree": true,
	"--namespace": true, "--config-env": true, "--attr-source": true, "--super-prefix": true}

// gitSplit returns the index of git's subcommand in args, after its global
// options; len(args) when there is none.
func gitSplit(args []string) int {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") || a == "-" {
			return i
		}
		if a == "--" {
			return i + 1
		}
		if gitValued[a] {
			i++
		}
	}
	return len(args)
}

// gitBuiltins are git commands an alias cannot stand for; any other word may
// be an alias of push.
var gitBuiltins = map[string]bool{}

func init() {
	for _, c := range strings.Fields(`add am annotate apply archive bisect blame branch bundle cat-file check-attr
		check-ignore check-mailmap check-ref-format checkout checkout-index cherry cherry-pick clean clone column
		commit commit-graph commit-tree config count-objects credential describe diff diff-files diff-index
		diff-tree difftool fetch fetch-pack for-each-ref for-each-repo format-patch fsck gc grep hash-object help
		index-pack init interpret-trailers log ls-files ls-remote ls-tree maintenance merge merge-base merge-file
		merge-tree mktag mktree mv name-rev notes pack-objects pack-refs prune pull push range-diff read-tree
		rebase reflog remote repack replace reset restore rev-list rev-parse revert rm shortlog show show-branch
		show-ref sparse-checkout stash status stripspace submodule switch symbolic-ref tag unpack-objects
		update-index update-ref var verify-commit verify-pack verify-tag version whatchanged worktree write-tree`) {
		gitBuiltins[c] = true
	}
}

// gitAlias returns the words an alias stands for, through runGit, which runs
// git with the call's global options; nil when sub is not an alias or is a
// shell alias (the git it runs comes back through the shim).
func gitAlias(sub string, runGit func(args ...string) (string, bool)) []string {
	if gitBuiltins[sub] {
		return nil
	}
	v, ok := runGit("config", "--get", "alias."+sub)
	if !ok || v == "" {
		return nil
	}
	if strings.HasPrefix(v, "!") {
		if strings.Contains(v, "--no-veri") {
			decide("deny", "alias "+sub+" は --no-verify で git の検査を飛ばす。alias を使わず git のコマンドを直接書く")
		}
		return nil
	}
	return splitWords(v)
}

// LeaseEnv is the variable the git shim sets to "1" for a push given
// --force-with-lease and removes for any other call. The pre-push hook lets
// such a push rewind a branch whose open pull requests are drafts, and asks
// every branch it updates for one.
const LeaseEnv = "MY_GUARD_FORCE_WITH_LEASE"

// JudgeGit returns why git may not run with c, or "", and whether the call is
// a push given --force-with-lease. realGit is the git the shim runs; the
// guard asks it for the call's aliases.
func JudgeGit(c *Call, realGit string) (reason string, lease bool) {
	runGit := func(extra ...string) (string, bool) {
		args := append(append([]string{}, c.Args[:gitSplit(c.Args)]...), extra...)
		cmd := exec.Command(realGit, args...)
		cmd.Dir = c.Dir
		out, err := cmd.Output()
		return strings.TrimRight(string(out), "\n"), err == nil
	}
	reason = judged(func() { lease = judgeGitArgs(c.Args, runGit) })
	return reason, lease
}

func judgeGitArgs(args []string, runGit func(args ...string) (string, bool)) bool {
	i := gitSplit(args)
	if i >= len(args) {
		return false
	}
	sub, rest := args[i], args[i+1:]
	for depth := 0; depth < 10; depth++ {
		exp := gitAlias(sub, runGit)
		if len(exp) == 0 {
			break
		}
		sub, rest = exp[0], append(append([]string{}, exp[1:]...), rest...)
	}
	switch sub {
	case "push":
		return judgePushArgs(rest)
	case "send-pack", "http-push":
		decide("deny", "git "+sub+" は pre-push の検査を通らない。git push を使う")
	}
	return false
}

// longOption reports whether name, possibly abbreviated as git allows, is a
// prefix of one of opts.
func longOption(name string, opts ...string) bool {
	for _, o := range opts {
		if strings.HasPrefix(o, name) {
			return true
		}
	}
	return false
}

// judgePushArgs denies the push options and refspecs that force without a
// lease, delete, push more than one branch or skip the pre-push hook,
// whatever the push would change, and reports whether the push is given
// --force-with-lease. Whether such a push may go is for the pre-push hook,
// which sees the branches it really updates.
func judgePushArgs(args []string) (lease bool) {
	words := toWords(args)
	for _, o := range gitPushGrammar.options(words) {
		tok := words[o.first].text
		if o.long && len(o.name) > len("force") && longOption(o.name, "force-with-lease", "force-if-includes") {
			lease = lease || longOption(o.name, "force-with-lease")
			continue
		}
		if (!o.long && (o.name == "f" || o.name == "d")) || (o.long && o.name != "" && (longOption(o.name, "force", "mirror", "all", "branches", "delete", "prune") ||
			len(o.name) >= len("no-veri") && strings.HasPrefix("no-verify", o.name))) {
			decide("deny", "git push "+tok+" は使わない（取り消せない、既定の branch に及ぶ、または検査を飛ばす）。draft PR の branch を書き換えるときは --force-with-lease を使う")
		}
	}
	for k, n := range arguments(words, gitPushGrammar.options(words)) {
		tok := words[n].text
		switch {
		case strings.HasPrefix(tok, "+"):
			decide("deny", "+ 付きの refspec は force-push になる。draft PR の branch を書き換えるときは --force-with-lease を使う")
		case strings.HasPrefix(tok, ":") && k > 0:
			decide("deny", "refspec "+tok+" は remote の branch を消す")
		}
	}
	return lease
}

// ShimArgs returns git's arguments with core.hooksPath set to hooks just
// before the subcommand, after any -c the call gives, so that the guard's
// hooks run whatever the call sets.
func ShimArgs(args []string, hooks string) []string {
	i := gitSplit(args)
	if i >= len(args) {
		return args
	}
	out := append([]string{}, args[:i]...)
	out = append(out, "-c", "core.hooksPath="+hooks)
	return append(out, args[i:]...)
}

func isZero(sha string) bool { return strings.Trim(sha, "0") == "" }

// JudgePrePush returns why the push git is about to make may not go, or "".
// c.Args are the remote's name and URL, standard input the refs git sends,
// one `<local ref> <local sha> <remote ref> <remote sha>` per line.
func JudgePrePush(c *Call, env Env) string {
	g := &guard{env: env}
	return judged(func() { g.prePush(c) })
}

func (g *guard) prePush(c *Call) {
	remote := ""
	if len(c.Args) > 0 {
		remote = c.Args[0]
	}
	named := false
	if names, ok := git(c.Dir, "remote"); ok {
		for _, n := range strings.Split(names, "\n") {
			named = named || n == remote
		}
	}
	protected := []string{"main", "master"}
	if named {
		if ref, _ := git(c.Dir, "symbolic-ref", "--quiet", "refs/remotes/"+remote+"/HEAD"); ref != "" {
			protected = append(protected, ref[strings.LastIndexByte(ref, '/')+1:])
		}
	}
	lease := c.Getenv(LeaseEnv) == "1"
	for _, l := range strings.Split(c.input(), "\n") {
		f := strings.Fields(l)
		if len(f) != 4 {
			continue
		}
		localSHA, remoteRef, remoteSHA := f[1], f[2], f[3]
		if isZero(localSHA) {
			decide("deny", "remote の "+remoteRef+" を消す push はしない")
		}
		if b, ok := strings.CutPrefix(remoteRef, "refs/heads/"); ok {
			for _, p := range protected {
				if b == p {
					decide("deny", "既定の branch（"+b+"）へは push しない。作業 branch から PR を出す")
				}
			}
		}
		rewinds := false
		if !isZero(remoteSHA) {
			if _, ok := git(c.Dir, "cat-file", "-e", remoteSHA+"^{commit}"); !ok {
				decide("deny", "remote の "+remoteRef+" に手元にない commit がある。fetch して取り込んでから push する")
			}
			_, ok := git(c.Dir, "merge-base", "--is-ancestor", remoteSHA, localSHA)
			rewinds = !ok
		}
		if rewinds && !lease {
			decide("deny", "remote の "+remoteRef+" を巻き戻す push は --force-with-lease を付けたときだけ行う（push 先 branch の open な PR が draft のときに限る）")
		}
		if lease {
			draftOnly(c, remote, named, remoteRef)
		}
		g.pushedMessages(c.Dir, localSHA, remoteSHA)
	}
}

// GhPath is the gh the pre-push hook asks for a branch's pull requests: the
// real one, not the shim in front of it. Empty when there is none.
var GhPath string

var remoteRepo = regexp.MustCompile(`^(?:[a-z][a-z0-9+.-]*://(?:[^@/:]+@)?([A-Za-z0-9][A-Za-z0-9.-]*)(?::[0-9]+)?/|(?:[^@/:]+@)?([A-Za-z0-9][A-Za-z0-9.-]*):)([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+?)(?:\.git)?/?$`)

// pushedRepo returns the host and owner/name of the repository url names,
// ok false when url is a local path or names no repository.
func pushedRepo(url string) (host, slug string, ok bool) {
	m := remoteRepo.FindStringSubmatch(url)
	if m == nil {
		return "", "", false
	}
	return m[1] + m[2], m[3] + "/" + m[4], true
}

// draftOnly denies a push with --force-with-lease to remoteRef unless it is
// a branch whose open pull requests in the pushed repository are all drafts,
// at least one of them. The repository is the URL the push goes to; when
// that is a local path, which is not GitHub, it is the URL the remote is
// configured with before git rewrites it. Whatever cannot be checked is
// denied.
func draftOnly(c *Call, remote string, named bool, remoteRef string) {
	const why = "--force-with-lease の push は push 先 branch の open な PR が draft のときだけ行う。"
	b, ok := strings.CutPrefix(remoteRef, "refs/heads/")
	if !ok {
		decide("deny", why+remoteRef+" は branch ではない")
	}
	url := ""
	if len(c.Args) > 1 {
		url = c.Args[1]
	}
	host, slug, ok := pushedRepo(url)
	if !ok && named && (strings.HasPrefix(url, "/") || strings.HasPrefix(url, "file://")) {
		configured, found := git(c.Dir, "config", "--get", "remote."+remote+".pushurl")
		if !found {
			configured, _ = git(c.Dir, "config", "--get", "remote."+remote+".url")
		}
		host, slug, ok = pushedRepo(configured)
	}
	if !ok {
		decide("deny", why+"push 先の GitHub repository が分からない（"+url+"）")
	}
	if GhPath == "" {
		decide("deny", why+"gh が shim の後の PATH になく、PR を確かめられない")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, GhPath, "pr", "list", "-R", host+"/"+slug, "--head", b, "--state", "open",
		"--json", "isDraft,headRefName,headRepository", "--limit", "100")
	cmd.Dir = c.Dir
	out, err := cmd.Output()
	var prs []struct {
		IsDraft        bool   `json:"isDraft"`
		HeadRefName    string `json:"headRefName"`
		HeadRepository struct {
			NameWithOwner string `json:"nameWithOwner"`
		} `json:"headRepository"`
	}
	if err != nil || json.Unmarshal(out, &prs) != nil {
		decide("deny", why+slug+" の "+b+" の PR を確かめられない（gh pr list が失敗した）")
	}
	found := false
	for _, pr := range prs {
		if pr.HeadRefName != b || !strings.EqualFold(pr.HeadRepository.NameWithOwner, slug) {
			continue
		}
		if !pr.IsDraft {
			decide("deny", why+slug+" の "+b+" の PR は ready for review になっている")
		}
		found = true
	}
	if !found {
		decide("deny", why+slug+" の "+b+" に open な PR がない")
	}
}

// pushedMessages applies the leak check to the message of every commit the
// push sends that no remote-tracking branch holds yet. A docs/ path counts as
// tracked when the pushed commit has it.
func (g *guard) pushedMessages(dir, localSHA, remoteSHA string) {
	args := []string{"log", "-z", "--format=%B", localSHA, "--not", "--remotes"}
	if !isZero(remoteSHA) {
		args = append(args, remoteSHA)
	}
	out, ok := git(dir, args...)
	if !ok {
		return
	}
	tracked := func(p string) bool {
		_, ok := git(dir, "cat-file", "-e", localSHA+":"+strings.TrimSuffix(p, "/"))
		return ok
	}
	for _, msg := range strings.Split(out, "\x00") {
		if r := g.leakReasonIn(strings.TrimRight(msg, "\n"), tracked); r != "" {
			decide("deny", "push する commit の message: "+r)
		}
	}
}

// JudgeCommitMsg returns why the commit message in the file c.Args[0] may not
// be used, or "". Comment lines and a verbose diff below the scissors line
// are left out, as git leaves them out of the commit.
func JudgeCommitMsg(c *Call, env Env) string {
	g := &guard{env: env}
	return judged(func() {
		if len(c.Args) == 0 {
			return
		}
		data, err := os.ReadFile(c.path(c.Args[0]))
		if err != nil {
			return
		}
		comment := "#"
		if v, ok := git(c.Dir, "config", "core.commentChar"); ok && v != "" && v != "auto" {
			comment = v
		}
		var lines []string
		for _, l := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(l, comment+" ------------------------ >8 ------------------------") {
				break
			}
			if !strings.HasPrefix(l, comment) {
				lines = append(lines, l)
			}
		}
		if r := g.leakReason(strings.Join(lines, "\n"), c.Dir); r != "" {
			decide("deny", "commit message: "+r)
		}
	})
}
