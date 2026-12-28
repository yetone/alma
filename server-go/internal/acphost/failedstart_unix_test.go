//go:build !windows

package acphost

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/ai/acp"
)

// A throwaway agent that never answers initialize leaves nothing running.
func TestFailedProbeEndsTree(t *testing.T) {
	for name, run := range map[string]func(*Host, ProbeLaunch) error{
		"test": func(h *Host, l ProbeLaunch) error {
			ctx, cancel := context.WithTimeout(context.Background(), l.Timeout)
			defer cancel()
			_, err := h.ProbeSession(ctx, l)
			return err
		},
		"model discovery": func(h *Host, l ProbeLaunch) error {
			_, err := h.DiscoverSession(context.Background(), l)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			spawn, spawns := acp.SpawnFunc(acp.SpawnProcess), 0
			h := g442Host(t, &spawn, &spawns)
			file := filepath.Join(t.TempDir(), "pid")
			script := `/bin/sleep 60 >/dev/null 2>&1 & echo $! > "$1"; wait; /bin/sleep 60`
			err := run(h, ProbeLaunch{Command: "/bin/sh", Args: []string{"-c", script, "agent", file}, Cwd: t.TempDir(), Timeout: time.Second})
			if err == nil {
				t.Fatal("the agent answered")
			}
			b, _ := os.ReadFile(file)
			child, err := strconv.Atoi(strings.TrimSpace(string(b)))
			if err != nil {
				t.Fatal(err)
			}
			for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
				if syscall.Kill(child, 0) == syscall.ESRCH {
					return
				}
			}
			_ = syscall.Kill(child, syscall.SIGKILL)
			t.Error("the agent's child is still running")
		})
	}
}

// What an agent said in time is reported, though ending it goes past the
// try's time: here by a slow process list.
func TestDiscoverKeepsWhatAgentSaidPastTimeout(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "ps"), []byte("#!/bin/sh\nPATH=/usr/bin:/bin\n: > \"$0.started\"\nsleep 1.2\nexec ps \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	listing := filepath.Join(bin, "ps.started")
	// These errors come while the process list is read: they are not why it failed.
	const late = `n=0; until [ -e "$0" ]; do n=$((n+1)); [ $n -le 200 ] || exit 1; sleep 0.05; done; ` +
		`for i in 1 2 3; do echo "Error: retry $i failed" >&2; done; sleep 10`
	const offersAuth = `read l; echo '{"jsonrpc":"2.0","id":0,"result":{"protocolVersion":1,"authMethods":[{"id":"key"}]}}'; read l; `
	for _, c := range []struct {
		name, script, want string
		said               bool // AcpAgentSaid
	}{
		{"refuses initialize", `read l; echo '{"jsonrpc":"2.0","id":0,"error":{"code":-32000,"message":"invalid API key"}}'; read l`, "invalid API key", false},
		{"refuses authenticate", offersAuth + `echo '{"jsonrpc":"2.0","id":1,"error":{"code":-32603,"message":"Internal error","data":{"details":"auth required"}}}'; read l`,
			"Internal error: auth required", false},
		{"closes stdout in initialize", `read l; echo 'Error: invalid API key' >&2; exec 1>&-; ` + late,
			`"an-agent" failed to start: Error: invalid API key`, true},
		{"says nothing in time", `read l; ` + late,
			`Timeout: "an-agent" did not respond. Make sure it is installed and working.`, false},
		{"closes stdout in authenticate", offersAuth + `exec 1>&-; sleep 10`, "ACP connection closed", false},
	} {
		_ = os.Remove(listing)
		var stderr stderrBuf
		spawns := 0
		spawn := acp.SpawnFunc(func(cmd string, args []string, cwd string, env []string, w io.Writer) (*acp.AgentProcess, error) {
			return acp.SpawnProcess(cmd, args, cwd, env, io.MultiWriter(w, &stderr))
		})
		h := g442Host(t, &spawn, &spawns)
		_, err := h.DiscoverSession(context.Background(), ProbeLaunch{AcpCommand: "an-agent", Command: "/bin/sh", Args: []string{"-c", c.script, listing}, Cwd: t.TempDir(),
			AuthMethodID: "key", Timeout: time.Second})
		if strings.HasSuffix(c.script, late) && !strings.Contains(stderr.String(), "retry 3") {
			t.Errorf("%s: the late errors did not come", c.name)
		}
		if err == nil || err.Error() != c.want {
			t.Errorf("%s: %v", c.name, err)
		}
		var said interface{ AcpAgentSaid() bool }
		if marked := errors.As(err, &said); marked != c.said {
			t.Errorf("%s: marked as said: %v", c.name, marked)
		} else if marked && !said.AcpAgentSaid() {
			t.Errorf("%s: AcpAgentSaid is false", c.name)
		}
	}
}
