package herdr

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// TestRexLive drives a real Rex server, a throwaway one named by
// ALMA_REX_LIVE (its socket), with a stand-in for Claude Code:
//
//	XDG_RUNTIME_DIR=/tmp/r rex server start
//	ALMA_REX_LIVE=/tmp/r/rex/server.sock go test -run TestRexLive ./internal/herdr
func TestRexLive(t *testing.T) {
	socket := os.Getenv("ALMA_REX_LIVE")
	if socket == "" {
		t.Skip("ALMA_REX_LIVE names no Rex server")
	}
	dir := t.TempDir()
	// It says what it does as Claude Code does, and shows what it is sent.
	agent := "#!/bin/bash\nprintf '\\033[?1h\\033[?2004h\\033]7501;state=idle:app=claude-code\\033\\\\ready\\n'\nstty -echo -icanon\n" +
		"while IFS= read -rsn1 -d '' c; do case \"$c\" in $'\\r'|$'\\n') printf 'KEY enter\\n'; printf '\\033]7501;state=working:app=claude-code\\033\\\\';; *) printf '%q ' \"$c\";; esac; done\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(agent), 0o755); err != nil {
		t.Fatal(err)
	}
	b := WithRex(herdrWith(herdrGone), func(k string) string {
		return map[string]string{"ALMA_REX_SOCKET": socket}[k]
	}, dir, "linux").(*RexBackend)
	defer b.Close()
	events := make(chan string, 100)
	if _, err := b.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer b.Subscribe(func(e string, _ *jsonx.Object) {
		select {
		case events <- e:
		default:
		}
	}, func(error) {})()

	made := mustCall(t, b, "workspace.create", obj("cwd", dir, "backend", "rex"))
	ws, pane := WorkspaceIDOf(made), strVal(objOf(made.Val("root_pane")), "pane_id")
	defer b.Call("workspace.close", obj("workspace_id", ws), 5*time.Second)
	find := func(list, key, id string) *jsonx.Object {
		snap, err := b.Snapshot(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range objsIn(snap.Val(list)) {
			if x.Val(key) == id {
				return x
			}
		}
		return nil
	}
	if w := find("workspaces", "workspace_id", ws); w == nil || w.Val("label") != filepath.Base(dir) {
		t.Fatal(w)
	}
	if p := find("panes", "pane_id", pane); p == nil || p.Val("cwd") != dir || p.Val("agent") != nil {
		t.Fatal(p)
	}
	read := func(format string, lines float64) string {
		return strVal(objOf(mustCall(t, b, "pane.read", obj("pane_id", pane, "source", "visible", "format", format, "lines", lines)).Val("read")), "text")
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(8 * time.Second); !ok(); time.Sleep(50 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("no %s; the screen: %q; the pane: %v", what, read("text", 0), find("panes", "pane_id", pane))
			}
		}
	}
	// The scrollback is not the screen, and its end is read without all of it.
	mustCall(t, b, "pane.send_text", obj("pane_id", pane, "text", "PATH="+dir+":$PATH; seq 1 60000\r"))
	until("output", func() bool { return strings.Contains(read("text", 0), "\n60000\n") })
	if got := strings.Split(read("text", 500), "\n"); len(got) < 490 || got[len(got)-2] != "60000" || got[10] != "59513" && !strings.HasPrefix(got[10], "595") {
		t.Fatalf("%d rows, %q", len(got), got[:12])
	}
	mustCall(t, b, "pane.send_text", obj("pane_id", pane, "text", "clear; printf '\\033[31mred\\033[0m\\n'\r"))
	until("cleared screen", func() bool { return strings.HasPrefix(read("text", 0), "red\n") })
	if got := read("ansi", 0); !strings.Contains(got, "\x1b[") {
		t.Fatalf("no color: %q", got)
	}

	// No app has it open: it fits the view in Alma.
	hold := (&Runtime{rex: b}).HoldSize(pane, 101, 31).Hold
	until("size", func() bool {
		v, err := b.rex.blockCall(fromRexID(pane), "size", nil, time.Second)
		return err == nil && v.Val("columns") == 101.0 && v.Val("rows") == 31.0
	})
	if hold.Ended() {
		t.Fatal("let go")
	}

	started := mustCall(t, b, "agent.start", obj("pane_id", pane, "kind", "claude", "name", "claude-1", "args", []any{"--x", "a b"}))
	if objOf(started.Val("agent")).Val("agent") != "claude" {
		t.Fatal(started)
	}
	if p := find("panes", "pane_id", pane); p.Val("agent") != "claude" || p.Val("agent_status") != "idle" {
		t.Fatal(p)
	}
	info := objOf(mustCall(t, b, "pane.process_info", obj("pane_id", pane)).Val("process_info"))
	if argv := jsonx.MarshalString(objsIn(info.Val("foreground_processes"))[0].Val("argv")); !strings.Contains(argv, `"--x","a b"`) || info.Val("shell_pid") == nil {
		t.Fatal(info)
	}
	mustCall(t, b, "agent.prompt", obj("target", "claude-1", "text", "hi"))
	// Pasted in the brackets the program asked for.
	until("message", func() bool {
		return strings.Contains(read("text", 0), `\[ 2 0 0 \~ h i`) && strings.Contains(read("text", 0), "KEY enter")
	})
	until("working", func() bool { return find("panes", "pane_id", pane).Val("agent_status") == "working" })
	// The program asked for application cursor keys: ESC O A.
	mustCall(t, b, "pane.send_keys", obj("pane_id", pane, "keys", []any{"up"}))
	until("arrow", func() bool { return strings.Contains(read("text", 0), "O A") })
	for seen := false; !seen; {
		select {
		case e := <-events:
			seen = e == "rex.program_status_changed"
		case <-time.After(5 * time.Second):
			t.Fatal("no status event")
		}
	}
	mustCall(t, b, "pane.send_keys", obj("pane_id", pane, "keys", []any{"ctrl+c"}))

	tab := strVal(objOf(mustCall(t, b, "tab.create", obj("workspace_id", ws, "label", "two")).Val("tab")), "tab_id")
	mustCall(t, b, "tab.rename", obj("tab_id", tab, "label", "three"))
	mustCall(t, b, "tab.move", obj("tab_id", tab, "insert_index", 0.0))
	if x := find("tabs", "tab_id", tab); x == nil || x.Val("label") != "three" || x.Val("number") != 1.0 {
		t.Fatal(x)
	}
	mustCall(t, b, "workspace.rename", obj("workspace_id", ws, "label", "named"))
	if w := find("workspaces", "workspace_id", ws); w.Val("label") != "named" || w.Val("tab_count") != 2.0 {
		t.Fatal(w)
	}
	mustCall(t, b, "tab.close", obj("tab_id", tab))
	if find("tabs", "tab_id", tab) != nil {
		t.Fatal("still open")
	}
	mustCall(t, b, "workspace.close", obj("workspace_id", ws))
	if find("workspaces", "workspace_id", ws) != nil {
		t.Fatal("still open")
	}
}
