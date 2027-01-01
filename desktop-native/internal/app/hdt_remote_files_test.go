package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestHdtSafeName: a name from another computer stays inside the folder it
// is put in, and is one every system takes.
func TestHdtSafeName(t *testing.T) {
	for in, want := range map[string]string{
		"a b.pdf":           "a b.pdf",
		"报告 (1).docx":       "报告 (1).docx",
		"../../.ssh/keys":   "keys",
		`..\..\Start\x.lnk`: "x.lnk",
		"..":                "file",
		"":                  "file",
		"a/":                "file",
		"what?:now.txt":     "what__now.txt",
		"line\nbreak":       "line_break",
		".env":              ".env",
	} {
		if got := hdtSafeName(in); got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}
}

// TestHdtPruneCopies: copies from more than a day ago go, newer ones stay.
func TestHdtPruneCopies(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	for name, age := range map[string]time.Duration{"old": 25 * time.Hour, "new": time.Hour} {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(dir, now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	hdtPruneCopies(root, now)
	list, _ := os.ReadDir(root)
	if len(list) != 1 || list[0].Name() != "new" {
		t.Errorf("left %v, want only new", list)
	}
}
