package outboundguard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRealProgramSkipsTheShimsOfEveryCheckout(t *testing.T) {
	for _, name := range []string{"git", "gh"} {
		t.Run(name, func(t *testing.T) {
			shim, err := os.ReadFile(filepath.Join("..", "..", "scripts", "hooks", "shims", name))
			if err != nil {
				t.Fatal(err)
			}
			root := t.TempDir()
			write := func(dir, body string) string {
				d := filepath.Join(root, dir)
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(d, name), []byte(body), 0o755); err != nil {
					t.Fatal(err)
				}
				return d
			}
			a := write("a", string(shim))
			b := write("b", string(shim))
			linked := filepath.Join(root, "linked")
			if err := os.MkdirAll(linked, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(b, name), filepath.Join(linked, name)); err != nil {
				t.Fatal(err)
			}
			real := write("real", "#!/bin/sh\necho real\n")
			shims := []string{a, linked, b}

			got := RealProgram(name, strings.Join(append(shims, real), string(os.PathListSeparator)))
			if want := filepath.Join(real, name); got != want {
				t.Errorf("RealProgram = %q, want %q", got, want)
			}
			if got := RealProgram(name, strings.Join(shims, string(os.PathListSeparator))); got != "" {
				t.Errorf("RealProgram with only shims = %q, want \"\"", got)
			}
		})
	}
}
