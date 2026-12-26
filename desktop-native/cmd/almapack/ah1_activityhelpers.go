package main

import (
	"os"
	"path/filepath"
	"runtime"
)

// The Activity Recorder's Swift helpers (OCR, input monitor, browser tab)
// were only ever compiled on the user's Mac with /usr/bin/swiftc, which a
// Mac without the Command Line Tools does not have: the recorder kept its
// screenshots but never read a word of them (Discord: zevin_zh). They are
// built here instead, by server-go's cmd/activity-helpers, into
// alma-server/resources/activity-helpers, each beside the source it was
// built from; both recorders use one while its source is theirs and fall
// back to swiftc otherwise. A build that fails ships without them (the
// recorder compiles as before), with a warning.
func (p *packer) ah1StageActivityHelpers(srv string) {
	if p.goos != "darwin" {
		return
	}
	out := filepath.Join(filepath.Dir(srv), "activity-helpers")
	if runtime.GOOS != "darwin" {
		logf("warning: the Activity Recorder's helpers need macOS (swiftc) to build; shipping without them")
		return
	}
	if err := os.RemoveAll(out); err != nil {
		logf("warning: activity helpers: %v", err)
		return
	}
	env := []string{"GOTOOLCHAIN=" + runtime.Version(), "CGO_ENABLED=0"}
	err := command(filepath.Join(p.repo, "server-go"), env, "go", "run", "./cmd/activity-helpers",
		"-out", out, "-arch", p.goarch, "-macos", macMinimumSystemVersion)
	if err != nil {
		os.RemoveAll(out)
		logf("warning: the Activity Recorder's helpers do not build (%v); shipping without them", err)
		return
	}
	logf("Staged %s", filepath.Join("Resources", "activity-helpers"))
}
