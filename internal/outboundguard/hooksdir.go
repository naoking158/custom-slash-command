package outboundguard

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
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
// hook's arguments, in a read-only directory. A tool that writes a hook
// there fails instead of replacing it. HooksDir is a link that is swapped in
// one rename to a directory filled beforehand, so a git starting meanwhile
// finds the old hooks or the new ones, never none. It does nothing when the
// hooks are already so. Windows cannot rename a link over a directory link,
// and making a link there needs Developer Mode, so on Windows HooksDir is a
// directory swapped in two renames instead (see swapDir).
func EnsureHooksDir(env Env, bin string) error {
	dir := HooksDir(env)
	if hooksDirReady(dir, bin) {
		return nil
	}
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, ".git-hooks-")
	if err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		if err := fillHooks(tmp, bin); err != nil {
			removeHooks(tmp)
			return err
		}
		return swapDir(tmp, dir, bin)
	}
	link := tmp + ".link"
	if err := fillHooks(tmp, bin); err != nil || os.Symlink(filepath.Base(tmp), link) != nil {
		_ = os.Chmod(tmp, 0o755)
		_ = os.RemoveAll(tmp)
		if err == nil {
			err = os.ErrExist
		}
		return err
	}
	if st, err := os.Lstat(dir); err == nil && st.IsDir() {
		_ = os.Chmod(dir, 0o755)
		_ = os.RemoveAll(dir)
	}
	if err := os.Rename(link, dir); err != nil {
		_ = os.Remove(link)
		return err
	}
	removeOldHooks(parent, dir)
	return nil
}

// swapDir moves the old hooks directory dir aside, puts the filled directory
// tmp in its place and removes the old one. A git starting between the two
// renames finds no hooks; the swap happens only when the hooks change, as
// when the binary moves. When another process put its hooks first, that
// counts as done.
func swapDir(tmp, dir, bin string) error {
	old := tmp + ".old"
	if err := os.Rename(dir, old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		removeHooks(tmp)
		if hooksDirReady(dir, bin) {
			return nil
		}
		return err
	}
	if err := os.Rename(tmp, dir); err != nil {
		_ = os.Rename(old, dir)
		removeHooks(tmp)
		if hooksDirReady(dir, bin) {
			return nil
		}
		return err
	}
	removeHooks(old)
	return nil
}

// removeHooks removes a hooks directory fillHooks made read-only. Windows
// does not remove a read-only file, so the files are made writable first.
func removeHooks(dir string) {
	_ = os.Chmod(dir, 0o755)
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			_ = os.Chmod(filepath.Join(dir, e.Name()), 0o644)
		}
	}
	_ = os.RemoveAll(dir)
}

// fillHooks writes the hook scripts into dir and leaves it read-only.
func fillHooks(dir, bin string) error {
	for _, n := range gitHookNames {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(hookScript(bin, n)), 0o555); err != nil {
			return err
		}
	}
	return os.Chmod(dir, 0o555)
}

// removeOldHooks removes the hooks directories the link no longer names,
// once they are a minute old: one another process is still filling or has
// just linked is left alone.
func removeOldHooks(parent, link string) {
	current, _ := os.Readlink(link)
	old, _ := filepath.Glob(filepath.Join(parent, ".git-hooks-*"))
	for _, o := range old {
		st, err := os.Lstat(o)
		if err != nil || filepath.Base(o) == current || time.Since(st.ModTime()) < time.Minute {
			continue
		}
		if st.IsDir() {
			removeHooks(o)
			continue
		}
		_ = os.RemoveAll(o)
	}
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
