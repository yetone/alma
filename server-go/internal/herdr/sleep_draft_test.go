package herdr

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

const (
	draftClaudeScreen = "● Done.\n──────────\n❯ half typed prompt\n──────────\n  ? for shortcuts"
	emptyClaudeScreen = "● Done.\n──────────\n❯\n──────────\n  ? for shortcuts"
)

// draftRig is SleepCalls and SleepSweep over a fake herdr whose pane p1
// shows screen; asked records every call, notices counts sleep notices.
func draftRig(t *testing.T, screen *string, agent string) (*SleepCalls, *SleepSweep, *int, *[]string) {
	t.Helper()
	pane := obj("pane_id", "p1", "tab_id", "t1", "workspace_id", "w1", "agent", agent, "agent_status", "idle",
		"agent_session", obj("agent", agent, "kind", "id", "value", "s1"), "cwd", "/w")
	snap := obj("workspaces", []any{}, "panes", []any{pane})
	var asked []string
	quit := false
	old := func(method string, _ any, _ time.Duration) (any, error) {
		asked = append(asked, method)
		switch method {
		case "pane.read":
			return obj("read", obj("text", *screen)), nil
		case "pane.get":
			p := obj("pane_id", "p1", "agent", agent, "agent_session", obj("agent", agent, "kind", "id", "value", "s1"), "cwd", "/w")
			if quit {
				p.Set("agent", nil)
			}
			return obj("pane", p), nil
		case "pane.process_info":
			group := 200.0
			if quit {
				group = 100
			}
			return obj("process_info", obj("shell_pid", 100.0, "foreground_process_group_id", group, "foreground_processes",
				[]any{obj("pid", group, "argv", []any{agent, "--model", "opus"}, "cwd", "/w")})), nil
		case "pane.send_keys":
			quit = true
		}
		return obj("ok", true), nil
	}
	r := NewCallRouter(t.TempDir(), old, nil,
		func() (bool, bool) { return true, false },
		func() *jsonx.Object { return snap },
		func() {},
	)
	notices := 0
	s := &SleepCalls{
		Router: r,
		Asleep: NewHerdrSleep(filepath.Join(t.TempDir(), "sleeping.json"), nil),
		Kick:   func() {},
		Now:    func() float64 { return 1e12 },
		Pause:  func(int) {},
		Logf:   func(string, ...any) {},
		Kill:   func(pid float64, sig string) { t.Error("killed", pid, sig) },
		Ps:     func() string { return "" },
		Notice: func(string) { notices++ },
	}
	w := &SleepSweep{
		Calls:      s,
		Exits:      NewAgentExits(filepath.Join(t.TempDir(), "agents-seen.json")),
		Prefs:      func() SleepPrefs { return SleepPrefs{SleepEnabled: true, SleepMinutes: 30} },
		Online:     func() bool { return true },
		MaySweep:   func() bool { return true },
		LastActive: func(*jsonx.Object) (float64, bool) { return 1e12 - 31*60_000, true },
		Draft:      s.HasDraft,
		Warnf:      func(string, ...any) {},
	}
	return s, w, &notices, &asked
}

func TestSleepPaneKeepsUnsentDraft(t *testing.T) {
	screen := draftClaudeScreen
	s, _, notices, asked := draftRig(t, &screen, "claude")
	err := s.SleepPane("p1")
	var re *RPCError
	if !errors.As(err, &re) || re.Code != "busy" || !strings.Contains(re.Message, "unsent draft") {
		t.Fatalf("SleepPane with a draft = %v, want busy unsent draft", err)
	}
	if *notices != 0 {
		t.Fatalf("sleep notice typed into a pane with a draft (%d)", *notices)
	}
	if s.Asleep.Has("p1") {
		t.Fatal("a pane with a draft was filed asleep")
	}
	for _, m := range *asked {
		if m != "pane.read" {
			t.Fatalf("asked %s with a draft on screen", m)
		}
	}
	screen = emptyClaudeScreen
	*asked = nil
	if err := s.SleepPane("p1"); err != nil {
		t.Fatal(err)
	}
	if !s.Asleep.Has("p1") || *notices != 1 {
		t.Fatalf("asleep=%v notices=%d", s.Asleep.Has("p1"), *notices)
	}
}

func TestSweepHoldsDraftAndNeverNotices(t *testing.T) {
	screen := draftClaudeScreen
	s, w, notices, asked := draftRig(t, &screen, "claude")
	if n := w.Sweep(); n != 0 {
		t.Fatalf("sweep slept %d with a draft on screen", n)
	}
	if *notices != 0 || s.Asleep.Has("p1") {
		t.Fatalf("notices=%d asleep=%v", *notices, s.Asleep.Has("p1"))
	}
	for _, m := range *asked {
		if m != "pane.read" {
			t.Fatalf("asked %s with a draft on screen", m)
		}
	}
	// Held: the next sweep only rechecks the draft, and leaves it alone.
	*asked = nil
	if n := w.Sweep(); n != 0 {
		t.Fatalf("sweep slept %d while held", n)
	}
	if len(*asked) != 1 || (*asked)[0] != "pane.read" {
		t.Fatalf("held sweep asked %v, want only the draft recheck", *asked)
	}
	screen = emptyClaudeScreen
	if n := w.Sweep(); n != 1 {
		t.Fatalf("sweep slept %d after the draft was cleared", n)
	}
	if !s.Asleep.Has("p1") || *notices != 1 {
		t.Fatalf("asleep=%v notices=%d", s.Asleep.Has("p1"), *notices)
	}
}

func TestHasDraftAgents(t *testing.T) {
	for _, c := range []struct {
		agent, screen string
		want          bool
	}{
		{"claude", draftClaudeScreen, true},
		{"claude", emptyClaudeScreen, false},
		{"claude", "● Done.\n──────────\n❯ Try \"refactor <filepath>\"\n──────────\n  ? for shortcuts", false},
		{"codex", "• Ready\n\n› partial note\n\n  gpt-5.4 · 90% left · ~/app", true},
		{"codex", "• Ready\n\n› Ask Codex to do anything\n\n  gpt-5.4 · 90% left · ~/app", false},
		{"pi", "──────────\n/model\n──────────\n~/app", true},
		{"pi", "──────────\n>\n──────────\n~/app", false},
		{"omp", "──────────\n/model\n──────────\n~/app", true},
		{"agy", draftClaudeScreen, false},
	} {
		screen := c.screen
		s, _, _, asked := draftRig(t, &screen, c.agent)
		if got := s.HasDraft("p1"); got != c.want {
			t.Errorf("%s %q: HasDraft = %v, want %v", c.agent, c.screen, got, c.want)
		}
		if c.agent == "agy" && len(*asked) != 0 {
			t.Errorf("agy read the screen: %v", *asked)
		}
	}
}
