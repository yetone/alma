package qq

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/chanbind"
	"github.com/yetone/alma/server-go/internal/chanops"
	"github.com/yetone/alma/server-go/internal/cloudstt"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

const (
	turnMax         = 60 * time.Minute
	passiveWindow   = 285 * time.Second // 5m QQ passive reply window minus 15s safety margin
	blockedMax      = 10
	maxSeenMessages = 500
)

var errNoDB = errors.New("qq: database not open")

// Config wires the QQ channel into Alma's server-go.
type Config struct {
	DB           func() *sql.DB
	Settings     func(context.Context) (*jsonx.Object, error)
	Generating   func(threadID string) bool // s.Threads.Busy for watchdog coordination
	BoundChannel chanbind.Resolver          // optional Bot DM binding resolver
	STT          *cloudstt.Service          // optional cloud speech-to-text for SILK voice
	DataDir      string
	Version      string              // Alma server version for the User-Agent ("" -> "dev")
	WSURL        func() string       // ws://127.0.0.1:<port>/ws/threads
	HTTP         func() *http.Client // Alma proxy-aware HTTP client
	Logf         func(string, ...any)
	Now          func() time.Time

	// Testability / override hooks (empty/nil uses production defaults).
	APIBase        string
	TokenBaseURL   string
	QRBaseURL      string
	QRPollInterval time.Duration
	Transport      func(api OpenAPIClient, tokens TokenProvider, store SessionStore) EventTransport
	Transcriber    AudioTranscriber
}

// Service owns the QQ channel's lifecycle (Boot / Restart / Close / SettingsWritten)
// and exposes HTTP status, credential test, QR login, chatsend, and CronSend.
type Service struct {
	cfg     Config
	life    sync.Mutex
	mu      sync.Mutex
	b       *bridge
	blocked []*jsonx.Object
	qr      qrState
}

// New creates a QQ Service; nothing connects until Boot is called.
func New(cfg Config) *Service {
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	if cfg.HTTP == nil {
		cfg.HTTP = func() *http.Client { return http.DefaultClient }
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Service{cfg: cfg}
}

// Boot starts the QQ bot if settings.qq is enabled with AppID and AppSecret.
func (s *Service) Boot() {
	s.life.Lock()
	defer s.life.Unlock()
	s.startLocked()
}

// Restart stops any running bot and re-reads settings.qq.
func (s *Service) Restart() {
	s.life.Lock()
	defer s.life.Unlock()
	s.stopLocked()
	s.startLocked()
}

// Close gracefully stops the running QQ bot and all its goroutines.
func (s *Service) Close() {
	s.qr.reset()
	s.life.Lock()
	defer s.life.Unlock()
	s.stopLocked()
}

// userAgent is the QQ channel's platform identifier sent on every outbound
// request: "alma-qq/<version> (Go/<goVersion>)".
func (s *Service) userAgent() string {
	v := ""
	if s != nil {
		v = strings.TrimSpace(s.cfg.Version)
	}
	if v == "" {
		v = "dev"
	}
	return "alma-qq/" + v + " (Go/" + runtime.Version() + ")"
}

func (s *Service) httpClient() *http.Client {
	if s.cfg.HTTP != nil {
		if c := s.cfg.HTTP(); c != nil {
			return c
		}
	}
	return http.DefaultClient
}

// SettingsWritten restarts the QQ bot only when the settings.qq section changed.
func (s *Service) SettingsWritten(previous, current *jsonx.Object) {
	if current == nil {
		return
	}
	var prev any
	if previous != nil {
		prev = previous.Val("qq")
	}
	if jsonx.MarshalString(prev) != jsonx.MarshalString(current.Val("qq")) {
		go s.Restart()
	}
}

// Status returns the JSON payload for GET /api/qq/status.
func (s *Service) Status() *jsonx.Object {
	var b *bridge
	if s != nil {
		s.mu.Lock()
		b = s.b
		s.mu.Unlock()
	}
	var st *jsonx.Object
	if b == nil {
		st = obj("running", false, "connected", false, "startedAt", nil, "lastEventTime", nil, "lastError", nil)
	} else {
		st = b.status()
	}
	st.Set("blocked", s.blockedList())
	return st
}

// Test verifies an AppID + AppSecret pair by fetching a token and /gateway URL.
func (s *Service) Test(ctx context.Context, appID, appSecret string) error {
	appID = strings.TrimSpace(appID)
	appSecret = strings.TrimSpace(appSecret)
	if appID == "" || appSecret == "" {
		return errors.New("App ID and App Secret are required")
	}
	tokens := NewTokenManager(appID, appSecret, s.cfg.HTTP(), s.cfg.TokenBaseURL, s.cfg.Now)
	tokens.UserAgent = s.userAgent()
	client := NewClient(tokens, s.cfg.HTTP(), s.cfg.APIBase, nil, s.cfg.Now, s.cfg.Logf)
	client.UserAgent = s.userAgent()
	_, err := client.GatewayURL(ctx)
	return err
}

// TargetFor resolves a canonical chatId ("c2c:<id>" or "group:<id>") to a proactive ReplyTarget.
func (s *Service) TargetFor(chatID string) ReplyTarget {
	scope, id := parseChatID(chatID)
	return ReplyTarget{Scope: scope, TargetID: id}
}

func (s *Service) runningAPI() OpenAPIClient {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.b == nil {
		return nil
	}
	return s.b.api
}

func (s *Service) settings(ctx context.Context) *jsonx.Object {
	if s == nil || s.cfg.Settings == nil {
		return nil
	}
	st, _ := s.cfg.Settings(ctx)
	return st
}

func (s *Service) startLocked() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	st := s.settings(ctx)
	cancel()
	set := ReadSettings(st)
	if !set.Enabled || set.AppID == "" || set.AppSecret == "" {
		return
	}
	b := newBridge(s, set)
	s.mu.Lock()
	s.b = b
	s.mu.Unlock()
	go b.start()
}

func (s *Service) stopLocked() {
	s.mu.Lock()
	b := s.b
	s.b = nil
	s.mu.Unlock()
	if b != nil {
		b.stop()
	}
}

func (s *Service) noteBlocked(kind, id, preview string, at int64) {
	if id == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := []*jsonx.Object{obj("kind", kind, "id", id, "preview", preview, "at", float64(at))}
	for _, b := range s.blocked {
		if b.Val("kind") == kind && b.Val("id") == id {
			continue
		}
		next = append(next, b)
	}
	if len(next) > blockedMax {
		next = next[:blockedMax]
	}
	s.blocked = next
}

func (s *Service) blockedList() []any {
	if s == nil {
		return []any{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]any, 0, len(s.blocked))
	for _, b := range s.blocked {
		out = append(out, b)
	}
	return out
}

type pendingTurn struct {
	threadID    string
	chatID      string
	target      ReplyTarget
	inboundAt   time.Time
	startedAt   time.Time
	stream      StreamWriter
	acc         replyAccumulator
	passiveOver bool
}

// bridge is one running QQ bot instance.
type bridge struct {
	s           *Service
	set         Settings
	tokens      TokenProvider
	api         OpenAPIClient
	transport   EventTransport
	refs        RefStore
	transcriber AudioTranscriber
	delivered   *DeliveredTracker

	ctx    context.Context
	cancel context.CancelFunc
	inbox  chan *InboundMessage

	mu        sync.Mutex
	running   bool
	connected bool
	startedAt int64
	lastEvent int64
	lastError string
	pending   map[string]*pendingTurn
	seen      map[string]bool
	seenOrder []string

	wsMu   sync.Mutex
	wsOpen bool
	wsOut  chan []byte
}

func newBridge(s *Service, set Settings) *bridge {
	ctx, cancel := context.WithCancel(context.Background())
	hc := s.cfg.HTTP()
	tokens := NewTokenManager(set.AppID, set.AppSecret, hc, s.cfg.TokenBaseURL, s.cfg.Now)
	tokens.UserAgent = s.userAgent()
	api := NewClient(tokens, hc, s.cfg.APIBase, NewMemoryUploadCache(256), s.cfg.Now, s.cfg.Logf)
	api.UserAgent = s.userAgent()

	stateDir := filepath.Join(s.cfg.DataDir, "qq-state")
	sessionStore := &FileSessionStore{Path: filepath.Join(stateDir, "session.json")}
	var transport EventTransport
	if s.cfg.Transport != nil {
		transport = s.cfg.Transport(api, tokens, sessionStore)
	} else {
		transport = &GatewayTransport{
			API:       api,
			Tokens:    tokens,
			HTTP:      hc,
			Session:   sessionStore,
			Intents:   DefaultIntents,
			UserAgent: s.userAgent(),
			Logf:      s.cfg.Logf,
		}
	}

	transcriber := s.cfg.Transcriber
	if transcriber == nil && s.cfg.STT != nil {
		transcriber = &SILKTranscriber{STT: s.cfg.STT, Logf: s.cfg.Logf}
	}

	return &bridge{
		s:           s,
		set:         set,
		tokens:      tokens,
		api:         api,
		transport:   transport,
		refs:        NewFileRefStore(filepath.Join(stateDir, "refs.json"), 1000),
		transcriber: transcriber,
		delivered:   NewDeliveredTracker(512),
		ctx:         ctx,
		cancel:      cancel,
		inbox:       make(chan *InboundMessage, 64),
		pending:     make(map[string]*pendingTurn),
		seen:        make(map[string]bool),
		wsOut:       make(chan []byte, 64),
	}
}

func (b *bridge) db() (*sql.DB, error) {
	if b.s.cfg.DB == nil {
		return nil, errNoDB
	}
	if db := b.s.cfg.DB(); db != nil {
		return db, nil
	}
	return nil, errNoDB
}

func (b *bridge) start() {
	b.mu.Lock()
	if b.ctx.Err() != nil {
		b.mu.Unlock()
		return
	}
	b.running = true
	b.startedAt = b.s.cfg.Now().UnixMilli()
	b.mu.Unlock()

	if tm, ok := b.tokens.(*TokenManager); ok {
		go tm.StartBackgroundRefresh(b.ctx)
	}
	go b.wsLoop()
	go b.inboxLoop()

	err := b.transport.Run(b.ctx, EventHandler{
		OnState: func(connected bool, err error) {
			b.mu.Lock()
			b.connected = connected
			if err != nil {
				b.lastError = err.Error()
			} else if connected {
				b.lastError = ""
			}
			b.mu.Unlock()
		},
		OnMessage: func(m *InboundMessage) {
			select {
			case b.inbox <- m:
			case <-b.ctx.Done():
			}
		},
		OnInteraction: func(ev *InteractionEvent) {
			go b.handleInteraction(b.ctx, ev)
		},
	})
	if err != nil && b.ctx.Err() == nil {
		b.mu.Lock()
		b.connected = false
		b.lastError = err.Error()
		b.mu.Unlock()
		b.s.cfg.Logf("[QQ] transport stopped: %v", err)
	}
}

func (b *bridge) stop() {
	b.mu.Lock()
	b.running = false
	b.connected = false
	for _, t := range b.pending {
		if t.stream != nil {
			t.stream.Cancel()
		}
	}
	b.pending = make(map[string]*pendingTurn)
	b.mu.Unlock()
	b.cancel()
}

func (b *bridge) inboxLoop() {
	for {
		select {
		case <-b.ctx.Done():
			return
		case m := <-b.inbox:
			if err := b.handleMessage(m); err != nil && b.ctx.Err() == nil {
				b.s.cfg.Logf("[QQ] message failed: %v", err)
				b.replyText(b.ctx, m.ReplyTarget, "⚠️ "+summarizeError(err.Error(), 240))
			}
		}
	}
}

func (b *bridge) firstSeen(id string) bool {
	if id == "" {
		return true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.seen[id] {
		return false
	}
	b.seen[id] = true
	b.seenOrder = append(b.seenOrder, id)
	if len(b.seenOrder) > maxSeenMessages {
		delete(b.seen, b.seenOrder[0])
		b.seenOrder = b.seenOrder[1:]
	}
	return true
}

func (b *bridge) allowed(m *InboundMessage) bool {
	if !b.set.AllowlistOnly {
		return true
	}
	if m.Scope == ScopeGroup {
		return slices.Contains(b.set.AllowedChatIDs, m.GroupOpenID)
	}
	return slices.Contains(b.set.AllowedUserIDs, m.SenderID)
}

func (b *bridge) handleMessage(m *InboundMessage) error {
	if m == nil || !b.firstSeen(m.MessageID) {
		return nil
	}
	nowMS := b.s.cfg.Now().UnixMilli()
	b.mu.Lock()
	b.lastEvent = nowMS
	b.mu.Unlock()

	if !b.allowed(m) {
		kind, id := "user", m.SenderID
		if m.Scope == ScopeGroup {
			kind, id = "group", m.GroupOpenID
		}
		preview := m.Content
		if preview == "" && len(m.Attachments) > 0 {
			preview = "[attachment]"
		}
		b.s.noteBlocked(kind, id, cutRunes(preview, 60), nowMS)
		return nil
	}

	// Index inbound message for future quote resolution.
	if m.MsgIdx != "" && b.refs != nil {
		b.refs.Record(m.MsgIdx, RefEntry{
			Sender:    firstNonEmpty(m.SenderName, m.SenderID),
			Text:      cutRunes(m.Content, 300),
			Timestamp: nowMS,
		})
	}

	text := strings.TrimSpace(m.Content)
	opCtx, opCancel := context.WithTimeout(b.ctx, 15*time.Second)
	handled, err := b.handleCommand(opCtx, m, text)
	opCancel()
	if handled || err != nil {
		return err
	}

	// Prepend quoted message context when ref_msg_idx resolves.
	if m.RefMsgIdx != "" && b.refs != nil {
		if ref, ok := b.refs.Resolve(m.RefMsgIdx); ok && ref.Text != "" {
			text = fmt.Sprintf("[Replying to %s: %s]\n\n%s", ref.Sender, ref.Text, text)
		}
	}

	// Download attachments: images -> base64 parts, voice -> STT, files -> local path note.
	var images []string
	var notes []string
	for i, att := range m.Attachments {
		if att.URL == "" {
			continue
		}
		name := att.Filename
		if name == "" {
			name = fmt.Sprintf("att-%d", i+1)
		}
		dir := filepath.Join(b.s.cfg.DataDir, "qq-media", sanitizeFileName(m.MessageID))
		dctx, dcancel := context.WithTimeout(b.ctx, 2*time.Minute)
		localPath, derr := b.api.Download(dctx, att.URL, dir, name)
		dcancel()
		if derr != nil {
			b.s.cfg.Logf("[QQ] download attachment failed: %v", derr)
			notes = append(notes, "[The user sent an attachment that could not be downloaded]")
			continue
		}
		ct := strings.ToLower(att.ContentType)
		switch {
		case strings.HasPrefix(ct, "image/") || isImagePath(localPath):
			images = append(images, localPath)
		case strings.Contains(ct, "voice") || strings.Contains(ct, "audio") || strings.Contains(ct, "silk") || strings.HasSuffix(strings.ToLower(localPath), ".silk"):
			if b.transcriber != nil {
				tctx, tcancel := context.WithTimeout(b.ctx, 30*time.Second)
				transcript, terr := b.transcriber.Transcribe(tctx, localPath)
				tcancel()
				if terr == nil && transcript != "" {
					notes = append(notes, "[Voice transcript: "+transcript+"]")
					continue
				}
			}
			notes = append(notes, "[The user sent a voice message: "+localPath+"]")
		default:
			notes = append(notes, "[The user sent a file: "+localPath+"]")
		}
	}
	if len(notes) > 0 {
		text = strings.TrimSpace(text + "\n\n" + strings.Join(notes, "\n"))
	}
	if text == "" && len(images) == 0 {
		return nil
	}
	if text == "" {
		text = "[image]"
	}
	if m.Scope == ScopeGroup {
		who := firstNonEmpty(m.SenderName, m.SenderID)
		if who != "" {
			text = "[" + who + "]: " + text
		}
	}

	return b.dispatchTurn(m, text, images)
}

func (b *bridge) dispatchTurn(m *InboundMessage, text string, images []string) error {
	ctx, cancel := context.WithTimeout(b.ctx, 15*time.Second)
	defer cancel()

	st := b.s.settings(ctx)
	var own any
	if b.set.DefaultModel != "" {
		own = b.set.DefaultModel
	}
	defaultModel := firstTruthy(own, sub(st, "chat").Val("defaultModel"))

	chatID := m.ReplyTarget.ChatID()
	var workspaceID any
	if db, err := b.db(); err == nil {
		if id, err := chanops.Workspace(ctx, db, st, b.s.cfg.DataDir, Platform, chatID); err == nil && id != "" {
			workspaceID = id
		}
	}

	title := "QQ · " + firstNonEmpty(m.SenderName, m.ReplyTarget.TargetID)
	threadID, boundModel, err := b.resolveThread(ctx, chatID, m.SenderID, title, defaultModel, workspaceID)
	if err != nil {
		return err
	}
	model := firstTruthy(boundModel, own, b.threadModel(ctx, threadID), defaultModel)
	if !jsonx.Truthy(model) {
		b.replyText(ctx, m.ReplyTarget, "⚠️ 未配置默认模型，请在 Alma 设置中选择模型。")
		return nil
	}

	if !b.wsIsOpen() {
		b.waitForSocket()
	}
	if !b.wsIsOpen() {
		return errors.New("Alma connection not available")
	}

	parts := []any{obj("type", "text", "text", text)}
	for _, p := range images {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		mime := http.DetectContentType(raw)
		if !strings.HasPrefix(mime, "image/") {
			mime = "image/png"
		}
		parts = append(parts, obj("type", "file", "url", "data:"+mime+";base64,"+base64.StdEncoding.EncodeToString(raw), "mediaType", mime))
	}
	userMessage := obj("role", "user", "parts", parts)

	b.mu.Lock()
	if b.pending[threadID] != nil {
		b.mu.Unlock()
		return b.wsSend("steer_generation", obj(
			"threadId", threadID,
			"model", model,
			"userMessage", userMessage,
			"source", Platform,
		))
	}

	var sw StreamWriter
	if m.Scope == ScopeC2C && b.set.StreamingEnabled && m.ReplyTarget.MsgID != "" {
		sw = NewStreamSession(b.api, m.ReplyTarget.TargetID, m.ReplyTarget.MsgID, time.Duration(b.set.StreamThrottleMS)*time.Millisecond, b.s.cfg.Logf)
	}
	b.pending[threadID] = &pendingTurn{
		threadID:  threadID,
		chatID:    chatID,
		target:    m.ReplyTarget,
		inboundAt: b.s.cfg.Now(),
		startedAt: b.s.cfg.Now(),
		stream:    sw,
	}
	b.mu.Unlock()

	if m.Scope == ScopeC2C {
		go func() {
			tctx, tcancel := context.WithTimeout(b.ctx, 5*time.Second)
			defer tcancel()
			_ = b.api.SendTyping(tctx, m.ReplyTarget, 30)
		}()
	}

	return b.wsSend("generate_response", obj(
		"threadId", threadID,
		"model", model,
		"userMessage", userMessage,
		"ephemeralContext", Ephemeral(chatID, m.Scope == ScopeGroup),
		"source", Platform,
	))
}

func (b *bridge) finishTurn(pt *pendingTurn, assistantMessageID string) {
	if !b.delivered.Mark(pt.threadID, assistantMessageID) {
		return
	}
	ctx, cancel := context.WithTimeout(b.ctx, 2*time.Minute)
	defer cancel()

	text := strings.TrimSpace(pt.acc.text)
	if text == "" {
		if db, err := b.db(); err == nil {
			if msg, err := chanops.AssistantMessage(ctx, db, pt.threadID, assistantMessageID); err == nil && msg != nil {
				text = strings.TrimSpace(extractMessageText(msg))
			}
		}
	}

	target := pt.target
	if pt.passiveOver || b.s.cfg.Now().Sub(pt.inboundAt) > passiveWindow {
		target.MsgID = ""
		target.EventID = ""
	}

	if pt.stream != nil && !pt.passiveOver && target.MsgID != "" && text != "" {
		pt.stream.Update(text)
		if err := pt.stream.Complete(ctx); err != nil {
			b.s.cfg.Logf("[QQ] stream complete failed, falling back to plain send: %v", err)
			b.sendReplyChunks(ctx, target, text)
		}
	} else if text != "" {
		b.sendReplyChunks(ctx, target, text)
	}

	// Auto-deliver files referenced by tool results.
	if db, err := b.db(); err == nil {
		if files, err := chanops.ToolResultFilesFor(ctx, db, pt.threadID, assistantMessageID, nil); err == nil {
			for _, fp := range files {
				b.sendLocalFile(ctx, target, fp)
			}
		}
	}
}

func (b *bridge) sendReplyChunks(ctx context.Context, target ReplyTarget, text string) {
	chunks := splitChunks(text, 2000)
	for _, chunk := range chunks {
		b.replyText(ctx, target, chunk)
	}
}

func (b *bridge) replyText(ctx context.Context, target ReplyTarget, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	resp, err := b.api.SendMessage(ctx, SendOptions{
		Target:   target,
		Content:  text,
		Markdown: true,
	})
	if err != nil && (target.MsgID != "" || target.EventID != "") {
		// Passive window may have expired; retry once as proactive message.
		proactive := ReplyTarget{Scope: target.Scope, TargetID: target.TargetID}
		resp, err = b.api.SendMessage(ctx, SendOptions{
			Target:   proactive,
			Content:  text,
			Markdown: true,
		})
	}
	if err != nil {
		b.s.cfg.Logf("[QQ] sendText failed: %v", err)
		return
	}
	if resp != nil && resp.ExtInfo.RefIdx != "" && b.refs != nil {
		b.refs.Record(resp.ExtInfo.RefIdx, RefEntry{
			Sender:    "Alma",
			Text:      cutRunes(text, 300),
			Timestamp: b.s.cfg.Now().UnixMilli(),
		})
	}
}

func (b *bridge) sendLocalFile(ctx context.Context, target ReplyTarget, localPath string) {
	ft := MediaFile
	if isImagePath(localPath) {
		ft = MediaImage
	}
	up, err := b.api.UploadMedia(ctx, target, ft, localPath)
	if err != nil {
		if errors.Is(err, ErrUploadDailyLimitExceeded) {
			b.replyText(ctx, target, "⚠️ 今日 QQ 大文件上传额度已达上限，文件已保存至本机："+localPath)
			return
		}
		b.s.cfg.Logf("[QQ] upload tool file %s failed: %v", localPath, err)
		return
	}
	if _, err := b.api.SendMessage(ctx, SendOptions{
		Target:   target,
		MsgType:  MsgTypeMedia,
		FileInfo: up.FileInfo,
	}); err != nil {
		b.s.cfg.Logf("[QQ] send media %s failed: %v", localPath, err)
	}
}

// Ephemeral builds the system context note telling the model how QQ replies work.
func Ephemeral(chatID string, group bool) string {
	e := "[System: The user is chatting via QQ, chatId: " + chatID
	if group {
		e += ", a group chat; each message starts with who said it, and you only see messages that @-mention you"
	} else {
		e += ", a one-to-one (C2C) chat"
	}
	e += ". Your text reply is sent back automatically as QQ Markdown."
	return e + " Any absolute path of an existing image or document in your tool results is uploaded and sent as an attachment." +
		" To send something to this chat at another time, use `alma send text --platform qq --chat " + chatID + " \"<text>\"` or `alma send photo|file --chat " + chatID + " <path>`." +
		" Keep replies concise — this is chat. ALWAYS reply in the language the user writes in.]"
}

func (b *bridge) status() *jsonx.Object {
	b.mu.Lock()
	defer b.mu.Unlock()
	ms := func(v int64) any {
		if v == 0 {
			return nil
		}
		return float64(v)
	}
	var le any
	if b.lastError != "" {
		le = b.lastError
	}
	return obj(
		"running", b.running,
		"connected", b.running && b.connected,
		"startedAt", ms(b.startedAt),
		"lastEventTime", ms(b.lastEvent),
		"lastError", le,
	)
}

func obj(kv ...any) *jsonx.Object {
	o := jsonx.NewObject()
	for i := 0; i+1 < len(kv); i += 2 {
		o.Set(kv[i].(string), kv[i+1])
	}
	return o
}

func firstTruthy(vs ...any) any {
	for _, v := range vs {
		if jsonx.Truthy(v) {
			return v
		}
	}
	return nil
}

func cutRunes(s string, maxLen int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxLen {
		return string(r)
	}
	return string(r[:maxLen]) + "…"
}
