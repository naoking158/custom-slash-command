// Command my-toolkit runs the toolkit's guard where it needs to be fast.
//
//	my-toolkit outbound-guard <scripts/lib dir>   < PreToolUse payload
//	my-toolkit session-start <scripts/lib dir>    < SessionStart payload
//	my-toolkit git-hooks <scripts/lib dir>
//	my-toolkit gh-shim <shim path> <arg>...
//	my-toolkit git-shim <shim path> <arg>...
//	my-toolkit git-hook <hook name> <arg>...
//
// scripts/hooks/outbound-guard.sh starts outbound-guard, which always exits 0
// with its decision on stdout. session-start-guard.sh starts session-start,
// which makes the git hooks directory, records the session and prints the
// directory. install.sh starts git-hooks, which only makes and prints it.
// The shims in scripts/hooks/shims start gh-shim and git-shim: each judges
// the call, then runs the real program (the first one on PATH that is no
// checkout's shim) or exits 1 with the reason on stderr; without a real git
// (and, for gh, a real gh) on PATH it exits 127. Every hook in the guard's
// hooks directory starts git-hook, which judges pre-push and commit-msg (exit
// 1 stops git) and then runs the repository's own hook.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/naoking158/custom-slash-command/internal/outboundguard"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "outbound-guard", "session-start":
		if len(os.Args) != 3 {
			usage()
		}
		payload, err := io.ReadAll(os.Stdin)
		if err != nil {
			return
		}
		e := env(os.Args[2])
		if os.Args[1] == "session-start" {
			if err := outboundguard.EnsureHooksDir(e, self()); err != nil {
				fmt.Fprintln(os.Stderr, "outbound-guard: cannot make the git hooks directory:", err)
				os.Exit(1)
			}
			if err := outboundguard.RecordSession(e, outboundguard.SessionID(payload), os.Getenv("CLAUDE_ENV_FILE")); err != nil {
				fmt.Fprintln(os.Stderr, "outbound-guard: cannot record the session:", err)
				os.Exit(1)
			}
			fmt.Println(outboundguard.HooksDir(e))
			return
		}
		fmt.Print(outboundguard.Run(payload, e))
	case "gh-shim":
		if len(os.Args) < 3 {
			usage()
		}
		outboundguard.GitPath = realProgram("git")
		outboundguard.GhPath = realProgram("gh")
		shim(outboundguard.GhPath, os.Args[3:], func(c *outboundguard.Call) string {
			return outboundguard.JudgeGh(c, env(libDir(os.Args[2])))
		}, func(c *outboundguard.Call) []string { return append(os.Args[3:len(os.Args):len(os.Args)], c.Extra...) })
	case "git-shim":
		if len(os.Args) < 3 {
			usage()
		}
		args := os.Args[3:]
		outboundguard.GitPath = realProgram("git")
		e := env(libDir(os.Args[2]))
		hooks := outboundguard.HooksDir(e)
		if err := outboundguard.EnsureHooksDir(e, self()); err != nil {
			deny("git の検査用 hook を " + hooks + " に置けない: " + err.Error())
		}
		shim(outboundguard.GitPath, args, func(c *outboundguard.Call) string {
			reason, lease := outboundguard.JudgeGit(c, outboundguard.GitPath)
			if lease {
				os.Setenv(outboundguard.LeaseEnv, "1")
			} else {
				os.Unsetenv(outboundguard.LeaseEnv)
			}
			return reason
		}, func(*outboundguard.Call) []string { return outboundguard.ShimArgs(args, hooks) })
	case "git-hooks":
		if len(os.Args) != 3 {
			usage()
		}
		e := env(os.Args[2])
		if err := outboundguard.EnsureHooksDir(e, self()); err != nil {
			fmt.Fprintln(os.Stderr, "outbound-guard: cannot make the git hooks directory:", err)
			os.Exit(1)
		}
		fmt.Println(outboundguard.HooksDir(e))
	case "git-hook":
		if len(os.Args) < 3 {
			usage()
		}
		hook(os.Args[2], os.Args[3:])
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: my-toolkit outbound-guard|session-start|git-hooks <scripts/lib dir> | gh-shim <shim> <arg>... | git-shim <shim> <arg>... | git-hook <name> <arg>...")
	os.Exit(2)
}

func env(lib string) outboundguard.Env {
	if d, err := filepath.Abs(lib); err == nil {
		lib = d
	}
	return outboundguard.EnvFromOS(lib, time.Now().Unix())
}

// self is the path of this binary, which the guard's git hooks run.
func self() string {
	p, err := os.Executable()
	if err != nil {
		return os.Args[0]
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// libDir is the toolkit's scripts/lib, seen from a shim in scripts/hooks/shims.
func libDir(shimPath string) string {
	if p, err := filepath.EvalSymlinks(shimPath); err == nil {
		shimPath = p
	}
	return filepath.Clean(filepath.Join(filepath.Dir(shimPath), "..", "..", "lib"))
}

func readStdin() []byte {
	data, _ := io.ReadAll(os.Stdin)
	return data
}

// shim judges a call and runs prog, the real program, with the arguments
// runArgsOf gives for the judged call, or stops it.
func shim(prog string, args []string, judge func(*outboundguard.Call) string, runArgsOf func(*outboundguard.Call) []string) {
	dir, _ := os.Getwd()
	c := outboundguard.NewCall(args, dir, os.Getenv, readStdin)
	if reason := judge(c); reason != "" {
		deny(reason)
	}
	runArgs := runArgsOf(c)
	data, read := c.Stdin()
	if !read && runtime.GOOS != "windows" {
		err := syscall.Exec(prog, append([]string{filepath.Base(prog)}, runArgs...), os.Environ())
		fmt.Fprintf(os.Stderr, "outbound-guard: %s を起動できない: %v\n", prog, err)
		os.Exit(126)
	}
	run(outboundguard.Command(context.Background(), prog, runArgs...), data, read)
}

// run runs cmd with this process's standard streams, or with data as its
// standard input when read, and exits with its exit status. Windows has no
// exec, so the shims and hooks run the real program as a child there.
func run(cmd *exec.Cmd, data []byte, read bool) {
	cmd.Stdin = os.Stdin
	if read {
		cmd.Stdin = strings.NewReader(string(data))
	}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	os.Exit(exitCode(cmd.Run()))
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	if e, ok := err.(*exec.ExitError); ok {
		return e.ExitCode()
	}
	fmt.Fprintln(os.Stderr, "outbound-guard:", err)
	return 126
}

// hook judges pre-push and commit-msg, then runs the repository's own hook
// of the name as git would have without the guard, with the same arguments
// and standard input.
func hook(name string, args []string) {
	if x := os.Getenv("GIT_EXEC_PATH"); x != "" {
		git := filepath.Join(x, outboundguard.ExeName("git"))
		if st, err := os.Stat(git); err == nil && !st.IsDir() {
			outboundguard.GitPath = git
		}
	}
	dir, _ := os.Getwd()
	c := outboundguard.NewCall(args, dir, os.Getenv, readStdin)
	e := env("")
	reason := ""
	switch name {
	case "pre-push":
		outboundguard.GhPath = outboundguard.RealProgram("gh", os.Getenv("PATH"))
		reason = outboundguard.JudgePrePush(c, e)
	case "commit-msg":
		reason = outboundguard.JudgeCommitMsg(c, e)
	}
	if reason != "" {
		deny(reason)
	}
	own := ownHook(dir, name, outboundguard.HooksDir(e))
	if own == "" {
		return
	}
	data, read := c.Stdin()
	if !read && runtime.GOOS != "windows" {
		err := syscall.Exec(own, append([]string{own}, args...), os.Environ())
		fmt.Fprintf(os.Stderr, "outbound-guard: %s を起動できない: %v\n", own, err)
		os.Exit(126)
	}
	run(outboundguard.Command(context.Background(), own, args...), data, read)
}

// ownHook returns the repository's own hook called name: in the
// core.hooksPath of the repository, global or system config, else in <git
// common dir>/hooks. It returns "" when there is none or it is the guard's.
func ownHook(dir, name, guardHooks string) string {
	hooks := ""
	if out, err := outboundguard.Command(context.Background(), outboundguard.GitPath, "config", "--show-scope", "--get-all", "core.hooksPath").Output(); err == nil {
		for _, l := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
			if scope, v, ok := strings.Cut(l, "\t"); ok && scope != "command" {
				hooks = v
			}
		}
	}
	if hooks == "" {
		out, err := outboundguard.Command(context.Background(), outboundguard.GitPath, "rev-parse", "--git-common-dir").Output()
		if err != nil {
			return ""
		}
		hooks = filepath.Join(strings.TrimRight(string(out), "\n"), "hooks")
	}
	if rest, ok := strings.CutPrefix(hooks, "~/"); ok {
		home, _ := os.UserHomeDir()
		hooks = filepath.Join(home, rest)
	}
	if !filepath.IsAbs(hooks) {
		hooks = filepath.Join(dir, hooks)
	}
	if a, err := filepath.EvalSymlinks(hooks); err == nil {
		hooks = a
	}
	if g, err := filepath.EvalSymlinks(guardHooks); err == nil && g == hooks {
		return ""
	}
	p := filepath.Join(hooks, name)
	st, err := os.Stat(p)
	if err != nil || st.IsDir() || (runtime.GOOS != "windows" && st.Mode()&0o111 == 0) {
		return ""
	}
	return p
}

// deny stops the call: the reason goes to stderr and to the decision log.
func deny(reason string) {
	fmt.Fprintln(os.Stderr, "outbound-guard: "+reason)
	outboundguard.LogDenial(env(""), reason)
	os.Exit(1)
}

// realProgram returns the real name on PATH, after the guard's shims of
// every checkout. Without one the call is stopped: running a shim instead
// would call the shims in turn without end.
func realProgram(name string) string {
	p := outboundguard.RealProgram(name, os.Getenv("PATH"))
	if p == "" {
		fmt.Fprintf(os.Stderr, "outbound-guard: %s が shim の後の PATH にない\n", name)
		os.Exit(127)
	}
	return p
}
