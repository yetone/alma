package herdr

import (
	"errors"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
	"github.com/yetone/alma/server-go/internal/routetest"
)

// The desktop sends only pane_id for a sleeping chat. Herdr itself sees
// the shell left behind after Claude quit, with no agent or session.
func TestRestartSleepingPane(t *testing.T) {
	const restart = "/api/herdr/restart-agent"
	const body = `{"pane_id":"w1:p1"}`
	const resume = `["--model","sonnet","--resume","original"]`
	for _, tc := range []struct {
		name                 string
		wake, failOnce, live bool
	}{
		{name: "wake", wake: true},
		{name: "restart"},
		{name: "wake after failed restart", wake: true, failOnce: true},
		{name: "live session supersedes sleep entry", live: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			sleep := NewHerdrSleep("", nil)
			sleep.Add(jobj(t, `{"pane_id":"w1:p1","asleep":true,"agent":"claude","agent_session":{"agent":"claude","value":"original"},"args":["--model","sonnet"]}`))
			live := tc.live
			var starts []string
			call := func(method string, params any, _ time.Duration) (any, error) {
				switch method {
				case "pane.get":
					if live {
						return obj("pane", obj("pane_id", "w1:p1", "agent", "claude", "agent_session", obj("value", "current"))), nil
					}
					return obj("pane", obj("pane_id", "w1:p1", "agent", nil)), nil
				case "pane.process_info":
					live = false // the live agent has exited back to the shell
					return obj("process_info", obj("shell_pid", 10, "foreground_process_group_id", 10, "foreground_processes", []any{})), nil
				case "agent.start":
					starts = append(starts, js(routeField(params, "args")))
					if tc.failOnce && len(starts) == 1 {
						return nil, errors.New("launch failed")
					}
					return obj("ok", true), nil
				}
				return nil, errors.New("unexpected call: " + method)
			}
			ready := jobj(t, `{"panes":[{"pane_id":"w1:p1","agent":"claude","agent_status":"idle"}]}`)
			calls := NewCallRouter(dir, call, nil, func() (bool, bool) { return true, false }, func() *jsonx.Object { return ready }, func() {})
			rt := &Runtime{
				Sleep: sleep, Hub: NewHerdrHub(nil, nil, HerdrHubOptions{}),
				Calls: &SleepCalls{Router: calls, Asleep: sleep, Pause: func(int) {}},
			}
			reg := router.New("")
			(&Service{DataDir: dir, Runtime: rt, Hub: rt.RuntimeHub(RuntimeHubOptions{})}).Register(reg)

			wantStarts, wantArgs := 1, resume
			if tc.failOnce {
				got := routetest.Obj(t, reg, "POST", restart, body, 200)
				if !sleep.Has("w1:p1") || routeField(got, "error", "code") != "start_failed" || len(starts) != 1 || starts[0] != resume {
					t.Fatalf("failed restart: %s, still asleep: %v, starts: %v", js(got), sleep.Has("w1:p1"), starts)
				}
				wantStarts++
			}
			switch {
			case tc.wake:
				wantJSON(t, routetest.Obj(t, reg, "POST", "/api/herdr/wake", `{"pane":"w1:p1"}`, 200), `{"ok":true}`)
			case tc.live:
				wantJSON(t, routetest.Obj(t, reg, "POST", restart, body, 200), `{"result":{"session_id":"current"}}`)
				wantArgs = `["--resume","current"]`
			default:
				wantJSON(t, routetest.Obj(t, reg, "POST", restart, body, 200), `{"result":{"session_id":"original"}}`)
			}
			if sleep.Has("w1:p1") || len(starts) != wantStarts || starts[wantStarts-1] != wantArgs {
				t.Fatalf("starts: %v, still asleep: %v", starts, sleep.Has("w1:p1"))
			}
		})
	}
}
