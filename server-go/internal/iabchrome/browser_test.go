package iabchrome

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func envOf(kv map[string]string) func(string) string {
	return func(k string) string { return kv[k] }
}

func TestAddress(t *testing.T) {
	for in, want := range map[string]string{
		"example.com":               "https://example.com",
		" example.com/a?b=c ":       "https://example.com/a?b=c",
		"http://example.com":        "http://example.com",
		"//example.com/x":           "https://example.com/x",
		"localhost:3000/a":          "http://localhost:3000/a",
		"app.localhost":             "http://app.localhost",
		"127.0.0.1:8080":            "http://127.0.0.1:8080",
		"[::1]:8080/x":              "http://[::1]:8080/x",
		"192.168.1.4":               "http://192.168.1.4",
		"example.com:8443":          "https://example.com:8443",
		"/srv/a b/index.html":       "file:///srv/a%20b/index.html",
		"about:blank":               "about:blank",
		"data:text/html,<b>x</b>":   "data:text/html,<b>x</b>",
		"localhost.example.com":     "https://localhost.example.com",
		"example.com?to=localhost":  "https://example.com?to=localhost",
		"example.com#http://x.test": "example.com#http://x.test",
	} {
		if got, err := address(in); err != nil || got != want {
			t.Errorf("address(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := address("  "); err == nil {
		t.Error("no address was taken")
	}
}

func TestFileNames(t *testing.T) {
	res := func(addr, disposition string) *http.Response {
		u, _ := url.Parse(addr)
		h := http.Header{}
		if disposition != "" {
			h.Set("Content-Disposition", disposition)
		}
		return &http.Response{Header: h, Request: &http.Request{URL: u}}
	}
	for _, c := range []struct{ addr, disposition, want string }{
		{"https://a.test/x/report.pdf?v=2", "", "report.pdf"},
		{"https://a.test/x", `attachment; filename="q 3.csv"`, "q 3.csv"},
		{"https://a.test/", "", "download"},
		{"https://a.test", "attachment", "download"},
	} {
		if got := fileName(res(c.addr, c.disposition)); got != c.want {
			t.Errorf("fileName(%s, %s) = %q, want %q", c.addr, c.disposition, got, c.want)
		}
	}
	for in, want := range map[string]string{"": "page", "Q3 report (final).v2": "Q3_report_final_.v2", "周报": "_", strings.Repeat("a", 90): strings.Repeat("a", 80)} {
		if got := exportName(in); got != want {
			t.Errorf("exportName(%q) = %q, want %q", in, got, want)
		}
	}
}

// A site names its own downloads; no name leaves the folder asked for.
func TestOutPathStaysInTheFolder(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	for _, c := range []struct{ out, name, want string }{
		{"", "a.txt", "Downloads/a.txt"},
		{"", "../../.ssh/authorized_keys", "Downloads/.._.._.ssh_authorized_keys"},
		{"", `..\..\x.txt`, "Downloads/.._.._x.txt"},
		{"", "..", "Downloads/download"},
		{"", "", "Downloads/download"},
		{dir, "a.txt", "a.txt"},
		{dir + "/new/", "a.txt", "new/a.txt"},
		{dir + "/b.txt", "a.txt", "b.txt"},
	} {
		got, err := outPath(c.out, c.name)
		if want := filepath.Join(dir, filepath.FromSlash(c.want)); err != nil || got != want {
			t.Errorf("outPath(%q, %q) = %q, %v; want %q", c.out, c.name, got, err, want)
		}
	}
}

func TestSaveIsWholeOrNothing(t *testing.T) {
	dir := t.TempDir()
	to := filepath.Join(dir, "a.txt")
	if n, err := save(to, strings.NewReader("hello")); err != nil || n != 5 {
		t.Fatal(n, err)
	}
	if _, err := save(to, failing{}); err == nil {
		t.Fatal("a broken download was kept")
	}
	if b, _ := os.ReadFile(to); string(b) != "hello" {
		t.Fatalf("the file before was lost: %q", b)
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Fatalf("left behind: %v", left)
	}
}

type failing struct{}

func (failing) Read([]byte) (int, error) { return 0, os.ErrClosed }

func TestBypassList(t *testing.T) {
	if got := bypassList(" localhost, .corp.test ,,10.0.0.0/8"); got != "localhost;*.corp.test;10.0.0.0/8" {
		t.Fatal(got)
	}
	if got := bypassList(""); got != "" {
		t.Fatal(got)
	}
}

// What the owner keeps in the server's environment stays there.
func TestChildEnvLeavesKeysOut(t *testing.T) {
	got := childEnv([]string{
		"HOME=/h", "PATH=/bin", "LC_ALL=C", "XDG_CONFIG_HOME=/c", "https_proxy=http://p:1",
		"OPENAI_API_KEY=k", "ALMA_RELAY_TOKEN=k", "AWS_SECRET_ACCESS_KEY=k", "LD_PRELOAD=/x.so",
		"DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus",
	})
	want := []string{"HOME=/h", "PATH=/bin", "LC_ALL=C", "XDG_CONFIG_HOME=/c", "https_proxy=http://p:1", "DBUS_SESSION_BUS_ADDRESS=disabled:"}
	if !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
}

func TestOff(t *testing.T) {
	for v, want := range map[string]bool{"0": true, " FALSE ": true, "no": true, "off": true, "": false, "1": false} {
		if got := Off(envOf(map[string]string{EnvOn: v})); got != (want || !supported) {
			t.Errorf("Off(%q) = %v", v, got)
		}
	}
}

func TestFindBrowser(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the folders of a Linux system")
	}
	dir := t.TempDir()
	put := func(p, body string, mode os.FileMode) string {
		p = filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	named := put("own/my-chrome", "#!/bin/sh\n", 0o755)
	plain := put("own/notes.txt", "x", 0o644)
	if got := findBrowser(envOf(map[string]string{EnvPath: named})); got != named {
		t.Fatalf("the named browser: %q", got)
	}
	for _, p := range []string{plain, filepath.Join(dir, "own"), filepath.Join(dir, "missing")} {
		if got := findBrowser(envOf(map[string]string{EnvPath: p, "PATH": filepath.Dir(named)})); got != "" {
			t.Fatalf("%s can't run, and %q was taken in its place", p, got)
		}
	}
	// A plain browser before Ubuntu's script for the snap, whatever the order.
	put("a/google-chrome-stable", "#!/bin/sh\nexec /snap/bin/chromium \"$@\"\n", 0o755)
	real := put("b/google-chrome-stable", "#!/bin/sh\n", 0o755)
	if got := findBrowser(envOf(map[string]string{"PATH": filepath.Join(dir, "a") + ":" + filepath.Join(dir, "b")})); got != real {
		t.Fatalf("got %q, want %q", got, real)
	}
	// Playwright's newest, by number and not by name.
	put("pw/chromium-999/chrome-linux/chrome", "", 0o755)
	newest := put("pw/chromium-1200/chrome-linux64/chrome", "", 0o755)
	put("pw/chromium_headless_shell-1300/chrome-linux/chrome", "", 0o755)
	if got := playwrightBrowser(envOf(map[string]string{"PLAYWRIGHT_BROWSERS_PATH": filepath.Join(dir, "pw")})); got != newest {
		t.Fatalf("got %q, want %q", got, newest)
	}
}

// Without a browser to run, the answer says what to do; nothing is started.
func TestNoBrowserSaysWhatToDo(t *testing.T) {
	if !supported {
		t.Skip("no browser of its own on this system")
	}
	missing := filepath.Join(t.TempDir(), "chrome")
	b := New(Config{Dir: t.TempDir(), Env: envOf(map[string]string{EnvPath: missing}), Logf: t.Logf})
	defer b.Close()
	in := jsonx.NewObject()
	in.Set("url", "example.com")
	in.Set("thread", "t1")
	status, out := b.Request(context.Background(), "navigate", in)
	o, _ := jsonx.AsObject(out)
	if msg := text(o.Val("error")); status != 500 || !strings.Contains(msg, EnvPath) || !strings.Contains(msg, missing) {
		t.Fatalf("%d %s", status, jsonx.MarshalString(out))
	}
	if n := len(b.Targets()); n != 0 {
		t.Fatalf("%d pages of a browser that never ran", n)
	}
	// Nothing is open: an op on a page says so, and starts nothing either.
	if status, out = b.Request(context.Background(), "click", in); status != 200 || !strings.Contains(jsonx.MarshalString(out), errNoPage.Error()) {
		t.Fatalf("%d %s", status, jsonx.MarshalString(out))
	}
	if status, _ = b.Request(context.Background(), "nonsense", in); status != 404 {
		t.Fatal(status)
	}
}

func TestStartErrorsSayWhatToDo(t *testing.T) {
	for stderr, want := range map[string]string{
		"[1:1:ERROR] Running as root without --no-sandbox is not supported.\n":              "another user",
		"[1:1:FATAL:zygote_host_impl_linux.cc(128)] No usable sandbox! \n":                  "AppArmor",
		"/x/chrome: error while loading shared libraries: libnss3.so: cannot open shared\n": "libnss3.so",
		"line one\nline two\n": "line two",
		"":                     "file does not exist",
	} {
		if got := startError("/x/chrome", os.ErrNotExist, stderr).Error(); !strings.Contains(got, want) {
			t.Errorf("%q: %s", stderr, got)
		}
	}
}

// A container made anew finds the lock of its old host name in the profile.
func TestFreeProfileOfAnotherHost(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no lock of that kind")
	}
	dir := t.TempDir()
	if err := os.Symlink("old-container-7", filepath.Join(dir, "SingletonLock")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Cookies"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := freeProfile(dir); err != nil {
		t.Fatal(err)
	}
	left, _ := os.ReadDir(dir)
	if len(left) != 1 || left[0].Name() != "Cookies" {
		t.Fatal(left)
	}
}

type fakeCDP struct {
	t *testing.T

	sr *io.PipeReader
	sw *io.PipeWriter

	wmu sync.Mutex
	mu  sync.Mutex

	nextTarget int
	targets    map[string]*fakeTarget
	sessions   map[string]*fakeTarget
	closed     []string
	blankReads int

	onNavigate func(f *fakeCDP, tgt *fakeTarget, addr string) (map[string]any, error)
}

type fakeTarget struct {
	id, session string
	url, title  string
}

func newFakeBrowser(t *testing.T, onNav func(f *fakeCDP, tgt *fakeTarget, addr string) (map[string]any, error)) (*Browser, *fakeCDP) {
	t.Helper()
	bRead, sWrite := io.Pipe()
	sRead, bWrite := io.Pipe()
	f := &fakeCDP{
		t:          t,
		sr:         sRead,
		sw:         sWrite,
		targets:    map[string]*fakeTarget{},
		sessions:   map[string]*fakeTarget{},
		onNavigate: onNav,
	}
	b := New(Config{Dir: t.TempDir(), Logf: t.Logf})
	l := &live{
		exited:    make(chan struct{}),
		bySession: map[string]*page{},
		byTarget:  map[string]*page{},
	}
	l.c = newConn(bRead, bWrite, func(e event) { b.on(l, e) })
	b.live = l
	go f.serve()
	t.Cleanup(func() {
		l.c.fail(errGone)
		_ = sRead.Close()
		_ = sWrite.Close()
		b.mu.Lock()
		b.closed = true
		if b.idle != nil {
			b.idle.Stop()
		}
		if b.saver != nil {
			b.saver.Stop()
		}
		b.mu.Unlock()
	})
	return b, f
}

func (f *fakeCDP) send(msg map[string]any) {
	b, _ := json.Marshal(msg)
	f.wmu.Lock()
	_, _ = f.sw.Write(append(b, 0))
	f.wmu.Unlock()
}

func (f *fakeCDP) emit(session, method string, params map[string]any) {
	msg := map[string]any{"method": method, "params": params}
	if session != "" {
		msg["sessionId"] = session
	}
	f.send(msg)
}

func (f *fakeCDP) serve() {
	br := bufio.NewReader(f.sr)
	for {
		raw, err := br.ReadBytes(0)
		if err != nil {
			return
		}
		var req struct {
			ID        int64           `json:"id"`
			SessionID string          `json:"sessionId"`
			Method    string          `json:"method"`
			Params    json.RawMessage `json:"params"`
		}
		if json.Unmarshal(raw[:len(raw)-1], &req) != nil {
			continue
		}
		go f.handle(req.ID, req.SessionID, req.Method, req.Params)
	}
}

func (f *fakeCDP) handle(id int64, session, method string, params json.RawMessage) {
	reply := func(res any, errMsg string) {
		msg := map[string]any{"id": id}
		if errMsg != "" {
			msg["error"] = map[string]any{"message": errMsg}
		} else if res != nil {
			msg["result"] = res
		} else {
			msg["result"] = map[string]any{}
		}
		f.send(msg)
	}
	switch method {
	case "Target.createTarget":
		f.mu.Lock()
		f.nextTarget++
		tid := fmt.Sprintf("t%d", f.nextTarget)
		f.targets[tid] = &fakeTarget{id: tid, url: "about:blank"}
		f.mu.Unlock()
		reply(map[string]any{"targetId": tid}, "")
	case "Target.attachToTarget":
		var p struct{ TargetID string }
		_ = json.Unmarshal(params, &p)
		f.mu.Lock()
		tgt := f.targets[p.TargetID]
		sid := "s-" + p.TargetID
		if tgt != nil {
			tgt.session = sid
			f.sessions[sid] = tgt
		}
		f.mu.Unlock()
		reply(map[string]any{"sessionId": sid}, "")
	case "Target.closeTarget":
		var p struct{ TargetID string }
		_ = json.Unmarshal(params, &p)
		f.mu.Lock()
		f.closed = append(f.closed, p.TargetID)
		f.mu.Unlock()
		reply(map[string]any{"success": true}, "")
	case "Page.navigate":
		var p struct{ URL string }
		_ = json.Unmarshal(params, &p)
		f.mu.Lock()
		tgt := f.sessions[session]
		f.mu.Unlock()
		if f.onNavigate != nil {
			res, err := f.onNavigate(f, tgt, p.URL)
			if err != nil {
				reply(nil, err.Error())
				return
			}
			reply(res, "")
			return
		}
		reply(map[string]any{}, "")
	case "Page.getNavigationHistory":
		f.mu.Lock()
		tgt := f.sessions[session]
		u := "about:blank"
		if tgt != nil {
			u = tgt.url
		}
		if u == "about:blank" {
			f.blankReads++
		}
		f.mu.Unlock()
		reply(map[string]any{
			"currentIndex": 1,
			"entries": []map[string]any{
				{"id": 1, "url": "about:blank"},
				{"id": 2, "url": u},
			},
		}, "")
	case "Runtime.evaluate":
		f.mu.Lock()
		tgt := f.sessions[session]
		u, title := "about:blank", ""
		if tgt != nil {
			u, title = tgt.url, tgt.title
		}
		if u == "about:blank" {
			f.blankReads++
		}
		f.mu.Unlock()
		reply(map[string]any{
			"result": map[string]any{
				"value": map[string]any{"url": u, "title": title, "text": title},
			},
		}, "")
	case "Target.getTargetInfo":
		var p struct{ TargetID string }
		_ = json.Unmarshal(params, &p)
		f.mu.Lock()
		tgt := f.targets[p.TargetID]
		u, title := "", ""
		if tgt != nil {
			u, title = tgt.url, tgt.title
		}
		f.mu.Unlock()
		reply(map[string]any{"targetInfo": map[string]any{"targetId": p.TargetID, "url": u, "title": title}}, "")
	default:
		reply(map[string]any{}, "")
	}
}

func TestRestoreFailureDoesNotStrandTab(t *testing.T) {
	var attempts atomic.Int32
	b, f := newFakeBrowser(t, func(f *fakeCDP, tgt *fakeTarget, addr string) (map[string]any, error) {
		n := attempts.Add(1)
		if n == 1 {
			f.mu.Lock()
			tgt.url, tgt.title = "chrome-error://chromewebdata/", ""
			f.mu.Unlock()
			f.emit("", "Target.targetInfoChanged", map[string]any{
				"targetInfo": map[string]any{"targetId": tgt.id, "url": "chrome-error://chromewebdata/", "title": ""},
			})
			return map[string]any{"errorText": "net::ERR_CONNECTION_REFUSED"}, nil
		}
		f.mu.Lock()
		tgt.url, tgt.title = addr, "Home"
		f.mu.Unlock()
		loader := "L2"
		go func() {
			f.emit(tgt.session, "Page.lifecycleEvent", map[string]any{"frameId": tgt.id, "loaderId": loader, "name": "init"})
			f.emit("", "Target.targetInfoChanged", map[string]any{
				"targetInfo": map[string]any{"targetId": tgt.id, "url": addr, "title": "Home"},
			})
			f.emit(tgt.session, "Page.lifecycleEvent", map[string]any{"frameId": tgt.id, "loaderId": loader, "name": "load"})
		}()
		return map[string]any{"loaderId": loader}, nil
	})
	b.tabs["w1"] = &tab{key: "w1", url: "http://example.test/home", title: "Home", used: time.Now()}

	in := obj("workspace", "w1")
	st, out := b.Request(context.Background(), "info", in)
	if st != 500 || !strings.Contains(jsonx.MarshalString(out), "ERR_CONNECTION_REFUSED") {
		t.Fatalf("first restore: %d %s", st, jsonx.MarshalString(out))
	}

	b.mu.Lock()
	pagesAfterFail := len(b.tabs["w1"].pages)
	urlAfterFail := b.tabs["w1"].url
	b.mu.Unlock()
	if pagesAfterFail != 0 {
		t.Fatalf("failed restore left %d page(s) attached", pagesAfterFail)
	}
	if urlAfterFail != "http://example.test/home" {
		t.Fatalf("tab URL was clobbered to %q", urlAfterFail)
	}

	st, out = b.Request(context.Background(), "info", in)
	o, _ := jsonx.AsObject(out)
	if st != 200 || text(o.Val("url")) != "http://example.test/home" || text(o.Val("title")) != "Home" {
		t.Fatalf("retry restore: %d %s", st, jsonx.MarshalString(out))
	}
	f.mu.Lock()
	closed := append([]string(nil), f.closed...)
	f.mu.Unlock()
	if !slices.Contains(closed, "t1") {
		t.Fatalf("failed target t1 was not closed: closed=%v", closed)
	}
}

func TestRestoreConcurrentWaitsForNavigation(t *testing.T) {
	navStarted := make(chan struct{}, 2)
	releaseNav := make(chan struct{})
	b, f := newFakeBrowser(t, func(f *fakeCDP, tgt *fakeTarget, addr string) (map[string]any, error) {
		navStarted <- struct{}{}
		loader := "L1"
		go func() {
			f.emit(tgt.session, "Page.lifecycleEvent", map[string]any{"frameId": tgt.id, "loaderId": loader, "name": "init"})
			<-releaseNav
			f.mu.Lock()
			tgt.url, tgt.title = addr, "Ready"
			f.mu.Unlock()
			f.emit("", "Target.targetInfoChanged", map[string]any{
				"targetInfo": map[string]any{"targetId": tgt.id, "url": addr, "title": "Ready"},
			})
			f.emit(tgt.session, "Page.lifecycleEvent", map[string]any{"frameId": tgt.id, "loaderId": loader, "name": "load"})
		}()
		return map[string]any{"loaderId": loader}, nil
	})
	b.tabs["w1"] = &tab{key: "w1", url: "http://example.test/ready", title: "Ready", used: time.Now()}

	type res struct {
		status int
		out    any
	}
	r1Ch := make(chan res, 1)
	r2Ch := make(chan res, 1)
	go func() {
		st, out := b.Request(context.Background(), "read", obj("workspace", "w1"))
		r1Ch <- res{st, out}
	}()
	<-navStarted

	// Request 2 arrives while Request 1 is still restoring the parked tab.
	go func() {
		st, out := b.Request(context.Background(), "info", obj("workspace", "w1"))
		r2Ch <- res{st, out}
	}()

	// A third caller with a short deadline should fail promptly instead of
	// hanging behind Request 1's restore.
	shortCtx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	st3, _ := b.Request(shortCtx, "info", obj("workspace", "w1"))
	if st3 != 500 {
		t.Fatalf("short-deadline waiter unexpectedly succeeded: %d", st3)
	}

	// Request 2 must still be waiting (not answered with about:blank).
	select {
	case got := <-r2Ch:
		t.Fatalf("concurrent request answered before restore finished: %d %s", got.status, jsonx.MarshalString(got.out))
	case <-time.After(60 * time.Millisecond):
	}

	close(releaseNav)
	r1 := <-r1Ch
	r2 := <-r2Ch
	if r1.status != 200 || !strings.Contains(jsonx.MarshalString(r1.out), "Ready") {
		t.Fatalf("r1: %d %s", r1.status, jsonx.MarshalString(r1.out))
	}
	o2, _ := jsonx.AsObject(r2.out)
	if r2.status != 200 || text(o2.Val("url")) != "http://example.test/ready" || text(o2.Val("title")) != "Ready" {
		t.Fatalf("r2: %d %s", r2.status, jsonx.MarshalString(r2.out))
	}
	f.mu.Lock()
	targets := f.nextTarget
	blankReads := f.blankReads
	f.mu.Unlock()
	if targets != 1 {
		t.Fatalf("expected 1 target created, got %d", targets)
	}
	if blankReads != 0 {
		t.Fatalf("observed %d read(s) against about:blank", blankReads)
	}
}

func TestNavigateFailureOnParkedTabKeepsRememberedURL(t *testing.T) {
	var attempts atomic.Int32
	b, f := newFakeBrowser(t, func(f *fakeCDP, tgt *fakeTarget, addr string) (map[string]any, error) {
		if attempts.Add(1) == 1 {
			f.emit("", "Target.targetInfoChanged", map[string]any{
				"targetInfo": map[string]any{"targetId": tgt.id, "url": "chrome-error://chromewebdata/", "title": ""},
			})
			return map[string]any{"errorText": "net::ERR_CONNECTION_REFUSED"}, nil
		}
		f.mu.Lock()
		tgt.url, tgt.title = addr, "Home"
		f.mu.Unlock()
		loader := "L2"
		go func() {
			f.emit(tgt.session, "Page.lifecycleEvent", map[string]any{"frameId": tgt.id, "loaderId": loader, "name": "init"})
			f.emit("", "Target.targetInfoChanged", map[string]any{
				"targetInfo": map[string]any{"targetId": tgt.id, "url": addr, "title": "Home"},
			})
			f.emit(tgt.session, "Page.lifecycleEvent", map[string]any{"frameId": tgt.id, "loaderId": loader, "name": "load"})
		}()
		return map[string]any{"loaderId": loader}, nil
	})
	b.tabs["w1"] = &tab{key: "w1", url: "http://example.test/home", title: "Home", used: time.Now()}

	st, out := b.Request(context.Background(), "navigate", obj("workspace", "w1", "url", "http://bad.test/"))
	if st != 500 || !strings.Contains(jsonx.MarshalString(out), "ERR_CONNECTION_REFUSED") {
		t.Fatalf("bad navigate: %d %s", st, jsonx.MarshalString(out))
	}
	b.mu.Lock()
	pages := len(b.tabs["w1"].pages)
	remembered := b.tabs["w1"].url
	b.mu.Unlock()
	if pages != 0 || remembered != "http://example.test/home" {
		t.Fatalf("parked tab corrupted: pages=%d url=%q", pages, remembered)
	}

	st, out = b.Request(context.Background(), "info", obj("workspace", "w1"))
	o, _ := jsonx.AsObject(out)
	if st != 200 || text(o.Val("url")) != "http://example.test/home" || text(o.Val("title")) != "Home" {
		t.Fatalf("restore after failed navigate: %d %s", st, jsonx.MarshalString(out))
	}
	f.mu.Lock()
	closed := append([]string(nil), f.closed...)
	f.mu.Unlock()
	if !slices.Contains(closed, "t1") {
		t.Fatalf("failed target t1 was not closed: %v", closed)
	}
}

func TestWaitLoadReturnsErrGoneWhenBrowserCloses(t *testing.T) {
	b, _ := newFakeBrowser(t, nil)
	l := b.live
	tb := &tab{key: "w1", url: "http://example.test/home", used: time.Now()}
	b.tabs["w1"] = tb
	p := &page{l: l, t: tb, target: "t1", session: "s1", changed: make(chan struct{}), loaders: map[string]bool{"L1": true}}
	l.byTarget[p.target], l.bySession[p.session] = p, p

	go func() {
		time.Sleep(20 * time.Millisecond)
		l.c.fail(errGone)
		b.mu.Lock()
		b.dropLocked(l)
		b.mu.Unlock()
	}()

	err := b.waitLoad(context.Background(), p, func() bool { return p.loaders["L1"] })
	if err != errGone {
		t.Fatalf("waitLoad after browser close = %v; want %v", err, errGone)
	}
}

func TestPopupCloseRestoresRememberedURL(t *testing.T) {
	b, _ := newFakeBrowser(t, nil)
	l := b.live
	tb := &tab{key: "w1", url: "http://example.test/home", title: "Home", used: time.Now()}
	p1 := &page{l: l, t: tb, target: "t1", session: "s1", url: "http://example.test/home", title: "Home", changed: make(chan struct{}), loaders: map[string]bool{}}
	p2 := &page{l: l, t: tb, target: "t2", session: "s2", url: "http://example.test/popup", title: "Popup", changed: make(chan struct{}), loaders: map[string]bool{}}
	tb.pages = []*page{p1, p2}
	tb.look(p2.url, p2.title)
	l.byTarget[p1.target], l.bySession[p1.session] = p1, p1
	l.byTarget[p2.target], l.bySession[p2.session] = p2, p2

	b.mu.Lock()
	b.removeLocked(p2)
	gotURL, gotTitle := tb.url, tb.title
	b.mu.Unlock()
	if gotURL != "http://example.test/home" || gotTitle != "Home" {
		t.Fatalf("after closing popup: url=%q title=%q", gotURL, gotTitle)
	}
}
