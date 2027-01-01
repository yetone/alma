package turns

import (
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

// G300: Bash under PowerShell — bindRunningCli's $env:PATH line, the
// shell's label, and RTK's call-operator prefix with no rewrite.
func TestG300PowerShellSpawn(t *testing.T) {
	root := t.TempDir()
	cfg := &nodebridge.TurnNativeBash{Shell: "pwsh.exe", ShellArgs: []string{"-Command"}, CliDir: `C:\it's\cli`, ShellType: "powershell", ScratchDir: root}
	sp := newBashSpawn(cfg, root, "git status", nil)
	if len(sp.args) != 2 || sp.args[0] != "-Command" || sp.args[1] != `$env:PATH = 'C:\it''s\cli;' + $env:PATH; git status` {
		t.Fatalf("args %q", sp.args)
	}
	if sp.label() != "pwsh.exe (type: powershell)" {
		t.Fatalf("label %q", sp.label())
	}
	cfg.ShellType = "bash"
	if sp := newBashSpawn(cfg, root, "x", nil); sp.label() != "pwsh.exe (type: bash)" || !strings.HasPrefix(sp.args[1], "export PATH=") {
		t.Fatalf("bash %q %q", sp.label(), sp.args)
	}
}

func TestG300PowerShellRtk(t *testing.T) {
	prev := rtkRewriteRun
	t.Cleanup(func() { rtkRewriteRun = prev })
	rtkRewriteRun = func(string, string) (int, string) { t.Fatal("no rewrite under PowerShell"); return 1, "" }
	cfg := &nodebridge.TurnNativeRtk{Prefix: `& 'C:\r\rtk.exe' `, DBPath: "db", PowerShell: true, Binary: `C:\r\rtk.exe`}
	for in, want := range map[string]string{
		"  git status ":          `& 'C:\r\rtk.exe' git status`,
		"FOO=1 git status":       "FOO=1 git status",
		"git status | Select -F": "git status | Select -F",
		"node x":                 "node x",
	} {
		if got := rtkApplyFull(cfg, in); got != want {
			t.Errorf("rtkApplyFull(%q) = %q", in, got)
		}
	}
	if !rtkPrefixed(cfg, ` & 'C:\r\rtk.exe' git status`) || rtkPrefixed(cfg, `FOO=1 & 'C:\r\rtk.exe' git`) {
		t.Fatal("rtkPrefixed")
	}
	cfg.PowerShell = false
	if !rtkPrefixed(cfg, `FOO=1 & 'C:\r\rtk.exe' git`) {
		t.Fatal("bash keeps the VAR= prefix")
	}
}

func TestInvalidCustomShellIsAToolError(t *testing.T) {
	tr, _, _ := newBashTestTurn(t)
	tr.p.NativeTools.Bash = &nodebridge.TurnNativeBash{ShellError: "custom shell: missing executable"}
	in := jsjson.NewObject()
	in.Set("command", "echo should-not-run")
	tool := nodebridge.TurnTool{Name: "Bash", Native: &nodebridge.TurnNativeTool{Kind: "Bash"}}
	_, handled, err := tr.execNative(tool, in, ai.ToolExecutionOptions{ToolCallID: "bash1", Ctx: tr.ctx})
	if !handled || err == nil || err.Error() != tr.p.NativeTools.Bash.ShellError {
		t.Fatalf("handled=%v err=%v", handled, err)
	}
}
