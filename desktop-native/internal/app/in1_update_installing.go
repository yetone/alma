package app

import (
	"os"
	"path/filepath"
	"runtime"

	"github.com/yetone/alma/desktop-native/internal/nupdate"
)

// JoinInstall reports whether Alma was opened while its installer is still
// putting the new version in place (Windows): the installer opens Alma
// itself when it is done, and this one goes (nupdate/in1_installing.go).
func JoinInstall() bool {
	if runtime.GOOS != "windows" {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	return nupdate.JoinInstall(c3UpdCacheDir(), filepath.Dir(exe))
}
