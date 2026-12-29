package acproutes

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/acpsession"
)

// The session /usage leaves is deleted; one with a message in it is not.
func TestReadKiroUsageForgetsItsOwnSession(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake CLI is a shell script")
	}
	bin, log := t.TempDir(), filepath.Join(t.TempDir(), "calls")
	script := `#!/bin/sh
echo "$*" >> "` + log + `"
case "$*" in
*/usage) echo "Estimated Usage" ;;
*--list-sessions*) echo '[{"sessions":[{"sessionId":"empty","messageCount":0},{"sessionId":"talked","messageCount":2}]}]' ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "kiro-cli"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	path := bin + ":/bin:/usr/bin"
	s := &Service{Host: acpsession.Host{GOOS: runtime.GOOS, Home: bin,
		Getenv: func(k string) string {
			if k == "PATH" {
				return path
			}
			return ""
		},
		Environ: func() []string { return []string{"PATH=" + path} }}}
	out, err := s.ReadKiroUsage(context.Background())
	if err != nil || !strings.Contains(out, "Estimated Usage") {
		t.Fatalf("%q, %v", out, err)
	}
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(calls), "--delete-session empty") || strings.Contains(string(calls), "talked") {
		t.Errorf("calls:\n%s", calls)
	}
}
