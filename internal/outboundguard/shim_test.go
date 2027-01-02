package outboundguard

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeProgram writes an executable file called name in dir, which it makes.
func writeProgram(t *testing.T, dir, name, body string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func pathList(dirs ...string) string { return strings.Join(dirs, string(os.PathListSeparator)) }

func TestRealProgramSkipsTheShimsOfEveryCheckout(t *testing.T) {
	for _, name := range []string{"git", "gh"} {
		t.Run(name, func(t *testing.T) {
			shim, err := os.ReadFile(filepath.Join("..", "..", "scripts", "hooks", "shims", name))
			if err != nil {
				t.Fatal(err)
			}
			root := t.TempDir()
			a, b, linked := filepath.Join(root, "a"), filepath.Join(root, "b"), filepath.Join(root, "linked")
			writeProgram(t, a, name, string(shim))
			shimB := writeProgram(t, b, name, string(shim))
			if err := os.MkdirAll(linked, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(shimB, filepath.Join(linked, name)); err != nil {
				t.Fatal(err)
			}
			want := writeProgram(t, filepath.Join(root, "real"), name, "#!/bin/sh\necho real\n")

			if got := RealProgram(name, pathList(a, linked, b, filepath.Dir(want))); got != want {
				t.Errorf("RealProgram = %q, want %q", got, want)
			}
			if got := RealProgram(name, pathList(a, linked, b)); got != "" {
				t.Errorf("RealProgram with only shims = %q, want \"\"", got)
			}
		})
	}
}

// A script in front of the compiled program is what bash runs, on Windows
// too: a test's stub gh in front of the real gh.exe is such a script.
func TestRealProgramTakesAScriptInFrontOfTheCompiledProgram(t *testing.T) {
	root := t.TempDir()
	stub := writeProgram(t, filepath.Join(root, "stub"), "gh", "#!/bin/sh\n")
	compiled := writeProgram(t, filepath.Join(root, "compiled"), ExeName("gh"), "MZ")
	stubDir, compiledDir := filepath.Dir(stub), filepath.Dir(compiled)
	if got := RealProgram("gh", pathList(stubDir, compiledDir)); got != stub {
		t.Errorf("RealProgram with the script first = %q, want %q", got, stub)
	}
	if got := RealProgram("gh", pathList(compiledDir, stubDir)); got != compiled {
		t.Errorf("RealProgram with the compiled program first = %q, want %q", got, compiled)
	}
}

func TestCommandGivesAScriptItsArgumentsUnchanged(t *testing.T) {
	dir := t.TempDir()
	script := writeProgram(t, filepath.Join(dir, "it's a dir"), "gh", "#!/bin/sh\nprintf '<%s>' \"$@\"\n")
	args := []string{"pr", "", "two words", "*", "don't", `a "b" \c\`, `C:\x\`, "$HOME `x`", "@file", "/repos/me/app", "line\nbreak", "日本語"}
	cmd := Command(context.Background(), script, args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if want := "<" + strings.Join(args, "><") + ">"; string(out) != want {
		t.Errorf("the script got %q, want %q", out, want)
	}
}

func TestCommandPassesTheExitStatusOfAScriptOn(t *testing.T) {
	script := writeProgram(t, t.TempDir(), "gh", "#!/bin/sh\nexit 7\n")
	cmd := Command(context.Background(), script)
	if err := cmd.Run(); err == nil || cmd.ProcessState.ExitCode() != 7 {
		t.Errorf("Run = %v, want exit status 7", err)
	}
}

// The tests' PATH never leads to the real gh (see clearInheritedEnv).
func TestGhWithoutAStubFails(t *testing.T) {
	out, err := Command(context.Background(), RealProgram("gh", os.Getenv("PATH")), "--version").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "without a stub") {
		t.Errorf("gh --version = %q, %v; want the failure of tests/no-gh/gh", out, err)
	}
}
