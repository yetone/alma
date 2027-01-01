//go:build windows || js

package nupdate

import "os"

// ad1CreateErr is why an entry cannot be created in dir, or nil. There is
// no access(2) here, so it creates one and removes it.
func ad1CreateErr(dir string) error {
	probe, err := os.MkdirTemp(dir, ".alma-update-probe-")
	if err != nil {
		return err
	}
	os.Remove(probe)
	return nil
}
