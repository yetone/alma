// Package telegrambridge is the Telegram bot's brain in Go: MessageBridge
// (electron/channels/message-bridge.ts) for a bot whose TelegramBot runs in
// Node. It owns the chat → thread mapping, starting and steering turns, the
// slash commands and the model picker, the generation watchdog, the
// /ws/threads socket and every reply (server-go/PLAN.md "Channel-bot brains
// in Go").
//
// Node keeps the TelegramBot (update preprocessing, media download, voice)
// and the pieces that need its process: transcription, TTS, the turn's
// ephemeral context, the reaction and commitment classifiers, media
// replies, the tool callbacks. The brain calls them through
// /__alma_go/telegram-rt {op:'bridge', id, call, args} (node.go).
//
// Ownership is chosen once, at startup: Go sets ALMA_GO_TELEGRAM_BRAIN=1 on
// the Node child unless ALMA_NODE_TELEGRAM=1, and only then does Node's
// MessageBridge hand its messages here (op 'start' registers it).
package telegrambridge

import (
	"context"
	"database/sql"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/chanbind"
	"github.com/yetone/alma/server-go/internal/cloudstt"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/toolgen"
)

// Path is where Node's MessageBridge hands the brain its bot's input
// (X-Alma-Go-Secret):
//
//	{op:'start', id}                                  → {ok}
//	{op:'stop', id}                                   → {ok}
//	{op:'message', id, chatId, userId, text, username, messageId, voiceFileId, imagePaths, topicId}
//	{op:'command', id, chatId, userId, command, args}
//	{op:'callback', id, callbackQueryId, chatId, userId, data, messageId}
//	{op:'voice-sent', id, threadId}                   (the SendVoice tool spoke)
//	{op:'group-history', call, ...}                   → {ok, result} (ledger.go, detect.go, sentiment.go, chatlog.go)
//
// start answers ledger:true when Go keeps the group ledger (ledger.go),
// detect:true when it also keeps the detection queue (detect.go) and
// sentiment:true when it also keeps reactions, emotion and stickers
// (sentiment.go), and chatLog:true when it writes the private chat logs
// (chatlog.go).
const Path = "/__alma_go/telegram-brain"

// EnvBrain is the child env that hands Node's MessageBridge to this brain.
const EnvBrain = "ALMA_GO_TELEGRAM_BRAIN"

// Enabled is the kill switch: ALMA_NODE_TELEGRAM=1 keeps the whole bot —
// brain, Bot API wire and poll — in Node.
func Enabled() bool { return os.Getenv("ALMA_NODE_TELEGRAM") != "1" }

// Config is what the brain needs of the server.
type Config struct {
	DB       func() *sql.DB
	Settings func(ctx context.Context) (*jsonx.Object, error)
	// G405 (bridgeidle): the server still runs the thread's turn; the idle
	// watchdog waits then (nil: it fires).
	Generating func(threadID string) bool
	// STT transcribes voice notes with the cloud speech provider picked
	// in Settings → Speech Input (nil: Node does).
	STT *cloudstt.Service
	// ResolveSystemProxy answers network.proxy type "system" for Telegram media downloads.
	ResolveSystemProxy func(ctx context.Context, target string) (string, error)
	// RT calls Node's /__alma_go/telegram-rt (nodebridge.TelegramRT).
	RT    func(ctx context.Context, body *jsonx.Object) (*jsonx.Object, error)
	WSURL func() string
	Logf  func(format string, args ...any)
	// Gen runs the detection queue's tool-model call (detect.go).
	Gen *toolgen.Service
	// Send is the bot's apiCall(method, body) from Go (sends.go): the
	// parsed answer; ErrSendDefer when Node is to send it. nil: Node's.
	Send func(ctx context.Context, brain, method string, body []byte) (any, error)
	// SendForm is Send with a FormData body (groupsend.go's uploads):
	// ErrSendDefer when Node is to send it. nil: Node's.
	SendForm SendForm
	// DataDir is app.getPath('userData'): the default workspace's path
	// (brainops.go). "": Node's.
	DataDir string
	// PendingRoutes says whether POST /api/reaction/set and the
	// voice-pending op are Go's (the pending callbacks are kept here only
	// then). nil: Node's.
	PendingRoutes func() bool
	// PluginsEmpty says Node's plugin provider registry is empty, and
	// MutateSettings is settings.Service.Mutate: the /model picker is then
	// Go's (picker.go). nil: Node's.
	PluginsEmpty   func() bool
	MutateSettings func(ctx context.Context, fn func(*jsonx.Object) error) error
	// TimeClues (G42) reads the time clues of a user message the brain
	// added (refs.IndexMessageTimeClues); nil leaves those adds to Node.
	TimeClues func(ctx context.Context, messageID string) error

	// G39 (owned.go): BotInGo says Go owns the bot; Poll / StopPoll /
	// Polling drive its getUpdates poll (telegram.Runtime.StartOwned), API
	// is one Bot API call with its parsed answer, and External gets the
	// messages the bot will not answer (the personal agent's inbox).
	BotInGo  bool
	Poll     func(id, token string) error
	StopPoll func(id string)
	Polling  func(id string) bool
	API      func(ctx context.Context, token, method string, body []byte) (any, error)
	External func(ExternalMsg)
	// ResolveGroupBot routes group messages to a joined multi-bot persona.
	ResolveGroupBot func(ctx context.Context, platform, chatID, text string) (botID, model, badge string, ok bool)
	// BoundChannel is the chat's partner binding (chanbind): a bound
	// chat's messages go to the bot's DM thread.
	BoundChannel chanbind.Resolver
	// AccountBot resolves a persistent bot by immutable ID, independently of chat bindings.
	AccountBot func(context.Context, string) (chanbind.Binding, bool)
}

// Service holds the bots Node has handed over, by id.
type Service struct {
	cfg  Config
	mu   sync.Mutex
	bots map[string]*Bot

	*accountHistory // original account, including Node-owned polls
	pend            pending
	own             ownedCtl
}

// Chat IDs and message IDs are local to an account. Keep both the files
// and their pending writes scoped to that same account.
type accountHistory struct {
	dir   string
	logf  func(string, ...any)
	ledMu sync.Mutex
	led   *ledger // state.json, from the first start (ledger.go)

	logs chatLogs  // the private chat logs Go has written (chatlog.go)
	sent sentOrder // "[sent text]" after its reply line (turninput.go)
}

func (s *accountHistory) statePath() string {
	path := statePath()
	if s.dir == "" || path == "" {
		return path
	}
	return filepath.Join(filepath.Dir(path), s.dir, "state.json")
}

// reloadLedger reads state.json again, as each new TelegramBot's
// constructor does (a pending save is written first); false when Node
// keeps the ledger.
func (s *accountHistory) reloadLedger() bool {
	if os.Getenv(EnvNodeLedger) == "1" {
		return false
	}
	s.ledMu.Lock()
	defer s.ledMu.Unlock()
	if s.led != nil {
		s.led.close()
	}
	s.led = newLedger(s.statePath(), s.logf)
	return true
}

// ledger is the group ledger, loaded on first use; nil when Node keeps it.
func (s *accountHistory) ledger() *ledger {
	if os.Getenv(EnvNodeLedger) == "1" {
		return nil
	}
	s.ledMu.Lock()
	defer s.ledMu.Unlock()
	if s.led == nil {
		s.led = newLedger(s.statePath(), s.logf)
	}
	return s.led
}

func New(cfg Config) *Service {
	if cfg.Logf == nil {
		cfg.Logf = log.Printf
	}
	return &Service{cfg: cfg, bots: map[string]*Bot{}, accountHistory: &accountHistory{logf: cfg.Logf}}
}

func (s *Service) bot(id string) *Bot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bots[id]
}

// ServeNode answers Path.
func (s *Service) ServeNode(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	v, err := jsonx.Parse(data)
	body, ok := jsonx.AsObject(v)
	if err != nil || !ok {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	id := str(body.Val("id"))
	op := str(body.Val("op"))
	switch op {
	case "group-history":
		history := s.accountHistory
		if b := s.bot(id); b != nil {
			history = b.accountHistory
		} else if strings.HasPrefix(id, OwnedID+":") {
			http.Error(w, "no such bot", http.StatusGone)
			return
		}
		if str(body.Val("call")) == "chat-log" {
			// The private chat logs (chatlog.go): their own switch, not the ledger's.
			if !chatLogInGo() {
				http.Error(w, `{"error":"the chat logs are in Node"}`, http.StatusConflict)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(jsonx.Marshal(obj("ok", true, "result", history.chatLog(body))))
			return
		}
		l := history.ledger()
		if l == nil {
			http.Error(w, `{"error":"the group ledger is in Node"}`, http.StatusConflict)
			return
		}
		var result any
		switch str(body.Val("call")) {
		case "detect", "clear-skipped":
			// The detection queue (detect.go): per bot, as TelegramBot's.
			if !s.detectInGo() {
				http.Error(w, `{"error":"the detection queue is in Node"}`, http.StatusConflict)
				return
			}
			if b := s.bot(id); b != nil {
				if str(body.Val("call")) == "detect" {
					b.queueDetection(body)
				} else {
					b.clearSkipped(num(body.Val("chatId")))
				}
			}
			result = true
		case "media":
			// Private and directed media (media.go): the downloads before
			// the answer; false hands the message back to Node's branch.
			taken := false
			if b := s.bot(id); b != nil && s.mediaInGo() {
				taken = b.takeMedia(body)
			}
			result = taken
		case "group-media", "detected-media":
			// Group media (groupmedia.go): null/false hands it back to Node.
			var r any
			if str(body.Val("call")) == "detected-media" {
				r = false
			}
			if b := s.bot(id); b != nil && s.groupMediaInGo() {
				if str(body.Val("call")) == "group-media" {
					r = b.groupMedia(body)
				} else {
					r = b.takeDetectedMedia(body)
				}
			}
			result = r
		case "passive", "reaction", "emotion", "sticker":
			// Reactions, emotion and stickers (sentiment.go): per bot, off the
			// request, as Node's fire-and-forget calls.
			if !s.sentimentInGo() {
				http.Error(w, `{"error":"sentiment is in Node"}`, http.StatusConflict)
				return
			}
			if b := s.bot(id); b != nil {
				switch str(body.Val("call")) {
				case "passive":
					go b.passive(body)
				case "reaction":
					go b.reaction(body)
				case "emotion":
					b.queueEmotion(num(body.Val("chatId")))
				case "sticker":
					go b.indexSticker(str(body.Val("setName")))
				}
			}
			result = true
		case "meta", "member", "meta-init", "meta-left", "readme", "topic", "meta-view":
			// The group metadata (groupmeta.go): per bot, as TelegramBot's.
			b := s.bot(id)
			if b == nil || b.groups == nil {
				http.Error(w, `{"error":"the group metadata is in Node"}`, http.StatusConflict)
				return
			}
			result, _ = b.groups.op(body)
		default:
			result = l.op(body)
			if str(body.Val("call")) == "add" {
				if b := s.bot(id); b != nil && b.groups != nil {
					b.groupAdded(body)
				}
			}
			if v, ok := result.(*jsonx.Object); ok && str(body.Val("call")) == "view" && s.detectInGo() {
				skipped := []any{}
				if b := s.bot(id); b != nil {
					skipped = b.skippedView()
				}
				v.Set("skipped", skipped)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(jsonx.Marshal(obj("ok", true, "result", result)))
		return
	case "start":
		led := s.reloadLedger()
		b := newBot(s, id)
		s.mu.Lock()
		old := s.bots[id]
		s.bots[id] = b
		s.mu.Unlock()
		if old != nil {
			old.stop()
		}
		b.start()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(jsonx.Marshal(obj("ok", true, "ledger", led, "detect", led && s.detectInGo(), "sentiment", led && s.sentimentInGo(), "chatLog", chatLogInGo(), "media", led && s.mediaInGo(), "groupMedia", led && s.groupMediaInGo(), "group", led && b.groups != nil)))
		return
	case "stop":
		s.mu.Lock()
		b := s.bots[id]
		delete(s.bots, id)
		s.mu.Unlock()
		if b != nil {
			b.stop()
		}
	case "message", "command", "callback", "voice-sent":
		b := s.bot(id)
		if b == nil {
			http.Error(w, `{"error":"no such bot"}`, http.StatusGone)
			return
		}
		if op == "voice-sent" {
			b.voiceSent(str(body.Val("threadId")))
			break
		}
		// MessageBridge's handlers are fire-and-forget on the TelegramBot
		// side; answer now and run the handler on its own.
		go func() {
			defer func() {
				if p := recover(); p != nil {
					s.cfg.Logf("[TelegramBrain] %s handler panic: %v", op, p)
				}
			}()
			switch op {
			case "message":
				b.handleMessage(inboundMessage{
					chatID:      num(body.Val("chatId")),
					userID:      num(body.Val("userId")),
					text:        str(body.Val("text")),
					username:    str(body.Val("username")),
					messageID:   num(body.Val("messageId")),
					voiceFileID: str(body.Val("voiceFileId")),
					imagePaths:  strList(body.Val("imagePaths")),
					filePaths:   fileAttachmentList(body.Val("filePaths")),
					topicID:     num(body.Val("topicId")),
				})
			case "command":
				b.handleCommand(num(body.Val("chatId")), num(body.Val("userId")), str(body.Val("command")), str(body.Val("args")))
			case "callback":
				b.handleCallbackQuery(str(body.Val("callbackQueryId")), num(body.Val("chatId")), str(body.Val("data")), num(body.Val("messageId")))
			}
		}()
	default:
		http.Error(w, "unknown op", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true}`))
}

// Close stops every bot (server shutdown).
func (s *Service) Close() {
	s.StopOwned()
	s.mu.Lock()
	bots := s.bots
	s.bots = map[string]*Bot{}
	s.mu.Unlock()
	for _, b := range bots {
		b.stop()
	}
	s.closeLedger()
}

func (s *accountHistory) closeLedger() {
	s.ledMu.Lock()
	l := s.led
	s.ledMu.Unlock()
	if l != nil {
		l.close()
	}
}

// --- small JSON helpers ---

func str(v any) string {
	s, _ := v.(string)
	return s
}

// num is a JS number field as int64 (0: absent — Telegram ids are never 0).
func num(v any) int64 {
	f, ok := v.(float64)
	if !ok {
		return 0
	}
	return int64(f)
}

func strList(v any) []string {
	a, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(a))
	for _, e := range a {
		if s, ok := e.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// opt is a JS optional number argument: undefined (null on the wire) for 0.
func opt(n int64) any {
	if n == 0 {
		return nil
	}
	return n
}

func get(v any, keys ...string) any {
	for _, k := range keys {
		o, ok := jsonx.AsObject(v)
		if !ok {
			return nil
		}
		v = o.Val(k)
	}
	return v
}

func obj(kv ...any) *jsonx.Object {
	o := jsonx.NewObject()
	for i := 0; i+1 < len(kv); i += 2 {
		o.Set(kv[i].(string), kv[i+1])
	}
	return o
}

func nowMS() int64 { return time.Now().UnixMilli() }
