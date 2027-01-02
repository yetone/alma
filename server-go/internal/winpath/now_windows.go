//go:build windows

package winpath

import (
	"log"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Now is the PATH a program started from Explorer would get now: the
// computer's and the user's, read from the registry by Windows itself.
// "" when it can't be read.
func Now() string {
	var token windows.Token
	if windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY|windows.TOKEN_DUPLICATE, &token) != nil {
		return ""
	}
	defer token.Close()
	env, err := token.Environ(false)
	if err != nil {
		return ""
	}
	for _, kv := range env {
		if k, v, _ := strings.Cut(kv, "="); strings.EqualFold(k, "path") {
			return v
		}
	}
	return ""
}

// root is Windows' own folder, asked of Windows: the environment may lack it.
func root() string {
	if d, err := windows.GetSystemWindowsDirectory(); err == nil && d != "" {
		return d
	}
	return os.Getenv("SystemRoot")
}

// WithTools is env with the folders of Windows' own programs on its PATH.
func WithTools(env []string) []string { return withTools(env, root()) }

// PowerShell is the one every Windows has, by its full path.
func PowerShell() string {
	p := filepath.Join(root(), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	if _, err := os.Stat(p); err != nil {
		return "powershell.exe"
	}
	return p
}

// Repair gives this process, and so everything it starts, a PATH with
// Windows' own programs on it and its %NAMES% read.
func Repair() {
	cur := os.Getenv("PATH")
	want := cur
	if strings.Contains(want, "%") {
		if read, err := registry.ExpandString(want); err == nil {
			want = read
		}
	}
	if r := strings.TrimRight(root(), `\/`); r != "" {
		want = Widen(want, toolDirs(r))
	}
	if want != cur && os.Setenv("PATH", want) == nil {
		log.Printf("[alma-server] PATH lacked Windows' own folders, or had %%NAMES%% unread: put right")
	}
}
