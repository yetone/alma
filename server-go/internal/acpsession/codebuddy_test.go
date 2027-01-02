package acpsession

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// TestCodeBuddyLaunch: CodeBuddy Code serves ACP itself (`codebuddy --acp`)
// and reads a key pasted on the provider (X: @wsyfree).
func TestCodeBuddyLaunch(t *testing.T) {
	if runtime.GOOS != "windows" {
		ClearAcpProbeCaches()
		t.Cleanup(ClearAcpProbeCaches)
		r := fakeHost(t, map[string]string{"PATH": t.TempDir()}).ResolveAcpLaunch("codebuddy", nil)
		if r.Launcher != "npx" || !reflect.DeepEqual(r.Args, []string{"-y", "@tencent-ai/codebuddy-code@latest", "--acp"}) {
			t.Errorf("not installed: %+v", r)
		}
	}
	env := AcpAgentKeyEnv("codebuddy", " ck-1 ")
	if len(env) != 1 || env["CODEBUDDY_API_KEY"] == nil || *env["CODEBUDDY_API_KEY"] != "ck-1" {
		t.Errorf("key env: %v", env)
	}
	if AcpAgentKeyEnv("codebuddy", " ") != nil {
		t.Error("a blank key is no key")
	}
}

// TestNoAcpKeyIsNoKey: the app stores a placeholder for an ACP provider with
// no key typed; an agent that got it as its key stopped using its own
// sign-in (GitHub: mindydora8023-prog).
func TestNoAcpKeyIsNoKey(t *testing.T) {
	for _, cmd := range []string{"codebuddy", "commandcode", "dsh", "cursor-agent", "agent"} {
		if env := AcpAgentKeyEnv(cmd, " acp-provider "); env != nil {
			t.Errorf("%s got the placeholder as its key: %v", cmd, env)
		}
		if AcpAgentKeyEnv(cmd, "k") == nil {
			t.Errorf("%s lost a real key", cmd)
		}
	}
}

// TestPermissionToolName: CodeBuddy's request has no title and no kind, only
// its own name for the tool.
func TestPermissionToolName(t *testing.T) {
	for _, c := range []struct{ call, want string }{
		{`{"title":"Bash","kind":"execute"}`, "Bash"},
		{`{"toolCallId":"call_2","rawInput":{"command":"ls"},"_meta":{"codebuddy.ai/toolName":"Bash"}}`, "Bash"},
		{`{"toolCallId":"call_4","rawInput":{"file_path":"w.txt"},"_meta":{"codebuddy.ai/toolName":"Write"}}`, "Write"},
		{`{"kind":"edit","_meta":{"codebuddy.ai/toolName":3}}`, "edit"},
		{`{"_meta":null}`, "Unknown Tool"},
	} {
		if got := PermissionToolName(toPlain(jobj(t, c.call))); got != c.want {
			t.Errorf("%s: %q, want %q", c.call, got, c.want)
		}
	}
}

// A cached "on PATH" probe must not outlive the binary: when the shim is gone
// (uninstalled, or npm rewriting it during an update) the launch falls back to
// npx instead of spawning a bare name that fails with ENOENT, and a binary
// installed while Alma runs is picked up without a restart.
func TestCodeBuddyLaunchStaleProbe(t *testing.T) {
	ClearAcpProbeCaches()
	t.Cleanup(ClearAcpProbeCaches)
	bin := t.TempDir()
	name := "codebuddy"
	if runtime.GOOS == "windows" {
		name = "codebuddy.cmd"
	}
	shim := filepath.Join(bin, name)
	writeExe(t, shim, []byte("@echo off\n"))
	h := fakeHost(t, map[string]string{"PATH": bin, "PATHEXT": ".EXE;.CMD;.BAT;.COM"})
	got := h.ResolveAcpLaunch("codebuddy", nil)
	if got.Source != "path" || got.Launcher != "local" {
		t.Fatalf("installed: %+v", got)
	}
	if runtime.GOOS == "windows" {
		if got.Command != "cmd.exe" || !strings.Contains(strings.ToLower(strings.Join(got.Args, " ")), strings.ToLower(shim)) {
			t.Fatalf("installed Windows launch: %+v", got)
		}
	} else if got.Command != shim {
		t.Fatalf("installed launch: %+v", got)
	}
	if err := os.Remove(shim); err != nil {
		t.Fatal(err)
	}
	got = h.ResolveAcpLaunch("codebuddy", nil)
	if got.Launcher != "npx" || got.Source != "npx:@tencent-ai/codebuddy-code" || !reflect.DeepEqual(got.Args, []string{"-y", "@tencent-ai/codebuddy-code@latest", "--acp"}) {
		t.Fatalf("removed binary: %+v", got)
	}
	writeExe(t, shim, []byte("@echo off\n"))
	got = h.ResolveAcpLaunch("codebuddy", nil)
	if got.Source != "path" || got.Launcher != "local" {
		t.Fatalf("reinstalled binary: %+v", got)
	}
}
