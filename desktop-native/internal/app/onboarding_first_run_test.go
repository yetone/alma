package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// The first run as a stranger met it on a clean Windows (2026-12-31): a
// question about headphones where nothing plays, a composer that ignored
// typing, and a setup card that gave way to another one mid-try.

// onbAsksSound makes the intro open with the sound question or not,
// whatever this OS can play.
func onbAsksSound(t *testing.T, on bool) {
	t.Helper()
	old := cvOnbAsksSound
	cvOnbAsksSound = func() bool { return on }
	t.Cleanup(func() { cvOnbAsksSound = old })
}

// No film and no music: the intro goes straight to its title, with no
// mute toggle, and still reaches Start Now on its own.
func TestOnboardingSilentWhereNothingPlays(t *testing.T) {
	a := c3OnbSetup(t, map[string]any{"dismissed": true})
	onbAsksSound(t, false)
	a.cvShowOnboarding()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c.Key("under")).Fill()
		a.cvOnboardingOverlay(c)
	}, 1280, 820)
	tt.Frame()
	if tt.HasText("Continue Silently") || tt.HasText("Ready to Experience?") {
		t.Fatalf("asked about sound where nothing plays: %v", tt.Texts())
	}
	for end := tt.Now().Add(7 * time.Second); tt.Now().Before(end); {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	o := &a.cvApp().onb
	if !o.title || !o.button {
		t.Fatalf("the intro did not run: title %v, Start Now %v", o.title, o.button)
	}
	if len(tt.FindAll("Toggle sound")) != 0 {
		t.Fatal("a mute toggle with nothing to mute")
	}
	if err := tt.Click("Start Now"); err != nil {
		t.Fatal(err)
	}
	if !o.exiting {
		t.Fatal("Start Now did not leave the intro")
	}
}

// With no model the home composer takes words and keeps them; Enter moves
// to the setup card's key field instead of doing nothing.
func TestHomeTakesWordsWithoutAModel(t *testing.T) {
	a := noModelApp(nil, true)
	a.current = ""
	tt := ui.NewTester(a.View, 1280, 820)
	tt.Frame()
	tt.Frame()
	tt.Type("hello there")
	tt.Frame()
	if got := a.draft[""]; got != "hello there" {
		t.Fatalf("draft %q, want the words typed", got)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	tt.Type("sk-ant-abc")
	tt.Frame()
	if a.cv.qs.key != "sk-ant-abc" {
		t.Fatalf("Enter did not move to the key field: key %q, draft %q", a.cv.qs.key, a.draft[""])
	}
	if got := a.draft[""]; got != "hello there" {
		t.Fatalf("the draft was lost: %q", got)
	}
	// The key's provider is guessed: its keys page is one click away.
	if len(tt.FindAll("Get a key")) == 0 {
		t.Fatalf("no link to the provider's keys: %v", tt.Texts())
	}
}

// The model picker with no model says what to do, not "No model found.".
func TestModelPickerWithoutAModel(t *testing.T) {
	a := noModelApp(nil, true)
	a.current = ""
	tt := ui.NewTester(a.View, 1280, 820)
	tt.Frame()
	for _, s := range tt.Texts() {
		if strings.HasPrefix(s, "Model: ") {
			if err := tt.Click(s); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	for range 20 {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	if !a.cmp.modelOpen {
		t.Fatalf("the picker did not open: %v", tt.Texts())
	}
	if tt.HasText("No model found.") {
		t.Fatal("the picker looks for a model that cannot be there")
	}
	if err := tt.Click("Open Settings"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.settingsOpen || a.settingsTab != "providers" || a.cmp.modelOpen {
		t.Fatalf("settings open %v on %q, picker open %v", a.settingsOpen, a.settingsTab, a.cmp.modelOpen)
	}
}

// qsServer is /api/providers with one key it refuses.
type qsServer struct {
	mu    sync.Mutex
	provs map[string]map[string]any
	log   []string
	hold  chan struct{} // models are fetched once it is closed
}

func (s *qsServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	id := strings.TrimPrefix(r.URL.Path, "/api/providers/")
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	if strings.HasSuffix(r.URL.Path, "/models/fetch") {
		<-s.hold
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "Failed to fetch models: 401 Unauthorized", "details": "Incorrect API key provided"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case r.URL.Path == "/api/providers" && r.Method == http.MethodGet:
		out := []map[string]any{}
		for _, p := range s.provs {
			out = append(out, p)
		}
		_ = json.NewEncoder(w).Encode(out)
	case r.URL.Path == "/api/providers" && r.Method == http.MethodPost:
		s.log = append(s.log, "create")
		s.provs[body["id"].(string)] = body
		_ = json.NewEncoder(w).Encode(body)
	case r.Method == http.MethodPut && s.provs[id] != nil:
		s.log = append(s.log, "update")
		for k, v := range body {
			s.provs[id][k] = v
		}
		_ = json.NewEncoder(w).Encode(s.provs[id])
	case r.Method == http.MethodDelete:
		s.log = append(s.log, "delete")
		delete(s.provs, id)
		_, _ = w.Write([]byte("{}"))
	default:
		http.NotFound(w, r)
	}
}

// A refused key: the card stays through the try, says so in words, and
// leaves things as they were — nothing behind, or, where the provider was
// switched on in Settings without a key, that provider still keyless.
func TestQuickSetupRefusedKey(t *testing.T) {
	for _, tc := range []struct {
		name string
		had  map[string]any
		log  string
	}{
		{"new", nil, "create delete"},
		{"keyless in Settings", map[string]any{"id": "openai", "name": "OpenAI", "type": "openai", "enabled": true, "apiKey": ""}, "update update"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			qs := &qsServer{provs: map[string]map[string]any{}, hold: make(chan struct{})}
			if tc.had != nil {
				qs.provs["openai"] = tc.had
			}
			srv := httptest.NewServer(qs)
			defer srv.Close()

			a := noModelApp(nil, false)
			a.current = ""
			ch := make(chan func(), 64)
			a.post = func(fn func()) { ch <- fn }
			a.client = api.NewClient(srv.URL)
			a.cv.provChecked, a.cv.provKnown = false, false
			tt := ui.NewTester(a.View, 1280, 820)
			until := func(what string, ok func() bool) {
				t.Helper()
				for end := time.Now().Add(5 * time.Second); !ok(); {
					if time.Now().After(end) {
						t.Fatalf("%s: not in 5s; %v", what, tt.Texts())
					}
					select {
					case fn := <-ch:
						fn()
					default:
						time.Sleep(2 * time.Millisecond)
					}
					tt.Advance(8 * time.Millisecond)
					tt.Frame()
				}
			}
			title := "Connect a model to start chatting"
			until("the setup card", func() bool { return a.cv.provKnown && tt.HasText(title) })

			a.cv.qs.key = "sk-proj-wrong"
			tt.Frame()
			if err := tt.Click("Connect"); err != nil {
				t.Fatal(err)
			}
			// The provider exists for now, with a key and no model on.
			until("the provider", func() bool {
				qs.mu.Lock()
				defer qs.mu.Unlock()
				return qs.provs["openai"] != nil && qs.provs["openai"]["apiKey"] == "sk-proj-wrong"
			})
			a.cv.provDirty = true // as the socket's provider_created does
			for range 30 {
				time.Sleep(2 * time.Millisecond)
				select {
				case fn := <-ch:
					fn()
				default:
				}
				tt.Frame()
				if !tt.HasText(title) || tt.HasText("No models are enabled") {
					t.Fatalf("the card gave way mid-try: %v", tt.Texts())
				}
			}
			close(qs.hold)
			until("the error", func() bool { return a.cv.qs.err != "" && !a.cv.provDirty })
			tt.Frame()
			if want := "OpenAI didn't accept this key. Check that it's complete and still active."; !tt.HasText(want) {
				t.Fatalf("err %q, want %q", a.cv.qs.err, want)
			}
			if !tt.HasText(title) {
				t.Fatalf("the card is gone after a refused key: %v", tt.Texts())
			}
			qs.mu.Lock()
			defer qs.mu.Unlock()
			if got := strings.Join(qs.log, " "); got != tc.log {
				t.Fatalf("calls %q, want %q", got, tc.log)
			}
			if tc.had == nil && len(qs.provs) != 0 {
				t.Fatalf("left behind: %v", qs.provs)
			}
			if tc.had != nil && qs.provs["openai"]["apiKey"] != "" {
				t.Fatalf("the refused key was kept: %v", qs.provs)
			}
		})
	}
}

func TestFrQsKeyRefused(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{&api.ProvError{Status: 401, Message: "Failed to fetch models: 401 Unauthorized"}, true},
		{&api.ProvError{Status: 400, Message: "Failed to fetch models: 400 Bad Request", Details: `{"error":{"message":"API key not valid. Please pass a valid API key."}}`}, true},
		{frQsErr("Authentication Fails, Your api key: ****cdef is invalid"), true},
		{frQsErr("invalid x-api-key"), true},
		{&api.ProvError{Status: 403, Message: "Country, region, or territory not supported"}, false},
		{frQsErr("fetch failed: connect ETIMEDOUT"), false},
		{errNoModels, false},
	} {
		if got := frQsKeyRefused(tc.err); got != tc.want {
			t.Errorf("frQsKeyRefused(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}

func TestFrQsUsable(t *testing.T) {
	for _, tc := range []struct {
		p    api.Provider
		want bool
	}{
		{api.Provider{ID: "openai", Type: "openai"}, false},
		{api.Provider{ID: "openai", Type: "openai", APIKey: "sk-x"}, true},
		{api.Provider{ID: "openai", Type: "openai", BaseURL: "http://127.0.0.1:1234/v1"}, true},
		{api.Provider{ID: "mine", Type: "openai"}, true},
		{api.Provider{ID: "ollama", Type: "ollama"}, true},
	} {
		if got := frQsUsable(tc.p); got != tc.want {
			t.Errorf("frQsUsable(%+v) = %v, want %v", tc.p, got, tc.want)
		}
	}
}

// Ollama started, or Claude Code installed, while Alma was open: coming
// back to the window finds it.
func TestQuickSetupLooksAgainOnFocus(t *testing.T) {
	var mu sync.Mutex
	looks, found := 0, []string(nil)
	old := frQsProbe
	frQsProbe = func() []string { mu.Lock(); defer mu.Unlock(); looks++; return found }
	t.Cleanup(func() { frQsProbe = old })

	a := noModelApp(nil, true)
	a.current = ""
	a.cv.qs.probed = false
	ch := make(chan func(), 64)
	a.post = func(fn func()) { ch <- fn }
	tt := ui.NewTester(a.View, 1280, 820)
	run := func(d time.Duration) {
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
			select {
			case fn := <-ch:
				fn()
			default:
			}
			tt.Frame()
		}
	}
	run(60 * time.Millisecond)
	tt.SetFocused(false)
	run(20 * time.Millisecond)
	tt.Advance(10 * time.Second)
	mu.Lock()
	if looks != 1 {
		t.Fatalf("looked %d times before the window came back, want 1", looks)
	}
	found = []string{"ollama"}
	mu.Unlock()
	tt.SetFocused(true)
	run(100 * time.Millisecond)
	if !tt.HasText("Ollama") {
		t.Fatalf("Ollama not offered after coming back: %v", tt.Texts())
	}
	mu.Lock()
	defer mu.Unlock()
	if looks != 2 {
		t.Fatalf("looked %d times, want 2", looks)
	}
}

// The very first launch stays covered until the gate has decided, so the
// half-filled view never flashes before the intro; a dead server lifts it.
func TestFirstLaunchCover(t *testing.T) {
	old := cvOnboardingAuto
	cvOnboardingAuto = func() bool { return true }
	t.Cleanup(func() { cvOnboardingAuto = old })

	a := c3OnbSetup(t, map[string]any{})
	tree := a.settingsTree
	a.settingsTree = nil
	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) { a.cvOnboardingGate(); a.cvMainCover(c, p); a.cvOnbCover(c, p) }, 800, 600)
	tt.Frame()
	tt.Advance(10 * time.Second) // a slow first start
	tt.Frame()
	if a.cvApp().mainShown {
		t.Fatal("the view showed before the gate decided")
	}
	a.settingsTree = tree
	tt.Frame()
	if o := a.cvApp().onb; !o.visible || a.cvApp().mainShown {
		t.Fatalf("intro up %v, view shown %v", o.visible, a.cvApp().mainShown)
	}

	b := c3OnbSetup(t, map[string]any{})
	b.settingsTree = nil
	tt = ui.NewTester(func(c *ui.Context) { b.cvOnboardingGate(); b.cvMainCover(c, p); b.cvOnbCover(c, p) }, 800, 600)
	tt.Frame()
	b.backendErr = "the server did not start"
	tt.Frame()
	if !b.cvApp().mainShown {
		t.Fatal("the cover hides why nothing starts")
	}

	// Launched before: never covered.
	c := c3OnbSetup(t, map[string]any{})
	cvLocalSet(cvLaunchedKey, "true")
	if !c.cvApp().mainShown {
		t.Fatal("covered on a later launch")
	}
}
