package herdr

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// wrapRows folds s into rows of n columns, as a terminal shows it.
func wrapRows(s string, n int) string {
	var rows []string
	for len(s) > n {
		rows = append(rows, s[:n])
		s = s[n:]
	}
	return strings.Join(append(rows, s), "\n")
}

const lzyleoSession = "019d80e0-5c11-7d53-9bb5-c3c74d5a1234"

// lzyleoScreen is a Codex chat Alma put to sleep: Codex's own resume hint,
// then the notice typed into the shell, then the prompt (Discord: lzyleo.).
func lzyleoScreen(cols int) string {
	return strings.Join([]string{
		"Token usage: total=181,204 input=170,112 output=11,092",
		"To continue this session, run: codex resume " + lzyleoSession,
		wrapRows("lzyleo@mac proj %"+sleepNoticeText, cols),
		"lzyleo@mac proj % ",
	}, "\n")
}

func TestScreenShowsAsleep(t *testing.T) {
	for _, cols := range []int{60, 80, 120, 400} {
		if !ScreenShowsAsleep(lzyleoScreen(cols)) {
			t.Fatalf("%d columns: the sleep notice above the prompt is not seen", cols)
		}
	}
	// Typed into since: no longer the notice at the end.
	typed := lzyleoScreen(80) + "ls\nREADME.md  src\nlzyleo@mac proj % "
	if ScreenShowsAsleep(typed) {
		t.Fatal("a command run after the notice still reads as asleep")
	}
	// A disconnect with no notice.
	disc := "To continue this session, run: codex resume " + lzyleoSession + "\nlzyleo@mac proj % "
	if ScreenShowsAsleep(disc) {
		t.Fatal("a plain disconnect reads as asleep")
	}
	// The agent started again over it.
	if ScreenShowsAsleep(lzyleoScreen(80) + "codex resume " + lzyleoSession + "\n\n› Ask Codex to do anything\n  gpt-5.5 high · 100% left") {
		t.Fatal("a resumed agent reads as asleep")
	}
}

// lzyleoRig is PaneExtras over real PaneReaders reading a fixed screen.
func lzyleoRig(t *testing.T, screen *string) (*PaneExtras, *HerdrSleep, *float64) {
	t.Helper()
	now := 1_000_000.0
	sl := NewHerdrSleep(filepath.Join(t.TempDir(), "sleeping.json"), nil)
	sl.Now = func() float64 { return now }
	readers := &PaneReaders{
		EnableHealth: true,
		Now:          func() float64 { return now },
		Spawn:        func(f func()) { f() },
		Redecorate:   func() {},
		Call: func(method string, params any, _ time.Duration) (any, error) {
			return obj("read", obj("text", *screen)), nil
		},
	}
	x := &PaneExtras{
		Asleep:          sl,
		PaneHealth:      readers.PaneHealth,
		StaleBlocked:    readers.StaleBlocked,
		AsleepScreen:    readers.AsleepScreen,
		StaleWakeScreen: readers.StaleWakeScreen,
	}
	return x, sl, &now
}

func asleepEntry(id string) any {
	return obj("pane_id", id, "agent", "codex",
		"agent_session", obj("agent", "codex", "kind", "id", "value", lzyleoSession),
		"args", []any{"--yolo"}, "cwd", "/w/proj", "terminal_title", "Fix the build",
		"slept_at", 1.0, "asleep", true)
}

// A sleeping Codex chat whose pane herdr names "codex" again (a restart,
// a stale report) stays asleep while the screen still ends at the notice,
// and is never taken for a disconnect.
func TestSleepingCodexStaleAgentStaysAsleep(t *testing.T) {
	screen := lzyleoScreen(80)
	x, sl, now := lzyleoRig(t, &screen)
	sl.Add(objOf(asleepEntry("hc:w1-1")))
	raw := obj("pane_id", "hc:w1-1", "agent", "codex", "agent_status", "idle", "cwd", "/w/proj")
	for i := 0; i < 6; i++ {
		*now += 5_000
		out := x.Extras("hc:w1-1", raw)
		if out == nil || out.Val("sleeping") != true || out.Val("blocked_kind") != nil || out.Val("agent_status") != "idle" {
			t.Fatalf("pass %d: want idle and sleeping, got %s", i, js(out))
		}
		if !sl.Has("hc:w1-1") {
			t.Fatalf("pass %d: the sleep entry was dropped", i)
		}
	}
	// The agent really runs again: the screen moved on, so it wakes.
	screen = lzyleoScreen(80) + "codex resume " + lzyleoSession + "\n\n› Ask Codex to do anything\n  gpt-5.5 high · 100% left"
	for i := 0; i < 4 && sl.Has("hc:w1-1"); i++ {
		*now += 5_000
		x.Extras("hc:w1-1", raw)
	}
	if sl.Has("hc:w1-1") {
		t.Fatal("a chat whose agent runs again is still filed asleep")
	}
}

// A chat whose entry is already gone (lzyleo's four panes) but whose
// screen ends at the notice is filed asleep again, not shown disconnected.
func TestAsleepScreenWithoutEntryIsAdopted(t *testing.T) {
	screen := lzyleoScreen(100)
	x, sl, now := lzyleoRig(t, &screen)
	raw := obj("pane_id", "hc:w1-2", "agent_status", "idle", "cwd", "/w/proj")
	var out = x.Extras("hc:w1-2", raw)
	for i := 0; i < 3; i++ {
		*now += 5_000
		out = x.Extras("hc:w1-2", raw)
		if out != nil && out.Val("blocked_kind") == "disconnected" {
			t.Fatalf("pass %d: an asleep chat shows disconnected: %s", i, js(out))
		}
	}
	if out == nil || out.Val("sleeping") != true || out.Val("agent") != "codex" {
		t.Fatalf("want it shown asleep as codex, got %s", js(out))
	}
	e := sl.Get("hc:w1-2")
	if e == nil || e.Val("asleep") != true || routeField(e, "agent_session", "value") != lzyleoSession {
		t.Fatalf("want it filed asleep with its session, got %s", js(e))
	}

	// A real disconnect still shows as one.
	screen = "To continue this session, run: codex resume " + lzyleoSession + "\nlzyleo@mac proj % "
	raw3 := obj("pane_id", "hc:w1-3", "agent", "codex", "agent_status", "idle")
	x.Extras("hc:w1-3", raw3)
	*now += 5_000
	if out := x.Extras("hc:w1-3", raw3); out == nil || out.Val("blocked_kind") != "disconnected" || sl.Has("hc:w1-3") {
		t.Fatalf("a real disconnect: got %s", js(out))
	}
}

// A chat woken a moment ago may still show the notice: it is not put back.
func TestJustWokenChatIsNotAdopted(t *testing.T) {
	screen := lzyleoScreen(80)
	x, sl, now := lzyleoRig(t, &screen)
	sl.Add(objOf(asleepEntry("hc:w1-4")))
	sl.Wake("hc:w1-4", *now)
	raw := obj("pane_id", "hc:w1-4", "agent_status", "idle")
	for i := 0; i < 3; i++ {
		*now += 2_000
		x.Extras("hc:w1-4", raw)
	}
	if sl.Has("hc:w1-4") {
		t.Fatal("a just-woken chat was filed asleep again")
	}
}

const winAgySession = "11111111-2222-3333-4444-555555555555"

func winPowerShellAgyNoticeScreen(cols int) string {
	return strings.Join([]string{
		"Resume with -c (or command below):",
		"  agy --conversation=" + winAgySession,
		wrapRows(`PS C:\Users\alice\proj>  # [Alma] Asleep: this chat sat idle, so Alma quit its agent to free memory. The next message (alma herdr send, run or keys) starts it again in the same session. Settings: alma herdr sleep`, cols),
		`PS C:\Users\alice\proj> `,
	}, "\n")
}

func winCmdCodexNoticeScreen(cols int) string {
	return strings.Join([]string{
		"To continue this session, run: codex resume " + lzyleoSession,
		"",
		wrapRows(`C:\Users\alice\proj> rem [Alma] Asleep: this chat sat idle, so Alma quit its agent to free memory. The next message (alma herdr send, run or keys) starts it again in the same session. Settings: alma herdr sleep`, cols),
		"",
		`C:\Users\alice\proj>`,
	}, "\n")
}

func TestScreenShowsAsleepWindowsAndWrap(t *testing.T) {
	for _, cols := range []int{60, 80, 104, 120, 400} {
		if !ScreenShowsAsleep(winPowerShellAgyNoticeScreen(cols)) {
			t.Fatalf("pwsh %d cols: sleep notice not recognized", cols)
		}
		if !ScreenShowsAsleep(winCmdCodexNoticeScreen(cols)) {
			t.Fatalf("cmd %d cols: sleep notice not recognized", cols)
		}
		if !ScreenShowsAsleep(lzyleoScreen(cols)) {
			t.Fatalf("posix %d cols: sleep notice not recognized", cols)
		}
	}
}

// Issue #1397 counterfactual: after MarkAsleep on Windows native pwsh.exe, a
// stale snapshot carrying agent:"agy" and agent_status:"idle" must NOT wake
// and flip the pane to disconnected — even when the notice hasn't appeared on
// screen (or a pre-sleep screen read was cached right before MarkAsleep).
func TestStaleSnapshotAfterMarkAsleepDoesNotFlipDisconnected(t *testing.T) {
	// Case 1: screen shows agy exit hint + PowerShell prompt (no sleep notice).
	screen := "Resume with -c (or command below):\n  agy --conversation=" + winAgySession + "\nPS C:\\Users\\alice\\proj> "
	x, sl, now := lzyleoRig(t, &screen)
	entry := obj("pane_id", "hc:win-1", "agent", "agy",
		"agent_session", obj("agent", "agy", "kind", "id", "value", winAgySession),
		"args", []any{}, "cwd", `C:\Users\alice\proj`, "terminal_title", "Fix login",
		"slept_at", *now, "asleep", false)
	sl.Add(entry)
	sl.MarkAsleep("hc:win-1")

	raw := obj("pane_id", "hc:win-1", "agent", "agy", "agent_status", "idle", "cwd", `C:\Users\alice\proj`)
	for i := 0; i < 4; i++ {
		*now += 2_000
		out := x.Extras("hc:win-1", raw)
		if out == nil || out.Val("sleeping") != true || out.Val("blocked_kind") != nil {
			t.Fatalf("case1 pass %d: want sleeping without disconnected, got %s", i, js(out))
		}
		if !sl.Has("hc:win-1") {
			t.Fatalf("case1 pass %d: sleeping entry was falsely dropped", i)
		}
	}

	// Case 2: pre-sleep cached screen read (live agy TUI read 1s before MarkAsleep)
	// must NOT satisfy the post-sleep check and falsely wake the pane.
	screen = "agy live session output\nType a message..."
	x2, sl2, now2 := lzyleoRig(t, &screen)
	raw2 := obj("pane_id", "hc:win-2", "agent", "agy", "agent_status", "idle", "cwd", `C:\Users\alice\proj`)
	// Populate pre-sleep health cache while agy is still awake.
	x2.Extras("hc:win-2", raw2)
	*now2 += 1_000
	sl2.Add(obj("pane_id", "hc:win-2", "agent", "agy",
		"agent_session", obj("agent", "agy", "kind", "id", "value", winAgySession),
		"args", []any{}, "cwd", `C:\Users\alice\proj`, "terminal_title", "Fix login",
		"slept_at", *now2, "asleep", false))
	// Agent exited and notice was typed before MarkAsleep.
	screen = winPowerShellAgyNoticeScreen(80)
	sl2.MarkAsleep("hc:win-2")
	*now2 += 500
	out2 := x2.Extras("hc:win-2", raw2)
	if out2 == nil || out2.Val("sleeping") != true || !sl2.Has("hc:win-2") {
		t.Fatalf("case2: pre-sleep screen cache falsely woke sleeping pane: out=%s has=%v", js(out2), sl2.Has("hc:win-2"))
	}

	// Case 3: bare shell prompt or pending notice (before prompt renders) also stays asleep.
	for _, sc := range []string{
		`PS C:\Users\alice\proj> `,
		`C:\Users\alice\proj>`,
		`PS C:\Users\alice\proj>  # ` + sleepNoticeBody,
	} {
		screen = sc
		x3, sl3, now3 := lzyleoRig(t, &screen)
		sl3.Add(obj("pane_id", "hc:win-3", "agent", "agy",
			"agent_session", obj("agent", "agy", "kind", "id", "value", winAgySession),
			"args", []any{}, "cwd", `C:\Users\alice\proj`, "terminal_title", "Fix login",
			"slept_at", *now3, "asleep", false))
		sl3.MarkAsleep("hc:win-3")
		*now3 += 1_000
		out3 := x3.Extras("hc:win-3", obj("pane_id", "hc:win-3", "agent", "agy", "agent_status", "idle"))
		if out3 == nil || out3.Val("sleeping") != true || !sl3.Has("hc:win-3") {
			t.Fatalf("case3 (%q): want sleeping, got out=%s has=%v", sc, js(out3), sl3.Has("hc:win-3"))
		}
	}

	// Case 4: genuine wakes still wake immediately.
	// 4a: agent_status == "working" wakes immediately regardless of screen.
	screen = winPowerShellAgyNoticeScreen(80)
	x4, sl4, now4 := lzyleoRig(t, &screen)
	sl4.Add(obj("pane_id", "hc:win-4", "agent", "agy",
		"agent_session", obj("agent", "agy", "kind", "id", "value", winAgySession),
		"args", []any{}, "cwd", `C:\Users\alice\proj`, "terminal_title", "Fix login",
		"slept_at", *now4, "asleep", false))
	sl4.MarkAsleep("hc:win-4")
	*now4 += 1_000
	x4.Extras("hc:win-4", obj("pane_id", "hc:win-4", "agent", "agy", "agent_status", "working"))
	if sl4.Has("hc:win-4") {
		t.Fatal("case4a: agent_status=working failed to wake sleeping pane")
	}

	// 4b: live agent TUI on screen after sleep wakes immediately.
	screen = winPowerShellAgyNoticeScreen(80) + "agy --conversation=" + winAgySession + "\n\nAntigravity CLI ready\nType a message..."
	x5, sl5, now5 := lzyleoRig(t, &screen)
	sl5.Add(obj("pane_id", "hc:win-5", "agent", "agy",
		"agent_session", obj("agent", "agy", "kind", "id", "value", winAgySession),
		"args", []any{}, "cwd", `C:\Users\alice\proj`, "terminal_title", "Fix login",
		"slept_at", *now5, "asleep", false))
	sl5.MarkAsleep("hc:win-5")
	*now5 += 1_000
	x5.Extras("hc:win-5", obj("pane_id", "hc:win-5", "agent", "agy", "agent_status", "idle"))
	if sl5.Has("hc:win-5") {
		t.Fatal("case4b: live agent screen failed to wake sleeping pane")
	}
}

func TestWindowsAsleepScreenIsAdoptedForAgy(t *testing.T) {
	screen := winPowerShellAgyNoticeScreen(80)
	x, sl, now := lzyleoRig(t, &screen)
	raw := obj("pane_id", "hc:win-adopt", "agent_status", "idle", "cwd", `C:\Users\alice\proj`)
	var out = x.Extras("hc:win-adopt", raw)
	for i := 0; i < 3; i++ {
		*now += 5_000
		out = x.Extras("hc:win-adopt", raw)
		if out != nil && out.Val("blocked_kind") == "disconnected" {
			t.Fatalf("pass %d: Windows sleeping agy pane showed disconnected: %s", i, js(out))
		}
	}
	if out == nil || out.Val("sleeping") != true || out.Val("agent") != "agy" {
		t.Fatalf("want adopted Windows agy pane shown sleeping, got %s", js(out))
	}
	if e := sl.Get("hc:win-adopt"); e == nil || routeField(e, "agent_session", "value") != winAgySession {
		t.Fatalf("want adopted session %s, got %s", winAgySession, js(e))
	}
}

type testSleepCore struct {
	call func(method string, params *jsonx.Object, timeout time.Duration) (any, error)
}

func (c testSleepCore) Call(method string, params *jsonx.Object, timeout time.Duration) (any, error) {
	return c.call(method, params, timeout)
}
func (testSleepCore) HasAgent(string) bool     { return true }
func (testSleepCore) MachineExec() MachineExec { return nil }

func TestSleepNoticeWindowsShellsAndRemote(t *testing.T) {
	cases := []struct {
		name     string
		goos     string
		paneID   string
		argv     []any
		wantText string
		wantProc bool
	}{
		{
			name:     "windows local pwsh",
			goos:     "windows",
			paneID:   "hc:t1",
			argv:     []any{`C:\Program Files\PowerShell\7\pwsh.exe`, "-NoLogo"},
			wantText: " # " + sleepNoticeBody,
			wantProc: true,
		},
		{
			name:     "windows local powershell",
			goos:     "windows",
			paneID:   "hc:t2",
			argv:     []any{`C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`},
			wantText: " # " + sleepNoticeBody,
			wantProc: true,
		},
		{
			name:     "windows local cmd",
			goos:     "windows",
			paneID:   "hc:t3",
			argv:     []any{`C:\Windows\System32\cmd.exe`},
			wantText: " rem " + sleepNoticeBody,
			wantProc: true,
		},
		{
			name:     "windows local git bash",
			goos:     "windows",
			paneID:   "hc:t4",
			argv:     []any{`C:\Program Files\Git\usr\bin\bash.exe`},
			wantText: sleepNoticeText,
			wantProc: true,
		},
		{
			name:     "windows local unknown shell falls back to hash comment",
			goos:     "windows",
			paneID:   "hc:t5",
			argv:     nil,
			wantText: " # " + sleepNoticeBody,
			wantProc: true,
		},
		{
			name:     "windows wsl/remote pane uses posix true",
			goos:     "windows",
			paneID:   "hc:ubuntu/t6",
			argv:     nil,
			wantText: sleepNoticeText,
			wantProc: false,
		},
		{
			name:     "darwin local pane uses posix true",
			goos:     "darwin",
			paneID:   "hc:t7",
			argv:     nil,
			wantText: sleepNoticeText,
			wantProc: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotText string
			var gotKeys []any
			sawProc := false
			router := NewCallRouter(t.TempDir(), nil,
				testSleepCore{call: func(method string, params *jsonx.Object, _ time.Duration) (any, error) {
					switch method {
					case "pane.process_info":
						sawProc = true
						var procs []any
						if len(tc.argv) > 0 {
							procs = []any{obj("pid", 100.0, "argv", tc.argv)}
						}
						return obj("process_info", obj("foreground_processes", procs)), nil
					case "pane.send_text":
						gotText, _ = routeField(params, "text").(string)
						return obj("ok", true), nil
					case "pane.send_keys":
						gotKeys, _ = routeField(params, "keys").([]any)
						return obj("ok", true), nil
					}
					return nil, nil
				}},
				func() (bool, bool) { return false, true },
				func() *jsonx.Object { return obj("panes", []any{}) },
				func() {},
			)
			router.Sleep = func(int) {}
			rt := &Runtime{Router: router}
			rt.sleepNoticeForOS(tc.paneID, tc.goos)
			if gotText != tc.wantText {
				t.Fatalf("send_text = %q, want %q", gotText, tc.wantText)
			}
			if len(gotKeys) != 1 || gotKeys[0] != "enter" {
				t.Fatalf("send_keys = %v, want [enter]", gotKeys)
			}
			if sawProc != tc.wantProc {
				t.Fatalf("called pane.process_info = %v, want %v", sawProc, tc.wantProc)
			}
			// Verify the emitted notice is recognized by ScreenShowsAsleep.
			prompt := "PS C:\\Users\\alice> "
			if tc.name == "windows local cmd" {
				prompt = "C:\\Users\\alice>"
			} else if !strings.Contains(tc.name, "windows local") || strings.Contains(tc.name, "git bash") {
				prompt = "alice@host ~ $ "
			}
			screen := prompt + gotText + "\n" + prompt
			if !ScreenShowsAsleep(screen) {
				t.Fatalf("ScreenShowsAsleep(%q) = false, want true", screen)
			}
		})
	}
}

func TestSleepOpRunsNoticeBeforeMarkAsleepAndClearsHealth(t *testing.T) {
	now := 1_000_000.0
	sl := NewHerdrSleep(filepath.Join(t.TempDir(), "sleeping.json"), nil)
	sl.Now = func() float64 { return now }

	pane := obj("pane_id", "hc:t1", "tab_id", "tab1", "workspace_id", "ws1",
		"agent", "agy", "agent_status", "idle",
		"agent_session", obj("agent", "agy", "kind", "id", "value", winAgySession),
		"cwd", `C:\Users\alice\proj`, "terminal_title_stripped", "Fix login")

	exited := false
	router := NewCallRouter(t.TempDir(), nil,
		testSleepCore{call: func(method string, params *jsonx.Object, _ time.Duration) (any, error) {
			switch method {
			case "pane.get":
				if exited {
					return obj("pane", obj("pane_id", "hc:t1", "agent", nil)), nil
				}
				return obj("pane", pane), nil
			case "pane.process_info":
				if exited {
					return obj("process_info", obj("shell_pid", 10.0, "foreground_process_group_id", 10.0, "foreground_processes", []any{})), nil
				}
				return obj("process_info", obj("shell_pid", 10.0, "foreground_process_group_id", 20.0,
					"foreground_processes", []any{obj("pid", 20.0, "argv", []any{"agy"}, "cwd", `C:\Users\alice\proj`)})), nil
			case "pane.send_keys":
				exited = true
				return obj("ok", true), nil
			}
			return obj("ok", true), nil
		}},
		func() (bool, bool) { return false, true },
		func() *jsonx.Object { return obj("panes", []any{pane}) },
		func() {},
	)

	var events []string
	sc := &SleepCalls{
		Router: router,
		Asleep: sl,
		Now:    func() float64 { return now },
		Pause:  func(int) {},
		Logf:   func(string, ...any) {},
		Notice: func(id string) {
			// During Notice, the entry must still have asleep=false so stale
			// snapshots cannot wake/drop it while the notice is being typed.
			e := sl.Get(id)
			if e == nil || e.Val("asleep") != false {
				t.Errorf("during Notice: want asleep=false, got %s", js(e))
			}
			events = append(events, "notice")
		},
		Slept: func(id string) {
			e := sl.Get(id)
			if e == nil || e.Val("asleep") != true {
				t.Errorf("during Slept: want asleep=true, got %s", js(e))
			}
			events = append(events, "slept")
		},
	}

	if err := sc.SleepPane("hc:t1"); err != nil {
		t.Fatalf("SleepPane: %v", err)
	}
	if strings.Join(events, ",") != "notice,slept" {
		t.Fatalf("event order = %v, want [notice slept]", events)
	}
	if sl.MarkedAsleepAt("hc:t1") != now {
		t.Fatalf("MarkedAsleepAt = %v, want %v", sl.MarkedAsleepAt("hc:t1"), now)
	}
}
