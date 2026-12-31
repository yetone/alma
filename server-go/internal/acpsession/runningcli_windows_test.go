//go:build windows

package acpsession

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/ai/acp"
)

func TestManagerPrependedAlmaCmdWinsOnWindows(t *testing.T) {
	root := t.TempDir()
	cliDir := filepath.Join(root, "cli-42")
	globalDir := filepath.Join(root, "global-alma-bin")
	if err := os.MkdirAll(cliDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(globalDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cliDir, "alma.cmd"), []byte("@echo off\r\necho running-instance\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(globalDir, "alma.cmd"), []byte("@echo off\r\necho global-stale\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	r := newRig(t)
	basePath := globalDir + ";" + os.Getenv("SystemRoot") + `\System32`
	r.m.d.Host = Host{
		GOOS: "windows",
		Home: t.TempDir(),
		Getenv: func(k string) string {
			if strings.EqualFold(k, "path") {
				return basePath
			}
			return os.Getenv(k)
		},
		Environ: func() []string {
			return append([]string{"Path=" + basePath}, "SystemRoot="+os.Getenv("SystemRoot"))
		},
	}
	r.m.d.RunningCliDir = func() string { return cliDir }
	r.m.d.SecretEnv = func() map[string]string { return map[string]string{"PATH": basePath} }
	r.session("win-cli", SessionConfig{Command: "codex-acp", Cwd: root})

	env := acp.MergeEnv(append([]string{"Path=" + basePath}, os.Environ()...), r.spawns[0].Env)
	cmd := exec.Command("cmd.exe", "/d", "/c", "alma")
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("cmd.exe /d /c alma failed: %v (%s)", err, string(out))
	}
	if got := strings.TrimSpace(string(out)); got != "running-instance" {
		t.Fatalf("alma resolved to %q, want running-instance", got)
	}
}
