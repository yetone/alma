package app

import (
	"bytes"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Tests never read or write the user's own record of the main thread.
func init() { persMainCachePath = func() string { return "" } }

// Alma's own conversation (the personal agent's main thread) is a card
// above the chats in the Simple, Projects and GTD sidebars, and not a row
// among them; a click on it opens it. Without a main thread the list is
// as it was.
func TestSidebarPersonalCard(t *testing.T) {
	for _, mode := range []string{"", "project", "gtd"} {
		a, _ := liveApp()
		now := time.Now().UTC().Format(time.RFC3339)
		a.threads = append(a.threads,
			api.Thread{ID: "main", Title: "Morning plans", UpdatedAt: now},
			api.Thread{ID: "t3", Title: "Other chat", UpdatedAt: now})
		a.sidebarMode = mode
		a.sidebarShown = true
		a.sb.pers = sbPersonal{id: "main", asked: true}
		a.sbTouch()
		tt := ui.NewTester(a.View, 1200, 800)
		for i := 0; i < 3; i++ {
			tt.Frame()
		}
		card, ok := tt.Find("Alma")
		if !ok {
			t.Fatalf("mode %q: no Alma card", mode)
		}
		for _, i := range a.sbVisible() {
			if a.threads[i].ID == "main" {
				t.Fatalf("mode %q: the main thread is still among the chats", mode)
			}
		}
		if n := len(a.sbVisible()); n != 2 {
			t.Fatalf("mode %q: %d chats under the card, want 2", mode, n)
		}
		if mode != "gtd" { // GTD's Inbox starts folded
			if tt.HasText("Morning plans") {
				t.Fatalf("mode %q: the main thread is still a row", mode)
			}
			other, ok := tt.Find("Other chat")
			if !ok {
				t.Fatalf("mode %q: the other chats are gone", mode)
			}
			if card.Y >= other.Y {
				t.Fatalf("mode %q: the card (y %.1f) is not above the chats (y %.1f)", mode, card.Y, other.Y)
			}
		}
		tt.ClickAt(card.X+card.W/2, card.Y+card.H/2)
		tt.Frame()
		if a.current != "main" {
			t.Fatalf("mode %q: clicking the card opened %q", mode, a.current)
		}

		a.sb.pers.id = ""
		a.sbTouch()
		tt.Frame()
		tt.Frame()
		if _, ok := tt.Find("Alma"); ok {
			t.Fatalf("mode %q: a card without a main thread", mode)
		}
		if n := len(a.sbVisible()); n != 3 {
			t.Fatalf("mode %q: without a main thread %d chats, want 3", mode, n)
		}
		if mode != "gtd" && !tt.HasText("Morning plans") {
			t.Fatalf("mode %q: without a main thread its chat is no row", mode)
		}
	}
}

// TestSidebarPersonalShots writes the card in each sidebar, light and
// dark, into $ALMA_SIDEBAR_SHOTS (for design review); without it the
// test only draws them.
func TestSidebarPersonalShots(t *testing.T) {
	dir := os.Getenv("ALMA_SIDEBAR_SHOTS")
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)
	for _, theme := range []string{"light", "dark"} {
		for _, mode := range []string{"", "project", "gtd"} {
			a, _ := liveApp()
			now := time.Now().UTC().Format(time.RFC3339)
			a.threads = append(a.threads, api.Thread{ID: "main", Title: "Morning plans", UpdatedAt: now})
			for _, title := range []string{"Fix the login redirect", "Weekly report draft", "Trip to Kyoto", "Refactor the parser", "Read: CRDT papers"} {
				a.threads = append(a.threads, api.Thread{ID: title, Title: title, UpdatedAt: now})
			}
			a.unread = map[string]bool{"main": true}
			if mode == "" { // her conversation open: the ring
				a.current, a.unread = "main", nil
			}
			a.sidebarMode = mode
			a.sidebarShown = true
			a.sb.pers = sbPersonal{id: "main", asked: true}
			a.settingsTree = map[string]any{"general": map[string]any{"theme": theme}}
			a.themeSetting = theme
			a.sbTouch()
			tt := ui.NewTester(a.View, 1100, 720)
			tt.SetScale(2)
			tt.SetDark(theme == "dark")
			for i := 0; i < 40; i++ {
				tt.Advance(8 * time.Millisecond)
				tt.Frame()
			}
			if dir == "" {
				continue
			}
			var buf bytes.Buffer
			if err := png.Encode(&buf, tt.Image()); err != nil {
				t.Fatal(err)
			}
			name := mode
			if name == "" {
				name = "simple"
			}
			if err := os.WriteFile(filepath.Join(dir, "personal-"+name+"-"+theme+".png"), buf.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// The personal agent's main conversation goes by one name everywhere:
// "Alma", the card's, never the title its first turn was given (Discord,
// smithereens: the card read "Alma" while the title bar, the window and
// the palette read "个人助手").
func TestPersonalThreadName(t *testing.T) {
	prev := i18n.Language()
	defer i18n.SetLanguage(prev)
	for _, lang := range []string{"en", "zh", "ja"} {
		i18n.SetLanguage(lang)
		a, _ := liveApp()
		a.threads = append(a.threads, api.Thread{ID: "main", Title: "个人助手"})
		main, other := &a.threads[1], &a.threads[0]
		if got := a.threadName(main); got != "个人助手" {
			t.Fatalf("%s: before the main thread is known its name is %q, want its title", lang, got)
		}
		a.sb.pers.id = "main"
		if got := a.threadName(main); got != "Alma" {
			t.Fatalf("%s: main thread named %q, want Alma", lang, got)
		}
		if got := a.threadName(other); got != "Hello" {
			t.Fatalf("%s: another thread named %q, want its title", lang, got)
		}
		if got := a.persTitle("main", "个人助手"); got != "Alma" {
			t.Fatalf("%s: a search hit on the main thread reads %q", lang, got)
		}
		if got := a.persTitle("t1", "Hello"); got != "Hello" {
			t.Fatalf("%s: a search hit on another thread reads %q", lang, got)
		}
		a.current = "main"
		if got := a.ux22WindowTitle(); got != "Alma" {
			t.Fatalf("%s: window title %q, want Alma", lang, got)
		}
		a.current = "t1"
		if got := a.ux22WindowTitle(); got != "Hello — Alma" {
			t.Fatalf("%s: window title %q for another chat", lang, got)
		}
		a.navBack = []string{"main"}
		if got := a.cvNavLabel(true); strings.Contains(got, "个人助手") || !strings.Contains(got, "Alma") {
			t.Fatalf("%s: Back reads %q", lang, got)
		}
		if got := a.ux17ThreadRef("main"); !strings.HasPrefix(got, "@[Alma]") {
			t.Fatalf("%s: thread reference %q", lang, got)
		}
	}
}

// With the sidebar hidden the title bar names the open chat: Alma's own
// conversation by her name, as the card does with the sidebar shown.
func TestPersonalTitleBarName(t *testing.T) {
	a, _ := liveApp()
	now := time.Now().UTC().Format(time.RFC3339)
	a.threads = append(a.threads, api.Thread{ID: "main", Title: "个人助手", UpdatedAt: now})
	a.sb.pers = sbPersonal{id: "main", asked: true}
	a.current = "main"
	a.state("main").data = &api.ThreadWithMessages{Thread: a.threads[1]}
	for _, shown := range []bool{true, false} {
		a.sidebarShown = shown
		a.sbTouch()
		tt := ui.NewTester(a.View, 1200, 800)
		for i := 0; i < 80; i++ {
			tt.Advance(8 * time.Millisecond)
			tt.Frame()
		}
		if tt.HasText("个人助手") {
			t.Fatalf("sidebar shown %v: the main conversation still reads 个人助手", shown)
		}
		if !tt.HasText("Alma") {
			t.Fatalf("sidebar shown %v: no Alma", shown)
		}
	}
}

// The main thread is read again after a failed read (the server answers
// 503 until Node has started the agent, which after a launch comes after
// the chat list), and the one last read stands in until the first answer
// on the next launch, so the card is there from the first frame.
func TestSidebarPersonalFetchRetryAndCache(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "native-personal-main.json")
	prevPath := persMainCachePath
	persMainCachePath = func() string { return cache }
	defer func() { persMainCachePath = prevPath }()

	var mu sync.Mutex
	calls, ready := 0, false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/personal" {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		calls++
		up := ready
		mu.Unlock()
		if !up {
			w.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprint(w, `{"error":"Personal agent is not ready"}`)
			return
		}
		fmt.Fprint(w, `{"threadId":"main","settings":{},"today":{}}`)
	}))
	defer srv.Close()

	run := func(a *App, ch chan func(), d time.Duration, cond func() bool) bool {
		end := time.Now().Add(d)
		for time.Now().Before(end) {
			a.sbPersonalFetch()
			if cond() {
				return true
			}
			select {
			case fn := <-ch:
				fn()
			case <-time.After(10 * time.Millisecond):
			}
		}
		return cond()
	}
	newApp := func() (*App, chan func()) {
		a, _ := liveApp()
		a.threads = append(a.threads, api.Thread{ID: "main", Title: "个人助手"})
		ch := make(chan func(), 64)
		a.post = func(fn func()) { ch <- fn }
		a.client = api.NewClient(srv.URL)
		a.connected = true
		return a, ch
	}

	a, ch := newApp()
	if !run(a, ch, 3*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return calls >= 1 && !a.sb.pers.stale && a.sb.pers.retry > 0
	}) {
		t.Fatal("a failed read schedules no retry")
	}
	if a.sb.pers.id != "" {
		t.Fatalf("main thread %q before the server knows it", a.sb.pers.id)
	}
	mu.Lock()
	ready = true
	mu.Unlock()
	if !run(a, ch, 5*time.Second, func() bool { return a.sb.pers.id == "main" }) {
		t.Fatal("the main thread was never read after the agent started")
	}
	if !run(a, ch, 2*time.Second, func() bool { return persMainCacheGet(srv.URL) == "main" }) {
		t.Fatal("the main thread was not kept for the next launch")
	}

	// The next launch: the server is not ready yet, the card is.
	mu.Lock()
	ready = false
	mu.Unlock()
	b, _ := newApp()
	b.connected = false
	b.sbPersonalFetch()
	if b.sb.pers.id != "main" {
		t.Fatalf("on launch the main thread is %q, want the one last read", b.sb.pers.id)
	}
	if got := b.threadName(&b.threads[1]); got != "Alma" {
		t.Fatalf("on launch the main thread is named %q", got)
	}
	for _, i := range b.sbVisible() {
		if b.threads[i].ID == "main" {
			t.Fatal("on launch the main thread is a row under its title")
		}
	}
}

// When the main thread turns out to be Alma's, its row goes up into the card:
// no leaving row of its old title stays behind beside the card.
func TestSidebarPersonalLeavesNoGhost(t *testing.T) {
	a, _ := liveApp()
	a.threads = append(a.threads, api.Thread{ID: "main", Title: "个人助手", UpdatedAt: a.threads[0].UpdatedAt})
	a.sbVisible()
	a.sbVisible()
	a.sb.pers.id = "main"
	a.sbTouch()
	for _, i := range a.sbVisible() {
		if a.threads[i].ID == "main" {
			t.Fatal("the main thread is still a row")
		}
	}
	if a.sb.mo.hasGhost("main") {
		t.Fatal("the main thread left a ghost row beside Alma's card")
	}
	// A chat that does go still leaves one, so the check above means something.
	a.threads = a.threads[1:]
	a.sbTouch()
	a.sbVisible()
	if !a.sb.mo.hasGhost("t1") {
		t.Fatal("a deleted chat leaves no ghost row")
	}
}

// Her card is no box: only her round figure, ringed while her conversation
// is open and faintly under the pointer, with no ring otherwise (Discord:
// Alex).
func TestSidebarPersonalRing(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.For(dark)
		if c := sbMascotRing(p, false, false); c.A != 0 {
			t.Fatalf("dark=%v: a ring at rest (%v)", dark, c)
		}
		hover, open := sbMascotRing(p, false, true), sbMascotRing(p, true, false)
		if hover.A == 0 || open.A == 0 {
			t.Fatalf("dark=%v: no ring when hovered (%v) or open (%v)", dark, hover, open)
		}
		if hover == open {
			t.Fatalf("dark=%v: the open ring is no brighter than the hover one", dark)
		}
		if got := sbMascotRing(p, true, true); got != open {
			t.Fatalf("dark=%v: hovering the open card changed its ring", dark)
		}
	}
}

// Opening her conversation grows her by half again her size, smoothly, and
// closing it shrinks her back (Discord: Alex).
func TestSidebarPersonalGrows(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)
	a, _ := liveApp()
	now := time.Now().UTC().Format(time.RFC3339)
	a.threads = append(a.threads, api.Thread{ID: "main", Title: "Morning plans", UpdatedAt: now}, api.Thread{ID: "other", Title: "Trip to Kyoto", UpdatedAt: now})
	a.sidebarShown = true
	a.sb.pers = sbPersonal{id: "main", asked: true}
	a.current = "other"
	a.sbTouch()
	tt := ui.NewTester(a.View, 1100, 720)
	settle := func(d time.Duration) float32 {
		for el := time.Duration(0); el < d; el += 8 * time.Millisecond {
			tt.Advance(8 * time.Millisecond)
			tt.Frame()
		}
		r, ok := tt.Find("Alma")
		if !ok {
			t.Fatal("no Alma card")
		}
		return r.H
	}
	rest := settle(400 * time.Millisecond)
	a.current = "main"
	mid := settle(sbMascotGrowDur / 2)
	open := settle(400 * time.Millisecond)
	if d, want := open-rest, float32(sbMascotSize*sbMascotGrow); d < want-1 || d > want+1 {
		t.Fatalf("open, her card grew by %v, want %v (rest %v, open %v)", d, sbMascotSize*sbMascotGrow, rest, open)
	}
	if mid <= rest+1 || mid >= open-1 {
		t.Fatalf("halfway she is %v, want between %v and %v: she jumped instead of growing", mid, rest, open)
	}
	a.current = "other"
	if back := settle(400 * time.Millisecond); back != rest {
		t.Fatalf("closed, her card is %v tall, want %v again", back, rest)
	}
}

// Under a retro chrome (POI here) she keeps her size while her
// conversation is open, so Pinned is not pushed down (Discord: pseudoyu).
func TestSidebarPersonalStaysUnderRetro(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)
	a, _ := liveApp()
	a.themeSetting = "dark"
	a.settingsTree = map[string]any{"general": map[string]any{"theme": "dark"},
		"themeConfig": map[string]any{"lightTheme": "poi-light", "darkTheme": "poi-machine"}}
	now := time.Now().UTC().Format(time.RFC3339)
	a.threads = append(a.threads, api.Thread{ID: "main", Title: "Morning plans", UpdatedAt: now}, api.Thread{ID: "other", Title: "Trip to Kyoto", UpdatedAt: now})
	a.sidebarShown = true
	a.sb.pers = sbPersonal{id: "main", asked: true}
	a.current = "other"
	a.sbTouch()
	tt := ui.NewTester(a.View, 1100, 720)
	settle := func() float32 {
		for el := time.Duration(0); el < 400*time.Millisecond; el += 8 * time.Millisecond {
			tt.Advance(8 * time.Millisecond)
			tt.Frame()
		}
		r, ok := tt.Find("Alma")
		if !ok {
			t.Fatal("no Alma card")
		}
		return r.H
	}
	rest := settle()
	if !w3On() {
		t.Fatal("POI's chrome is not on")
	}
	a.current = "main"
	if open := settle(); open != rest {
		t.Fatalf("under POI her card went from %v to %v tall as her conversation opened", rest, open)
	}
	if dir := os.Getenv("SB_PERS_SHOTS"); dir != "" {
		f, _ := os.Create(filepath.Join(dir, "poi-open.png"))
		_ = png.Encode(f, tt.Image())
		f.Close()
	}
}

// With Settings → Chat → Companion persona off there is no card for
// Alma: her main conversation is a row among the chats, and turning it
// back on brings the card back (Discord: flydreamu2).
func TestSidebarPersonalCardOffWithoutCompanion(t *testing.T) {
	a, _ := liveApp()
	now := time.Now().UTC().Format(time.RFC3339)
	a.threads = append(a.threads,
		api.Thread{ID: "main", Title: "Morning plans", UpdatedAt: now},
		api.Thread{ID: "t3", Title: "Other chat", UpdatedAt: now})
	a.sidebarShown = true
	a.sb.pers = sbPersonal{id: "main", asked: true}
	a.settingsTree = map[string]any{"chat": map[string]any{"companionEnabled": false}}
	a.sbTouch()
	tt := ui.NewTester(a.View, 1200, 800)
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	if a.persCardShown() {
		t.Fatal("a card for Alma with Companion persona off")
	}
	if n := len(a.sbVisible()); n != 3 {
		t.Fatalf("%d chats, want 3 with her main conversation as a row", n)
	}
	if !tt.HasText("Other chat") {
		t.Fatal("the other chats are gone")
	}

	a.settingsTree = map[string]any{"chat": map[string]any{"companionEnabled": true}}
	tt.Frame()
	tt.Frame()
	if !a.persCardShown() {
		t.Fatal("no card once Companion persona is back on")
	}
	if n := len(a.sbVisible()); n != 2 {
		t.Fatalf("%d chats under the card, want 2", n)
	}

	// The card has a switch of its own: off hides it with Companion
	// persona on, on keeps it with Companion persona off (Discord:
	// flydreamu2).
	a.settingsTree = map[string]any{"chat": map[string]any{"companionEnabled": true, "sidebarAlmaCard": false}}
	tt.Frame()
	tt.Frame()
	if a.persCardShown() || len(a.sbVisible()) != 3 {
		t.Fatal("the card stays with its switch off")
	}
	a.settingsTree = map[string]any{"chat": map[string]any{"companionEnabled": false, "sidebarAlmaCard": true}}
	tt.Frame()
	tt.Frame()
	if !a.persCardShown() || len(a.sbVisible()) != 2 {
		t.Fatal("no card with its switch on and Companion persona off")
	}
}

// While she works the arc round her ring and her rocking head say so; the
// row's ordinary braille spinner is not beside her too (Discord: WuSix).
func TestSidebarPersonalWorkingHasNoSpinner(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("en")
	defer i18n.SetLanguage(prev)
	a, _ := liveApp()
	now := time.Now().UTC().Format(time.RFC3339)
	a.threads = append(a.threads, api.Thread{ID: "main", Title: "Morning plans", UpdatedAt: now})
	a.sidebarShown = true
	a.sb.pers = sbPersonal{id: "main", asked: true}
	a.generating = map[string]bool{"main": true}
	a.sbTouch()
	tt := ui.NewTester(a.View, 1100, 720)
	for i := 0; i < 5; i++ {
		tt.Advance(40 * time.Millisecond)
		tt.Frame()
	}
	if _, ok := tt.Find("Alma"); !ok {
		t.Fatal("no Alma card")
	}
	if _, ok := tt.Find("Working"); ok {
		t.Fatal("the row's spinner is beside her while she works")
	}
	// Under less motion the arc holds still, so the spinner is back.
	a.generating = map[string]bool{"main": true}
	a.sbTouch()
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Advance(40 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("Working"); !ok {
		t.Fatal("no spinner beside her under less motion")
	}
}

func TestPersonalThreadNameFollowsRenamedDefaultBot(t *testing.T) {
	application, _ := liveApp()
	now := time.Now().UTC().Format(time.RFC3339)
	application.threads = append(application.threads, api.Thread{ID: "main", Title: "Alma", UpdatedAt: now})
	application.sb.pers = sbPersonal{id: "main", asked: true}
	application.current = "main"
	application.state("main").data = &api.ThreadWithMessages{Thread: application.threads[1]}
	application.bots.bots = []api.BotProfile{{ID: "alma", Slug: "alma", Name: "大肥鱼", IsDefault: true, Enabled: true}}
	application.sbTouch()

	if got := application.threadName(&application.threads[1]); got != "大肥鱼" {
		t.Errorf("threadName(main) = %q, want 大肥鱼", got)
	}
	if got := application.persTitle("main", "Alma"); got != "大肥鱼" {
		t.Errorf("persTitle(main) = %q, want 大肥鱼", got)
	}
	if got := application.ux22WindowTitle(); got != "大肥鱼" {
		t.Errorf("ux22WindowTitle() = %q, want 大肥鱼", got)
	}
	if got := application.c4PipLabel("main"); got != "大肥鱼" {
		t.Errorf("c4PipLabel(main) = %q, want 大肥鱼", got)
	}
	if got := application.artAgentThreadTitle("main"); got != "大肥鱼" {
		t.Errorf("artAgentThreadTitle(main) = %q, want 大肥鱼", got)
	}
	if got := application.cronPostBackLabel("send", "main"); !strings.Contains(got, "大肥鱼") {
		t.Errorf("cronPostBackLabel(send, main) = %q, want 大肥鱼", got)
	}

	for _, shown := range []bool{true, false} {
		application.sidebarShown = shown
		application.sbTouch()
		tester := ui.NewTester(application.View, 1200, 800)
		for step := 0; step < 80; step++ {
			tester.Advance(8 * time.Millisecond)
			tester.Frame()
		}
		if _, ok := tester.Find("大肥鱼"); !ok {
			t.Errorf("sidebarShown=%v: renamed bot name 大肥鱼 not found in %q", shown, tester.Texts())
		}
	}

	// With the Alma sidebar card disabled, the main conversation row in the
	// sidebar also shows the renamed bot's name instead of the stale "Alma" title.
	application.sidebarShown = true
	application.settingsTree = map[string]any{"chat": map[string]any{"sidebarAlmaCard": false}}
	for _, mode := range []string{"", "project", "gtd"} {
		application.sidebarMode = mode
		application.sbTouch()
		tester := ui.NewTester(application.View, 1200, 800)
		for step := 0; step < 5; step++ {
			tester.Advance(16 * time.Millisecond)
			tester.Frame()
		}
		if !tester.HasText("大肥鱼") {
			t.Errorf("card off, mode=%q: sidebar row missing 大肥鱼 in %q", mode, tester.Texts())
		}
	}

	// Blank or whitespace-only bot name falls back to the default personal name.
	application.bots.bots[0].Name = "   "
	if got := application.threadName(&application.threads[1]); got != "Alma" {
		t.Errorf("blank default bot name gave %q, want Alma", got)
	}
}
