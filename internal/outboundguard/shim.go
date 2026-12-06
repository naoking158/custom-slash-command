package outboundguard

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
)

// RealProgram returns the first name in the directories of the PATH list
// path that is not a guard shim of any checkout, "" when there is none.
func RealProgram(name, path string) string {
	for _, d := range filepath.SplitList(path) {
		if d == "" {
			continue
		}
		p := filepath.Join(d, ExeName(name))
		st, err := os.Stat(p)
		if err != nil || st.IsDir() || (runtime.GOOS != "windows" && st.Mode()&0o111 == 0) || isShim(p, name) {
			continue
		}
		return p
	}
	return ""
}

// ExeName is the file name of the program name on this system: name.exe on
// Windows, where the guard's shims (scripts without the extension) are never
// taken for it, and name elsewhere.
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
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 4096)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	return bytes.HasPrefix(head, []byte("#!")) && bytes.Contains(head, []byte(name+`-shim "$0"`))
}
