package telegrambridge

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// Bot is one MessageBridge whose brain runs here.
type Bot struct {
	*accountHistory
	s      *Service
	id     string
	ctx    context.Context
	cancel context.CancelFunc
	// groups is the group metadata, logs and topics (groupmeta.go); nil
	// when Node keeps them.
	groups *groupMeta

	deliverHook func(inboundMessage) // tests: onMessage's turns, instead of handleMessage
	// own is Go's own bot's state (owned.go); nil for a bot Node handed over.
	own *ownedState

	mu             sync.Mutex
	gens           map[string]*gen     // activeGenerations: threadId → generation
	recentlySent   map[string]bool     // recentlySentThreads (30 s dedup guard when assistantMessageId is empty)
	steered        map[string]int64    // steeredThreads: threadId → steer time (ms)
	lastDelivered  map[string]string   // lastDeliveredAssistantMsgId
	deliveredMsgs  map[string]bool     // threadId\x00messageId keys already delivered
	deliveredOrder []string            // FIFO eviction order for deliveredMsgs
	recentMsgs     map[string]int64    // recentlySentMessages: "chatId:text[:100]" → time (ms)
	staleRetry     map[string]int      // staleIdRetryCount
	modelCache     map[string][]string // modelSelectCache: providerId → model ids

	det   detector   // the group detection queue (detect.go)
	sent  sentiment  // reactions, emotion and stickers (sentiment.go)
	media mediaState // the albums (media.go)

	wsMu   sync.Mutex
	wsOpen bool
	wsOut  chan []byte
}

func newBot(s *Service, id string) *Bot {
	ctx, cancel := context.WithCancel(context.Background())
	var groups *groupMeta
	if groupInGo() {
		groups = newGroupMeta(s.cfg.Logf)
	}
	return &Bot{
		accountHistory: s.accountHistory,
		groups:         groups,
		s:              s, id: id, ctx: ctx, cancel: cancel,
		gens:          map[string]*gen{},
		recentlySent:  map[string]bool{},
		steered:       map[string]int64{},
		lastDelivered: map[string]string{},
		deliveredMsgs: map[string]bool{},
		recentMsgs:    map[string]int64{},
		staleRetry:    map[string]int{},
		modelCache:    map[string][]string{},
		wsOut:         make(chan []byte, 256),
	}
}

func (b *Bot) logf(format string, args ...any) { b.s.cfg.Logf("[TelegramBrain] "+format, args...) }

// start is MessageBridge.start's connectWebSocket (Node starts the bot).
func (b *Bot) start() { go b.wsLoop() }

// stop is MessageBridge.stop: the socket closes and the generations are
// forgotten (their typing loops end with the bot's context).
func (b *Bot) stop() {
	b.cancel()
	b.mu.Lock()
	for _, g := range b.gens {
		g.stopTimers()
	}
	b.gens = map[string]*gen{}
	b.stopDetectionLocked()
	b.stopSentimentLocked()
	b.stopMediaLocked()
	b.mu.Unlock()
}

// laterDelete is setTimeout(() => m.delete(k), d).
func laterDelete[V any](b *Bot, m map[string]V, k string, d time.Duration) {
	time.AfterFunc(d, func() {
		b.mu.Lock()
		delete(m, k)
		b.mu.Unlock()
	})
}

const deliveredCap = 512

func deliveredKey(threadID, messageID string) string {
	return threadID + "\x00" + messageID
}

// isDeliveredLocked reports whether messageID was already delivered on threadID.
// Caller must hold b.mu.
func (b *Bot) isDeliveredLocked(threadID, messageID string) bool {
	if messageID == "" {
		return false
	}
	return b.deliveredMsgs[deliveredKey(threadID, messageID)] || b.lastDelivered[threadID] == messageID
}

// markDeliveredLocked records messageID as delivered on threadID (bounded FIFO).
// Caller must hold b.mu.
func (b *Bot) markDeliveredLocked(threadID, messageID string) {
	if messageID == "" {
		return
	}
	b.lastDelivered[threadID] = messageID
	k := deliveredKey(threadID, messageID)
	if b.deliveredMsgs == nil {
		b.deliveredMsgs = map[string]bool{}
	}
	if b.deliveredMsgs[k] {
		return
	}
	b.deliveredMsgs[k] = true
	b.deliveredOrder = append(b.deliveredOrder, k)
	if len(b.deliveredOrder) > deliveredCap {
		delete(b.deliveredMsgs, b.deliveredOrder[0])
		b.deliveredOrder = b.deliveredOrder[1:]
	}
}

func (b *Bot) markRecentlySent(threadID string) {
	b.recentlySent[threadID] = true
	laterDelete(b, b.recentlySent, threadID, 30*time.Second)
}

// --- /ws/threads ---

var errWSClosed = errors.New("WebSocket is not open")

func (b *Bot) wsIsOpen() bool {
	b.wsMu.Lock()
	defer b.wsMu.Unlock()
	return b.wsOpen
}

// wsSend is ws.send(JSON.stringify({type, data})) on an open socket.
func (b *Bot) wsSend(typ string, data *jsonx.Object) error {
	m := obj("type", typ, "data", data)
	raw := jsonx.Marshal(m)
	b.wsMu.Lock()
	defer b.wsMu.Unlock()
	if !b.wsOpen {
		return errWSClosed
	}
	select {
	case b.wsOut <- raw:
		return nil
	default:
		return errors.New("WebSocket send queue full")
	}
}

// wsLoop is connectWebSocket + scheduleReconnect: on every close the
// running generations are told and dropped, and the socket comes back
// after 3 s while the bot runs.
func (b *Bot) wsLoop() {
	for {
		b.wsConnectOnce()
		if b.ctx.Err() != nil {
			return
		}
		b.cleanupAllGenerations("WebSocket 断连，请重新发送消息。")
		select {
		case <-b.ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

func (b *Bot) wsConnectOnce() {
	url := ""
	if b.s.cfg.WSURL != nil {
		url = b.s.cfg.WSURL()
	}
	if url == "" {
		return
	}
	dctx, dcancel := context.WithTimeout(b.ctx, 10*time.Second)
	conn, _, err := websocket.Dial(dctx, url, nil)
	dcancel()
	if err != nil {
		b.logf("WebSocket error: %v", err)
		return
	}
	conn.SetReadLimit(64 << 20)
	defer conn.CloseNow()
	b.wsMu.Lock()
	if b.ctx.Err() != nil {
		b.wsMu.Unlock()
		return
	}
	b.wsOpen = true
	for len(b.wsOut) > 0 {
		<-b.wsOut
	}
	b.wsMu.Unlock()
	b.logf("WebSocket connected")

	// The writer stops with the reader (gone): it waits for a frame to
	// send, and none comes once wsOpen is false, so waiting on it kept
	// a dropped socket from ever being redialled (Discord: 慕慕珍珍).
	gone := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-b.ctx.Done():
				return
			case <-gone:
				return
			case raw := <-b.wsOut:
				wctx, cancel := context.WithTimeout(b.ctx, 30*time.Second)
				err := conn.Write(wctx, websocket.MessageText, raw)
				cancel()
				if err != nil {
					conn.CloseNow()
					return
				}
			}
		}
	}()
	for {
		_, data, err := conn.Read(b.ctx)
		if err != nil {
			break
		}
		v, err := jsonx.Parse(data)
		if err != nil {
			b.logf("WS parse error: %v", err)
			continue
		}
		b.handleWsMessage(v)
	}
	b.wsMu.Lock()
	b.wsOpen = false
	b.wsMu.Unlock()
	close(gone)
	conn.CloseNow()
	<-done
	b.logf("WebSocket disconnected")
}
