// Package outboundguard keeps what leaves the machine reviewable. It judges
// git and gh where they run, with the arguments, environment and directory
// they really get: the gh and git shims (JudgeGh, JudgeGit) and git's
// pre-push and commit-msg hooks (JudgePrePush, JudgeCommitMsg). Run is the
// PreToolUse hook in front of them. scripts/hooks/outbound-guard.sh
// documents the rules.
package outboundguard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Env is what the guard reads besides its payload.
type Env struct {
	Home         *string
	AutonomyConf string
	ToolkitData  string
	LibDir       string
	Now          int64
}

// EnvFromOS reads Env from the process environment; libDir is the toolkit's
// scripts/lib, named in the hint to record a repository's protection.
func EnvFromOS(libDir string, now int64) Env {
	e := Env{LibDir: libDir, Now: now}
	if h, ok := os.LookupEnv("HOME"); ok {
		e.Home = &h
	}
	home := ""
	if e.Home != nil {
		home = *e.Home
	}
	e.AutonomyConf = os.Getenv("MY_AUTONOMY_CONF")
	if e.AutonomyConf == "" {
		e.AutonomyConf = home + "/.claude/my-toolkit/autonomy.conf"
	}
	e.ToolkitData = os.Getenv("MY_TOOLKIT_DATA")
	if e.ToolkitData == "" {
		e.ToolkitData = home + "/.claude/my-toolkit"
	}
	return e
}

type decision struct{ kind, reason string }

// decided carries the first decision out of the checks.
type decided struct{ d decision }

func decide(kind, reason string) { panic(decided{decision{kind, reason}}) }

// Run judges one PreToolUse payload and returns what the hook prints: a
// permissionDecision JSON line, or nothing to allow. Any other panic is
// passed on, so that the process fails and the launcher denies instead.
func Run(payload []byte, env Env) (out string) {
	defer func() {
		if r := recover(); r != nil {
			d, ok := r.(decided)
			if !ok {
				panic(r)
			}
			out = decisionJSON(d.d)
		}
	}()
	(&guard{env: env}).run(payload)
	return ""
}

func decisionJSON(d decision) string {
	return `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":` +
		jsonString(d.kind) + `,"permissionDecisionReason":` + jsonString("outbound-guard: "+d.reason) + "}}\n"
}

// jsonString encodes s as jq does: control bytes and DEL escaped, the rest raw.
func jsonString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range strings.ToValidUTF8(s, "�") {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		case r < 0x20 || r == 0x7f:
			b.WriteString(`\u00`)
			b.WriteByte("0123456789abcdef"[r>>4])
			b.WriteByte("0123456789abcdef"[r&15])
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

type guard struct{ env Env }

// jqRaw renders a JSON value as `jq -r` prints it, with NULs and trailing
// newlines dropped as a shell command substitution does.
func jqRaw(v any) string {
	return strings.ReplaceAll(jqRaw1(v), "\x00", "")
}

func jqRaw1(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case bool:
		if !t {
			return ""
		}
		return "true"
	case string:
		return strings.TrimRight(t, "\n")
	}
	return strings.TrimRight(jqString(v), "\n")
}

// jqString is jq's tostring: a string as it is, anything else as compact JSON.
func jqString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return ""
	}
	return strings.TrimSuffix(b.String(), "\n")
}

var (
	notionWrite = regexp.MustCompile(`^mcp__.*notion-(create-pages|update-page|create-comment|update-comment)$`)
	sessionID   = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	// A git push or a gh pr / api / issue / release / gist / label call; reads
	// included, as the line cannot tell them apart.
	outboundCmd = []*regexp.Regexp{
		regexp.MustCompile(`(^|[^[:alnum:]_.-])git([[:space:]\\](.*[^[:alnum:]_-])?)push([^[:alnum:]_-]|$)`),
		regexp.MustCompile(`(^|[^[:alnum:]_.-])gh[[:space:]\\]+(pr|api|issue|release|gist|label)([^[:alnum:]_-]|$)`),
	}
	// The bypass net reads the raw command, and again with continuation lines
	// joined, and errs toward denying. Each condition below may hold on any
	// line of the command: a path to gh and a gh group word; a path to git
	// and a push word; a change to how names are found (PATH=, zsh
	// path=(...), hash, command -p) or, through env, a way to clear the
	// environment or move the search (the word env and a dash word holding i
	// or P or a lone -, -u PATH, exec -c), together with gh, or with git and
	// env clearing or a way to skip the hooks.
	pathGh   = regexp.MustCompile(`[^[:space:]<>'"]*/gh['"]?([[:space:]\\;)]|$)`)
	ghGroup  = regexp.MustCompile(`(^|[^[:alnum:]_-])(pr|api|issue|release|gist|label)([^[:alnum:]_-]|$)`)
	pathGit  = regexp.MustCompile(`(^|[^<>[:alnum:]_.-])['"]?[^[:space:]<>'"]*/git['"]?[[:space:]]`)
	pushWord = regexp.MustCompile(`(^|[^[:alnum:]_-])(push|send-pack|http-push)([^[:alnum:]_-]|$)`)
	hookSkip = regexp.MustCompile(`(?i)--no-veri|hookspath|send-pack|http-push|GIT_CONFIG_(COUNT|KEY|VALUE|PARAMETERS)|--force-w`)
	pathSet  = regexp.MustCompile(`(^|[^[:alnum:]_])PATH\+?=|(^|[^[:alnum:]_])path(\+?=\(|\[[^]]*\]=)|(^|[^[:alnum:]_.-])hash[[:space:]]+(-p[[:space:]]+[^[:space:]]+[[:space:]]+)?(gh|git)([=[:space:];]|$)|(^|[^[:alnum:]_.-])command[[:space:]]+(-[[:alpha:]]*[[:space:]]+)*-[[:alpha:]]*p`)
	envWord  = regexp.MustCompile("(^|[^[:alnum:]_-])['\"]?([^[:space:]<>'\"]*/)?env['\"]?([[:space:])`]|$)")
	envFlag  = regexp.MustCompile(`(^|[[:space:]'"=])(-([^-[:space:]'"][^[:space:]'"]*)?[iP][^[:space:]'"]*|-|--ig[^[:space:]'"]*)(['"[:space:]]|$)`)
	unsetPth = regexp.MustCompile(`(-[[:alpha:]]*u|--unset)['"]?[[:space:]=]*['"]?PATH([^[:alnum:]_]|$)|exec[[:space:]]+-[[:alpha:]]*c`)
	ghCall   = regexp.MustCompile(`(^|[^[:alnum:]_.-])['"]?gh['"]?[[:space:]]`)
	gitCall  = regexp.MustCompile(`(^|[^[:alnum:]_.-])['"]?git['"]?[[:space:]]`)
	// git push --tags, with the abbreviations git takes.
	tagPush = regexp.MustCompile(`(^|[^[:alnum:]_.-])git([[:space:]].*)?[[:space:]]push([[:space:]].*)?[[:space:]]['"]?--(tags?|ta)(['"[:space:]]|$)`)
)

func (g *guard) run(payload []byte) {
	var p map[string]any
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	if err := dec.Decode(&p); err != nil {
		return
	}
	tool := jqRaw(p["tool_name"])
	input, _ := p["tool_input"].(map[string]any)
	if tool != "Bash" {
		if notionWrite.MatchString(tool) {
			text := strings.TrimRight(strings.ReplaceAll(jqString(p["tool_input"]), "\x00", ""), "\n")
			if r := g.leakReason(text, ""); r != "" {
				decide("deny", r)
			}
		}
		return
	}
	if input == nil {
		return
	}
	raw := jqRaw(input["command"])
	if raw == "" {
		return
	}
	cmd := raw
	if joined := strings.ReplaceAll(raw, "\\\n", ""); joined != raw {
		cmd = joined + "\n" + raw
	}
	if !g.active(p) {
		for _, re := range outboundCmd {
			if anyLine(cmd, re) {
				decide("deny", "このセッションでは git と gh の検査（shim と git hook）が有効になっていない。セッションを開き直す（SessionStart hook が有効にする）")
			}
		}
		return
	}
	if (anyLine(cmd, pathGh) && anyLine(cmd, ghGroup)) || (anyLine(cmd, pathGit) && anyLine(cmd, pushWord)) {
		decide("deny", "パスを付けた gh や、パスを付けた git で push する行は shim を通らないことがある。gh / git は名前で呼ぶ（パスを含む行は別の Bash 呼び出しに分ける）")
	}
	clears := envClears(cmd)
	if (anyLine(cmd, pathSet) || clears) && (anyLine(cmd, ghCall) || (anyLine(cmd, gitCall) && (anyLine(cmd, hookSkip) || clears))) {
		decide("deny", "PATH や gh / git の探し方を変える（PATH=、path=(…)、hash、command -p）か環境を消す（env -i など）行では、gh や git が shim と hook を通らないことがある。その操作と gh / git を別の Bash 呼び出しに分ける（本文に PATH= を書くときは --body-file で渡す）")
	}
	if anyLine(cmd, tagPush) {
		decide("ask", "tag の push は deploy を起こしうる")
	}
}

// envClears reports whether cmd may clear the environment or change where
// names are found through env: the word env with a flag holding i or P, or a
// lone -, anywhere on a line; -u PATH; exec -c.
func envClears(cmd string) bool {
	for _, l := range strings.Split(cmd, "\n") {
		if (envWord.MatchString(l) && envFlag.MatchString(l)) || unsetPth.MatchString(l) {
			return true
		}
	}
	return false
}

// active reports whether the shims and hooks are on for the call: the
// SessionStart hook recorded its session and the environment file it wrote
// still sources guard-env.sh, or the Antigravity adapter found the shims in
// place (guard_active).
func (g *guard) active(p map[string]any) bool {
	if b, ok := p["guard_active"].(bool); ok && b {
		return true
	}
	id := jqRaw(p["session_id"])
	if !sessionID.MatchString(id) {
		return false
	}
	rec, err := os.ReadFile(filepath.Join(g.env.ToolkitData, "guard-sessions", id))
	if err != nil {
		return false
	}
	envFile := strings.TrimRight(string(rec), "\n")
	data, err := os.ReadFile(envFile)
	return err == nil && strings.Contains(string(data), "/guard-env.sh")
}

// RecordSession marks the session id as one whose Bash commands source
// envFile, which sets the shims and hooks.
func RecordSession(env Env, id, envFile string) error {
	if !sessionID.MatchString(id) || envFile == "" {
		return os.ErrInvalid
	}
	dir := filepath.Join(env.ToolkitData, "guard-sessions")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, id), []byte(envFile+"\n"), 0o644)
}

// anyLine reports whether re matches one of the lines of s, as grep does.
func anyLine(s string, re *regexp.Regexp) bool {
	for _, l := range strings.Split(s, "\n") {
		if re.MatchString(l) {
			return true
		}
	}
	return false
}

var (
	apiMerge = regexp.MustCompile(`(?i)mergePullRequest|enablePullRequestAutoMerge|enqueuePullRequest|mergeBranch|pulls/[0-9]+/merge|/merges([/?[:space:]]|$)`)
	apiReady = regexp.MustCompile(`(?i)markPullRequestReadyForReview|"?draft"?[[:space:]]*[:=][[:space:]]*false`)
)

// draftReason returns why a gh pr create may not open a draft, or "": it
// needs a -d / --draft and none that pflag reads as false (-d=false,
// --draft=0).
func draftReason(opts []option) string {
	draft := false
	for _, o := range opts {
		if !o.is("d", "draft") {
			continue
		}
		if b, err := strconv.ParseBool(o.value); o.hasValue && (err != nil || !b) {
			return "PR は draft で作る（--draft=false は使わない）"
		}
		draft = true
	}
	if draft {
		return ""
	}
	return "PR は draft で作る。gh pr create に --draft を付ける"
}

// GitPath is the git the guard runs to read repositories: the real one, not
// the shim in front of it.
var GitPath = "git"

// git runs git in dir with core.fsmonitor turned off: that setting of the
// repository makes ls-files, which the guard runs, start a program of the
// repository's choosing.
func git(dir string, args ...string) (string, bool) {
	cmd := exec.Command(GitPath, append([]string{"-C", dir, "-c", "core.fsmonitor=false"}, args...)...)
	out, err := cmd.Output()
	return strings.TrimRight(string(out), "\n"), err == nil
}

var slugPrefix = regexp.MustCompile(`^(git@[^:]+:|ssh://git@[^/]+/|https?://[^/]+/)`)

// repoSlug returns owner/name of dir's origin remote, empty when unknown.
func repoSlug(dir string) string {
	url, _ := git(dir, "remote", "get-url", "origin")
	lines := strings.Split(url, "\n")
	for i, l := range lines {
		l = slugPrefix.ReplaceAllString(l, "")
		lines[i] = strings.TrimSuffix(l, ".git")
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n")
}

// shellLines returns the lines `while read` sees: each one ended by a newline.
func shellLines(data string) []string {
	lines := strings.Split(data, "\n")
	return lines[:len(lines)-1]
}

// shipConfigured reports whether the config opts slug into ship mode.
func (g *guard) shipConfigured(slug string) bool {
	if slug == "" {
		return false
	}
	data, err := os.ReadFile(g.env.AutonomyConf)
	if err != nil {
		return false
	}
	for _, l := range shellLines(string(data)) {
		f := fieldsIFS(l)
		if len(f) >= 2 && f[0] == "ship" && globMatch(f[1], slug) {
			return true
		}
	}
	return false
}

// fieldsIFS splits on spaces, tabs and newlines, as `read` does by default.
func fieldsIFS(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == '\t' || r == '\n' })
}

var plainSlug = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)

// shipReadyRecorded reports whether a protection check passed within 7 days.
func (g *guard) shipReadyRecorded(slug string) bool {
	if !plainSlug.MatchString(slug) || strings.Count(slug, "/") > 1 || strings.HasPrefix(slug, "/") || strings.HasSuffix(slug, "/") {
		return false
	}
	owner, name := slug, slug
	if k := strings.IndexByte(slug, '/'); k >= 0 {
		owner, name = slug[:k], slug[k+1:]
	}
	data, err := os.ReadFile(g.env.ToolkitData + "/ship-ready/" + owner + "__" + name)
	if err != nil {
		return false
	}
	lines := shellLines(string(data))
	if len(lines) == 0 {
		return false
	}
	at := strings.Trim(lines[0], " \t")
	if at == "" || strings.Trim(at, "0123456789") != "" {
		return false
	}
	n, err := strconv.ParseInt(at, 10, 64)
	if err != nil {
		return false
	}
	age := g.env.Now - n
	return age >= 0 && age <= 604800
}

func (g *guard) autonomyMode(slug string) string {
	if g.shipConfigured(slug) && g.shipReadyRecorded(slug) {
		return "ship"
	}
	return "strict"
}

var (
	reviewID  = regexp.MustCompile(`(^|[^A-Za-z0-9_])[CHML][0-9]{3}([^A-Za-z0-9_]|$)`)
	localPath = regexp.MustCompile(`(/Users/|/home/[a-z]|~/|/private/tmp/|/tmp/claude)`)
	docsPath  = func() *regexp.Regexp {
		re := regexp.MustCompile(`(^|[^A-Za-z0-9_./-])docs/[A-Za-z0-9_./-]+`)
		re.Longest()
		return re
	}()
)

// leakReason returns a reason when text cites local artifacts. A docs/ path
// must be tracked in the index of repo; with repo "" or outside a
// repository, docs/ paths are not checked.
func (g *guard) leakReason(text, repo string) string {
	var tracked func(string) bool
	if repo != "" {
		if _, ok := git(repo, "rev-parse", "--git-dir"); ok {
			tracked = func(p string) bool {
				if _, ok := git(repo, "ls-files", "--error-unmatch", "--", p); ok {
					return true
				}
				_, ok := git(repo, "ls-files", "--error-unmatch", "--", strings.TrimSuffix(p, "/")+"/")
				return ok
			}
		}
	}
	return g.leakReasonIn(text, tracked)
}

// leakReasonIn is leakReason with the test of a docs/ path given; nil skips
// it.
func (g *guard) leakReasonIn(text string, tracked func(string) bool) string {
	switch {
	case anyLine(text, reviewID):
		return "review finding ID が含まれている。指摘の内容を変更の説明として書く"
	case strings.Contains(text, "docs/reviews/"):
		return "docs/reviews/ のパスが含まれている。ローカルのレビュー記録は外に出さない"
	case anyLine(text, localPath):
		return "ローカルの絶対パスが含まれている。読者が開けない場所を参照しない"
	}
	if tracked == nil {
		return ""
	}
	seen := map[string]bool{}
	var paths []string
	for _, l := range strings.Split(text, "\n") {
		for _, m := range docsPath.FindAllString(l, -1) {
			if k := strings.IndexByte(m, 'd'); k >= 0 {
				m = m[k:]
			}
			m = strings.TrimRight(m, ".,")
			if m != "" && !seen[m] {
				seen[m] = true
				paths = append(paths, m)
			}
		}
	}
	sort.Strings(paths)
	for _, p := range paths {
		if !tracked(p) {
			return "git で追跡していない " + p + " を参照している。ローカル文書は外に出さない"
		}
	}
	return ""
}

// readBody reads a file as $(cat f) does: NULs and trailing newlines dropped.
func readBody(f string) string {
	data, _ := os.ReadFile(f)
	return strings.TrimRight(strings.ReplaceAll(string(data), "\x00", ""), "\n")
}

// shellOut is what $(...) keeps of a command's output: trailing newlines go.
func shellOut(s string) string { return strings.TrimRight(s, "\n") }

func basename(f string) string { return f[strings.LastIndexByte(f, '/')+1:] }

var (
	labelAPI     = regexp.MustCompile(`(issues|pulls)/[0-9]+/labels|repos/[^[:space:]/]+/[^[:space:]/]+/labels|addLabelsToLabelable|labelIds|createLabel|updateLabel`)
	jsonEscapeNL = regexp.MustCompile(`\\[nrt]`)
)

// jsonStrings is `jq -r '.. | strings'` over the JSON values in file f.
func jsonStrings(f string) string {
	data, err := os.ReadFile(f)
	if err != nil {
		return ""
	}
	return jsonStringsOf(data)
}

// jsonStringsOf is `jq -r '.. | strings'` over the JSON values in data.
func jsonStringsOf(data []byte) string {
	var out []string
	var walk func(v any)
	walk = func(v any) {
		switch t := v.(type) {
		case string:
			out = append(out, t)
		case map[string]any:
			for _, x := range t {
				walk(x)
			}
		case []any:
			for _, x := range t {
				walk(x)
			}
		}
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	for {
		var v any
		if dec.Decode(&v) != nil {
			break
		}
		walk(v)
	}
	return strings.TrimRight(strings.ReplaceAll(strings.Join(out, "\n"), "\x00", ""), "\n")
}

// globMatch matches s against a shell pattern (* ? [..] [!..]); * also
// matches /.
func globMatch(pattern, s string) bool {
	pattern = strings.ReplaceAll(pattern, "[!", "[^")
	ok, err := filepath.Match(strings.ReplaceAll(pattern, "/", "\x01"), strings.ReplaceAll(s, "/", "\x01"))
	return err == nil && ok
}

// SessionID returns the session_id of a hook payload.
func SessionID(payload []byte) string {
	var p map[string]any
	if json.Unmarshal(payload, &p) != nil {
		return ""
	}
	return jqRaw(p["session_id"])
}

// LogDenial appends a denial by a shim or a git hook to outbound-guard.log
// in the toolkit's data directory, the record of what the guard stopped.
func LogDenial(env Env, reason string) {
	f, err := os.OpenFile(filepath.Join(env.ToolkitData, "outbound-guard.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%d\tdeny\t%s\n", env.Now, strings.ReplaceAll(reason, "\n", " "))
}
