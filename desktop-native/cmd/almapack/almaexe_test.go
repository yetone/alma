package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// Only a Windows package has alma.exe, twice the same from the same source:
// the app copies it to the user's folder again when its bytes change.
func TestAlmaExeStage(t *testing.T) {
	wt, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ALMA_WIN_SIGN_COMMAND", "")
	mac := t.TempDir()
	if err := (&packer{goos: "darwin", goarch: "arm64", wt: wt}).almaExeStage(mac); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(mac); len(left) != 0 {
		t.Errorf("in a macOS package: %v", left)
	}
	var first []byte
	for range 2 {
		rs := t.TempDir()
		if err := (&packer{goos: "windows", goarch: "amd64", wt: wt}).almaExeStage(rs); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(rs, filepath.FromSlash(almaExeRel)))
		if err != nil || !bytes.HasPrefix(b, []byte("MZ")) {
			t.Fatalf("no program: %v", err)
		}
		if first != nil && !bytes.Equal(first, b) {
			t.Error("two builds differ")
		}
		first = b
		t.Logf("alma.exe is %d KB", len(b)>>10)
	}
}
