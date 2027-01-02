package workspaces

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// projectOfFolder is the project on this computer whose folder is p's, written
// another way: through a link (~/Dropbox for ~/Library/CloudStorage/Dropbox),
// in another case on a disk that ignores it, with a slash at the end. nil
// when there is none. One in the lists wins over a hidden one, and that over
// an archived one. Only a folder of the same name is looked at on disk: a
// project on a sleeping share must not hold up adding another.
//
// Node's twin is electron/sameFolder.ts.
func projectOfFolder(ctx context.Context, db querier, p string) (*workspace, error) {
	at, err := os.Stat(p)
	if err != nil || !at.IsDir() {
		return nil, nil
	}
	names := []string{filepath.Base(p)}
	if real, err := filepath.EvalSymlinks(p); err == nil {
		names = append(names, filepath.Base(real))
	}
	rows, err := queryAll(ctx, db, ` WHERE "remote_host_id" IS NULL AND NOT COALESCE("is_temporary", 0) AND NOT COALESCE("is_session", 0) AND NOT COALESCE("is_worktree", 0) ORDER BY "archived_at" IS NOT NULL, "show_in_list" DESC, "created_at"`)
	if err != nil {
		return nil, err
	}
	for _, ws := range rows {
		dir := ws.Path()
		if dir == "" || isUNC(dir) != isUNC(p) {
			continue
		}
		name := filepath.Base(dir)
		if !strings.EqualFold(name, names[0]) && !strings.EqualFold(name, names[len(names)-1]) {
			continue
		}
		if fi, err := os.Stat(dir); err == nil && os.SameFile(at, fi) {
			return ws, nil
		}
	}
	return nil, nil
}

// isUNC reports a Windows share (\\server\share, \\wsl.localhost\…).
func isUNC(p string) bool {
	return strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//")
}
