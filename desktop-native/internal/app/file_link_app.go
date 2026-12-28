package app

import (
	"os"
	"path/filepath"

	"github.com/yetone/alma/desktop-native/internal/i18n"
)

func (a *App) preferFileApp() bool {
	return !webFileUI && a.settingAt("chat.openFileLinksInDefaultApp") == true
}

func (a *App) fileLinkTip() string {
	if a.preferFileApp() && !a.artWorkspaceIsRemote(a.artS()) {
		// The file's type and location may only be known at click time.
		return i18n.T("chat.linkMenu.open", "Open")
	}
	return i18n.T("chat.endResource.reviewInSidebar", "Preview in sidebar")
}

// A chat can link to a program. Only hand known file types to the OS,
// never an unknown association, an executable, or a disguised symlink.
func (a *App) openLocalLinkInApp(path string) bool {
	if !filepath.IsAbs(path) || pathServer(path) != "" || hdcRunsWhenOpened(path) {
		return false
	}
	switch msgFileKind(path) {
	case "document", "image", "pdf", "html", "skill", "spreadsheet", "json", "yaml", "toml",
		"css", "typescript", "react", "java", "rust", "cplusplus", "notebook":
	case "code":
		// The general code icon also covers Ruby scripts, which a file
		// association can run even without Unix execute bits.
		switch msgExt(path) {
		case "go", "kt", "swift", "m", "mm", "cs", "sql":
		default:
			return false
		}
	default:
		if !hdcOpensInApp(path) && !hdcPreviewsInDock(path) {
			return false
		}
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 != 0 {
		return false
	}
	a.fileOpenDefault(path)
	return true
}
