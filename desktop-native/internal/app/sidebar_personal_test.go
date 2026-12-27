package app

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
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

// When the default bot has an uploaded custom picture, the personal sidebar
// card renders that picture instead of the built-in animated mascot, while
// preserving click/ring behavior, surviving reconnect/startup races, and
// falling back to the mascot when no picture is set or the image is unavailable.
func TestSidebarPersonalCustomPicture(t *testing.T) {
	botPicsForget()
	t.Cleanup(botPicsForget)

	encodeSolid := func(c color.NRGBA) ([]byte, ui.ImageSource) {
		img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
		for y := range 64 {
			for x := range 64 {
				img.SetNRGBA(x, y, c)
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		src, err := ui.DecodeImage(buf.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		return buf.Bytes(), src
	}

	greenBytes, greenImg := encodeSolid(color.NRGBA{30, 200, 90, 255})
	blueBytes, _ := encodeSolid(color.NRGBA{30, 90, 220, 255})

	// Transparent PNG with a solid magenta center dot so edges show mascotDisc.
	trans := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := 20; y < 44; y++ {
		for x := 20; x < 44; x++ {
			trans.SetNRGBA(x, y, color.NRGBA{220, 40, 180, 255})
		}
	}
	var transBuf bytes.Buffer
	if err := png.Encode(&transBuf, trans); err != nil {
		t.Fatal(err)
	}
	transImg, err := ui.DecodeImage(transBuf.Bytes())
	if err != nil {
		t.Fatal(err)
	}

	const (
		picWriter = "11111111111111111111111111111111"
		picA      = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		picB      = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		picTrans  = "cccccccccccccccccccccccccccccccc"
		pic404    = "dddddddddddddddddddddddddddddddd"
		picRetry  = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
		picRace   = "ffffffffffffffffffffffffffffffff"
	)
	writerToken := "f:pebble:calm:" + picWriter
	picAToken := "f:pebble:calm:" + picA
	picBToken := "f:pebble:calm:" + picB
	picTransToken := "f:pebble:calm:" + picTrans
	pic404Token := "f:pebble:calm:" + pic404
	picRetryToken := "f:pebble:calm:" + picRetry
	picRaceToken := "f:pebble:calm:" + picRace
	plainToken := "f:pebble:calm"
	emojiToken := "🦊"
	badToken := "f:pebble:calm:not-a-valid-hash"
	extraToken := "f:pebble:calm:" + picA + ":extra"

	drain := func(ch chan func(), d time.Duration, cond func() bool) bool {
		end := time.Now().Add(d)
		for time.Now().Before(end) {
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

	// 1. Unit checks on sbPersonalPicture selection rules.
	a, _ := liveApp()
	ch := make(chan func(), 256)
	a.post = func(fn func()) {
		select {
		case ch <- fn:
		default:
		}
	}
	if got, _ := a.sbPersonalPicture(); got != "" {
		t.Fatalf("empty bots: got %q, want empty", got)
	}
	a.bots.bots = []api.BotProfile{
		{ID: "writer", Slug: "writer", Name: "Writer", IsDefault: false, Enabled: true, Avatar: &writerToken},
		{ID: "alma", Slug: "alma", Name: "Alma", IsDefault: true, Enabled: true, Avatar: &plainToken},
	}
	for name, tok := range map[string]string{
		"geometric": plainToken,
		"emoji":     emojiToken,
		"invalid":   badToken,
		"extra":     extraToken,
	} {
		v := tok
		a.bots.bots[1].Avatar = &v
		if got, _ := a.sbPersonalPicture(); got != "" {
			t.Fatalf("%s avatar: got %q, want empty", name, got)
		}
	}
	a.bots.bots[1].Avatar = &picAToken
	a.bots.bots[1].Enabled = false
	if got, _ := a.sbPersonalPicture(); got != "" {
		t.Fatalf("disabled default bot: got %q, want empty", got)
	}
	a.bots.bots[1].Enabled = true
	if got, _ := a.sbPersonalPicture(); got != picA {
		t.Fatalf("enabled default bot picture: got %q, want %q", got, picA)
	}

	// 2. Cached picture renders vivid pixels, skips mascot allocation, keeps click.
	botPictureKeep(picA, greenImg)
	now := time.Now().UTC().Format(time.RFC3339)
	a.threads = append(a.threads, api.Thread{ID: "main", Title: "Morning plans", UpdatedAt: now})
	a.sidebarShown = true
	a.sb.pers = sbPersonal{id: "main", asked: true}
	a.sbTouch()
	tt := ui.NewTester(a.View, 1100, 720)
	for range 4 {
		tt.Frame()
	}
	card, ok := tt.Find("Alma")
	if !ok {
		t.Fatal("no Alma card with custom picture")
	}
	if a.sb.pers.mascot != nil {
		t.Fatal("allocated animated mascot state while custom picture is cached")
	}
	rendered := tt.Image()
	r, g, b, _ := rendered.At(int(card.X+card.W/2), int(card.Y+card.H/2)).RGBA()
	if !(g>>8 > 140 && g > r*2 && g > b*2) {
		t.Fatalf("card center pixel (%d,%d,%d) does not match green picture", r>>8, g>>8, b>>8)
	}
	tt.ClickAt(card.X+card.W/2, card.Y+card.H/2)
	tt.Frame()
	if a.current != "main" {
		t.Fatalf("clicking custom-picture Alma card opened %q, want main", a.current)
	}

	// Transparent PNG under a SquareCorners theme (win98) keeps circular
	// clipping (ForceRadius) and shows mascotDisc behind transparent pixels.
	botPictureKeep(picTrans, transImg)
	a.current = ""
	a.bots.bots[1].Avatar = &picTransToken
	a.settingsTree = map[string]any{"themeConfig": map[string]any{"lightTheme": "win98"}}
	if _, u := a.tcPalette(false); u == nil || !u.SquareCorners {
		t.Fatal("win98 theme did not enable SquareCorners")
	}
	a.sbTouch()
	for range 45 {
		tt.Advance(8 * time.Millisecond)
		tt.Frame()
	}
	card, ok = ui.Rect{}, false
	for _, r := range tt.FindAll("Alma") {
		if r.W < 300 && r.H >= sbMascotSize {
			card, ok = r, true
			break
		}
	}
	if !ok {
		t.Fatal("no Alma sidebar card with transparent picture under win98")
	}
	rendered = tt.Image()
	cx, cy := card.X+card.W/2, card.Y+card.H/2
	r, g, b, _ = rendered.At(int(cx), int(cy)).RGBA()
	if !(r>>8 > 160 && b>>8 > 120 && g>>8 < 100) {
		t.Fatalf("transparent PNG center pixel (%d,%d,%d) does not match magenta dot", r>>8, g>>8, b>>8)
	}
	// Transparent pixel inside the disc (outside the 24/64 center square) shows
	// mascotDisc (#e9e9ee in light theme), while a corner of the bounding square
	// outside the circular clip stays on the win98 sidebar background, not mascotDisc.
	rad := float32(sbMascotSize) / 2
	er, eg, eb, _ := rendered.At(int(cx+rad*0.72), int(cy)).RGBA()
	if !(absDiff(er>>8, 0xe9) <= 8 && absDiff(eg>>8, 0xe9) <= 8 && absDiff(eb>>8, 0xee) <= 8) {
		t.Fatalf("transparent PNG disc edge pixel (%d,%d,%d) does not show mascotDisc (#e9e9ee)", er>>8, eg>>8, eb>>8)
	}
	cr, cg, cb, _ := rendered.At(int(cx+rad*0.92), int(cy+rad*0.92)).RGBA()
	if absDiff(cr>>8, 0xe9) <= 4 && absDiff(cg>>8, 0xe9) <= 4 && absDiff(cb>>8, 0xee) <= 4 {
		t.Fatalf("bounding-square corner pixel (%d,%d,%d) matches mascotDisc; circular clip failed under SquareCorners", cr>>8, cg>>8, cb>>8)
	}
	a.settingsTree = nil

	// 3. Clearing back to geometric restores the built-in mascot.
	a.bots.bots[1].Avatar = &plainToken
	a.sbTouch()
	tt.Frame()
	tt.Frame()
	if a.sb.pers.mascot == nil {
		t.Fatal("mascot did not return after clearing custom picture")
	}

	// 4. Uncached picture while offline falls back cleanly to mascot.
	botPicsForget()
	a.sb.pers.mascot = nil
	a.bots.bots[1].Avatar = &picAToken
	a.client = nil
	a.sbTouch()
	tt.Frame()
	tt.Frame()
	if a.sb.pers.mascot == nil {
		t.Fatal("offline uncached picture did not fall back to mascot")
	}

	// 5. Connected server: in-flight placeholder, 404 fallback, botPut A->B
	// with late A delivery, B1 reconnect retry, and B2 startup roster race.
	botPicsForget()
	a.sb.pers.mascot = nil
	a.bots.picAsked = nil

	var mu sync.Mutex
	fetches := map[string]int{}
	failRetry := true
	failRoster := true
	rosterAvatar := picRaceToken
	releaseA := make(chan struct{})
	enteredA := make(chan struct{})
	var enteredAOnce sync.Once
	releaseRooms := make(chan struct{})
	roomsEntered := make(chan struct{})
	var roomsOnce sync.Once
	unblockA := sync.OnceFunc(func() { close(releaseA) })
	unblockRooms := sync.OnceFunc(func() { close(releaseRooms) })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/api/bots":
			mu.Lock()
			fail := failRoster
			av := rosterAvatar
			mu.Unlock()
			if fail {
				http.Error(w, "starting", http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"bots":[{"id":"alma","slug":"alma","name":"Alma","isDefault":true,"enabled":true,"avatar":%q}],"proposals":[]}`, av)
		case "/api/rooms":
			roomsOnce.Do(func() { close(roomsEntered) })
			select {
			case <-releaseRooms:
			case <-req.Context().Done():
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"rooms":[]}`))
		case "/api/bot-templates":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"templates":[]}`))
		case "/api/groups/targets":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"targets":[],"memberships":[],"bindings":[]}`))
		case "/api/threads":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"threads":[]}`))
		case "/api/bots/pictures/" + picA:
			mu.Lock()
			fetches[picA]++
			mu.Unlock()
			enteredAOnce.Do(func() { close(enteredA) })
			select {
			case <-releaseA:
			case <-req.Context().Done():
				return
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(greenBytes)
		case "/api/bots/pictures/" + picB:
			mu.Lock()
			fetches[picB]++
			mu.Unlock()
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(blueBytes)
		case "/api/bots/pictures/" + picRetry:
			mu.Lock()
			fetches[picRetry]++
			fail := failRetry
			mu.Unlock()
			if fail {
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(greenBytes)
		case "/api/bots/pictures/" + picRace:
			mu.Lock()
			fetches[picRace]++
			mu.Unlock()
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(greenBytes)
		case "/api/bots/pictures/" + pic404:
			mu.Lock()
			fetches[pic404]++
			mu.Unlock()
			http.NotFound(w, req)
		default:
			http.NotFound(w, req)
		}
	}))
	defer srv.Close()
	defer unblockA()
	defer unblockRooms()

	a.client = api.NewClient(srv.URL)
	a.connected = true

	// 5a. Connected HTTP 404 falls back to mascot without hanging.
	a.bots.bots = []api.BotProfile{{ID: "alma", Slug: "alma", Name: "Alma", IsDefault: true, Enabled: true, Avatar: &pic404Token}}
	a.bots.loaded = true
	a.sbTouch()
	tt.Frame()
	if !drain(ch, 3*time.Second, func() bool {
		_, coming := botPicture(pic404)
		mu.Lock()
		n := fetches[pic404]
		mu.Unlock()
		return n == 1 && !coming
	}) {
		t.Fatal("404 picture fetch did not settle")
	}
	tt.Frame()
	if a.sb.pers.mascot == nil {
		t.Fatal("connected HTTP 404 picture did not fall back to mascot")
	}

	// 5b. botPut starts fetching A; a reconnect (clearing picAsked) while A is
	// still in flight must deduplicate (|| coming) instead of issuing a second
	// HTTP GET. Then botPut transitions A -> B; late A cannot overwrite B's
	// rendered blue pixels.
	a.sb.pers.mascot = nil
	a.botPut(&api.BotProfile{ID: "alma", Slug: "alma", Name: "Alma", IsDefault: true, Enabled: true, Avatar: &picAToken})
	select {
	case <-enteredA:
	case <-time.After(3 * time.Second):
		t.Fatal("picture A fetch did not start")
	}
	tt.Frame()
	if a.sb.pers.mascot != nil {
		t.Fatal("flashed mascot while picture A fetch is in flight")
	}
	// Clear picAsked via reconnect path while A is still blocked in flight:
	// botPicNeed must skip issuing a duplicate GET while coming == true.
	a.bots.picAsked = nil
	a.botPicNeed(&picAToken)
	tt.Frame()
	mu.Lock()
	aCount := fetches[picA]
	mu.Unlock()
	if aCount != 1 {
		t.Fatalf("in-flight picture A fetched %d times during reconnect, want 1", aCount)
	}
	a.botPut(&api.BotProfile{ID: "alma", Slug: "alma", Name: "Alma", IsDefault: true, Enabled: true, Avatar: &picBToken})
	if !drain(ch, 3*time.Second, func() bool { img, _ := botPicture(picB); return img != nil }) {
		t.Fatal("picture B did not finish loading")
	}
	// Now let A finish late.
	unblockA()
	if !drain(ch, 3*time.Second, func() bool { img, _ := botPicture(picA); return img != nil }) {
		t.Fatal("late picture A did not complete")
	}
	tt.Frame()
	card, ok = tt.Find("Alma")
	if !ok {
		t.Fatal("no Alma card after A->B transition")
	}
	rendered = tt.Image()
	r, g, b, _ = rendered.At(int(card.X+card.W/2), int(card.Y+card.H/2)).RGBA()
	if !(b>>8 > 150 && b > r*2 && b > g*2) {
		t.Fatalf("after A->B with late A, center pixel (%d,%d,%d) is not blue", r>>8, g>>8, b>>8)
	}

	// 5c. B1 regression: failed picture fetch retries after reconnect without
	// clearing picAsked manually.
	a.sb.pers.mascot = nil
	mu.Lock()
	rosterAvatar = picRetryToken
	failRoster = false
	failRetry = true
	mu.Unlock()
	a.botPut(&api.BotProfile{ID: "alma", Slug: "alma", Name: "Alma", IsDefault: true, Enabled: true, Avatar: &picRetryToken})
	if !drain(ch, 3*time.Second, func() bool {
		_, coming := botPicture(picRetry)
		mu.Lock()
		n := fetches[picRetry]
		mu.Unlock()
		return n == 1 && !coming
	}) {
		t.Fatal("initial failing picture fetch did not settle")
	}
	tt.Frame()
	if a.sb.pers.mascot == nil {
		t.Fatal("failed picture fetch did not fall back to mascot")
	}
	// Server recovers and socket reconnects via refreshAll().
	unblockRooms()
	mu.Lock()
	failRetry = false
	mu.Unlock()
	a.sb.pers.mascot = nil
	a.refreshAll()
	if !drain(ch, 3*time.Second, func() bool { img, _ := botPicture(picRetry); return img != nil }) {
		t.Fatal("B1: picture did not retry and load after refreshAll reconnect")
	}
	tt.Frame()
	card, ok = tt.Find("Alma")
	if !ok {
		t.Fatal("no Alma card after B1 reconnect")
	}
	rendered = tt.Image()
	r, g, b, _ = rendered.At(int(card.X+card.W/2), int(card.Y+card.H/2)).RGBA()
	if !(g>>8 > 140 && g > r*2 && g > b*2) {
		t.Fatalf("B1 post-reconnect center pixel (%d,%d,%d) does not match green picture", r>>8, g>>8, b>>8)
	}

	// 5d. B2 regression: startup botsRefresh hits 503 on /api/bots while
	// /api/rooms is still in flight; refreshAll arrives during loading==true
	// and must queue a follow-up refresh that discovers the uploaded picture.
	a2, _ := liveApp()
	ch2 := make(chan func(), 128)
	a2.post = func(fn func()) { ch2 <- fn }
	a2.client = api.NewClient(srv.URL)
	a2.connected = true
	a2.threads = append(a2.threads, api.Thread{ID: "main", Title: "Morning plans", UpdatedAt: now})
	a2.sidebarShown = true
	a2.sb.pers = sbPersonal{id: "main", asked: true}
	a2.sbTouch()

	// Reset room gate for the startup race test.
	releaseRooms2 := make(chan struct{})
	roomsEntered2 := make(chan struct{})
	var roomsOnce2 sync.Once
	unblockRooms2 := sync.OnceFunc(func() { close(releaseRooms2) })

	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/api/bots":
			mu.Lock()
			fail := failRoster
			mu.Unlock()
			if fail {
				http.Error(w, "starting", http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"bots":[{"id":"alma","slug":"alma","name":"Alma","isDefault":true,"enabled":true,"avatar":%q}],"proposals":[]}`, picRaceToken)
		case "/api/rooms":
			roomsOnce2.Do(func() { close(roomsEntered2) })
			select {
			case <-releaseRooms2:
			case <-req.Context().Done():
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"rooms":[]}`))
		case "/api/bot-templates":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"templates":[]}`))
		case "/api/groups/targets":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"targets":[],"memberships":[],"bindings":[]}`))
		case "/api/threads":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"threads":[]}`))
		case "/api/bots/pictures/" + picRace:
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(greenBytes)
		default:
			http.NotFound(w, req)
		}
	}))
	defer srv2.Close()
	defer unblockRooms2()
	a2.client = api.NewClient(srv2.URL)

	// Render the visible startup card while /api/bots returns 503 (drawing the
	// mascot and starting the initial sidebar botsRefresh), then verify that
	// refreshAll() arriving while loading==true discovers picRace and redraws
	// the visible card green.
	mu.Lock()
	failRoster = true
	mu.Unlock()
	tt2 := ui.NewTester(a2.View, 1100, 720)
	tt2.Frame()
	if a2.sb.pers.mascot == nil {
		t.Fatal("B2: startup card did not render mascot before roster arrival")
	}
	a2.botsRefresh() // no-op if sidebar already started it, ensures fetch is running
	select {
	case <-roomsEntered2:
	case <-time.After(3 * time.Second):
		t.Fatal("initial botsRefresh did not reach /api/rooms")
	}
	// Now server is ready and socket connects while botsRefresh is still loading.
	mu.Lock()
	failRoster = false
	mu.Unlock()
	a2.refreshAll()
	unblockRooms2()

	if !drain(ch2, 3*time.Second, func() bool {
		id, _ := a2.sbPersonalPicture()
		img, _ := botPicture(picRace)
		return id == picRace && img != nil
	}) {
		t.Fatal("B2: follow-up refresh after reconnect did not discover default bot picture")
	}
	tt2.Frame()
	card2, ok := tt2.Find("Alma")
	if !ok {
		t.Fatal("B2: no Alma card after roster discovery")
	}
	rendered2 := tt2.Image()
	r2, g2, b2, _ := rendered2.At(int(card2.X+card2.W/2), int(card2.Y+card2.H/2)).RGBA()
	if !(g2>>8 > 140 && g2 > r2*2 && g2 > b2*2) {
		t.Fatalf("B2: visible startup card did not redraw with green picture (%d,%d,%d)", r2>>8, g2>>8, b2>>8)
	}
}

func absDiff(a, b uint32) uint32 {
	if a > b {
		return a - b
	}
	return b - a
}
