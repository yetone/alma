package app

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
)

// The daily reminder says how much waits and opens the inbox. With nothing
// waiting it says nothing.
func TestInboxDaily(t *testing.T) {
	chime, speak, use := qwNtChime, qwNtSpeak, hdnUseSystem
	qwNtChime, qwNtSpeak = func() {}, func(*App, string) {}
	hdnUseSystem = func() bool { return false }
	qwNt = qwNtManager{}
	t.Cleanup(func() {
		qwNtChime, qwNtSpeak, hdnUseSystem = chime, speak, use
		qwNt = qwNtManager{}
	})
	g := newIbxRig(t)
	due := func() {
		g.a.ibxOnEvent(api.Event{Type: "inbox_reminder", Data: json.RawMessage(`{"decide":9,"review":9}`)})
		if !g.a.ibx.daily {
			t.Fatal("does not read the list first")
		}
		g.until("the list", func() bool { return !g.a.ibx.daily })
	}

	due()
	top := qwNtTop()
	if top == nil || !top.n.Sticky || top.n.Title != "Inbox" || top.n.Message != "3 waiting for you · 3 to read" {
		t.Fatalf("the card: %+v", top)
	}
	desk := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Fill().Background(ui.Hex("#c9ced6")).Children(func() { g.a.qwNtPanelView(c) })
	}, 400, 140)
	desk.Advance(2 * time.Second)
	botIMShot(t, desk, "inbox-daily-card.png")
	top.n.OnClick()
	g.settle()
	if g.a.cvRoute() != ibxRoute {
		t.Fatalf("the card opens %q", g.a.cvRoute())
	}
	if g.a.qwNtDismissRoute(ibxRoute); qwNtTop() != nil { // what qwNtRouteSync does in a window
		t.Fatal("the card outlives a look at the inbox")
	}

	g.a.navigate("here")
	g.settle()
	g.items = nil
	g.rev++
	due()
	if top := qwNtTop(); top != nil {
		t.Fatalf("speaks of an empty inbox: %q", top.n.Message)
	}

	if got := ibxDailyWords(0, 1); got != "1 to read" {
		t.Errorf("only reading: %q", got)
	}
	if got := ibxDailyWords(2, 0); got != "2 waiting for you" {
		t.Errorf("only decisions: %q", got)
	}
}

// The setting is off until a time is picked.
func TestInboxDailyRow(t *testing.T) {
	sAdvOpen = map[string]bool{}
	t.Cleanup(func() { sAdvOpen = map[string]bool{} })
	sh := newSettingsHarness(t, "general", 740)
	sh.a.client = api.NewClient("http://127.0.0.1:1")
	sh.frames(20)
	for _, h := range sh.a.settingsSearch("daily inbox") {
		if h.anchor == ibxDailyAnchor {
			sh.a.settingsJump(h)
			break
		}
	}
	sh.frames(300)
	row, ok := sh.tt.Find("Daily inbox reminder")
	if !ok {
		t.Fatalf("no row: %v", sh.tt.Texts())
	}
	pick := func(text string) {
		t.Helper()
		for _, r := range sh.tt.FindAll(text) {
			if text != "Off" || r.Y > row.Y-12 && r.Y < row.Y+12 {
				sh.tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
				sh.frames(30)
				return
			}
		}
		t.Fatalf("no %q: %v", text, sh.tt.Texts())
	}
	botIMShot(t, sh.tt, "inbox-daily-row.png")
	pick("Off")
	botIMShot(t, sh.tt, "inbox-daily-times.png")
	pick("03:00")
	if got := sh.a.sw.str(ibxDailyPath); got != "03:00" {
		t.Fatalf("set to %q", got)
	}
	botIMShot(t, sh.tt, "inbox-daily-on.png")
}
