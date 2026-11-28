package outboundguard

import (
	"os"
	"path/filepath"
	"strings"
)

// gitHookNames are the hooks the guard's hooks directory holds. Each one
// runs `my-toolkit git-hook <name>`, which judges pre-push and commit-msg and
// then runs the repository's own hook of the name. Left out: reference-transaction and post-index-change, which git runs
// for every ref or index update and would slow every rebase down, and
// proc-receive and push-to-checkout, whose presence alone changes what git
// does.
var gitHookNames = []string{
	"applypatch-msg", "pre-applypatch", "post-applypatch", "pre-commit", "pre-merge-commit",
	"prepare-commit-msg", "commit-msg", "post-commit", "pre-rebase", "post-checkout", "post-merge",
	"pre-push", "pre-receive", "update", "post-receive", "post-update", "pre-auto-gc", "post-rewrite",
	"sendemail-validate", "p4-changelist", "p4-prepare-changelist", "p4-post-changelist", "p4-pre-submit",
}

// HooksDir is the guard's hooks directory, which git is given as
// core.hooksPath: in the toolkit's data directory, outside the plugin, so
// that a tool installing hooks (`git rev-parse --git-path hooks` names it)
// cannot overwrite the plugin's files.
func HooksDir(env Env) string { return filepath.Join(env.ToolkitData, "git-hooks") }

// EnsureHooksDir makes HooksDir hold, under every name of gitHookNames and
// nothing else, a read-only script that runs `bin git-hook <name>` with the
// hook's arguments, and leaves the directory read-only. A tool that writes a
// hook there fails instead of replacing it. It does nothing when that is
// already so.
func EnsureHooksDir(env Env, bin string) error {
	dispatcher := bin
	dir := HooksDir(env)
	if hooksDirReady(dir, dispatcher) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	_ = os.Chmod(dir, 0o755)
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dir), ".git-hooks-")
	if err != nil {
		return err
	}
	for _, n := range gitHookNames {
		if err := os.WriteFile(filepath.Join(tmp, n), []byte(hookScript(dispatcher, n)), 0o555); err != nil {
			return err
		}
	}
	if err := os.Chmod(tmp, 0o555); err != nil {
		return err
	}
	if err := os.Rename(tmp, dir); err != nil {
		_ = os.Chmod(tmp, 0o755)
		_ = os.RemoveAll(tmp)
		if hooksDirReady(dir, dispatcher) {
			return nil
		}
		return err
	}
	return nil
}

func hooksDirReady(dir, dispatcher string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != len(gitHookNames) {
		return false
	}
	for _, n := range gitHookNames {
		data, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil || string(data) != hookScript(dispatcher, n) {
			return false
		}
	}
	return true
}

func hookScript(dispatcher, name string) string {
	return "#!/bin/sh\nexec " + shellQuote(dispatcher) + " git-hook " + name + " \"$@\"\n"
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
