package app

import (
	"encoding/json"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func persTopicEvent(from, to string) api.Event {
	b, _ := json.Marshal(map[string]any{"fromThreadId": from, "threadId": to})
	return api.Event{Type: "personal_topic_started", Data: b}
}

// Alma starts a new conversation when the topic has changed (X: @T_t__biu):
// a window that shows the old one goes along with what is typed in it, and
// one step leads back; a window on another chat stays there.
func TestPersonalTopicMovesAlong(t *testing.T) {
	a, _ := liveApp()
	a.threads = append(a.threads, api.Thread{ID: "main", Title: "Old topic"}, api.Thread{ID: "fresh", Title: "New topic"})
	a.sb.pers = sbPersonal{id: "main", asked: true}
	a.current = "main"
	a.uxDraftTake("main", "half a sen")
	a.cmp.atts = map[string][]*cmpAtt{"main": {{id: "att-1"}}}

	a.d6OnEvent(persTopicEvent("main", "fresh"))
	if a.current != "fresh" || a.sb.pers.id != "fresh" || !a.sb.pers.pastStale {
		t.Fatalf("shows %q, hers is %q, past stale %v", a.current, a.sb.pers.id, a.sb.pers.pastStale)
	}
	if a.draft["fresh"] != "half a sen" || a.draft["main"] != "" {
		t.Fatalf("drafts: %q, %q", a.draft["fresh"], a.draft["main"])
	}
	if len(a.cmp.atts["fresh"]) != 1 || len(a.cmp.atts["main"]) != 0 {
		t.Fatalf("attachments: %v", a.cmp.atts)
	}
	if len(a.toasts) != 1 || a.toasts[0].onAction == nil {
		t.Fatalf("%d toasts", len(a.toasts))
	}
	a.toasts[0].onAction()
	if a.current != "main" {
		t.Fatalf("back leads to %q", a.current)
	}

	b, _ := liveApp()
	b.sb.pers = sbPersonal{id: "main", asked: true}
	was := b.current
	b.d6OnEvent(persTopicEvent("main", "fresh"))
	if b.current != was || b.sb.pers.id != "fresh" || len(b.toasts) != 0 {
		t.Fatalf("a window elsewhere: %q (was %q), hers %q, %d toasts", b.current, was, b.sb.pers.id, len(b.toasts))
	}
	// What is typed in the new one already is kept.
	b.draft["main"], b.draft["fresh"] = "old", "new"
	b.d6OnEvent(persTopicEvent("main", "fresh"))
	if b.draft["fresh"] != "new" || b.draft["main"] != "old" {
		t.Fatalf("drafts: %v", b.draft)
	}
}

// Open at launch: her chat instead of a new one, once, and never over
// something that is already open or typed.
func TestOpenAtLaunch(t *testing.T) {
	app := func(open string) *App {
		a, _ := liveApp()
		a.current, a.navBack = "", nil
		a.threads = append(a.threads, api.Thread{ID: "main", Title: "Hers"})
		a.sb.pers = sbPersonal{id: "main", asked: true}
		a.settingsTree = map[string]any{"general": map[string]any{"openAtLaunch": open}}
		return a
	}
	a := app(persLaunchBot)
	a.persLaunchStep()
	if a.current != "" {
		t.Fatal("opened before the server said which chat is hers")
	}
	a.sb.pers.fresh = true
	a.persLaunchStep()
	if a.current != "main" {
		t.Fatalf("opened %q", a.current)
	}
	a.current = ""
	a.persLaunchStep()
	if a.current != "" {
		t.Fatal("opened a second time")
	}
	for name, c := range map[string]func(a *App){
		"typed":     func(a *App) { a.draft[""] = "hi" },
		"elsewhere": func(a *App) { a.current = "t1" },
		"been away": func(a *App) { a.navBack = []string{"t1"} },
		"no chat":   func(a *App) { a.sb.pers.id = "" },
		"new chat": func(a *App) {
			a.settingsTree = map[string]any{"general": map[string]any{"openAtLaunch": persLaunchNew}}
		},
		"unset": func(a *App) { a.settingsTree = map[string]any{} },
	} {
		a := app(persLaunchBot)
		a.sb.pers.fresh = true
		c(a)
		was := a.current
		a.persLaunchStep()
		if a.current != was {
			t.Errorf("%s: opened %q", name, a.current)
		}
	}
}
