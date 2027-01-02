package herdr

// Sockets of another computer's Alma (…/machine-alma/<computer>/ws/…): a
// terminal in the dock, the file tree's watch, a page's reload, a script's
// output.
//
// hc runs a command there and gives what it said once it ended; it carries no
// stream. So the two Almas speak in turns. This one asks that one to open its
// own socket and to keep what comes out of it, then asks over and over what
// there is, and that one waits with its answer until there is something
// (farSocketWait). Every socket to a computer shares one such question and
// one sender: hc runs 16 commands at once there, and a dock has several
// sockets open.
//
// An answer may be lost on the way. What was in it is kept until the next
// question says it came (after), and what is sent has a number (n), so
// nothing is lost or done twice.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/nettunnel"
	"github.com/yetone/alma/server-go/internal/router"
)

const (
	farSocketsPath = "/api/herdr/far-sockets/"
	farSocketWait  = 20 * time.Second
	// farSocketKeep: an Alma that hasn't asked for this long is gone, and
	// its sockets are closed.
	farSocketKeep = 90 * time.Second
	// farSocketLost is how long this one goes on asking a computer that
	// doesn't answer before its sockets are closed.
	farSocketLost = 40 * time.Second
	// farSocketHold is how much is kept for the other side before its
	// socket isn't read further, and farSocketTurn the most in one answer.
	farSocketHold = 8 << 20
	farSocketTurn = 4 << 20
	// farSocketGather waits for the rest of what comes out in one go.
	farSocketGather = 4 * time.Millisecond
	// farSocketMost is the largest message from there, farSocketSend to
	// there: in JSON it has to fit in what a route takes (httpx.BodyLimit).
	farSocketMost = 100 << 20
	farSocketSend = 32 << 20
)

// farFrame is a message, or a socket's end.
type farFrame struct {
	Seq    int64   `json:"seq,omitempty"`
	ID     string  `json:"id"`
	Text   *string `json:"text,omitempty"`
	Bytes  []byte  `json:"bytes,omitempty"`
	Bin    bool    `json:"bin,omitempty"` // Bytes, empty ones too
	Close  int     `json:"close,omitempty"`
	Reason string  `json:"reason,omitempty"`
}

func (f *farFrame) size() int {
	n := len(f.Bytes) + 64
	if f.Text != nil {
		n += len(*f.Text)
	}
	return n
}

func farMessage(id string, typ websocket.MessageType, b []byte) farFrame {
	if typ == websocket.MessageText {
		t := string(b)
		return farFrame{ID: id, Text: &t}
	}
	return farFrame{ID: id, Bytes: b, Bin: true}
}

func (f *farFrame) write(ctx context.Context, c *websocket.Conn) error {
	if f.Text != nil {
		return c.Write(ctx, websocket.MessageText, []byte(*f.Text))
	}
	return c.Write(ctx, websocket.MessageBinary, f.Bytes)
}

// farClosed is a socket's end as the other side is to see it.
func farClosed(id string, err error) farFrame {
	var ce websocket.CloseError
	if errors.As(err, &ce) {
		return farFrame{ID: id, Close: int(ce.Code), Reason: ce.Reason}
	}
	return farFrame{ID: id, Close: int(websocket.StatusGoingAway)}
}

// farClose closes c with a frame's code, where that is one that can be sent.
func farClose(c *websocket.Conn, f farFrame) {
	switch code := websocket.StatusCode(f.Close); code {
	case websocket.StatusNoStatusRcvd, websocket.StatusAbnormalClosure, websocket.StatusTLSHandshake, 0:
		_ = c.CloseNow()
	default:
		reason := f.Reason
		if len(reason) > 120 {
			reason = ""
		}
		_ = c.Close(code, reason)
	}
}

type farSocketAsk struct {
	// Desk is the asking Alma's name for itself, one for each time it runs.
	Desk string `json:"desk"`
	// New: that Alma may not know the desk yet.
	New bool `json:"new,omitempty"`
	// open
	ID   string `json:"id,omitempty"`
	Path string `json:"path,omitempty"`
	// poll: what came up to After is let go.
	After int64 `json:"after,omitempty"`
	// send: N is the first frame's number.
	N      int64      `json:"n,omitempty"`
	Frames []farFrame `json:"frames,omitempty"`
}

type farSocketAnswer struct {
	// Gone: this Alma doesn't know the desk; its sockets are closed.
	Gone   bool       `json:"gone,omitempty"`
	Frames []farFrame `json:"frames"`
	Error  string     `json:"error,omitempty"`
}

// ---- there: the Alma whose sockets they are ----

type farSocketHub struct {
	mu    sync.Mutex
	desks map[string]*farSocketDesk
	keep  time.Duration // tests; 0 is farSocketKeep
}

type farSocketDesk struct {
	mu     sync.Mutex
	seen   time.Time
	seq    int64
	got    int64 // the next frame number to come
	out    []farFrame
	size   int
	news   chan struct{} // closed and made anew when something changes
	socks  map[string]*websocket.Conn
	ended  bool
	cancel context.CancelFunc
	ctx    context.Context
}

func (d *farSocketDesk) changed() {
	close(d.news)
	d.news = make(chan struct{})
}

func (s *Service) registerFarSockets(r *router.Registry) {
	for name, h := range map[string]func(*http.Request, *farSocketAsk) (int, farSocketAnswer){
		"open": s.farSocketOpen, "poll": s.farSocketPoll, "send": s.farSocketSend,
	} {
		r.Handle(http.MethodPost, farSocketsPath+name, Group, true, func(w http.ResponseWriter, r *http.Request, body []byte, over bool) error {
			var ask farSocketAsk
			if s.FromPhone != nil && s.FromPhone(r) {
				httpx.JSON(w, r, http.StatusForbidden, obj("error", "Not available from the phone"))
				return nil
			}
			if over || json.Unmarshal(body, &ask) != nil || ask.Desk == "" {
				httpx.JSON(w, r, http.StatusBadRequest, obj("error", "Bad request"))
				return nil
			}
			status, answer := h(r, &ask)
			b, err := json.Marshal(answer)
			if err != nil {
				return err
			}
			httpx.Send(w, r, status, "application/json; charset=utf-8", b)
			return nil
		})
	}
}

// desk is the asking Alma's, made when it opens its first socket.
func (h *farSocketHub) desk(name string, fresh bool) *farSocketDesk {
	h.mu.Lock()
	defer h.mu.Unlock()
	d := h.desks[name]
	if d == nil && fresh {
		ctx, cancel := context.WithCancel(context.Background())
		d = &farSocketDesk{news: make(chan struct{}), socks: map[string]*websocket.Conn{}, seen: time.Now(), ctx: ctx, cancel: cancel}
		if h.desks == nil {
			h.desks = map[string]*farSocketDesk{}
		}
		h.desks[name] = d
		go h.watch(name, d)
	}
	return d
}

// watch closes a desk nobody asks for any more.
func (h *farSocketHub) watch(name string, d *farSocketDesk) {
	keep := cmp.Or(h.keep, farSocketKeep)
	t := time.NewTicker(keep / 6)
	defer t.Stop()
	for range t.C {
		d.mu.Lock()
		old := time.Since(d.seen) > keep
		d.mu.Unlock()
		if old {
			h.end(name, d)
			return
		}
	}
}

func (h *farSocketHub) end(name string, d *farSocketDesk) {
	h.mu.Lock()
	if h.desks[name] == d {
		delete(h.desks, name)
	}
	h.mu.Unlock()
	d.mu.Lock()
	d.ended = true
	d.changed()
	d.mu.Unlock()
	d.cancel()
}

func (d *farSocketDesk) touch() {
	d.mu.Lock()
	d.seen = time.Now()
	d.mu.Unlock()
}

// farSocketOpen opens a socket of this Alma's own.
func (s *Service) farSocketOpen(r *http.Request, ask *farSocketAsk) (int, farSocketAnswer) {
	// hc's curl is a program of this computer; the socket is opened as one.
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err != nil || !net.ParseIP(host).IsLoopback() {
		return http.StatusForbidden, farSocketAnswer{Error: "Only from this computer"}
	}
	at, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if at == nil || ask.ID == "" || !farPathAllowed(farPathOnly(ask.Path)) || len(ask.Path) < 4 || ask.Path[:4] != "/ws/" {
		return http.StatusBadRequest, farSocketAnswer{Error: "No such path"}
	}
	d := s.farSocketHub.desk(ask.Desk, ask.New)
	if d == nil {
		return http.StatusOK, farSocketAnswer{Gone: true}
	}
	d.touch()
	ctx, cancel := context.WithTimeout(d.ctx, 15*time.Second)
	defer cancel()
	c, res, err := websocket.Dial(ctx, "ws://"+at.String()+ask.Path, nil)
	if err != nil {
		status := http.StatusBadGateway
		if res != nil && res.StatusCode >= 400 {
			status = res.StatusCode
		}
		return status, farSocketAnswer{Error: err.Error()}
	}
	c.SetReadLimit(farSocketMost)
	d.mu.Lock()
	if d.ended || d.socks[ask.ID] != nil {
		d.mu.Unlock()
		_ = c.CloseNow()
		return http.StatusConflict, farSocketAnswer{Error: "The socket is open already"}
	}
	d.socks[ask.ID] = c
	d.mu.Unlock()
	go d.read(ask.ID, c)
	return http.StatusOK, farSocketAnswer{}
}

func farPathOnly(p string) string {
	for i := 0; i < len(p); i++ {
		if p[i] == '?' || p[i] == '#' {
			return p[:i]
		}
	}
	return p
}

// read keeps what comes out of a socket for the other side.
func (d *farSocketDesk) read(id string, c *websocket.Conn) {
	defer c.CloseNow()
	for {
		typ, b, err := c.Read(d.ctx)
		f := farMessage(id, typ, b)
		if err != nil {
			f = farClosed(id, err)
		}
		d.mu.Lock()
		for err == nil && d.size > farSocketHold && !d.ended {
			wait := d.news
			d.mu.Unlock()
			<-wait
			d.mu.Lock()
		}
		if d.ended {
			d.mu.Unlock()
			return
		}
		d.seq++
		f.Seq = d.seq
		d.out = append(d.out, f)
		d.size += f.size()
		if err != nil {
			delete(d.socks, id)
		}
		d.changed()
		d.mu.Unlock()
		if err != nil {
			return
		}
	}
}

// farSocketPoll waits for something to tell.
func (s *Service) farSocketPoll(r *http.Request, ask *farSocketAsk) (int, farSocketAnswer) {
	d := s.farSocketHub.desk(ask.Desk, false)
	if d == nil {
		return http.StatusOK, farSocketAnswer{Gone: true, Frames: []farFrame{}}
	}
	d.touch()
	defer d.touch()
	d.mu.Lock()
	n := 0
	for n < len(d.out) && d.out[n].Seq <= ask.After {
		d.size -= d.out[n].size()
		n++
	}
	if n > 0 {
		d.out = append([]farFrame(nil), d.out[n:]...)
		d.changed()
	}
	d.mu.Unlock()
	t := time.NewTimer(farSocketWait)
	defer t.Stop()
	for waited := false; ; {
		d.mu.Lock()
		if d.ended {
			d.mu.Unlock()
			return http.StatusOK, farSocketAnswer{Gone: true, Frames: []farFrame{}}
		}
		if len(d.out) > 0 && (waited || d.size > farSocketTurn) {
			out, size := []farFrame{}, 0
			for _, f := range d.out {
				if size += f.size(); size > farSocketTurn && len(out) > 0 {
					break
				}
				out = append(out, f)
			}
			d.mu.Unlock()
			return http.StatusOK, farSocketAnswer{Frames: out}
		}
		some, news := len(d.out) > 0, d.news
		d.mu.Unlock()
		if some {
			waited = true
			time.Sleep(farSocketGather)
			continue
		}
		select {
		case <-news:
		case <-t.C:
			return http.StatusOK, farSocketAnswer{Frames: []farFrame{}}
		case <-r.Context().Done():
			return http.StatusOK, farSocketAnswer{Frames: []farFrame{}}
		}
	}
}

// farSocketSend writes to the sockets, each frame once.
func (s *Service) farSocketSend(_ *http.Request, ask *farSocketAsk) (int, farSocketAnswer) {
	d := s.farSocketHub.desk(ask.Desk, false)
	if d == nil {
		return http.StatusOK, farSocketAnswer{Gone: true, Frames: []farFrame{}}
	}
	d.touch()
	for i, f := range ask.Frames {
		d.mu.Lock()
		c, old := d.socks[f.ID], ask.N+int64(i) < d.got
		if !old {
			d.got = ask.N + int64(i) + 1
		}
		if !old && f.Close != 0 {
			delete(d.socks, f.ID)
		}
		d.mu.Unlock()
		if old || c == nil {
			continue
		}
		if f.Close != 0 {
			go farClose(c, f)
			continue
		}
		ctx, cancel := context.WithTimeout(d.ctx, 10*time.Second)
		if f.write(ctx, c) != nil {
			_ = c.CloseNow() // read tells the other side
		}
		cancel()
	}
	return http.StatusOK, farSocketAnswer{Frames: []farFrame{}}
}

// ---- here: the Alma whose clients they are for ----

// farSocketLines is this Alma's sockets on the other computers.
type farSocketLines struct {
	far *FarAlma

	mu    sync.Mutex
	lines map[string]*farSocketLine
}

// farSocketLine is those on one computer.
type farSocketLine struct {
	far     *FarAlma
	machine string

	mu      sync.Mutex
	desk    string
	live    bool // that Alma knows desk
	socks   map[string]*farSocketHere
	after   int64
	n       int64
	send    []farFrame
	size    int
	room    chan struct{} // closed and made anew when send was taken
	asking  bool
	sending bool
}

// farSocketHere is a client's socket.
type farSocketHere struct {
	in   chan farFrame
	done chan struct{}
	once sync.Once
	end  farFrame
}

func (h *farSocketHere) stop(f farFrame) {
	h.once.Do(func() { h.end = f; close(h.done) })
}

func (rt *Runtime) farSockets() *farSocketLines {
	rt.farSocketOnce.Do(func() { rt.farSocketLines = &farSocketLines{far: rt.farAlmas(), lines: map[string]*farSocketLine{}} })
	return rt.farSocketLines
}

func (l *farSocketLines) line(machine string) *farSocketLine {
	l.mu.Lock()
	defer l.mu.Unlock()
	ln := l.lines[machine]
	if ln == nil {
		ln = &farSocketLine{far: l.far, machine: machine, desk: farTag(), socks: map[string]*farSocketHere{}, room: make(chan struct{})}
		l.lines[machine] = ln
	}
	return ln
}

// farPrefixSocket is a socket of the other computer's Alma.
func (s *Service) farPrefixSocket(w http.ResponseWriter, r *http.Request) {
	machine, path, answered := s.farPrefixTo(w, r)
	if answered {
		return
	}
	// No page may use the tunnel out of a computer (nettunnel.Serve), and the
	// Alma there gets no Origin to tell one by.
	if p, _ := url.PathUnescape(path); r.Header.Get("Origin") != "" && strings.EqualFold(p, nettunnel.Path) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	if r.URL.RawQuery != "" {
		path += "?" + r.URL.RawQuery
	}
	ln := s.Runtime.farSockets().line(machine)
	id := farTag()
	h, e := ln.open(r.Context(), id, path)
	if e != nil {
		httpx.JSON(w, r, e.Status, farPrefixError(e))
		return
	}
	defer ln.drop(id)
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // originguard judged the page
		CompressionMode:    websocket.CompressionDisabled,
	})
	if err != nil {
		ln.put(farFrame{ID: id, Close: int(websocket.StatusGoingAway)})
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(farSocketSend)
	ln.ask()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		defer cancel()
		for {
			typ, b, err := c.Read(ctx)
			if err != nil {
				h.stop(farFrame{ID: id})
				ln.put(farClosed(id, err))
				return
			}
			ln.put(farMessage(id, typ, b))
		}
	}()
	for {
		select {
		case f := <-h.in:
			if f.Close != 0 {
				farClose(c, f)
				return
			}
			wctx, wcancel := context.WithTimeout(ctx, 30*time.Second)
			err := f.write(wctx, c)
			wcancel()
			if err != nil {
				return // the reader tells the other side
			}
		case <-h.done:
			if h.end.Close != 0 {
				farClose(c, h.end)
			}
			return
		}
	}
}

func (ln *farSocketLine) drop(id string) {
	ln.mu.Lock()
	h := ln.socks[id]
	delete(ln.socks, id)
	ln.mu.Unlock()
	if h != nil {
		h.stop(farFrame{ID: id})
	}
}

// question asks path of that Alma's far-sockets.
func (ln *farSocketLine) question(path string, ask farSocketAsk, timeout time.Duration) (farSocketAnswer, *FarError) {
	body, err := json.Marshal(ask)
	if err != nil {
		return farSocketAnswer{}, &FarError{http.StatusInternalServerError, "unavailable", err.Error(), true}
	}
	a, e := ln.far.ask(ln.machine, FarRequest{Method: http.MethodPost, Path: farSocketsPath + path, Body: body, Timeout: timeout})
	if e != nil {
		return farSocketAnswer{}, e
	}
	defer a.Body.Close()
	b, err := io.ReadAll(io.LimitReader(a.Body, 8*farSocketMost))
	var answer farSocketAnswer
	if err != nil {
		return answer, &FarError{Status: http.StatusBadGateway, Code: "bad_answer", Message: err.Error()}
	}
	if err := json.Unmarshal(b, &answer); err != nil {
		return answer, &FarError{Status: http.StatusBadGateway, Code: "bad_answer", Message: "Alma on " + ln.machine + " gave no answer that can be read"}
	}
	switch {
	case a.Status == http.StatusOK:
		return answer, nil
	case farUnknown(a.Status, obj("error", answer.Error)):
		return answer, &FarError{http.StatusBadGateway, "too_old", "Alma on " + ln.machine + " is too old for this. Update it there.", true}
	}
	return answer, &FarError{a.Status, "refused", cmp.Or(answer.Error, "Alma on "+ln.machine+" refused it"), true}
}

// open has that Alma open path, as the socket id.
func (ln *farSocketLine) open(ctx context.Context, id, path string) (*farSocketHere, *FarError) {
	free, err := ln.far.slot(ctx, ln.machine)
	if err != nil {
		return nil, &FarError{http.StatusServiceUnavailable, "unavailable", err.Error(), true}
	}
	defer free()
	for again := false; ; again = true {
		h := &farSocketHere{in: make(chan farFrame, 256), done: make(chan struct{})}
		ln.mu.Lock()
		ln.socks[id] = h // now: what it says first may come before this answer
		desk, live := ln.desk, ln.live
		ln.mu.Unlock()
		answer, e := ln.question("open", farSocketAsk{Desk: desk, New: !live, ID: id, Path: path}, 20*time.Second)
		if e == nil && !answer.Gone {
			ln.mu.Lock()
			ln.live = ln.live || ln.desk == desk
			ln.mu.Unlock()
			return h, nil
		}
		if e != nil {
			ln.drop(id)
			if !e.Unasked { // it may be open there
				ln.put(farFrame{ID: id, Close: int(websocket.StatusGoingAway)})
			}
			return nil, e
		}
		ln.lost(desk) // that Alma was started anew, or wasn't asked for long
		if again {
			return nil, &FarError{http.StatusBadGateway, "unavailable", "Alma on " + ln.machine + " was started anew", true}
		}
	}
}

// put sends a frame there, after those before it. One of a socket that
// went with its desk (lost) is let go.
func (ln *farSocketLine) put(f farFrame) {
	ln.mu.Lock()
	for ln.size > farSocketHold && ln.socks[f.ID] != nil {
		wait := ln.room
		ln.mu.Unlock()
		<-wait
		ln.mu.Lock()
	}
	if !ln.live { // that Alma doesn't know this desk, nor its sockets
		ln.mu.Unlock()
		return
	}
	ln.send = append(ln.send, f)
	ln.size += f.size()
	start := !ln.sending
	ln.sending = true
	ln.mu.Unlock()
	if start {
		go ln.sends()
	}
}

func (ln *farSocketLine) sends() {
	for {
		ln.mu.Lock()
		if len(ln.send) == 0 {
			ln.sending = false
			ln.mu.Unlock()
			return
		}
		frames, size := ln.send, 0
		for i, f := range frames {
			if size += f.size(); size > farSocketTurn && i > 0 {
				frames = frames[:i]
				break
			}
		}
		desk, n := ln.desk, ln.n
		ln.mu.Unlock()
		ok := ln.trying(func() (bool, *FarError) {
			answer, e := ln.question("send", farSocketAsk{Desk: desk, N: n, Frames: frames}, 60*time.Second)
			return answer.Gone, e
		})
		ln.mu.Lock()
		if ok && ln.desk == desk {
			ln.n += int64(len(frames))
			for _, f := range frames {
				ln.size -= f.size()
			}
			ln.send = append([]farFrame(nil), ln.send[len(frames):]...)
			close(ln.room)
			ln.room = make(chan struct{})
		}
		ln.mu.Unlock()
		if !ok {
			ln.lost(desk)
		}
	}
}

// trying asks again while the computer doesn't answer, for farSocketLost.
func (ln *farSocketLine) trying(ask func() (gone bool, e *FarError)) bool {
	until, pause := time.Now().Add(farSocketLost), 500*time.Millisecond
	for {
		gone, e := ask()
		if e == nil {
			return !gone
		}
		if e.Code == "too_old" || e.Code == "refused" || time.Now().Add(pause).After(until) {
			return false
		}
		time.Sleep(pause)
		pause = min(2*pause, 5*time.Second)
	}
}

// ask keeps the question what there is going while a socket is open.
func (ln *farSocketLine) ask() {
	ln.mu.Lock()
	defer ln.mu.Unlock()
	if !ln.asking {
		ln.asking = true
		go ln.asks()
	}
}

func (ln *farSocketLine) asks() {
	for {
		ln.mu.Lock()
		if len(ln.socks) == 0 || !ln.live { // a new desk is asked for once it's open there
			ln.asking = false
			ln.mu.Unlock()
			return
		}
		desk, after := ln.desk, ln.after
		ln.mu.Unlock()
		var frames []farFrame
		if !ln.trying(func() (bool, *FarError) {
			answer, e := ln.question("poll", farSocketAsk{Desk: desk, After: after}, farSocketWait+10*time.Second)
			frames = answer.Frames
			return answer.Gone, e
		}) {
			ln.lost(desk)
			continue
		}
		for _, f := range frames {
			ln.mu.Lock()
			h := ln.socks[f.ID]
			if ln.desk == desk {
				ln.after = max(ln.after, f.Seq)
			}
			ln.mu.Unlock()
			if h == nil {
				if f.Close == 0 { // nobody's here: an open whose answer got lost
					ln.put(farFrame{ID: f.ID, Close: int(websocket.StatusGoingAway)})
				}
				continue
			}
			select {
			case h.in <- f:
			case <-h.done:
			case <-time.After(10 * time.Second): // it doesn't read
				h.stop(farFrame{ID: f.ID, Close: int(websocket.StatusPolicyViolation), Reason: "too slow"})
			}
		}
	}
}

// lost closes a desk's sockets, for their clients to open them again.
func (ln *farSocketLine) lost(desk string) {
	ln.mu.Lock()
	if ln.desk != desk {
		ln.mu.Unlock()
		return
	}
	socks := ln.socks
	ln.socks = map[string]*farSocketHere{}
	ln.desk, ln.live, ln.after, ln.n, ln.send, ln.size = farTag(), false, 0, 0, nil, 0
	close(ln.room)
	ln.room = make(chan struct{})
	ln.mu.Unlock()
	for id, h := range socks {
		h.stop(farFrame{ID: id, Close: int(websocket.StatusServiceRestart), Reason: "The other computer went away"})
	}
}
