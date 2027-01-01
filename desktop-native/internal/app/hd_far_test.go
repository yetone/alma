package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

const hdFarTestDir = "/Users/me/app"

// hdFarRig is a server whose list has the panes of the machine mac2, and
// mac2's own Alma behind it.
type hdFarRig struct {
	*httptest.Server
	mu    sync.Mutex
	asked []string
	none  bool // mac2 has no Alma
	old   bool // mac2's Alma has no leads
}

func (r *hdFarRig) setNone(on bool) { r.mu.Lock(); r.none = on; r.mu.Unlock() }

func (r *hdFarRig) setOld(on bool) { r.mu.Lock(); r.old = on; r.mu.Unlock() }

func (r *hdFarRig) got(what string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, q := range r.asked {
		if q == what {
			n++
		}
	}
	return n
}

// hdFarAlma is the other computer's own Alma, whichever way it is asked.
func hdFarAlma(t *testing.T, w http.ResponseWriter, path, query string) {
	w.Header().Set("Content-Type", "application/json")
	q, _ := url.ParseQuery(query)
	switch {
	case path == "/api/health":
		_, _ = io.WriteString(w, `{"status":"ok"}`)
	case path == "/api/lead/all":
		_, _ = io.WriteString(w, `{"leads":[{"ref":"herdr:hc:t3","children":["herdr:hc:t4","herdr:hc:mac9/t4","herdr:w1-2","alma:th1"]}]}`)
	case path == "/api/workspaces/resolve-path":
		_, _ = io.WriteString(w, `{"id":"ws-mac2","path":"`+hdFarTestDir+`"}`)
	case path == "/api/workspaces/ws-mac2/files":
		_, _ = io.WriteString(w, `{"files":[{"name":"main.go","path":"main.go","type":"file"}],"workspacePath":"`+hdFarTestDir+`"}`)
	case path == "/api/workspaces/ws-mac2/files/main.go":
		_, _ = io.WriteString(w, `{"content":"package main\n","language":"go","size":13,"path":"main.go"}`)
	case path == "/api/files-abs" && !strings.HasSuffix(q.Get("path"), "gone.pdf"):
		_, _ = io.WriteString(w, `{"content":"","size":7}`)
	case path == "/api/herdr/models":
		_, _ = io.WriteString(w, `{"models":[{"id":"mac2-model","label":"Mac2 model"}],"efforts":["low"],"launch":{"model":["--model","{model}"]}}`)
	case path == "/api/herdr/agents":
		_, _ = io.WriteString(w, `{"installed":["claude","codex"],"accounts":[{"id":"far-claude","name":"Mac2 claude","agent":"claude"},{"id":"far-codex","name":"Mac2 codex","agent":"codex"}]}`)
	case path == "/api/files-abs-face", path == "/api/files-abs-binary" && strings.HasSuffix(q.Get("path"), ".jpg"):
		_, _ = w.Write(sheetJPEG(420, 594))
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":"Route not found"}`)
	}
}

func newHdFarRig(t *testing.T) *hdFarRig {
	r := &hdFarRig{}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		rest, far := strings.CutPrefix(q.URL.Path, "/api/herdr/machine-alma/mac2/")
		r.mu.Lock()
		none, old := r.none, r.old
		if far {
			r.asked = append(r.asked, "mac2 /"+rest)
		} else {
			r.asked = append(r.asked, strings.TrimSpace(q.URL.Path+" "+q.URL.Query().Get("dir")+q.URL.Query().Get("path")))
		}
		r.mu.Unlock()
		switch {
		case far && none:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, `{"error":"There is no Alma running on mac2","code":"no_alma"}`)
		case far && old && rest == "api/lead/all":
			w.WriteHeader(http.StatusNotFound)
		case far:
			hdFarAlma(t, w, "/"+rest, q.URL.RawQuery)
		case q.URL.Path == "/api/herdr/machine/list":
			_, _ = io.WriteString(w, `{"entries":[{"name":"README.md","dir":false}]}`)
		case q.URL.Path == "/api/herdr/machine/read":
			_, _ = io.WriteString(w, "# on mac2\n")
		default:
			http.NotFound(w, q)
		}
	}))
	t.Cleanup(r.Close)
	return r
}

// hdFarApp is the herdr page on sel's chat, its dock open.
func hdFarApp(t *testing.T, base string, sel *hdcSel) (*App, *artState, func()) {
	t.Helper()
	a := artConvApp(t)
	a.ctx = context.Background()
	pump := remotePreviewPump(t, a)
	a.client = api.NewClient(base)
	a.current, a.cv.page = "", "/agents"
	hdcTestSelect = func(*App) *hdcSel { return sel }
	t.Cleanup(func() { hdcTestSelect = nil })
	artStatesMu.Lock()
	artHdStates[a] = &artState{hd: true, open: true, tab: artTabFiles}
	artStatesMu.Unlock()
	t.Cleanup(func() { artStatesMu.Lock(); delete(artHdStates, a); artStatesMu.Unlock() })
	return a, a.artS(), pump
}

// The dock of a chat on another machine is that machine's own, the whole of
// it, as it is once the app is switched to that computer.
func TestHdFarDockIsTheMachinesOwn(t *testing.T) {
	rig := newHdFarRig(t)
	sel := &hdcSel{HostID: "local", Machine: "mac2", Pane: herdr.ChatPane{ID: "p1", Cwd: hdFarTestDir}}
	a, s, pump := hdFarApp(t, rig.URL, sel)
	owner := artHdOwnerOf(sel)
	a.artHdBind(owner)
	artConvWait(t, "the dock bound", func() bool { pump(); return a.artReady() })
	if s.wsID != "ws-mac2" || s.wsPath != hdFarTestDir || s.hdMach != nil || s.hdErr != "" {
		t.Fatalf("bound to ws=%q path=%q hdMach=%v err=%q", s.wsID, s.wsPath, s.hdMach, s.hdErr)
	}
	base := rig.URL + "/api/herdr/machine-alma/mac2"
	if s.client == nil || s.client.Base != base || !s.client.Remote {
		t.Fatalf("the dock's client: %+v", s.client)
	}
	for what, sd := range map[string]rcSide{"the dock": a.artSide(s), "the chat": a.hdcSide()} {
		if !sd.remote || sd.cl != s.client || sd.host != "local/mac2" || sd.name != "mac2" || sd.machine != "mac2" || sd.via != a.client {
			t.Errorf("%s is taken for %+v", what, sd)
		}
	}
	if c := a.apClientFor(base + "/api/files-abs-binary?path=x"); c != s.client {
		t.Errorf("a file there is read from %+v", c)
	}
	if c := a.apClientFor(rig.URL + "/api/herdr/machine/read?path=x"); c != a.client {
		t.Errorf("this server's own address is read from %+v", c)
	}
	if h := a.hdcLinkHost(); h != "local/mac2" {
		t.Errorf("its localhost is looked for on %q", h)
	}
	if n := rig.got("/api/workspaces/resolve-path"); n != 0 {
		t.Errorf("this computer was asked for the folder %d times", n)
	}

	// This computer's server moved: the way there goes through the new one.
	moved := newHdFarRig(t)
	a.client = api.NewClient(moved.URL)
	if c, err := a.artHdClient(s, sel); err != nil || c.Base != moved.URL+"/api/herdr/machine-alma/mac2" {
		t.Fatalf("after the move it is asked at %+v, %v", c, err)
	}
}

// Without an Alma there, the folder is listed and read as before, and the
// whole dock takes over once there is one, with the file on screen kept.
func TestHdFarDockWithoutAnAlma(t *testing.T) {
	rig := newHdFarRig(t)
	rig.setNone(true)
	sel := &hdcSel{HostID: "local", Machine: "mac2", Pane: herdr.ChatPane{ID: "p1", Cwd: hdFarTestDir}}
	a, s, pump := hdFarApp(t, rig.URL, sel)
	owner := artHdOwnerOf(sel)
	a.artHdBind(owner)
	artConvWait(t, "the folder to read", func() bool { pump(); return s.hdMach != nil && !s.binding })
	if s.hdMach.machine != "mac2" || s.hdMach.root != hdFarTestDir || s.wsID != "" || s.hdErr == "" || !s.hdFarNone(sel) {
		t.Fatalf("hdMach=%+v ws=%q err=%q none=%v", s.hdMach, s.wsID, s.hdErr, s.hdFarNone(sel))
	}
	if at := a.hdcOwnerURL(sel); at != nil {
		t.Errorf("files are asked of an Alma that isn't there: %s", at("/x"))
	}

	// Known now: another chat there doesn't wait for the same answer.
	n := rig.got("mac2 /api/workspaces/resolve-path")
	sel.Pane.ID = "p2"
	a.artHdBind(artHdOwnerOf(sel))
	if s.hdMach == nil || s.hdMach.owner != artHdOwnerOf(sel) || s.binding {
		t.Fatalf("a second chat waits: %+v", s.hdMach)
	}
	if got := rig.got("mac2 /api/workspaces/resolve-path"); got != n {
		t.Errorf("asked again at once: %d, was %d", got, n)
	}
	a.hdMachOpen(s.hdMach, hdFarTestDir+"/main.go")
	artConvWait(t, "the file read", func() bool { pump(); return !s.hdMach.view.loading })

	// It is started. Not asked again before its time, then taken over.
	rig.setNone(false)
	s.bindTried = time.Now().Add(-2 * artHealEvery)
	a.artHealBinding()
	if s.binding {
		t.Fatal("asked again too soon")
	}
	s.bindTried = time.Now().Add(-hdFarAgain)
	s.hdFarOf(sel).at = time.Now().Add(-hdFarNoneKeep)
	a.artHealBinding()
	if s.hdMach == nil {
		t.Fatal("the folder went away while its Alma was asked")
	}
	artConvWait(t, "the whole dock", func() bool { pump(); return a.artReady() })
	if s.wsID != "ws-mac2" || s.hdMach != nil || s.hdErr != "" || s.hdFarNone(sel) {
		t.Fatalf("ws=%q hdMach=%v err=%q none=%v", s.wsID, s.hdMach, s.hdErr, s.hdFarNone(sel))
	}
	if s.files.pending != hdFarTestDir+"/main.go" && s.files.view.path != "main.go" {
		t.Errorf("the file on screen is gone: pending=%q view=%q", s.files.pending, s.files.view.path)
	}
}

// The files a reply hands over are shown the same for a chat on another
// computer, whichever way that computer is reached. A paired one's API is
// only let through on the way of its whole Alma: its chats' own way carries
// herdr's routes and refuses these.
func TestHdFarFileCards(t *testing.T) {
	const host = "0123456789abcdef"
	rh := herdr.NewRemoteHosts(herdr.RemoteHostsConfig{})
	token, _, _, _ := rh.Info()
	if token == "" {
		t.Fatal("no token")
	}
	var mu sync.Mutex
	asked := map[string]int{}
	paired := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h, rest, ok := rh.ParsePath(r.URL.RequestURI())
		path, query, _ := strings.Cut(rest, "?")
		q, _ := url.ParseQuery(query)
		mu.Lock()
		asked[fmt.Sprint(ok, " ", path, " ", q.Get("path"))]++
		mu.Unlock()
		if !ok || h != host {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		hdFarAlma(t, w, path, query)
	}))
	defer paired.Close()
	old := bdRemoteBase
	bdRemoteBase = func(h string) string { return paired.URL + herdr.ChatPrefix + token + "/" + h }
	t.Cleanup(func() { bdRemoteBase = old })
	rig := newHdFarRig(t)

	const text = "Both are done:\n\n- Report: `/Users/me/out/Q3 report.pdf`\n- Old: `/Users/me/out/gone.pdf`\n"
	pane := herdr.ChatPane{ID: "p1", Cwd: hdFarTestDir}
	for name, tc := range map[string]struct {
		sel  *hdcSel
		face func() int
	}{
		"machine": {
			&hdcSel{HostID: "local", Machine: "mac2", Pane: pane, Backend: herdr.NewChatBackend("local", rig.URL)},
			func() int { return rig.got("mac2 /api/files-abs-face") },
		},
		"paired": {
			&hdcSel{HostID: host, Remote: true, Pane: pane, Backend: herdr.NewChatBackend(host, paired.URL+herdr.RemotePrefix+token+"/"+host)},
			func() int {
				mu.Lock()
				defer mu.Unlock()
				return asked["true /api/files-abs-face /Users/me/out/Q3 report.pdf"]
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			hdcCardsMu.Lock()
			clear(hdcCardsM)
			clear(hdcCardsPrev)
			hdcCardsMu.Unlock()
			a, _, pump := hdFarApp(t, rig.URL, tc.sel)
			defer a.Close()
			ps := &hdcPaneSt{key: tc.sel.HostID + ":p1", sel: tc.sel}
			a.hdcSt().panes = map[string]*hdcPaneSt{ps.key: ps}
			p := paletteSoftDark
			tt := ui.NewTester(func(c *ui.Context) {
				ui.Column(c).Fill().Padding(20).Background(p.Background).Children(func() { a.hdcFileCards(c, p, ps, text) })
			}, 700, 400)
			for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && (!tt.HasText("Q3 report") || tc.face() == 0); time.Sleep(4 * time.Millisecond) {
				pump()
				tt.Advance(16 * time.Millisecond)
				tt.Frame()
			}
			if !tt.HasText("Q3 report") || tt.HasText("gone") || tt.HasText("gone.pdf") || tc.face() == 0 {
				rig.mu.Lock()
				defer rig.mu.Unlock()
				t.Fatalf("shows %q; asked %v and %v", tt.Texts(), asked, rig.asked)
			}
		})
	}
	mu.Lock()
	defer mu.Unlock()
	for q := range asked {
		if strings.HasPrefix(q, "false") {
			t.Errorf("asked on a way that refuses it: %s", q)
		}
	}
}

// A file link's menu has the same rows for a chat on another machine as for
// one on this computer, but for what needs the file itself here.
func TestHdFarFileMenu(t *testing.T) {
	i18n.SetLanguage("en")
	rig := newHdFarRig(t)
	pane := herdr.ChatPane{ID: "p1", Cwd: hdFarTestDir}
	old := bdRemoteBase
	bdRemoteBase = func(string) string { return rig.URL }
	t.Cleanup(func() { bdRemoteBase = old })
	labels := func(sel *hdcSel) (out []string) {
		a, _, _ := hdFarApp(t, rig.URL, sel)
		items, ok := a.hdcFileLinkMenu(hdcMenuLink(hdFarTestDir+"/a.txt", 0, 0))
		if !ok {
			t.Fatal("no menu")
		}
		for _, it := range items {
			out = append(out, it.Label)
		}
		return out
	}
	machine := labels(&hdcSel{HostID: "local", Machine: "mac2", Pane: pane})
	paired := labels(&hdcSel{HostID: "mac2", Remote: true, Pane: pane})
	if !slices.Equal(machine, paired) || !slices.Contains(machine, fileRevealLabel()) {
		t.Fatalf("a machine's file has %q, a paired computer's %q", machine, paired)
	}
}

// The browser tab of a chat on another machine goes through that machine's
// /ws/net-tunnel. What is sent before it is open, or right before it is
// closed, arrives all the same, in order.
func TestHdFarNetSocket(t *testing.T) {
	got := make(chan string, 64)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/herdr/machine-alma/mac2/ws/net-tunnel" || r.URL.Query().Get("to") != "localhost:5173" || r.Header.Get("Origin") != "" {
			t.Errorf("asked %s, Origin %q", r.URL, r.Header.Get("Origin"))
			http.NotFound(w, r)
			return
		}
		time.Sleep(50 * time.Millisecond) // the line there
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer c.CloseNow()
		_ = c.Write(r.Context(), websocket.MessageBinary, []byte("hello"))
		for {
			_, b, err := c.Read(r.Context())
			if err != nil {
				var ce websocket.CloseError
				errors.As(err, &ce)
				got <- fmt.Sprintf("closed %d %s", ce.Code, ce.Reason)
				return
			}
			got <- string(b)
		}
	}))
	defer srv.Close()
	if _, err := rcNetOpenFn("local/nowhere", "localhost:5173", herdr.RemoteSocketHandlers{}); err == nil {
		t.Fatal("a machine never asked has a way there")
	}
	hdFarLines.Store("local/mac2", srv.URL+"/api/herdr/machine-alma/mac2")
	t.Cleanup(func() { hdFarLines.Delete("local/mac2") })
	from, closed := make(chan string, 4), make(chan int, 4)
	sk, err := rcNetOpenFn("local/mac2", "localhost:5173", herdr.RemoteSocketHandlers{
		OnMessage: func(text bool, b []byte) { from <- fmt.Sprint(text, " ", string(b)) },
		OnClose:   func(code int, _ string) { closed <- code },
	})
	if err != nil {
		t.Fatal(err)
	}
	next := func(ch chan string) string {
		t.Helper()
		select {
		case s := <-ch:
			return s
		case <-time.After(10 * time.Second):
			t.Fatal("nothing came")
			return ""
		}
	}
	var want []string
	for i := range 20 {
		want = append(want, fmt.Sprint("frame ", i))
		if err := sk.Send(false, []byte(want[i])); err != nil {
			t.Fatal(err)
		}
	}
	if s := next(from); s != "false hello" {
		t.Fatalf("got %q from there", s)
	}
	_ = sk.Send(false, []byte("last"))
	sk.Close(1000, "done")
	for _, w := range append(want, "last", "closed 1000 done") {
		if s := next(got); s != w {
			t.Fatalf("there it got %q, want %q", s, w)
		}
	}
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("it never closed here")
	}
	if sk.Send(false, []byte("x")) == nil {
		t.Error("a closed socket takes more")
	}
}

func TestHdFarNoAlma(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{nil, false},
		{errors.New("connection refused"), false},
		{&api.Error{Status: 502, Code: "no_alma"}, true},
		{&api.Error{Status: 502, Code: "no_curl"}, true},
		{&api.Error{Status: 502, Code: "too_old"}, true},
		{&api.Error{Status: 502, Code: "unavailable"}, false}, // the line is down
		{&api.Error{Status: 404, Message: "Route not found"}, true},
		{&api.Error{Status: 404, Message: "404 Not Found"}, true},
		{&api.Error{Status: 404, Message: "Folder not found"}, false},
		{&api.Error{Status: 500, Message: "oops"}, false},
	} {
		if got := hdFarNoAlma(tc.err); got != tc.want {
			t.Errorf("%v: %v, want %v", tc.err, got, tc.want)
		}
	}
}

// A machine's own API errors keep their code through every reader.
func TestHdFarErrorCode(t *testing.T) {
	rig := newHdFarRig(t)
	rig.setNone(true)
	cl := api.NewClient(rig.URL + "/api/herdr/machine-alma/mac2")
	_, err := cl.ArtFetchBytes(context.Background(), cl.Base+"/api/health", 1<<20)
	_, err2 := cl.ArtWorkspaceForPath(context.Background(), hdFarTestDir)
	for i, e := range []error{err, err2} {
		var he *api.Error
		if !errors.As(e, &he) || he.Code != "no_alma" || he.Status != http.StatusBadGateway || !strings.Contains(he.Message, "mac2") {
			t.Errorf("reader %d: %+v", i, e)
		}
	}
}

// A folder on this computer is never read for another machine's chat.
func TestHdFarHomeIsTheirs(t *testing.T) {
	here := &hdcSel{HostID: "local", Pane: herdr.ChatPane{ID: "p", Cwd: "/Users/me/app"}}
	if here.home() != hdcHome() || here.computer() != "" || here.far() {
		t.Fatalf("this computer's chat: %q %q", here.home(), here.computer())
	}
	far := &hdcSel{HostID: "h1", HostName: "Studio", Remote: true, Machine: "box", Pane: herdr.ChatPane{ID: "p", Cwd: "/home/ann/app/src"}}
	if far.home() != "/home/ann" || far.computer() != "h1/box" || far.computerName() != "box" {
		t.Fatalf("a machine of a paired computer: %q %q %q", far.home(), far.computer(), far.computerName())
	}
	if n := rcNetSessionName(far.computer(), ""); strings.Contains(n, "/") || n == rcNetSessionName("h1", "") {
		t.Fatalf("its browser's session: %q", n)
	}
	if (*hdcSel)(nil).far() || filepath.IsAbs((*hdcSel)(nil).computer()) {
		t.Fatal("no chat is taken for one elsewhere")
	}
}
