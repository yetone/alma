package app

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func TestUx72SpaceDefaultBotAndComposerPicker(t *testing.T) {
	old := cvLocalPath
	ls := filepath.Join(t.TempDir(), "ls.json")
	cvLocalPath = func() string { return ls }
	t.Cleanup(func() {
		cvLocalPath = old
		ux39Scope, ux39Loaded = "", false
		ux72Active, ux72Loaded = "", false
		ux42 = ux42State{}
	})

	a := New()
	a.settingsTree = map[string]any{
		"ui": map[string]any{
			ux72UIKey: []any{
				map[string]any{
					"id":           "sp_exam",
					"name":         "期末复习",
					"projects":     []any{"ws_math"},
					"defaultBotId": "bot_priestess",
				},
				map[string]any{
					"id":       "sp_plain",
					"name":     "Plain",
					"projects": []any{"ws_plain"},
				},
			},
		},
	}
	a.bots.bots = []api.BotProfile{
		{ID: "alma", Slug: "alma", Name: "凯尔希", IsDefault: true, Enabled: true},
		{ID: "bot_priestess", Slug: "priestess", Name: "普瑞赛斯", IsDefault: false, Enabled: true},
		{ID: "bot_bp", Slug: "bluepoison", Name: "蓝毒", IsDefault: false, Enabled: true},
		{ID: "bot_off", Slug: "off", Name: "Off", IsDefault: false, Enabled: false},
	}
	a.sb.workspaces = []api.Workspace{
		{ID: "ws_math", Name: "Math"},
		{ID: "ws_plain", Name: "PlainProj"},
	}

	// 1. Reading saved spaces preserves defaultBotId and handles spaces without it.
	sps := a.ux72Spaces()
	if len(sps) != 2 || sps[0].DefaultBotID != "bot_priestess" || sps[1].DefaultBotID != "" {
		t.Fatalf("unexpected spaces: %+v", sps)
	}

	// 2. Project in space inherits that space's bound bot even when no space is picked.
	if got := a.ux72DefaultBotID("ws_math"); got != "bot_priestess" {
		t.Fatalf("ux72DefaultBotID(ws_math) = %q, want bot_priestess", got)
	}
	if got := a.ux72DefaultBotID("ws_plain"); got != "" {
		t.Fatalf("ux72DefaultBotID(ws_plain) = %q, want empty", got)
	}

	// 3. Active workspace's bound bot applies when starting a chat with no explicit project,
	//    but a project explicitly filed in another workspace with no bound bot does NOT leak it.
	a.ux72Select("sp_exam")
	if got := a.ux72DefaultBotID(""); got != "bot_priestess" {
		t.Fatalf("ux72DefaultBotID('') with sp_exam active = %q, want bot_priestess", got)
	}
	if got := a.ux72DefaultBotID("ws_plain"); got != "" {
		t.Fatalf("ux72DefaultBotID(ws_plain) leaked active space bot: got %q, want empty", got)
	}
	if got := a.cmpBotResolved("", ""); got != "bot_priestess" {
		t.Fatalf("cmpBotResolved home default = %q, want bot_priestess", got)
	}

	// 4. Manual override in home composer wins over workspace default (including picking default bot ""),
	//    and switching workspace or changing the active workspace's default bot clears stale override.
	a.cmpBotSet("", "bot_bp")
	if got := a.cmpBotResolved("", "ws_math"); got != "bot_bp" {
		t.Fatalf("cmpBotResolved manual custom = %q, want bot_bp", got)
	}
	a.ux72Select("sp_plain")
	if got := a.cmpBotResolved("", ""); got != "" {
		t.Fatalf("ux72Select(sp_plain) should clear manual override, got %q", got)
	}
	a.ux72Select("sp_exam")
	a.cmpBotSet("", "")
	if got := a.cmpBotResolved("", "ws_math"); got != "" {
		t.Fatalf("cmpBotResolved manual default = %q, want empty", got)
	}
	a.ux72SetBot("sp_exam", "bot_bp")
	if got := a.cmpBotResolved("", ""); got != "bot_bp" {
		t.Fatalf("ux72SetBot on active space should clear manual override, got %q", got)
	}
	a.ux72SetBot("sp_exam", "bot_priestess")
	a.cmpBotHomeReset()
	if got := a.cmpBotResolved("", "ws_math"); got != "bot_priestess" {
		t.Fatalf("cmpBotResolved after reset = %q, want bot_priestess", got)
	}

	// 5. ux72SetBot updates and clears defaultBotId; disabled bot resolves to "".
	a.ux72SetBot("sp_exam", "bot_off")
	if got := a.ux72DefaultBotID("ws_math"); got != "" {
		t.Fatalf("disabled bot should resolve empty, got %q", got)
	}
	a.ux72SetBot("sp_exam", "bot_bp")
	if got := a.ux72DefaultBotID("ws_math"); got != "bot_bp" {
		t.Fatalf("after ux72SetBot(bot_bp) = %q, want bot_bp", got)
	}
	a.ux72SetBot("sp_exam", "")
	if got := a.ux72DefaultBotID("ws_math"); got != "" {
		t.Fatalf("after clearing default bot = %q, want empty", got)
	}

	// 6. Regular thread with metadata.botChat resolves botChatFor without becoming a BotDm topic.
	a.threads = []api.Thread{
		{ID: "th_1", Title: "Review", Metadata: json.RawMessage(`{"botChat":{"botId":"bot_priestess"}}`)},
	}
	if b := a.botChatFor("th_1"); b == nil || b.ID != "bot_priestess" {
		t.Fatalf("botChatFor(th_1) = %+v, want bot_priestess", b)
	}
	if b := a.botTopicFor("th_1"); b != nil {
		t.Fatalf("botChat thread should not become a botTopic, got %+v", b)
	}
	if !a.cmpBotEditable("th_1") {
		t.Fatal("empty regular thread should be bot-editable")
	}
	a.states["th_1"] = &threadState{
		id: "th_1",
		data: &api.ThreadWithMessages{
			Messages: []api.Message{{ID: "m1"}},
		},
	}
	if a.cmpBotEditable("th_1") {
		t.Fatal("thread with messages should lock its bot")
	}

	// 7. cmpBotChatPatch merges metadata.botChat without clobbering existing keys.
	patch := map[string]any{"metadata": map[string]any{"useWorktree": true}}
	cmpBotChatPatch(patch, "bot_priestess")
	raw, _ := json.Marshal(patch)
	if string(raw) != `{"metadata":{"botChat":{"botId":"bot_priestess"},"useWorktree":true}}` {
		t.Fatalf("cmpBotChatPatch = %s", raw)
	}
}

func TestUx72SidebarBotBadgeRenderedAcrossModes(t *testing.T) {
	a, _ := mvSeed(t)
	now := time.Now().UTC().Format(time.RFC3339)
	wsID := a.sb.workspaces[0].ID
	a.bots.loaded = true
	a.bots.bots = []api.BotProfile{
		{ID: "alma", Slug: "alma", Name: "凯尔希", IsDefault: true, Enabled: true},
		{ID: "bot_priestess", Slug: "priestess", Name: "普瑞赛斯", Color: "#6366f1", IsDefault: false, Enabled: true},
	}
	a.threads = []api.Thread{
		{
			ID:          "th_bot",
			Title:       "Linear algebra review",
			WorkspaceID: &wsID,
			UpdatedAt:   now,
			Metadata:    json.RawMessage(`{"botChat":{"botId":"bot_priestess"},"gtdStatus":"todo"}`),
		},
		{
			ID:          "th_plain",
			Title:       "Plain daily note",
			WorkspaceID: &wsID,
			UpdatedAt:   now,
			Metadata:    json.RawMessage(`{"gtdStatus":"todo"}`),
		},
	}
	a.current = "th_plain"

	// Hover card lines include custom bot for botChat threads only.
	linesBot := a.ux29Lines(&a.threads[0], time.Now())
	if len(linesBot) == 0 || linesBot[0].bot == nil || linesBot[0].text != "普瑞赛斯" {
		t.Fatalf("ux29Lines(th_bot) = %+v, want leading bot line 普瑞赛斯", linesBot)
	}
	for _, l := range a.ux29Lines(&a.threads[1], time.Now()) {
		if l.bot != nil {
			t.Fatalf("ux29Lines(th_plain) unexpectedly included bot line: %+v", l)
		}
	}

	// Sidebar rows render the bot badge inside the botChat thread row (and not
	// on plain default-bot rows) across Simple, Project, GTD, and Smart modes.
	tt := ui.NewTester(a.View, 1200, 800)
	inRow := func(row ui.Rect, rects []ui.Rect) bool {
		for _, r := range rects {
			if r.W > 0 && r.H > 0 && r.Y >= row.Y-2 && r.Y+r.H <= row.Y+row.H+2 {
				return true
			}
		}
		return false
	}
	a.sb.smart.loaded = true
	if a.sb.gtdOpen == nil {
		a.sb.gtdOpen = map[string]bool{}
	}
	a.sb.gtdOpen["inbox"] = true
	a.sb.gtdOpen["todo"] = true
	sidebarRow := func(rects []ui.Rect) (ui.Rect, bool) {
		for _, r := range rects {
			if r.W > 0 && r.H > 0 && r.X < 320 && r.Y > 40 {
				return r, true
			}
		}
		return ui.Rect{}, false
	}
	for _, mode := range []string{"chrono", "project", "gtd", "smart"} {
		a.sidebarMode = mode
		a.sidebarShown = true
		a.sbTouch()
		a.sb.smart.rev++
		mvFrames(tt, 6)
		botRow, okBot := sidebarRow(tt.FindAll("Linear algebra review"))
		plainRow, okPlain := sidebarRow(tt.FindAll("Plain daily note"))
		if !okBot || !okPlain {
			t.Fatalf("mode=%s: sidebar threads missing (bot=%v plain=%v)", mode, okBot, okPlain)
		}
		if !inRow(botRow, tt.FindAll("普瑞赛斯")) {
			t.Errorf("mode=%s: expected bot badge '普瑞赛斯' inside Linear algebra review row %+v", mode, botRow)
		}
		if inRow(plainRow, tt.FindAll("凯尔希")) {
			t.Errorf("mode=%s: default bot should not stamp badge inside Plain daily note row %+v", mode, plainRow)
		}
	}
}
