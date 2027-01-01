// Package wshub serves a WebSocket channel whose events come from two
// sources: the Go server's own handlers and the Node server, which still
// broadcasts on the same channel for the routes it owns.
//
// The bridge: the hub keeps ONE upstream connection to Node's endpoint (as an
// ordinary client) and fans every message Node sends out to all Go clients,
// merged with Go's own broadcasts. Clients are accepted only while the
// upstream is connected, so an event Node broadcasts after a client is in
// reaches it. When the upstream drops (Node restarted), OnUpstreamReconnect
// runs once it is back, to resend whatever state clients may have missed.
//
// Messages from clients go to OnClientMessage; they are not forwarded to Node
// (a channel that needs that is not a broadcast channel; see PLAN.md).
package wshub

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// Client is one connected WebSocket. Admit and OnClientOpen see it
// before the handshake completes, when it has no connection yet.
type Client struct {
	mu      sync.Mutex
	conn    *websocket.Conn // nil until the handshake
	pending *closeReq       // a Close before the handshake
	send    chan []byte
	done    chan struct{}
	once    sync.Once
	Request *http.Request

	closeCode   websocket.StatusCode
	closeReason string
}

// closeMarker in a client's queue means: close after what is before it.
var closeMarker = []byte("\x00wshub-close")

// CloseAfterQueued closes the connection once what is already queued has
// been written, like ws's close(). Call it at most once per client.
func (c *Client) CloseAfterQueued(code websocket.StatusCode, reason string) {
	c.closeCode, c.closeReason = code, reason // published by the channel send
	select {
	case <-c.done:
	case c.send <- closeMarker:
	default:
		go c.Close(code, reason)
	}
}

type closeReq struct {
	code   websocket.StatusCode
	reason string
}

// Close closes the connection with code and reason (before the
// handshake: as soon as it completes).
func (c *Client) Close(code websocket.StatusCode, reason string) {
	c.once.Do(func() {
		close(c.done)
		c.mu.Lock()
		conn := c.conn
		if conn == nil {
			c.pending = &closeReq{code, reason}
		}
		c.mu.Unlock()
		if conn != nil {
			_ = conn.Close(code, reason)
		}
	})
}

// attach gives c its connection; false if c was closed before, in which
// case conn is closed with that code.
func (c *Client) attach(conn *websocket.Conn) bool {
	c.mu.Lock()
	c.conn = conn
	p := c.pending
	c.mu.Unlock()
	if p != nil {
		_ = conn.Close(p.code, p.reason)
		return false
	}
	return true
}

// Send queues a text message; a client too slow to drain its queue is
// dropped rather than holding everyone else up.
func (c *Client) Send(msg []byte) {
	select {
	case <-c.done:
	case c.send <- msg:
	default:
		go c.Close(websocket.StatusPolicyViolation, "too slow")
	}
}

// Channel is one WebSocket endpoint (e.g. /ws/settings).
type Channel struct {
	Name string
	// Upstream returns Node's ws:// URL for this channel, "" if none.
	Upstream func() string
	// WaitReady blocks until Node is up (nil: no wait).
	WaitReady func(ctx context.Context) error
	// G19 (lazy Node). Idle reports that no Node child runs yet: a client
	// is then taken without waiting for the upstream, which comes when
	// Node does (a channel Go broadcasts on itself). Wake asks for the
	// Node child before a client waits for the upstream (a channel whose
	// clients Node must see). Both nil: wait, as before.
	Idle func() bool
	Wake func(reason string)
	// Admit runs before a client is accepted into the channel; it may
	// close the client (e.g. a revoked device) and return false.
	Admit func(c *Client) bool
	// OnClientMessage receives each text message a client sends.
	OnClientMessage func(c *Client, msg []byte)
	// OnUpstreamReconnect runs after the upstream comes back from a drop.
	OnUpstreamReconnect func()
	// QueueSize bounds each client's send queue (default 1024).
	QueueSize int

	// Hooks for a channel whose upstream also carries per-client traffic
	// (see internal/threads); all optional.
	//
	// UpstreamHeader adds headers to the upstream dial.
	UpstreamHeader func() http.Header
	// OnUpstreamMessage sees each upstream message first, on the
	// upstream's read goroutine; true means it was handled and is not
	// broadcast.
	OnUpstreamMessage func(msg []byte) bool
	// OnUpstreamDown runs when a connected upstream drops.
	OnUpstreamDown func()
	// OnUpstreamUp runs each time the upstream connects, before anything
	// it sends is read (G7 part 6: the thread hub Go served alone hands
	// over to Node there).
	OnUpstreamUp func()
	// ManualJoin: a new client gets no broadcasts until Join(c).
	ManualJoin bool
	// OnClientOpen runs before the handshake completes (after Admit), so
	// whatever it registers exists before the client can act on the open
	// socket; an error answers 503 instead. OnClientClose runs after the
	// client is gone (also after a failed OnClientOpen).
	OnClientOpen  func(c *Client) error
	OnClientClose func(c *Client)

	mu        sync.Mutex
	clients   map[*Client]bool // value: joined (receives broadcasts)
	connected chan struct{}    // closed while the upstream is connected
	up        bool
	upWriter  chan upstreamWrite // one slot per connection, held only while writing
	// everUp: the upstream has connected once; handoverDown: AwaitHandover
	// gave up once.
	everUp, handoverDown atomic.Bool
}

func (ch *Channel) init() {
	if ch.clients == nil {
		ch.clients = map[*Client]bool{}
		ch.connected = make(chan struct{})
	}
}

// Broadcast sends msg to every client but except (nil: all).
func (ch *Channel) Broadcast(msg []byte, except *Client) {
	ch.mu.Lock()
	ch.init()
	targets := make([]*Client, 0, len(ch.clients))
	for c, joined := range ch.clients {
		if joined && c != except {
			targets = append(targets, c)
		}
	}
	ch.mu.Unlock()
	for _, c := range targets {
		c.Send(msg)
	}
}

// Join starts sending broadcasts to c (see ManualJoin).
func (ch *Channel) Join(c *Client) {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	if _, ok := ch.clients[c]; ok {
		ch.clients[c] = true
	}
}

// CloseAll closes every client, joined or not.
func (ch *Channel) CloseAll(code websocket.StatusCode, reason string) {
	ch.mu.Lock()
	all := make([]*Client, 0, len(ch.clients))
	for c := range ch.clients {
		all = append(all, c)
	}
	ch.mu.Unlock()
	for _, c := range all {
		c.Close(code, reason)
	}
}

// ErrUpstreamDown is SendUpstream's error while there is no upstream.
var ErrUpstreamDown = errors.New("wshub: upstream is not connected")

type upstreamWrite func(context.Context, websocket.MessageType, []byte) error

// SendUpstream lets a caller cancel while waiting for its turn. Once a
// frame starts, only a stalled bridge may time out the write: coder/websocket
// closes the entire connection when the write context is canceled.
func (ch *Channel) SendUpstream(ctx context.Context, msg []byte) error {
	ch.mu.Lock()
	writer := ch.upWriter
	ch.mu.Unlock()
	if writer == nil {
		return ErrUpstreamDown
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case write := <-writer:
		defer func() { writer <- write }()
		// The writer and cancellation can become ready together.
		if err := ctx.Err(); err != nil {
			return err
		}
		writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		return write(writeCtx, websocket.MessageText, msg)
	}
}

// Clients counts the connected clients.
func (ch *Channel) Clients() int {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	return len(ch.clients)
}

// handoverWait bounds AwaitHandover: an upstream that does not connect in
// that time is down, and the caller goes on as it would without clients.
const handoverWait = 30 * time.Second

// AwaitHandover is for a caller about to reach a just-woken Node (G19: the
// proxy, a bridge call). A client this channel took while Node was idle
// (Idle) gets Node's broadcasts only through the upstream, and Node adds
// the upstream to its broadcast set when it connects: a request Node
// handled before that would broadcast to none of those clients. It waits
// until the upstream has connected once. No upstream, no client, or the
// upstream up once: no wait; an upstream that did not connect in
// handoverWait is not waited for again.
func (ch *Channel) AwaitHandover(ctx context.Context) {
	if ch == nil || ch.Upstream == nil || ch.everUp.Load() || ch.handoverDown.Load() || ch.Clients() == 0 {
		return
	}
	wctx, cancel := context.WithTimeout(ctx, handoverWait)
	defer cancel()
	if err := ch.WaitUpstream(wctx); err != nil && ctx.Err() == nil {
		ch.handoverDown.Store(true)
		log.Printf("[wshub] %s: handover: the upstream did not connect in %s: %v", ch.Name, handoverWait, err)
	}
}

// rearm (G237): an upstream that dropped because the lazy Node child was
// parked (Idle again) leaves the channel as it was before Node first came:
// the next wake hands over again (AwaitHandover waits for the upstream
// once more). Kill switch ALMA_NODE_PARK_REARM=1.
func (ch *Channel) rearm() {
	if ch.Idle == nil || !ch.Idle() || os.Getenv("ALMA_NODE_PARK_REARM") == "1" {
		return
	}
	ch.everUp.Store(false)
	ch.handoverDown.Store(false)
}

// WaitUpstream blocks until the upstream is connected (or ctx ends).
func (ch *Channel) WaitUpstream(ctx context.Context) error {
	ch.mu.Lock()
	ch.init()
	c := ch.connected
	ch.mu.Unlock()
	select {
	case <-c:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (ch *Channel) setUp(up bool, conn *websocket.Conn) {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	ch.init()
	// Queued frames belong to this socket. Never replay them on a redial.
	ch.upWriter = nil
	if up {
		ch.upWriter = make(chan upstreamWrite, 1)
		ch.upWriter <- conn.Write
	}
	if up == ch.up {
		return
	}
	ch.up = up
	if up {
		close(ch.connected)
	} else {
		ch.connected = make(chan struct{})
	}
}

// ServeHTTP accepts a client.
func (ch *Channel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if ch.Upstream != nil && ch.Wake != nil {
		ch.Wake("ws /ws/" + ch.Name)
	}
	if ch.Upstream != nil && (ch.Idle == nil || !ch.Idle()) {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		err := ch.WaitUpstream(ctx)
		cancel()
		if err != nil {
			http.Error(w, "Alma server is starting", http.StatusServiceUnavailable)
			return
		}
	}
	size := ch.QueueSize
	if size == 0 {
		size = 1024
	}
	c := &Client{send: make(chan []byte, size), done: make(chan struct{}), Request: r}
	accept := func() *websocket.Conn {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
			InsecureSkipVerify: true, // like the ws package: any Origin
			CompressionMode:    websocket.CompressionDisabled,
		})
		if err != nil {
			return nil
		}
		conn.SetReadLimit(100 << 20) // ws's default maxPayload
		return conn
	}
	if ch.Admit != nil && !ch.Admit(c) {
		// Admit closed c with its code; the client gets that close frame.
		if conn := accept(); conn != nil && c.attach(conn) {
			_ = conn.Close(websocket.StatusPolicyViolation, "")
		}
		return
	}
	ch.mu.Lock()
	ch.init()
	ch.clients[c] = !ch.ManualJoin
	ch.mu.Unlock()
	defer func() {
		ch.mu.Lock()
		delete(ch.clients, c)
		ch.mu.Unlock()
		c.Close(websocket.StatusNormalClosure, "")
		if ch.OnClientClose != nil {
			ch.OnClientClose(c)
		}
	}()
	if ch.OnClientOpen != nil {
		if err := ch.OnClientOpen(c); err != nil {
			http.Error(w, "Alma server is starting", http.StatusServiceUnavailable)
			return
		}
	}
	conn := accept()
	if conn == nil || !c.attach(conn) {
		return
	}

	go ch.writeLoop(c)
	ctx := context.Background()
	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		if typ == websocket.MessageText && ch.OnClientMessage != nil {
			ch.OnClientMessage(c, data)
		}
	}
}

func (ch *Channel) writeLoop(c *Client) {
	for {
		select {
		case <-c.done:
			return
		case msg := <-c.send:
			if len(msg) > 0 && &msg[0] == &closeMarker[0] {
				c.Close(c.closeCode, c.closeReason)
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			err := c.conn.Write(ctx, websocket.MessageText, msg)
			cancel()
			if err != nil {
				c.Close(websocket.StatusGoingAway, "")
				return
			}
		}
	}
}

// RunUpstream keeps the upstream connection to Node until ctx ends,
// redialing after drops, and fans what Node sends out to the clients.
func (ch *Channel) RunUpstream(ctx context.Context) {
	if ch.Upstream == nil {
		return
	}
	connectedBefore := false
	backoff := 100 * time.Millisecond
	for ctx.Err() == nil {
		if ch.WaitReady != nil {
			if ch.WaitReady(ctx) != nil {
				return
			}
		}
		if !connectedBefore && ctUpstreamHold(ctx, ch.Name) != nil {
			return
		}
		u := ch.Upstream()
		dctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		var hdr http.Header
		if ch.UpstreamHeader != nil {
			hdr = ch.UpstreamHeader()
		}
		conn, _, err := websocket.Dial(dctx, u, &websocket.DialOptions{
			HTTPClient:      &http.Client{Transport: &http.Transport{Proxy: nil}},
			HTTPHeader:      hdr,
			CompressionMode: websocket.CompressionDisabled,
		})
		cancel()
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, 2*time.Second)
			continue
		}
		backoff = 100 * time.Millisecond
		conn.SetReadLimit(-1)
		ch.everUp.Store(true)
		if ch.OnUpstreamUp != nil {
			ch.OnUpstreamUp()
		}
		ch.setUp(true, conn)
		if connectedBefore && ch.OnUpstreamReconnect != nil {
			ch.OnUpstreamReconnect()
		}
		connectedBefore = true
		err = ch.pump(ctx, conn)
		ch.setUp(false, nil)
		if ch.OnUpstreamDown != nil {
			ch.OnUpstreamDown()
		}
		ch.rearm()
		if ctx.Err() == nil && !errors.Is(err, context.Canceled) {
			log.Printf("[wshub] %s upstream dropped: %v", ch.Name, err)
		}
	}
}

func (ch *Channel) pump(ctx context.Context, conn *websocket.Conn) error {
	defer conn.CloseNow()
	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		if typ == websocket.MessageText {
			if ch.OnUpstreamMessage != nil && ch.OnUpstreamMessage(data) {
				continue
			}
			ch.Broadcast(data, nil)
		}
	}
}

// ctHold (contract tests only): ALMA_CT_UPSTREAM_HOLD="<channel>:<ms>"
// holds that channel's first upstream dial once Node is ready, which widens
// the window between Node's threads bridge and the channel's upstream, so
// TestCtRTPushHandover sees a push sent inside it every run, not only when
// the timing happens to fall that way. Unset (every real launch): no hold.
var ctHold = func() (h struct {
	name string
	d    time.Duration
}) {
	name, ms, ok := strings.Cut(os.Getenv("ALMA_CT_UPSTREAM_HOLD"), ":")
	n, err := strconv.Atoi(ms)
	if !ok || err != nil || n <= 0 {
		return h
	}
	h.name, h.d = name, time.Duration(n)*time.Millisecond
	return h
}()

func ctUpstreamHold(ctx context.Context, name string) error {
	if ctHold.d == 0 || name != ctHold.name {
		return nil
	}
	log.Printf("[wshub] %s: test hold %v before the first upstream dial", name, ctHold.d)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(ctHold.d):
		return nil
	}
}
