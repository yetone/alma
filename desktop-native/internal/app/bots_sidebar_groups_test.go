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
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// Bots and Rooms are two groups under Alma's card, in the Simple, Projects
// and GTD sidebars: folding Bots leaves the rooms in view, and each group
// is left as it was across launches (settings.ui.botsSidebarSections)
// (Discord: 一个喷嚏是思念).
func TestSidebarBotsAndRoomsFoldApart(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)
	var served []api.Thread
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/threads") {
			_ = json.NewEncoder(w).Encode(served)
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	for _, mode := range []string{"", "project", "gtd"} {
		a, _ := liveApp()
		a.client = api.NewClient(srv.URL)
		a.settingsTree = map[string]any{"ui": map[string]any{}}
		now := time.Now().UTC().Format(time.RFC3339)
		a.threads = append(a.threads, api.Thread{ID: "main", Title: "Morning plans", UpdatedAt: now})
		served = a.threads
		a.sidebarMode = mode
		a.sidebarShown = true
		a.sb.pers = sbPersonal{id: "main", asked: true}
		a.bots.loaded = true
		a.bots.bots = []api.BotProfile{
			{ID: "b0", Slug: "alma", Name: "Main bot", IsDefault: true, Enabled: true},
			{ID: "b1", Slug: "writer", Name: "Writer bot", Enabled: true},
		}
		a.bots.rooms = []api.BotRoom{{ThreadID: "r1", Title: "Design room"}}
		a.sbTouch()
		tt := ui.NewTester(a.View, 1200, 800)
		for i := 0; i < 3; i++ {
			tt.Frame()
		}
		card, ok := tt.Find("Main bot")
		if !ok {
			t.Fatalf("mode %q: no personal card", mode)
		}
		bot, ok := tt.Find("Writer bot")
		if !ok {
			t.Fatalf("mode %q: the bots group starts folded with a bot of the user's", mode)
		}
		room, ok := tt.Find("Design room")
		if !ok {
			t.Fatalf("mode %q: no room row", mode)
		}
		if bot.Y <= card.Y || room.Y <= bot.Y {
			t.Fatalf("mode %q: want Alma (y %.1f), then bots (y %.1f), then rooms (y %.1f)", mode, card.Y, bot.Y, room.Y)
		}
		hdr, ok := tt.Find("Bots")
		if !ok {
			t.Fatalf("mode %q: no Bots header", mode)
		}
		if _, ok := tt.Find("Rooms"); !ok {
			t.Fatalf("mode %q: no Rooms header", mode)
		}
		if tt.HasText("main") {
			t.Fatalf("mode %q: the default bot is listed among the bots under the personal card", mode)
		}
		tt.ClickAt(hdr.X+hdr.W/2, hdr.Y+hdr.H/2)
		tt.Advance(time.Second) // the fold is over
		if tt.HasText("Writer bot") {
			t.Fatalf("mode %q: Bots did not fold", mode)
		}
		if !tt.HasText("Design room") {
			t.Fatalf("mode %q: folding Bots hid the rooms", mode)
		}
		u, _ := a.settingsTree["ui"].(map[string]any)
		m, _ := u[sbBotsUIKey].(map[string]any)
		if m["bots"] != false {
			t.Fatalf("mode %q: the fold was not kept: %v", mode, u[sbBotsUIKey])
		}

		// The next launch reads it back.
		b, _ := liveApp()
		b.settingsTree = map[string]any{"ui": map[string]any{sbBotsUIKey: map[string]any{"bots": false, "rooms": true}}}
		b.bots.bots, b.bots.rooms = a.bots.bots, a.bots.rooms
		if b.sbBotsOpen("bots") || !b.sbBotsOpen("rooms") {
			t.Fatalf("mode %q: the saved folds were not read back", mode)
		}
	}
}

// Without Alma's card the groups stay at the top of the sidebar.
func TestSidebarBotsWithoutCardStayOnTop(t *testing.T) {
	a, _ := liveApp()
	a.settingsTree = map[string]any{"chat": map[string]any{"sidebarAlmaCard": false}}
	a.sb.pers = sbPersonal{id: "main", asked: true, ti: -1}
	for _, mode := range []string{"", "project", "gtd"} {
		a.sidebarMode = mode
		if a.sbBotsUnderCard() {
			t.Fatalf("mode %q: under a card that is off", mode)
		}
	}
}

// Alma shows once: on her card, or among the bots when the card is off
// (Settings → Chat) (Discord: Kayphoon). With no other bot the header
// stays, folded, and a click opens the Bots settings; what her row's menu
// offered is in the card's menu.
func TestSidebarAlmaIsListedOnce(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)
	for _, mode := range []string{"", "project", "gtd"} {
		for _, card := range []bool{true, false} {
			a, _ := liveApp()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if strings.HasSuffix(r.URL.Path, "/threads") {
					_ = json.NewEncoder(w).Encode(a.threads)
					return
				}
				_, _ = w.Write([]byte(`{}`))
			}))
			a.client = api.NewClient(srv.URL)
			a.settingsTree = map[string]any{"ui": map[string]any{}, "chat": map[string]any{"sidebarAlmaCard": card}}
			a.threads = append(a.threads, api.Thread{ID: "main", Title: "Morning plans", UpdatedAt: time.Now().UTC().Format(time.RFC3339)})
			a.sidebarMode, a.sidebarShown = mode, true
			a.sb.pers = sbPersonal{id: "main", asked: true}
			a.bots.loaded = true
			a.bots.bots = []api.BotProfile{{ID: "b0", Slug: "alma", Name: "Main bot", IsDefault: true, Enabled: true}}
			a.bots.rooms = []api.BotRoom{{ThreadID: "r1", Title: "Design room"}}
			a.sbTouch()
			tt := ui.NewTester(a.View, 1200, 800)
			for i := 0; i < 3; i++ {
				tt.Frame()
			}
			if got := a.sbBotsUnderCard(); got != card {
				t.Fatalf("mode %q: under the card = %v with the card set to %v", mode, got, card)
			}
			hdr, ok := tt.Find("Bots")
			if !ok {
				t.Fatalf("mode %q card %v: no Bots header", mode, card)
			}
			if card && a.botDefault() == nil {
				t.Fatalf("mode %q: Alma's bot is gone from the card's menu", mode)
			}
			if tt.HasText("main") == card {
				t.Fatalf("mode %q: the default bot's row drawn = %v with the personal card %v", mode, !card, card)
			}
			if !card {
				srv.Close()
				continue
			}
			tt.ClickAt(hdr.X+hdr.W/2, hdr.Y+hdr.H/2)
			tt.Frame()
			if a.sw.tab != "bots" {
				t.Fatalf("mode %q: the empty group's header opened %q, want the Bots settings", mode, a.sw.tab)
			}
			if u, _ := a.settingsTree["ui"].(map[string]any); u[sbBotsUIKey] != nil {
				t.Fatalf("mode %q: a click on an empty group saved a fold", mode)
			}
			srv.Close()
		}
	}
}

// TestSidebarBotsShots writes the groups under the card, open and with
// Bots folded, into $ALMA_SIDEBAR_SHOTS (design review); without it the
// test only draws them.
func TestSidebarBotsShots(t *testing.T) {
	dir := os.Getenv("ALMA_SIDEBAR_SHOTS")
	prev := i18n.Language()
	i18n.SetLanguage("zh")
	defer i18n.SetLanguage(prev)
	var served []api.Thread
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/threads") {
			_ = json.NewEncoder(w).Encode(served)
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	for _, mode := range []string{"", "project", "gtd"} {
		for _, folded := range []bool{false, true} {
			a, _ := liveApp()
			a.client = api.NewClient(srv.URL)
			now := time.Now().UTC().Format(time.RFC3339)
			a.threads = append(a.threads, api.Thread{ID: "main", Title: "Morning plans", UpdatedAt: now})
			for _, title := range []string{"修复登录跳转", "周报草稿", "京都行程"} {
				a.threads = append(a.threads, api.Thread{ID: title, Title: title, UpdatedAt: now})
			}
			served = a.threads
			a.sidebarMode = mode
			a.sidebarShown = true
			a.sb.pers = sbPersonal{id: "main", asked: true}
			a.settingsTree = map[string]any{"general": map[string]any{"theme": "dark"}, "ui": map[string]any{sbBotsUIKey: map[string]any{"bots": !folded}}}
			a.themeSetting = "dark"
			a.bots.loaded = true
			a.bots.bots = []api.BotProfile{{ID: "b0", Name: "Alma", IsDefault: true, Enabled: true}}
			for _, n := range []string{"写作", "翻译", "代码审查", "日程", "研究", "设计", "运维", "财务"} {
				a.bots.bots = append(a.bots.bots, api.BotProfile{ID: n, Name: n, Enabled: true})
			}
			a.bots.rooms = []api.BotRoom{{ThreadID: "r1", Title: "产品讨论"}, {ThreadID: "r2", Title: "周会"}}
			a.sbTouch()
			tt := ui.NewTester(a.View, 1100, 760)
			tt.SetScale(2)
			tt.SetDark(true)
			for i := 0; i < 40; i++ {
				tt.Advance(8 * time.Millisecond)
				tt.Frame()
			}
			if dir == "" {
				continue
			}
			var buf bytes.Buffer
			if err := png.Encode(&buf, tt.Image()); err != nil {
				t.Fatal(err)
			}
			name := mode
			if name == "" {
				name = "simple"
			}
			if folded {
				name += "-folded"
			}
			if err := os.WriteFile(filepath.Join(dir, "bots-"+name+".png"), buf.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}
