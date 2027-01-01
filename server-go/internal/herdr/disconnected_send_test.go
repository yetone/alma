package herdr

import (
	"slices"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/routetest"
)

func TestB88TaskRefusesDisconnectedPane(t *testing.T) {
	f := newHub()
	const convID = "11111111-2222-4333-8444-555555555555"
	f.snap = map[string]any{
		"workspaces": []any{map[string]any{"workspace_id": "hc:ws1", "label": "Demo", "folder": "/work/demo"}},
		"tabs":       []any{map[string]any{"tab_id": "hc:tab1", "label": "Tab 1", "number": 1.0}},
		"panes": []any{
			map[string]any{
				"pane_id":       "hc:p1",
				"workspace_id":  "hc:ws1",
				"tab_id":        "hc:tab1",
				"cwd":           "/work/demo",
				"agent":         "agy",
				"agent_status":  "blocked",
				"blocked_kind":  "disconnected",
				"agent_session": map[string]any{"agent": "agy", "kind": "id", "value": convID},
				"disconnected": map[string]any{
					"agent":      "agy",
					"session_id": convID,
					"command":    "agy --conversation=" + convID,
				},
			},
		},
	}
	var touched []string
	f.calls["agent.prompt"] = func(*jsonx.Object) (any, *jsonx.Object) {
		touched = append(touched, "agent.prompt")
		return map[string]any{}, nil
	}
	f.calls["pane.send_text"] = func(*jsonx.Object) (any, *jsonx.Object) {
		touched = append(touched, "pane.send_text")
		return map[string]any{}, nil
	}
	f.calls["pane.send_keys"] = func(*jsonx.Object) (any, *jsonx.Object) {
		touched = append(touched, "pane.send_keys")
		return map[string]any{}, nil
	}
	reg, _ := hubReg(f)
	got := routetest.Obj(t, reg, "POST", "/api/herdr/task", `{"pane":"hc:p1","text":"continue the work"}`, 200)
	errObj := objOf(got.Val("error"))
	if errObj == nil || errObj.Val("code") != "agent_disconnected" {
		t.Fatalf("expected agent_disconnected error, got %s", js(got))
	}
	msg, _ := errObj.Val("message").(string)
	if !strings.Contains(msg, "agy --conversation="+convID) || !strings.Contains(msg, "nothing was sent") {
		t.Fatalf("unexpected error message: %q", msg)
	}
	if got.Val("line") != nil {
		t.Fatalf("disconnected pane must not report continuation line: %s", js(got))
	}
	if len(touched) != 0 {
		t.Fatalf("disconnected pane must not receive terminal input, got calls: %v", touched)
	}
}

func TestB88TaskPromptRefusesBareShellFallback(t *testing.T) {
	const convID = "22222222-3333-4444-8555-666666666666"
	cases := []struct {
		name   string
		screen string
		want   string
	}{
		{
			name:   "disconnected agy banner at zsh prompt",
			screen: "● Done.\n\nResume with -c (or command below):\nagy --conversation=" + convID + "\n\nuser@host ~/proj % ",
			want:   "agy --conversation=" + convID,
		},
		{
			name:   "bare interactive zsh prompt",
			screen: "Last command finished.\nuser@host ~/proj % ",
			want:   "nothing was sent",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newHub()
			f.snap = map[string]any{
				"workspaces": []any{map[string]any{"workspace_id": "hc:ws1", "label": "Demo", "folder": "/work/demo"}},
				"tabs":       []any{map[string]any{"tab_id": "hc:tab1", "label": "Tab 1", "number": 1.0}},
				"panes": []any{
					map[string]any{
						"pane_id":      "hc:p1",
						"workspace_id": "hc:ws1",
						"tab_id":       "hc:tab1",
						"cwd":          "/work/demo",
						"agent":        "agy",
						"agent_status": "idle",
					},
				},
			}
			f.calls["agent.prompt"] = func(*jsonx.Object) (any, *jsonx.Object) {
				return nil, rpcE("invalid_state", "pane hc:p1 is not an active named agent")
			}
			f.calls["pane.read"] = func(*jsonx.Object) (any, *jsonx.Object) {
				return map[string]any{"read": map[string]any{"text": tc.screen}}, nil
			}
			var typed []string
			f.calls["pane.send_text"] = func(p *jsonx.Object) (any, *jsonx.Object) {
				typed = append(typed, js(p))
				return nil, nil
			}
			f.calls["pane.send_keys"] = func(p *jsonx.Object) (any, *jsonx.Object) {
				typed = append(typed, js(p))
				return nil, nil
			}
			reg, _ := hubReg(f)
			got := routetest.Obj(t, reg, "POST", "/api/herdr/task", `{"pane":"hc:p1","text":"please run tests"}`, 200)
			errObj := objOf(got.Val("error"))
			if errObj == nil || errObj.Val("code") != "agent_disconnected" {
				t.Fatalf("expected agent_disconnected error, got %s", js(got))
			}
			msg, _ := errObj.Val("message").(string)
			if !strings.Contains(msg, tc.want) {
				t.Fatalf("message %q missing %q", msg, tc.want)
			}
			if len(typed) != 0 {
				t.Fatalf("prompt leaked to bare shell: %v", typed)
			}
		})
	}
}

func TestB88RestartUsesSnapshotDisconnectedFallback(t *testing.T) {
	const convID = "33333333-4444-4555-8666-777777777777"
	f := newHub()
	gets := 0
	f.calls["pane.get"] = func(*jsonx.Object) (any, *jsonx.Object) {
		gets++
		if gets == 1 {
			return map[string]any{"pane": map[string]any{"agent": nil, "foreground_cwd": "/work/demo"}}, nil
		}
		return map[string]any{"pane": map[string]any{"agent": "agy"}}, nil
	}
	var startedKind string
	var startedArgs []string
	f.calls["agent.start"] = func(p *jsonx.Object) (any, *jsonx.Object) {
		startedKind, _ = p.Val("kind").(string)
		startedArgs = strsOf(p.Val("args"))
		return map[string]any{}, nil
	}

	hub := &HerdrHub{}
	hub.state.SetOnline(true, nil)
	hub.state.Apply(obj("panes", []any{
		obj(
			"pane_id", "hc:p1",
			"agent", "agy",
			"agent_status", "blocked",
			"blocked_kind", "disconnected",
			"disconnected", obj("agent", "agy", "session_id", convID, "command", "agy --conversation="+convID),
		),
	}), 1_000)
	rt := &Runtime{Hub: hub}

	reg, s := hubReg(f)
	s.Runtime = rt
	// Caller only sends pane_id (no explicit agent or session_id), matching the
	// failure path where restart-agent previously returned unsupported_agent.
	got := routetest.Obj(t, reg, "POST", "/api/herdr/restart-agent", `{"pane_id":"hc:p1"}`, 200)
	wantJSON(t, got, `{"result":{"session_id":"`+convID+`"}}`)
	if startedKind != "agy" {
		t.Fatalf("started kind = %q, want agy", startedKind)
	}
	if want := []string{"--resume", convID}; !slices.Equal(startedArgs, want) {
		t.Fatalf("started args = %v, want %v", startedArgs, want)
	}
}
