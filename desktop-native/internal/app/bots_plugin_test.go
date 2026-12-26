package app

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestPluginBotSidebar(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)
	a, _ := liveApp()
	defer a.cancel()
	a.client = api.NewClient("http://127.0.0.1:0")
	a.bots.loaded = true
	dm := "dm"
	a.bots.bots = []api.BotProfile{
		{ID: "b", Name: "Writer", Enabled: true, DmThreadID: &dm},
		{ID: "a", Name: "Editor", Enabled: true},
		{ID: "c", Name: "Artist", Enabled: true},
	}
	a.threads = []api.Thread{
		{ID: dm, Title: "Primary", Metadata: json.RawMessage(`{"botDm":{"botId":"b"}}`)},
		{ID: "one", Title: "Chapters", Metadata: json.RawMessage(`{"botChat":{"botId":"b"}}`)},
		{ID: "two", Title: "Artwork", Metadata: json.RawMessage(`{"botDm":{"botId":"c"}}`)},
		{ID: "job", Title: "Outline", Metadata: json.RawMessage(`{"personalRun":{"kind":"dispatch","botId":"b","runId":"run","parentThreadId":"source"}}`)},
	}
	apply := func(frame string) {
		a.brPlHandle(context.Background(), &brPlChannel{}, api.Event{Type: "plugin_bot_sidebar_update", Data: json.RawMessage(frame)})
	}
	tt := ui.NewTester(func(c *ui.Context) { a.sbBotsGroups(c, theme.Light()) }, 300, 520)
	check := func(writer, projects bool) {
		t.Helper()
		tt.Frame()
		if !tt.HasText("Editor") || !tt.HasText("Artist") || tt.HasText("Writer") != writer || tt.HasText("Chapters") != projects || tt.HasText("Outline") != projects || tt.HasText("Artwork") || tt.HasText("Primary") {
			t.Fatalf("unexpected sidebar: %v", tt.Texts())
		}
	}
	toggle := func(name string) {
		if err := tt.Click("Toggle items under " + name); err != nil {
			t.Fatal(err)
		}
	}
	check(true, false)
	const layout = `{"entries":[{"botId":"b","parentBotId":"a","threadIds":["one","two","dm","job","missing"]}]}`
	apply(layout)
	check(true, true)
	toggle("Writer")
	check(true, false)
	toggle("Editor")
	check(false, false)
	apply(layout)
	check(false, false)
	toggle("Editor")
	check(true, false)
	toggle("Writer")
	check(true, true)
	if err := tt.Click("Chapters"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.current != "one" {
		t.Fatalf("clicked chat opened %q", a.current)
	}
	a.threads[1].Metadata = nil
	a.sbTouch()
	tt.Frame()
	if tt.HasText("Chapters") || !tt.HasText("Outline") {
		t.Fatal("stale chat ownership")
	}
	apply(`{"entries":[]}`)
	check(true, false)
	apply(layout)
	a.f2PlReset()
	check(true, false)
}

func TestPluginBotParents(t *testing.T) {
	bots := map[string]api.BotProfile{"a": {ID: "a"}, "b": {ID: "b"}, "c": {ID: "c"}}
	parents := pluginBotParents([]pluginBotEntry{
		{BotID: "a", ParentBotID: "b"}, {BotID: "b", ParentBotID: "a"},
		{BotID: "c", ParentBotID: "missing"}, {BotID: "disabled", ParentBotID: "a"},
	}, bots)
	if len(parents) != 1 || parents["a"] != "b" {
		t.Fatal(parents)
	}
}

func TestPluginBotPrivateThreads(t *testing.T) {
	b := api.BotProfile{ID: "b"}
	dm := json.RawMessage(`{"botDm":{"botId":"b"}}`)
	for _, th := range []api.Thread{
		{Metadata: dm, IsIncognito: true},
		{Metadata: dm, ParentThreadID: &b.ID},
		{Metadata: json.RawMessage(`{"botDm":{"botId":"b"},"teamChannel":true}`)},
		{Metadata: json.RawMessage(`{"botDm":{"botId":"b"},"botLane":{"botId":"b"}}`)},
		{Metadata: json.RawMessage(`{"botDm":{"botId":"b"},"isCron":true}`)},
		{Metadata: json.RawMessage(`{"botDm":{"botId":"b"},"gtdStatus":"archived"}`)},
		{Metadata: json.RawMessage(`{"botDm":{"botId":"b"},"botChat":{"botId":"other"}}`)},
		{Metadata: json.RawMessage(`{"botDm":{"botId":"b"},"personalRun":{"kind":"dispatch","botId":"other","runId":"r","parentThreadId":"p"}}`)},
	} {
		if pluginBotOwns(b, &th) {
			t.Fatalf("unexpected chat: %s", th.Metadata)
		}
	}
}
