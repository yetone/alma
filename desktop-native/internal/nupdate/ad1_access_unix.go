//go:build !windows && !js

package nupdate

import (
	"os"
	"syscall"
)

// ad1Writable reports whether this user may create and remove entries in
// path (access(2) W_OK, which counts owner, group and ACLs).
func ad1Writable(path string) bool { return syscall.Access(path, 0x2) == nil }

// ad1CreateErr is why this user cannot create an entry in dir, or nil,
// asked without writing to it: an update check must cause no file events.
func ad1CreateErr(dir string) error {
	st, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		err = syscall.ENOTDIR
	} else {
		err = syscall.Access(dir, 0x2|0x1) // W_OK|X_OK
	}
	if err != nil {
		return &os.PathError{Op: "write", Path: dir, Err: err}
	}
	return nil
}
