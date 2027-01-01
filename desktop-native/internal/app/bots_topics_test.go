package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// botTopicsApp is an app with a bot that has its main chat, two topics and
// one archived chat, and a chat of the person's own. The server's answers to
// POST /chats are topic ids from fresh on.
func botTopicsApp(t *testing.T) (*App, *ui.Tester, chan string) {
	t.Helper()
	prev := i18n.Language()
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage(prev) })
	now := time.Now().UTC().Format(time.RFC3339)
	meta := func(extra string) json.RawMessage {
		return json.RawMessage(`{` + extra + `"botDm":{"botId":"b1","slug":"writer"}}`)
	}
	dm, mine := "dm1", "main0"
	bots := []api.BotProfile{
		{ID: "b0", Slug: "alma", Name: "Alma", Enabled: true, IsDefault: true, DmThreadID: &mine},
		{ID: "b1", Slug: "writer", Name: "Writer bot", Enabled: true, DmThreadID: &dm},
	}
	served := []api.Thread{
		{ID: "dm1", Title: "Writer bot", UpdatedAt: now, Metadata: meta("")},
		{ID: "t1", Title: "The spring essay", UpdatedAt: now, Metadata: meta("")},
		{ID: "t2", Title: "Trip notes", UpdatedAt: now, Metadata: meta("")},
		{ID: "old", Title: "Long done", UpdatedAt: now, Metadata: meta(`"gtdStatus":"archived",`)},
		{ID: "own", Title: "My own chat", UpdatedAt: now},
		{ID: "almas", Title: "Alma elsewhere", UpdatedAt: now, Metadata: json.RawMessage(`{"botDm":{"botId":"b0"}}`)},
	}
	asked := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/chats"):
			body, _ := io.ReadAll(r.Body)
			asked <- r.Method + " " + r.URL.Path + " " + strings.TrimSpace(string(body))
			_, _ = w.Write([]byte(`{"threadId":"fresh1","created":true}`))
		case strings.HasSuffix(r.URL.Path, "/dm/new"):
			asked <- "main replaced"
			_, _ = w.Write([]byte(`{"threadId":"dm2","created":true}`))
		case strings.HasSuffix(r.URL.Path, "/api/bots"):
			_ = json.NewEncoder(w).Encode(map[string]any{"bots": bots})
		case strings.HasSuffix(r.URL.Path, "/threads"):
			_ = json.NewEncoder(w).Encode(served)
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)
	a, _ := liveApp()
	a.client, a.socket = api.NewClient(srv.URL), &api.Socket{}
	a.settingsTree = map[string]any{"ui": map[string]any{}}
	a.threads = slices.Clone(served)
	a.sidebarShown = true
	a.bots.loaded, a.bots.bots = true, slices.Clone(bots)
	a.sbTouch()
	tt := ui.NewTester(a.View, 1200, 800)
	for range 3 {
		tt.Frame()
	}
	return a, tt, asked
}

func botTopicsWait(t *testing.T, tt *ui.Tester, done func() bool) {
	t.Helper()
	for i := 0; i < 200 && !done(); i++ {
		time.Sleep(10 * time.Millisecond)
		tt.Frame()
	}
	if !done() {
		t.Fatal("nothing happened")
	}
}

// A bot has several chats open at once (X: @huangqiqiqiqiqi): they stand
// under its row, not in the chat list, and archived ones are its past chats.
func TestBotTopicsStandUnderTheBot(t *testing.T) {
	a, tt, _ := botTopicsApp(t)
	b := a.botByID("b1")
	if got := a.botTopicIDs(b); !slices.Equal(got, []string{"t1", "t2"}) {
		t.Fatalf("topics %v, want t1 and t2", got)
	}
	if got := a.botTopicIDs(a.botByID("b0")); len(got) != 0 {
		t.Fatalf("Alma has topics: %v", got)
	}
	var listed []string
	for _, i := range a.sbVisible() {
		listed = append(listed, a.threads[i].ID)
	}
	if slices.Contains(listed, "t1") || slices.Contains(listed, "t2") || slices.Contains(listed, "dm1") {
		t.Fatalf("the bot's chats are in the chat list too: %v", listed)
	}
	if !slices.Contains(listed, "own") || !slices.Contains(listed, "almas") {
		t.Fatalf("the person's own chats left the list: %v", listed)
	}
	if past := a.botPastChats(b); len(past) != 1 || past[0].ThreadID != "old" {
		t.Fatalf("past chats %+v, want the archived one alone", past)
	}
	if a.botTitled("dm1") == nil || a.botTitled("t1") != nil {
		t.Fatal("the main chat goes by the bot's name, a topic by its own title")
	}
	if got := a.botDMFor("t1"); got == nil || got.ID != "b1" {
		t.Fatal("a topic is not read as a chat with its bot")
	}
	name, _ := tt.Find("Writer bot")
	one, ok := tt.Find("The spring essay")
	if !ok || !tt.HasText("Trip notes") {
		t.Fatalf("the topics are not under the bot: %v", tt.Texts())
	}
	if one.Y <= name.Y {
		t.Fatalf("the topic stands at %v, the bot at %v", one, name)
	}

	// Opened, its title bar names the bot and the topic.
	if err := tt.Click("The spring essay"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.current != "t1" {
		t.Fatalf("opened %q", a.current)
	}
	if b := a.botTopicFor(a.current); b == nil || b.Name != "Writer bot" {
		t.Fatal("the open chat is not the bot's topic")
	}

	// Archived, it leaves the bot's row for its past chats.
	a.ux38Archive("t2")
	tt.Frame()
	if got := a.botTopicIDs(a.botByID("b1")); !slices.Equal(got, []string{"t1"}) {
		t.Fatalf("topics after archiving %v", got)
	}
	if past := a.botPastChats(a.botByID("b1")); len(past) != 2 {
		t.Fatalf("past chats after archiving %+v", past)
	}
}

// A bot that works on or answered a topic that is folded away shows it on
// its face.
func TestBotTopicsFoldedShowOnTheFace(t *testing.T) {
	a, tt, _ := botTopicsApp(t)
	b := a.botByID("b1")
	a.sbBotsSetOpen(sbBotTopicsKey("b1"), false)
	for range 40 {
		tt.Advance(20 * time.Millisecond)
	}
	if tt.HasText("Trip notes") {
		t.Fatal("the topics are still there after folding")
	}
	if !a.sbBotsOpen("bots") {
		t.Fatal("folding a bot's topics folded the bots")
	}
	if got := a.botMoodOf(b); got != botMoodIdle {
		t.Fatalf("mood %v at rest", got)
	}
	a.generating["t2"] = true
	if got := a.botMoodOf(b); got != botMoodThinking {
		t.Fatalf("mood %v while a topic is worked on", got)
	}
}

// New topic leaves the others open; /new in a topic puts a fresh one in its
// place and never touches the bot's main chat.
func TestBotNewTopic(t *testing.T) {
	a, tt, asked := botTopicsApp(t)
	if err := tt.RightClick("Writer bot"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("New topic"); err != nil {
		t.Fatal(err)
	}
	botTopicsWait(t, tt, func() bool { return a.current == "fresh1" })
	if got := <-asked; got != "POST /api/bots/b1/chats {}" {
		t.Fatalf("asked %q", got)
	}
	// Read as the bot's chat before the list has it.
	if b := a.botDMFor("fresh1"); b == nil || b.ID != "b1" {
		t.Fatal("the new topic is not the bot's yet")
	}

	botTopicsWait(t, tt, func() bool { return !a.bots.newChat })
	a.current = "t1"
	if !a.cmpSubmit("t1", "/new plan the trip") {
		t.Fatal("/new was not taken")
	}
	botTopicsWait(t, tt, func() bool { return a.current == "fresh1" })
	if got := <-asked; got != `POST /api/bots/b1/chats {"replace":"t1"}` {
		t.Fatalf("asked %q", got)
	}
	if a.draft["fresh1"] != "plan the trip" {
		t.Fatalf("draft %q", a.draft["fresh1"])
	}
	if dm := a.botByID("b1").DmThreadID; dm == nil || *dm != "dm1" {
		t.Fatal("the bot's main chat was replaced")
	}
	if len(asked) != 0 {
		t.Fatalf("also asked %q", <-asked)
	}
}
