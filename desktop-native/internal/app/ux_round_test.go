package app

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// Cmd/Ctrl+Shift+I opens the inbox from anywhere and goes back to the chat it
// was pressed in (GitHub: #1668, zzong12).
func TestInboxShortcut(t *testing.T) {
	g := newIbxRig(t)
	g.settle()
	// Nothing posted is run between the presses: the rig's server knows no
	// chats, and reading one again would send the window off it.
	press := func() { g.tt.Key(ui.Cmd|ui.Shift, ui.KeyI); g.tt.Frame() }
	press()
	if !g.a.ibxShown() {
		t.Fatalf("the key left the window on %q", g.a.cvRoute())
	}
	press()
	if g.a.ibxShown() || g.a.current != "here" {
		t.Fatalf("again: on %q", g.a.cvRoute())
	}
	press()
	if !g.a.ibxShown() {
		t.Fatal("a third press does not open it again")
	}
}

// Settings → Chat can keep Alma's avatar the size it is when her chat opens
// (GitHub: #1734, AndreiKopylov).
func TestSidebarPersonalKeepsItsSize(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)
	a, _ := liveApp()
	defer a.Close()
	a.settingsTree = map[string]any{"chat": map[string]any{"sidebarAlmaSteady": true}}
	now := time.Now().UTC().Format(time.RFC3339)
	a.threads = append(a.threads, api.Thread{ID: "main", Title: "Morning plans", UpdatedAt: now}, api.Thread{ID: "other", Title: "Trip to Kyoto", UpdatedAt: now})
	a.sidebarShown = true
	a.sb.pers = sbPersonal{id: "main", asked: true}
	a.current = "other"
	a.sbTouch()
	tt := ui.NewTester(a.View, 1100, 720)
	height := func() float32 {
		for range 50 {
			tt.Advance(8 * time.Millisecond)
			tt.Frame()
		}
		r, ok := tt.Find("Alma")
		if !ok {
			t.Fatal("no Alma card")
		}
		return r.H
	}
	rest := height()
	a.current = "main"
	if open := height(); open != rest {
		t.Fatalf("her card is %v tall with her chat open, %v at rest", open, rest)
	}
}

// Under All computers the default bot is in the Bots group like the others,
// and her chat is listed once (GitHub: #1717, GwenMaxineStacy).
func TestRcAllListsTheDefaultBot(t *testing.T) {
	r, k, tt, frames := rcAllWindow(t, 280)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{}`)) }))
	t.Cleanup(srv.Close)
	r.client = api.NewClient(srv.URL)
	for _, a := range []*App{r, k} {
		a.bots.loaded = true
	}
	main := r.threads[1].ID
	r.sb.pers = sbPersonal{id: main, asked: true}
	r.bots.bots = []api.BotProfile{
		{ID: "b0", Slug: "alma", Name: "Main bot", IsDefault: true, Enabled: true, DmThreadID: &main},
		{ID: "b1", Slug: "chef", Name: "Chef", Enabled: true},
	}
	r.sbTouch()
	frames(40)
	if tt.HasText("Main bot") {
		t.Fatalf("this computer alone: Alma is on her card and among the bots: %q", tt.Texts())
	}
	rcAllPick(t, tt, frames, hdsHostName(r.rcHost(herdr.LocalHostID)), "All computers")
	frames(20)
	fs := tt.FindAll("Main bot") // a row and its words are two finds
	if len(fs) == 0 || fs[len(fs)-1].Y-fs[0].Y > 20 {
		t.Fatalf("the default bot is listed at %v: %q", fs, tt.Texts())
	}
	if tt.HasText("Pick a mechanical keyboard") {
		t.Errorf("her chat is listed under the chats too: %q", tt.Texts())
	}
}
