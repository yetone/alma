// Package chromerelay is the Go side of the Chrome Relay
// (electron/tools/chromeRelayManager.ts and its routes in
// electron/server.ts, B37): the extension's WebSocket at /ws/browser-relay,
// the request/response bookkeeping on it, the relay token, the extension
// folder under ~/alma, and the /api/chrome-relay/* routes that drive a tab.
//
// The Go server is the only owner of the extension's socket and the token.
// Node keeps its element-level tools (click, type, read, read-dom and the
// agent's browser tools), which send their requests through
// NodeBridgePath, and a mirror of the connection state Go pushes to it.
package chromerelay

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// Group is the kill-switch name.
const Group = "chrome-relay"

// WSPath is the extension's socket.
const WSPath = "/ws/browser-relay"

// NodeBridgePath is where Node's chromeRelayManager asks Go (go mode).
const NodeBridgePath = "/__alma_go/chrome-relay-node"

// RequestTimeout is REQUEST_TIMEOUT_MS.
const RequestTimeout = 30 * time.Second

// Liveness defaults for detecting half-open / suspended MV3 extension sockets.
const (
	DefaultHeartbeatInterval = 15 * time.Second
	DefaultPongTimeout       = 10 * time.Second
	DefaultLivenessTimeout   = 45 * time.Second
	DefaultProbeTimeout      = 5 * time.Second
)

// tokenKey is the settings key the token is stored under.
const tokenKey = "chromeRelayAuthToken"

// Settings is the settings row (settings.Service).
type Settings interface {
	Stored(ctx context.Context) (*jsonx.Object, error)
	Mutate(ctx context.Context, fn func(settings *jsonx.Object) error) (*jsonx.Object, error)
}

// Config is what the hub needs.
type Config struct {
	Settings Settings
	// PushState tells Node's mirror {op:'state', seq, connected, attachedTabs}.
	PushState func(ctx context.Context, state *jsonx.Object) error
	// ExtensionSource is Node's getBundledExtensionPath() (it depends on
	// Electron's app paths).
	ExtensionSource   func(ctx context.Context) (string, error)
	PublicPort        int
	WaitReady         func(ctx context.Context) error
	Revoked           func(r *http.Request) bool // mobilePush.isRevoked
	IsPhone           func(r *http.Request) bool // isPhoneRequest
	Logf              func(format string, args ...any)
	Timeout           time.Duration    // RequestTimeout when zero
	HeartbeatInterval time.Duration    // DefaultHeartbeatInterval when zero; <0 disables heartbeat pings
	PongTimeout       time.Duration    // DefaultPongTimeout when zero
	LivenessTimeout   time.Duration    // DefaultLivenessTimeout when zero; <0 disables staleness expiry
	ProbeTimeout      time.Duration    // DefaultProbeTimeout when zero; <0 disables post-timeout probe
	Now               func() time.Time // time.Now when nil (tests)
	// Launch starts a browser (exec, detached); tests replace it.
	Launch func(path string, args ...string) error
	// GiveBackFront puts the app behind the browser in front again
	// (quiet.go); tests replace it.
	GiveBackFront func() error
	// Home is os.homedir(); tests replace it.
	Home func() (string, error)
	// DataDir is app.getPath('userData'): the extension's folder off macOS
	// and Windows.
	DataDir string
	// Markdown is Node's Turndown and Readability, for read (B71).
	Markdown *Markdown
	// Desktop hands the app on this computer a step of the install guide
	// (guide.go), DesktopHere whether one is connected; nil: never.
	Desktop     func(ctx context.Context, body *jsonx.Object) (int, any)
	DesktopHere func() bool
}

// Hub is chromeRelayManager's connection half.
type Hub struct {
	*hubCore
	// idPrefix starts the ids of the requests this view sends: "req_" (as
	// Node's) when empty; a Go turn's tools send "treq_" (tools.go).
	idPrefix string
	// session is the agent whose calls this view carries (For); none on the
	// hub itself, whose requests are a person's or Alma's own.
	session string
}

// hubCore is the hub's state, shared by its views.
type hubCore struct {
	cfg Config

	mu        sync.Mutex
	cur       *client
	pending   map[string]*pendingReq
	counter   int
	attached  any // the last status's attachedTabs array
	phones    map[*client]bool
	seq       float64
	goneAt    time.Time       // when the extension was last lost (the start, before any)
	told      map[string]bool // versions asked to reload (agent.go)
	reloading bool            // one from before 2.0 is on its way back as the new one

	worked     map[string]bool // the agents that used the browser since their turn began (quiet.go)
	givingBack bool            // the front is being given back to an app

	refreshMu sync.Mutex
	seenMu    sync.Mutex
	seen      *seen
	seenRead  bool

	stateCh chan struct{}
	done    chan struct{}
	once    sync.Once

	tokenMu sync.Mutex
	token   any // nil: not loaded (authToken === null)

	evMu         sync.Mutex
	evNext       int
	ev           map[string][]cdpSub // OnCDPEvent's listeners, oldest first
	phoneClosers []func(int, string) // OnClosePhones

	refs     refStore // readDom's refs per tab (B71)
	bundleMu sync.Mutex
	bundle   string // the Readability bundle, once fetched
}

type reply struct {
	result any
	err    error
}

type pendingReq struct {
	ch     chan reply
	timer  *time.Timer
	method string
	tabID  any
}

// errHung is a request whose answer threw in Node's handleMessage after it
// had left the pending map: its promise never settles.
var errHung = errors.New("chromerelay: the request never settles")

// New returns a hub and starts its state pusher and liveness monitor.
func New(cfg Config) *Hub {
	if cfg.Timeout == 0 {
		cfg.Timeout = RequestTimeout
	}
	if cfg.HeartbeatInterval == 0 {
		cfg.HeartbeatInterval = DefaultHeartbeatInterval
	}
	if cfg.PongTimeout == 0 {
		cfg.PongTimeout = DefaultPongTimeout
	}
	if cfg.LivenessTimeout == 0 {
		cfg.LivenessTimeout = DefaultLivenessTimeout
	}
	if cfg.ProbeTimeout == 0 {
		cfg.ProbeTimeout = DefaultProbeTimeout
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logf == nil {
		cfg.Logf = log.Printf
	}
	if cfg.GiveBackFront == nil {
		cfg.GiveBackFront = giveBackFront
	}
	h := &Hub{hubCore: &hubCore{
		cfg:      cfg,
		pending:  map[string]*pendingReq{},
		attached: []any{},
		phones:   map[*client]bool{},
		goneAt:   cfg.Now(),
		told:     map[string]bool{},
		worked:   map[string]bool{},
		stateCh:  make(chan struct{}, 1),
		done:     make(chan struct{}),
	}}
	go h.pushLoop()
	if cfg.HeartbeatInterval > 0 || cfg.LivenessTimeout > 0 || cfg.PongTimeout > 0 {
		go h.heartbeatLoop()
	}
	return h
}

// Close stops the state pusher and closes the socket.
func (h *Hub) Close() {
	h.once.Do(func() { close(h.done) })
	h.mu.Lock()
	c := h.cur
	h.mu.Unlock()
	if c != nil {
		c.closeAfterQueued(websocket.StatusGoingAway, "")
	}
}

// ---- connection state --------------------------------------------------

func (h *Hub) now() time.Time {
	return h.cfg.Now()
}

// isStaleLocked reports whether c has missed its liveness ceiling or an
// in-flight ping/probe deadline without any incoming extension activity (h.mu held).
func (h *Hub) isStaleLocked(c *client, now time.Time) bool {
	if h.cfg.LivenessTimeout > 0 && !c.lastActivity.IsZero() && now.Sub(c.lastActivity) >= h.cfg.LivenessTimeout {
		return true
	}
	if !c.pingSentAt.IsZero() && !c.pingDeadline.IsZero() && !now.Before(c.pingDeadline) {
		return true
	}
	return false
}

// evictLocked tears down c if it is still the active socket (h.mu held).
func (h *Hub) evictLocked(c *client, reason string) {
	if c != h.cur {
		return
	}
	h.cur = nil
	h.goneAt = h.now()
	h.attached = []any{}
	h.rejectPending(reason)
	h.changed()
}

// evictIfStaleLocked checks liveness of h.cur and evicts it if dead/stale (h.mu held).
// Caller must call abort() on the returned client after releasing h.mu.
func (h *Hub) evictIfStaleLocked(now time.Time) *client {
	c := h.cur
	if c == nil {
		return nil
	}
	if !c.open() || h.isStaleLocked(c, now) {
		h.cfg.Logf("Chrome Relay extension unresponsive/stale; closing dead socket")
		h.evictLocked(c, "Chrome extension connection lost (unresponsive)")
		return c
	}
	return nil
}

// Connected is isConnected(): a socket, and it is open and live.
func (h *Hub) Connected() bool {
	h.mu.Lock()
	dead := h.evictIfStaleLocked(h.now())
	alive := h.cur != nil && h.cur.open()
	h.mu.Unlock()
	if dead != nil {
		dead.abort()
	}
	return alive
}

// AttachedTabs is getAttachedTabs().
func (h *Hub) AttachedTabs() any {
	h.mu.Lock()
	dead := h.evictIfStaleLocked(h.now())
	attached := h.attached
	h.mu.Unlock()
	if dead != nil {
		dead.abort()
	}
	return attached
}

// state is the mirror Node keeps (h.mu held).
func (h *Hub) state() *jsonx.Object {
	o := jsonx.NewObject()
	o.Set("seq", h.seq)
	o.Set("connected", h.cur != nil && h.cur.open())
	o.Set("attachedTabs", h.attached)
	return o
}

// changed bumps the state's sequence and wakes the pusher (h.mu held).
func (h *Hub) changed() {
	h.seq++
	select {
	case h.stateCh <- struct{}{}:
	default:
	}
}

// State is the mirror's current value.
func (h *Hub) State() *jsonx.Object {
	h.mu.Lock()
	dead := h.evictIfStaleLocked(h.now())
	st := h.state()
	h.mu.Unlock()
	if dead != nil {
		dead.abort()
	}
	return st
}

func (h *Hub) heartbeatTickInterval() time.Duration {
	tick := 5 * time.Second
	for _, d := range []time.Duration{h.cfg.HeartbeatInterval, h.cfg.PongTimeout, h.cfg.ProbeTimeout, h.cfg.LivenessTimeout} {
		if d > 0 && d/2 < tick {
			tick = d / 2
		}
	}
	if tick < 5*time.Millisecond {
		tick = 5 * time.Millisecond
	}
	return tick
}

func (h *Hub) heartbeatLoop() {
	ticker := time.NewTicker(h.heartbeatTickInterval())
	defer ticker.Stop()
	for {
		select {
		case <-h.done:
			return
		case <-ticker.C:
			h.checkLiveness()
		}
	}
}

func (h *Hub) checkLiveness() {
	var dead *client
	h.mu.Lock()
	now := h.now()
	dead = h.evictIfStaleLocked(now)
	if dead == nil && h.cur != nil && h.cfg.HeartbeatInterval > 0 {
		c := h.cur
		if c.pingSentAt.IsZero() && now.Sub(c.lastActivity) >= h.cfg.HeartbeatInterval {
			c.pingSentAt = now
			if h.cfg.PongTimeout > 0 {
				c.pingDeadline = now.Add(h.cfg.PongTimeout)
			}
			if !c.send([]byte(`{"type":"ping"}`)) {
				h.evictLocked(c, "Chrome extension disconnected")
				dead = c
			}
		}
	}
	h.mu.Unlock()
	if dead != nil {
		dead.abort()
	}
}

// onClientDead is called from writeLoop when writing a frame fails.
func (h *Hub) onClientDead(c *client) {
	h.disconnect(c)
}

func (h *Hub) pushLoop() {
	for {
		select {
		case <-h.done:
			return
		case <-h.stateCh:
		}
		if h.cfg.PushState == nil {
			continue
		}
		st := h.State()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := h.cfg.PushState(ctx, st); err != nil {
			h.cfg.Logf("[ChromeRelay] state to Node: %v", err)
		}
		cancel()
	}
}

// connect is handleConnection: a newer socket replaces the current one,
// whose requests can no longer be answered.
func (h *Hub) connect(c *client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if prev := h.cur; prev != nil && prev != c {
		h.rejectPending("Chrome extension reconnected")
		prev.closeAfterQueued(websocket.StatusNoStatusRcvd, "")
	}
	now := h.now()
	c.since = now
	c.lastActivity = now
	c.pingSentAt = time.Time{}
	c.pingDeadline = time.Time{}
	h.cur = c
	h.attached = []any{}
	h.changed()
	go h.settled(c)
}

// disconnect is handleDisconnect(ws): a replaced socket's late close
// changes nothing.
func (h *Hub) disconnect(c *client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.evictLocked(c, "Chrome extension disconnected")
}

// pruneAttachedTabLocked removes tabID from the cached attachedTabs list when
// tabs.close succeeds so status never lags behind a closed tab (h.mu held).
func (h *Hub) pruneAttachedTabLocked(tabID any) {
	if isUndef(tabID) || tabID == nil {
		return
	}
	tabs, ok := h.attached.([]any)
	if !ok || len(tabs) == 0 {
		return
	}
	filtered := make([]any, 0, len(tabs))
	removed := false
	for _, t := range tabs {
		if strictEq(t, tabID) {
			removed = true
			continue
		}
		filtered = append(filtered, t)
	}
	if removed {
		h.attached = filtered
		h.changed()
	}
}

// rejectPending fails every request in flight (h.mu held).
func (h *Hub) rejectPending(reason string) {
	for id, p := range h.pending {
		p.timer.Stop()
		p.ch <- reply{err: errors.New(reason)}
		delete(h.pending, id)
	}
}

// message is handleMessage(data, from) for one parsed frame.
func (h *Hub) message(c *client, data any) {
	o, ok := jsonx.AsObject(data)
	if !ok {
		if data == nil {
			h.cfg.Logf("Chrome Relay message error: TypeError: Cannot read properties of null (reading 'id')")
		}
		return // a primitive or an array: no id, no type
	}
	var emit func()
	var pruneRefs any
	h.mu.Lock()
	defer func() {
		h.mu.Unlock()
		if pruneRefs != nil {
			h.refs.delete(pruneRefs)
		}
		if emit != nil {
			emit()
		}
	}()
	if c != h.cur {
		return
	}
	c.lastActivity = h.now()
	c.pingSentAt = time.Time{}
	c.pingDeadline = time.Time{}
	if id, ok := o.Val("id").(string); ok && id != "" {
		if p := h.pending[id]; p != nil {
			delete(h.pending, id)
			p.timer.Stop()
			if e := field(o, "error"); truthy(e) {
				msg, ok := errorMessage(e)
				if !ok {
					// new Error(msg) threw: the promise is left unsettled.
					h.cfg.Logf("Chrome Relay message error: TypeError: %v", errNoPrimitive)
					p.ch <- reply{err: errHung}
					return
				}
				p.ch <- reply{err: errors.New(msg)}
			} else {
				if p.method == "tabs.close" && !isUndef(p.tabID) && p.tabID != nil {
					h.pruneAttachedTabLocked(p.tabID)
					pruneRefs = p.tabID
				}
				p.ch <- reply{result: field(o, "result")}
			}
			return
		}
	}
	typ := o.Val("type")
	if typ == "status" {
		if tabs, ok := o.Val("attachedTabs").([]any); ok {
			h.attached = tabs
			h.changed()
			return
		}
	}
	if typ == "ping" {
		if c.open() {
			c.send([]byte(`{"type":"pong"}`))
		}
		return
	}
	if typ == "pong" {
		return
	}
	if typ == "hello" {
		h.hello(c, o)
		return
	}
	// a page an agent works in came over the app the user is in
	if typ == "front" {
		go h.giveBackFront()
		return
	}
	// cdp_event: to the Go listeners (G198), once the lock is let go.
	if typ == "cdp_event" {
		if method, ok := o.Val("method").(string); ok && method != "" {
			params := field(o, "params")
			tab, hasTab := o.Val("tabId").(float64)
			emit = func() { h.emit(method, params, tab, hasTab) }
		}
	}
}

// Request is sendRequest(method, params): the extension's result
// (undefinedV when it sent none), or its error.
func (h *Hub) Request(method string, params *jsonx.Object) (any, error) {
	return h.request(h.cfg.Timeout, method, params)
}

// request is Request with the time it may take.
func (h *Hub) request(timeout time.Duration, method string, params *jsonx.Object) (any, error) {
	h.mu.Lock()
	dead := h.evictIfStaleLocked(h.now())
	c := h.cur
	if c == nil || !c.open() {
		h.mu.Unlock()
		if dead != nil {
			dead.abort()
		}
		return nil, errors.New("Chrome extension is not connected")
	}
	h.counter++
	prefix := h.idPrefix
	if prefix == "" {
		prefix = "req_"
	}
	id := fmt.Sprintf("%s%d_%d", prefix, h.counter, time.Now().UnixMilli())
	var tabID any
	if method == "tabs.close" && params != nil {
		tabID = field(params, "tabId")
	}
	p := &pendingReq{ch: make(chan reply, 1), method: method, tabID: tabID}
	p.timer = time.AfterFunc(timeout, func() {
		var deadOnTimeout *client
		h.mu.Lock()
		if h.pending[id] == p {
			delete(h.pending, id)
			p.ch <- reply{err: fmt.Errorf("Request timed out after %dms: %s", timeout.Milliseconds(), method)}
			if h.cur == c {
				now := h.now()
				if !c.open() || h.isStaleLocked(c, now) {
					h.evictLocked(c, "Chrome extension connection lost (unresponsive)")
					deadOnTimeout = c
				} else if h.cfg.ProbeTimeout > 0 {
					deadline := now.Add(h.cfg.ProbeTimeout)
					if c.pingSentAt.IsZero() {
						c.pingSentAt = now
						c.pingDeadline = deadline
						if !c.send([]byte(`{"type":"ping"}`)) {
							h.evictLocked(c, "Chrome extension disconnected")
							deadOnTimeout = c
						}
					} else if c.pingDeadline.IsZero() || deadline.Before(c.pingDeadline) {
						c.pingDeadline = deadline
					}
				}
			}
		}
		h.mu.Unlock()
		if deadOnTimeout != nil {
			deadOnTimeout.abort()
		}
	})
	h.pending[id] = p
	if params == nil {
		params = jsonx.NewObject()
	}
	params = h.withSession(c, method, params)
	h.workedLocked(method, params)
	msg := jsonx.NewObject()
	msg.Set("id", id)
	msg.Set("method", method)
	msg.Set("params", params)
	if !c.send(jsonx.Marshal(msg)) {
		delete(h.pending, id)
		p.timer.Stop()
		h.evictLocked(c, "Chrome extension disconnected")
		h.mu.Unlock()
		c.abort()
		return nil, errors.New("Chrome extension is not connected")
	}
	h.mu.Unlock()
	r := <-p.ch
	return r.result, r.err
}

// pendingCount is for tests.
func (h *Hub) pendingCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.pending)
}

// ---- phones ---------------------------------------------------------------

func (h *Hub) addPhone(c *client) {
	h.mu.Lock()
	h.phones[c] = true
	h.mu.Unlock()
}

func (h *Hub) dropPhone(c *client) {
	h.mu.Lock()
	delete(h.phones, c)
	h.mu.Unlock()
}

// ClosePhones closes every phone's relay socket (a paired phone was
// removed: Node closes all of its phone sockets).
func (h *Hub) ClosePhones(code int, reason string) {
	h.mu.Lock()
	list := make([]*client, 0, len(h.phones))
	for c := range h.phones {
		list = append(list, c)
	}
	h.mu.Unlock()
	for _, c := range list {
		c.closeAfterQueued(websocket.StatusCode(code), reason)
	}
	h.evMu.Lock()
	closers := append([]func(int, string){}, h.phoneClosers...)
	h.evMu.Unlock()
	for _, fn := range closers {
		fn(code, reason)
	}
}

// ---- token ----------------------------------------------------------------

// loadToken is loadToken(): a truthy stored token (h.tokenMu held).
func (h *Hub) loadToken(ctx context.Context) {
	if h.cfg.Settings == nil {
		return
	}
	o, err := h.cfg.Settings.Stored(ctx)
	if err != nil || o == nil {
		return
	}
	if v := o.Val(tokenKey); jsonx.Truthy(v) {
		h.token = v
	}
}

// generate is generateToken(): 32 random bytes in hex, saved to settings
// (a failed save is ignored; the token still holds for this run).
func (h *Hub) generate(ctx context.Context) string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	t := hex.EncodeToString(b)
	h.token = t
	if h.cfg.Settings != nil {
		_, _ = h.cfg.Settings.Mutate(ctx, func(o *jsonx.Object) error {
			o.Set(tokenKey, t)
			return nil
		})
	}
	return t
}

// Token is getToken(): loaded, else generated. A stored token that is not a
// string is answered as it is.
func (h *Hub) Token(ctx context.Context) any {
	h.tokenMu.Lock()
	defer h.tokenMu.Unlock()
	if h.token == nil {
		h.loadToken(ctx)
	}
	if h.token == nil {
		h.generate(ctx)
	}
	return h.token
}

// Regenerate is generateToken().
func (h *Hub) Regenerate(ctx context.Context) string {
	h.tokenMu.Lock()
	defer h.tokenMu.Unlock()
	return h.generate(ctx)
}

// Validate is validateToken(token): it loads but never generates.
func (h *Hub) Validate(ctx context.Context, token string) bool {
	h.tokenMu.Lock()
	defer h.tokenMu.Unlock()
	if h.token == nil {
		h.loadToken(ctx)
	}
	if h.token == nil {
		return false
	}
	s, ok := h.token.(string)
	return ok && s == token
}
