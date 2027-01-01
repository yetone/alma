package herdrtranscript

import (
	"os"

	"golang.org/x/sys/windows"
)

// StatForFollow captures the file ID now. os.Stat on Windows can defer
// looking it up until os.SameFile, when the path may name a replacement.
func StatForFollow(path string) (os.FileInfo, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	// A writer must still be able to rename a new file into place.
	h, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "stat", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(h), path)
	defer f.Close()
	return f.Stat()
}

// fileIno is fs.Stats.ino where Go's FileInfo has none: 0. It only goes
// into stamps a database's writes are told by, with its time, size and
// data_version.
func fileIno(os.FileInfo) uint64 { return 0 }
