package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

func TestCmpNewCommand(t *testing.T) {
	for in, want := range map[string]string{
		"/new": "", " /NEW ": "", "/new plan the trip": "plan the trip", "/new\nplan": "plan",
	} {
		if rest, ok := cmpNewCommand(in); !ok || rest != want {
			t.Errorf("%q = %q %v, want %q", in, rest, ok, want)
		}
	}
	for _, in := range []string{"", "/", "/ne", "/news", "/new-page", "say /new", "new"} {
		if _, ok := cmpNewCommand(in); ok {
			t.Errorf("%q is taken for /new", in)
		}
	}
}

// A bot starts over from its chat with /new and from its menu's New chat;
// the chats before are under Past chats there (Discord: stir98).
func TestBotStartsOver(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)
	now := time.Now().UTC().Format(time.RFC3339)
	botDm := func(id string) json.RawMessage {
		return json.RawMessage(`{"gtdStatus":"archived","botDm":{"botId":"` + id + `"}}`)
	}
	dm := "dm1"
	bots := []api.BotProfile{{ID: "b1", Slug: "writer", Name: "Writer bot", Enabled: true, DmThreadID: &dm}}
	served := []api.Thread{
		{ID: "dm1", Title: "Writer bot", UpdatedAt: now, Metadata: json.RawMessage(`{"botDm":{"botId":"b1"}}`)},
		{ID: "old1", Title: "Writer bot · the spring essay", UpdatedAt: "2026-12-01T00:00:00Z", Metadata: botDm("b1")},
		{ID: "old2", Title: "Trip notes", UpdatedAt: "2026-12-09T00:00:00Z", Metadata: botDm("b1")},
		{ID: "other", Title: "Another bot's", UpdatedAt: now, Metadata: botDm("b2")},
	}
	asked := make(chan string, 4)
	var made atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/dm/new"):
			made.Store(true)
			asked <- r.Method + " " + r.URL.Path
			_, _ = w.Write([]byte(`{"threadId":"dm2","created":true,"previousThreadId":"dm1"}`))
		case strings.HasSuffix(r.URL.Path, "/api/bots"):
			b, id := bots[0], "dm1"
			if made.Load() {
				id = "dm2"
			}
			b.DmThreadID = &id
			_ = json.NewEncoder(w).Encode(map[string]any{"bots": []api.BotProfile{b}})
		case strings.HasSuffix(r.URL.Path, "/threads"):
			_ = json.NewEncoder(w).Encode(served)
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	a, _ := liveApp()
	a.client, a.socket = api.NewClient(srv.URL), &api.Socket{}
	a.settingsTree = map[string]any{"ui": map[string]any{}}
	a.threads = append(a.threads, served...)
	a.sidebarShown = true
	a.bots.loaded, a.bots.bots = true, slices.Clone(bots)
	a.sbTouch()
	tt := ui.NewTester(a.View, 1200, 800)
	settle := func(done func() bool) {
		t.Helper()
		for i := 0; i < 200 && !done(); i++ {
			time.Sleep(10 * time.Millisecond)
			tt.Frame()
		}
		if !done() {
			t.Fatal("nothing happened")
		}
	}
	for i := 0; i < 3; i++ {
		tt.Frame()
	}

	if err := tt.RightClick("Writer bot"); err != nil {
		t.Fatal(err)
	}
	menu := strings.Join(tt.Menu(), "|")
	for _, want := range []string{"New chat", "Past chats"} {
		if !strings.Contains(menu, want) {
			t.Fatalf("the bot's menu has no %q: %s", want, menu)
		}
	}
	past := a.botPastChats(&a.bots.bots[0])
	if len(past) != 2 || past[0].ThreadID != "old2" || past[1].ThreadID != "old1" {
		t.Fatalf("past chats %+v, want old2 then old1", past)
	}
	if err := tt.ChooseMenuItem("New chat"); err != nil {
		t.Fatal(err)
	}
	settle(func() bool { return a.current == "dm2" })
	if got := <-asked; got != "POST /api/bots/b1/dm/new" {
		t.Fatalf("asked %q", got)
	}
	if b := a.botDMFor("dm2"); b == nil || b.ID != "b1" {
		t.Fatal("the new chat is not the bot's yet")
	}

	// /new in the bot's chat, with what to start the next one with.
	settle(func() bool { return !a.bots.loading && !a.bots.dirty })
	if b := a.botDMFor("dm2"); b == nil || b.ID != "b1" {
		t.Fatal("the new chat is not the bot's after the list was read again")
	}
	made.Store(false)
	a.bots.bots[0].DmThreadID = &dm
	a.current = "dm1"
	if !a.cmpSubmit("dm1", "/new plan the trip") {
		t.Fatal("/new was not taken")
	}
	settle(func() bool { return a.current == "dm2" })
	if a.draft["dm2"] != "plan the trip" {
		t.Fatalf("draft %q", a.draft["dm2"])
	}
	if len(asked) != 1 {
		t.Fatalf("%d more asked, want 1", len(asked))
	}

	// Past bot DMs keep Bot IM identity, bot title, and never revive into
	// regular Session GTD inbox when a user submits in them.
	a.bots.bots[0].DmThreadID = ptr("dm2")
	if b := a.botDMFor("old1"); b == nil || b.ID != "b1" {
		t.Fatalf("past bot DM lost botDMFor identity: %+v", b)
	}
	if !a.botIMThread("old1") {
		t.Fatal("past bot DM lost Bot IM view")
	}
	if b := a.botTitled("old1"); b == nil || b.ID != "b1" {
		t.Fatalf("past bot DM lost botTitled identity: %+v", b)
	}
	if got := botTitleText(&a.bots.bots[0], a.threadByID("old1")); got != "Writer bot · the spring essay" {
		t.Fatalf("past bot DM title = %q", got)
	}
	if got := botTitleText(&a.bots.bots[0], &api.Thread{ID: "dm2", Title: "Something else"}); got != "Writer bot" {
		t.Fatalf("active bot DM title = %q", got)
	}
	a.ux38Revive("old1")
	a.ux38Unarchive("old1")
	if got := sbThreadMeta(a.threadByID("old1")).GtdStatus; got != "archived" {
		t.Fatalf("past bot DM gtdStatus mutated to %q, want archived", got)
	}
}
