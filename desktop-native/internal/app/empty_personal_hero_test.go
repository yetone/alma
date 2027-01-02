package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Alma's main conversation, opened from her sidebar card while it is still
// an empty New Chat, shows the new-chat hero instead of a blank pane; once
// it has a message, or while Today is open, the hero stays away (#1428).
func TestEmptyPersonalMainShowsHero(t *testing.T) {
	hero := i18n.T("main.heroTitle", "Where shall we begin?")
	render := func(a *App) bool {
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Fill().Children(func() { a.main(c, theme.Light()) })
		}, 1200, 800)
		for i := 0; i < 3; i++ {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
		_, ok := tt.Find(hero)
		return ok
	}
	setup := func() (*App, *threadState) {
		a, ts := liveApp()
		a.client = api.NewClient("http://127.0.0.1:1")
		a.sb.pers.id = "t1"
		return a, ts
	}

	a, _ := setup()
	if !render(a) {
		t.Fatal("an empty main conversation should show the new-chat hero")
	}

	a, ts := setup()
	ts.data.Messages = []api.Message{mustMsg("u1", "user", "hi", 0)}
	if render(a) {
		t.Fatal("a main conversation with messages should not show the hero")
	}

	a, _ = setup()
	a.td.on = true
	if render(a) {
		t.Fatal("Today should keep its own page")
	}

	a, _ = setup()
	a.sb.pers.id = "other"
	if render(a) {
		t.Fatal("an ordinary empty thread is not the main conversation")
	}

	a, ts = setup()
	ts.data = nil
	if render(a) {
		t.Fatal("a main conversation still loading should not show the hero")
	}
}
