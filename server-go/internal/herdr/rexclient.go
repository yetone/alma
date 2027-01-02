package herdr

// Rex (https://www.superlogical.com/rex), the terminal multiplexer, beside
// Herdr: the control connection to its server. JSON text frames on a
// WebSocket over the server's own Unix socket; the server's `GET /api/help`
// is the authority on the methods. rexsource.go reads and drives it,
// rexbackend.go puts it beside the old herdr.

import (
	"context"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

const (
	rexProtocol = "rex.control.v1"
	// rexRevision is the API revision the methods used here are from. Rex
	// adds to its API without changing these.
	rexRevision = 7
	// rexReadLimit bounds one frame: a read's parts are at most 1 MiB.
	rexReadLimit = 16 << 20
)

// rexSocketCandidates is where a Rex server listens on this computer: what
// ALMA_REX_SOCKET names, else the user's own, then the shared one. None
// with ALMA_REX=0, and none on Windows, whose Rex listens on a pipe.
func rexSocketCandidates(env func(string) string, home, goos string) []string {
	if env("ALMA_REX") == "0" || goos == "windows" {
		return nil
	}
	if s := strings.TrimPrefix(env("ALMA_REX_SOCKET"), "unix://"); s != "" {
		return []string{s}
	}
	var out []string
	if dir := env("XDG_RUNTIME_DIR"); dir != "" {
		out = append(out, filepath.Join(dir, "rex", "server.sock"))
	}
	if goos == "darwin" {
		return append(out, filepath.Join(home, "Library", "Application Support", "rex", "server.sock"))
	}
	return append(out, "/run/rex/server.sock")
}

// rexClient is one connection to a Rex server, opened when first used and
// again after it drops.
type rexClient struct {
	sockets []string
	present func(string) bool
	// onEvent is told each event, on the reading goroutine; onClose that
	// the connection dropped.
	onEvent func(name, session, block string, payload *jsonx.Object)
	onClose func()

	dialMu sync.Mutex // one dial at a time
	mu     sync.Mutex
	conn   *rexConn
}

type rexConn struct {
	ws   *websocket.Conn
	mu   sync.Mutex
	seq  int
	wait map[string]chan rexAnswer
	err  error
}

type rexAnswer struct {
	payload any
	err     error
}

// errRexAway: no socket of Rex's is there.
var errRexAway = &RPCError{Code: "herdr_unavailable", Message: "Rex is not running"}

// errRexDropped: the connection ended before the answer. What was asked may
// have been done.
var errRexDropped = &RPCError{Code: "herdr_unavailable", Message: "Rex closed the connection"}

// Call is one request and its answer's payload.
func (c *rexClient) Call(method string, payload *jsonx.Object, timeout time.Duration) (any, error) {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	conn, err := c.connect(ctx)
	if err != nil {
		return nil, err
	}
	out, err := conn.call(ctx, method, payload)
	if errors.Is(err, errRexDropped) {
		c.mu.Lock()
		if c.conn == conn {
			c.conn = nil
		}
		c.mu.Unlock()
		conn.ws.CloseNow()
	}
	return out, err
}

func (c *rexClient) connect(ctx context.Context) (*rexConn, error) {
	c.dialMu.Lock()
	defer c.dialMu.Unlock()
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn != nil {
		return conn, nil
	}
	var failed error
	for _, s := range c.sockets {
		if !c.present(s) {
			continue
		}
		conn, err := c.dial(ctx, s)
		if err == nil {
			return conn, nil
		}
		failed = err
	}
	if failed == nil {
		return nil, errRexAway
	}
	return nil, unavailable("Rex didn't answer: " + failed.Error())
}

func (c *rexClient) dial(ctx context.Context, socket string) (*rexConn, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", socket)
	}}
	ws, _, err := websocket.Dial(ctx, "ws://localhost/api/control", &websocket.DialOptions{
		HTTPClient:      &http.Client{Transport: tr},
		Subprotocols:    []string{rexProtocol},
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(rexReadLimit)
	hello := obj("type", "hello", "api_revision", float64(rexRevision), "client",
		obj("kind", "agent", "platform", rexPlatform(runtime.GOOS), "name", "alma", "version", "1"))
	if err := ws.Write(ctx, websocket.MessageText, jsonx.Marshal(hello)); err != nil {
		ws.CloseNow()
		return nil, err
	}
	for {
		_, data, err := ws.Read(ctx)
		if err != nil {
			ws.CloseNow()
			return nil, err
		}
		v, _ := jsonx.Parse(data)
		m := objOf(v)
		if t := strVal(m, "type"); t == "welcome" {
			break
		} else if m != nil && m.Val("error") != nil {
			ws.CloseNow()
			return nil, rexError(m.Val("error"))
		}
	}
	conn := &rexConn{ws: ws, wait: map[string]chan rexAnswer{}}
	c.mu.Lock()
	c.conn = conn
	c.mu.Unlock()
	go c.read(conn)
	// Every session, and what each block says of its program, without
	// joining any: Rex's apps don't count Alma as somebody looking.
	if _, err := conn.call(ctx, "session.attach_all", obj("event_scope", "all")); err != nil {
		ws.CloseNow()
		return nil, err
	}
	return conn, nil
}

func rexPlatform(goos string) string {
	switch goos {
	case "darwin":
		return "macos"
	case "linux", "windows", "freebsd":
		return goos
	}
	return "other"
}

func (c *rexClient) read(conn *rexConn) {
	var err error
	for {
		var data []byte
		if _, data, err = conn.ws.Read(context.Background()); err != nil {
			break
		}
		v, perr := jsonx.Parse(data)
		m := objOf(v)
		if perr != nil || m == nil {
			continue
		}
		switch strVal(m, "type") {
		case "response":
			conn.answer(m)
		case "event":
			if c.onEvent != nil {
				c.onEvent(rexEvent(objOf(m.Val("payload"))))
			}
		}
	}
	conn.ws.CloseNow()
	c.mu.Lock()
	if c.conn == conn {
		c.conn = nil
	}
	c.mu.Unlock()
	conn.drop(err)
	if c.onClose != nil {
		c.onClose()
	}
}

// Close ends the connection, if there is one.
func (c *rexClient) Close() {
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn != nil {
		conn.ws.CloseNow()
	}
}

// rexEvent unwraps an event: a session's come in a session_event, a
// block's in a block_event inside that.
func rexEvent(e *jsonx.Object) (name, session, block string, payload *jsonx.Object) {
	name, payload = strVal(e, "type"), objOf(val(e, "payload"))
	if name == "session_event" {
		session = strVal(payload, "session_id")
		e = objOf(val(payload, "event"))
		name, payload = strVal(e, "type"), objOf(val(e, "payload"))
	}
	if name == "block_event" {
		block = strVal(payload, "block_id")
		name, payload = strVal(payload, "name"), objOf(val(payload, "payload"))
	}
	return name, session, block, payload
}

func (c *rexConn) answer(m *jsonx.Object) {
	id := strVal(m, "id")
	c.mu.Lock()
	ch := c.wait[id]
	delete(c.wait, id)
	c.mu.Unlock()
	if ch == nil {
		return
	}
	if e := m.Val("error"); e != nil {
		ch <- rexAnswer{err: rexError(e)}
		return
	}
	ch <- rexAnswer{payload: m.Val("payload")}
}

func (c *rexConn) drop(err error) {
	if err == nil {
		err = errors.New("the connection closed")
	}
	c.mu.Lock()
	c.err = err
	for id, ch := range c.wait {
		delete(c.wait, id)
		ch <- rexAnswer{err: errRexDropped}
	}
	c.mu.Unlock()
}

func (c *rexConn) call(ctx context.Context, method string, payload *jsonx.Object) (any, error) {
	if payload == nil {
		payload = jsonx.NewObject()
	}
	ch := make(chan rexAnswer, 1)
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return nil, errRexDropped
	}
	c.seq++
	id := strconv.Itoa(c.seq)
	c.wait[id] = ch
	c.mu.Unlock()
	forget := func() {
		c.mu.Lock()
		delete(c.wait, id)
		c.mu.Unlock()
	}
	msg := obj("type", "request", "id", id, "method", method, "payload", payload)
	if c.ws.Write(ctx, websocket.MessageText, jsonx.Marshal(msg)) != nil {
		forget()
		return nil, errRexDropped
	}
	select {
	case a := <-ch:
		return a.payload, a.err
	case <-ctx.Done():
		forget()
		return nil, &RPCError{Code: "timeout", Message: "Rex didn't answer " + method + " in time"}
	}
}

// rexError is Rex's error, in herdr's codes where Alma goes by them.
func rexError(v any) error {
	o := objOf(v)
	code, msg := strVal(o, "code"), strVal(o, "message")
	if code == "" {
		code = "error"
	}
	if msg == "" {
		msg = "Rex: " + code
	}
	return &RPCError{Code: code, Message: msg}
}
