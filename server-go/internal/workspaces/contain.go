package workspaces

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Containment: both Node (electron/pathContainment.ts) and Go decide lexical
// containment on a separator boundary (so "../proj-evil" is outside ".../proj")
// and require the real path of the target's deepest existing ancestor (also
// following dangling symlinks) to sit under the root's real path, so a symlink
// inside the workspace does not reach out of it.

type containMode int

const (
	// followAll resolves the whole target, so a symlink at the leaf must
	// point inside too (reads, writes, copy sources, copy destinations).
	followAll containMode = iota
	// leafAsIs resolves only the parent: the operation acts on the entry
	// itself (rename, move and delete act on a link, not its target).
	leafAsIs
)

// within reports whether p is root or below it, on a separator boundary.
func within(root, p string) bool {
	if p == root {
		return true
	}
	if strings.HasSuffix(root, string(filepath.Separator)) {
		return strings.HasPrefix(p, root)
	}
	return strings.HasPrefix(p, root+string(filepath.Separator))
}

const maxSymlinkHops = 40

// realish is the real path of p's deepest existing ancestor joined with the
// rest of p (which does not exist yet), also following dangling symlinks so a
// create/write through a dangling link cannot land outside the workspace.
func realish(p string) (string, error) {
	cur := p
	for range maxSymlinkHops {
		rest := ""
		check := cur
		followed := false
		for {
			real, err := filepath.EvalSymlinks(check)
			if err == nil {
				if rest == "" {
					return real, nil
				}
				return filepath.Join(real, rest), nil
			}
			if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
				return "", err
			}
			if fi, lerr := os.Lstat(check); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
				target, rerr := os.Readlink(check)
				if rerr != nil {
					return "", rerr
				}
				if !filepath.IsAbs(target) {
					realParent, perr := filepath.EvalSymlinks(filepath.Dir(check))
					if perr != nil {
						return "", perr
					}
					target = filepath.Join(realParent, target)
				}
				target = filepath.Clean(target)
				if rest != "" {
					target = filepath.Join(target, rest)
				}
				cur = target
				followed = true
				break
			}
			parent := filepath.Dir(check)
			if parent == check {
				return "", err
			}
			if rest == "" {
				rest = filepath.Base(check)
			} else {
				rest = filepath.Join(filepath.Base(check), rest)
			}
			check = parent
		}
		if !followed {
			return "", syscall.ELOOP
		}
	}
	return "", syscall.ELOOP
}

// containedPath resolves target against the workspace root. full is the
// lexical path the operation should use. ok=false means the target is
// outside the workspace (lexically or through a symlink); unsure means the
// check itself could not be completed (the caller defers to Node).
func containedPath(root, target string, absStays bool, mode containMode) (full string, ok, unsure bool) {
	if strings.ContainsRune(target, 0) || strings.ContainsRune(root, 0) || root == "" {
		return "", false, true
	}
	cleanRoot, err := filepath.Abs(root)
	if err != nil {
		return "", false, true
	}
	if absStays && filepath.IsAbs(target) {
		full = filepath.Clean(target)
	} else {
		full = filepath.Join(cleanRoot, target)
	}
	if !within(cleanRoot, full) {
		return full, false, false
	}
	realRoot, err := filepath.EvalSymlinks(cleanRoot)
	if err != nil {
		// No root on disk: nothing below it can be a link out of it.
		if errors.Is(err, fs.ErrNotExist) {
			return full, true, false
		}
		return "", false, true
	}
	check := full
	leaf := ""
	if mode == leafAsIs && full != cleanRoot {
		check, leaf = filepath.Dir(full), filepath.Base(full)
	}
	real, err := realish(check)
	if err != nil {
		return "", false, true
	}
	if leaf != "" {
		real = filepath.Join(real, leaf)
	}
	if !within(realRoot, real) {
		return full, false, false
	}
	return full, true, false
}

// isRoot reports whether full is the workspace root itself.
func isRoot(root, full string) bool {
	r, err := filepath.Abs(root)
	return err == nil && r == full
}

// ---- Node-style error messages -------------------------------------------

type errnoInfo struct{ code, desc string }

var errnoTable = map[syscall.Errno]errnoInfo{
	syscall.ENOENT:       {"ENOENT", "no such file or directory"},
	syscall.EACCES:       {"EACCES", "permission denied"},
	syscall.EPERM:        {"EPERM", "operation not permitted"},
	syscall.EEXIST:       {"EEXIST", "file already exists"},
	syscall.ENOTDIR:      {"ENOTDIR", "not a directory"},
	syscall.EISDIR:       {"EISDIR", "illegal operation on a directory"},
	syscall.ENOTEMPTY:    {"ENOTEMPTY", "directory not empty"},
	syscall.EXDEV:        {"EXDEV", "cross-device link not permitted"},
	syscall.ENOSPC:       {"ENOSPC", "no space left on device"},
	syscall.EROFS:        {"EROFS", "read-only file system"},
	syscall.ELOOP:        {"ELOOP", "too many symbolic links encountered"},
	syscall.ENAMETOOLONG: {"ENAMETOOLONG", "name too long"},
	syscall.EBUSY:        {"EBUSY", "resource busy or locked"},
	syscall.EINVAL:       {"EINVAL", "invalid argument"},
	syscall.EMFILE:       {"EMFILE", "too many open files"},
	syscall.EIO:          {"EIO", "i/o error"},
}

// nodeErr formats a filesystem error the way libuv errors read in Node:
// "CODE: description, op 'path'" (or "op 'a' -> 'b'" for two paths).
func nodeErr(err error, op string, paths ...string) string {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		if info, ok := errnoTable[errno]; ok {
			quoted := make([]string, len(paths))
			for i, p := range paths {
				quoted[i] = "'" + p + "'"
			}
			msg := info.code + ": " + info.desc + ", " + op
			if len(quoted) > 0 {
				msg += " " + strings.Join(quoted, " -> ")
			}
			return msg
		}
	}
	return err.Error()
}

func isNotExist(err error) bool { return errors.Is(err, fs.ErrNotExist) }

func isExist(err error) bool { return errors.Is(err, fs.ErrExist) }
