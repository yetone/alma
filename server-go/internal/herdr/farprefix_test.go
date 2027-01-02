package herdr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/router"
)

// farPair is a viewer's Alma and box's, each a server, with box's own
// sockets and routes behind serve.
type farPair struct {
	*farDesk
	here  *httptest.Server
	there *Service
	reg   *router.Registry // box's
	// phone is what FromPhone says on either.
	phone func(*http.Request) bool

	// chat serves box's chat streams (farchat_test.go).
	chat func(c *websocket.Conn, r *http.Request)

	mu     sync.Mutex
	socks  []string // the paths of the sockets box opened
	closed []websocket.StatusCode
}

func (p *farPair) set(f func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	f()
}

// farServe answers as server.go does: sockets by LookupWS, the rest by Lookup.
func farServe(reg *router.Registry, els http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") != "" {
			if rt := reg.LookupWS(r); rt != nil {
				rt.Handler.ServeHTTP(w, r)
				return
			}
			els(w, r)
			return
		}
		if rt := reg.Lookup(r); rt != nil {
			body, over, err := httpx.ReadBody(r, httpx.BodyLimit)
			if err == nil {
				_ = rt.Handler(w, r, body, over)
			}
			return
		}
		els(w, r)
	}
}

func newFarPair(t *testing.T) *farPair {
	t.Helper()
	return newFarPairOn(t, farDeskSnapshot)
}

func newFarPairOn(t *testing.T, snapshot string) *farPair {
	t.Helper()
	p := &farPair{farDesk: newFarDeskOn(t, snapshot)}
	from := func(r *http.Request) bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.phone != nil && p.phone(r)
	}
	p.there, p.reg = &Service{FromPhone: from}, router.New("")
	p.there.registerFarPrefix(p.reg)
	box := httptest.NewServer(farServe(p.reg, p.boxRest))
	t.Cleanup(box.Close)
	p.box.env = []string{"ALMA_API_URL=" + box.URL + "/"}

	p.s.FromPhone = from
	reg := router.New("")
	p.s.registerFarPrefix(reg)
	p.here = httptest.NewServer(farServe(reg, http.NotFound))
	t.Cleanup(p.here.Close)
	t.Cleanup(func() {
		p.there.farSocketHub.mu.Lock()
		desks := map[string]*farSocketDesk{}
		for k, d := range p.there.farSocketHub.desks {
			desks[k] = d
		}
		p.there.farSocketHub.mu.Unlock()
		for k, d := range desks {
			p.there.farSocketHub.end(k, d)
		}
	})
	return p
}

// boxRest is the rest of box's Alma: a socket that says things back.
func (p *farPair) boxRest(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Upgrade") == "" {
		p.box.alma.Config.Handler.ServeHTTP(w, r)
		return
	}
	var chat func(*websocket.Conn, *http.Request)
	p.set(func() { p.socks, chat = append(p.socks, r.RequestURI), p.chat })
	if r.URL.Path == "/ws/herdr/chat" && chat != nil {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		chat(c, r)
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/ws/say/") {
		http.Error(w, "no such socket", http.StatusNotFound)
		return
	}
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(farSocketMost)
	_ = c.Write(r.Context(), websocket.MessageText, []byte("hello "+r.URL.Path))
	for {
		typ, b, err := c.Read(r.Context())
		if err != nil {
			p.set(func() { p.closed = append(p.closed, websocket.CloseStatus(err)) })
			return
		}
		if n, ok := strings.CutPrefix(string(b), "count "); ok {
			var most int
			_, _ = fmt.Sscan(n, &most)
			for i := range most {
				_ = c.Write(r.Context(), websocket.MessageText, []byte(fmt.Sprint(i)))
			}
			continue
		}
		if string(b) == "bye" {
			_ = c.Close(4321, "as asked")
			return
		}
		if c.Write(r.Context(), typ, b) != nil {
			return
		}
	}
}

func (p *farPair) dial(path string, head ...string) (*websocket.Conn, *http.Response, error) {
	p.t.Helper()
	h := http.Header{}
	for i := 0; i+1 < len(head); i += 2 {
		h.Set(head[i], head[i+1])
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	c, res, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(p.here.URL, "http")+FarPrefix+"box"+path, &websocket.DialOptions{HTTPHeader: h})
	if err == nil {
		c.SetReadLimit(farSocketMost)
		p.t.Cleanup(func() { _ = c.CloseNow() })
	}
	return c, res, err
}

func (p *farPair) open(path string) *websocket.Conn {
	p.t.Helper()
	c, _, err := p.dial(path)
	if err != nil {
		p.t.Fatal(err)
	}
	if typ, b := farRead(p.t, c); typ != websocket.MessageText || !strings.HasPrefix(string(b), "hello /ws/say/") {
		p.t.Fatal(typ, string(b))
	}
	return c
}

func farRead(t *testing.T, c *websocket.Conn) (websocket.MessageType, []byte) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	typ, b, err := c.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return typ, b
}

func farWrite(t *testing.T, c *websocket.Conn, typ websocket.MessageType, b string) {
	t.Helper()
	if err := c.Write(context.Background(), typ, []byte(b)); err != nil {
		t.Fatal(err)
	}
}

func farUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal(what)
}

func (p *farPair) do(method, path, body string, head ...string) (*http.Response, string) {
	p.t.Helper()
	r, err := http.NewRequest(method, p.here.URL+path, strings.NewReader(body))
	if err != nil {
		p.t.Fatal(err)
	}
	for i := 0; i+1 < len(head); i += 2 {
		r.Header.Set(head[i], head[i+1])
	}
	res, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		p.t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		p.t.Fatal(err)
	}
	return res, string(b)
}

// Under the prefix is that computer's Alma: any method, the path and query as
// they came, and its answer as it is.
func TestFarPrefix(t *testing.T) {
	p := newFarPair(t)
	p.box.set(func() {
		p.box.answer = func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/x-odd")
			w.Header().Set("ETag", `"e1"`)
			if r.Header.Get("If-None-Match") == `"e1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.WriteHeader(http.StatusTeapot)
			_, _ = w.Write([]byte("\x00\xff\x01"))
		}
	})
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/api/workspaces/for-path?path=%2Fa%20b%2F%E4%BD%A0&x=1", ""},
		{"GET", "/api/files/a%2Fb%20c/d", ""},
		{"POST", "/api/workspaces/w1/files", `{"a":"'b"}`},
		{"PUT", "/api/workspaces/w1/files/x", "text"},
		{"PATCH", "/api/x", "{}"},
		{"DELETE", "/api/terminals/t1", ""},
	} {
		res, body := p.do(c.method, FarPrefix+"box"+c.path, c.body, "Content-Type", "text/odd", "Cookie", "secret=1", "Origin", "http://evil")
		if res.StatusCode != http.StatusTeapot || body != "\x00\xff\x01" || res.Header.Get("Content-Type") != "image/x-odd" || res.Header.Get("Etag") != `"e1"` {
			t.Error(c, res.StatusCode, res.Header, []byte(body))
		}
		asked := p.box.was()
		if len(asked) != 1 || asked[0].method != c.method || asked[0].uri != c.path || asked[0].body != c.body {
			t.Error(c, "was asked as", asked)
			continue
		}
		if h := asked[0].header; h.Get(farAsker) != "1" || h.Get("Cookie") != "" || h.Get("Origin") != "" || h.Get("Content-Type") != "text/odd" {
			t.Error(c, h)
		}
	}
	if res, _ := p.do("GET", FarPrefix+"box/api/x", "", "If-None-Match", `"e1"`); res.StatusCode != http.StatusNotModified {
		t.Error("a copy that is current was sent again:", res.StatusCode)
	}
	p.box.clean()
}

func TestFarPrefixRefuses(t *testing.T) {
	p := newFarPair(t)
	for _, path := range []string{
		"/api/../x", "/api/%2e%2e/x", "/api/a/%2E%2E%2fb", `/api/a%5Cb`, "/x", "/", "", "/api", "/api/", "/api//x", "/apix/y",
		"/api/herdr-remote/t/h/api/x", "/api/alma-remote/t/h", "/API/Alma-Remote/t", "/api/herdr/machine-alma/c/api/x", "/api/herdr/Machine%2Dalma/c/api/x",
		"/api/herdr/far-sockets/open", "/api/debug/heap", "/api/update/native-host", "/api/window-capture/native-host", "/api/native-power", "/debug/pprof/", "/api/a%00b",
	} {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("{}"))
		r.URL.Path, r.URL.RawPath = "", ""
		u, err := r.URL.Parse(FarPrefix + "box/")
		if err != nil {
			t.Fatal(err)
		}
		// As a client that doesn't tidy its path would send it.
		u.RawPath = FarPrefix + "box" + path
		if u.Path, err = url.PathUnescape(u.RawPath); err != nil {
			t.Fatal(err)
		}
		r.URL = u
		w := httptest.NewRecorder()
		if err := p.s.farPrefix(w, r, []byte("{}"), false); err != nil {
			t.Fatal(err)
		}
		if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "not_found") {
			t.Error(path, w.Code, w.Body)
		}
	}
	p.set(func() { p.phone = func(r *http.Request) bool { return r.Header.Get("X-Test-Phone") != "" } })
	if res, body := p.do("GET", FarPrefix+"box/api/x", "", "X-Test-Phone", "1"); res.StatusCode != http.StatusForbidden {
		t.Error("a phone:", res.StatusCode, body)
	}
	if _, res, err := p.dial("/ws/say/a", "X-Test-Phone", "1"); err == nil || res == nil || res.StatusCode != http.StatusForbidden {
		t.Error("a phone's socket:", err)
	}
	for _, path := range []string{"/ws/net-tunnel?to=10.0.0.1:80", "/ws/net%2Dtunnel?to=10.0.0.1:80", "/ws/Net-Tunnel?to=10.0.0.1:80"} {
		if _, res, err := p.dial(path, "Origin", p.here.URL); err == nil || res == nil || res.StatusCode != http.StatusForbidden {
			t.Error("a page's way out of that computer:", path, err)
		}
	}
	if asked := p.box.was(); len(asked) > 0 || len(p.socks) > 0 {
		t.Error("asked", asked, p.socks)
	}
	p.box.set(func() { p.box.env = []string{"ALMA_API_URL=http://127.0.0.1:1/", "ALMA_PORT=1"} })
	if res, body := p.do("GET", FarPrefix+"box/api/x", ""); res.StatusCode != http.StatusBadGateway || !strings.Contains(body, `"code":"no_alma"`) {
		t.Error("no Alma there:", res.StatusCode, body)
	}
}

// A socket under the prefix is one of that Alma's: what each side says comes
// to the other, whole and in order, and so does the end.
func TestFarSockets(t *testing.T) {
	p := newFarPair(t)
	a := p.open("/ws/say/a%2Fb?x=1%20")
	b := p.open("/ws/say/b")
	if got := p.socks; len(got) != 2 || got[0] != "/ws/say/a%2Fb?x=1%20" {
		t.Error("opened", got)
	}
	for _, m := range []struct {
		typ websocket.MessageType
		s   string
	}{
		{websocket.MessageText, "ls <a> & 你好\x1b[1m"}, {websocket.MessageBinary, "\x00\xff\n"}, {websocket.MessageBinary, ""},
		{websocket.MessageText, ""}, {websocket.MessageText, strings.Repeat("long ", 2<<20)},
	} {
		farWrite(t, a, m.typ, m.s)
		if typ, got := farRead(t, a); typ != m.typ || string(got) != m.s {
			t.Error(typ, len(got), "for", m.typ, len(m.s))
		}
	}
	farWrite(t, a, websocket.MessageText, "count 3000")
	farWrite(t, b, websocket.MessageText, "count 3000")
	for i := range 3000 {
		for name, c := range map[string]*websocket.Conn{"a": a, "b": b} {
			if _, got := farRead(t, c); string(got) != fmt.Sprint(i) {
				t.Fatal(name, "said", string(got), "for", i)
			}
		}
	}
	farWrite(t, a, websocket.MessageText, "bye")
	_, _, err := a.Read(context.Background())
	var ce websocket.CloseError
	if !errors.As(err, &ce) || ce.Code != 4321 || ce.Reason != "as asked" {
		t.Error("the end there:", err)
	}
	p.set(func() { p.closed = nil })
	_ = b.Close(websocket.StatusNormalClosure, "")
	farUntil(t, "box's socket stays open", func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return len(p.closed) == 1 && p.closed[0] == websocket.StatusNormalClosure
	})
	// No socket, no question.
	ln := p.s.Runtime.farSockets().line("box")
	farUntil(t, "box is asked on", func() bool {
		ln.mu.Lock()
		defer ln.mu.Unlock()
		return !ln.asking && !ln.sending && len(ln.socks) == 0
	})
	if _, res, err := p.dial("/ws/none"); err == nil || res == nil || res.StatusCode != http.StatusNotFound {
		t.Error("a socket box hasn't:", err)
	}
	p.box.clean()
}

// A command whose answer doesn't get back has been run, or not: nothing is
// lost by it, and nothing done twice.
func TestFarSocketsLostAnswers(t *testing.T) {
	p := newFarPair(t)
	c := p.open("/ws/say/a")
	n := 0
	p.box.set(func() {
		p.box.loses = func(line string) bool {
			if !strings.Contains(line, farSocketsPath) {
				return false
			}
			n++
			return n%2 == 1
		}
	})
	for i := range 6 {
		farWrite(t, c, websocket.MessageText, fmt.Sprint("m", i))
	}
	for i := range 6 {
		if _, got := farRead(t, c); string(got) != fmt.Sprint("m", i) {
			t.Fatal("said", string(got), "for", i)
		}
	}
	p.box.set(func() { p.box.loses = nil })
	farWrite(t, c, websocket.MessageText, "last")
	if _, got := farRead(t, c); string(got) != "last" {
		t.Fatal("said", string(got))
	}
}

// An Alma that was started anew has none of the sockets: their clients see
// them end, and open them again.
func TestFarSocketsStartedAnew(t *testing.T) {
	p := newFarPair(t)
	forget := func() {
		h := &p.there.farSocketHub
		h.mu.Lock()
		desks := maps.Clone(h.desks)
		h.mu.Unlock()
		for name, d := range desks {
			h.end(name, d)
		}
	}
	c := p.open("/ws/say/a")
	forget()
	// A new one is opened at once, and the old one isn't left hanging.
	d := p.open("/ws/say/b")
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	if _, _, err := c.Read(ctx); websocket.CloseStatus(err) != websocket.StatusServiceRestart {
		t.Error("the old socket:", err)
	}
	farWrite(t, d, websocket.MessageText, "still")
	if _, got := farRead(t, d); string(got) != "still" {
		t.Error(string(got))
	}
}

// A desk nobody asks for is closed with its sockets.
func TestFarSocketsLeft(t *testing.T) {
	p := newFarPair(t)
	p.there.farSocketHub.keep = 60 * time.Millisecond
	box := httptest.NewServer(farServe(p.reg, p.boxRest))
	defer box.Close()
	b, _ := json.Marshal(farSocketAsk{Desk: "gone", New: true, ID: "s1", Path: "/ws/say/a"})
	res, err := http.Post(box.URL+farSocketsPath+"open", "application/json", strings.NewReader(string(b)))
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatal(res, err)
	}
	_ = res.Body.Close()
	farUntil(t, "the socket stays open", func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return len(p.closed) == 1
	})
	if d := p.there.farSocketHub.desk("gone", false); d != nil {
		t.Error("the desk is kept")
	}
	// Only a program of that computer opens one.
	for path, want := range map[string]int{"/ws/say/a": http.StatusForbidden, "/api/x": http.StatusForbidden} {
		r := httptest.NewRequest(http.MethodPost, farSocketsPath+"open", nil)
		r.RemoteAddr = "192.168.1.7:5000"
		if status, _ := p.there.farSocketOpen(r, &farSocketAsk{Desk: "x", New: true, ID: "1", Path: path}); status != want {
			t.Error(path, status)
		}
	}
}

func TestFarSocketsOlderAlma(t *testing.T) {
	p := newFarPair(t)
	p.box.env = []string{"ALMA_API_URL=" + p.box.alma.URL + "/"}
	p.box.set(func() { p.box.health = farOldHealth })
	_, res, err := p.dial("/ws/say/a")
	if err == nil || res == nil || res.StatusCode != http.StatusBadGateway {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	if !strings.Contains(string(b), "too_old") {
		t.Error(string(b))
	}
}
