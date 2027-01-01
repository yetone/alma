//go:build windows

package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodechild"
	"github.com/yetone/alma/server-go/internal/schema"
	"github.com/yetone/alma/server-go/internal/store"
)

// G439: terminal.shell on win32 (resolveTerminalShell with PATHEXT).
func TestG439ResolveTerminalShellWin(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	os.MkdirAll(filepath.Join(bin, "adir"), 0o755)
	os.WriteFile(filepath.Join(bin, "myshell.exe"), nil, 0o644)
	os.WriteFile(filepath.Join(bin, "tool.cmd"), nil, 0o644)
	e := g439Env("USERPROFILE", dir, "Path", `Q:\none;;`+bin, "PATHEXT", ".EXE;.CMD")
	for in, want := range map[string]string{
		"myshell":                     filepath.Join(bin, "myshell.exe"),
		`"myshell"`:                   filepath.Join(bin, "myshell.exe"),
		"myshell.exe":                 filepath.Join(bin, "myshell.exe"),
		"tool":                        filepath.Join(bin, "tool.cmd"),
		`~\bin\myshell`:               filepath.Join(bin, "myshell.exe"),
		filepath.Join(bin, "myshell"): filepath.Join(bin, "myshell.exe"),
		`bin\myshell`:                 "",
		"adir":                        "",
		"missing":                     "",
	} {
		if got := resolveTerminalShell(e, in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if got := getTerminalShell(e, "missing", `C:\def.exe`); got != `C:\def.exe` {
		t.Errorf("fallback: %q", got)
	}
}

func g439Env(kv ...string) *orderedEnv {
	e := &orderedEnv{m: map[string]string{}}
	for i := 0; i+1 < len(kv); i += 2 {
		e.set(kv[i], kv[i+1])
	}
	return e
}

func TestG439Win32ResolveCwd(t *testing.T) {
	for in, want := range map[string]string{
		`C:/x/./y\`: `C:\x\y`, `d:\a\..\b`: `d:\b`, `C:\`: `C:\`,
	} {
		if got, ok := win32ResolveCwd(in); !ok || got != want {
			t.Errorf("%q: %q %v, want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{`\\srv\share\x`, `C:rel`, `rel\x`, `\x`} {
		if _, ok := win32ResolveCwd(in); ok {
			t.Errorf("%q should be Node's", in)
		}
	}
}

// G439: the whole spec on Windows while Node is idle.
func TestG439TermSpecWindows(t *testing.T) {
	t.Setenv("ALMA_NODE_GEN_LAZY_TERMSPEC", "")
	t.Setenv("ALMA_NODE_WIN_SHELL", "")
	ctx := context.Background()
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	os.MkdirAll(bin, 0o755)
	os.WriteFile(filepath.Join(bin, "myshell.exe"), nil, 0o644)
	script := filepath.Join(root, "server.mjs")
	os.WriteFile(script, []byte("// alma-version: 9.9.9\n"), 0o644)
	dbPath := filepath.Join(root, "chat_threads.db")
	if _, err := schema.Migrate(ctx, dbPath); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ws := filepath.Join(root, "ws")
	mustExec(t, db, `INSERT INTO workspaces (id, path, name, created_at, updated_at) VALUES ('w1', ?, 'app', 'x', 'x')`, filepath.ToSlash(ws)+"/")
	mustExec(t, db, `INSERT INTO workspaces (id, path, name, created_at, updated_at) VALUES ('w3', '\\srv\share', 'unc', 'x', 'x')`)
	mustExec(t, db, `INSERT INTO app_settings (id, settings_data, created_at, updated_at) VALUES ('default', ?, 'x', 'x')`,
		`{"general":{"windowsShell":"powershell"},"terminal":{"shell":"myshell"}}`)
	s := &Server{Child: nodechild.New(nodechild.Config{Lazy: true}), db: db, nodeScript: script, nodeEnv: []string{
		"Path=" + bin, "PATHEXT=.EXE", "USERPROFILE=" + root, "ALMA_WEB_DIR=" + root, "Lang=x",
	}}
	def, ok := s.winShellInfo(ctx)
	if !ok {
		t.Fatal("winShellInfo")
	}
	spec := func(kind string) (file, cwd string, env []string) {
		o, why := s.termSpecIdle(ctx, kind, "w1", nil)
		if o == nil {
			t.Fatalf("%s: Node's (%s)", kind, why)
		}
		sp, _ := jsonx.AsObject(o.Val("spec"))
		file, _ = sp.Val("file").(string)
		cwd, _ = sp.Val("cwd").(string)
		for _, x := range sp.Val("env").([]any) {
			env = append(env, x.(string))
		}
		return
	}
	// A broken Bash override must not break a tab or an interactive exec.
	mustExec(t, db, `UPDATE app_settings SET settings_data = ?`,
		`{"general":{"windowsShell":"powershell","customAgentShell":{"enabled":true}},"terminal":{"shell":"myshell"}}`)
	file, cwd, env := spec("create")
	if file != filepath.Join(bin, "myshell.exe") || cwd != ws {
		t.Fatalf("create: %q %q", file, cwd)
	}
	joined := strings.Join(env, "\n")
	for _, want := range []string{"TERM=xterm-256color", "LANG=en_US.UTF-8", "Lang=x", "ALMA_HEADLESS=1", "ALMA_VERSION=9.9.9"} {
		if !strings.Contains("\n"+joined+"\n", "\n"+want+"\n") {
			t.Errorf("env lacks %s:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "PWD=") {
		t.Errorf("win32 adds no PWD:\n%s", joined)
	}
	want := def.Path
	if want == "" {
		want = "cmd.exe"
	}
	if file, _, _ = spec("exec"); file != want {
		t.Errorf("exec shell %q, want %q", file, want)
	}
	if o, why := s.termSpecIdle(ctx, "create", "w3", nil); o != nil || why != "workspace path" {
		t.Errorf("unc: %v %q", o, why)
	}
	t.Setenv("ALMA_NODE_WIN_SHELL", "1")
	if o, why := s.termSpecIdle(ctx, "create", "w1", nil); o != nil || why != "windows shell switched off" {
		t.Errorf("switch: %v %q", o, why)
	}
}
