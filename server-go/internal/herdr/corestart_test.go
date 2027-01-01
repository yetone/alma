package herdr

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

type startCall struct {
	File       string
	Args       []string
	NoTerminal bool
}

// TestStartCoreMirrorsNode: startWith's commands, from core-setup.ts.
func TestStartCoreMirrorsNode(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "..", "electron", "herdr", "core-setup.ts"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		// repairLostSession's 'restart' is Node's alone (a woken Node
		// without ALMA_HERDR_AUTOSTART=0 runs it); the boot start is 'start'.
		"private async startWith(bin: string, verb: 'start' | 'restart' = 'start'): Promise<void> {",
		"await this.run(bin, ['server', verb], { timeout: 30_000, env: this.env, cwd: this.home });",
		"cwd: opts.cwd,",
		"const shell = this.env.SHELL && path.isAbsolute(this.env.SHELL) ? this.env.SHELL : '/bin/zsh';",
		"const quoted = `'${bin.replace(/'/g, `'\\\\''`)}'`;",
		"await this.run(shell, ['-ilc', `exec ${quoted} server ${verb}`], { timeout: 30_000, env: this.env, noTerminal: true });",
		"killSignal: 'SIGKILL',",
		"...(opts.noTerminal && process.platform !== 'win32' ? { detached: true } : {}),",
		"if (e && typeof e.message === 'string' && e.message) return e.message;",
	} {
		if !strings.Contains(string(src), want) {
			t.Errorf("core-setup.ts changed: %q gone", want)
		}
	}
	idx, err := os.ReadFile(filepath.Join("..", "..", "..", "electron", "herdr", "index.ts"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		// Use Herdr off (b67d451b2): no start; Go's lazyBootWork skips
		// watchHerdr then too.
		"if (this.setup && process.env.ALMA_HERDR_AUTOSTART !== '0' && this.herdrWanted()) {",
		"if (!(await this.setup.start())) return false;",
		// A core online at boot: Go only wakes Node ("herdr online") and
		// leaves ALMA_HERDR_AUTOSTART alone, so Node's repair still runs; a
		// core Go started is in this session and needs none.
		"else if (online && this.hub.backends().core) void this.repairCoreSession();",
	} {
		if !strings.Contains(string(idx), want) {
			t.Errorf("index.ts changed: %q gone", want)
		}
	}
}

func TestStartCore(t *testing.T) {
	ctx := context.Background()
	bin := "/Users/o'neil/.local/bin/herdr-core"
	record := func(fail map[string]error) (*[]startCall, Run) {
		var calls []startCall
		return &calls, func(_ context.Context, file string, args []string, _ []string, nt bool) error {
			calls = append(calls, startCall{file, args, nt})
			return fail[file]
		}
	}
	direct := startCall{bin, []string{"server", "start"}, false}
	viaShell := func(sh string) startCall {
		return startCall{sh, []string{"-ilc", `exec '/Users/o'\''neil/.local/bin/herdr-core' server start`}, true}
	}

	shell := filepath.Join(t.TempDir(), "bash") // absolute on Windows test hosts too
	calls, run := record(nil)
	if err := StartCore(ctx, bin, []string{"SHELL=" + shell}, "darwin", run); err != nil || !reflect.DeepEqual(*calls, []startCall{viaShell(shell)}) {
		t.Fatalf("login shell: %v %+v", err, *calls)
	}
	calls, run = record(nil)
	if err := StartCore(ctx, bin, []string{"SHELL=bash"}, "linux", run); err != nil || !reflect.DeepEqual(*calls, []startCall{viaShell("/bin/zsh")}) {
		t.Fatalf("relative SHELL: %v %+v", err, *calls)
	}
	calls, run = record(map[string]error{"/bin/zsh": errors.New("rc broke")})
	if err := StartCore(ctx, bin, nil, "darwin", run); err != nil || !reflect.DeepEqual(*calls, []startCall{viaShell("/bin/zsh"), direct}) {
		t.Fatalf("fallback: %v %+v", err, *calls)
	}
	calls, run = record(map[string]error{"/bin/zsh": errors.New("rc broke"), bin: errors.New("no")})
	if err := StartCore(ctx, bin, nil, "darwin", run); err == nil || err.Error() != "rc broke" || len(*calls) != 2 {
		t.Fatalf("both fail: %v %+v", err, *calls)
	}
	calls, run = record(nil)
	if err := StartCore(ctx, `C:\hc\herdr-core.exe`, []string{"SHELL=/bin/bash"}, "windows", run); err != nil ||
		!reflect.DeepEqual(*calls, []startCall{{`C:\hc\herdr-core.exe`, []string{"server", "start"}, false}}) {
		t.Fatalf("windows: %v %+v", err, *calls)
	}

	for in, want := range map[string]string{
		`{"error":{"message":"port in use"}}`: "port in use",
		`{"error":{"message":""}}`:            `{"error":{"message":""}}`,
		`{"error":{"message":3}}`:             `{"error":{"message":3}}`,
		"plain words":                         "plain words",
	} {
		if got := readableError(in); got != want {
			t.Errorf("readableError(%q) = %q", in, got)
		}
	}
}

func TestWindowsCoreWorkingDirectory(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows only")
	}
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	if err := os.Mkdir(filepath.Join(home, "home-marker"), 0700); err != nil {
		t.Fatal(err)
	}
	// A daemon inheriting Alma's working directory can lock Scoop's current link.
	args := []string{"/d", "/c", "if", "not", "exist", "home-marker", "exit", "/b", "1"}
	if err := runCommand(context.Background(), "cmd.exe", args, nil, false); err != nil {
		t.Fatalf("expected core to start in the user profile: %v", err)
	}
}

func TestRunCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh")
	}
	ctx := context.Background()
	if err := runCommand(ctx, "/bin/sh", []string{"-c", "exit 0"}, nil, true); err != nil {
		t.Fatal(err)
	}
	err := runCommand(ctx, "/bin/sh", []string{"-c", `echo one >&2; echo '{"error":{"message":"hc says no"}}' >&2; echo >&2; exit 3`}, nil, false)
	if err == nil || err.Error() != "hc says no" {
		t.Fatalf("stderr's last line: %v", err)
	}
	if err := runCommand(ctx, "/bin/sh", []string{"-c", "exit 4"}, nil, false); err == nil || err.Error() != "exit status 4" {
		t.Fatalf("no stderr: %v", err)
	}
	// The timeout's SIGKILL reaches a child that holds stdout/stderr open.
	ctx2, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := runCommand(ctx2, "/bin/sh", []string{"-c", "sleep 30 & sleep 30"}, nil, true); err == nil || time.Since(start) > 5*time.Second {
		t.Fatalf("timeout: %v after %v", err, time.Since(start))
	}
}
