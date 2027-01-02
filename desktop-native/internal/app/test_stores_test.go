package app

import (
	"fmt"
	"os"
	"path/filepath"
)

// The tests keep their own local stores. With the computer's real ones, what
// one test left there (a project's filter on "p1") changed what a later run
// saw, and a run on a computer with Alma wrote into that Alma's files.
func init() {
	dir := filepath.Join(os.TempDir(), fmt.Sprintf("alma-app-test-%d", os.Getpid()))
	cvLocalPath = func() string { return filepath.Join(dir, "native-local-storage.json") }
	if os.Getenv("ALMA_NATIVE_PREFS") == "" {
		sharedTestPrefs = filepath.Join(dir, "ui-prefs.json")
		os.Setenv("ALMA_NATIVE_PREFS", sharedTestPrefs)
	}
}

// sharedTestPrefs is the file of the tests that name none of their own.
var sharedTestPrefs string

// forgetDocks drops the side panels other tests left open: nearly every
// test's chat is called "t1".
func forgetDocks() {
	if p := os.Getenv("ALMA_NATIVE_PREFS"); p != "" && p == sharedTestPrefs && len(c1ArtReadSessions()) > 0 {
		artPrefSet(c1ArtSessionsKey, map[string]c1ArtDockSession{})
	}
}
