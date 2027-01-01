package herdr

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// farAsked is a question the other computer's Alma got.
type farAsked struct {
	method, uri string
	header      http.Header
	body        string
}

// farAlmaBox is box: an Alma, reached by running what hc would run there in
// this computer's own sh.
type farAlmaBox struct {
	t    *testing.T
	home string
	tmp  string // TMPDIR there
	env  []string
	alma *httptest.Server
	far  *FarAlma

	mu     sync.Mutex
	at     time.Time
	answer http.HandlerFunc // nil: {}
	health string
	asked  []farAsked
	execs  int
	down   bool                   // hc can't reach box
	lose   bool                   // what a command said doesn't get back
	loses  func(line string) bool // the same, for some commands
}

func newFarAlmaBox(t *testing.T) *farAlmaBox {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("a computer whose hc has no sh isn't asked")
	}
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl")
	}
	b := &farAlmaBox{t: t, home: t.TempDir(), tmp: t.TempDir(), at: time.Unix(1_800_000_000, 0), health: `{"status":"ok","name":"\"uid\":1","uid":` + strconv.Itoa(os.Getuid()) + `,"far":1,"version":"9"}`}
	b.alma = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		health, answer := b.health, b.answer
		b.mu.Unlock()
		if r.URL.Path == "/api/health" {
			_, _ = io.WriteString(w, health)
			return
		}
		body, _ := io.ReadAll(r.Body)
		b.mu.Lock()
		b.asked = append(b.asked, farAsked{r.Method, r.RequestURI, r.Header.Clone(), string(body)})
		b.mu.Unlock()
		if answer == nil {
			_, _ = io.WriteString(w, "{}")
			return
		}
		answer(w, r)
	}))
	t.Cleanup(b.alma.Close)
	b.env = []string{"ALMA_API_URL=" + b.alma.URL + "/"}
	b.far = newFarAlma(func() coreCallFn { return b.call }, b.now)
	return b
}

func (b *farAlmaBox) now() time.Time {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.at
}

func (b *farAlmaBox) call(method string, params any, _ time.Duration) (any, error) {
	p := paramMap(params)
	if method != "machine.exec" || p["on"] != "box" {
		b.t.Error("called", method, p["on"])
		return nil, errors.New("not box")
	}
	b.mu.Lock()
	b.execs++
	down, lose := b.down, b.lose
	env := append([]string{"HOME=" + b.home, "TMPDIR=" + b.tmp + "/", "PATH=" + os.Getenv("PATH")}, b.env...)
	b.mu.Unlock()
	if down {
		return nil, errors.New("box is away")
	}
	res := farExec(b.t, p, env)
	if !lose && b.loses != nil {
		line, _ := p["line"].(string)
		b.set(func() { lose = b.loses(line) })
	}
	if lose {
		return nil, errors.New("the line to box broke")
	}
	return res, nil
}

// was is what the Alma was asked, and forgets it.
func (b *farAlmaBox) was() []farAsked {
	b.mu.Lock()
	defer b.mu.Unlock()
	asked := b.asked
	b.asked = nil
	return asked
}

func (b *farAlmaBox) set(f func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	f()
}

// says has the Alma answer every question with status and body.
func (b *farAlmaBox) says(status int, body string) {
	b.set(func() {
		b.answer = func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		}
	})
}

// clean fails when a command left something behind on box.
func (b *farAlmaBox) clean() {
	b.t.Helper()
	left, err := os.ReadDir(b.tmp)
	if err != nil || len(left) > 0 {
		b.t.Fatal("left on box:", left, err)
	}
}

func (b *farAlmaBox) ask(q FarRequest) (int, http.Header, string) {
	b.t.Helper()
	a, e := b.far.Ask(context.Background(), "box", q)
	if e != nil {
		b.t.Fatal(e)
	}
	body, err := io.ReadAll(a.Body)
	if err != nil {
		b.t.Fatal(err)
	}
	if err := a.Body.Close(); err != nil {
		b.t.Fatal(err)
	}
	return a.Status, a.Header, string(body)
}

// The question comes to the other Alma as it was asked, without what says
// who asks, and its answer comes back with its status and headers.
func TestFarAlmaAsks(t *testing.T) {
	b := newFarAlmaBox(t)
	b.set(func() {
		b.answer = func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			w.Header().Set("X-Total", "7")
			w.Header().Set("Set-Cookie", "a=b")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = io.WriteString(w, "part\r\n\r\nof it")
		}
	})
	path := "/api/herdr/files/binary?pane=hc%3At1&path=a%20%27b%27%20%24%28HOME%29%20%60x%60%20%25TAG%25.txt&n=1;2"
	head := http.Header{
		"Range": {"bytes=0-9"}, "Accept-Language": {"zh-CN,zh;q=0.9"}, "If-None-Match": {`"it's"`},
		"Origin": {"https://evil.example"}, "Cookie": {"s=1"}, "Authorization": {"Bearer x"}, "X-Forwarded-For": {"1.2.3.4"},
	}
	status, got, body := b.ask(FarRequest{Method: http.MethodGet, Path: path, Header: head})
	if status != http.StatusPartialContent || body != "part\r\n\r\nof it" || got.Get("Content-Type") != "text/plain" || got.Get("X-Total") != "7" || got.Get("Set-Cookie") != "" {
		t.Fatal(status, got, body)
	}
	asked := b.was()
	if len(asked) != 1 || asked[0].method != http.MethodGet || asked[0].uri != path {
		t.Fatalf("%+v", asked)
	}
	h := asked[0].header
	if h.Get("Range") != "bytes=0-9" || h.Get("Accept-Language") != "zh-CN,zh;q=0.9" || h.Get("If-None-Match") != `"it's"` || h.Get(farAsker) != "1" {
		t.Fatal(h)
	}
	for _, k := range []string{"Origin", "Cookie", "Authorization", "X-Forwarded-For"} {
		if h.Get(k) != "" {
			t.Fatal(k, "was sent on")
		}
	}
	b.clean()
	// HEAD has the headers of an answer with no body.
	b.set(func() {
		b.answer = func(w http.ResponseWriter, _ *http.Request) { w.Header().Set("Content-Length", "99") }
	})
	if status, got, body = b.ask(FarRequest{Method: http.MethodHead, Path: "/x"}); status != 200 || got.Get("Content-Length") != "99" || body != "" {
		t.Fatal(status, got, body)
	}
}

// Bodies go there byte for byte, whatever is in them, and one too long for
// a command's input goes through a file, which isn't left there.
func TestFarAlmaBodies(t *testing.T) {
	b := newFarAlmaBox(t)
	left := func() []string {
		l, _ := filepath.Glob("/tmp/alma-far.*/i")
		return l
	}
	had := len(left())
	long := make([]byte, farAlmaInline+3<<20)
	rand.New(rand.NewSource(1)).Read(long)
	for name, body := range map[string][]byte{
		"text":   []byte("{\"text\":\"it's $(HOME) `x` %BODY% \\\\n 好\"}\r\n"),
		"bytes":  {0, 1, 2, '\r', '\n', 0xff, 0},
		"at":     []byte("@/etc/passwd"),
		"long":   long,
		"longer": append(append([]byte{}, long...), long...),
	} {
		t.Run(name, func(t *testing.T) {
			status, _, _ := b.ask(FarRequest{Method: http.MethodPut, Path: "/api/x", Header: http.Header{"Content-Type": {"application/x-thing"}}, Body: body})
			asked := b.was()
			if status != 200 || len(asked) != 1 || asked[0].method != http.MethodPut || asked[0].header.Get("Content-Type") != "application/x-thing" {
				t.Fatal(status, len(asked))
			}
			if asked[0].body != string(body) {
				t.Fatalf("%d bytes came as %d", len(body), len(asked[0].body))
			}
			b.clean()
		})
	}
	// Without a type it is JSON, and with no body there is none.
	b.ask(FarRequest{Method: http.MethodPost, Path: "/api/x", Body: []byte("{}")})
	b.ask(FarRequest{Method: http.MethodDelete, Path: "/api/x"})
	asked := b.was()
	if asked[0].header.Get("Content-Type") != "application/json" || asked[1].method != http.MethodDelete || asked[1].header.Get("Content-Type") != "" || asked[1].body != "" {
		t.Fatalf("%+v", asked)
	}
	if l := left(); len(l) > had {
		t.Fatal("left a body on box:", l)
	}
}

// An answer hc would cut comes a part at a time, and nothing of it is left
// there, read to its end or not.
func TestFarAlmaLongAnswer(t *testing.T) {
	b := newFarAlmaBox(t)
	long := make([]byte, 2*farPart+farAlmaInline)
	rand.New(rand.NewSource(2)).Read(long)
	b.set(func() { b.answer = func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(long) } })
	status, _, body := b.ask(FarRequest{Method: http.MethodGet, Path: "/big"})
	if status != 200 || body != string(long) {
		t.Fatal(status, len(body))
	}
	b.clean()
	a, e := b.far.Ask(context.Background(), "box", FarRequest{Method: http.MethodGet, Path: "/big"})
	if e != nil {
		t.Fatal(e)
	}
	if _, err := io.ReadFull(a.Body, make([]byte, 10)); err != nil {
		t.Fatal(err)
	}
	a.Body.Close()
	b.clean()
	// Text that packs well needs no parts.
	text := strings.Repeat("the same line again\n", 1<<20)
	b.set(func() {
		b.answer = func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, text) }
		b.execs = 0
	})
	if _, _, body = b.ask(FarRequest{Method: http.MethodGet, Path: "/log"}); body != text || b.execs != 1 {
		t.Fatal(len(body), b.execs)
	}
}

// An Alma that found its port taken is found by the pid file it keeps, past
// those an app that is gone left behind.
func TestFarAlmaPort(t *testing.T) {
	for _, c := range []struct{ name, dir, env string }{
		{"macOS", "Library/Application Support/alma", ""},
		{"Linux", ".config/alma", ""},
		{"Linux, data", ".local/share/alma", ""},
		{"a folder of its own", "own data/alma", "ALMA_DATA_DIR"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newFarAlmaBox(t)
			dir := filepath.Join(b.home, filepath.FromSlash(c.dir))
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			b.set(func() {
				b.env = []string{"ALMA_PORT=1"}
				if c.env != "" {
					b.env = append(b.env, c.env+"="+dir)
				}
			})
			for _, port := range []string{"2", "nonsense", "", b.alma.URL[strings.LastIndex(b.alma.URL, ":")+1:]} {
				if err := os.WriteFile(filepath.Join(dir, "native-server-"+port+".pid"), []byte("1"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if status, _, body := b.ask(FarRequest{Method: http.MethodGet, Path: "/api/x?a=1"}); status != 200 || body != "{}" {
				t.Fatal(status, body)
			}
			if asked := b.was(); len(asked) != 1 || asked[0].uri != "/api/x?a=1" {
				t.Fatal(asked)
			}
		})
	}
}

// Whether a failure leaves something undone for sure is what lets it be
// done here instead.
func TestFarAlmaFailures(t *testing.T) {
	post := FarRequest{Method: http.MethodPost, Path: "/api/x", Body: []byte("{}")}
	for _, c := range []struct {
		name    string
		set     func(b *farAlmaBox)
		code    string
		unasked bool
	}{
		{"no core", func(b *farAlmaBox) { b.far.call = func() coreCallFn { return nil } }, "unavailable", true},
		{"box is away", func(b *farAlmaBox) { b.down = true }, "unavailable", false},
		{"no Alma", func(b *farAlmaBox) { b.env = []string{"ALMA_PORT=1"} }, "no_alma", true},
		{"something else on its port", func(b *farAlmaBox) { b.health = "<html>status</html>" }, "no_alma", true},
		{"an Alma that is starting", func(b *farAlmaBox) { b.health = `{"status":"starting"}` }, "no_alma", true},
		{"another user's Alma", func(b *farAlmaBox) {
			b.health = `{"status":"ok","uid":` + strconv.Itoa(os.Getuid()+1) + `,"version":"9"}`
		}, "no_alma", true},
		{"no curl", func(b *farAlmaBox) { b.env = append(b.env, "PATH=/nowhere") }, "no_curl", true},
		{"no temporary folder", func(b *farAlmaBox) { b.tmp = filepath.Join(b.home, "gone") }, "unavailable", true},
		{"the answer is lost on the way", func(b *farAlmaBox) { b.lose = true }, "unavailable", false},
		{"Alma quits while it answers", func(b *farAlmaBox) {
			b.answer = func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }
		}, "unavailable", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newFarAlmaBox(t)
			b.set(func() { c.set(b) })
			a, e := b.far.Ask(context.Background(), "box", post)
			if a != nil || e == nil || e.Code != c.code || e.Unasked != c.unasked || e.Status < 500 || e.Message == "" {
				t.Fatalf("%+v %+v", a, e)
			}
			if asked := b.was(); c.unasked && len(asked) > 0 {
				t.Fatal("it was asked", asked)
			}
		})
	}
}

// farOldHealth is what an Alma from before farKnows says of itself.
const farOldHealth = `{"status":"ok","name":"\"far\":1","version":"8"}`

// An older Alma isn't asked for what it hasn't got: it would start its Node
// server first, to say no. It is there, all the same, and asked for the rest.
func TestFarAlmaOlder(t *testing.T) {
	b := newFarAlmaBox(t)
	b.set(func() { b.health = farOldHealth })
	for _, path := range []string{farStatePath + "?have=", farSocketsPath + "open", farProgressPath + "?id=a"} {
		a, e := b.far.Ask(context.Background(), "box", FarRequest{Method: http.MethodGet, Path: path, Polled: true})
		if a != nil || e == nil || e.Code != "too_old" || !e.Unasked || len(b.was()) != 0 {
			t.Fatalf("%s: %+v %+v", path, a, e)
		}
	}
	a, e := b.far.Ask(context.Background(), "box", FarRequest{Method: http.MethodGet, Path: "/api/herdr/chat?pane=hc:t1", Polled: true})
	if e != nil || a.Status != http.StatusOK || len(b.was()) != 1 {
		t.Fatalf("%+v %+v", a, e)
	}
	a.Body.Close()
}

// A computer that didn't answer is left alone by what asks over and over,
// never by what somebody does.
func TestFarAlmaHeld(t *testing.T) {
	b := newFarAlmaBox(t)
	b.set(func() { b.down = true })
	try := func(polled bool) (asked bool) {
		t.Helper()
		b.mu.Lock()
		n := b.execs
		b.mu.Unlock()
		if _, e := b.far.Ask(context.Background(), "box", FarRequest{Method: http.MethodGet, Path: "/x", Polled: polled}); e == nil {
			t.Fatal("answered")
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.execs > n
	}
	if !try(true) || try(true) {
		t.Fatal("asked again at once")
	}
	if !try(false) {
		t.Fatal("what somebody did wasn't asked")
	}
	b.set(func() { b.at = b.at.Add(farAlmaRetryMost); b.down = false })
	b.ask(FarRequest{Method: http.MethodGet, Path: "/x", Polled: true})
	b.ask(FarRequest{Method: http.MethodGet, Path: "/x", Polled: true})
}

// One computer is asked a few things at a time, another isn't kept waiting
// by it, and who stops waiting frees nothing it hadn't.
func TestFarAlmaSlots(t *testing.T) {
	f := newFarAlma(nil, nil)
	var free []func()
	for range farAlmaRuns {
		done, err := f.slot(context.Background(), "box")
		if err != nil {
			t.Fatal(err)
		}
		free = append(free, done)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.slot(ctx, "box"); err == nil {
		t.Fatal("more at once than its room")
	}
	if done, err := f.slot(context.Background(), "den"); err != nil {
		t.Fatal(err)
	} else {
		done()
	}
	free[0]()
	if done, err := f.slot(context.Background(), "box"); err != nil {
		t.Fatal(err)
	} else {
		done()
	}
}

func TestFarGive(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	w := httptest.NewRecorder()
	farGive(w, r, &FarAnswer{Status: 206, Header: http.Header{"Content-Range": {"bytes 0-1/9"}, "Content-Length": {"2"}}, Body: io.NopCloser(bytes.NewReader([]byte("ab")))})
	if w.Code != 206 || w.Body.String() != "ab" || w.Header().Get("Content-Range") != "bytes 0-1/9" || w.Header().Get("Content-Length") != "2" {
		t.Fatal(w.Code, w.Header(), w.Body)
	}
}
