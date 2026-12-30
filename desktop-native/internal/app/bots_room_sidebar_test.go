package app

import (
	"bytes"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestSidebarRoomActivityThinkingAndUnread(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)

	botsList := []api.BotProfile{
		{ID: "b1", Slug: "idea", Name: "Idea", Color: "#527966", Enabled: true},
		{ID: "b2", Slug: "critic", Name: "Critic", Color: "#565e8a", Enabled: true},
		{ID: "b3", Slug: "qa", Name: "QA", Color: "#a8844c", Enabled: true},
		{ID: "b4", Slug: "ops", Name: "Ops", Color: "#9a6374", Enabled: true},
	}
	roomsList := []api.BotRoom{{
		ThreadID: "r1",
		Title:    "Studio",
		Mode:     "group",
		Members: []api.BotRoomMember{
			{BotID: "b1", Slug: "idea", Name: "Idea", Color: "#527966", Enabled: true},
			{BotID: "b2", Slug: "critic", Name: "Critic", Color: "#565e8a", Enabled: true},
			{BotID: "b3", Slug: "qa", Name: "QA", Color: "#a8844c", Enabled: true},
			{BotID: "b4", Slug: "ops", Name: "Ops", Color: "#9a6374", Enabled: true},
		},
	}}

	var markReadCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/read"):
			markReadCalls.Add(1)
			_, _ = w.Write([]byte(`{"readAt":1700000000000}`))
		case strings.HasSuffix(r.URL.Path, "/rooms"):
			_ = json.NewEncoder(w).Encode(map[string]any{"rooms": roomsList})
		case strings.HasSuffix(r.URL.Path, "/bots"):
			_ = json.NewEncoder(w).Encode(api.BotsListResponse{Bots: botsList})
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	a, _ := liveApp()
	a.client = api.NewClient(srv.URL)
	a.settingsTree = map[string]any{"ui": map[string]any{}}
	a.sidebarShown = true
	a.bots.loaded = true
	a.bots.bots = append([]api.BotProfile(nil), botsList...)
	a.bots.rooms = append([]api.BotRoom(nil), roomsList...)
	a.current = "other-thread"
	a.w8().focused = true
	a.sbTouch()

	tt := ui.NewTester(a.View, 1200, 800)
	frame := func() {
		tt.Invalidate()
		tt.Frame()
		tt.Frame()
	}

	// Idle room shows its member count ("4").
	frame()
	if !tt.HasText("Studio") {
		t.Fatalf("room title missing: %q", tt.Texts())
	}
	if !tt.HasText("4") {
		t.Fatalf("idle room should show member count 4: %q", tt.Texts())
	}

	// A bot replies in the background room -> unread green-ring avatar replaces count.
	a.handleEvent(api.Event{
		Type: "message_added",
		Data: json.RawMessage(`{"id":"m1","threadId":"r1","message":{"id":"m1","role":"assistant","parts":[{"type":"text","text":"done"}]},"metadata":{"botAuthor":{"botId":"b1","slug":"idea","name":"Idea"}}}`),
	})
	// System notice and duplicate are ignored.
	a.handleEvent(api.Event{
		Type: "message_added",
		Data: json.RawMessage(`{"id":"m2","threadId":"r1","message":{"id":"m2","role":"assistant","parts":[{"type":"text","text":"budget"}]},"metadata":{"source":"room-system"}}`),
	})
	a.handleEvent(api.Event{
		Type: "message_added",
		Data: json.RawMessage(`{"id":"m3","threadId":"r1","message":{"id":"m3","role":"assistant","parts":[{"type":"text","text":"dup"}]},"metadata":{"personalDuplicateOf":"m1","botAuthor":{"botId":"b3","slug":"qa","name":"QA"}}}`),
	})
	items := a.sbRoomActivityItems(a.botRoomFor("r1"))
	if len(items) != 1 || items[0].author.BotID != "b1" || items[0].thinking {
		t.Fatalf("after b1 reply: items = %+v, want [b1 unread]", items)
	}
	frame()
	if tt.HasText("4") {
		t.Fatalf("active room activity should hide member count 4: %q", tt.Texts())
	}

	// b2 starts thinking while b1 is unread -> thinking comes first, unread after.
	a.handleEvent(api.Event{
		Type: "room_state_changed",
		Data: json.RawMessage(`{"threadId":"r1","thinkingBotIds":["b2"]}`),
	})
	items = a.sbRoomActivityItems(a.botRoomFor("r1"))
	if len(items) != 2 || items[0].author.BotID != "b2" || !items[0].thinking || items[1].author.BotID != "b1" || items[1].thinking {
		t.Fatalf("thinking + unread: items = %+v, want [b2 thinking, b1 unread]", items)
	}

	// If b1 also starts thinking, it isn't duplicated; cap stays at 3.
	a.handleEvent(api.Event{
		Type: "message_added",
		Data: json.RawMessage(`{"id":"m4","threadId":"r1","message":{"id":"m4","role":"assistant","parts":[{"type":"text","text":"qa ok"}]},"metadata":{"botAuthor":{"botId":"b3","slug":"qa","name":"QA"}}}`),
	})
	a.handleEvent(api.Event{
		Type: "message_added",
		Data: json.RawMessage(`{"id":"m5","threadId":"r1","message":{"id":"m5","role":"assistant","parts":[{"type":"text","text":"ops ok"}]},"metadata":{"botAuthor":{"botId":"b4","slug":"ops","name":"Ops"}}}`),
	})
	a.handleEvent(api.Event{
		Type: "room_state_changed",
		Data: json.RawMessage(`{"threadId":"r1","thinkingBotIds":["b2","b1"]}`),
	})
	items = a.sbRoomActivityItems(a.botRoomFor("r1"))
	if len(items) != 3 ||
		items[0].author.BotID != "b2" || !items[0].thinking ||
		items[1].author.BotID != "b1" || !items[1].thinking ||
		items[2].author.BotID != "b4" || items[2].thinking {
		t.Fatalf("capped mixed items = %+v, want [b2 thinking, b1 thinking, b4 unread]", items)
	}
	frame()

	// Thinking stops, then opening the room clears unread and notifies server.
	a.handleEvent(api.Event{
		Type: "thread_generating",
		Data: json.RawMessage(`{"id":"r1","isGenerating":false}`),
	})
	a.openThread("r1")
	if got := a.sbRoomActivityItems(a.botRoomFor("r1")); len(got) != 0 {
		t.Fatalf("after opening room: items = %+v, want empty", got)
	}
	frame()
	if !tt.HasText("4") {
		t.Fatalf("after clearing unread, member count 4 should return: %q", tt.Texts())
	}
	deadline := time.Now().Add(2 * time.Second)
	for markReadCalls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if markReadCalls.Load() == 0 {
		t.Fatalf("opening room with unread did not call MarkThreadRead")
	}

	// Server-persisted unreadBotIds restores green rings on cold start, and
	// thread_read from another device clears them.
	a.current = "other-thread"
	delete(a.bots.roomUnread, "r1")
	delete(a.bots.roomUnreadAt, "r1")
	a.botRoomFor("r1").Runtime.UnreadBotIDs = []string{"b2", "b1"}
	items = a.sbRoomActivityItems(a.botRoomFor("r1"))
	if len(items) != 2 || items[0].author.BotID != "b2" || items[1].author.BotID != "b1" {
		t.Fatalf("server-restored unread: items = %+v, want [b2, b1]", items)
	}
	a.handleEvent(api.Event{
		Type: "thread_read",
		Data: json.RawMessage(`{"threadId":"r1","at":1700000005000}`),
	})
	if got := a.sbRoomActivityItems(a.botRoomFor("r1")); len(got) != 0 {
		t.Fatalf("after thread_read: items = %+v, want empty", got)
	}

	// Focused room receiving a reply does not add an unread ring.
	a.current = "r1"
	a.w8().focused = true
	a.handleEvent(api.Event{
		Type: "message_added",
		Data: json.RawMessage(`{"id":"m6","threadId":"r1","message":{"id":"m6","role":"assistant","parts":[{"type":"text","text":"seen live"}]},"metadata":{"botAuthor":{"botId":"b1","slug":"idea","name":"Idea"}}}`),
	})
	if got := a.sbRoomActivityItems(a.botRoomFor("r1")); len(got) != 0 {
		t.Fatalf("focused room reply should not mark unread: %+v", got)
	}
}

func TestSidebarRoomActivityShots(t *testing.T) {
	dir := os.Getenv("ALMA_ROOM_SIDEBAR_SHOTS")
	if dir == "" {
		t.Skip("ALMA_ROOM_SIDEBAR_SHOTS not set")
	}
	prev := i18n.Language()
	i18n.SetLanguage("zh")
	defer i18n.SetLanguage(prev)

	for _, dark := range []bool{false, true} {
		a, _ := liveApp()
		a.client = api.NewClient("http://127.0.0.1:1")
		a.sidebarShown = true
		themeMode := "light"
		if dark {
			themeMode = "dark"
		}
		a.settingsTree = map[string]any{"general": map[string]any{"theme": themeMode}, "ui": map[string]any{}}
		a.themeSetting = themeMode
		a.bots.loaded = true
		a.bots.bots = []api.BotProfile{
			{ID: "b1", Slug: "idea", Name: "点子王", Color: "#527966", Enabled: true},
			{ID: "b2", Slug: "critic", Name: "毒舌", Color: "#565e8a", Enabled: true},
		}
		a.bots.rooms = []api.BotRoom{
			{
				ThreadID: "r1",
				Title:    "思考 + 未读",
				Mode:     "group",
				Members: []api.BotRoomMember{
					{BotID: "b1", Slug: "idea", Name: "点子王", Color: "#527966", Enabled: true},
					{BotID: "b2", Slug: "critic", Name: "毒舌", Color: "#565e8a", Enabled: true},
				},
			},
			{
				ThreadID: "r2",
				Title:    "全部未读",
				Mode:     "group",
				Members: []api.BotRoomMember{
					{BotID: "b1", Slug: "idea", Name: "点子王", Color: "#527966", Enabled: true},
					{BotID: "b2", Slug: "critic", Name: "毒舌", Color: "#565e8a", Enabled: true},
				},
			},
			{
				ThreadID: "r3",
				Title:    "游戏小作坊",
				Mode:     "group",
				Members: []api.BotRoomMember{
					{BotID: "b1", Slug: "idea", Name: "点子王", Color: "#527966", Enabled: true},
					{BotID: "b2", Slug: "critic", Name: "毒舌", Color: "#565e8a", Enabled: true},
				},
			},
		}
		a.botsEnsureMaps()
		a.bots.thinking["r1"] = []string{"b1"}
		a.bots.roomUnread["r1"] = []string{"b2"}
		a.bots.roomUnread["r2"] = []string{"b2", "b1"}
		a.sbTouch()

		p := theme.Light()
		if dark {
			p = theme.Dark()
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).FillWidth().FillHeight().Padding(10, 10).Background(p.Sidebar).Children(func() {
				a.sbBotsGroups(c, p)
			})
		}, 260, 240)
		tt.SetDark(dark)
		for range 4 {
			tt.Frame()
		}
		var b bytes.Buffer
		if err := png.Encode(&b, tt.Image()); err != nil {
			t.Fatal(err)
		}
		name := "room-sidebar-light.png"
		if dark {
			name = "room-sidebar-dark.png"
		}
		if err := os.WriteFile(filepath.Join(dir, name), b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
