package herdr

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/routetest"
)

func TestCoreAgentOfDim(t *testing.T) {
	for _, term := range []string{
		`{"status":{"app":"dim"}}`,
		`{"foreground":{"argv":["dima"]}}`,
		`{"foreground":{"argv":["dimcode"]}}`,
		`{"foreground":{"argv":["npx","dimcode-alpha@latest"]}}`,
	} {
		if got := CoreAgentOf(mustParseObj(t, term)); got != "dim" {
			t.Errorf("%s: %q", term, got)
		}
	}
}

// Dim Alpha is herdr's "dim" and runs as `dima`: that is what is typed and
// what is looked for on this computer.
func TestDimRunsAsDima(t *testing.T) {
	if got := commandLine("dim", []string{"--resume", "s-1"}); got != "dima --resume s-1" {
		t.Errorf("command line %q", got)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "dim"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if AgentsOnPath(dir, "linux", "")["dim"] {
		t.Error("another program named dim counts as Dim")
	}
	if err := os.WriteFile(filepath.Join(dir, "dima"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !AgentsOnPath(dir, "linux", "")["dim"] {
		t.Error("dima on PATH isn't found")
	}
	if got := ParseShellProbe("hi\n" + installedAgentMark + "dima\n" + installedAgentMark + "codex\n"); !got["dim"] || !got["codex"] || len(got) != 2 {
		t.Errorf("probe %v", got)
	}
	if s := ShellProbeScript(); !strings.Contains(s, " dima;") || strings.Contains(s, " dim;") {
		t.Errorf("script %s", s)
	}
	for _, c := range [][]string{{"dima", "acp"}, {"/opt/homebrew/bin/dima", "acp"}, {"npx", "-y", "dimcode-alpha@latest", "acp"}} {
		if got := herdrAgentForAcpCommand(c[0], c[1:]); got != "dim" {
			t.Errorf("%v: %q", c, got)
		}
	}
}

func TestDimTitle(t *testing.T) {
	for title, want := range map[string]string{"DIM": "DIM", "DIM | fix the tests": "fix the tests", "◐ DIM | fix": "fix"} {
		if got := shownTitle("dim", title); got != want {
			t.Errorf("%q: %q", title, got)
		}
	}
	if got := shownTitle("codex", "DIM | fix"); got != "DIM | fix" {
		t.Errorf("another agent's title: %q", got)
	}
	if got := dimPaneTitle(mustParseObj(t, `{"terminal_title":"● DIM | fix","terminal_title_stripped":"fix"}`)); got != "DIM | fix" {
		t.Errorf("the title it is found by: %q", got)
	}
}

func TestDimPermission(t *testing.T) {
	words := strings.Fields
	for args, want := range map[string]string{
		"": PermissionModeAsk, "--permission workspace-write": PermissionModeAsk, "--permission read-only": PermissionModeAsk,
		"--permission=full-access": PermissionModeBypass, "--model m --permission full-access": PermissionModeBypass,
		"--permission auto-review": PermissionModeAuto, "-- --permission full-access": PermissionModeAsk,
	} {
		if got := PermissionModeFromArgs("dim", words(args)); got != want {
			t.Errorf("%q: %s", args, got)
		}
	}
	for _, c := range []struct{ args, mode, want string }{
		{"", PermissionModeBypass, "--permission full-access"},
		{"", PermissionModeAsk, "--permission workspace-write"},
		{"--permission full-access --model m", PermissionModeAsk, "--permission workspace-write --model m"},
		{"--model m --permission=auto-review", PermissionModeBypass, "--permission full-access --model m"},
		{"--permission read-only", PermissionModeAsk, "--permission read-only"},
		{"--permission read-only", PermissionModeBypass, "--permission full-access"},
		{"--model m -- go", PermissionModeBypass, "--permission full-access --model m -- go"},
	} {
		if got := strings.Join(ApplyPermissionMode("dim", words(c.args), c.mode), " "); got != c.want {
			t.Errorf("%q to %s: %q", c.args, c.mode, got)
		}
	}
	if got := withSkipPermissions("dim", []string{"--model", "m"}); !slices.Contains(got, "full-access") {
		t.Errorf("skip: %v", got)
	}
	if got := withSkipPermissions("dim", []string{"--permission", "read-only"}); slices.Contains(got, "full-access") {
		t.Errorf("skip over a preset given: %v", got)
	}
}

// Starting a Dim again keeps its flags and opens its own session, without the
// first prompt, the session it was started on or a second worktree.
func TestDimKeptFlags(t *testing.T) {
	for argv, want := range map[string]string{
		"node /opt/bin/dima --model m --provider p --permission full-access --resume old":     "--model m --provider p --permission full-access",
		"dimcode tui --effort high -p hello --image a.png --fullscreen default --cwd /w":      "--effort high --fullscreen --cwd /w",
		"dima --worktree --worktree-base main --worktree-branch x --home /h --permission=a b": "--home /h --permission=a",
	} {
		if got := strings.Join(keptFlags("dim", strings.Fields(argv)), " "); got != want {
			t.Errorf("%s: %q", argv, got)
		}
	}
	// The session goes on with its own model: another one may have been
	// chosen since it was started on this.
	if got := strings.Join(resumeArgs("dim", []string{"--permission", "ask", "--model", "m", "--provider=p", "--effort", "low"}, "s-1"), " "); got != "--permission ask --resume s-1" {
		t.Errorf("resume: %q", got)
	}
	if !canRestart("dim") || isResumable("dim") {
		t.Error("a Dim can be started again, and not be archived yet")
	}
}

// hc doesn't know a Dim's session, only Alma's own list does: a restart
// takes it from there and opens the same one again.
func TestRestartDimKeepsItsSession(t *testing.T) {
	const session = "11111111-2222-4333-8444-555555555555"
	f := newHub()
	gets, procs := 0, 0
	f.calls["pane.get"] = func(*jsonx.Object) (any, *jsonx.Object) {
		gets++
		if gets == 2 {
			return map[string]any{"pane": map[string]any{"agent": nil, "foreground_cwd": "/w/plain"}}, nil
		}
		return map[string]any{"pane": map[string]any{"agent": "dim", "foreground_cwd": "/w/plain"}}, nil
	}
	f.calls["pane.process_info"] = func(*jsonx.Object) (any, *jsonx.Object) {
		procs++
		if procs == 1 {
			return map[string]any{"process_info": map[string]any{"shell_pid": 50.0, "foreground_process_group_id": 100.0,
				"foreground_processes": []any{map[string]any{"pid": 100.0, "argv": []any{"dima", "--permission", "full-access"}, "cwd": "/w/plain"}}}}, nil
		}
		return map[string]any{"process_info": map[string]any{"shell_pid": 50.0, "foreground_process_group_id": 50.0, "foreground_processes": []any{}}}, nil
	}
	f.calls["pane.send_keys"] = func(*jsonx.Object) (any, *jsonx.Object) { return nil, nil }
	f.calls["pane.send_text"] = f.calls["pane.send_keys"]
	var start *jsonx.Object
	f.calls["agent.start"] = func(p *jsonx.Object) (any, *jsonx.Object) { start = p; return map[string]any{}, nil }
	list := newHubRig(t, snapsClient(mustParseObj(t, `{"panes":[{"pane_id":"p1","agent":"dim","agent_session":{"agent":"dim","kind":"id","value":"`+session+`"}}]}`)), nil)
	list.hub.Start()
	list.clock.Advance(0)
	reg, s := hubReg(f)
	s.Runtime = &Runtime{Hub: list.hub}
	got := routetest.Obj(t, reg, "POST", "/api/herdr/restart-agent", `{"pane_id":"p1"}`, 200)
	wantJSON(t, got, `{"result":{"session_id":"`+session+`"}}`)
	if start == nil {
		t.Fatal("not started")
	}
	if kind, args := js(start.Val("kind")), js(start.Val("args")); kind != `"dim"` || args != `["--permission","full-access","--resume","`+session+`"]` {
		t.Fatalf("start %s %s", kind, args)
	}
}

// Dim hides HC_TERMINAL_ID from its commands: Alma's own messages name the
// chat in them, a person's message is left as it was written.
func TestDimCommandsNameTheirChat(t *testing.T) {
	text := "Post it: `alma swarm post \"@lead [done] x\"`, or `alma lead read 2`; `almanac` stays."
	own := taskRequest{ownWords: true}
	want := "Post it: `alma --pane hc:t7 swarm post \"@lead [done] x\"`, or `alma --pane hc:t7 lead read 2`; `almanac` stays."
	for _, pane := range []string{"hc:t7", "hc:m1/t7"} {
		if got := own.words(text, "dim", pane); got != want {
			t.Fatalf("%s: %q", pane, got)
		}
	}
	if got := own.words(text, "codex", "hc:t7"); got != text {
		t.Fatalf("codex: %q", got)
	}
	if got := (taskRequest{}).words(text, "dim", "hc:t7"); got != text {
		t.Fatalf("a person's words: %q", got)
	}
}
