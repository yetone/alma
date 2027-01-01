package nupdate

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// An installer works silently for up to a minute after Alma is gone, and
// nothing on screen says so. Alma opened by hand in that time came up from
// a half-replaced folder: alma-server.exe was still being written, so the
// server did not start, and the installer then ended that Alma and opened
// it once more. So the helper leaves a marker while it installs
// (k2NSISHelper), and an Alma that finds one asks the helper to open it
// when the new version is in place, and goes (X: @hydracide).

const (
	in1File = "installing" // in the work folder: "<helper pid>|<target>"
	// in1DoneEnv is set by the helper for the Alma it opens, which must
	// not wait for that same helper.
	in1DoneEnv = "ALMA_AFTER_UPDATE"
	// in1MaxAge: a marker older than this is one a power cut left.
	in1MaxAge = 15 * time.Minute
)

// JoinInstall reports whether an installer is replacing target right now.
// Its helper has then been asked to open Alma afterwards; the caller exits
// at once, before it holds any of target's files longer than it must.
func JoinInstall(cacheDir, target string) bool {
	if os.Getenv(in1DoneEnv) != "" {
		os.Unsetenv(in1DoneEnv) // not for the server and what it starts
		return false
	}
	if cacheDir == "" || target == "" {
		return false
	}
	entries, _ := os.ReadDir(cacheDir)
	for _, e := range entries {
		if !e.IsDir() || !strings.Contains(e.Name(), ".update-") {
			continue
		}
		work := filepath.Join(cacheDir, e.Name())
		mark := filepath.Join(work, in1File)
		st, err := os.Stat(mark)
		if err != nil || time.Since(st.ModTime()) > in1MaxAge {
			continue
		}
		b, _ := os.ReadFile(mark)
		id, dir, _ := strings.Cut(strings.TrimSpace(string(b)), "|")
		pid, err := strconv.Atoi(id)
		if err != nil || !strings.EqualFold(filepath.Clean(dir), filepath.Clean(target)) || !in1Alive(pid) {
			continue
		}
		if os.WriteFile(filepath.Join(work, "relaunch"), nil, 0o644) != nil {
			continue
		}
		// The helper removes the marker before it looks for "relaunch":
		// still there, it will see ours; gone, it may not have.
		if _, err := os.Stat(mark); err == nil {
			return true
		}
	}
	return false
}
