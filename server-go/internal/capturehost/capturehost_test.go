package capturehost

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
)

type fake struct {
	mu     sync.Mutex
	node   []string
	bodies []string
	status int
	reply  string
}

func rig(t *testing.T) (*router.Registry, *Service, *fake, *httptest.Server) {
	f := &fake{status: 200, reply: "PNGDATA"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.bodies = append(f.bodies, r.URL.Path+" "+r.Header.Get(TokenHeader)+" "+string(b))
		st, rep := f.status, f.reply
		f.mu.Unlock()
		w.WriteHeader(st)
		_, _ = io.WriteString(w, rep)
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	s := &Service{
		Node: func(_ context.Context, op, url, token string, session map[string]string) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			line := op + " " + url + " " + token
			if session != nil {
				line += " " + session["DISPLAY"] + " " + session["XAUTHORITY"]
			}
			f.node = append(f.node, line)
			return nil
		},
		Now:     func() time.Time { return time.Date(2026, 3, 4, 5, 6, 7, 0, time.Local) },
		TempDir: func() string { return dir },
	}
	reg := router.New("")
	s.Register(reg)
	return reg, s, f, srv
}

func do(t *testing.T, reg *router.Registry, target, body string) (int, string, error) {
	t.Helper()
	req := httptest.NewRequest("POST", target, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:5555"
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	b, over, err := httpx.ReadBody(req, httpx.BodyLimit)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	err = reg.Lookup(req).Handler(w, req, b, over)
	return w.Code, strings.TrimSpace(w.Body.String()), err
}

func want(t *testing.T, reg *router.Registry, target, body string, status int, out string) {
	t.Helper()
	st, got, err := do(t, reg, target, body)
	if err != nil || st != status || got != out {
		t.Fatalf("%s %s: %v %d %s, want %d %s", target, body, err, st, got, status, out)
	}
}

const tok = "0123456789abcdef"

func TestRegisterAndCapture(t *testing.T) {
	reg, s, f, srv := rig(t)
	want(t, reg, "/api/window-capture", `{}`, 500, `{"error":"Alma main window is not available"}`)
	want(t, reg, "/api/window-capture/native-host", `{"url":"`+srv.URL+`","token":"short"}`, 400, `{"error":"url and token (16+ characters) are required"}`)
	want(t, reg, "/api/window-capture/native-host", `{"url":"`+srv.URL+`//","token":"`+tok+`"}`, 200, `{"success":true}`)
	if f.node[0] != "set "+srv.URL+"// "+tok {
		t.Fatal(f.node)
	}
	want(t, reg, "/api/window-capture", `{"redact":false,"padding":12,"shadow":"no","background":"#fff","output":"rel.png"}`, 200,
		`{"path":"`+esc(filepath.Join(s.TempDir(), "Alma 2026-03-04 at 05.06.07.png"))+`","bytes":7}`)
	if got := f.bodies[0]; got != `/capture `+tok+` {"redact":false,"background":"#fff","padding":12}` {
		t.Fatal(got)
	}
	out := filepath.Join(s.TempDir(), "x.png")
	want(t, reg, "/api/window-capture", `{"output":"`+esc(out)+`"}`, 200, `{"path":"`+esc(out)+`","bytes":7}`)
	if b, _ := os.ReadFile(out); string(b) != "PNGDATA" {
		t.Fatal(string(b))
	}
	missing := filepath.Join(s.TempDir(), "no", "x.png")
	want(t, reg, "/api/window-capture", `{"output":"`+esc(missing)+`"}`, 500, `{"error":"ENOENT: no such file or directory, open '`+esc(missing)+`'"}`)
	want(t, reg, "/api/window-capture", `{"output":"`+esc(s.TempDir())+`"}`, 500, `{"error":"EISDIR: illegal operation on a directory, open '`+esc(s.TempDir())+`'"}`)

	for _, c := range []struct {
		status      int
		reply, want string
	}{
		{500, `{"error":"Screen Recording is off"}`, "Screen Recording is off"},
		{503, `{"error":""}`, "Window capture failed (503)"},
		{502, `not json`, "Window capture failed (502)"},
		{500, "\uFEFF" + `{"error":7}`, "7"},
		{500, `{"error":[]}`, "Window capture failed"},
	} {
		f.mu.Lock()
		f.status, f.reply = c.status, c.reply
		f.mu.Unlock()
		want(t, reg, "/api/window-capture", ``, 500, `{"error":`+jsonx.MarshalString(c.want)+`}`)
	}

	// A host that stops answering is dropped, here and in Node.
	srv.Close()
	want(t, reg, "/api/window-capture", `{}`, 500, `{"error":"Alma main window is not available"}`)
	if got := f.node[len(f.node)-1]; got != "drop "+srv.URL+" "+tok {
		t.Fatal(f.node)
	}
}

func TestNodeOwned(t *testing.T) {
	reg, _, f, _ := rig(t)
	req := httptest.NewRequest("POST", "/api/window-capture/native-host", strings.NewReader(`{}`))
	req.RemoteAddr = "10.0.0.2:1"
	w := httptest.NewRecorder()
	_ = reg.Lookup(req).Handler(w, req, []byte(`{}`), false)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
	// A URL Go does not parse as WHATWG does: Node's, for good.
	if _, _, err := do(t, reg, "/api/window-capture/native-host", `{"url":"http://LOCALHOST:80","token":"`+tok+`"}`); !errors.Is(err, httpx.ErrDefer) {
		t.Fatal(err)
	}
	for _, b := range []string{`{}`, `{"url":"http://127.0.0.1:9","token":"` + tok + `"}`} {
		if _, _, err := do(t, reg, "/api/window-capture", b); !errors.Is(err, httpx.ErrDefer) {
			t.Fatal(b, err)
		}
	}
	if len(f.node) != 0 {
		t.Fatal(f.node)
	}
}

// A failed mirror (Node still starting, or a refusal) keeps the host in Go:
// capture and the screen routes work, and the next registration mirrors it
// again.
func TestFailedMirrorKeepsHost(t *testing.T) {
	reg, s, _, srv := rig(t)
	mirrors := 0
	s.Node = func(context.Context, string, string, string, map[string]string) error {
		mirrors++
		if mirrors == 1 {
			return context.DeadlineExceeded
		}
		return nil
	}
	// Node holds the next registration, but Go's screen routes still read
	// Go's host: clearing it left screen-live saying "Open the Alma app on
	// this computer" until the app restarted.
	want(t, reg, "/api/window-capture/native-host", `{"url":"`+srv.URL+`","token":"`+tok+`"}`, 200, `{"success":true}`)
	if s.NodeOwned() {
		t.Fatal("failed mirror handed the group to Node")
	}
	if _, err := s.ScreenGrab(context.Background(), ScreenShotArgs{}); err != nil {
		t.Fatal("screen after failed mirror:", err)
	}
	want(t, reg, "/api/window-capture", `{"output":"x.png"}`, 200,
		`{"path":"`+esc(filepath.Join(s.TempDir(), "Alma 2026-03-04 at 05.06.07.png"))+`","bytes":7}`)
	// The native app registers again 30 s later: the mirror is retried.
	want(t, reg, "/api/window-capture/native-host", `{"url":"`+srv.URL+`","token":"`+tok+`"}`, 200, `{"success":true}`)
	if mirrors != 2 {
		t.Fatal("mirror not retried:", mirrors)
	}
}

func TestTimeout(t *testing.T) {
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-block }))
	defer srv.Close()
	defer close(block)
	s := &Service{Node: func(context.Context, string, string, string, map[string]string) error { return nil }}
	h := &host{url: srv.URL, token: tok}
	ctx, cancel := context.WithTimeoutCause(context.Background(), 50*time.Millisecond, errTimeout)
	defer cancel()
	_, msg, gone := s.call(ctx, h, jsonx.NewObject())
	if gone || msg != "Timed out waiting for the window capture to complete" {
		t.Fatal(msg, gone)
	}
}

func TestNodeMayAccept(t *testing.T) {
	for u, want := range map[string]bool{
		"not a url": false, "https://127.0.0.1:9": false, "http://example.com": false, "http://10.0.0.1:9": false,
		"ftp://localhost": false, "http://": false, "http://[::2]:9": false, "http://[::ffff:127.0.0.1]": false,
		"http://localhost.": false, "http://127.0.0.1.5.6": false, "http://0x7f.1.2": false,
		"http://LOCALHOST:80": true, "http://127.1": true, "http://0x7f000001/": true, "http://017700000001": true,
		"http://u:p@127.0.0.1:9": true, " http://localhost\t:9": true, "http://[0::1]": true, "http://%6cocalhost": true,
		"http:\\\\127.0.0.1": true, "http://2130706433": true, "http://127.0.0.1.": true, "http://4294967296": false,
	} {
		if got := nodeMayAccept(u); got != want {
			t.Errorf("%q: %v", u, got)
		}
	}
}

// esc is s as the inside of a JSON string, so a Windows path keeps its
// backslashes in a hand-written body.
func esc(s string) string {
	b, _ := json.Marshal(s)
	return string(b[1 : len(b)-1])
}

// G23: with Node not up, a registration stays in Go: no mirror, the
// keep-awake post on a change only, the capture served, a dead host dropped
// without Node; Resync hands the host over once Node is up.
func TestIdleRegistration(t *testing.T) {
	reg, s, f, srv := rig(t)
	up := false
	s.NodeUp = func() bool { return up }
	posts := func() []string {
		f.mu.Lock()
		defer f.mu.Unlock()
		var out []string
		for _, b := range f.bodies {
			if strings.HasPrefix(b, "/keep-awake ") {
				out = append(out, b)
			}
		}
		return out
	}
	waitPosts := func(n int) {
		t.Helper()
		for i := 0; i < 200 && len(posts()) < n; i++ {
			time.Sleep(10 * time.Millisecond)
		}
		if got := posts(); len(got) != n {
			t.Fatalf("keep-awake posts %v, want %d", got, n)
		}
	}
	s.Resync() // no host: nothing to hand over
	want(t, reg, "/api/window-capture/native-host", `{"url":"`+srv.URL+`/","token":"`+tok+`"}`, 200, `{"success":true}`)
	waitPosts(1)
	if got := posts()[0]; got != "/keep-awake "+tok+` {"blockers":{}}` {
		t.Fatal(got)
	}
	// The same host again: no change, no post.
	want(t, reg, "/api/window-capture/native-host", `{"url":"`+srv.URL+`","token":"`+tok+`"}`, 200, `{"success":true}`)
	time.Sleep(50 * time.Millisecond)
	waitPosts(1)
	// Another token is a change.
	tok2 := tok + "-2"
	want(t, reg, "/api/window-capture/native-host", `{"url":"`+srv.URL+`","token":"`+tok2+`"}`, 200, `{"success":true}`)
	waitPosts(2)
	if len(f.node) != 0 {
		t.Fatalf("Node was asked while not up: %v", f.node)
	}
	want(t, reg, "/api/window-capture", `{"output":"rel.png"}`, 200,
		`{"path":"`+esc(filepath.Join(s.TempDir(), "Alma 2026-03-04 at 05.06.07.png"))+`","bytes":7}`)

	// Node comes up: Resync gives it the host, once per ready child.
	up = true
	s.Resync()
	if strings.Join(f.node, "|") != "set "+srv.URL+" "+tok2 {
		t.Fatal(f.node)
	}
	// While up, registrations mirror as before.
	want(t, reg, "/api/window-capture/native-host", `{"url":"`+srv.URL+`","token":"`+tok+`"}`, 200, `{"success":true}`)
	if f.node[len(f.node)-1] != "set "+srv.URL+" "+tok {
		t.Fatal(f.node)
	}
	waitPosts(2) // Node posts its own keep-awake; Go does not

	// Node gone again, the host dead: dropped in Go only.
	up = false
	f.node = nil
	srv.Close()
	want(t, reg, "/api/window-capture", `{}`, 500, `{"error":"Alma main window is not available"}`)
	if len(f.node) != 0 {
		t.Fatalf("drop reached Node: %v", f.node)
	}
	up = true
	s.Resync()
	if len(f.node) != 0 {
		t.Fatalf("Resync with no host: %v", f.node)
	}

	// A Resync that fails keeps the host in Go.
	reg2, s2, f2, srv2 := rig(t)
	s2.NodeUp = func() bool { return false }
	want(t, reg2, "/api/window-capture/native-host", `{"url":"`+srv2.URL+`","token":"`+tok+`"}`, 200, `{"success":true}`)
	s2.Node = func(context.Context, string, string, string, map[string]string) error { return errors.New("down") }
	s2.Resync()
	want(t, reg2, "/api/window-capture", `{"output":"x.png"}`, 200,
		`{"path":"`+esc(filepath.Join(s2.TempDir(), "Alma 2026-03-04 at 05.06.07.png"))+`","bytes":7}`)
	_ = f2
}

func TestScreenShot(t *testing.T) {
	s := &Service{}
	if _, err := s.ScreenShot(context.Background(), 1920, 0.7); !errors.Is(err, ErrNoHost) {
		t.Fatalf("no host: %v", err)
	}
	var got map[string]any
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/screen/shot" || r.Header.Get(TokenHeader) != "tok-0123456789abcdef" {
			http.Error(w, "no", 403)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		if got["maxWidth"] == 64.0 {
			w.WriteHeader(500)
			_, _ = io.WriteString(w, `{"error":"Windows is showing its lock screen","code":"locked"}`)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte{0xff, 0xd8, 0xff, 0xd9})
	}))
	defer app.Close()
	s.host = &host{url: app.URL, token: "tok-0123456789abcdef"}
	b, err := s.ScreenShot(context.Background(), 1920, 0.7)
	if err != nil || len(b) != 4 || b[0] != 0xff {
		t.Fatalf("shot: %v %v", b, err)
	}
	if got["maxWidth"] != 1920.0 || got["quality"] != 0.7 || got["cursor"] != false {
		t.Fatalf("request: %v", got)
	}
	if _, err := s.ScreenShot(context.Background(), 64, 0.4); err == nil || err.Error() != "Windows is showing its lock screen" {
		t.Fatalf("error: %v", err)
	}
}

// The native app's graphical session (Linux) is kept with its host and
// handed to Node, which takes the session as its own (screen-linux).
func TestG202iSession(t *testing.T) {
	reg, s, f, srv := rig(t)
	up := true
	s.NodeUp = func() bool { return up }
	want(t, reg, "/api/window-capture/native-host", `{"url":"`+srv.URL+`","token":"`+tok+`","session":{"DISPLAY":":1","XAUTHORITY":"/run/user/1000/gdm/Xauthority","HOME":"/root"}}`, 200, `{"success":true}`)
	if got := s.Session(); len(got) != 2 || got["DISPLAY"] != ":1" || got["XAUTHORITY"] != "/run/user/1000/gdm/Xauthority" {
		t.Fatal(got)
	}
	if f.node[0] != "set "+srv.URL+" "+tok+" :1 /run/user/1000/gdm/Xauthority" {
		t.Fatal(f.node)
	}
	// A copy: the caller can't change what is kept.
	s.Session()["DISPLAY"] = ":9"
	if s.Session()["DISPLAY"] != ":1" {
		t.Fatal(s.Session())
	}
	// Registered while Node was down, handed over when it is up.
	up = false
	want(t, reg, "/api/window-capture/native-host", `{"url":"`+srv.URL+`","token":"`+tok+`","session":{"WAYLAND_DISPLAY":"wayland-1"}}`, 200, `{"success":true}`)
	if got := s.Session(); len(got) != 1 || got["WAYLAND_DISPLAY"] != "wayland-1" || len(f.node) != 1 {
		t.Fatal(got, f.node)
	}
	up = true
	s.Resync()
	if len(f.node) != 2 || f.node[1] != "set "+srv.URL+" "+tok+"  " {
		t.Fatal(f.node)
	}
	// No display reported: no session.
	want(t, reg, "/api/window-capture/native-host", `{"url":"`+srv.URL+`","token":"`+tok+`","session":{"XAUTHORITY":"/x"}}`, 200, `{"success":true}`)
	if s.Session() != nil || f.node[2] != "set "+srv.URL+" "+tok {
		t.Fatal(s.Session(), f.node)
	}
}
