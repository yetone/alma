package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

func TestBotDMSnapshotStatus(t *testing.T) {
	a, ts := botIMDMFixture(t)
	for i := 0; i < 20; i++ {
		id := "turn-" + itoa(i)
		ts.data.Messages = append(ts.data.Messages, botIMMsgAt(t, id, "assistant", time.Unix(0, 0), map[string]any{"type": "text", "text": id}))
	}
	a.handleEvent(api.Event{Type: "generating_snapshot", Data: []byte(`{"ids":["th_bot_dm_acts"]}`)})
	tt := botIMTester(t, a, ts, false, false, 420)
	tt.SetSize(390, 420)
	botIMPump(tt)
	label := i18n.T("bots.thinking", "{{name}} is thinking", "name", "Designer")
	botIMShot(t, tt, "status.png")
	r, ok := tt.Find(label)
	if !ok || r.Y < 290 || r.Y+r.H > 350 {
		t.Errorf("missing status above composer: %+v %v", r, ok)
	}
	a.botIMListState(ts.id).ScrollTo(1, ui.Start)
	botIMPump(tt)
	botIMShot(t, tt, "scrolled.png")
	if s, ok := tt.Find(label); !ok || s.Y != r.Y {
		t.Errorf("status moved: %+v", s)
	}
	a.handleEvent(api.Event{Type: "generating_snapshot", Data: []byte(`{"ids":[]}`)})
	botIMPump(tt)
	botIMShot(t, tt, "done.png")
	if tt.HasText(label) {
		t.Error("status after completion")
	}
}
