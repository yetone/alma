package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// dockKeep is the window with five chats: a and b in one project, c in
// another, and m and n with no folder at all.
type dockKeep struct {
	t     *testing.T
	a     *App
	s     *artState
	tt    *ui.Tester
	calls chan func()
	slow  time.Duration // how long the server takes to say a chat's folder
}

func newDockKeep(t *testing.T) *dockKeep {
	t.Helper()
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage("en") })
	t.Setenv("ALMA_NATIVE_PREFS", t.TempDir()+"/ui-prefs.json")
	d := &dockKeep{t: t, calls: make(chan func(), 256)}
	folder := map[string]string{"a": "ws1", "b": "ws1", "c": "ws2"}
	var terms sync.Map
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		p := r.URL.Path
		if id, ok := strings.CutPrefix(p, "/api/threads/"); ok && !strings.Contains(id, "/") {
			time.Sleep(d.slow)
			ws := ""
			if f := folder[id]; f != "" {
				ws = `,"workspaceId":"` + f + `"`
			}
			fmt.Fprintf(w, `{"id":%q,"title":"Chat %s"%s,"messages":[]}`, id, id, ws)
			return
		}
		if rest, ok := strings.CutPrefix(p, "/api/workspaces/"); ok {
			ws, rest, _ := strings.Cut(rest, "/")
			file, one := strings.CutPrefix(rest, "files/")
			switch {
			case rest == "":
				fmt.Fprintf(w, `{"id":%q,"path":"/p/%s","name":%q}`, ws, ws, ws)
				return
			case rest == "files":
				fmt.Fprintf(w, `{"workspacePath":"/p/%s","files":[{"name":"one.txt","path":"one.txt","type":"file"},{"name":"two.txt","path":"two.txt","type":"file"}]}`, ws)
				return
			case one:
				fmt.Fprintf(w, `{"content":"inside %s of %s","language":"text","path":%q}`, file, ws, file)
				return
			}
		}
		switch th := r.URL.Query().Get("threadId"); p { // a terminal a chat, made when asked for
		case "/api/terminal/create":
			var in struct {
				ThreadID string `json:"threadId"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			terms.Store(in.ThreadID, true)
			fmt.Fprintf(w, `{"sessionId":"term-%s"}`, in.ThreadID)
			return
		case "/api/terminal/sessions":
			if _, ok := terms.Load(th); ok {
				fmt.Fprintf(w, `{"sessions":[{"id":"term-%s","name":"Terminal 1","threadId":%q,"workspaceId":"ws1"}]}`, th, th)
				return
			}
			_, _ = w.Write([]byte(`{"sessions":[]}`))
			return
		}
		if strings.HasSuffix(p, "s") { // lists
			_, _ = w.Write([]byte(`[]`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	d.start(srv.URL)
	return d
}

// start is Alma opened with the first chat on screen.
func (d *dockKeep) start(url string) {
	d.t.Helper()
	a, _ := liveApp()
	a.client = api.NewClient(url)
	a.post = func(fn func()) { d.calls <- fn }
	a.threads = nil
	now := time.Now().UTC().Format(time.RFC3339)
	for _, id := range []string{"a", "b", "c", "m", "n"} {
		th := api.Thread{ID: id, Title: "Chat " + id, UpdatedAt: now}
		a.threads = append(a.threads, th)
		a.state(id).data = &api.ThreadWithMessages{Thread: th}
	}
	a.current, a.sidebarShown = "a", true
	d.a, d.s = a, a.artS()
	d.tt = ui.NewTester(a.View, 1440, 900)
	d.bound("a")
}

// pump runs what the workers handed to the window's own thread.
func (d *dockKeep) pump() {
	for {
		select {
		case fn := <-d.calls:
			fn()
		default:
			return
		}
	}
}

func (d *dockKeep) frame() {
	d.pump()
	d.tt.Advance(20 * time.Millisecond)
	d.tt.Frame()
}

func (d *dockKeep) wait(what string, ok func() bool) {
	d.t.Helper()
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		d.frame()
		if ok() {
			return
		}
	}
	d.t.Fatalf("timed out waiting for %s", what)
}

func (d *dockKeep) bound(id string) {
	d.t.Helper()
	d.wait("the dock of "+id, func() bool { return d.s.threadID == id && !d.s.binding })
}

// chat goes to a chat from the sidebar, as a person does.
func (d *dockKeep) chat(id string) {
	d.t.Helper()
	if d.a.current != id {
		if err := d.tt.Click("Chat " + id); err != nil {
			d.t.Fatalf("%v; on screen: %v", err, d.tt.Texts())
		}
		if d.a.current != id {
			d.t.Fatalf("in %q, want %q", d.a.current, id)
		}
	}
	d.frame()
	d.bound(id)
}

// rest is a moment with nothing done, longer than a save waits.
func (d *dockKeep) rest() {
	for range 30 {
		d.frame()
	}
}

func (d *dockKeep) want(what string, open bool, tab string) {
	d.t.Helper()
	if d.s.open != open || open && d.s.tab != tab {
		d.t.Fatalf("%s: open %v on %q, want %v on %q", what, d.s.open, d.s.tab, open, tab)
	}
}

func (d *dockKeep) file(name string) {
	d.t.Helper()
	d.a.artOpen(artTabFiles)
	d.wait("the files", func() bool { return d.s.files.tree != nil })
	d.a.artOpenFile(name)
	d.shows(name)
}

func (d *dockKeep) shows(name string) {
	d.t.Helper()
	d.wait(name+" on screen", func() bool { return d.s.files.selected == name && d.s.files.pending == "" })
}

// Every chat's side panel is found as it was left there, whatever was done
// in the others (alma-releases#1050).
func TestEveryChatKeepsItsSidePanel(t *testing.T) {
	d := newDockKeep(t)
	d.file("one.txt")
	d.rest()

	d.chat("b")
	d.want("a chat it was never opened in", false, "")
	d.chat("a")
	d.want("back in the first", true, artTabFiles)
	d.shows("one.txt")

	// The same project, and another file of it.
	d.chat("b")
	d.file("two.txt")
	d.rest()
	d.chat("a")
	d.want("the first again", true, artTabFiles)
	d.shows("one.txt")
	d.chat("b")
	d.want("the second again", true, artTabFiles)
	d.shows("two.txt")

	// Another project, and left before the save had its 300ms.
	d.chat("c")
	d.want("another project's", false, "")
	d.a.artOpen(artTabCommit)
	d.frame()
	d.chat("a")
	d.want("the first, from another project", true, artTabFiles)
	d.shows("one.txt")
	d.chat("c")
	d.want("another project's again", true, artTabCommit)

	// Closed is kept too.
	d.chat("a")
	d.a.artSetOpen(false)
	d.rest()
	d.chat("b")
	d.want("the second, the first closed", true, artTabFiles)
	d.chat("a")
	d.want("the first, closed", false, "")
}

// A chat with no folder has its panel kept like any other.
func TestChatWithoutAFolderKeepsItsSidePanel(t *testing.T) {
	d := newDockKeep(t)
	d.chat("m")
	d.a.artOpen(artTabPreview)
	d.rest()
	d.chat("n")
	d.want("one it was never opened in", false, "")
	d.chat("a")
	d.want("one with a folder", false, "")
	d.chat("m")
	d.want("back", true, artTabPreview)
	d.a.artSetOpen(false)
	d.rest()
	d.chat("n")
	d.chat("m")
	d.want("closed", false, "")
}

// Going between chats of one project, the panel is there at once: it does
// not say it is preparing a folder that is on screen already. Nor does it
// flash the words for another project's, which is a moment away.
func TestSidePanelDoesNotFlashOnASwitch(t *testing.T) {
	d := newDockKeep(t)
	for _, id := range []string{"a", "b", "c"} {
		d.chat(id)
		d.a.artOpen(artTabFiles)
		d.wait("the files", func() bool { return d.s.files.tree != nil })
		d.rest()
	}
	d.chat("a")
	d.wait("the files", func() bool { return d.s.files.tree != nil })
	d.slow = 60 * time.Millisecond
	preparing := i18n.T("artifactsUi.preparingWorkspace", "")
	for _, id := range []string{"b", "c", "a"} {
		same := id == "b"
		d.a.navigate(id)
		for range 5 { // 100ms, and the answer is not in
			d.tt.Advance(20 * time.Millisecond)
			d.tt.Frame()
			if d.tt.HasText(preparing) {
				t.Fatalf("to %s: %q flashed", id, preparing)
			}
			if same && !d.tt.HasText("one.txt") {
				t.Fatalf("to %s: the project's files went away", id)
			}
		}
		d.bound(id)
		d.want(id, true, artTabFiles)
	}

	// A folder that does take its time is said to be on its way.
	d.slow = 0
	d.a.navigate("c")
	for range 20 {
		d.tt.Advance(20 * time.Millisecond)
		d.tt.Frame()
	}
	if !d.tt.HasText(preparing) {
		t.Fatalf("400ms on: %q is not said", preparing)
	}
	d.bound("c")
}

// A terminal on screen because its chat is takes no keys from the composer,
// neither one that was there nor one made for the occasion; one just opened
// does.
func TestTerminalLeavesTheComposerOnASwitch(t *testing.T) {
	d := newDockKeep(t)
	up := func(id string) {
		t.Helper()
		d.wait("the terminal of "+id, func() bool { return d.s.term.activeSession() != nil && d.s.term.active == "term-"+id })
		d.rest()
		d.want(id, true, artTabTerminal)
	}
	for _, id := range []string{"a", "b"} {
		d.chat(id)
		d.a.artOpen(artTabTerminal)
		up(id)
		if !d.s.term.gridFocused {
			t.Fatalf("%s: a terminal just opened did not take the keyboard", id)
		}
	}
	d.chat("c")
	for _, id := range []string{"a", "b"} { // the second straight from the first
		d.chat(id)
		up(id)
		if d.s.term.gridFocused {
			t.Fatalf("%s: back in the chat, its terminal took the keyboard", id)
		}
	}
	d.a.artSetOpen(false)
	d.rest()
	d.a.artOpen(artTabTerminal)
	up("b")
	if !d.s.term.gridFocused {
		t.Fatal("opened again, it did not take the keyboard")
	}
}

// And the next time Alma runs.
func TestSidePanelKeptAcrossARelaunch(t *testing.T) {
	d := newDockKeep(t)
	d.file("one.txt")
	d.rest()
	d.chat("m")
	d.a.artOpen(artTabPreview)
	d.rest()
	d.chat("c")
	url := d.a.client.Base
	d.start(url)
	d.want("the first, after a relaunch", true, artTabFiles)
	d.shows("one.txt")
	d.chat("c")
	d.want("closed there", false, "")
	d.chat("m")
	d.want("the one with no folder", true, artTabPreview)
}
