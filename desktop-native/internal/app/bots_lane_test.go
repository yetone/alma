package app

import (
	"encoding/json"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// A room member's lane is a route of its own: its banner names the bot and
// the room, leads back to the room, and the route stays alive for Back.
func TestBotLaneRouteAndBanner(t *testing.T) {
	fxWithLang(t, "en")
	a := New()
	t.Cleanup(a.Close)
	a.botsEnsureMaps()
	a.bots.rooms = []api.BotRoom{{
		ThreadID: "room1",
		Title:    "Launch",
		Mode:     "group",
		Members: []api.BotRoomMember{
			{BotID: "dev", Slug: "dev", Name: "Developer", Color: "#60a5fa", Role: "member", Enabled: true, LaneThreadID: "lane1"},
		},
	}}
	a.openBotLane("lane1", "room1", "dev", "Developer", "Launch")
	if a.current != "lane1" {
		t.Fatalf("openBotLane entered %q, want lane1", a.current)
	}
	if !a.routeAlive("lane1") {
		t.Error("a room lane route is not alive")
	}
	if a.botIMThread("lane1") {
		t.Error("a room lane must use the normal chat view")
	}
	ref, ok := a.botLaneFor("lane1")
	if !ok || ref.RoomID != "room1" || ref.BotID != "dev" || ref.BotName != "Developer" || ref.RoomTitle != "Launch" {
		t.Fatalf("botLaneFor = %+v, %v", ref, ok)
	}

	p := theme.Light()
	ts := &threadState{id: "lane1"}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Grow(1).Background(p.Background).Children(func() {
			a.botLaneBanner(c, p, ts)
		})
	}, 600, 160)
	tt.SetScale(2)
	tt.Frame()
	if want := i18n.T("bots.lane.title", "Room lane · {{bot}} · {{room}}", "bot", "Developer", "room", "Launch"); !tt.HasText(want) {
		t.Errorf("lane banner missing %q: %q", want, tt.Texts())
	}
	back := i18n.T("bots.lane.backToRoom", "← Back to room")
	var r ui.Rect
	for _, rr := range tt.FindAll(back) {
		if rr.W > 0 {
			r = rr
			break
		}
	}
	if r.W == 0 {
		t.Fatalf("no back button %q: %q", back, tt.Texts())
	}
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
	if a.current != "room1" {
		t.Errorf("back opened %q, want room1", a.current)
	}
	if n := len(a.navBack); n > 0 && a.navBack[n-1] == "lane1" {
		t.Errorf("back left the lane on the history stack: %v", a.navBack)
	}
}

// A lane page takes its generating state from its bot thinking in the room,
// since lane frames stay hidden server-side (postmortem 450).
func TestBotLaneGeneratingFromRoom(t *testing.T) {
	a := New()
	t.Cleanup(a.Close)
	a.botsEnsureMaps()
	a.bots.rooms = []api.BotRoom{{
		ThreadID: "room1",
		Title:    "Launch",
		Members:  []api.BotRoomMember{{BotID: "dev", Name: "Developer", Enabled: true, LaneThreadID: "lane1"}},
	}}
	ts := a.state("lane1")
	ts.data = &api.ThreadWithMessages{Thread: api.Thread{ID: "lane1"}}
	if a.threadGenerating(ts) {
		t.Fatal("lane generating with no room member thinking")
	}
	a.bots.rooms[0].Runtime.ThinkingBotIDs = []string{"dev"}
	if !a.threadGenerating(ts) {
		t.Fatal("lane not generating while its bot thinks in the room")
	}
	a.bots.rooms[0].Runtime.ThinkingBotIDs = nil
	if a.threadGenerating(ts) {
		t.Fatal("lane generating after the room stopped")
	}
	ts.data.IsGenerating = true
	if !a.threadGenerating(ts) {
		t.Fatal("lane did not fall back to the last fetch's IsGenerating")
	}
}

// A room state change while a member's lane is open schedules its reread, and
// removes the deleted lane back to its room.
func TestBotLaneRoomEventAndDelete(t *testing.T) {
	a := New()
	t.Cleanup(a.Close)
	a.botsEnsureMaps()
	a.bots.rooms = []api.BotRoom{{
		ThreadID: "room1",
		Title:    "Launch",
		Members:  []api.BotRoomMember{{BotID: "dev", Name: "Developer", Enabled: true, LaneThreadID: "lane1"}},
	}}
	a.threads = append(a.threads, api.Thread{ID: "room1", Title: "Launch"})
	a.openBotLane("lane1", "room1", "dev", "Developer", "Launch")
	a.botsOnEvent(api.Event{Type: "room_state_changed", Data: json.RawMessage(`{"threadId":"room1","thinkingBotIds":["dev"]}`)})
	if a.bots.laneReload["lane1"] == nil {
		t.Fatal("room_state_changed did not schedule the open lane's reread")
	}
	if got := a.botRoomThinking(a.botRoomFor("room1")); len(got) != 1 || got[0] != "dev" {
		t.Fatalf("room thinking = %v, want [dev]", got)
	}
	if timer := a.bots.laneReload["lane1"]; timer != nil {
		timer.Stop()
		delete(a.bots.laneReload, "lane1")
	}
	a.removeThread("lane1")
	if a.current != "room1" {
		t.Errorf("deleting the open lane left %q, want room1", a.current)
	}
	if _, ok := a.bots.lanes["lane1"]; ok {
		t.Error("the deleted lane stayed remembered")
	}
	if got := a.bots.rooms[0].Members[0].LaneThreadID; got != "" {
		t.Errorf("the room member still points at deleted lane %q", got)
	}
}

// The lane's metadata.botLane alone identifies the route even before the
// room list carries the member's lane id.
func TestBotLaneFromMetadata(t *testing.T) {
	a := New()
	t.Cleanup(a.Close)
	a.botsEnsureMaps()
	ts := a.state("lane2")
	ts.data = &api.ThreadWithMessages{Thread: api.Thread{
		ID:       "lane2",
		Metadata: json.RawMessage(`{"teamChannel":true,"botLane":{"botId":"dev","roomThreadId":"room1"}}`),
	}}
	a.bots.rooms = []api.BotRoom{{
		ThreadID: "room1",
		Title:    "Launch",
		Members:  []api.BotRoomMember{{BotID: "dev", Name: "Developer", Enabled: true}},
	}}
	if !a.isBotLane("lane2") || !a.routeAlive("lane2") {
		t.Fatal("a lane read from metadata is not a live route")
	}
	ref, ok := a.botLaneFor("lane2")
	if !ok || ref.RoomID != "room1" || ref.BotID != "dev" || ref.BotName != "Developer" || ref.RoomTitle != "Launch" {
		t.Fatalf("botLaneFor = %+v, %v", ref, ok)
	}
	if a.isBotLane("ordinary") || a.routeAlive("ordinary") {
		t.Fatal("an ordinary unknown thread is not a lane route")
	}
}
