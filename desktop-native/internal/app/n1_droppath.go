package app

import "strings"

// n1DropPathOK is localFilePath.ts isAbsolutePath (f38cc2d2): only an
// absolute path counts. A file dragged out of an archive window (WinRAR)
// can report a bare relative name, which os.Stat would resolve against the
// app's working directory. The native drop carries no bytes to fall back
// on, so the user is told instead of a wrong file being attached.
func (a *App) n1DropPathOK(path string) bool {
	if strings.HasPrefix(path, "/") || strings.HasPrefix(path, `\\`) ||
		(len(path) > 2 && path[1] == ':' && (path[2] == '\\' || path[2] == '/')) {
		return true
	}
	a.update(func() {
		a.cmpAttachFailed(path)
	})
	return false
}
