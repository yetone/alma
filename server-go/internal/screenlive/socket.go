package screenlive

import (
	"context"
	"math"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// Path is the phone's Screen tab (and PIP) socket.
const Path = "/ws/screen"

// ParseQuery is server.ts's /ws/screen options from the query
// (URLSearchParams.get: the first value).
func ParseQuery(q map[string][]string) Options {
	first := func(k string) string {
		if v := q[k]; len(v) > 0 {
			return v[0]
		}
		return ""
	}
	var o Options
	// Electron display ids; on Wayland small output numbers, 0 included.
	if v := first("display"); v != "" {
		if n := jsonx.StringToNumber(v); safeInteger(n) && n >= 0 {
			id := int64(n)
			o.DisplayID = &id
		}
	}
	// One window (CGWindowID) instead of the whole display.
	if v := first("window"); v != "" {
		if n := jsonx.StringToNumber(v); safeInteger(n) && n > 0 {
			id := int64(n)
			o.WindowID = &id
		}
	}
	o.Fit = ParseFitParam(first("fit"))
	o.Ack = first("ack") == "1"
	o.Bin = first("bin") == "1"
	o.Files = first("files") == "1"
	return o
}

// safeInteger is Number.isSafeInteger.
func safeInteger(n float64) bool {
	return !math.IsNaN(n) && !math.IsInf(n, 0) && n == math.Trunc(n) && math.Abs(n) <= 1<<53-1
}

// Sockets serves /ws/screen on a Hub.
type Sockets struct {
	Hub *Hub

	mu     sync.Mutex
	phones map[*wsConn]bool
}

// ServeHTTP runs one socket until it closes. revoked: a paired phone that
// was removed (closed 4403 at once); phone: a paired phone's socket (the
// ones ClosePhones closes).
func (k *Sockets) ServeHTTP(w http.ResponseWriter, r *http.Request, opts Options, revoked, phone bool) {
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true, CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return
	}
	ws.SetReadLimit(100 << 20)
	c := newWSConn(ws)
	if revoked {
		c.closeAfterQueued(4403, "device_revoked")
		c.wait()
		return
	}
	if phone {
		k.mu.Lock()
		if k.phones == nil {
			k.phones = map[*wsConn]bool{}
		}
		k.phones[c] = true
		k.mu.Unlock()
		defer func() {
			k.mu.Lock()
			delete(k.phones, c)
			k.mu.Unlock()
		}()
	}
	s := k.Hub.Open(c, opts)
	for {
		_, data, err := ws.Read(context.Background())
		if err != nil {
			break
		}
		s.Message(data)
	}
	s.Close()
	c.closeAfterQueued(websocket.StatusNormalClosure, "")
	c.wait()
}

// ClosePhones closes every paired phone's socket (one was removed).
func (k *Sockets) ClosePhones(code int, reason string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	for c := range k.phones {
		c.closeAfterQueued(websocket.StatusCode(code), reason)
	}
}

// wsConn is a session's Conn: frames go out in order through a queue, as
// ws.send does, and buffered counts the bytes not yet written.
type wsConn struct {
	ws *websocket.Conn

	mu       sync.Mutex
	cond     *sync.Cond
	queue    []wsFrame
	buffered int
	closing  bool
	code     websocket.StatusCode
	reason   string
	done     chan struct{}
}

type wsFrame struct {
	typ websocket.MessageType
	b   []byte
}

func newWSConn(ws *websocket.Conn) *wsConn {
	c := &wsConn{ws: ws, done: make(chan struct{})}
	c.cond = sync.NewCond(&c.mu)
	go c.writeLoop()
	return c
}

func (c *wsConn) SendText(b []byte)   { c.send(websocket.MessageText, b) }
func (c *wsConn) SendBinary(b []byte) { c.send(websocket.MessageBinary, b) }

func (c *wsConn) Buffered() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buffered
}

// Terminate is ws.terminate(): the socket dropped, queued frames with it.
func (c *wsConn) Terminate() {
	c.mu.Lock()
	c.closing, c.queue, c.buffered = true, nil, 0
	c.cond.Signal()
	c.mu.Unlock()
	_ = c.ws.CloseNow()
}

func (c *wsConn) send(typ websocket.MessageType, b []byte) {
	c.mu.Lock()
	if !c.closing {
		c.queue = append(c.queue, wsFrame{typ, b})
		c.buffered += len(b)
		c.cond.Signal()
	}
	c.mu.Unlock()
}

// closeAfterQueued is ws.close(code, reason): queued frames go first.
func (c *wsConn) closeAfterQueued(code websocket.StatusCode, reason string) {
	c.mu.Lock()
	if !c.closing {
		c.closing, c.code, c.reason = true, code, reason
		c.cond.Signal()
	}
	c.mu.Unlock()
}

func (c *wsConn) wait() { <-c.done }

func (c *wsConn) writeLoop() {
	defer close(c.done)
	for {
		c.mu.Lock()
		for len(c.queue) == 0 && !c.closing {
			c.cond.Wait()
		}
		if len(c.queue) == 0 {
			code, reason := c.code, c.reason
			c.mu.Unlock()
			if code != 0 {
				_ = c.ws.Close(code, reason)
			} else {
				_ = c.ws.CloseNow()
			}
			return
		}
		f := c.queue[0]
		c.queue = c.queue[1:]
		c.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		err := c.ws.Write(ctx, f.typ, f.b)
		cancel()
		c.mu.Lock()
		c.buffered -= len(f.b)
		if err != nil {
			c.closing, c.queue, c.buffered = true, nil, 0
			c.mu.Unlock()
			_ = c.ws.CloseNow()
			return
		}
		c.mu.Unlock()
	}
}
