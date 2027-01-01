package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// linkDock is a herdr chat's dock drawn as the window draws it, over a
// server that says which workspace a folder is: /repo/alma is ws-alma. What
// a link opened in the dock's browser comes to is read off the strip the
// dock shows.
type linkDock struct {
	t  *testing.T
	a  *App
	tt *ui.Tester
	ch chan func()

	mu    sync.Mutex
	gone  map[string]bool   // folders that are not there
	trees map[string]string // a workspace's worktree
	hold  chan struct{}     // the folder's answer waits for it
	run   string            // the address of the project's dev server, running
	sel   *hdcSel
}

func newLinkDock(t *testing.T) *linkDock {
	t.Helper()
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	d := &linkDock{t: t, gone: map[string]bool{}, trees: map[string]string{}, ch: make(chan func(), 1024)}
	a := New()
	t.Cleanup(a.Close)
	d.a = a
	a.post = func(fn func()) { d.ch <- fn }
	a.client = d.server()
	a.settingsTree = map[string]any{}
	a.current, a.cv.page = "", "/agents"
	hdcTestSelect = func(*App) *hdcSel { return d.sel }
	t.Cleanup(func() {
		hdcTestSelect = nil
		artStatesMu.Lock()
		delete(artHdStates, a)
		delete(artStates, a)
		artStatesMu.Unlock()
	})
	d.tt = ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Fill().Children(func() {
			ui.Box(c.Key("main")).Grow(1).FillHeight()
			a.artDock(c, theme.Light())
		})
	}, 1500, 800)
	return d
}

func (d *linkDock) server() *api.Client {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		d.mu.Lock()
		hold, run := d.hold, d.run
		d.mu.Unlock()
		switch p := r.URL.Path; {
		case p == "/api/workspaces/resolve-path":
			var body struct {
				Path string `json:"path"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if hold != nil {
				select {
				case <-hold:
				case <-r.Context().Done():
					return
				}
			}
			d.mu.Lock()
			gone := d.gone[body.Path]
			d.mu.Unlock()
			if gone {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":"not found"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "ws-" + filepath.Base(body.Path), "path": body.Path})
		case strings.HasSuffix(p, "/git/worktrees"):
			ws := strings.Split(p, "/")[3]
			d.mu.Lock()
			tree := d.trees[ws]
			d.mu.Unlock()
			rows := []any{}
			if tree != "" {
				rows = append(rows, map[string]any{"path": tree})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"worktrees": rows})
		case strings.HasPrefix(p, "/api/threads/"):
			id := strings.Split(p, "/")[3]
			_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "title": id, "workspaceId": "ws-" + id, "messages": []any{}})
		case strings.HasPrefix(p, "/api/workspaces/") && strings.Count(p, "/") == 3:
			id := strings.Split(p, "/")[3]
			_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "path": "/repo/" + id})
		case strings.Contains(p, "/preview") && run != "":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "running", "url": run})
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	d.t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })
	return api.NewClient(srv.URL)
}

// chat puts the chat id, in cwd on this computer, on screen.
func (d *linkDock) chat(id, cwd string) *hdcSel {
	d.sel = &hdcSel{HostID: herdr.LocalHostID, Pane: herdr.ChatPane{ID: id, Cwd: cwd}}
	d.tt.Frame()
	return d.sel
}

// far puts a chat on the computer mac2 on screen, its own server answering.
func (d *linkDock) far(id, cwd string) *hdcSel {
	s := d.a.artSFor(true)
	if s.hdClients == nil {
		s.hdClients = map[string]*api.Client{"mac2": d.server()}
	}
	d.sel = &hdcSel{HostID: "mac2", HostName: "Studio", Remote: true, Pane: herdr.ChatPane{ID: id, Cwd: cwd}}
	d.tt.Frame()
	return d.sel
}

// until draws, as the window does, until cond.
func (d *linkDock) until(what string, cond func() bool) {
	d.t.Helper()
	for end := time.Now().Add(15 * time.Second); !cond(); {
		if time.Now().After(end) {
			d.t.Fatalf("timed out waiting for %s; strips %v", what, d.strips())
		}
		d.idle(20 * time.Millisecond)
	}
}

func (d *linkDock) idle(dur time.Duration) {
	for end := time.Now().Add(dur); time.Now().Before(end); time.Sleep(4 * time.Millisecond) {
		for more := true; more; {
			select {
			case fn := <-d.ch:
				fn()
			default:
				more = false
			}
		}
		d.tt.Advance(16 * time.Millisecond)
		d.tt.Frame()
	}
}

// strips is every workspace's tabs, a blank one as "".
func (d *linkDock) strips() map[string][]string {
	out := map[string][]string{}
	for k, w := range d.a.bpS().ws {
		for _, t := range w.tabs {
			out[k] = append(out[k], t.url)
		}
	}
	return out
}

// shows fails unless the dock is on its Browser tab, in the workspace ws,
// with u in front.
func (d *linkDock) shows(ws, u string) {
	d.t.Helper()
	d.idle(300 * time.Millisecond) // and it stays there
	s := d.a.artS()
	if !s.open || s.tab != artTabPreview {
		d.t.Fatalf("dock open=%v on %q", s.open, s.tab)
	}
	w := d.a.bpS().ws[ws]
	if w == nil || w.activeTab() == nil || w.activeTab().url != u {
		d.t.Fatalf("%s is not in front in %s: strips %v (dock bound to %q)", u, ws, d.strips(), s.wsID)
	}
	if s.wsID != "" && s.wsID != ws {
		d.t.Fatalf("dock on %q, want %q", s.wsID, ws)
	}
}

func (d *linkDock) only(want map[string][]string) {
	d.t.Helper()
	got := d.strips()
	for k, v := range want {
		if !slices.Equal(got[k], v) {
			d.t.Fatalf("strips %v, want %v", got, want)
		}
	}
	if len(got) != len(want) {
		d.t.Fatalf("strips %v, want %v", got, want)
	}
}

const ldURL = "https://example.test/page"

// One click opens the page, whatever the dock was doing: it was put in a
// strip the dock then left, and the dock stood on a blank tab until the
// link was opened a second time.
func TestLinkOpensInDockAtOnce(t *testing.T) {
	t.Run("dock never opened", func(t *testing.T) {
		d := newLinkDock(t)
		d.chat("p1", "/repo/alma")
		d.a.brOpenInDock(ldURL)
		d.until("the workspace", d.a.artReady)
		d.shows("ws-alma", ldURL)
		d.only(map[string][]string{"ws-alma": {ldURL}})
	})
	t.Run("chat just switched", func(t *testing.T) {
		d := newLinkDock(t)
		d.chat("p1", "/repo/alma")
		d.a.artOpen(artTabFiles)
		d.until("the first chat's workspace", d.a.artReady)
		d.chat("p2", "/repo/magpie")
		d.a.brOpenInDock(ldURL)
		d.until("the second chat's workspace", d.a.artReady)
		d.shows("ws-magpie", ldURL)
		d.only(map[string][]string{"ws-magpie": {ldURL}})
	})
	t.Run("dock already open", func(t *testing.T) {
		d := newLinkDock(t)
		d.chat("p1", "/repo/alma")
		d.a.artOpen(artTabFiles)
		d.until("the workspace", d.a.artReady)
		d.idle(200 * time.Millisecond)
		d.a.brOpenInDock(ldURL)
		if w := d.a.bpS().ws["ws-alma"]; w == nil || w.activeTab().url != ldURL {
			t.Fatalf("not opened at once: %v", d.strips())
		}
		d.shows("ws-alma", ldURL)
		d.a.brOpenInDock(ldURL + "2")
		d.shows("ws-alma", ldURL+"2")
		d.only(map[string][]string{"ws-alma": {ldURL, ldURL + "2"}})
	})
}

// The rest of the ways a dock is not on its chat's workspace yet.
func TestLinkWaitsForItsWorkspace(t *testing.T) {
	// The answer about the folder is slow: no tab goes anywhere meanwhile,
	// and two links clicked are two tabs.
	t.Run("two links while it binds", func(t *testing.T) {
		d := newLinkDock(t)
		d.hold = make(chan struct{})
		d.chat("p1", "/repo/alma")
		d.a.brOpenInDock(ldURL)
		d.a.brOpenInDock(ldURL + "2")
		d.idle(300 * time.Millisecond)
		d.only(map[string][]string{})
		close(d.hold)
		d.until("the workspace", d.a.artReady)
		d.shows("ws-alma", ldURL+"2")
		d.only(map[string][]string{"ws-alma": {ldURL, ldURL + "2"}})
	})
	// Off to another chat before the answer: the link is not that chat's,
	// and is there on coming back.
	t.Run("another chat looked at meanwhile", func(t *testing.T) {
		d := newLinkDock(t)
		hold := make(chan struct{})
		d.hold = hold
		d.chat("p1", "/repo/alma")
		d.a.brOpenInDock(ldURL)
		d.chat("p2", "/repo/magpie")
		d.a.artOpen(artTabPreview)
		d.mu.Lock()
		d.hold = nil
		d.mu.Unlock()
		close(hold)
		d.until("the other chat's browser", func() bool { return d.a.artReady() && len(d.strips()) > 0 })
		d.only(map[string][]string{"ws-magpie": {""}})
		d.chat("p1", "/repo/alma")
		d.until("the first chat's workspace", d.a.artReady)
		d.shows("ws-alma", ldURL)
	})
	t.Run("the dock closed meanwhile", func(t *testing.T) {
		d := newLinkDock(t)
		d.hold = make(chan struct{})
		opened, _ := brLinkHooks(t)
		d.chat("p1", "/repo/alma")
		d.a.brOpenInDock(ldURL)
		d.a.artSetOpen(false)
		d.idle(100 * time.Millisecond)
		close(d.hold)
		d.idle(300 * time.Millisecond)
		d.only(map[string][]string{})
		if len(*opened) != 0 || len(d.a.artS().links.urls) != 0 {
			t.Fatalf("opened %q, waiting %v", *opened, d.a.artS().links.urls)
		}
	})
	// Nothing answers: the system browser has it, and the dock opens it no
	// second time when the answer comes after all.
	t.Run("no answer", func(t *testing.T) {
		d := newLinkDock(t)
		d.hold = make(chan struct{})
		opened, _ := brLinkHooks(t)
		d.chat("p1", "/repo/alma")
		d.a.brOpenInDock(ldURL)
		d.idle(100 * time.Millisecond)
		d.a.artS().links.since = time.Now().Add(-brLinkWait - time.Second)
		d.until("the system browser", func() bool { return len(*opened) > 0 })
		close(d.hold)
		d.until("the dock's browser", func() bool { return d.a.artReady() && len(d.strips()) > 0 })
		if !slices.Equal(*opened, []string{ldURL}) {
			t.Fatalf("opened %q", *opened)
		}
		d.only(map[string][]string{"ws-alma": {""}})
	})
	// An Alma thread's dock binds the same way, and its workspace's own last
	// tab does not take the Browser's place.
	t.Run("an Alma thread", func(t *testing.T) {
		d := newLinkDock(t)
		artSaveTab("ws-t2", artTabFiles)
		d.a.cv.page, d.a.current = "", "t1"
		d.tt.Frame()
		d.until("the first thread's workspace", d.a.artReady)
		d.hold = make(chan struct{})
		d.a.current = "t2"
		d.a.artS().lastCurrent = "t2" // its switch, without the bind's answer
		d.a.brOpenInDock(ldURL)
		d.until("the second thread's workspace", d.a.artReady)
		d.shows("ws-t2", ldURL)
		d.only(map[string][]string{"ws-t2": {ldURL}})
	})
}

// An agent that went on in a worktree: the dock goes there, and the page is
// in that strip, not in the pane's folder's that the dock passes through.
func TestLinkFollowsTheAgentsWorktree(t *testing.T) {
	bash := func(cmd string) []map[string]any {
		return []map[string]any{{"id": "b1", "kind": "tool", "tool": map[string]any{
			"id": "b1", "name": "Bash", "done": true, "input": map[string]any{"command": cmd}}}}
	}
	open := func(t *testing.T, tree, cmd string) {
		d := newLinkDock(t)
		if tree != "" {
			d.trees["ws-alma"], d.trees["ws-tree"] = tree, tree
		}
		sel := d.chat("p1", "/repo/alma")
		_, st := testHerdrChatStore(t, "p1", bash(cmd))
		hs := d.a.hdcSt()
		hs.store, hs.key = st, sel.HostID+":"+sel.Pane.ID
		t.Cleanup(func() { hdcStatesMu.Lock(); delete(hdcStates, d.a); hdcStatesMu.Unlock() })
		d.a.brOpenInDock(ldURL)
		d.until("the worktree", func() bool { return d.a.artS().wsID == "ws-tree" && d.a.artReady() })
		d.shows("ws-tree", ldURL)
		d.only(map[string][]string{"ws-tree": {ldURL}})
	}
	t.Run("one it made", func(t *testing.T) { open(t, "", "git worktree add /repo/tree && cd /repo/tree") })
	// Known only once the project's worktrees are.
	t.Run("one that was there", func(t *testing.T) { open(t, "/repo/tree", "cd /repo/tree") })
	// A look into another project's worktree is no move there, also right
	// after that project's chat was on screen.
	t.Run("another project's", func(t *testing.T) {
		d := newLinkDock(t)
		d.trees["ws-alma"], d.trees["ws-tree"] = "/repo/tree", "/repo/tree"
		d.chat("p1", "/repo/alma")
		d.a.artOpen(artTabFiles)
		d.until("the first project's worktrees", func() bool { return len(d.a.artS().hdTrees) == 1 })
		sel := d.chat("p2", "/repo/magpie")
		_, st := testHerdrChatStore(t, "p2", bash("cd /repo/tree && git log"))
		hs := d.a.hdcSt()
		hs.store, hs.key = st, sel.HostID+":"+sel.Pane.ID
		t.Cleanup(func() { hdcStatesMu.Lock(); delete(hdcStates, d.a); hdcStatesMu.Unlock() })
		d.a.brOpenInDock(ldURL)
		d.until("its workspace", d.a.artReady)
		d.shows("ws-magpie", ldURL)
	})
}

// The project's dev server, already running, does not come in front of the
// link; one started later does.
func TestLinkStaysAheadOfARunningServer(t *testing.T) {
	d := newLinkDock(t)
	d.run = "http://localhost:5173/"
	d.chat("p1", "/repo/alma")
	d.a.brOpenInDock(ldURL)
	d.until("the server's tab", func() bool { return len(d.strips()["ws-alma"]) == 2 })
	d.shows("ws-alma", ldURL)
	d.only(map[string][]string{"ws-alma": {ldURL, d.run}})
	s := d.a.artS()
	s.pollAt = time.Now().Add(time.Hour)
	s.preview = &api.ArtPreviewInfo{Status: "stopped"}
	d.tt.Frame()
	s.preview = &api.ArtPreviewInfo{Status: "running", URL: d.run}
	d.tt.Frame()
	d.shows("ws-alma", d.run)
}

// The first link since Alma started joins the tabs the chat had, rather
// than standing in for them.
func TestLinkJoinsTheTabsOfTheLastRun(t *testing.T) {
	d := newLinkDock(t)
	owner := "hd:" + herdr.LocalHostID + ":p1"
	d.a.e1C4Save(owner, "ws-alma", []c4SessionTab{{URL: "https://before.test/", Origin: "user"}}, 0)
	d.chat("p1", "/repo/alma")
	d.a.brOpenInDock(ldURL)
	d.until("the workspace", d.a.artReady)
	d.shows("ws-alma", ldURL)
	d.only(map[string][]string{"ws-alma": {"https://before.test/", ldURL}})
}

// The localhost of a chat on another computer is that computer's: its page
// loads through it, also when the dock was never open, and never here.
func TestLinkOfARemoteChat(t *testing.T) {
	const local = "http://localhost:3000/"
	remote := func(d *linkDock, ws string) {
		d.t.Helper()
		if h := d.a.bpS().ws[ws].host; h != "mac2" {
			d.t.Fatalf("%s browses through %q, want mac2", ws, h)
		}
	}
	t.Run("dock never opened", func(t *testing.T) {
		d := newLinkDock(t)
		opened, _ := brLinkHooks(t)
		d.far("p1", "/repo/alma")
		d.hold = make(chan struct{})
		d.a.brOpenInDock(local)
		d.idle(100 * time.Millisecond)
		d.only(map[string][]string{}) // no page is made before its computer is known
		d.a.artS().links.since = time.Now().Add(-brLinkWait - time.Second)
		d.idle(300 * time.Millisecond)
		if len(*opened) != 0 {
			t.Fatalf("opened here: %q", *opened)
		}
		close(d.hold)
		d.until("the workspace", d.a.artReady)
		d.shows("ws-alma", local)
		remote(d, "ws-alma")
	})
	t.Run("after a chat on this computer", func(t *testing.T) {
		d := newLinkDock(t)
		d.chat("p1", "/repo/here")
		d.a.artOpen(artTabFiles)
		d.until("this computer's workspace", d.a.artReady)
		d.far("p1", "/repo/alma")
		d.a.brOpenInDock(local)
		d.until("the workspace", d.a.artReady)
		d.shows("ws-alma", local)
		remote(d, "ws-alma")
		d.only(map[string][]string{"ws-alma": {local}})
	})
	t.Run("its folder is gone", func(t *testing.T) {
		d := newLinkDock(t)
		opened, _ := brLinkHooks(t)
		d.gone["/repo/alma"] = true
		d.far("p1", "/repo/alma")
		d.a.brOpenInDock(local)
		d.until("the page", func() bool { return len(d.strips()) > 0 })
		d.shows("hd:mac2:p1", local)
		remote(d, "hd:mac2:p1")
		if len(*opened) != 0 {
			t.Fatalf("opened here: %q", *opened)
		}
	})
	// Out of reach, or a machine of hc's: a page anyone reaches opens in the
	// system browser, its localhost nowhere, and it says so.
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	base := bdRemoteBase
	bdRemoteBase = func(host string) string { return map[string]string{"mac8": dead.URL}[host] }
	t.Cleanup(func() { bdRemoteBase = base })
	for name, sel := range map[string]*hdcSel{
		"no answer":         {HostID: "mac8", HostName: "Studio", Remote: true, Pane: herdr.ChatPane{ID: "p1", Cwd: "/repo/alma"}},
		"out of reach":      {HostID: "mac9", HostName: "Studio", Remote: true, Pane: herdr.ChatPane{ID: "p1", Cwd: "/repo/alma"}},
		"a machine of hc's": {HostID: herdr.LocalHostID, Machine: "Studio", Pane: herdr.ChatPane{ID: "p1", Cwd: "/repo/alma"}},
	} {
		t.Run(name, func(t *testing.T) {
			d := newLinkDock(t)
			opened, _ := brLinkHooks(t)
			d.sel = sel
			d.tt.Frame()
			d.a.brOpenInDock(ldURL)
			d.a.brOpenInDock(local)
			d.idle(200 * time.Millisecond)
			if s := d.a.artS(); len(s.links.urls) > 0 { // still asking
				s.links.since = time.Now().Add(-brLinkWaitFar - time.Second)
				d.idle(300 * time.Millisecond)
			}
			if !slices.Equal(*opened, []string{ldURL}) {
				t.Fatalf("opened %q", *opened)
			}
			if len(d.a.toasts) != 1 || !strings.Contains(d.a.toasts[0].title, "Studio") {
				t.Fatalf("toasts %+v", d.a.toasts)
			}
			d.only(map[string][]string{})
		})
	}
}

// The chat's folder is gone (a worktree removed): its links open all the
// same, in a strip of its own that no other chat shows.
func TestLinkOfAChatWhoseFolderIsGone(t *testing.T) {
	d := newLinkDock(t)
	opened, _ := brLinkHooks(t)
	d.gone["/repo/a"], d.gone["/repo/b"] = true, true
	d.chat("p1", "/repo/a")
	d.a.brOpenInDock(ldURL)
	d.until("the page", func() bool { return len(d.strips()) > 0 })
	one := "hd:" + herdr.LocalHostID + ":p1"
	d.shows(one, ldURL)
	d.until("the page's tab in the dock", func() bool { return d.tt.HasText("example.test") })
	d.a.brOpenInDock(ldURL + "2")
	d.shows(one, ldURL+"2")
	d.chat("p2", "/repo/b")
	d.a.artOpen(artTabPreview)
	d.until("the other chat's dock", func() bool { return d.a.artS().hdErr != "" && d.tt.HasText("can't be opened from here") })
	if d.tt.HasText("example.test") {
		t.Fatalf("another chat shows its page: %q", d.tt.Texts())
	}
	d.only(map[string][]string{one: {ldURL, ldURL + "2"}})
	if len(*opened) != 0 {
		t.Fatalf("opened outside: %q", *opened)
	}
	// A pane without a folder has no dock at all.
	d.chat("p3", "")
	d.a.brOpenInDock(ldURL)
	if !slices.Equal(*opened, []string{ldURL}) {
		t.Fatalf("without a dock: opened %q", *opened)
	}
}

// In a split the dock is the routed chat's, also for a link in the other
// chat; the other's localhost, on another computer, is opened from its own.
func TestLinkInASplitsOtherChat(t *testing.T) {
	d := newNcDock(t)
	d.chat("routed", ncAlma)
	g := d.a.hdg()
	g.over = &hdcSel{HostID: herdr.LocalHostID, Pane: herdr.ChatPane{ID: "beside", Cwd: ncMagpie}}
	d.a.brOpenInDock(ldURL)
	if g.over == nil {
		t.Fatal("the pane being built lost its chat")
	}
	g.over = nil
	d.frame()
	d.s.hdTreesWS = d.s.wsID // the page draws no dock here to ask
	d.a.brLinksFrame()
	if w := d.a.bpS().ws["ws-alma"]; d.s.wsID != "ws-alma" || w == nil || w.activeTab().url != ldURL {
		t.Fatalf("not in the routed chat's dock, bound to %q", d.s.wsID)
	}
	g.over = &hdcSel{HostID: "mac2", Remote: true, Pane: herdr.ChatPane{ID: "far", Cwd: ncAlma}}
	d.a.brOpenInDock("http://localhost:3000/")
	g.over = nil
	if got, want := d.a.cvRoute(), herdr.PaneRoute("mac2", "far"); got != want {
		t.Fatalf("on %q, want %q", got, want)
	}
	if got := d.s.links.urls["hd:mac2:far"]; len(got) != 1 {
		t.Fatalf("waiting: %v", d.s.links.urls)
	}
	if n := len(d.a.bpS().ws["ws-alma"].tabs); n != 1 {
		t.Fatalf("%d tabs in this computer's workspace", n)
	}
}
