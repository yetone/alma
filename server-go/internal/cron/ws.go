package cron

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// wsClient is CronService's /ws/threads socket: it sends generate_response
// and stop_generation and reads generation events. On close it reconnects
// after wsRetryDelay (until the service stops), or at once when a run asks
// for the socket (wsConnect).
type wsClient struct {
	s      *Service
	ctx    context.Context
	cancel context.CancelFunc

	mu    sync.Mutex
	conn  *websocket.Conn
	open  bool
	out   chan wsFrame
	kick  chan struct{} // a run waits for the socket: redial now
	retry time.Duration
}

// wsRetryDelay is the wait before redialling a dropped socket
// (Service.wsRetry overrides it).
const wsRetryDelay = 5 * time.Second

// wsEnsureWait bounds wsConnect's wait for a socket that is down
// (WS_ENSURE_TIMEOUT_MS): it reconnects first, as Node's ensureWebSocket.
var wsEnsureWait = 10 * time.Second

// connectWS is connectWebSocket (called holding the loop).
func (s *Service) connectWS() {
	if s.ws != nil {
		s.ws.close()
	}
	ctx, cancel := context.WithCancel(context.Background())
	retry := s.wsRetry
	if retry <= 0 {
		retry = wsRetryDelay
	}
	c := &wsClient{s: s, ctx: ctx, cancel: cancel, out: make(chan wsFrame, 256), kick: make(chan struct{}, 1), retry: retry}
	s.ws = c
	go c.loop()
}

// wsOpen is `ws?.readyState === OPEN`. A socket a self-started scheduler
// still holds (G22) is let go here, by the first check of a run that needs
// it: the dial wakes Node.
func (s *Service) wsOpen() bool {
	if s.wsHold() != nil {
		log.Printf("[CronService] a run needs the backend: connecting /ws/threads")
		s.releaseWS()
	}
	return s.wsOpenNow()
}

// wsConnect is wsOpen for a run that sends at once (an isolated job), and
// Node's ensureWebSocket: a socket it just let go gets up to wsWakeWait to
// connect, and one that is down is redialled at once and gets up to
// wsEnsureWait, the loop given up meanwhile.
func (s *Service) wsConnect(t *task) bool {
	c := s.ws
	if c == nil {
		return s.wsOpen()
	}
	wait := wsEnsureWait
	if s.wsHold() != nil {
		wait = wsWakeWait
	}
	if s.wsOpen() {
		return true
	}
	select {
	case c.kick <- struct{}{}:
	default:
	}
	t.await(func() {
		for end := time.Now().Add(wait); time.Now().Before(end) && c.ctx.Err() == nil; time.Sleep(100 * time.Millisecond) {
			c.mu.Lock()
			open := c.open
			c.mu.Unlock()
			if open {
				return
			}
		}
	})
	return s.wsOpenNow()
}

// wsWakeWait bounds wsConnect's wait for a released socket.
var wsWakeWait = 60 * time.Second

func (s *Service) wsOpenNow() bool {
	if s.ws == nil {
		return false
	}
	s.ws.mu.Lock()
	defer s.ws.mu.Unlock()
	return s.ws.open
}

const disconnectedBeforeWrite = "WebSocket disconnected before write"

// Each attempt has its own activeGen with immutable runID and attemptID.
// Pointer identity also fences off a later retry of the same run.
// Stop frames have no owner.
type wsFrame struct {
	body         []byte
	gen          *activeGen
	writeStarted bool
}

func (s *Service) wsSend(typ string, data any, gen *activeGen) error {
	c := s.ws
	if c == nil {
		return errors.New("WebSocket not connected")
	}
	m := jsonx.NewObject()
	m.Set("type", typ)
	m.Set("data", data)
	f := wsFrame{body: jsonx.Marshal(m), gen: gen}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.open {
		return errors.New("WebSocket not connected")
	}
	select {
	case c.out <- f:
		return nil
	default:
		return errors.New("WebSocket send queue full")
	}
}

// The service loop owns attempts. Never hold the socket lock while
// acquiring it: dispatch takes the locks in the opposite order.
func (c *wsClient) prepareWrite(f *wsFrame) bool {
	if f.writeStarted {
		return false
	}
	s := c.s
	s.run(func(t *task) {
		if s.ws != c {
			return
		}
		if g := f.gen; g != nil {
			if s.active[mapKey(g.jobID)] != g || g.settling {
				return
			}
			if !s.wsOpenNow() {
				s.failUnwritten(t, *f, disconnectedBeforeWrite)
				return
			}
			if err := s.setRunThread(g, false); err != nil {
				s.failUnwritten(t, *f, err.Error())
				return
			}
		}
		// The reader may have closed the socket during persistence.
		if !s.wsOpenNow() {
			s.failUnwritten(t, *f, disconnectedBeforeWrite)
			return
		}
		f.writeStarted = true
	})
	return f.writeStarted
}

func (s *Service) failUnwritten(t *task, f wsFrame, reason string) {
	g := f.gen
	if g == nil || f.writeStarted || g.settling {
		return
	}
	k := mapKey(g.jobID)
	if s.active[k] != g {
		return
	}
	delete(s.active, k)
	delete(s.consumed, k)
	s.failRun(t, g.jobID, reason, g.runID, "")
}

// Called after the writer exits with admission closed. Settle now even
// if redial never succeeds. A started write stays with the normal tagged
// event handler and watchdog (which checks is_generating), never replay it.
func (c *wsClient) drainUnwritten() {
	c.s.run(func(t *task) {
		if c.s.ws != c {
			return
		}
		for len(c.out) > 0 {
			c.s.failUnwritten(t, <-c.out, disconnectedBeforeWrite)
		}
	})
}

func (c *wsClient) close() {
	c.cancel()
	c.mu.Lock()
	c.open = false
	c.mu.Unlock()
}

func (c *wsClient) loop() {
	if h := c.s.wsHold(); h != nil {
		select {
		case <-c.ctx.Done():
			return
		case <-h:
		}
	}
	for {
		c.connectOnce()
		if c.ctx.Err() != nil {
			return
		}
		select {
		case <-c.ctx.Done():
			return
		case <-c.kick:
		case <-time.After(c.retry):
		}
	}
}

func (c *wsClient) connectOnce() {
	url := ""
	if c.s.WSURL != nil {
		url = c.s.WSURL()
	}
	if url == "" {
		return
	}
	dctx, dcancel := context.WithTimeout(c.ctx, 10*time.Second)
	conn, _, err := websocket.Dial(dctx, url, nil)
	dcancel()
	if err != nil {
		return
	}
	conn.SetReadLimit(64 << 20)
	defer conn.CloseNow()
	c.mu.Lock()
	if c.ctx.Err() != nil {
		c.mu.Unlock()
		return
	}
	c.conn = conn
	c.open = true
	c.mu.Unlock()
	log.Printf("[CronService] WebSocket connected")

	// The writer stops with the reader (gone): it sat waiting for a frame
	// to send, which never comes once open is false, and the loop waited
	// on it for good, so a socket the server dropped (the threads bridge
	// lost under load) was never redialled and every isolated run failed
	// with "WebSocket not connected" until a restart.
	gone := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-c.ctx.Done():
				return
			case <-gone:
				return
			case f := <-c.out:
				if !c.prepareWrite(&f) {
					continue
				}
				wctx, cancel := context.WithTimeout(c.ctx, 30*time.Second)
				err := conn.Write(wctx, websocket.MessageText, f.body)
				cancel()
				if err != nil {
					conn.CloseNow()
					return
				}
			}
		}
	}()
	for {
		_, data, err := conn.Read(c.ctx)
		if err != nil {
			break
		}
		msg, err := jsonx.Parse(data)
		if err != nil {
			continue
		}
		o, ok := jsonx.AsObject(msg)
		if !ok {
			continue
		}
		c.s.run(func(t *task) {
			if c.s.ws != c {
				return
			}
			c.s.handleWsMessage(t, o)
		})
	}
	c.mu.Lock()
	c.open = false
	c.mu.Unlock()
	close(gone)
	conn.CloseNow()
	<-done
	c.drainUnwritten()
	if c.ctx.Err() == nil {
		log.Printf("[CronService] WebSocket closed — reconnecting")
	}
}
