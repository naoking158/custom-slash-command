package outboundguard

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// RealProgram returns the first name in the directories of the PATH list
// path that is not a guard shim of any checkout, "" when there is none. It is
// the program bash would run with the shims off PATH: on Windows a script
// called name counts as well as name.exe, and wins in the same directory.
// Run what it returns with Command.
func RealProgram(name, path string) string {
	for _, d := range filepath.SplitList(path) {
		if d == "" {
			continue
		}
		p := filepath.Join(d, name)
		if isProgram(p) && !isShim(p, name) {
			return p
		}
		if runtime.GOOS == "windows" && isProgram(p+".exe") {
			return p + ".exe"
		}
	}
	return ""
}

// isProgram reports whether bash would run the file at p. Windows has no
// executable bit: there a file is a program when it is an .exe or starts
// with "#!".
func isProgram(p string) bool {
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return false
	}
	if runtime.GOOS != "windows" {
		return st.Mode()&0o111 != 0
	}
	return isExe(p) || bytes.HasPrefix(fileHead(p), []byte("#!"))
}

func isExe(p string) bool { return strings.EqualFold(filepath.Ext(p), ".exe") }

// ExeName is the file name of the compiled program name on this system:
// name.exe on Windows and name elsewhere.
func ExeName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

// isShim reports whether the file at p is the guard's shim for name, in
// whichever checkout: a script whose start hands the call to `my-toolkit
// <name>-shim "$0"`.
func isShim(p, name string) bool {
	head := fileHead(p)
	return bytes.HasPrefix(head, []byte("#!")) && bytes.Contains(head, []byte(name+`-shim "$0"`))
}

// fileHead is the first 4096 bytes of the file at p, nil when unreadable.
func fileHead(p string) []byte {
	f, err := os.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()
	head := make([]byte, 4096)
	n, _ := io.ReadFull(f, head)
	return head[:n]
}

// scriptArgs names the variable Command hands a script's command line to sh in.
const scriptArgs = "MY_GUARD_SCRIPT_ARGS"

// Command is exec.CommandContext for a program RealProgram found or a git
// hook. Windows cannot start a script, so sh starts it there. The command
// line goes through the environment: on its own command line the sh of Git
// for Windows would expand * and take the quotes out of the arguments.
func Command(ctx context.Context, prog string, args ...string) *exec.Cmd {
	if runtime.GOOS != "windows" || isExe(prog) || !strings.ContainsAny(prog, `/\`) {
		return exec.CommandContext(ctx, prog, args...)
	}
	line := make([]string, 0, len(args)+1)
	for _, a := range append([]string{prog}, args...) {
		line = append(line, "'"+strings.ReplaceAll(a, "'", `'\''`)+"'")
	}
	cmd := exec.CommandContext(ctx, "sh", "-c", `eval "set -- $`+scriptArgs+`"; unset `+scriptArgs+`; exec "$@"`)
	cmd.Env = append(os.Environ(), scriptArgs+"="+strings.Join(line, " "))
	// Killing sh at the deadline leaves what it started holding the pipe.
	cmd.WaitDelay = time.Second
	return cmd
}
