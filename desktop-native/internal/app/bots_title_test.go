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
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// A bot's own chat is titled by the bot's face and name: not by the
// thread's title, which the server may have written over, and without the
// project before it; there is nothing to rename there. A plain chat keeps
// its project, title and Rename. With $ALMA_BOT_SHOTS set the windows are
// written there as PNGs.
func TestBotChatTitledByFaceAndName(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/threads") {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	scene := func(dark, dm, sidebar bool) (*App, *ui.Tester) {
		a, ts := liveApp()
		a.client = api.NewClient(srv.URL)
		ws := "w1"
		a.threads[0].Title, a.threads[0].WorkspaceID = "Trip notes from Tuesday", &ws
		ts.data.Thread = a.threads[0]
		a.sb.workspaces = []api.Workspace{{ID: ws, Name: "sonic_build", Path: "/w/sonic_build"}}
		a.sb.wsAsked = true
		th := "light"
		if dark {
			th = "dark"
		}
		a.settingsTree = map[string]any{"general": map[string]any{"theme": th}, "ui": map[string]any{}}
		a.themeSetting = th
		a.sidebarShown = sidebar
		a.bots.loaded = true
		av, id := "f:shield:calm", a.threads[0].ID
		bot := api.BotProfile{ID: "b1", Name: "Field Editor", Slug: "field-editor", Enabled: true, Avatar: &av, Color: "#52647a"}
		if dm {
			bot.DmThreadID = &id
		}
		a.bots.bots = []api.BotProfile{bot}
		a.sbTouch()
		tt := ui.NewTester(a.View, 1100, 700)
		tt.SetScale(2)
		tt.SetDark(dark)
		for i := 0; i < 8; i++ {
			tt.Advance(300e6)
			tt.Frame()
		}
		return a, tt
	}
	// inBar reports whether text shows in the title row.
	inBar := func(tt *ui.Tester, text string) bool {
		for _, r := range tt.FindAll(text) {
			if r.Y < 44 && r.W > 0 {
				return true
			}
		}
		return false
	}
	for _, sidebar := range []bool{true, false} {
		for _, dark := range []bool{false, true} {
			_, tt := scene(dark, true, sidebar)
			if !inBar(tt, "Field Editor") {
				t.Errorf("sidebar %v: the bot's name is not the title", sidebar)
			}
			for _, gone := range []string{"Trip notes from Tuesday", "sonic_build"} {
				if inBar(tt, gone) {
					t.Errorf("sidebar %v: %q is in the bot chat's title row", sidebar, gone)
				}
			}
			if dir := os.Getenv("ALMA_BOT_SHOTS"); dir != "" {
				name := "bot-title"
				if !sidebar {
					name += "-collapsed"
				}
				if dark {
					name += "-dark"
				}
				var buf bytes.Buffer
				if err := png.Encode(&buf, tt.Image()); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, name+".png"), buf.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
	}

	for _, dm := range []bool{true, false} {
		a, tt := scene(false, dm, true)
		if !dm && !(inBar(tt, "Trip notes from Tuesday") && inBar(tt, "sonic_build")) {
			t.Error("a plain chat lost its title or its project")
		}
		a.sbOpenMenu(a.current, 300, 60)
		tt.Frame()
		tt.Frame()
		for _, label := range []string{"Rename", "Regenerate title"} {
			if got := len(tt.FindAll(label)) > 0; got == dm {
				t.Errorf("bot chat %v: %q in the menu is %v", dm, label, got)
			}
		}
	}
}

func TestDefaultBotTitleFollowsRename(t *testing.T) {
	inBar := func(tt *ui.Tester, text string) bool {
		for _, r := range tt.FindAll(text) {
			if r.Y < 44 && r.W > 0 {
				return true
			}
		}
		return false
	}
	pump := func(tt *ui.Tester, ch chan func(), done func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			drained := true
			for drained {
				select {
				case fn := <-ch:
					fn()
				default:
					drained = false
				}
			}
			tt.Advance(100 * time.Millisecond)
			tt.Frame()
			if done == nil || done() {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("timed out waiting for async bot refresh")
	}

	newHarness := func(t *testing.T, threadTitle string, withPersID, quickChat, sidebar bool) (*App, *ui.Tester, chan func(), *sync.Mutex, *[]api.BotProfile, *bool, chan struct{}) {
		t.Helper()
		var mu sync.Mutex
		bots := []api.BotProfile{}
		holdList := false
		release := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/api/bots":
				mu.Lock()
				hold := holdList
				snap := append([]api.BotProfile(nil), bots...)
				mu.Unlock()
				if hold {
					select {
					case <-release:
					case <-time.After(5 * time.Second):
					}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"bots": snap, "proposals": []any{}})
			case r.Method == http.MethodPut && r.URL.Path == "/api/bots/alma":
				var patch map[string]any
				_ = json.NewDecoder(r.Body).Decode(&patch)
				mu.Lock()
				if n, ok := patch["name"].(string); ok {
					bots[0].Name = n
				}
				out := bots[0]
				mu.Unlock()
				_ = json.NewEncoder(w).Encode(out)
			case r.URL.Path == "/api/rooms":
				_, _ = w.Write([]byte(`{"rooms":[]}`))
			case r.URL.Path == "/api/bots/templates":
				_, _ = w.Write([]byte(`{"templates":[]}`))
			case r.URL.Path == "/api/groups/targets":
				_, _ = w.Write([]byte(`{"targets":[],"memberships":[],"bindings":[]}`))
			case strings.HasSuffix(r.URL.Path, "/threads"):
				_, _ = w.Write([]byte(`[]`))
			default:
				_, _ = w.Write([]byte(`{}`))
			}
		}))
		t.Cleanup(srv.Close)

		a, ts := liveApp()
		t.Cleanup(a.Close)
		ch := make(chan func(), 64)
		a.post = func(fn func()) { ch <- fn }
		a.client = api.NewClient(srv.URL)
		ws := "w1"
		a.threads[0].Title, a.threads[0].WorkspaceID = threadTitle, &ws
		ts.data.Thread = a.threads[0]
		a.sb.workspaces = []api.Workspace{{ID: ws, Name: "sonic_build", Path: "/w/sonic_build"}}
		a.sb.wsAsked = true
		a.settingsTree = map[string]any{"general": map[string]any{"theme": "light"}, "ui": map[string]any{}}
		a.themeSetting = "light"
		a.sidebarShown = sidebar
		a.qw.quick = quickChat
		dmID := a.threads[0].ID
		if withPersID {
			a.sb.pers = sbPersonal{id: dmID, asked: true}
		}
		mu.Lock()
		bots = []api.BotProfile{{
			ID:         "alma",
			Slug:       "alma",
			Name:       "Alma",
			Color:      "#d97757",
			IsDefault:  true,
			Enabled:    true,
			DmThreadID: &dmID,
		}}
		mu.Unlock()
		a.bots.loaded = true
		a.bots.bots = append([]api.BotProfile(nil), bots...)
		a.sbTouch()
		tt := ui.NewTester(a.View, 1100, 700)
		for i := 0; i < 8; i++ {
			tt.Advance(100 * time.Millisecond)
			tt.Frame()
		}
		return a, tt, ch, &mu, &bots, &holdList, release
	}

	for _, tc := range []struct {
		name        string
		threadTitle string
		withPersID  bool
		quickChat   bool
		sidebar     bool
	}{
		{"pers_sidebar_title_alma", "Alma", true, false, true},
		{"pers_collapsed_title_alma", "Alma", true, false, false},
		{"pers_sidebar_title_topic", "Morning plans", true, false, true},
		{"pers_sidebar_title_empty", "", true, false, true},
		{"dm_only_sidebar_title_alma", "Alma", false, false, true},
		{"dm_only_sidebar_title_empty", "", false, false, true},
		{"quick_chat_title_center", "Alma", true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, tt, ch, mu, bots, _, _ := newHarness(t, tc.threadTitle, tc.withPersID, tc.quickChat, tc.sidebar)
			dmID := a.threads[0].ID
			if !inBar(tt, "Alma") {
				t.Fatalf("before rename: expected Alma in title bar, got %q", tt.Texts())
			}
			mu.Lock()
			(*bots)[0].Name = "Dream"
			mu.Unlock()
			a.handleEvent(api.Event{Type: "bot_state_changed"})
			pump(tt, ch, func() bool {
				return !a.bots.loading && !a.bots.dirty && a.botByID("alma") != nil && a.botByID("alma").Name == "Dream"
			})
			for i := 0; i < 4; i++ {
				tt.Advance(100 * time.Millisecond)
				tt.Frame()
			}
			if !inBar(tt, "Dream") {
				t.Errorf("after rename: Dream is not in the title bar; texts=%q", tt.Texts())
			}
			for _, stale := range []string{"Alma", "Morning plans", "sonic_build"} {
				if inBar(tt, stale) {
					t.Errorf("after rename: stale %q still in the title bar", stale)
				}
			}
			if got := a.threadName(&a.threads[0]); got != "Dream" {
				t.Errorf("threadName = %q, want Dream", got)
			}
			if got := a.persTitle(dmID, "Alma"); got != "Dream" {
				t.Errorf("persTitle = %q, want Dream", got)
			}
			if got := a.ux22WindowTitle(); got != "Dream" {
				t.Errorf("ux22WindowTitle = %q, want Dream", got)
			}
			if !tc.withPersID {
				a.sbOpenMenu(dmID, 300, 60)
				tt.Frame()
				tt.Frame()
				if len(tt.FindAll("Rename")) > 0 {
					t.Errorf("default bot DM menu should not offer Rename")
				}
				tt.Key(0, ui.KeyEscape)
				tt.Frame()
				tt.Key(0, ui.KeyF2)
				tt.Frame()
				if a.renaming != "" {
					t.Errorf("F2 on default bot DM started renaming %q", a.renaming)
				}
			}
		})
	}

	t.Run("in_app_save_updates_immediately_over_slow_list", func(t *testing.T) {
		a, tt, ch, mu, _, holdList, release := newHarness(t, "Alma", true, false, true)
		defer close(release)
		mu.Lock()
		*holdList = true
		mu.Unlock()
		st := pageState[botsSettingsState](&a.sw, "bots")
		st.selectedBotID, st.loadedBotID = "alma", "alma"
		st.fill(botEditOf(a.botByID("alma")))
		st.editName = "Dream"
		a.botsSaveProfile(st, "alma")
		pump(tt, ch, func() bool { return !st.busy })
		for i := 0; i < 4; i++ {
			tt.Advance(100 * time.Millisecond)
			tt.Frame()
		}
		if !inBar(tt, "Dream") || inBar(tt, "Alma") {
			t.Errorf("expected immediate Dream in title bar while list fetch is held; texts=%q", tt.Texts())
		}
	})

	t.Run("blank_name_falls_back_to_alma", func(t *testing.T) {
		a, tt, ch, mu, bots, _, _ := newHarness(t, "Morning plans", true, false, true)
		mu.Lock()
		(*bots)[0].Name = "   "
		mu.Unlock()
		a.handleEvent(api.Event{Type: "bot_state_changed"})
		pump(tt, ch, func() bool {
			return !a.bots.loading && !a.bots.dirty && a.botByID("alma") != nil && a.botByID("alma").Name == "   "
		})
		for i := 0; i < 4; i++ {
			tt.Advance(100 * time.Millisecond)
			tt.Frame()
		}
		if !inBar(tt, "Alma") {
			t.Errorf("expected Alma fallback for blank default bot name; texts=%q", tt.Texts())
		}
	})

	t.Run("custom_bot_title_follows_rename", func(t *testing.T) {
		var mu sync.Mutex
		av := "f:shield:calm"
		bots := []api.BotProfile{{ID: "b1", Name: "Field Editor", Slug: "field-editor", Enabled: true, Avatar: &av, Color: "#52647a"}}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api/bots":
				mu.Lock()
				snap := append([]api.BotProfile(nil), bots...)
				mu.Unlock()
				_ = json.NewEncoder(w).Encode(map[string]any{"bots": snap, "proposals": []any{}})
			case "/api/rooms":
				_, _ = w.Write([]byte(`{"rooms":[]}`))
			case "/api/bots/templates":
				_, _ = w.Write([]byte(`{"templates":[]}`))
			case "/api/groups/targets":
				_, _ = w.Write([]byte(`{"targets":[],"memberships":[],"bindings":[]}`))
			default:
				_, _ = w.Write([]byte(`{}`))
			}
		}))
		t.Cleanup(srv.Close)

		a, ts := liveApp()
		t.Cleanup(a.Close)
		ch := make(chan func(), 64)
		a.post = func(fn func()) { ch <- fn }
		a.client = api.NewClient(srv.URL)
		ws := "w1"
		a.threads[0].Title, a.threads[0].WorkspaceID = "Trip notes from Tuesday", &ws
		ts.data.Thread = a.threads[0]
		a.sb.workspaces = []api.Workspace{{ID: ws, Name: "sonic_build", Path: "/w/sonic_build"}}
		a.sb.wsAsked = true
		a.sidebarShown = true
		dmID := a.threads[0].ID
		mu.Lock()
		bots[0].DmThreadID = &dmID
		mu.Unlock()
		a.bots.loaded = true
		a.bots.bots = append([]api.BotProfile(nil), bots...)
		a.sbTouch()
		tt := ui.NewTester(a.View, 1100, 700)
		for i := 0; i < 6; i++ {
			tt.Advance(100 * time.Millisecond)
			tt.Frame()
		}
		if !inBar(tt, "Field Editor") {
			t.Fatalf("before rename: expected Field Editor in title bar; texts=%q", tt.Texts())
		}
		mu.Lock()
		bots[0].Name = "Desk Editor"
		mu.Unlock()
		a.handleEvent(api.Event{Type: "bot_state_changed"})
		pump(tt, ch, func() bool {
			return !a.bots.loading && !a.bots.dirty && a.botByID("b1") != nil && a.botByID("b1").Name == "Desk Editor"
		})
		for i := 0; i < 4; i++ {
			tt.Advance(100 * time.Millisecond)
			tt.Frame()
		}
		if !inBar(tt, "Desk Editor") {
			t.Errorf("after rename: Desk Editor is not in the title bar; texts=%q", tt.Texts())
		}
		for _, stale := range []string{"Field Editor", "Trip notes from Tuesday", "sonic_build"} {
			if inBar(tt, stale) {
				t.Errorf("after rename: stale %q still in the title bar", stale)
			}
		}
		tt.Key(0, ui.KeyF2)
		tt.Frame()
		if a.renaming != "" {
			t.Errorf("F2 on custom bot DM started renaming %q", a.renaming)
		}
	})

	t.Run("split_brain_after_main_thread_switch", func(t *testing.T) {
		a, _ := liveApp()
		t.Cleanup(a.Close)
		oldMain, newMain := "oldMain", "newMain"
		a.threads = []api.Thread{
			{ID: oldMain, Title: "Previous main"},
			{ID: newMain, Title: "New main"},
		}
		a.sb.pers = sbPersonal{id: newMain, asked: true}
		a.bots.loaded = true
		a.bots.bots = []api.BotProfile{{
			ID:         "alma",
			Slug:       "alma",
			Name:       "Dream",
			IsDefault:  true,
			Enabled:    true,
			DmThreadID: &oldMain,
		}}
		if name, ok := a.persTitled(oldMain); ok || name != "" {
			t.Errorf("persTitled(oldMain) = (%q, %v), want (\"\", false)", name, ok)
		}
		if name, ok := a.persTitled(newMain); !ok || name != "Dream" {
			t.Errorf("persTitled(newMain) = (%q, %v), want (\"Dream\", true)", name, ok)
		}
		// Enabled=false still resolves the default bot's display name.
		a.bots.bots[0].Enabled = false
		if name, ok := a.persTitled(newMain); !ok || name != "Dream" {
			t.Errorf("persTitled(newMain) with Enabled=false = (%q, %v), want (\"Dream\", true)", name, ok)
		}
		// Startup fallback applies only while /api/personal has not resolved.
		a.sb.pers = sbPersonal{id: "", none: false}
		if name, ok := a.persTitled(oldMain); !ok || name != "Dream" {
			t.Errorf("startup persTitled(oldMain) = (%q, %v), want (\"Dream\", true)", name, ok)
		}
		a.sb.pers.none = true
		if name, ok := a.persTitled(oldMain); ok || name != "" {
			t.Errorf("persTitled(oldMain) with pers.none=true = (%q, %v), want (\"\", false)", name, ok)
		}
	})

	t.Run("split_dock_and_pip_surfaces_follow_rename", func(t *testing.T) {
		a, _ := liveApp()
		t.Cleanup(a.Close)
		mainID, customID, otherID := "main", "custom", "other"
		a.threads = []api.Thread{
			{ID: otherID, Title: "Other"},
			{ID: mainID, Title: "Morning plans"},
			{ID: customID, Title: "Trip notes"},
		}
		a.current = otherID
		a.sb.pers = sbPersonal{id: mainID, asked: true}
		a.bots.loaded = true
		a.bots.bots = []api.BotProfile{
			{ID: "alma", Slug: "alma", Name: "Alma", IsDefault: true, Enabled: true, DmThreadID: &mainID},
			{ID: "b1", Slug: "field-editor", Name: "Field Editor", Enabled: true, DmThreadID: &customID},
		}
		a.cvs.loaded = true
		a.cvs.trees = []*cvSplitBranch{{
			axis:     "row",
			children: []cvSplitNode{{id: otherID}, {id: mainID}, {id: customID}},
			ratios:   []float64{1.0 / 3, 1.0 / 3, 1.0 / 3},
		}}
		a.sbTouch()

		if got, _, ok := a.cvSplitPartners(otherID); !ok || got != "Alma · Field Editor" {
			t.Fatalf("before rename: cvSplitPartners = (%q, %v), want \"Alma · Field Editor\"", got, ok)
		}
		if got := a.artAgentThreadTitle(mainID); got != "Alma" {
			t.Fatalf("before rename: artAgentThreadTitle = %q, want Alma", got)
		}
		if got := a.c4PipLabel(mainID); got != "Alma" {
			t.Fatalf("before rename: c4PipLabel = %q, want Alma", got)
		}

		// Rename both bots via botPut (bumps sb.ver without changing cvs.ver or len(threads)).
		a.botPut(&api.BotProfile{ID: "alma", Slug: "alma", Name: "Dream", IsDefault: true, Enabled: true, DmThreadID: &mainID})
		a.botPut(&api.BotProfile{ID: "b1", Slug: "field-editor", Name: "Desk Editor", Enabled: true, DmThreadID: &customID})

		if got, _, ok := a.cvSplitPartners(otherID); !ok || got != "Dream · Desk Editor" {
			t.Errorf("after rename: cvSplitPartners = (%q, %v), want \"Dream · Desk Editor\"", got, ok)
		}
		if got := a.artAgentThreadTitle(mainID); got != "Dream" {
			t.Errorf("after rename: artAgentThreadTitle = %q, want Dream", got)
		}
		if got := a.c4PipLabel(mainID); got != "Dream" {
			t.Errorf("after rename: c4PipLabel = %q, want Dream", got)
		}
		p := theme.Light()
		for id, want := range map[string]string{mainID: "Dream", customID: "Desk Editor"} {
			tt := ui.NewTester(func(c *ui.Context) {
				a.cvSplitLeaf(c, p, id, false, false, func(*threadState) {})
			}, 400, 120)
			tt.Frame()
			if !tt.HasText(want) {
				t.Errorf("after rename: secondary pane %s missing %q; texts=%q", id, want, tt.Texts())
			}
		}
	})
}
