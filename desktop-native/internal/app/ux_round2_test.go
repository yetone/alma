package app

import (
	"encoding/json"
	"image"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// A read of the models that failed is read again, by the sidebar's list and
// by the composer's, and the picker says it is loading instead of "No model
// found." (GitHub: alma-releases#1185).
func TestModelListIsReadAgain(t *testing.T) {
	prev, first := i18n.Language(), modelsRetryFirst
	i18n.SetLanguage("en")
	modelsRetryFirst = 20 * time.Millisecond
	defer func() { i18n.SetLanguage(prev); modelsRetryFirst = first }()
	var mu sync.Mutex
	asked, fail := 0, 5
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/models" {
			w.Write([]byte("{}"))
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if asked++; asked <= fail {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Write([]byte(`{"data":[{"id":"gpt-5","name":"GPT-5","provider_id":"p1","provider_name":"OpenAI"}]}`))
	}))
	defer srv.Close()
	a := noModelApp([]api.Model{{ID: "gpt-5", Name: "GPT-5", ProviderID: "p1"}}, false)
	a.current = ""
	a.client = api.NewClient(srv.URL)
	posted := make(chan func(), 64)
	a.post = func(fn func()) { posted <- fn }
	a.cmp.modelOpen = true
	tt := ui.NewTester(a.View, 1100, 760)
	tt.Frame()
	tt.Frame()
	if tt.HasText("No model found.") || !tt.HasText("Loading…") {
		t.Errorf("before the list is there: %q", tt.Texts())
	}
	wait := func(what string, done func() bool) {
		t.Helper()
		for deadline := time.After(8 * time.Second); !done(); {
			select {
			case fn := <-posted:
				fn()
				tt.Frame()
			case <-deadline:
				t.Fatalf("%s never came", what)
			}
		}
	}
	wait("the composer's list", func() bool { return len(a.cmp.models) == 1 })
	if a.cmp.modelsTries != 0 {
		t.Errorf("still counts %d failed reads", a.cmp.modelsTries)
	}

	mu.Lock()
	asked = 3
	mu.Unlock()
	a.models = nil
	go a.loadModels(a.client)
	wait("the app's list", func() bool { return len(a.models) == 1 })
}

// A room's row has a menu: its name, a pause and its end, which the sidebar
// did not offer. Deleting asks first and takes the row away with the answer
// (GitHub: alma-releases#1155, alma-releases#1076).
func TestRoomRowMenu(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)
	var mu sync.Mutex
	title, paused, gone := "Trip plans", false, false
	var calls []string
	room := func() map[string]any {
		return map[string]any{"threadId": "room-1", "title": title, "paused": paused, "mode": "group", "members": nrRoomMembers()}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if strings.HasPrefix(r.URL.Path, "/api/rooms/") {
			calls = append(calls, r.Method+" "+r.URL.RequestURI())
		}
		switch {
		case r.Method == "PUT":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			title, _ = body["title"].(string)
			_ = json.NewEncoder(w).Encode(room())
		case r.Method == "DELETE":
			gone = true
			w.Write([]byte(`{}`))
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/pause"):
			paused = true
			_ = json.NewEncoder(w).Encode(room())
		case r.URL.Path == "/api/bots":
			_ = json.NewEncoder(w).Encode(map[string]any{"bots": nrTestBots(), "proposals": []any{}})
		case r.URL.Path == "/api/rooms":
			rooms := []any{}
			if !gone {
				rooms = append(rooms, room())
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"rooms": rooms})
		case r.URL.Path == "/api/threads":
			_ = json.NewEncoder(w).Encode([]any{})
		default:
			w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()
	a, _ := liveApp()
	posted := make(chan func(), 64)
	a.post = func(fn func()) { posted <- fn }
	a.client = api.NewClient(srv.URL)
	a.sidebarShown = true
	a.bots.bots, a.bots.loaded = nrTestBots(), true
	a.bots.rooms = []api.BotRoom{{ThreadID: "room-1", Title: title, Mode: "group"}}
	a.settingsTree = map[string]any{"ui": map[string]any{sbBotsUIKey: map[string]any{"bots": true, "rooms": true}}}
	a.sbTouch()
	tt := ui.NewTester(a.View, 1100, 760)
	settle := func() {
		for range 30 {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
	}
	wait := func(what string, done func() bool) {
		t.Helper()
		for deadline := time.After(8 * time.Second); !done(); {
			select {
			case fn := <-posted:
				fn()
				tt.Frame()
			case <-deadline:
				t.Fatalf("%s: %q, rooms %+v", what, calls, a.bots.rooms)
			}
		}
		settle()
	}
	choose := func(row, item string) {
		t.Helper()
		if err := tt.RightClick(row); err != nil {
			t.Fatal(err)
		}
		if err := tt.ChooseMenuItem(item); err != nil {
			t.Fatalf("%v: %q", err, tt.Menu())
		}
		settle()
	}
	settle()

	choose("Trip plans", "Pause")
	wait("pause", func() bool { return len(a.bots.rooms) == 1 && a.bots.rooms[0].Paused })

	choose("Trip plans", "Rename room…")
	permShot(t, tt, "room-rename")
	tt.Type("Kyoto") // the old name is selected
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if r := a.botRoomFor("room-1"); r == nil || r.Title != "Kyoto" {
		t.Fatalf("the new name waits for the server: %+v", r)
	}
	wait("rename", func() bool { mu.Lock(); defer mu.Unlock(); return title == "Kyoto" })

	choose("Kyoto", "Delete room…")
	permShot(t, tt, "room-delete")
	if !tt.HasText("Delete Kyoto?") {
		t.Fatalf("nothing asked: %q", tt.Texts())
	}
	mu.Lock()
	if gone {
		t.Error("deleted before the answer")
	}
	mu.Unlock()
	if err := tt.Click("Delete"); err != nil {
		t.Fatal(err)
	}
	wait("delete", func() bool { return len(a.bots.rooms) == 0 })
	if tt.HasText("Kyoto") {
		t.Errorf("the row stays: %q", tt.Texts())
	}
	mu.Lock()
	defer mu.Unlock()
	if got := calls[len(calls)-1]; got != "DELETE /api/rooms/room-1" {
		t.Errorf("last call %q: the chat is kept", got)
	}
}

// The panel that says why a card could not be shared closes: with the button
// that opened it and with its own ✕. The button published again, and the
// panel stayed for good (GitHub: alma-releases#1149).
func TestCardShareErrorCloses(t *testing.T) {
	prev := i18n.Tag()
	defer i18n.SetLanguage(prev)
	i18n.SetLanguage("en")
	a := New()
	st := a.cardShares()
	st.loaded = true
	in := &bpgInput{title: "Revenue", html: "<div></div>", cardID: "c1", version: 2}
	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Padding(16).Width(720).Background(p.Background).Children(func() {
			a.bpCardFrame(c, p, "k1", in, bpgCardMeta{sourceKey: "card:c1", cardID: "c1", version: 2}, false, func() {
				ui.Box(c).Height(60).FillWidth()
			})
		})
	}, 760, 420)
	for _, button := range []string{"Close", "Share as web page"} {
		st.setErr("card:c1", &api.Error{Status: 401, Message: "unauthorized"})
		st.openKey = "card:c1"
		tt.Frame()
		tt.Frame()
		if !tt.HasText("Save HTML") {
			t.Fatalf("no panel: %q", tt.Texts())
		}
		if button == "Close" {
			permShot(t, tt, "share-error")
		}
		if err := tt.Click(button); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
		if tt.HasText("Save HTML") || st.openKey != "" || st.errMsg["card:c1"] != "" {
			t.Errorf("%s leaves the panel: %q", button, tt.Texts())
		}
	}
}

// The Herdr composer keeps a whole hairline while the field is not typed in:
// half a point of it was lost on a white chat (GitHub: alma-releases#1170).
func TestHdcComposerKeepsItsBorder(t *testing.T) {
	a := New()
	p := theme.Light()
	s := &hdcState{panes: map[string]*hdcPaneSt{}, drafts: map[string]*hdcDraft{}}
	ps := &hdcPaneSt{key: "h:p1", sel: &hdcSel{Pane: herdr.ChatPane{ID: "p1", Agent: "claude"}}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).FillWidth().FillHeight().Background(p.Background).Children(func() {
			ui.Box(c).Height(120)
			a.hdcComposer(c, p, s, ps, herdr.ChatState{})
		})
	}, 600, 400)
	for range 20 {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	lum := func(r, g, b uint32) int { return int(r+g+b) / 3 >> 8 }
	img := tt.Image()
	page := lum(uxRGB(img, 300, 60))
	dark := page
	for y := 110; y < 180; y++ { // over the middle, down into the card's padding
		dark = min(dark, lum(uxRGB(img, 300, y)))
	}
	// A full point of the border's own colour over the page.
	al := int(p.Border.A)
	r, g, b := int(p.Border.R), int(p.Border.G), int(p.Border.B)
	want := page - (page-(r+g+b)/3)*al/255
	if dark > want+2 {
		t.Errorf("the edge is %d on a page of %d, want %d", dark, page, want)
	}
}

func uxRGB(img *image.RGBA, x, y int) (uint32, uint32, uint32) {
	r, g, b, _ := img.At(x, y).RGBA()
	return r, g, b
}
