package herdr

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// leftRig is one Claude chat as Alma sees it: what herdr says of the pane,
// decorated by PaneExtras from the screen, read by the sweep's NoteExits and
// put to sleep by SleepPane.
type leftRig struct {
	t      *testing.T
	clock  float64
	screen string
	// agent: what herdr names in the pane ("" for none); group: the
	// foreground process group process_info says (100 is the shell).
	agent   string
	group   float64
	getErr  error
	infoErr error
	typed   bool
	extras  *PaneExtras
	asleep  *HerdrSleep
	sweep   *SleepSweep
	killed  []string
	notices []string
	asks    int
	onCall  func(method string)
}

const (
	leftPane    = "hc:t1"
	leftSession = "c28150f0-bbb1-4052-ba0f-17c54f28f3ba"
	// Claude Code's input box, and what it leaves when it quits.
	leftRunning = "● Done.\n\n────────\n❯ \n────────\n  ⏵⏵ bypass permissions on (shift+tab to cycle)"
	leftQuit    = "● Done.\n\nResume this session with:\nclaude --resume " + leftSession + "\nme@mac alma % "
)

func newLeftRig(t *testing.T) *leftRig {
	t.Helper()
	g := &leftRig{t: t, clock: 1_800_000_000_000, screen: leftRunning, agent: "claude", group: 200}
	now := func() float64 { return g.clock }
	g.asleep = NewHerdrSleep(filepath.Join(t.TempDir(), "sleeping.json"), nil)
	g.asleep.Now = now
	readers := &PaneReaders{
		EnableHealth: true,
		Now:          now,
		Spawn:        func(f func()) { f() },
		Redecorate:   func() {},
		Call: func(string, any, time.Duration) (any, error) {
			return obj("read", obj("text", g.screen)), nil
		},
	}
	g.extras = &PaneExtras{Asleep: g.asleep, PaneHealth: readers.PaneHealth, StaleBlocked: readers.StaleBlocked, AsleepScreen: readers.AsleepScreen, QuitScreen: readers.QuitScreen}
	call := func(method string, _ any, _ time.Duration) (any, error) {
		g.asks++
		if g.onCall != nil {
			g.onCall(method)
		}
		switch method {
		case "pane.get":
			if g.getErr != nil {
				return nil, g.getErr
			}
			return obj("pane", g.raw()), nil
		case "pane.process_info":
			if g.infoErr != nil {
				return nil, g.infoErr
			}
			argv := []any{"zsh", "-l"}
			if g.group != 100 {
				argv = []any{"claude", "--dangerously-skip-permissions"}
			}
			return obj("process_info", obj("shell_pid", 100.0, "foreground_process_group_id", g.group,
				"foreground_processes", []any{obj("pid", g.group, "argv", argv, "cwd", "/w/alma")})), nil
		}
		return nil, nil
	}
	router := NewCallRouter(t.TempDir(), call, nil, func() (bool, bool) { return true, false }, func() *jsonx.Object {
		return obj("workspaces", []any{}, "panes", []any{g.shown()})
	}, func() {})
	g.sweep = &SleepSweep{
		Calls: &SleepCalls{
			Router: router, Asleep: g.asleep, Now: now, Kick: func() {},
			Pause:        func(ms int) { g.clock += float64(ms) },
			ForgetScreen: readers.ClearHealth,
			Notice:       func(id string) { g.notices = append(g.notices, id) },
			Kill:         func(_ float64, sig string) { g.killed = append(g.killed, sig) },
			Ps:           func() string { return "" },
			Logf:         func(string, ...any) {},
		},
		Exits:        NewAgentExits(filepath.Join(t.TempDir(), "agents-seen.json")),
		Online:       func() bool { return true },
		MaySweep:     func() bool { return true },
		Prefs:        func() SleepPrefs { return SleepPrefs{SleepEnabled: true, SleepMinutes: 30} },
		TypedInto:    func(string) bool { return g.typed },
		AfterRestart: true,
		Warnf:        func(string, ...any) {},
	}
	return g
}

// raw is the pane as herdr has it.
func (g *leftRig) raw() *jsonx.Object {
	p := obj("pane_id", leftPane, "tab_id", "hc:tab", "workspace_id", "hc:ws", "cwd", "/w/alma", "agent_status", "unknown")
	if g.agent != "" {
		p.Set("agent", g.agent)
		p.Set("agent_status", "idle")
		p.Set("agent_session", obj("agent", g.agent, "kind", "id", "value", leftSession))
		p.Set("terminal_title_stripped", "Fix the build")
	}
	return p
}

// shown is the pane as the clients see it.
func (g *leftRig) shown() *jsonx.Object {
	raw := g.raw()
	if x := g.extras.Extras(leftPane, raw); x != nil {
		return merged(raw, x)
	}
	return raw
}

func (g *leftRig) tick(n int) {
	for i := 0; i < n; i++ {
		g.clock += 5_000
		g.sweep.NoteExits()
	}
}

func (g *leftRig) wantAsleep() {
	g.t.Helper()
	e := g.asleep.Get(leftPane)
	if e == nil || e.Val("asleep") != true || routeField(e, "agent_session", "value") != leftSession {
		g.t.Fatalf("want it filed asleep on its session, got %s", js(e))
	}
	g.clock += 5_000
	g.shown()
	if p := g.shown(); p.Val("sleeping") != true || p.Val("blocked_kind") != nil {
		g.t.Fatalf("want it shown asleep, got %s", js(p))
	}
}

// An agent that is killed, or quits by itself, leaves its resume command on
// the screen, so the chat shows as disconnected with its agent still named.
// It is filed asleep all the same: eight Claude chats stayed "disconnected"
// with no entry in sleeping.json on 2027-01-02.
func TestAgentThatLeftItsResumeCommandIsFiledAsleep(t *testing.T) {
	g := newLeftRig(t)
	g.tick(2)
	g.agent, g.group, g.screen = "", 100, leftQuit
	g.tick(2)
	if p := g.shown(); p.Val("blocked_kind") != "disconnected" {
		t.Fatalf("the rig doesn't show what the clients showed: %s", js(p))
	}
	if g.asleep.Has(leftPane) {
		t.Fatal("filed before the grace was over")
	}
	g.tick(8)
	g.wantAsleep()
	if args := js(g.asleep.Get(leftPane).Val("args")); !strings.Contains(args, "--dangerously-skip-permissions") {
		t.Fatalf("its flags are lost: %s", args)
	}
}

// herdr still naming the agent doesn't keep it from being filed once the
// shell is in front; a program in front does.
func TestDisconnectedScreenWithAStaleAgent(t *testing.T) {
	g := newLeftRig(t)
	g.tick(2)
	g.screen = leftQuit
	g.tick(12) // claude is in front: the screen only looks like it quit
	if g.asleep.Has(leftPane) {
		t.Fatal("a running agent was filed asleep")
	}
	g.group = 100
	g.tick(10)
	g.wantAsleep()
}

// What the person quits at the terminal stays a shell, and is not asked
// about on every look.
func TestQuitAtTheTerminalIsNotFiled(t *testing.T) {
	g := newLeftRig(t)
	g.tick(2)
	g.agent, g.group, g.screen, g.typed = "", 100, leftQuit, true
	g.tick(2)
	g.typed = false
	g.asks = 0
	g.tick(30)
	if g.asleep.Has(leftPane) {
		t.Fatal("a chat quit at its terminal was put asleep")
	}
	if g.asks != 0 {
		t.Fatalf("asked herdr %d times about a chat that is not watched", g.asks)
	}
}

// A Codex that only lost its connection ("Any running work continues") is
// not one that quit: it stays disconnected.
func TestCodexThatLostItsTaskStaysDisconnected(t *testing.T) {
	g := newLeftRig(t)
	g.agent, g.screen = "codex", "› Ask Codex to do anything\n  gpt-5.5 high · 100% left"
	g.tick(2)
	g.agent, g.group = "", 100
	g.screen = "Disconnected from this task. Any running work continues.\nTo reconnect, run: codex resume " + leftSession + "\nme@mac alma % "
	g.tick(12)
	if p := g.shown(); p.Val("blocked_kind") != "disconnected" || g.asleep.Has(leftPane) {
		t.Fatalf("want it disconnected, got %s", js(p))
	}
}

// Putting a chat to sleep that fails on the way leaves the chat asleep when
// its agent is gone, whichever of herdr's answers is late.
func TestSleepPaneKeepsTheEntryOfAnAgentThatLeft(t *testing.T) {
	quit := func(g *leftRig) { g.agent, g.screen = "", leftQuit }
	for name, onCall := range map[string]func(g *leftRig, method string, keys int){
		// process_info says the old group for good; herdr names no agent.
		"a stale process group": func(g *leftRig, _ string, keys int) {
			if keys == 3 {
				quit(g)
			}
		},
		// The shell is in front; herdr goes on naming the agent.
		"a stale agent": func(g *leftRig, _ string, keys int) {
			if keys == 3 {
				g.group, g.screen = 100, leftQuit
			}
		},
		// One failed pane.get after the quit.
		"pane.get fails": func(g *leftRig, _ string, keys int) {
			if keys == 3 {
				quit(g)
				g.group, g.getErr = 100, errors.New("terminal.get timed out")
			}
		},
		// herdr answers nothing any more.
		"herdr is away": func(g *leftRig, _ string, keys int) {
			if keys == 3 {
				quit(g)
				g.getErr, g.infoErr = errors.New("away"), errors.New("away")
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			g := newLeftRig(t)
			g.tick(2)
			keys := 0
			g.onCall = func(method string) {
				if method == "pane.send_keys" {
					keys++
				}
				onCall(g, method, keys)
			}
			if err := g.sweep.Calls.SleepPane(leftPane); err != nil {
				t.Fatalf("want it asleep, got %v", err)
			}
			// The notice is typed into the pane: never where the agent may
			// still be there to read it.
			if want := name != "herdr is away"; (len(g.notices) == 1) != want {
				t.Fatalf("typed the sleep notice %d times", len(g.notices))
			}
			g.onCall, g.getErr, g.infoErr = nil, nil, nil
			g.wantAsleep()
		})
	}
}

// An agent that won't quit keeps running: no entry is left behind.
func TestSleepPaneDropsTheEntryOfAnAgentThatRuns(t *testing.T) {
	g := newLeftRig(t)
	g.tick(2)
	err := g.sweep.Calls.SleepPane(leftPane)
	var rpc *RPCError
	if !errors.As(err, &rpc) || rpc.Code != "quit_timeout" {
		t.Fatalf("want quit_timeout, got %v", err)
	}
	if strings.Join(g.killed, " ") != "SIGTERM SIGKILL" {
		t.Fatalf("killed with %v", g.killed)
	}
	if g.asleep.Has(leftPane) {
		t.Fatal("a running chat is filed asleep")
	}
}
