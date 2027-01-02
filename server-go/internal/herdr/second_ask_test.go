package herdr

import (
	"strconv"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// Claude Code tells hc "working" while one of its dialogs is up that it
// doesn't report: the chat stood under Working for as long as nobody opened
// its terminal (yetone/alma-releases#1125).
func TestUnreportedDialogWaitsOnThePerson(t *testing.T) {
	line := func(tool string) string {
		return `{"type":"user","message":{"content":"q"},"timestamp":"2001-09-09T01:46:40.000Z"}` + "\n" +
			`{"type":"assistant","message":{"content":[` + tool + `]},"timestamp":"2001-09-09T01:46:40.500Z"}` + "\n"
	}
	dialog := "Network request outside of sandbox\n\n  Host: example.com\n\nDo you want to allow this connection?\n❯ 1. Yes\n  2. No, and tell Claude what to do differently (esc)\n"
	running := "⏺ Bash(make)\n  ⎿  Running…\n\n✻ Brewing… (12s)\n\n────────────────\n❯ \n────────────────\n"
	// out is each step's state and status_ms, and how many screens were read.
	run := func(tool string, screens ...string) (out []string) {
		steps := []any{}
		for i, sc := range screens {
			steps = append(steps, obj(
				"now", float64(1_000_000_003_000+i*2_500),
				"screens", obj("t1", sc),
				"terminals", []any{obj("address", "t1", "pid", 10.0, "state", "live",
					"foreground", obj("pid", 100.0, "argv", []any{"claude"}, "cwd", "/w/a"),
					"status", obj("app", "claude-code", "state", "working"), "status_ms", 5.0)},
			))
		}
		file := ".claude/projects/-w-a/aaaa1111-0000-0000.jsonl"
		c := obj(
			"files", obj(
				".claude/sessions/100.json", `{"pid":100,"sessionId":"aaaa1111-0000-0000","cwd":"/w/a","status":"busy"}`,
				file, line(tool)),
			"mtimes", obj(file, 1_000_000_000.0),
			"steps", steps)
		got, err := jsonx.Parse([]byte(jsonx.MarshalString(cstRun(t, t.TempDir(), c))))
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range asList(got) {
			term := asList(ccGet(v, "terminals"))[0]
			out = append(out, ccStr(ccGet(ccGet(term, "status"), "state"))+" "+jsonx.ToString(ccGet(term, "status_ms"))+" "+strconv.Itoa(len(asList(ccGet(v, "reads")))))
		}
		return out
	}
	bash := `{"type":"tool_use","name":"Bash","input":{"command":"make"}}`
	// What a look reads is known to the next one; the dialog stands since it
	// was first seen, and once answered the chat works again.
	got := run(bash, running, dialog, dialog, dialog, running, running)
	want := "working 5 1|working 5 1|blocked 1000000008000 1|blocked 1000000008000 1|blocked 1000000008000 1|working 5 1"
	if s := strings.Join(got, "|"); s != want {
		t.Errorf("a dialog over a running tool:\n got %s\nwant %s", s, want)
	}
	// With no tool under way there is nothing to allow: no screen is read.
	got = run(`{"type":"text","text":"thinking about it"}`, dialog, dialog)
	if s := strings.Join(got, "|"); s != "working 5 0|working 5 0" {
		t.Errorf("no tool under way: %s", s)
	}
}

// Two approvals with a quick command between them: every snapshot has the
// pane blocked, and the second was never told (yetone/alma-releases#1125).
func TestSecondAskIsAChange(t *testing.T) {
	asked := 0.0
	h := &HubState{AskedAt: func(id string) float64 {
		if id != "core:t1" {
			t.Errorf("asked about %q", id)
		}
		return asked
	}}
	h.SetOnline(true, nil)
	look := func(status string, at float64) string {
		asked = at
		raw := obj("workspaces", []any{}, "tabs", []any{}, "layouts", []any{}, "panes", []any{
			obj("pane_id", "core:t1", "tab_id", "tab1", "workspace_id", "w1", "agent", "claude", "agent_status", status)})
		_, _, changes := h.Apply(raw, at)
		out := []string{}
		for _, c := range changes {
			out = append(out, strVal(c, "from")+">"+strVal(c, "to"))
		}
		return strings.Join(out, " ")
	}
	gate := &PhoneAlertGate{}
	gate.Seen([]string{"core:t1"}, 0)
	for i, step := range []struct {
		status string
		at     float64
		want   string
	}{
		{"blocked", 10, ""}, // the first snapshot tells nothing
		{"blocked", 10, ""},
		{"blocked", 20, "working>blocked"},
		{"blocked", 20, ""},
		{"working", 0, "blocked>working"},
		{"blocked", 30, "working>blocked"},
		{"blocked", 30, ""},
		{"blocked", 40, "working>blocked"},
		{"done", 0, "blocked>done"},
	} {
		if got := look(step.status, step.at); got != step.want {
			t.Errorf("step %d: %q, want %q", i, got, step.want)
		}
	}
	// The second goes to the phone however long the first one stood.
	if !gate.Allow(obj("pane_id", "core:t1", "from", "working", "to", "blocked"), 10*PhoneAlertBlockedAfterWorkMS) {
		t.Error("the phone is not told")
	}
}
