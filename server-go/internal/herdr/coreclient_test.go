package herdr

// G72: core.test.ts' and client.test.ts' tests of HerdrCoreClient, against
// a fake herdr-core that speaks JSON lines and, after hello, frames.

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

type fcCall struct {
	method string
	params *jsonx.Object
}

// fakeCore is core.test.ts' FakeCore, the parts the client meets.
type fakeCore struct {
	t           *testing.T
	sock        string
	ln          net.Listener
	mu          sync.Mutex
	terminals   map[string]string // address → the terminal as JSON
	calls       []fcCall
	typed       []string
	resizes     [][2]int
	facts       []string
	credits     []int
	closed      []int
	paint       string
	screen      string
	drawing     string
	attachDelay time.Duration
	helloDelay  time.Duration
	// window is how many bytes a watcher is sent before it must give
	// credit for them; 0 sends the screen whole.
	window  int
	noFrame bool
	silent  bool
	// line answers a plain request line; false leaves it to the default.
	line  func(conn net.Conn, req *jsonx.Object) bool
	conns []net.Conn
}

// with changes the fake under its lock (its connections read it there).
func (f *fakeCore) with(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

// hangup drops every connection, as a core that quit.
func (f *fakeCore) hangup() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.conns {
		c.Close()
	}
}

func newFakeCore(t *testing.T) *fakeCore {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "hc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	f := &fakeCore{t: t, sock: filepath.Join(dir, "c.sock"), terminals: map[string]string{}}
	ln, err := net.Listen("unix", f.sock)
	if err != nil {
		t.Skip("no unix sockets:", err)
	}
	f.ln = ln
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(conn)
		}
	}()
	return f
}

func (f *fakeCore) client() *CoreClient {
	c := NewCoreClient(func() []string { return []string{f.sock} }, "")
	c.goos = "linux"
	c.dial = func(s string, timeout time.Duration) (io.ReadWriteCloser, error) {
		return net.DialTimeout("unix", s, timeout)
	}
	return c
}

func (f *fakeCore) snap(field string) any {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch field {
	case "typed":
		return append([]string(nil), f.typed...)
	case "facts":
		return append([]string(nil), f.facts...)
	case "resizes":
		return append([][2]int(nil), f.resizes...)
	case "credits":
		return append([]int(nil), f.credits...)
	case "closed":
		return append([]int(nil), f.closed...)
	}
	return nil
}

// attach is the params of the first terminal.attach, or nil.
func (f *fakeCore) attach() *jsonx.Object {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c.method == "terminal.attach" {
			return c.params
		}
	}
	return nil
}

func (f *fakeCore) serve(conn net.Conn) {
	defer conn.Close()
	var wmu sync.Mutex
	done := make(chan struct{})
	defer close(done)
	write := func(b []byte) {
		wmu.Lock()
		conn.Write(b)
		wmu.Unlock()
	}
	frame := func(ch uint32, typ byte, s string) { write(EncodeFrame(ch, typ, []byte(s))) }
	f.mu.Lock()
	f.conns = append(f.conns, conn)
	silent, noFrame, helloDelay, line := f.silent, f.noFrame, f.helloDelay, f.line
	f.mu.Unlock()
	if silent {
		io.Copy(io.Discard, conn)
		return
	}
	var buf []byte
	framed := false
	left, room := "", 0 // the part of the screen a watcher has no credit for yet
	chunk := make([]byte, 64*1024)
	for {
		n, err := conn.Read(chunk)
		if n == 0 && err != nil {
			return
		}
		buf = append(buf, chunk[:n]...)
		if !framed {
			nl := bytes.IndexByte(buf, '\n')
			if nl < 0 {
				continue
			}
			v, _ := jsonx.Parse(buf[:nl])
			req := objOf(v)
			buf = buf[nl+1:]
			if req.Val("method") == "hello" && jsonx.Truthy(objOf(req.Val("params")).Val("framed")) {
				framed = true
				time.Sleep(helloDelay)
				if noFrame {
					write([]byte(`{"jsonrpc":"2.0","id":0,"result":{"features":[]}}` + "\n"))
					continue
				}
				write([]byte(`{"jsonrpc":"2.0","id":0,"result":{"framed":true}}` + "\n"))
			} else {
				f.mu.Lock()
				f.calls = append(f.calls, fcCall{jsonx.ToString(req.Val("method")), objOf(req.Val("params"))})
				f.mu.Unlock()
				if line != nil && line(conn, req) {
					continue
				}
				id := jsonx.MarshalString(req.Val("id"))
				write([]byte(`{"jsonrpc":"2.0","id":` + id + `,"error":{"code":-32000,"message":"method_not_found","data":{"kind":"method_not_found"}}}` + "\n"))
				continue
			}
		}
		frames, rest := DecodeFrames(buf)
		buf = append([]byte(nil), rest...)
		send := func() {
			for left != "" && room > 0 {
				n := min(len(left), room, 1000)
				part := left[:n]
				left, room = left[n:], room-n
				frame(7, FrameData, part)
			}
		}
		for _, fr := range frames {
			switch {
			case fr.Channel == 0:
				v, _ := jsonx.Parse(fr.Payload)
				req := objOf(v)
				params := objOf(req.Val("params"))
				f.mu.Lock()
				f.calls = append(f.calls, fcCall{jsonx.ToString(req.Val("method")), params})
				t, ok := f.terminals[jsonx.ToString(params.Val("terminal"))]
				screen, paint, drawing, delay, window := f.screen, f.paint, f.drawing, f.attachDelay, f.window
				f.mu.Unlock()
				id := jsonx.MarshalString(req.Val("id"))
				if !ok {
					frame(0, FrameData, `{"jsonrpc":"2.0","id":`+id+`,"error":{"code":-32000,"message":"no terminal","data":{"kind":"not_found"}}}`)
					continue
				}
				observe := jsonx.Truthy(params.Val("observe"))
				reply := func() {
					frame(0, FrameData, `{"jsonrpc":"2.0","id":`+id+`,"result":{"channel":7,"terminal":`+t+`}}`)
					// A watcher is sent the screen redrawn first.
					if observe && window > 0 {
						left, room = screen, window
						send()
					} else if observe {
						frame(7, FrameData, screen)
					} else if paint != "" {
						frame(7, FrameData, paint)
					}
				}
				if delay > 0 {
					time.AfterFunc(delay, reply)
				} else {
					reply()
				}
				if observe && drawing != "" {
					go func() {
						tick := time.NewTicker(5 * time.Millisecond)
						defer tick.Stop()
						for {
							select {
							case <-done:
								return
							case <-tick.C:
								frame(7, FrameData, drawing)
							}
						}
					}()
				}
			case fr.Type == FrameData:
				f.mu.Lock()
				f.typed = append(f.typed, string(fr.Payload))
				f.mu.Unlock()
			case fr.Type == FrameCredit:
				f.mu.Lock()
				f.credits = append(f.credits, int(binary.LittleEndian.Uint32(fr.Payload)))
				f.mu.Unlock()
				room += int(binary.LittleEndian.Uint32(fr.Payload))
				send()
			case fr.Type == FrameFacts && fr.Channel == 7:
				f.mu.Lock()
				f.facts = append(f.facts, string(fr.Payload))
				f.mu.Unlock()
			case fr.Type == FrameResize:
				f.mu.Lock()
				f.resizes = append(f.resizes, [2]int{int(binary.LittleEndian.Uint16(fr.Payload)), int(binary.LittleEndian.Uint16(fr.Payload[2:]))})
				f.mu.Unlock()
			case fr.Type == FrameClose:
				f.mu.Lock()
				f.closed = append(f.closed, int(fr.Channel))
				f.mu.Unlock()
				frame(fr.Channel, FrameClose, "")
			}
		}
		if err != nil {
			return
		}
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	until := time.Now().Add(3 * time.Second)
	for !ok() {
		if time.Now().After(until) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func rpcCode(err error) string {
	var r *RPCError
	if errors.As(err, &r) {
		return r.Code + ": " + r.Message
	}
	if err == nil {
		return "<nil>"
	}
	return "plain: " + err.Error()
}

func TestCoreClientFrames(t *testing.T) {
	a := EncodeFrame(0, 0, []byte(`{"id":1}`))
	b := EncodeFrame(3, 2, nil)
	all := append(append(append([]byte(nil), a...), b...), a[:5]...)
	frames, rest := DecodeFrames(all)
	var got [][3]any
	for _, f := range frames {
		got = append(got, [3]any{f.Channel, f.Type, string(f.Payload)})
	}
	want := [][3]any{{uint32(0), byte(0), `{"id":1}`}, {uint32(3), byte(2), ""}}
	if !reflect.DeepEqual(got, want) || len(rest) != 5 {
		t.Fatalf("frames %v rest %d", got, len(rest))
	}
	// A frame whose payload hasn't all come waits whole.
	frames, rest = DecodeFrames(a[:len(a)-1])
	if len(frames) != 0 || len(rest) != len(a)-1 {
		t.Fatalf("partial: %v %d", frames, len(rest))
	}
}

// callLine is TestCoreClientCall's core: its methods' answers.
func callLine(conn net.Conn, req *jsonx.Object, id string) bool {
	switch req.Val("method") {
	case "terminal.list":
		conn.Write([]byte(`{"jsonrpc":"2.0","id":` + id + `,"result":{"ok":true}}` + "\n"))
	case "split":
		// The answer in two writes, the line's end in the second.
		conn.Write([]byte(`{"jsonrpc":"2.0","id":` + id + `,"res`))
		time.Sleep(20 * time.Millisecond)
		conn.Write([]byte(`ult":[1,"二"]}` + "\n" + `{"extra":1}` + "\n"))
	case "bare":
		conn.Write([]byte(`{"jsonrpc":"2.0","id":` + id + `,"error":{"message":"no"}}` + "\n"))
	case "hangup":
		conn.Close()
	case "slow":
		time.Sleep(300 * time.Millisecond)
		conn.Write([]byte(`{"result":1}` + "\n"))
	default:
		return false
	}
	return true
}

func TestCoreClientCall(t *testing.T) {
	f := newFakeCore(t)
	f.with(func() {
		f.line = func(conn net.Conn, req *jsonx.Object) bool {
			id := jsonx.MarshalString(req.Val("id"))
			return callLine(conn, req, id)
		}
	})
	c := f.client()
	v, err := c.Call("terminal.list", nil, time.Second)
	if err != nil || jsonx.MarshalString(v) != `{"ok":true}` {
		t.Fatalf("list: %v %v", jsonx.MarshalString(v), err)
	}
	v, err = c.Call("split", jsonx.NewObject(), time.Second)
	if err != nil || jsonx.MarshalString(v) != `[1,"二"]` {
		t.Fatalf("split: %v %v", jsonx.MarshalString(v), err)
	}
	for _, tc := range []struct {
		method string
		want   string
	}{
		{"terminal.kill", "method_not_found: method_not_found"},
		{"bare", "error: no"},
		{"hangup", "herdr_unavailable: herdr-core closed the connection"},
	} {
		if _, err := c.Call(tc.method, nil, time.Second); rpcCode(err) != tc.want {
			t.Errorf("%s: %s, want %s", tc.method, rpcCode(err), tc.want)
		}
	}
	started := time.Now()
	if _, err := c.Call("slow", nil, 60*time.Millisecond); rpcCode(err) != "timeout: slow timed out" {
		t.Errorf("slow: %s", rpcCode(err))
	}
	if d := time.Since(started); d > 250*time.Millisecond {
		t.Errorf("slow took %v", d)
	}
	// Each request has its own id; params default to {}.
	f.mu.Lock()
	calls := f.calls
	f.mu.Unlock()
	if len(calls) != 6 || jsonx.MarshalString(calls[0].params) != "{}" {
		t.Fatalf("calls %d %v", len(calls), jsonx.MarshalString(calls[0].params))
	}
	// Nothing listening.
	c.SetSocket(filepath.Join(filepath.Dir(f.sock), "none.sock"))
	if _, err := c.Call("terminal.list", nil, time.Second); !strings.HasPrefix(rpcCode(err), "herdr_unavailable: ") {
		t.Errorf("no socket: %s", rpcCode(err))
	}
}

// A request's ids count up from 1 across the client's calls.
func TestCoreClientCallIDs(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "hc")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "c.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Skip("no unix sockets:", err)
	}
	defer ln.Close()
	lines := make(chan string, 4)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				l, _ := bufio.NewReader(conn).ReadString('\n')
				lines <- l
				conn.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":null}` + "\n"))
			}()
		}
	}()
	c := NewCoreClient(func() []string { return []string{sock} }, "")
	c.goos = "linux"
	c.dial = func(s string, timeout time.Duration) (io.ReadWriteCloser, error) {
		return net.DialTimeout("unix", s, timeout)
	}
	p := jsonx.NewObject()
	p.Set("terminal", "t1")
	for range 2 {
		if v, err := c.Call("terminal.get", p, time.Second); err != nil || v != nil {
			t.Fatal(v, err)
		}
	}
	want := []string{
		`{"jsonrpc":"2.0","id":1,"method":"terminal.get","params":{"terminal":"t1"}}` + "\n",
		`{"jsonrpc":"2.0","id":2,"method":"terminal.get","params":{"terminal":"t1"}}` + "\n",
	}
	if got := []string{<-lines, <-lines}; !reflect.DeepEqual(got, want) {
		t.Fatalf("%q", got)
	}
}

func TestCoreClientSubscribe(t *testing.T) {
	f := newFakeCore(t)
	var refuse atomic.Bool
	f.with(func() {
		f.line = func(conn net.Conn, req *jsonx.Object) bool {
			if req.Val("method") != "events.subscribe" {
				return false
			}
			defer conn.Close()
			if refuse.Load() {
				conn.Write([]byte(`{"jsonrpc":"2.0","id":1,"error":{"message":"busy","data":{"kind":"overloaded"}}}` + "\n"))
				time.Sleep(50 * time.Millisecond)
				return true
			}
			conn.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"terminals":[]}}` + "\n"))
			conn.Write([]byte(`{"method":"event","params":{"type":"heartbeat"}}` + "\n"))
			conn.Write([]byte(`{"method":"terminal.created","params":{"terminal":"t1"}}` + "\n{not json\n"))
			conn.Write([]byte(`{"method":"event","params":{"type":"status","terminal":"t1"}}` + "\n"))
			conn.Write([]byte(`{"method":"doc.written"}` + "\n" + `{"method":"event","params":{"type":""}}` + "\n" + `[1]` + "\n"))
			time.Sleep(50 * time.Millisecond)
			return true
		}
	})
	c := f.client()
	var mu sync.Mutex
	var got []string
	ended := make(chan error, 2)
	c.Subscribe(func(kind string, params *jsonx.Object) {
		p := "undefined"
		if params != nil {
			p = jsonx.MarshalString(params)
		}
		mu.Lock()
		got = append(got, kind+" "+p)
		mu.Unlock()
	}, func(err error) { ended <- err })
	select {
	case err := <-ended:
		if err == nil || err.Error() != "herdr-core closed the event stream" {
			t.Fatalf("end: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("never ended")
	}
	want := []string{
		`terminal.created {"terminal":"t1"}`,
		`status {"type":"status","terminal":"t1"}`,
		`doc.written undefined`,
	}
	mu.Lock()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%q", got)
	}
	mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	select {
	case err := <-ended:
		t.Fatalf("ended twice: %v", err)
	default:
	}

	// The stream's first answer an error: that is the end.
	refuse.Store(true)
	c.Subscribe(func(string, *jsonx.Object) { t.Error("event") }, func(err error) { ended <- err })
	if err := <-ended; rpcCode(err) != "overloaded: busy" {
		t.Fatalf("refused: %s", rpcCode(err))
	}

	// Unsubscribed: no onClose.
	refuse.Store(false)
	stop := c.Subscribe(func(string, *jsonx.Object) {}, func(err error) { ended <- err })
	stop()
	time.Sleep(150 * time.Millisecond)
	select {
	case err := <-ended:
		t.Fatalf("told after unsubscribing: %v", err)
	default:
	}
}

func TestCoreClientObserve(t *testing.T) {
	f := newFakeCore(t)
	screen := "\x18\x1b[!p\x1b[H\x1b[2Jhi\x1b[?25l\x1b[1;3H\x1b[?25h\x1b[?9001l"
	f.with(func() {
		f.terminals["t1"] = `{"address":"t1","cols":20,"rows":2}`
		f.screen = screen
		// A spinner that never stops: no 15ms of quiet ever comes.
		f.drawing = "\x1b[?25l\x1b[2;1Hspin\x1b[2;9H"
	})
	c := f.client()
	started := time.Now()
	r, err := c.Observe("t1", 50, 3*time.Second)
	if err != nil || r.Data != screen || r.Cols != 20 || r.Rows != 2 {
		t.Fatalf("%q %v %v", r.Data, r, err)
	}
	if d := time.Since(started); d > time.Second {
		t.Errorf("took %v", d)
	}
	if p := jsonx.MarshalString(f.attach()); p != `{"terminal":"t1","cols":80,"rows":24,"history":50,"observe":true}` {
		t.Errorf("attach %s", p)
	}
	waitFor(t, "the watch closed", func() bool { return reflect.DeepEqual(f.snap("closed"), []int{7}) })

	// The marker split across frames, and the program drawing on after it.
	f.with(func() {
		f.screen = "abc\x1b[?90"
		f.drawing = "01h then more"
	})
	r, err = c.Observe("t1", 0, 3*time.Second)
	if err != nil || r.Data != "abc\x1b[?9001h" {
		t.Fatalf("split marker: %q %v", r.Data, err)
	}

	// No marker: read for a moment, not until the timeout.
	screen = "\x1b[H\x1b[2Jhi"
	f.with(func() {
		f.terminals["t2"] = `{"address":"t2"}`
		f.screen = screen
		f.drawing = "x"
	})
	started = time.Now()
	r, err = c.Observe("t2", 0, 3*time.Second)
	if err != nil || !strings.HasPrefix(r.Data, screen) || r.Cols != 80 || r.Rows != 24 {
		t.Fatalf("no marker: %q %v %v", r.Data, r, err)
	}
	if d := time.Since(started); d > time.Second {
		t.Errorf("no marker took %v", d)
	}
	// A quiet program: the redraw alone.
	f.with(func() { f.drawing = "" })
	if r, err = c.Observe("t2", 0, 3*time.Second); err != nil || r.Data != screen {
		t.Fatalf("quiet: %q %v", r.Data, err)
	}

	if _, err := c.Observe("t404", 0, time.Second); rpcCode(err) != "not_found: no terminal" {
		t.Errorf("gone: %s", rpcCode(err))
	}
	f.with(func() { f.noFrame = true })
	if _, err := c.Observe("t1", 0, time.Second); rpcCode(err) != "error: herdr-core would not frame" {
		t.Errorf("no frames: %s", rpcCode(err))
	}
}

// A history longer than the core's window comes whole: the core stops at the
// window until the watcher gives credit, and a read that gave none came back
// with the oldest lines only.
func TestCoreClientObserveLongHistory(t *testing.T) {
	f := newFakeCore(t)
	long := strings.Repeat("\x1b[31mline\x1b[0m\r\n", 4000)
	for _, end := range []string{"\x1b[?9001l", ""} {
		f.with(func() {
			f.terminals["t1"] = `{"address":"t1","cols":20,"rows":2}`
			f.screen, f.window = long+end, 5000
		})
		r, err := f.client().Observe("t1", 4000, 10*time.Second)
		if err != nil || r.Data != long+end {
			t.Fatalf("marker %q: read %d of %d bytes, %v", end, len(r.Data), len(long+end), err)
		}
	}
}

func TestCoreClientTimeouts(t *testing.T) {
	f := newFakeCore(t)
	f.with(func() { f.silent = true })
	c := f.client()
	if _, err := c.Observe("t1", 0, 80*time.Millisecond); rpcCode(err) != "timeout: reading the screen timed out" {
		t.Errorf("observe: %s", rpcCode(err))
	}
	if err := c.Type("t1", "x", 80, 24, 80*time.Millisecond); rpcCode(err) != "timeout: typing into the terminal timed out" {
		t.Errorf("type: %s", rpcCode(err))
	}
	if _, err := c.Call("terminal.list", nil, 80*time.Millisecond); rpcCode(err) != "timeout: terminal.list timed out" {
		t.Errorf("call: %s", rpcCode(err))
	}
}

func TestCoreClientType(t *testing.T) {
	f := newFakeCore(t)
	f.with(func() { f.terminals["t1"] = `{"address":"t1","cols":100,"rows":30}` })
	c := f.client()
	if err := c.Type("t1", "~/项目", 100, 30, time.Second); err != nil {
		t.Fatal(err)
	}
	if got := f.snap("typed"); !reflect.DeepEqual(got, []string{"~/项目"}) {
		t.Fatalf("typed %q", got)
	}
	if p := jsonx.MarshalString(f.attach()); p != `{"terminal":"t1","cols":100,"rows":30,"history":0,"observe":false}` {
		t.Errorf("attach %s", p)
	}
	if got := f.snap("closed"); !reflect.DeepEqual(got, []int{7}) {
		t.Errorf("closed %v", got)
	}
	if err := c.Type("t9", "x", 100, 30, time.Second); rpcCode(err) != "not_found: no terminal" {
		t.Errorf("gone: %s", rpcCode(err))
	}
}

func TestCoreClientHold(t *testing.T) {
	f := newFakeCore(t)
	f.with(func() {
		f.terminals["t1"] = `{"address":"t1"}`
		f.paint = strings.Repeat("x", 300)
	})
	c := f.client()
	h := c.Hold("t1", 90, 33, nil)
	t.Cleanup(h.Close)
	waitFor(t, "credit", func() bool { return reflect.DeepEqual(f.snap("credits"), []int{300}) })
	if p := jsonx.MarshalString(f.attach()); p != `{"terminal":"t1","cols":90,"rows":33,"history":0,"observe":false}` {
		t.Errorf("attach %s", p)
	}
	h.Resize(120, 40)
	// The same size again still goes: it claims the size back from another viewer.
	h.Resize(120, 40)
	waitFor(t, "resizes", func() bool { return reflect.DeepEqual(f.snap("resizes"), [][2]int{{120, 40}, {120, 40}}) })
	if cols, rows := h.Size(); cols != 120 || rows != 40 {
		t.Errorf("size %d×%d", cols, rows)
	}
	h.Close()
	waitFor(t, "close", func() bool { return reflect.DeepEqual(f.snap("closed"), []int{7}) })
	if !h.Ended() || len(f.snap("typed").([]string)) != 0 {
		t.Fatalf("ended %v typed %v", h.Ended(), f.snap("typed"))
	}
}

func TestCoreClientDisplay(t *testing.T) {
	f := newFakeCore(t)
	f.with(func() {
		f.terminals["t1"] = `{"address":"t1"}`
		f.attachDelay = 100 * time.Millisecond
	})
	light := terminalDisplay{"#1c1c21", "#ffffff"}
	dark := terminalDisplay{"#ededf1", "#1a1a1e"}
	h := f.client().hold("t1", 90, 33, light, nil)
	defer h.Close()
	waitFor(t, "attach", func() bool { return f.attach() != nil })
	if d := parseDisplay(f.attach().Val("display")); d != light {
		t.Fatalf("attach %+v", d)
	}
	h.setDisplay(dark)
	waitFor(t, "update during attach", func() bool { return len(f.snap("facts").([]string)) > 0 })
	h.setDisplay(dark)
	h.setDisplay(light)
	waitFor(t, "theme switch", func() bool {
		return reflect.DeepEqual(f.snap("facts"), []string{jsonx.MarshalString(dark.object()), jsonx.MarshalString(light.object())})
	})
	if len(f.snap("resizes").([][2]int)) != 0 {
		t.Fatal("palette reclaimed the grid")
	}
}

func TestCoreClientHoldResizedOnTheWay(t *testing.T) {
	f := newFakeCore(t)
	f.with(func() {
		f.terminals["t1"] = `{"address":"t1"}`
		f.attachDelay = 150 * time.Millisecond
		f.helloDelay = 30 * time.Millisecond
	})
	c := f.client()
	h := c.Hold("t1", 90, 33, func(err error) { t.Errorf("ended: %v", err) })
	defer h.Close()
	h.Resize(100, 28)
	waitFor(t, "attach", func() bool { return f.attach() != nil })
	if p := f.attach(); jsonx.ToNumber(p.Val("cols")) != 100 || jsonx.ToNumber(p.Val("rows")) != 28 {
		t.Fatalf("attach %s", jsonx.MarshalString(p))
	}
	if r := f.snap("resizes").([][2]int); len(r) != 0 {
		t.Fatalf("resized early %v", r)
	}
	h.Resize(110, 30)
	waitFor(t, "resize", func() bool { return reflect.DeepEqual(f.snap("resizes"), [][2]int{{110, 30}}) })
}

func TestCoreClientHoldGone(t *testing.T) {
	f := newFakeCore(t)
	c := f.client()
	ended := make(chan error, 2)
	h := c.Hold("t404", 90, 33, func(err error) { ended <- err })
	select {
	case err := <-ended:
		if rpcCode(err) != "not_found: no terminal" {
			t.Fatalf("ended with %s", rpcCode(err))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("never ended")
	}
	if !h.Ended() {
		t.Fatal("not ended")
	}
	h.Resize(10, 10)
	h.Close()
	time.Sleep(50 * time.Millisecond)
	if r := f.snap("resizes").([][2]int); len(r) != 0 {
		t.Fatalf("resized %v", r)
	}
	select {
	case err := <-ended:
		t.Fatalf("ended twice: %v", err)
	default:
	}
}

// The core gone while held: onEnd says so, once.
func TestCoreClientHoldCoreGone(t *testing.T) {
	f := newFakeCore(t)
	f.with(func() {
		f.terminals["t1"] = `{"address":"t1"}`
		f.paint = "p"
	})
	c := f.client()
	ended := make(chan error, 2)
	h := c.Hold("t1", 90, 33, func(err error) { ended <- err })
	waitFor(t, "credit", func() bool { return len(f.snap("credits").([]int)) == 1 })
	f.hangup()
	select {
	case err := <-ended:
		if rpcCode(err) != "herdr_unavailable: herdr-core closed the connection" {
			t.Fatalf("ended with %s", rpcCode(err))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("never ended")
	}
	if !h.Ended() {
		t.Fatal("not ended")
	}
	time.Sleep(20 * time.Millisecond)
	select {
	case err := <-ended:
		t.Fatalf("ended twice: %v", err)
	default:
	}
}
