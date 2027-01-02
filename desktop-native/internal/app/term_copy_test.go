package app

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func termClipboardHere(t *testing.T) func() []string {
	var mu sync.Mutex
	var got []string
	old := termClipboard
	termClipboard = func(text string) error {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, text)
		return nil
	}
	t.Cleanup(func() { termClipboard = old })
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(got)
	}
}

// What a program in Alma's own terminal copies goes on the clipboard, when
// the user just used that terminal.
func TestArtTermProgramCopies(t *testing.T) {
	got := termClipboardHere(t)
	ss := &artTermSession{vt: newVT(40, 6)}
	osc := func(to, text string) []byte {
		return []byte("\x1b]52;" + to + ";" + base64.StdEncoding.EncodeToString([]byte(text)) + "\x07$ ")
	}
	ss.write(osc("c", "nobody is there"))
	ss.used = time.Now().Add(-termCopyFresh - time.Second)
	ss.write(osc("c", "they left"))
	if g := got(); len(g) != 0 {
		t.Fatalf("copied %q with nobody at the terminal", g)
	}
	ss.used = time.Now()
	ss.write(osc("c", "第一行\nline 2"))
	ss.write([]byte("\x1b]52;c;?\x07\x1b]52;c;!!\x07"))
	ss.write(osc("p", "a selection"))
	ss.write(osc("", "from tmux"))
	if g := got(); !slices.Equal(g, []string{"第一行\nline 2", "from tmux"}) {
		t.Fatalf("copied %q", g)
	}
	if len(ss.vt.reply) != 0 {
		t.Fatalf("answered %q: the clipboard is not the program's to read", ss.vt.reply)
	}
	if s := ss.vt.Text(0, 0, 5, 39); s == "" {
		t.Fatal("the output after a copy is gone")
	}
}

// A program in a Herdr terminal that takes the mouse: the drag goes to it,
// it copies, and the text is on this computer's clipboard
// (yetone/alma-releases#1145).
func TestHdtProgramCopies(t *testing.T) {
	got := termClipboardHere(t)
	next := make(chan string, 8)
	asked := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws/herdr/screen" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"result":{}}`))
			return
		}
		asked <- r.URL.Query().Get("copy")
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		gone := make(chan struct{})
		go func() {
			defer close(gone)
			for {
				if _, _, err := c.Read(r.Context()); err != nil {
					return
				}
			}
		}()
		for {
			select {
			case m := <-next:
				if c.Write(r.Context(), websocket.MessageText, []byte(m)) != nil {
					return
				}
			case <-gone:
				return
			}
		}
	}))
	defer srv.Close()

	pane := &hdtPane{HostID: herdr.LocalHostID, HostName: "This Mac", ID: "p1", AgentStatus: "idle", Backend: &herdr.Backend{HostID: herdr.LocalHostID, Base: srv.URL}}
	theme.RegisterFonts()
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	posted := make(chan func(), 1024)
	a := &App{themeSetting: "light", post: func(fn func()) { posted <- fn }}
	tt := ui.NewTester(func(c *ui.Context) {
		pal := a.palette(c)
		ui.Column(c).Fill().Background(pal.Background).TextColor(pal.Foreground).Children(func() { a.hdtScreen(c, pal, pane) })
	}, 800, 420)
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); !ok(); {
			if time.Now().After(end) {
				t.Fatal(what)
			}
			select {
			case fn := <-posted:
				fn()
			case <-time.After(5 * time.Millisecond):
				tt.Frame()
			}
		}
		tt.Frame()
	}
	tt.Frame()
	if c := <-asked; c != "1" {
		t.Fatalf("the view doesn't ask for copies (copy=%q)", c)
	}
	// The screen after a copy says when the copy was handled.
	next <- `{"type":"clipboard","text":"not asked for"}`
	next <- `{"type":"screen","seq":1,"cols":70,"rows":3,"read":{"text":"pick some of this text\nor this\n","mouse":{"tracking":"any","sgr":true}},"cursor":{"row":2,"col":0,"visible":true}}`
	st := a.hdt().screens[pane.HostID+"|"+pane.ID]
	until("the screen never came", func() bool { return st.appMouse != nil })
	// The text stands at the foot of the view.
	row := func() float32 { return st.top + st.metrics.lh/2 }
	tt.Move(60, row())
	tt.Frame()
	next <- `{"type":"clipboard","text":"the pointer only passed"}`
	next <- `{"type":"screen","seq":2,"cols":70,"rows":3,"read":{"text":"two\n","mouse":{"tracking":"any","sgr":true}}}`
	until("the second screen never came", func() bool { return st.feed.State().Text == "two" })
	if g := got(); len(g) != 0 {
		t.Fatalf("copied %q before the terminal was used", g)
	}
	tt.ClickAt(80, row())
	tt.Frame()
	next <- `{"type":"clipboard","text":"some of this"}`
	until("what the program copied is not on the clipboard", func() bool { return slices.Equal(got(), []string{"some of this"}) })
}
