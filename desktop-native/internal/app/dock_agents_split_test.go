package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func testSubagentMsg(id, callID, desc, kind, state, result string) api.Message {
	m := outRunsMsg(id, "assistant", "", "")
	in, _ := json.Marshal(map[string]any{
		"description":   desc,
		"subagent_type": kind,
		"prompt":        "run " + desc,
	})
	var out json.RawMessage
	if result != "" {
		out, _ = json.Marshal(map[string]any{"result": result})
	}
	m.Message.Parts = []api.Part{{
		Type:       "tool-Task",
		ToolCallID: callID,
		State:      state,
		Input:      in,
		Output:     out,
	}}
	return m
}

func testDockAgentsCleanup(t *testing.T, a *App) {
	t.Helper()
	t.Cleanup(func() {
		artStatesMu.Lock()
		delete(artStates, a)
		delete(artHdStates, a)
		artStatesMu.Unlock()
		hdcStatesMu.Lock()
		delete(hdcStates, a)
		hdcStatesMu.Unlock()
		hdcSplitMu.Lock()
		delete(hdcSplits, a)
		hdcSplitMu.Unlock()
		czGlidesMu.Lock()
		delete(czGlides, a)
		czGlidesMu.Unlock()
	})
}

func TestDockAgentsSinglePaneUnchanged(t *testing.T) {
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage("en") })

	a := &App{
		current: "t1",
		threads: []api.Thread{{ID: "t1", Title: "Solo chat"}},
		states: map[string]*threadState{
			"t1": {
				id: "t1",
				data: &api.ThreadWithMessages{
					Thread: api.Thread{ID: "t1", Title: "Solo chat"},
					Messages: []api.Message{
						testSubagentMsg("m1", "c1", "Inspect auth", "Explore", "output-available", "done"),
						testSubagentMsg("m2", "c2", "Write tests", "general-purpose", "input-available", ""),
					},
				},
			},
		},
	}
	a.cvs.loaded = true
	testDockAgentsCleanup(t, a)
	s := a.artSFor(false)

	a.artAgentsFrame()
	if !s.agentsVisible {
		t.Fatalf("agentsVisible = false, want true")
	}
	panes := a.artAgentPanes(s)
	if len(panes) != 1 || len(panes[0].tasks) != 2 || panes[0].running != 1 {
		t.Fatalf("panes = %+v, want 1 pane with 2 tasks (1 running)", panes)
	}

	tt := ui.NewTester(func(c *ui.Context) {
		a.artAgentsTab(c, theme.Light(), s)
	}, 360, 480)
	tt.Frame()

	for _, want := range []string{"Subagents", "Inspect auth", "Write tests", "Explore", "general-purpose"} {
		if !tt.HasText(want) {
			t.Errorf("single-pane Subagents missing %q; texts=%v", want, tt.Texts())
		}
	}
	for _, unwanted := range []string{"All", "Left", "Right", "Solo chat"} {
		if tt.HasText(unwanted) {
			t.Errorf("single-pane Subagents should not render split chrome %q; texts=%v", unwanted, tt.Texts())
		}
	}

	// Empty single pane hides the tab and shows the empty message.
	a.states["t1"].data.Messages = nil
	a.artAgentsFrame()
	if s.agentsVisible {
		t.Fatalf("agentsVisible = true for empty single pane, want false")
	}
	tt.Frame()
	if !tt.HasText("No subtasks yet") {
		t.Errorf("empty single pane missing empty text; texts=%v", tt.Texts())
	}
}

func TestDockAgentsSplitAlmaPanes(t *testing.T) {
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage("en") })

	a := &App{
		current: "t1",
		threads: []api.Thread{
			{ID: "t1", Title: "Auth refactor"},
			{ID: "t2", Title: "Billing fix"},
		},
		states: map[string]*threadState{
			"t1": {
				id: "t1",
				data: &api.ThreadWithMessages{
					Thread: api.Thread{ID: "t1", Title: "Auth refactor"},
					Messages: []api.Message{
						outRunsMsg("u1", "user", "", "Check auth"),
						testSubagentMsg("m1", "c1", "Inspect OAuth", "Explore", "input-available", ""),
					},
				},
			},
			"t2": {
				id: "t2",
				data: &api.ThreadWithMessages{
					Thread: api.Thread{ID: "t2", Title: "Billing fix"},
					Messages: []api.Message{
						outRunsMsg("u2", "user", "", "Check billing"),
						testSubagentMsg("m2", "c2", "Audit invoices", "general-purpose", "output-available", "Invoices verified."),
					},
				},
			},
		},
	}
	a.cvs.loaded = true
	a.cvs.trees = cvSplitInsert(nil, "t1", "t2", "right")
	testDockAgentsCleanup(t, a)
	s := a.artSFor(false)

	a.artAgentsFrame()
	if !s.agentsVisible {
		t.Fatalf("agentsVisible = false in split-screen, want true")
	}

	tt := ui.NewTester(func(c *ui.Context) {
		a.artAgentsTab(c, theme.Light(), s)
	}, 360, 480)
	tt.Frame()

	// Default selects the routed Left pane while surfacing both panes in the switcher.
	for _, want := range []string{"Subagents", "All", "Auth refactor", "Billing fix", "Inspect OAuth"} {
		if !tt.HasText(want) {
			t.Errorf("initial split Subagents missing %q; texts=%v", want, tt.Texts())
		}
	}
	if tt.HasText("Audit invoices") {
		t.Errorf("right pane task should not show while Left pane is selected; texts=%v", tt.Texts())
	}

	// Clicking the Right pane pill switches cleanly to Right pane's subagents.
	if err := tt.Click("Billing fix"); err != nil {
		t.Fatalf("click Billing fix pill: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Audit invoices") || tt.HasText("Inspect OAuth") {
		t.Fatalf("after clicking Right pill, want Audit invoices only; texts=%v", tt.Texts())
	}

	// Clicking a Right-pane subagent scrolls Right pane in place without changing a.current.
	if err := tt.Click("Audit invoices"); err != nil {
		t.Fatalf("click Audit invoices row: %v", err)
	}
	tt.Frame()
	if a.current != "t1" {
		t.Errorf("clicking Right pane subagent changed a.current to %q, want t1", a.current)
	}
	if g := a.czGlideOf(a.states["t2"]); g == nil || g.row != 1 {
		t.Errorf("expected smooth scroll glide on right pane t2 row 1, got %+v", g)
	}

	// Clicking All shows both panes grouped with Left / Right section headers.
	if err := tt.Click("All"); err != nil {
		t.Fatalf("click All toggle: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"Left · Auth refactor", "Right · Billing fix", "Inspect OAuth", "Audit invoices"} {
		if !tt.HasText(want) {
			t.Errorf("All view missing %q; texts=%v", want, tt.Texts())
		}
	}

	// Clicking a section header narrows back to that pane.
	if err := tt.Click("Left · Auth refactor"); err != nil {
		t.Fatalf("click Left section head: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Inspect OAuth") || tt.HasText("Audit invoices") {
		t.Fatalf("after clicking Left section head, want Inspect OAuth only; texts=%v", tt.Texts())
	}
	if err := tt.Click("Inspect OAuth"); err != nil {
		t.Fatalf("click Inspect OAuth row: %v", err)
	}
	tt.Frame()
	if g := a.czGlideOf(a.states["t1"]); g == nil || g.row != 1 {
		t.Errorf("expected smooth scroll glide on left pane t1 row 1, got %+v", g)
	}

	// Showing Outputs for a Right-pane subagent displays its answer cleanly.
	a.artAgentsShowOutputsFor(s, "t2", "c2")
	if s.tab != artTabOutputs || s.outputs.task != "c2" || s.outputs.taskPane != "t2" {
		t.Fatalf("outputs state = tab:%q task:%q pane:%q", s.tab, s.outputs.task, s.outputs.taskPane)
	}
	outTT := ui.NewTester(func(c *ui.Context) {
		a.artOutputsTab(c, theme.Light(), s)
	}, 360, 480)
	outTT.Frame()
	if !outTT.HasText("Invoices verified.") {
		t.Errorf("Outputs tab did not render Right pane subagent result; texts=%v", outTT.Texts())
	}

	// If routed Left pane has 0 subagents while Right pane has subagents,
	// the Subagents tab stays visible and auto-selects Right pane on fresh open.
	a.states["t1"].data.Messages = nil
	s.agents = artAgentsState{}
	a.artAgentsFrame()
	if !s.agentsVisible {
		t.Fatalf("agentsVisible = false when only Right pane has subagents, want true")
	}
	tt.Frame()
	if !tt.HasText("Audit invoices") {
		t.Errorf("expected auto-selection of non-empty Right pane; texts=%v", tt.Texts())
	}

	// Closing split-screen resets split state and returns cleanly to single-pane mode.
	a.cvs.trees = nil
	a.states["t1"].data.Messages = []api.Message{testSubagentMsg("m1", "c1", "Inspect OAuth", "Explore", "output-available", "ok")}
	a.artAgentsFrame()
	tt.Frame()
	if !tt.HasText("Inspect OAuth") || tt.HasText("All") || tt.HasText("Billing fix") {
		t.Errorf("after closing split, want clean single-pane list; texts=%v", tt.Texts())
	}
	if s.agents != (artAgentsState{}) {
		t.Errorf("s.agents not reset after closing split: %+v", s.agents)
	}
}

func TestDockAgentsSplitFocusFollowsPane(t *testing.T) {
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage("en") })

	a := &App{
		current: "t1",
		threads: []api.Thread{
			{ID: "t1", Title: "Left chat"},
			{ID: "t2", Title: "Right chat"},
		},
		states: map[string]*threadState{
			"t1": {
				id: "t1",
				data: &api.ThreadWithMessages{
					Thread:   api.Thread{ID: "t1", Title: "Left chat"},
					Messages: []api.Message{testSubagentMsg("m1", "c1", "Left task", "Explore", "output-available", "ok")},
				},
			},
			"t2": {
				id: "t2",
				data: &api.ThreadWithMessages{
					Thread:   api.Thread{ID: "t2", Title: "Right chat"},
					Messages: []api.Message{testSubagentMsg("m2", "c2", "Right task", "Explore", "output-available", "ok")},
				},
			},
		},
	}
	a.cvs.loaded = true
	a.cvs.trees = cvSplitInsert(nil, "t1", "t2", "right")
	testDockAgentsCleanup(t, a)
	s := a.artSFor(false)

	// Build a minimal split host beside the Subagents dock tab.
	tt := ui.NewTester(func(c *ui.Context) {
		p := theme.Light()
		ui.Row(c).Fill().Children(func() {
			ui.Column(c.Key("main")).Grow(1).FillHeight().Children(func() {
				a.cvSplitBranch(c, p, a.cvs.trees[0], true, func(ts *threadState) {
					ui.Column(c.Key("pane-body-"+ts.id)).Fill().Padding(16).Children(func() {
						label := "Focus " + ts.id
						b := ui.ButtonBase(c.Key("btn-"+ts.id)).Height(32).Padding(0, 12).Label(label)
						b.Children(func() { ui.Text(c, label) })
						_ = b.Clicked()
					})
				})
			})
			ui.Column(c.Key("dock")).Width(320).FillHeight().Children(func() {
				a.artAgentsTab(c, p, s)
			})
		})
	}, 1000, 500)
	tt.Frame()

	// Initially shows Left pane's subagent.
	if !tt.HasText("Left task") || tt.HasText("Right task") {
		t.Fatalf("initial dock wants Left task; texts=%v", tt.Texts())
	}

	// Focusing/clicking inside Right pane automatically follows Right pane.
	if err := tt.Click("Focus t2"); err != nil {
		t.Fatalf("click Focus t2: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Right task") || tt.HasText("Left task") {
		t.Fatalf("after clicking Right pane, dock should follow Right task; texts=%v", tt.Texts())
	}

	// Manually clicking Left pill in the dock switches to Left without snapping back.
	if err := tt.Click("Left chat"); err != nil {
		t.Fatalf("click Left chat pill: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("Left task") || tt.HasText("Right task") {
		t.Fatalf("after manual Left pill click, dock should stay on Left task; texts=%v", tt.Texts())
	}

	// Clicking back in Right pane resumes following Right pane.
	if err := tt.Click("Focus t2"); err != nil {
		t.Fatalf("click Focus t2 again: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Right task") || tt.HasText("Left task") {
		t.Fatalf("clicking Right pane again should switch dock back to Right task; texts=%v", tt.Texts())
	}

	// Clicking All keeps both panes visible even after interacting with Left pane.
	if err := tt.Click("All"); err != nil {
		t.Fatalf("click All: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Focus t1"); err != nil {
		t.Fatalf("click Focus t1 in All mode: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Left task") || !tt.HasText("Right task") {
		t.Fatalf("All mode should keep both panes visible; texts=%v", tt.Texts())
	}

	// Toggling All off follows the last focused pane (t1).
	if err := tt.Click("All"); err != nil {
		t.Fatalf("toggle All off: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Left task") || tt.HasText("Right task") {
		t.Fatalf("toggling All off should land on focused Left pane; texts=%v", tt.Texts())
	}

	// Clicking empty non-focusable background inside Left pane switches focus to Left pane.
	tt.ClickAt(60, 380)
	tt.Frame()
	if !tt.HasText("Left task") || tt.HasText("Right task") {
		t.Fatalf("clicking empty background in Left pane should follow Left task; texts=%v", tt.Texts())
	}

	// Clicking empty non-focusable background inside Right pane switches focus to Right pane.
	tt.ClickAt(420, 380)
	tt.Frame()
	if !tt.HasText("Right task") || tt.HasText("Left task") {
		t.Fatalf("clicking empty background in Right pane should follow Right task; texts=%v", tt.Texts())
	}

	// Direct subagent card interaction inside Left pane follows Left pane too.
	a.artAgentsNotePaneActive(false, "t1")
	tt.Frame()
	if !tt.HasText("Left task") || tt.HasText("Right task") {
		t.Fatalf("artAgentsNotePaneActive(t1) should select Left task; texts=%v", tt.Texts())
	}
}

func testHerdrChatStore(t *testing.T, paneID string, items []map[string]any) (*herdr.ChatBackend, *herdr.ChatStore) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{
		"session_id": "sess-" + paneID,
		"page": map[string]any{
			"start": 0,
			"end":   len(items),
			"items": items,
		},
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/subagents/") {
			_, _ = w.Write([]byte(`{"phase":"missing"}`))
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	b := herdr.NewChatBackend("local", srv.URL)
	st := herdr.NewChatStore(b, paneID)
	st.Start()
	t.Cleanup(st.Stop)
	for range 300 {
		if len(st.State().Items) == len(items) {
			return b, st
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for herdr ChatStore %s items", paneID)
	return b, st
}

func TestDockAgentsSplitHerdrPanes(t *testing.T) {
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage("en") })

	now := time.Now().UTC().Format(time.RFC3339)
	b1, st1 := testHerdrChatStore(t, "p1", []map[string]any{
		{"id": "u1", "kind": "user", "text": "Fix backend", "time": now},
		{"id": "g1", "kind": "tool", "time": now, "tool": map[string]any{
			"id": "g1", "name": "Agent", "summary": "Trace API latency", "done": true, "has_result": true, "result": "API trace done.",
			"input": map[string]any{"description": "Trace API latency", "subagent_type": "Explore", "prompt": "trace"},
		}},
	})
	b2, st2 := testHerdrChatStore(t, "p2", []map[string]any{
		{"id": "u2", "kind": "user", "text": "Polish UI", "time": now},
		{"id": "g2", "kind": "tool", "time": now, "tool": map[string]any{
			"id": "g2", "name": "Agent", "summary": "Check dark contrast", "done": false, "has_result": true, "result": "Contrast report ready.",
			"input": map[string]any{"description": "Check dark contrast", "subagent_type": "general-purpose", "prompt": "check"},
		}},
	})

	sel1 := &hdcSel{HostID: "local", Backend: b1, Pane: herdr.ChatPane{ID: "p1", Title: "backend-fix", Cwd: "/tmp/p1"}}
	sel2 := &hdcSel{HostID: "local", Backend: b2, Pane: herdr.ChatPane{ID: "p2", Title: "frontend-polish", Cwd: "/tmp/p2"}}

	a := &App{cv: cvState{page: "/agents"}}
	testDockAgentsCleanup(t, a)
	hdcTestSelect = func(*App) *hdcSel { return sel1 }
	hdcSplitTestSel = func(_ *App, _, paneID string) *hdcSel {
		if paneID == "p2" {
			return sel2
		}
		return sel1
	}
	t.Cleanup(func() {
		hdcTestSelect = nil
		hdcSplitTestSel = nil
	})

	hs1 := &hdcState{key: "local:p1", store: st1, panes: map[string]*hdcPaneSt{}, drafts: map[string]*hdcDraft{}}
	ps1 := hs1.pane(sel1)
	hs2 := &hdcState{key: "local:p2", store: st2, panes: map[string]*hdcPaneSt{}, drafts: map[string]*hdcDraft{}}
	ps2 := hs2.pane(sel2)

	hdcStatesMu.Lock()
	hdcStates[a] = hs1
	hdcStatesMu.Unlock()

	id1 := hdcSplitID("local", "p1")
	id2 := hdcSplitID("local", "p2")
	hdcSplitMu.Lock()
	hdcSplits[a] = &hdcSplitSt{
		loaded: true,
		trees:  cvSplitInsert(nil, id1, id2, "right"),
		panes: map[string]*hdcSplitPane{
			id2: {st: hs2, sel: sel2},
		},
	}
	hdcSplitMu.Unlock()

	s := a.artSFor(true)
	a.artAgentsFrame()
	if !s.agentsVisible {
		t.Fatalf("herdr split agentsVisible = false, want true")
	}

	tt := ui.NewTester(func(c *ui.Context) {
		a.artAgentsTab(c, theme.Light(), s)
	}, 360, 480)
	tt.Frame()

	// Left Herdr pane shown by default; click opens g1 in the inline inspector,
	// and Pop out opens ps1's modal subagent dialog.
	if !tt.HasText("Trace API latency") || tt.HasText("Check dark contrast") {
		t.Fatalf("initial herdr split tab wants Trace API latency; texts=%v", tt.Texts())
	}
	if err := tt.Click("Trace API latency"); err != nil {
		t.Fatalf("click Left herdr subagent: %v", err)
	}
	tt.Frame()
	if s.agents.insp == nil || s.agents.insp.active != "g1" {
		t.Fatalf("inline inspector not opened on g1: %+v", s.agents.insp)
	}
	if err := tt.Click("Pop out"); err != nil {
		t.Fatalf("click Pop out for Left herdr subagent: %v", err)
	}
	tt.Frame()
	if !ps1.subDlg.open || ps1.subDlg.tool == nil || ps1.subDlg.tool.ID != "g1" {
		t.Fatalf("ps1.subDlg not opened on g1: %+v", ps1.subDlg)
	}

	// Switch to Right Herdr pane pill and click its subagent: opens g2 inline,
	// and Pop out opens ps2's dialog while closing ps1's.
	if err := tt.Click("frontend-polish"); err != nil {
		t.Fatalf("click frontend-polish pill: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Check dark contrast") || tt.HasText("Trace API latency") {
		t.Fatalf("after clicking Right herdr pill, want Check dark contrast; texts=%v", tt.Texts())
	}
	if err := tt.Click("Check dark contrast"); err != nil {
		t.Fatalf("click Right herdr subagent: %v", err)
	}
	tt.Frame()
	if s.agents.insp == nil || s.agents.insp.active != "g2" {
		t.Fatalf("inline inspector not opened on g2: %+v", s.agents.insp)
	}
	if err := tt.Click("Pop out"); err != nil {
		t.Fatalf("click Pop out for Right herdr subagent: %v", err)
	}
	tt.Frame()
	if !ps2.subDlg.open || ps2.subDlg.tool == nil || ps2.subDlg.tool.ID != "g2" {
		t.Fatalf("ps2.subDlg not opened on g2: %+v", ps2.subDlg)
	}
	if ps1.subDlg.open {
		t.Errorf("opening Right pane subagent should close Left pane subagent dialog")
	}

	// All view shows both Herdr panes grouped.
	if err := tt.Click("All"); err != nil {
		t.Fatalf("click All in herdr split: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"Left · backend-fix", "Right · frontend-polish", "Trace API latency", "Check dark contrast"} {
		if !tt.HasText(want) {
			t.Errorf("herdr All view missing %q; texts=%v", want, tt.Texts())
		}
	}

	// Showing Outputs for a Right-pane Herdr subagent loads its result in artHdOutputsTab.
	a.artAgentsShowOutputsFor(s, id2, "g2")
	outTT := ui.NewTester(func(c *ui.Context) {
		a.artHdOutputsTab(c, theme.Light(), s)
	}, 360, 480)
	outTT.Frame()
	if !outTT.HasText("Check dark contrast") {
		t.Errorf("herdr Outputs tab did not select Right pane subagent g2; texts=%v", outTT.Texts())
	}

	// Also verify: when routed Left Herdr pane has 0 subagents and Right pane
	// has subagents, the Subagents tab stays visible and auto-selects Right.
	_, emptySt := testHerdrChatStore(t, "p1", []map[string]any{
		{"id": "u1", "kind": "user", "text": "No subagents here", "time": now},
	})
	hs1.store = emptySt
	s.agents = artAgentsState{}
	a.artAgentsFrame()
	if !s.agentsVisible {
		t.Fatalf("herdr split agentsVisible = false when only Right pane has subagents, want true")
	}
	tt.Frame()
	if !tt.HasText("Check dark contrast") {
		t.Errorf("herdr split should auto-select non-empty Right pane; texts=%v", tt.Texts())
	}
	hs1.store = st1

	// Closing Herdr split drops back to single-pane mode cleanly.
	hdcSplitMu.Lock()
	hdcSplits[a].trees = nil
	delete(hdcSplits[a].panes, id2)
	hdcSplitMu.Unlock()
	tt.Frame()
	if !tt.HasText("Trace API latency") || tt.HasText("All") || tt.HasText("frontend-polish") {
		t.Errorf("after closing herdr split, want single-pane mode; texts=%v", tt.Texts())
	}
}

func TestDockAgentsSplitLabelsAndLocales(t *testing.T) {
	t.Cleanup(func() { i18n.SetLanguage("en") })

	a := &App{
		current: "t1",
		threads: []api.Thread{
			{ID: "t1", Title: api.NewThreadTitle},
			{ID: "t2", Title: api.NewThreadTitle},
		},
		states: map[string]*threadState{
			"t1": {id: "t1", data: &api.ThreadWithMessages{Messages: []api.Message{testSubagentMsg("m1", "c1", "Task 1", "Explore", "output-available", "ok")}}},
			"t2": {id: "t2", data: &api.ThreadWithMessages{Messages: []api.Message{testSubagentMsg("m2", "c2", "Task 2", "Explore", "output-available", "ok")}}},
			"t3": {id: "t3", data: &api.ThreadWithMessages{Messages: []api.Message{testSubagentMsg("m3", "c3", "Task 3", "Explore", "output-available", "ok")}}},
		},
	}
	a.cvs.loaded = true
	a.cvs.trees = cvSplitInsert(nil, "t1", "t2", "right")
	testDockAgentsCleanup(t, a)
	s := a.artSFor(false)

	// Duplicate "New Chat" titles disambiguate with Left / Right in English and 左侧 / 右侧 in Chinese.
	i18n.SetLanguage("en")
	tt := ui.NewTester(func(c *ui.Context) {
		a.artAgentsTab(c, theme.Light(), s)
	}, 360, 480)
	tt.Frame()
	for _, want := range []string{"All", "Left · New Chat", "Right · New Chat"} {
		if !tt.HasText(want) {
			t.Errorf("en duplicate titles missing %q; texts=%v", want, tt.Texts())
		}
	}

	i18n.SetLanguage("zh-CN")
	tt.Frame()
	for _, want := range []string{"全部", "左侧 · 新建聊天", "右侧 · 新建聊天"} {
		if !tt.HasText(want) {
			t.Errorf("zh duplicate titles missing %q; texts=%v", want, tt.Texts())
		}
	}

	// Vertical split uses Top / Bottom (上方 / 下方 in Chinese).
	a.cvs.trees = cvSplitInsert(nil, "t1", "t2", "bottom")
	tt.Frame()
	for _, want := range []string{"上方 · 新建聊天", "下方 · 新建聊天"} {
		if !tt.HasText(want) {
			t.Errorf("zh vertical split missing %q; texts=%v", want, tt.Texts())
		}
	}

	// 3-pane split keeps valid selection when another pane closes, and falls back when the selected pane closes.
	i18n.SetLanguage("en")
	a.threads = append(a.threads, api.Thread{ID: "t3", Title: "Third chat"})
	a.cvs.trees = cvSplitInsert(cvSplitInsert(nil, "t1", "t2", "right"), "t2", "t3", "right")
	s.agents.picked, s.agents.manual = "t2", true
	if id, all := a.artAgentsPick(s, a.artAgentPanes(s)); id != "t2" || all {
		t.Fatalf("3-pane pick = %q all=%v, want t2", id, all)
	}
	// Closing t3 preserves t2 selection.
	a.cvs.trees = cvSplitRemove(a.cvs.trees, "t3")
	if id, all := a.artAgentsPick(s, a.artAgentPanes(s)); id != "t2" || all {
		t.Fatalf("after closing t3, pick = %q all=%v, want t2", id, all)
	}
	// Closing selected t2 (dissolving the 2-pane split) resets cleanly to t1.
	a.cvs.trees = cvSplitRemove(a.cvs.trees, "t2")
	if id, all := a.artAgentsPick(s, a.artAgentPanes(s)); id != "t1" || all {
		t.Fatalf("after closing t2, pick = %q all=%v, want t1", id, all)
	}
}
