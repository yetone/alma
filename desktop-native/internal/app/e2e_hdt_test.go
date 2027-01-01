//go:build e2e

package app

// The herdr screen views (H3) against a fake herdr host serving the same
// fixtures as the Electron references (h3-out/hdt-ref.mjs): the local
// pane's colored screen, its scrollback, the remote screen and the docked
// simulator with its picker, light and dark.

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

type hdtFixtures struct {
	Screen  string `json:"screen"`
	History string `json:"history"`
	Sims    []any  `json:"sims"`
	// Mouse is the screen's read.mouse (nil: none), as a program that
	// asked for mouse reports.
	Mouse any `json:"-"`
	desk  []byte
	phone []byte
}

// hdtFixtureDir is h3-out: next to the copy locally, or testdata when the
// files were copied in.
func hdtLoadFixtures(t *testing.T) *hdtFixtures {
	t.Helper()
	dir := "testdata/hdt"
	raw, err := os.ReadFile(filepath.Join(dir, "fixtures.json"))
	if err != nil {
		t.Fatalf("fixtures: %v", err)
	}
	var f hdtFixtures
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	f.desk, _ = os.ReadFile(filepath.Join(dir, "desk.jpg"))
	f.phone, _ = os.ReadFile(filepath.Join(dir, "phone.jpg"))
	if len(f.desk) == 0 || len(f.phone) == 0 {
		t.Fatal("no stills")
	}
	return &f
}

// hdtFakeHost is a herdr host: the RPCs, the simulators and the sockets.
func hdtFakeHost(t *testing.T, f *hdtFixtures, onRPC ...func(method string, params map[string]any)) *httptest.Server {
	js := func(w http.ResponseWriter, v any) {
		w.Header().Set("content-type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	ws := func(w http.ResponseWriter, r *http.Request, msgs ...map[string]any) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx := r.Context()
		for _, m := range msgs {
			b, _ := json.Marshal(m)
			if c.Write(ctx, websocket.MessageText, b) != nil {
				return
			}
		}
		for {
			if _, _, err := c.Read(ctx); err != nil {
				return
			}
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/herdr/rpc", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		for _, fn := range onRPC {
			fn(body.Method, body.Params)
		}
		switch body.Method {
		case "pane.layout":
			js(w, map[string]any{"result": map[string]any{"layout": map[string]any{"panes": []any{map[string]any{"pane_id": "p1", "rect": map[string]any{"width": 90, "height": 30}}}}}})
		case "pane.read":
			text := f.Screen
			if body.Params["source"] == "recent" {
				text = f.History
			}
			rd := map[string]any{"text": text}
			if f.Mouse != nil && body.Params["source"] != "recent" {
				rd["mouse"] = f.Mouse
			}
			js(w, map[string]any{"result": map[string]any{"read": rd}})
		default:
			js(w, map[string]any{"result": map[string]any{}})
		}
	})
	mux.HandleFunc("/api/simulators", func(w http.ResponseWriter, r *http.Request) {
		js(w, map[string]any{"devices": f.Sims})
	})
	mux.HandleFunc("/ws/herdr/screen", func(w http.ResponseWriter, r *http.Request) {
		rd := map[string]any{"text": f.Screen}
		if f.Mouse != nil {
			rd["mouse"] = f.Mouse
		}
		ws(w, r, map[string]any{"type": "screen", "seq": 1, "cols": 90, "rows": 30, "read": rd})
	})
	mux.HandleFunc("/ws/screen", func(w http.ResponseWriter, r *http.Request) {
		ws(w, r, map[string]any{"type": "status", "bound": true, "width": 1440, "height": 900},
			map[string]any{"type": "frame", "data": base64.StdEncoding.EncodeToString(f.desk)})
	})
	mux.HandleFunc("/ws/simulator/", func(w http.ResponseWriter, r *http.Request) {
		ws(w, r, map[string]any{"type": "status", "state": "live", "name": "iPhone 17 Pro"},
			map[string]any{"type": "viewport", "width": 402, "height": 874},
			map[string]any{"type": "frame", "data": base64.StdEncoding.EncodeToString(f.phone)})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// hdtE2E is an App with nothing but the herdr views, a tester of w×h at
// 2x, and the pump that runs its posted work.
func hdtE2E(t *testing.T, w, h int, view func(a *App, c *ui.Context, p *theme.Palette)) (*App, *pump, *ui.Tester) {
	theme.RegisterFonts()
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	p := &pump{ch: make(chan func(), 1024)}
	a := &App{}
	a.post = p.post
	tt := ui.NewTester(func(c *ui.Context) {
		pal := a.palette(c)
		ui.Row(c).Fill().Background(pal.Background).TextColor(pal.Foreground).Children(func() { view(a, c, pal) })
	}, w, h)
	tt.SetScale(2)
	return a, p, tt
}

// hdtSettle runs posted work and frames for d.
func hdtSettle(p *pump, tt *ui.Tester, d time.Duration) {
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		select {
		case fn := <-p.ch:
			fn()
		case <-time.After(8 * time.Millisecond):
			tt.Advance(16 * time.Millisecond)
		}
	}
}

func TestE2EHdtScreen(t *testing.T) {
	f := hdtLoadFixtures(t)
	srv := hdtFakeHost(t, f)
	pane := &hdtPane{HostID: herdr.LocalHostID, HostName: "This Mac", ID: "p1", AgentStatus: "idle", Backend: &herdr.Backend{HostID: herdr.LocalHostID, Base: srv.URL}}
	a, p, tt := hdtE2E(t, 1014, 742, func(a *App, c *ui.Context, pal *theme.Palette) {
		ui.Column(c).Grow(1).FillHeight().Children(func() { a.hdtScreen(c, pal, pane) })
	})
	for _, scheme := range []string{"light", "dark"} {
		a.themeSetting = scheme
		tt.SetDark(scheme == "dark")
		p.until(t, "the screen", 10*time.Second, tt, func() bool {
			st := a.hdt().screens[pane.HostID+"|"+pane.ID]
			return st != nil && strings.Contains(st.feed.State().Text, "README.md")
		})
		tt.Move(2, 2)
		hdtSettle(p, tt, 600*time.Millisecond)
		shot(t, tt, "hdt-screen-"+scheme)
		// The wheel up reaches the scrollback.
		for i := 0; i < 6; i++ {
			tt.Scroll(300, 200, 0, -2000)
			hdtSettle(p, tt, 250*time.Millisecond)
		}
		hdtSettle(p, tt, 800*time.Millisecond)
		st := a.hdt().screens[pane.HostID+"|"+pane.ID]
		if st.history == nil || *st.history == "" {
			t.Errorf("%s: no scrollback after the wheel", scheme)
		}
		shot(t, tt, "hdt-screen-history-"+scheme)
		// A click on the prompt takes the keyboard: the reference's click
		// scrolls it into view (to the end, history kept), as here (m2).
		st.scrollY, st.pinned = st.maxY, true
		hdtSettle(p, tt, 120*time.Millisecond)
		tt.ClickAt(100, 652) // the cwd line, as the reference
		hdtSettle(p, tt, 400*time.Millisecond)
		if !st.focused {
			t.Errorf("%s: a click did not focus the terminal", scheme)
		}
		shot(t, tt, "hdt-screen-focused-"+scheme)
		tt.Key(0, ui.KeyEscape)
		tt.SetFocused(false)
		tt.SetFocused(true)
		tt.ClickAt(1000, 735) // off the text: blur
		hdtSettle(p, tt, 200*time.Millisecond)
		st.history, st.pinned = nil, true // the reference's next pass is a new page (m2)
		hdtSettle(p, tt, 200*time.Millisecond)
	}
}

// Escape in a focused herdr screen reaches the program in the pane (a
// coding agent's TUI cancels with it): the window's own Escape shortcut
// (view.go) used to take it first. Unfocused, the window keeps it.
func TestE2EHdtScreenEscape(t *testing.T) {
	f := hdtLoadFixtures(t)
	var mu sync.Mutex
	var keys []string
	srv := hdtFakeHost(t, f, func(method string, params map[string]any) {
		if method != "pane.send_keys" {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		for _, k := range params["keys"].([]any) {
			keys = append(keys, k.(string))
		}
	})
	sent := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), keys...)
	}
	pane := &hdtPane{HostID: herdr.LocalHostID, HostName: "This Mac", ID: "p1", AgentStatus: "idle", Backend: &herdr.Backend{HostID: herdr.LocalHostID, Base: srv.URL}}
	windowEsc, hide := 0, false
	a, p, tt := hdtE2E(t, 1014, 742, func(a *App, c *ui.Context, pal *theme.Palette) {
		if c.Shortcut(0, ui.KeyEscape) { // as App.shortcuts
			windowEsc++
		}
		if hide {
			return
		}
		ui.Column(c).Grow(1).FillHeight().Children(func() { a.hdtScreen(c, pal, pane) })
	})
	p.until(t, "the screen", 10*time.Second, tt, func() bool {
		st := a.hdt().screens[pane.HostID+"|"+pane.ID]
		return st != nil && strings.Contains(st.feed.State().Text, "README.md")
	})
	st := a.hdt().screens[pane.HostID+"|"+pane.ID]
	tt.ClickAt(100, 652)
	hdtSettle(p, tt, 300*time.Millisecond)
	if !st.focused {
		t.Fatal("a click did not focus the terminal")
	}
	tt.Key(0, ui.KeyEscape)
	p.until(t, "esc sent", 5*time.Second, tt, func() bool { return slices.Contains(sent(), "esc") })
	if windowEsc != 0 {
		t.Errorf("the window took the terminal's Escape (%d)", windowEsc)
	}
	if n := len(sent()); n != 1 {
		t.Errorf("sent %v, want one esc", sent())
	}
	// Alt+Escape, which the window does not claim, goes as a key too.
	tt.Key(ui.Alt, ui.KeyEscape)
	p.until(t, "alt+esc sent", 5*time.Second, tt, func() bool { return slices.Contains(sent(), "alt+esc") })

	// Without the terminal, Escape is the window's: the shortcut above
	// does take it.
	hide = true
	hdtSettle(p, tt, 200*time.Millisecond)
	before := len(sent())
	tt.Key(0, ui.KeyEscape)
	hdtSettle(p, tt, 300*time.Millisecond)
	if windowEsc != 1 {
		t.Errorf("the window's Escape ran %d times without the terminal, want 1", windowEsc)
	}
	if len(sent()) != before {
		t.Errorf("a hidden terminal sent %v", sent()[before:])
	}
}

// The clipboard in a herdr screen. On Windows and Linux (hdtCtrlCopies)
// Ctrl+C with a selection copies it and lets go of it instead of reaching
// the pane, where a coding agent's ^C clears its input, and is ^C again
// without one; Ctrl+Shift+C copies and Ctrl+Shift+V pastes. On macOS
// Command+C and Command+V are the Edit menu's and Ctrl+C is always ^C.
// The right-click menu copies and pastes on both.
func TestE2EHdtScreenClipboard(t *testing.T) {
	old := hdtCtrlCopies
	t.Cleanup(func() { hdtCtrlCopies = old })
	f := hdtLoadFixtures(t)
	var mu sync.Mutex
	var keys, texts []string
	srv := hdtFakeHost(t, f, func(method string, params map[string]any) {
		mu.Lock()
		defer mu.Unlock()
		switch method {
		case "pane.send_keys":
			for _, k := range params["keys"].([]any) {
				keys = append(keys, k.(string))
			}
		case "pane.send_text":
			texts = append(texts, params["text"].(string))
		}
	})
	sent := func() ([]string, []string) {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), keys...), append([]string(nil), texts...)
	}
	reset := func() {
		mu.Lock()
		defer mu.Unlock()
		keys, texts = nil, nil
	}
	pane := &hdtPane{HostID: herdr.LocalHostID, HostName: "This Mac", ID: "p1", AgentStatus: "idle", Backend: &herdr.Backend{HostID: herdr.LocalHostID, Base: srv.URL}}
	a, p, tt := hdtE2E(t, 1014, 742, func(a *App, c *ui.Context, pal *theme.Palette) {
		ui.Column(c).Grow(1).FillHeight().Children(func() { a.hdtScreen(c, pal, pane) })
	})
	p.until(t, "the screen", 10*time.Second, tt, func() bool {
		st := a.hdt().screens[pane.HostID+"|"+pane.ID]
		return st != nil && strings.Contains(st.feed.State().Text, "README.md")
	})
	st := a.hdt().screens[pane.HostID+"|"+pane.ID]
	tt.ClickAt(100, 652)
	hdtSettle(p, tt, 300*time.Millisecond)
	if !st.focused {
		t.Fatal("a click did not focus the terminal")
	}
	// selectWord double-clicks README in README.md.
	selectWord := func() (float32, float32) {
		t.Helper()
		hdtSettle(p, tt, 600*time.Millisecond) // past the last click's double-click time
		for r, rw := range st.rows {
			if i := strings.Index(string(rw.text), "README.md"); i >= 0 {
				i = len([]rune(string(rw.text)[:i])) + 3
				x := hdtPadX - st.scrollX + (rw.xs[i]+rw.xs[i+1])/2
				y := st.top - st.scrollY + (float32(r)+0.5)*st.metrics.lh
				tt.ClickAt(x, y)
				tt.ClickAt(x, y)
				hdtSettle(p, tt, 200*time.Millisecond)
				if got := st.selText(); got != "README" {
					t.Fatalf("a double click took %q", got)
				}
				return x, y
			}
		}
		t.Fatal("no README.md row")
		return 0, 0
	}
	quiet := func(what string) {
		t.Helper()
		hdtSettle(p, tt, 300*time.Millisecond)
		if k, x := sent(); len(k)+len(x) != 0 {
			t.Errorf("%s sent keys %q, text %q", what, k, x)
		}
	}
	const pasted = "one\ntwo"
	const bracketed = "\x1b[200~one\rtwo\x1b[201~"
	pastedText := func(what string) {
		t.Helper()
		p.until(t, what, 5*time.Second, tt, func() bool {
			_, x := sent()
			return slices.Contains(x, bracketed)
		})
		if k, _ := sent(); len(k) != 0 {
			t.Errorf("%s sent keys %q too", what, k)
		}
		reset()
	}

	// Windows and Linux.
	hdtCtrlCopies = true
	selectWord()
	reset()
	tt.SetClipboard("")
	tt.Key(ui.Ctrl, ui.KeyC)
	quiet("Ctrl+C on a selection")
	if got := tt.Clipboard(); got != "README" {
		t.Errorf("Ctrl+C on a selection copied %q", got)
	}
	if !st.sel.empty() {
		t.Error("Ctrl+C kept the selection")
	}
	tt.Key(ui.Ctrl, ui.KeyC)
	p.until(t, "^C without a selection", 5*time.Second, tt, func() bool { k, _ := sent(); return slices.Contains(k, "ctrl+c") })
	reset()

	selectWord()
	reset()
	tt.SetClipboard("")
	tt.Key(ui.Ctrl|ui.Shift, ui.KeyC)
	quiet("Ctrl+Shift+C")
	if got := tt.Clipboard(); got != "README" {
		t.Errorf("Ctrl+Shift+C copied %q", got)
	}
	tt.Key(ui.Ctrl|ui.Shift, ui.KeyC)
	quiet("Ctrl+Shift+C without a selection")
	tt.SetClipboard(pasted)
	tt.Key(ui.Ctrl|ui.Shift, ui.KeyV)
	pastedText("Ctrl+Shift+V")

	// The right-click menu: Copy only with a selection, Paste always, and
	// the opt-in to send right-clicks to a program that takes the mouse.
	tt.RightClickAt(100, 652)
	hdtSettle(p, tt, 100*time.Millisecond)
	if got := tt.Menu(); !slices.Equal(got, []string{"Copy", "Select All", "Paste", "-", "Send right-clicks to the program"}) {
		t.Fatalf("the menu is %q", got)
	}
	if err := tt.ChooseMenuItem("Copy"); err == nil {
		t.Error("Copy was enabled without a selection")
	}
	tt.CloseMenu()
	x, y := selectWord()
	reset()
	tt.SetClipboard("")
	tt.RightClickAt(x, y)
	hdtSettle(p, tt, 100*time.Millisecond)
	if err := tt.ChooseMenuItem("Copy"); err != nil {
		t.Fatal(err)
	}
	quiet("the menu's Copy")
	if got := tt.Clipboard(); got != "README" {
		t.Errorf("the menu's Copy copied %q", got)
	}
	tt.SetClipboard(pasted)
	tt.RightClickAt(x, y)
	hdtSettle(p, tt, 100*time.Millisecond)
	if err := tt.ChooseMenuItem("Paste"); err != nil {
		t.Fatal(err)
	}
	pastedText("the menu's Paste")
	// Select All, for a program that takes the drag (Discord: aicetwo31).
	tt.CloseMenu()
	tt.RightClickAt(x, y)
	hdtSettle(p, tt, 100*time.Millisecond)
	if err := tt.ChooseMenuItem("Select All"); err != nil {
		t.Fatal(err)
	}
	hdtSettle(p, tt, 100*time.Millisecond)
	tt.SetClipboard("")
	tt.Key(ui.Ctrl, ui.KeyC)
	quiet("Ctrl+C on Select All")
	if got := tt.Clipboard(); !strings.Contains(got, "README.md") || !strings.Contains(got, "\n") {
		t.Errorf("Select All then Ctrl+C copied %q", got)
	}

	// macOS: Ctrl+C is the program's, selection or not; Command+C and
	// Command+V are the Edit menu's.
	hdtCtrlCopies = false
	selectWord()
	reset()
	tt.Key(ui.Ctrl, ui.KeyC)
	p.until(t, "^C on a selection on macOS", 5*time.Second, tt, func() bool { k, _ := sent(); return slices.Contains(k, "ctrl+c") })
	selectWord()
	reset()
	tt.SetClipboard("")
	tt.Key(ui.Super, ui.KeyC) // the key itself, which the Edit menu takes first
	tt.Command("copy")
	quiet("Command+C")
	if got := tt.Clipboard(); got != "README" {
		t.Errorf("Command+C copied %q", got)
	}
	tt.SetClipboard(pasted)
	tt.Key(ui.Super, ui.KeyV)
	tt.Command("paste")
	pastedText("Command+V")

	// Mac browser keys arrive with MyGo's app-shortcut modifiers.
	oldWeb := hdtMacWeb
	t.Cleanup(func() { hdtMacWeb = oldWeb })
	hdtMacWeb, hdtCtrlCopies = true, true
	selectWord()
	reset()
	tt.SetClipboard("")
	tt.Key(ui.Ctrl, ui.KeyC)
	quiet("web Command+C")
	if got := tt.Clipboard(); got != "README" {
		t.Errorf("web Command+C copied %q", got)
	}
	tt.Key(ui.Super, ui.KeyC)
	p.until(t, "web Control+C with a selection", 5*time.Second, tt, func() bool { k, _ := sent(); return slices.Contains(k, "ctrl+c") })
	reset()
	tt.Key(ui.Ctrl, ui.KeyC)
	tt.Key(ui.Ctrl, ui.KeyD)
	quiet("web Command+C without a selection and Command+D")
	tt.Key(ui.Super, ui.KeyD)
	tt.Key(ui.Super, ui.KeyL)
	tt.Key(ui.Ctrl, ui.KeyLeft)
	p.until(t, "web control keys and Command+Left", 5*time.Second, tt, func() bool {
		k, _ := sent()
		return slices.Equal(k, []string{"ctrl+d", "ctrl+l", "ctrl+a"})
	})
}

func TestE2EHdtRemote(t *testing.T) {
	f := hdtLoadFixtures(t)
	srv := hdtFakeHost(t, f)
	pane := &hdtPane{HostID: "mini", HostName: "Studio Mac", ID: "p1", Remote: true, Backend: &herdr.Backend{HostID: "mini", Base: srv.URL}}
	a, p, tt := hdtE2E(t, 1014, 781, func(a *App, c *ui.Context, pal *theme.Palette) { // m2: the pane starts at y 39 in the reference
		ui.Column(c).Grow(1).FillHeight().Children(func() { a.hdtRemoteScreen(c, pal, pane, func() {}) })
	})
	for _, scheme := range []string{"light", "dark"} {
		a.themeSetting = scheme
		tt.SetDark(scheme == "dark")
		p.until(t, "the remote still", 10*time.Second, tt, func() bool {
			st := a.hdt().remotes[pane.HostID]
			return st != nil && st.img != nil
		})
		tt.Move(2, 2)
		hdtSettle(p, tt, 500*time.Millisecond)
		shot(t, tt, "hdt-remote-"+scheme)
	}
}

func TestE2EHdtDock(t *testing.T) {
	f := hdtLoadFixtures(t)
	srv := hdtFakeHost(t, f)
	pane := &hdtPane{HostID: "mini", HostName: "Studio Mac", ID: "p1", Remote: true, Backend: &herdr.Backend{HostID: "mini", Base: srv.URL}}
	a, p, tt := hdtE2E(t, 340, 781, func(a *App, c *ui.Context, pal *theme.Palette) {
		ui.Box(c).Grow(1)
		a.hdtSimulatorDock(c, pal, pane)
	})
	a.hdt().dock = &hdtDockPref{Host: "mini", UDID: "SIM1", Name: "iPhone 17 Pro"}
	for _, scheme := range []string{"light", "dark"} {
		a.themeSetting = scheme
		tt.SetDark(scheme == "dark")
		p.until(t, "the simulator still", 10*time.Second, tt, func() bool {
			st := a.hdt().sims[hdtSimKey("mini", "SIM1", false)]
			return st != nil && st.img != nil
		})
		tt.Move(2, 2)
		hdtSettle(p, tt, 500*time.Millisecond)
		shot(t, tt, "hdt-dock-"+scheme)
		if err := tt.Click("iPhone 17 Pro"); err != nil {
			t.Fatal(err)
		}
		p.until(t, "the picker", 10*time.Second, tt, func() bool { return tt.HasText("iPad Air 11-inch (M3)") })
		hdtSettle(p, tt, 400*time.Millisecond)
		shot(t, tt, "hdt-picker-"+scheme)
		tt.Key(0, ui.KeyEscape)
		hdtSettle(p, tt, 400*time.Millisecond)
		// The hardware menu.
		if err := tt.Click("Device buttons"); err != nil {
			t.Fatal(err)
		}
		hdtSettle(p, tt, 400*time.Millisecond)
		if !tt.HasText("Volume Up") || !tt.HasText("Shake") {
			t.Errorf("%s: hardware menu %q", scheme, tt.Texts())
		}
		shot(t, tt, "hdt-hardware-"+scheme)
		tt.Key(0, ui.KeyEscape)
		hdtSettle(p, tt, 400*time.Millisecond)
	}
}

func TestE2EHdtOSC52(t *testing.T) {
	tokens := make(chan float64, 8)
	writes := make(chan map[string]any, 8)
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws/herdr/screen" {
			_, _ = w.Write([]byte(`{"result":{}}`))
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx := r.Context()
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"screen","seq":1,"read":{"text":"$ "}}`))
		go func() {
			for {
				_, b, err := c.Read(ctx)
				if err != nil {
					return
				}
				var m map[string]any
				if json.Unmarshal(b, &m) == nil && m["type"] == "clipboard" {
					tokens <- m["focus"].(float64)
				}
			}
		}()
		for {
			select {
			case <-done:
				return
			case m := <-writes:
				b, _ := json.Marshal(m)
				if c.Write(ctx, websocket.MessageText, b) != nil {
					return
				}
			}
		}
	}))
	defer srv.Close()
	defer close(done)
	pane := &hdtPane{HostID: herdr.LocalHostID, ID: "hc:t1", Backend: &herdr.Backend{Base: srv.URL}}
	a, p, tt := hdtE2E(t, 1014, 742, func(a *App, c *ui.Context, pal *theme.Palette) {
		ui.Column(c).Grow(1).FillHeight().Children(func() { a.hdtScreen(c, pal, pane) })
	})
	tt.SetFocused(true)
	p.until(t, "screen", 5*time.Second, tt, func() bool {
		st := a.hdt().screens[pane.HostID+"|"+pane.ID]
		return st != nil && st.feed.State().Arrived
	})
	tt.SetClipboard("before")
	tt.ClickAt(100, 652)
	token := func() float64 {
		t.Helper()
		p.until(t, "focus update", 5*time.Second, tt, func() bool { return len(tokens) > 0 })
		return <-tokens
	}
	send := func(focus float64, text string) {
		writes <- map[string]any{"type": "clipboard", "focus": focus, "text": text}
	}
	first := token()
	tt.Key(0, ui.KeyEnter)
	send(first, "session-id")
	p.until(t, "live write", 5*time.Second, tt, func() bool { return tt.Clipboard() == "session-id" })
	send(first, "duplicate")
	hdtSettle(p, tt, 200*time.Millisecond)
	tt.SetFocused(false)
	if token() != 0 {
		t.Fatal("no blur")
	}
	send(first, "background")
	tt.SetFocused(true)
	if token() == first {
		t.Fatal("reused focus")
	}
	tt.Key(0, ui.KeyEnter)
	send(first, "stale")
	hdtSettle(p, tt, 200*time.Millisecond)
	if got := tt.Clipboard(); got != "session-id" {
		t.Fatalf("unexpected write %q", got)
	}
}
