package server

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
)

func TestRunningCliDirPackagedAndMissing(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	resDir := filepath.Join(root, "resources")
	if err := os.MkdirAll(filepath.Join(resDir, "cli"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(resDir, "bun"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(resDir, "cli", "alma"), []byte("#!/usr/bin/env bun\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(resDir, "bun", bunExeName()), []byte("bun"), 0o700); err != nil {
		t.Fatal(err)
	}
	s := &Server{
		nodeBin: "node",
		nodeEnv: []string{
			"ALMA_RESOURCES_PATH=" + resDir,
			"ALMA_USER_DATA_DIR=" + dataDir,
		},
	}
	got := s.runningCliDir()
	want := filepath.Join(dataDir, "scratch", "cli-"+strconv.Itoa(os.Getpid()))
	if got != want {
		t.Fatalf("runningCliDir() = %q, want %q", got, want)
	}
	if !fileExists(filepath.Join(got, "alma")) {
		t.Fatalf("missing POSIX wrapper in %s", got)
	}
	if runtime.GOOS == "windows" && !fileExists(filepath.Join(got, "alma.cmd")) {
		t.Fatalf("missing Windows alma.cmd wrapper in %s", got)
	}

	// Missing CLI source degrades to "".
	empty := &Server{
		nodeBin: "node",
		nodeEnv: []string{
			"ALMA_RESOURCES_PATH=" + filepath.Join(root, "no-resources"),
			"ALMA_USER_DATA_DIR=" + dataDir,
		},
	}
	if got := empty.runningCliDir(); got != "" {
		t.Fatalf("missing CLI source returned %q, want empty", got)
	}
}
