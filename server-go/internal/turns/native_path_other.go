//go:build !windows

package turns

import (
	"os"
	"path/filepath"
	"strings"
)

// nativeWindows: the win32 rules apply (native_path_windows.go).
const nativeWindows = false

func (w *nativeWorkspace) resolve(target string) (string, error) {
	if w.remote != nil {
		return w.remoteResolve(target)
	}
	if jsTrim(target) == "" {
		return "", errNativeFallback
	}
	p := target
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", errNativeFallback
		}
		p = filepath.Join(home, p[1:])
	}
	var resolved string
	if filepath.IsAbs(p) {
		resolved = filepath.Clean(p)
	} else {
		resolved = filepath.Join(w.root, p)
	}
	if err := checkBotPathAllowed(w.root, w.botConfigDir, resolved); err != nil {
		return "", err
	}
	return resolved, nil
}

func (w *nativeWorkspace) rel(p string) string {
	if w.remote != nil {
		return w.remoteRel(p)
	}
	r, err := filepath.Rel(w.root, p)
	if err != nil || r == "" {
		return "."
	}
	return r
}
