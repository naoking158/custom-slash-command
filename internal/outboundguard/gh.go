package outboundguard

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
)

// Call is one run of git or gh as the shim or a git hook sees it: the
// arguments after the program name with every expansion done, the
// environment and working directory it runs with, and its standard input,
// read at most once.
type Call struct {
	Args   []string
	Dir    string
	Getenv func(string) string
	// Extra is what the judgment adds to the arguments the real program
	// runs with: the head a merge in a ship-unprotected repository is pinned
	// to.
	Extra []string
	stdin func() []byte
	read  bool
	data  []byte
}

// NewCall returns a Call whose standard input is read by stdin when the
// judgment needs it.
func NewCall(args []string, dir string, getenv func(string) string, stdin func() []byte) *Call {
	return &Call{Args: args, Dir: dir, Getenv: getenv, stdin: stdin}
}

// Stdin returns standard input, and whether the judgment read it: the
// caller then hands these bytes on to the real program.
func (c *Call) Stdin() ([]byte, bool) { return c.data, c.read }

func (c *Call) input() string {
	if !c.read {
		c.read = true
		if c.stdin != nil {
			c.data = c.stdin()
		}
	}
	return strings.TrimRight(strings.ReplaceAll(string(c.data), "\x00", ""), "\n")
}

// path resolves a file argument against the call's directory.
func (c *Call) path(f string) string {
	if filepath.IsAbs(f) {
		return f
	}
	return filepath.Join(c.Dir, f)
}

// readArg reads a file argument as gh reads it; the names isStdin knows are
// standard input.
func (c *Call) readArg(f string) string {
	if isStdin(f) {
		return c.input()
	}
	return readBody(c.path(f))
}

// msysStdin is what Git Bash makes of /dev/stdin and /dev/fd/0 in the
// arguments of a Windows program: it follows the links, whose last one names
// the process.
var msysStdin = regexp.MustCompile(`^/proc/[0-9]+/fd/0$`)

// isStdin reports whether a file argument names standard input.
func isStdin(f string) bool {
	switch f {
	case "-", "/dev/stdin", "/dev/fd/0", "/proc/self/fd/0":
		return true
	}
	return runtime.GOOS == "windows" && msysStdin.MatchString(f)
}

// judged runs check and returns the reason it denied, or "".
func judged(check func()) (reason string) {
	defer func() {
		if r := recover(); r != nil {
			d, ok := r.(decided)
			if !ok {
				panic(r)
			}
			reason = d.d.reason
		}
	}()
	check()
	return ""
}

// JudgeGh returns why gh may not run with c, or "".
func JudgeGh(c *Call, env Env) string {
	g := &guard{env: env}
	return judged(func() { g.gh(c, commandFirst(expandGhAlias(c.Args, c.Getenv, env.Home))) })
}

// ghGroups are the gh command groups the guard judges a command of.
var ghGroups = map[string]bool{"pr": true, "issue": true, "release": true, "gist": true, "label": true}

// commandFirst puts gh's group and its command first and every other
// argument after them in order, finding the two as cobra does (stripFlags):
// an empty word is skipped; a flag written --name or -x without a value is
// taken to take the next word unless it is a boolean flag gh has there
// (--help, -h, --version); any other flag takes only its own word. gh reads
// the flags written before the command as the command's own. For api, the
// one command without subcommands the guard judges, only api is put first;
// arguments whose first command word is neither api nor one of ghGroups are
// left as they are.
func commandFirst(args []string) []string {
	var cmds []int
	for i := 0; i < len(args) && len(cmds) < 2; i++ {
		a := args[i]
		switch {
		case a == "":
		case a == "--":
			i = len(args)
		case a == "--help" || a == "-h" || a == "--version":
		case strings.HasPrefix(a, "--") && !strings.Contains(a, "="),
			len(a) == 2 && a[0] == '-':
			i++
		case strings.HasPrefix(a, "-"):
		default:
			cmds = append(cmds, i)
		}
	}
	if len(cmds) > 0 && args[cmds[0]] == "api" {
		cmds = cmds[:1]
	} else if len(cmds) < 2 || !ghGroups[args[cmds[0]]] {
		return args
	}
	var out []string
	for _, i := range cmds {
		out = append(out, args[i])
	}
	for i, a := range args {
		if !slices.Contains(cmds, i) {
			out = append(out, a)
		}
	}
	return out
}

var (
	fullSHA = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
	apiRef  = regexp.MustCompile(`(^|/)git/refs([/?[:space:]]|$)|updateRef|createRef|deleteRef|updateRefs`)
	pullURL = regexp.MustCompile(`https?://[^/[:space:]]+/([^/[:space:]]+/[^/[:space:]]+)/pull/`)
	apiRepo = regexp.MustCompile(`(^|/)repos/([^/[:space:]]+)/([^/?#[:space:]]+)`)
)

// ghText lists the gh commands whose arguments and body files are text they
// send out.
var ghText = map[string]bool{
	"pr create": true, "pr comment": true, "pr edit": true, "pr review": true, "pr close": true,
	"pr reopen": true, "pr merge": true, "issue create": true, "issue comment": true, "issue edit": true,
	"issue close": true, "issue reopen": true, "release create": true, "release edit": true,
	"release upload": true, "gist create": true, "gist edit": true,
}

// ghCommand returns "<group> <command>" for gh's arguments, with the `new`
// spelling of create read as create.
func ghCommand(args []string) string {
	if len(args) < 2 {
		return ""
	}
	sub := args[1]
	if sub == "new" {
		sub = "create"
	}
	return args[0] + " " + sub
}

func toWords(args []string) []word {
	words := make([]word, len(args))
	for i, a := range args {
		words[i] = word{text: a}
	}
	return words
}

func (g *guard) gh(c *Call, args []string) {
	name := ghCommand(args)
	if name == "" {
		return
	}
	gr, known := ghGrammars[name]
	var words []word
	var opts []option
	if known {
		words = toWords(args[2:])
		opts = gr.options(words)
	}
	g.ghLabel(name, args, opts)
	if args[0] == "api" {
		words = toWords(args[1:])
		opts = ghAPIGrammar.options(words)
		g.ghAPI(c, words, opts)
		return
	}
	text := ""
	if ghText[name] {
		text = g.ghBody(c, gr, words, opts)
	}
	g.ghPR(c, name, args, opts, text)
	if text != "" {
		if r := g.leakReason(text, c.Dir); r != "" {
			decide("deny", r)
		}
	}
}

// ghLabel denies adding the approval label human-approved.
func (g *guard) ghLabel(name string, args []string, opts []option) {
	switch name {
	case "pr create", "pr edit", "issue create", "issue edit":
		for _, o := range opts {
			if o.hasValue && o.is("l", "label", "add-label") && strings.Contains(strings.ToLower(o.value), "human-approved") {
				decide("deny", labelReason)
			}
		}
	case "label edit":
		for _, a := range args[2:] {
			if strings.Contains(strings.ToLower(a), "human-approved") {
				decide("deny", labelReason)
			}
		}
	}
}

const labelReason = "label human-approved は人の承認を表す。agent は付けず、人が GitHub の画面で付ける"

// ghBody returns the text a gh command sends: its arguments without the
// options that name files, with the files they name read in their place.
func (g *guard) ghBody(c *Call, gr grammar, words []word, opts []option) string {
	var out []string
	for _, o := range opts {
		switch {
		case o.hasValue && o.is(gr.files...):
			out = append(out, c.readArg(o.value))
		case o.hasValue && o.is("attach"):
			out = append(out, attachText(o.value))
		default:
			for i := o.first; i <= o.last; i++ {
				out = append(out, words[i].text)
			}
			if o.attached {
				out = append(out, o.value)
			}
		}
	}
	args := arguments(words, opts)
	if gr.args == argsFiles && len(args) == 0 {
		out = append(out, c.input())
	}
	for n, i := range args {
		v := words[i].text
		switch {
		case gr.args == argsFiles, gr.args == argsGist && n > 0:
			out = append(out, c.readArg(v))
		case gr.args == argsAssets && n > 0:
			if _, label, ok := strings.Cut(v, "#"); ok {
				out = append(out, label)
			}
		default:
			out = append(out, v)
		}
	}
	return strings.Join(out, "\n")
}

// attachText is what gh puts in the body for an --attach value FILE#ALT: the
// alt text, or the file's name when there is none. The file is an image or a
// video, uploaded as it is.
func attachText(v string) string {
	if file, alt, ok := strings.Cut(v, "#"); ok {
		return alt + "\n" + basename(file)
	}
	return basename(v)
}

// arguments returns the indexes of the words that are neither options nor
// their values.
func arguments(words []word, opts []option) []int {
	taken := make([]bool, len(words))
	for _, o := range opts {
		for i := o.first; i <= o.last; i++ {
			taken[i] = true
		}
	}
	var out []int
	dashes := false
	for i, w := range words {
		switch {
		case taken[i]:
		case w.text == "--" && !dashes:
			dashes = true
		case !dashes && len(w.text) > 1 && w.text[0] == '-':
		default:
			out = append(out, i)
		}
	}
	return out
}

// ghPR denies what a strict repository does not allow. The repositories
// judged are the one gh is told to use (-R / --repo, else GH_REPO, else the
// origin of the directory it runs in) and every other one its arguments name
// (a pull request URL, a repos/OWNER/NAME path): all of them must be ship.
func (g *guard) ghPR(c *Call, name string, args []string, opts []option, text string) {
	reason := ""
	switch name {
	case "pr merge":
		reason = "このリポジトリでは PR をマージしない。draft のまま本人に渡す"
	case "pr ready":
		reason = "PR を ready にしない。ready への変更は本人がセルフレビュー後に行う"
	case "pr create":
		reason = draftReason(opts)
	}
	if reason == "" {
		return
	}
	var repos []string
	for _, o := range opts {
		if o.is("R", "repo") && o.hasValue {
			repos = append(repos, o.value)
		}
	}
	unprotected := g.judgeRepos(c, reason, repos, namedRepos(args))
	if name != "pr merge" {
		return
	}
	if len(unprotected) == 0 {
		return
	}
	const why = "ship-unprotected の repository では、確かめた head にマージを固定する。"
	if !slices.Equal(expandGhAlias(c.Args, c.Getenv, g.env.Home), c.Args) {
		decide("deny", why+"gh の alias では固定できない。gh pr merge と書く")
	}
	if slices.Contains(c.Args, "--") {
		decide("deny", why+"-- の後には --match-head-commit を付けられない。-- を外す")
	}
	gr := ghGrammars[name]
	for _, o := range opts {
		if o.is("auto") {
			decide("deny", why+"--auto は使わない。check が通った今、そのままマージする")
		}
		if !o.hasValue && (o.long && gr.takesValue(o.name) || !o.long && strings.Contains(gr.value, o.name)) {
			decide("deny", why+"値のない "+o.name+" が --match-head-commit を値として取ってしまう")
		}
	}
	selector := ""
	if pos := arguments(toWords(args[2:]), opts); len(pos) > 0 {
		selector = args[2+pos[0]]
	}
	head := ""
	for _, repo := range unprotected {
		if len(repos) == 0 {
			repo = ""
		}
		h := checksPassed(c, repo, selector)
		if head != "" && h != head {
			decide("deny", why+"確かめた PR の head が 1 つに決まらない")
		}
		head = h
	}
	given := false
	for _, o := range opts {
		if o.is("match-head-commit") {
			if !o.hasValue || o.value != head {
				decide("deny", why+"--match-head-commit が確かめた head "+head+" と違う")
			}
			given = true
		}
	}
	if !given {
		c.Extra = append(c.Extra, "--match-head-commit", head)
	}
}

// judgeRepos denies with reason unless every repository gh acts on is ship
// or ship-unprotected, and returns the ship-unprotected ones.
func (g *guard) judgeRepos(c *Call, reason string, repos, also []string) (unprotected []string) {
	targets := repos
	fromDir := false
	if len(targets) == 0 {
		if r := c.Getenv("GH_REPO"); r != "" {
			targets = []string{r}
		} else {
			targets, fromDir = []string{repoSlug(c.Dir)}, true
		}
	}
	targets = append(targets, also...)
	for i, repo := range targets {
		switch g.autonomyMode(repo) {
		case "ship":
			continue
		case "ship-unprotected":
			unprotected = append(unprotected, repo)
			continue
		}
		if g.shipConfigured(repo) {
			dir := c.Dir
			if !fromDir || i > 0 {
				dir = "<" + repo + " の checkout>"
			}
			reason += "（ship の設定はあるが、default branch の保護を確かめた記録がない。" + filepath.ToSlash(g.env.LibDir) + "/autonomy.sh \"" + filepath.ToSlash(dir) + "\" を実行する）"
		}
		decide("deny", reason)
	}
	return unprotected
}

// checksPassed denies a merge in a ship-unprotected repository, where no
// ruleset makes GitHub wait for CI, unless the checks on the head commit of
// the pull request the merge names (selector; "" is the branch of the
// directory gh runs in) all passed and at least one succeeded. The real gh is
// asked in the merge's directory and environment, with -R only when the merge
// was given one (repo; "" otherwise), so that it finds the pull request as
// the merge does. Whatever cannot be read is denied. It returns the head
// commit the checks are on; ghPR pins the merge to it with
// --match-head-commit, so that GitHub refuses a head that moved since.
func checksPassed(c *Call, repo, selector string) string {
	why := "ship-unprotected（ruleset で CI を必須にしていない）の repository では、CI が通った PR だけマージする。"
	if GhPath == "" {
		decide("deny", why+"gh が shim の後の PATH になく、checks を確かめられない")
	}
	args := []string{"pr", "view", "--json", "headRefOid,statusCheckRollup"}
	if selector != "" {
		args = append(args, selector)
	}
	if repo != "" {
		args = append(args, "-R", repo)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := Command(ctx, GhPath, args...)
	cmd.Dir = c.Dir
	out, err := cmd.Output()
	var pr struct {
		HeadRefOid        string `json:"headRefOid"`
		StatusCheckRollup []struct {
			Typename   string `json:"__typename"`
			Name       string `json:"name"`
			Context    string `json:"context"`
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
			State      string `json:"state"`
		} `json:"statusCheckRollup"`
	}
	if err != nil || json.Unmarshal(out, &pr) != nil {
		decide("deny", why+"gh pr view が失敗し、checks を確かめられない")
	}
	succeeded := false
	for _, ck := range pr.StatusCheckRollup {
		passed := false
		label := ck.Name
		switch ck.Typename {
		case "CheckRun":
			passed = ck.Status == "COMPLETED" && (ck.Conclusion == "SUCCESS" || ck.Conclusion == "NEUTRAL" || ck.Conclusion == "SKIPPED")
			succeeded = succeeded || ck.Status == "COMPLETED" && ck.Conclusion == "SUCCESS"
		case "StatusContext":
			passed, label = ck.State == "SUCCESS", ck.Context
			succeeded = succeeded || passed
		}
		if !passed {
			decide("deny", why+"check "+label+" が通っていない（"+strings.TrimSpace(ck.Status+" "+ck.Conclusion+" "+ck.State)+"）。gh pr checks で待ってからマージする")
		}
	}
	if !succeeded {
		decide("deny", why+"PR の head に成功した check が 1 つもない")
	}
	if !fullSHA.MatchString(pr.HeadRefOid) {
		decide("deny", why+"PR の head の commit が分からない")
	}
	return pr.HeadRefOid
}

// namedRepos returns the repositories gh's arguments name besides -R: pull
// request URLs and repos/OWNER/NAME paths. {owner}/{repo} is the
// directory's own repository and is not listed.
func namedRepos(args []string) []string {
	var also []string
	for _, a := range args {
		for _, m := range pullURL.FindAllStringSubmatch(a, -1) {
			also = append(also, m[1])
		}
		for _, m := range apiRepo.FindAllStringSubmatch(a, -1) {
			if m[2] != "{owner}" || m[3] != "{repo}" {
				also = append(also, m[2]+"/"+m[3])
			}
		}
	}
	return also
}

// ghAPI applies the PR rules, the label rule and the leak check to what a
// `gh api` call sends: its arguments and the files and input it reads.
func (g *guard) ghAPI(c *Call, words []word, opts []option) {
	var sent []string
	files := map[int]bool{}
	for _, o := range opts {
		if !o.hasValue {
			continue
		}
		f, isFile := o.value, o.is("input")
		if ff, ok := fieldFile(o.value); ok && o.is("F", "field") {
			f, isFile = ff, true
		}
		if !isFile {
			continue
		}
		for i := o.first; i <= o.last; i++ {
			files[i] = true
		}
		body := c.readArg(f)
		sent = append(sent, body)
		if isStdin(f) {
			sent = append(sent, jsonStringsOf([]byte(body)))
		} else {
			sent = append(sent, jsonStrings(c.path(f)))
		}
	}
	for i, w := range words {
		if !files[i] {
			sent = append(sent, w.text)
		}
	}
	text := strings.Join(sent, "\n")
	reason, merge := "", anyLine(text, apiMerge)
	if merge {
		reason = "API 経由でも PR をマージしない"
	} else if anyLine(text, apiReady) {
		reason = "API 経由でも PR を ready にしない"
	}
	if reason != "" {
		var also []string
		for _, w := range words {
			also = append(also, namedRepos([]string{w.text})...)
		}
		if unprotected := g.judgeRepos(c, reason, nil, also); len(unprotected) > 0 && merge {
			decide("deny", unprotected[0]+" は ship-unprotected なので、CI を確かめる gh pr merge でマージする。API 経由ではマージしない")
		}
	}
	if !apiWrites(opts) {
		return
	}
	if anyLine(text, apiRef) {
		decide("deny", "gh api で branch や tag の ref を書き換えない。git push で送る")
	}
	if anyLine(text, labelAPI) {
		decide("deny", "gh api で label を書き換えない。human-approved 以外の label は gh pr edit --add-label で付ける")
	}
	if r := g.leakReason(shellOut(jsonEscapeNL.ReplaceAllString(text, " ")), c.Dir); r != "" {
		decide("deny", r)
	}
}

// apiWrites: a --method / -X is not GET or HEAD, or, without one, an
// --input / --field / --raw-field / -f / -F is given.
func apiWrites(opts []option) bool {
	given := false
	for _, o := range opts {
		if o.is("X", "method") && o.hasValue {
			given = true
			if !strings.EqualFold(o.value, "GET") && !strings.EqualFold(o.value, "HEAD") {
				return true
			}
		}
	}
	if given {
		return false
	}
	for _, o := range opts {
		if o.is("input", "field", "raw-field", "f", "F") {
			return true
		}
	}
	return false
}

// fieldFile returns FILE for a field value key=@FILE.
func fieldFile(v string) (string, bool) {
	eq := strings.IndexByte(v, '=')
	if eq < 0 || eq+2 >= len(v) || v[eq+1] != '@' {
		return "", false
	}
	return v[eq+2:], true
}

// ghBuiltins are gh's own commands; an alias cannot take their names.
var ghBuiltins = map[string]bool{
	"agent-task": true, "alias": true, "api": true, "attestation": true, "auth": true, "browse": true,
	"cache": true, "codespace": true, "completion": true, "config": true, "copilot": true,
	"extension": true, "gist": true, "gpg-key": true, "help": true, "issue": true, "label": true,
	"org": true, "pr": true, "preview": true, "project": true, "release": true, "repo": true,
	"ruleset": true, "run": true, "search": true, "secret": true, "skill": true, "ssh-key": true,
	"status": true, "variable": true, "version": true, "workflow": true,
}

// expandGhAlias returns args with a gh alias expanded as gh expands it. A
// shell alias (!…) is left alone: the gh commands it runs go through the
// shim again.
func expandGhAlias(args []string, getenv func(string) string, home *string) []string {
	if len(args) == 0 || ghBuiltins[args[0]] || strings.HasPrefix(args[0], "-") {
		return args
	}
	exp, ok := ghAliases(getenv, home)[args[0]]
	if !ok || strings.HasPrefix(exp, "!") {
		return args
	}
	rest := args[1:]
	used := map[int]bool{}
	var out []string
	for _, w := range splitWords(exp) {
		w = ghAliasArg.ReplaceAllStringFunc(w, func(m string) string {
			n := 0
			for _, d := range m[1:] {
				n = n*10 + int(d-'0')
			}
			if n >= 1 && n <= len(rest) {
				used[n-1] = true
				return rest[n-1]
			}
			return m
		})
		out = append(out, w)
	}
	for i, a := range rest {
		if !used[i] {
			out = append(out, a)
		}
	}
	return out
}

var ghAliasArg = regexp.MustCompile(`\$[0-9]+`)

// ghAliases reads the aliases section of gh's config.yml.
func ghAliases(getenv func(string) string, home *string) map[string]string {
	dir := getenv("GH_CONFIG_DIR")
	if dir == "" {
		if x := getenv("XDG_CONFIG_HOME"); x != "" {
			dir = filepath.Join(x, "gh")
		} else if a := getenv("AppData"); runtime.GOOS == "windows" && a != "" {
			dir = filepath.Join(a, "GitHub CLI")
		} else if home != nil {
			dir = filepath.Join(*home, ".config", "gh")
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "config.yml"))
	if err != nil {
		return nil
	}
	out := map[string]string{}
	in := false
	for _, l := range strings.Split(string(data), "\n") {
		if l == "" || strings.HasPrefix(strings.TrimSpace(l), "#") {
			continue
		}
		if !strings.HasPrefix(l, " ") && !strings.HasPrefix(l, "\t") {
			in = strings.TrimSpace(l) == "aliases:"
			continue
		}
		if !in {
			continue
		}
		k, v, ok := strings.Cut(strings.TrimSpace(l), ":")
		if !ok {
			continue
		}
		out[unquoteYAML(strings.TrimSpace(k))] = unquoteYAML(strings.TrimSpace(v))
	}
	return out
}

func unquoteYAML(s string) string {
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		inner := s[1 : len(s)-1]
		if s[0] == '\'' {
			return strings.ReplaceAll(inner, "''", "'")
		}
		return strings.NewReplacer(`\"`, `"`, `\\`, `\`).Replace(inner)
	}
	return s
}

// splitWords splits s as a POSIX shell splits words, honouring quotes and
// backslashes; it does no expansion.
func splitWords(s string) []string {
	var out []string
	var b strings.Builder
	have := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case ch == '\\' && i+1 < len(s):
			i++
			b.WriteByte(s[i])
			have = true
		case ch == '\'':
			j := strings.IndexByte(s[i+1:], '\'')
			if j < 0 {
				j = len(s) - i - 1
			}
			b.WriteString(s[i+1 : i+1+j])
			i += j + 1
			have = true
		case ch == '"':
			i++
			for ; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' && i+1 < len(s) && strings.IndexByte(`"\$`+"`", s[i+1]) >= 0 {
					i++
				}
				b.WriteByte(s[i])
			}
			have = true
		case ch == ' ' || ch == '\t' || ch == '\n':
			if have {
				out = append(out, b.String())
				b.Reset()
				have = false
			}
		default:
			b.WriteByte(ch)
			have = true
		}
	}
	if have {
		out = append(out, b.String())
	}
	return out
}
