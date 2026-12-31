package app

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestHdsPermRememberPerAgentAndPrecedence(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))

	// Nothing saved yet.
	if got := hdsSavedPermMode("omp"); got != "" {
		t.Fatalf("initial omp saved perm = %q, want empty", got)
	}

	// Seed model + effort + recent, then remember permission mode: existing fields survive.
	artPrefSet(hdsLaunchPrefKey("omp"), hdsLaunchPref{
		Model:  "auto/gemini-4-neon",
		Effort: "high",
		Recent: []string{"auto/gemini-4-neon"},
	})
	hdsRememberPermMode("omp", herdr.PermissionModeBypass)

	if got := hdsSavedPermMode("omp"); got != herdr.PermissionModeBypass {
		t.Fatalf("saved omp perm = %q, want bypass", got)
	}
	if got := hdsSavedPermMode("claude"); got != "" {
		t.Fatalf("claude perm should be isolated, got %q", got)
	}

	var pref hdsLaunchPref
	if !artPrefGet(hdsLaunchPrefKey("omp"), &pref) {
		t.Fatal("expected omp launch pref")
	}
	if pref.Model != "auto/gemini-4-neon" || pref.Effort != "high" || len(pref.Recent) != 1 || pref.PermissionMode != herdr.PermissionModeBypass {
		t.Fatalf("unexpected omp pref after rememberPerm: %+v", pref)
	}

	// Updating model/effort via hdsLaunch.remember() must preserve remembered permission mode.
	l := &hdsLaunch{agent: "omp", model: "", effort: ""}
	l.remember()
	if got := hdsSavedPermMode("omp"); got != herdr.PermissionModeBypass {
		t.Fatalf("hdsLaunch.remember wiped permission mode: got %q, want bypass", got)
	}

	// Remembered mode beats host defaultPermissionMode on a fresh new-chat page.
	cr := &hdsCreating{
		agent: "omp",
		launch: &hdsLaunch{
			agent: "omp",
			opts:  herdr.AgentLaunch{DefaultPermissionMode: herdr.PermissionModeAsk},
		},
	}
	if got := cr.resolvePermMode(); got != herdr.PermissionModeBypass {
		t.Fatalf("resolvePermMode with saved bypass = %q, want bypass", got)
	}

	// An agent without a saved mode defers to host defaultPermissionMode.
	crClaude := &hdsCreating{
		agent: "claude",
		launch: &hdsLaunch{
			agent: "claude",
			opts:  herdr.AgentLaunch{DefaultPermissionMode: herdr.PermissionModeBypass},
		},
	}
	if got := crClaude.resolvePermMode(); got != herdr.PermissionModeBypass {
		t.Fatalf("resolvePermMode fallback to host default = %q, want bypass", got)
	}

	// Switching a running pane updates an open untouched new-chat page for the same agent.
	app := &App{}
	app.hds.creating = cr
	app.hdsRememberPerm("omp", herdr.PermissionModeAsk)
	if cr.permMode != herdr.PermissionModeAsk || cr.resolvePermMode() != herdr.PermissionModeAsk {
		t.Fatalf("untouched creating page did not refresh: permMode=%q resolved=%q", cr.permMode, cr.resolvePermMode())
	}

	// Explicit pick on the new-chat page is not overwritten by another pane switch.
	cr.permMode = herdr.PermissionModeBypass
	cr.permTouched = true
	app.hdsRememberPerm("omp", herdr.PermissionModeAsk)
	if cr.resolvePermMode() != herdr.PermissionModeBypass {
		t.Fatalf("touched creating page was overwritten: got %q, want bypass", cr.resolvePermMode())
	}
}

func TestHdsPermAgentResolution(t *testing.T) {
	// omp reports sessionAgent="pi"; it must resolve to "omp", not "pi".
	ompPane := herdr.Pane{ID: "p1", Agent: "omp", SessionAgent: "pi"}
	if got := hdsPanePermAgent(ompPane); got != "omp" {
		t.Fatalf("hdsPanePermAgent(omp) = %q, want omp", got)
	}
	ompChat := herdr.ChatPane{ID: "p1", Agent: "omp", SessionAgent: "pi"}
	if got := hdsChatPanePermAgent(ompChat); got != "omp" {
		t.Fatalf("hdsChatPanePermAgent(omp) = %q, want omp", got)
	}

	// Disconnected pane uses Disconnected.Agent.
	discPane := herdr.Pane{ID: "p2", Disconnected: &herdr.PaneDisconnected{Agent: "claude", SessionID: "s1"}}
	if got := hdsPanePermAgent(discPane); got != "claude" {
		t.Fatalf("hdsPanePermAgent(disconnected) = %q, want claude", got)
	}

	// Sleeping pane falls back to SessionAgent when Agent is empty.
	sleepPane := herdr.Pane{ID: "p3", Sleeping: true, SessionAgent: "codex"}
	if got := hdsPanePermAgent(sleepPane); got != "codex" {
		t.Fatalf("hdsPanePermAgent(sleeping) = %q, want codex", got)
	}

	// Bare shell pane resolves to empty.
	if got := hdsPanePermAgent(herdr.Pane{ID: "p4"}); got != "" {
		t.Fatalf("hdsPanePermAgent(shell) = %q, want empty", got)
	}
}

func TestHdsShowPermissionButtonToggle(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	a := New()
	defer a.Close()
	p := theme.Light()

	if !a.hdsShowPermButton() {
		t.Fatal("default hdsShowPermButton() = false, want true")
	}

	host := &herdr.Host{ID: "local"}
	store := herdr.NewStore(herdr.BackendFor(herdr.LocalHostID, "http://127.0.0.1:1", ""))
	pane := herdr.Pane{ID: "p1", Agent: "claude", PermissionMode: herdr.PermissionModeAsk}
	cv := herdr.Conversation{Pane: pane}
	sel := hdsSel{Host: host, Store: store}

	chatPane := herdr.ChatPane{ID: "p1", Agent: "claude", PermissionMode: herdr.PermissionModeAsk}
	ps := &hdcPaneSt{
		key: "local:p1",
		sel: &hdcSel{HostID: "local", Backend: herdr.NewChatBackend("local", "http://127.0.0.1:1"), Pane: chatPane},
	}
	cr := &hdsCreating{agent: "claude", permMode: herdr.PermissionModeAsk}

	renderAll := func() *ui.Tester {
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Width(600).Height(300).Children(func() {
				a.hdsPermRowMark(c, p, sel, cv, nil)
				a.hdcPermChip(c, p, ps, nil, nil)
				a.hdsLazyPermChip(c, p, cr, nil)
			})
		}, 600, 300)
		tt.Frame()
		return tt
	}

	// Enabled by default: sidebar row mark, running composer chip, and lazy chip all render.
	tt := renderAll()
	if _, ok := tt.Find("Ask every time · Click to switch"); !ok {
		t.Fatalf("expected sidebar perm mark when enabled")
	}
	if !tt.HasText("Ask") {
		t.Fatalf("expected composer perm chips when enabled, got texts=%v", tt.Texts())
	}

	// Open all three popovers, then disable the setting: buttons hide and popovers close.
	a.hds.permPop.open, a.hds.permPopID = true, "local:p1"
	ps.permPop.open = true
	cr.permPop.open = true
	a.settingsTree = map[string]any{"general": map[string]any{"herdrShowPermissionButton": false}}
	if a.hdsShowPermButton() {
		t.Fatal("hdsShowPermButton() = true after disabling, want false")
	}

	ttOff := renderAll()
	if _, ok := ttOff.Find("Ask every time · Click to switch"); ok {
		t.Fatal("sidebar perm mark should be hidden when setting is off")
	}
	if ttOff.HasText("Ask") {
		t.Fatalf("composer perm chips should be hidden when setting is off, got texts=%v", ttOff.Texts())
	}
	if a.hds.permPop.open || a.hds.permPopID != "" || ps.permPop.open || cr.permPop.open {
		t.Fatalf("open popovers were not closed when setting turned off: row=%v/%q chat=%v lazy=%v",
			a.hds.permPop.open, a.hds.permPopID, ps.permPop.open, cr.permPop.open)
	}

	// Right-click submenu stays available even when inline buttons are hidden.
	ttSub := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Width(600).Height(300).Children(func() {
			a.hdsPermSubmenu(c, p, sel, hdsCtxMenu{permPane: &pane}, 0, 0, true)
		})
	}, 600, 300)
	ttSub.Frame()
	if !ttSub.HasText("Ask every time") || !ttSub.HasText("Full access") {
		t.Fatalf("right-click permission submenu missing when button hidden: %v", ttSub.Texts())
	}
}

func TestHdsClaudeAutoModeAndDeduplication(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	a := New()
	defer a.Close()
	p := theme.Light()

	renderComposer := func(agent, panePerm, stPerm string) *ui.Tester {
		chatPane := herdr.ChatPane{ID: "p-auto", Agent: agent, PermissionMode: panePerm}
		ps := &hdcPaneSt{
			key: "local:p-auto",
			sel: &hdcSel{HostID: "local", Backend: herdr.NewChatBackend("local", "http://127.0.0.1:1"), Pane: chatPane},
		}
		var st *herdr.AgentSettings
		if stPerm != "" {
			st = &herdr.AgentSettings{PermissionMode: stPerm}
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Row(c).Width(600).Children(func() {
				suppressAuto := a.hdcPermChip(c, p, ps, nil, st)
				hdcModeChip(c, p, st, suppressAuto)
			})
		}, 600, 100)
		tt.Frame()
		return tt
	}

	// 1. Claude with backend permission_mode="auto" + transcript permissionMode="auto":
	//    shows "Auto mode" on the perm chip and suppresses duplicate "auto mode" chip.
	tt1 := renderComposer("claude", herdr.PermissionModeAuto, "auto")
	if !tt1.HasText("Auto mode") {
		t.Fatalf("backend auto: want Auto mode chip, got %v", tt1.Texts())
	}
	if tt1.HasText("Ask") {
		t.Fatalf("backend auto: must not show Ask, got %v", tt1.Texts())
	}
	if tt1.HasText("auto mode") {
		t.Fatalf("backend auto: duplicate passive 'auto mode' chip should be suppressed, got %v", tt1.Texts())
	}

	// 2. Older backend reporting "ask" + live Claude transcript reporting "auto":
	//    still promotes perm chip to "Auto mode" and suppresses duplicate chip.
	tt2 := renderComposer("claude", herdr.PermissionModeAsk, "auto")
	if !tt2.HasText("Auto mode") || tt2.HasText("Ask") || tt2.HasText("auto mode") {
		t.Fatalf("transcript auto fallback: got %v", tt2.Texts())
	}

	// 3. When general.herdrShowPermissionButton is off, hdcPermChip is hidden and
	//    hdcModeChip keeps rendering passive "auto mode".
	a.settingsTree = map[string]any{"general": map[string]any{"herdrShowPermissionButton": false}}
	tt3 := renderComposer("claude", herdr.PermissionModeAuto, "auto")
	if tt3.HasText("Auto mode") {
		t.Fatalf("button off: interactive perm chip should be hidden, got %v", tt3.Texts())
	}
	if !tt3.HasText("auto mode") {
		t.Fatalf("button off: passive 'auto mode' status should still show, got %v", tt3.Texts())
	}
	a.settingsTree = map[string]any{"general": map[string]any{"herdrShowPermissionButton": true}}

	// 3b. Sidebar row mark and right-click submenu render Auto mode distinctly.
	autoPane := herdr.Pane{ID: "p-auto", Agent: "claude", PermissionMode: herdr.PermissionModeAuto}
	autoSel := hdsSel{Host: &herdr.Host{ID: "local"}, Store: herdr.NewStore(herdr.BackendFor(herdr.LocalHostID, "http://127.0.0.1:1", ""))}
	ttSide := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Width(400).Height(260).Children(func() {
			a.hdsPermRowMark(c, p, autoSel, herdr.Conversation{Pane: autoPane}, nil)
			a.hdsPermSubmenu(c, p, autoSel, hdsCtxMenu{permPane: &autoPane}, 0, 0, true)
		})
	}, 400, 260)
	ttSide.Frame()
	if _, ok := ttSide.Find("Auto mode · Click to switch"); !ok {
		t.Fatalf("sidebar auto perm mark missing, texts=%v", ttSide.Texts())
	}
	if !ttSide.HasText("Auto mode") || !ttSide.HasText("Ask every time") || !ttSide.HasText("Full access") {
		t.Fatalf("sidebar auto submenu missing rows: %v", ttSide.Texts())
	}

	// 4. Non-Claude (agy) with transcript PermissionMode="auto": keeps "Ask" chip and "auto mode" status.
	tt4 := renderComposer("agy", herdr.PermissionModeAsk, "auto")
	if !tt4.HasText("Ask") || !tt4.HasText("auto mode") || tt4.HasText("Auto mode") {
		t.Fatalf("agy should not be treated as claude auto: got %v", tt4.Texts())
	}

	// 5. Popover in Auto mode shows Auto mode as current, and clicking "Ask every time" invokes onPick("ask").
	var picked string
	ttPop := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Width(260).Height(260).Children(func() {
			hdsPermPopoverBody(c, p, herdr.PermissionModeAuto, "claude", "Claude Code", false, false, false, func(next string) {
				picked = next
			})
		})
	}, 260, 260)
	ttPop.Frame()
	if !ttPop.HasText("Auto mode") || !ttPop.HasText("Ask every time") || !ttPop.HasText("Full access") {
		t.Fatalf("auto popover missing rows: %v", ttPop.Texts())
	}
	if err := ttPop.Click("Ask every time"); err != nil {
		t.Fatal(err)
	}
	ttPop.Frame()
	if picked != herdr.PermissionModeAsk {
		t.Fatalf("clicking Ask every time from Auto mode picked %q, want ask", picked)
	}

	// 6. Post-switch fencing: switching away from Auto to Ask prevents stale transcript "auto"
	//    from flipping the UI back to Auto before the transcript updates.
	a.hdsMarkPermSwitch("local:p-auto", herdr.PermissionModeAsk)
	ttFenced := renderComposer("claude", herdr.PermissionModeAsk, "auto")
	if !ttFenced.HasText("Ask") || ttFenced.HasText("Auto mode") || ttFenced.HasText("auto mode") {
		t.Fatalf("fenced ask should show Ask and suppress stale auto mode: got %v", strings.Join(ttFenced.Texts(), " | "))
	}
	// Once transcript stops reporting auto, the fence clears cleanly.
	ttCleared := renderComposer("claude", herdr.PermissionModeAsk, "default")
	if !ttCleared.HasText("Ask") || a.hds.permSwitchedAsk["local:p-auto"] {
		t.Fatalf("fence should clear once transcript is no longer auto: texts=%v fenced=%v",
			ttCleared.Texts(), a.hds.permSwitchedAsk["local:p-auto"])
	}
}

func TestHdsCodexAutoApprovalMode(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	a := New()
	defer a.Close()
	p := theme.Light()

	// Codex --approve-for-me is auto review: the composer chip says "Auto approval"
	// and suppresses the generic passive "auto mode" chip.
	chatPane := herdr.ChatPane{ID: "p-codex-auto", Agent: "codex", PermissionMode: herdr.PermissionModeAuto}
	ps := &hdcPaneSt{
		key: "local:p-codex-auto",
		sel: &hdcSel{HostID: "local", Backend: herdr.NewChatBackend("local", "http://127.0.0.1:1"), Pane: chatPane},
	}
	st := &herdr.AgentSettings{PermissionMode: "auto"}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Width(600).Children(func() {
			suppressAuto := a.hdcPermChip(c, p, ps, nil, st)
			hdcModeChip(c, p, st, suppressAuto)
		})
	}, 600, 100)
	tt.Frame()
	if !tt.HasText("Auto approval") || tt.HasText("Ask") || tt.HasText("auto mode") {
		t.Fatalf("codex auto composer: got %v", tt.Texts())
	}

	// Sidebar row and right-click submenu show the observed auto state read-only,
	// with Ask / Full access still available to switch away.
	autoPane := herdr.Pane{ID: "p-codex-auto", Agent: "codex", PermissionMode: herdr.PermissionModeAuto}
	autoSel := hdsSel{Host: &herdr.Host{ID: "local"}, Store: herdr.NewStore(herdr.BackendFor(herdr.LocalHostID, "http://127.0.0.1:1", ""))}
	ttSide := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Width(400).Height(260).Children(func() {
			a.hdsPermRowMark(c, p, autoSel, herdr.Conversation{Pane: autoPane}, nil)
			a.hdsPermSubmenu(c, p, autoSel, hdsCtxMenu{permPane: &autoPane}, 0, 0, true)
		})
	}, 400, 260)
	ttSide.Frame()
	if _, ok := ttSide.Find("Auto approval · Click to switch"); !ok {
		t.Fatalf("codex sidebar auto perm mark missing, texts=%v", ttSide.Texts())
	}
	if !ttSide.HasText("Auto approval") || !ttSide.HasText("Ask every time") || !ttSide.HasText("Full access") {
		t.Fatalf("codex sidebar auto submenu missing rows: %v", ttSide.Texts())
	}

	// The popover's current row explains what Codex auto approval preserves.
	var picked string
	ttPop := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Width(260).Height(260).Children(func() {
			hdsPermPopoverBody(c, p, herdr.PermissionModeAuto, "codex", "Codex", false, false, false, func(next string) {
				picked = next
			})
		})
	}, 260, 260)
	ttPop.Frame()
	if !ttPop.HasText("Auto approval") || !ttPop.HasText("Codex reviews requests and keeps the workspace sandbox") {
		t.Fatalf("codex auto popover missing rows: %v", ttPop.Texts())
	}
	if err := ttPop.Click("Ask every time"); err != nil {
		t.Fatal(err)
	}
	ttPop.Frame()
	if picked != herdr.PermissionModeAsk {
		t.Fatalf("clicking Ask every time from Codex auto approval picked %q, want ask", picked)
	}
}
