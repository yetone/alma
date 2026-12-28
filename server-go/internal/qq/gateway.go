package qq

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// QQ Gateway opcodes.
const (
	OpDispatch       = 0
	OpHeartbeat      = 1
	OpIdentify       = 2
	OpResume         = 6
	OpReconnect      = 7
	OpInvalidSession = 9
	OpHello          = 10
	OpHeartbeatAck   = 11
)

// QQ Gateway close codes.
const (
	CloseNormal              = 1000
	CloseAuthFailed          = 4004
	CloseInvalidSession      = 4006
	CloseSeqOutOfRange       = 4007
	CloseRateLimited         = 4008
	CloseSessionTimeout      = 4009
	CloseServerErrorStart    = 4900
	CloseServerErrorEnd      = 4913
	CloseInsufficientIntents = 4914
	CloseDisallowedIntents   = 4915
)

// QQ Gateway intent bits.
const (
	IntentGroupAndC2C = 1 << 25
	IntentInteraction = 1 << 26
	DefaultIntents    = IntentGroupAndC2C | IntentInteraction
)

var defaultReconnectDelays = []time.Duration{
	1 * time.Second,
	2 * time.Second,
	5 * time.Second,
	10 * time.Second,
	30 * time.Second,
	60 * time.Second,
}

// GatewayTransport implements EventTransport using coder/websocket.
type GatewayTransport struct {
	API       OpenAPIClient
	Tokens    TokenProvider
	HTTP      *http.Client
	Session   SessionStore
	Intents   int
	UserAgent string
	Backoff   []time.Duration
	Logf      func(string, ...any)
}

type wsEnvelope struct {
	Op int             `json:"op"`
	D  json.RawMessage `json:"d,omitempty"`
	S  *int64          `json:"s,omitempty"`
	T  string          `json:"t,omitempty"`
	ID string          `json:"id,omitempty"`
}

// Run maintains the Gateway WebSocket until ctx is canceled or a fatal close occurs.
func (g *GatewayTransport) Run(ctx context.Context, h EventHandler) error {
	delays := g.Backoff
	if len(delays) == 0 {
		delays = defaultReconnectDelays
	}
	logf := g.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}

	var sessionID string
	var lastSeq int64
	if g.Session != nil {
		if ps, err := g.Session.Load(); err == nil && ps != nil && ps.SessionID != "" {
			sessionID = ps.SessionID
			lastSeq = ps.LastSeq
		}
	}

	attempt := 0
	quickDisconnects := 0

	for ctx.Err() == nil {
		started := time.Now()
		ready, closeCode, err := g.runOnce(ctx, h, &sessionID, &lastSeq)
		if ctx.Err() != nil {
			return ctx.Err()
		}

		if h.OnState != nil {
			h.OnState(false, err)
		}

		// Fatal close codes: 4914 (offline/sandbox), 4915 (banned).
		if closeCode == CloseInsufficientIntents || closeCode == CloseDisallowedIntents {
			return &GatewayFatalError{CloseCode: closeCode, Reason: errString(err)}
		}

		if ready {
			attempt = 0
		}
		if time.Since(started) < 5*time.Second {
			quickDisconnects++
		} else {
			quickDisconnects = 0
		}

		var wait time.Duration
		switch {
		case closeCode == CloseRateLimited:
			wait = 60 * time.Second
		case closeCode == CloseAuthFailed:
			g.Tokens.Invalidate()
			wait = delays[min(attempt, len(delays)-1)]
		case closeCode == CloseInvalidSession || closeCode == CloseSeqOutOfRange || closeCode == CloseSessionTimeout ||
			(closeCode >= CloseServerErrorStart && closeCode <= CloseServerErrorEnd):
			sessionID = ""
			lastSeq = 0
			if g.Session != nil {
				_ = g.Session.Clear()
			}
			g.Tokens.Invalidate()
			wait = delays[min(attempt, len(delays)-1)]
		default:
			wait = delays[min(attempt, len(delays)-1)]
		}
		if quickDisconnects >= 3 && wait < 60*time.Second {
			wait = 60 * time.Second
		}
		attempt++
		logf("[QQ] gateway disconnected (code=%d err=%v), reconnecting in %s", closeCode, err, wait)

		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
	return ctx.Err()
}

func (g *GatewayTransport) runOnce(ctx context.Context, h EventHandler, sessionID *string, lastSeq *int64) (ready bool, closeCode int, err error) {
	dctx, dcancel := context.WithTimeout(ctx, 30*time.Second)
	wsURL, err := g.API.GatewayURL(dctx)
	if err != nil {
		dcancel()
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.IsRateLimit() {
			return false, CloseRateLimited, err
		}
		return false, 0, err
	}
	dialOpts := &websocket.DialOptions{HTTPClient: g.HTTP}
	if g.UserAgent != "" {
		dialOpts.HTTPHeader = http.Header{"User-Agent": []string{g.UserAgent}}
	}
	conn, _, err := websocket.Dial(dctx, wsURL, dialOpts)
	dcancel()
	if err != nil {
		return false, 0, err
	}
	conn.SetReadLimit(4 << 20)
	defer conn.CloseNow()

	connCtx, connCancel := context.WithCancel(ctx)
	defer connCancel()

	var writeMu sync.Mutex
	sendJSON := func(v any) error {
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		wctx, wcancel := context.WithTimeout(connCtx, 10*time.Second)
		defer wcancel()
		return conn.Write(wctx, websocket.MessageText, raw)
	}

	var seq atomic.Int64
	seq.Store(*lastSeq)
	var missedAcks atomic.Int32
	var hbStop chan struct{}
	stopHB := func() {
		if hbStop != nil {
			close(hbStop)
			hbStop = nil
		}
	}
	defer stopHB()

	intents := g.Intents
	if intents == 0 {
		intents = DefaultIntents
	}

	for {
		_, data, err := conn.Read(connCtx)
		if err != nil {
			*lastSeq = seq.Load()
			code := int(websocket.CloseStatus(err))
			return ready, code, err
		}
		var env wsEnvelope
		if err := json.Unmarshal(data, &env); err != nil {
			continue
		}
		if env.S != nil && *env.S > 0 {
			seq.Store(*env.S)
			*lastSeq = *env.S
			if g.Session != nil && *sessionID != "" {
				_ = g.Session.Save(&PersistedSession{
					SessionID: *sessionID,
					LastSeq:   *lastSeq,
					SavedAt:   time.Now().UnixMilli(),
				})
			}
		}

		switch env.Op {
		case OpHello:
			var hello struct {
				HeartbeatInterval int `json:"heartbeat_interval"`
			}
			_ = json.Unmarshal(env.D, &hello)
			interval := time.Duration(hello.HeartbeatInterval) * time.Millisecond
			if interval < 5*time.Second {
				interval = 30 * time.Second
			}

			tok, err := g.Tokens.Token(connCtx)
			if err != nil {
				return ready, CloseAuthFailed, err
			}
			if *sessionID != "" {
				err = sendJSON(map[string]any{
					"op": OpResume,
					"d": map[string]any{
						"token":      "QQBot " + tok,
						"session_id": *sessionID,
						"seq":        seq.Load(),
					},
				})
			} else {
				err = sendJSON(map[string]any{
					"op": OpIdentify,
					"d": map[string]any{
						"token":   "QQBot " + tok,
						"intents": intents,
						"shard":   []int{0, 1},
					},
				})
			}
			if err != nil {
				return ready, 0, err
			}

			stopHB()
			stopCh := make(chan struct{})
			hbStop = stopCh
			go func() {
				ticker := time.NewTicker(interval)
				defer ticker.Stop()
				for {
					select {
					case <-stopCh:
						return
					case <-connCtx.Done():
						return
					case <-ticker.C:
						if missedAcks.Add(1) > 2 {
							connCancel()
							return
						}
						var d any
						if cur := seq.Load(); cur > 0 {
							d = cur
						}
						if err := sendJSON(map[string]any{"op": OpHeartbeat, "d": d}); err != nil {
							connCancel()
							return
						}
					}
				}
			}()

		case OpHeartbeatAck:
			missedAcks.Store(0)

		case OpReconnect:
			return ready, CloseNormal, errors.New("gateway requested reconnect (op 7)")

		case OpInvalidSession:
			var resumable bool
			_ = json.Unmarshal(env.D, &resumable)
			if !resumable {
				*sessionID = ""
				*lastSeq = 0
				if g.Session != nil {
					_ = g.Session.Clear()
				}
			}
			return ready, CloseInvalidSession, errors.New("gateway invalid session (op 9)")

		case OpDispatch:
			switch env.T {
			case "READY":
				var r struct {
					SessionID string `json:"session_id"`
				}
				if json.Unmarshal(env.D, &r) == nil && r.SessionID != "" {
					*sessionID = r.SessionID
					if g.Session != nil {
						_ = g.Session.Save(&PersistedSession{
							SessionID: *sessionID,
							LastSeq:   seq.Load(),
							SavedAt:   time.Now().UnixMilli(),
						})
					}
				}
				ready = true
				if h.OnState != nil {
					h.OnState(true, nil)
				}
			case "RESUMED":
				ready = true
				if h.OnState != nil {
					h.OnState(true, nil)
				}
			case "C2C_MESSAGE_CREATE":
				if msg := parseC2CMessage(env.D); msg != nil && h.OnMessage != nil {
					h.OnMessage(msg)
				}
			case "GROUP_AT_MESSAGE_CREATE":
				if msg := parseGroupMessage(env.D); msg != nil && h.OnMessage != nil {
					h.OnMessage(msg)
				}
			case "INTERACTION_CREATE":
				if ev := parseInteraction(env.D, env.ID); ev != nil && h.OnInteraction != nil {
					h.OnInteraction(ev)
				}
			}
		}
	}
}

type rawInbound struct {
	ID          string `json:"id"`
	Content     string `json:"content"`
	Timestamp   string `json:"timestamp"`
	GroupOpenID string `json:"group_openid"`
	Author      struct {
		UserOpenID   string `json:"user_openid"`
		MemberOpenID string `json:"member_openid"`
		ID           string `json:"id"`
		Username     string `json:"username"`
	} `json:"author"`
	Attachments  []Attachment `json:"attachments"`
	MessageScene struct {
		Ext []string `json:"ext"`
	} `json:"message_scene"`
}

func parseC2CMessage(raw json.RawMessage) *InboundMessage {
	var r rawInbound
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil
	}
	sender := firstNonEmpty(r.Author.UserOpenID, r.Author.ID)
	if sender == "" {
		return nil
	}
	msgIdx, refIdx := extractMsgIndices(r.MessageScene.Ext)
	return &InboundMessage{
		Scope:       ScopeC2C,
		SenderID:    sender,
		SenderName:  r.Author.Username,
		MessageID:   r.ID,
		Content:     strings.TrimSpace(r.Content),
		Timestamp:   parseTimestamp(r.Timestamp),
		Attachments: r.Attachments,
		MsgIdx:      msgIdx,
		RefMsgIdx:   refIdx,
		ReplyTarget: ReplyTarget{
			Scope:    ScopeC2C,
			TargetID: sender,
			MsgID:    r.ID,
		},
	}
}

func parseGroupMessage(raw json.RawMessage) *InboundMessage {
	var r rawInbound
	if err := json.Unmarshal(raw, &r); err != nil || r.GroupOpenID == "" {
		return nil
	}
	sender := firstNonEmpty(r.Author.MemberOpenID, r.Author.UserOpenID, r.Author.ID)
	msgIdx, refIdx := extractMsgIndices(r.MessageScene.Ext)
	return &InboundMessage{
		Scope:       ScopeGroup,
		SenderID:    sender,
		SenderName:  r.Author.Username,
		GroupOpenID: r.GroupOpenID,
		MessageID:   r.ID,
		Content:     strings.TrimSpace(r.Content),
		Timestamp:   parseTimestamp(r.Timestamp),
		Attachments: r.Attachments,
		MsgIdx:      msgIdx,
		RefMsgIdx:   refIdx,
		ReplyTarget: ReplyTarget{
			Scope:    ScopeGroup,
			TargetID: r.GroupOpenID,
			MsgID:    r.ID,
		},
	}
}

func parseInteraction(raw json.RawMessage, outerID string) *InteractionEvent {
	var r struct {
		ID          string `json:"id"`
		Type        int    `json:"type"`
		Scene       string `json:"scene"`
		UserOpenID  string `json:"user_openid"`
		GroupOpenID string `json:"group_openid"`
		GroupMember string `json:"group_member_openid"`
		Data        struct {
			Resolved struct {
				ButtonID   string `json:"button_id"`
				ButtonData string `json:"button_data"`
			} `json:"resolved"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &r); err != nil || r.ID == "" {
		return nil
	}
	evID := outerID
	if evID == "" {
		evID = "INTERACTION_CREATE:" + r.ID
	}
	var target *ReplyTarget
	switch {
	case r.GroupOpenID != "":
		target = &ReplyTarget{Scope: ScopeGroup, TargetID: r.GroupOpenID, EventID: evID}
	case r.UserOpenID != "":
		target = &ReplyTarget{Scope: ScopeC2C, TargetID: r.UserOpenID, EventID: evID}
	}
	return &InteractionEvent{
		ID:          r.ID,
		OuterID:     evID,
		Type:        r.Type,
		Scene:       r.Scene,
		UserOpenID:  firstNonEmpty(r.UserOpenID, r.GroupMember),
		GroupOpenID: r.GroupOpenID,
		ButtonID:    r.Data.Resolved.ButtonID,
		ButtonData:  r.Data.Resolved.ButtonData,
		ReplyTarget: target,
	}
}

func extractMsgIndices(ext []string) (msgIdx, refIdx string) {
	for _, s := range ext {
		if v, ok := strings.CutPrefix(s, "msg_idx="); ok {
			msgIdx = v
		} else if v, ok := strings.CutPrefix(s, "ref_msg_idx="); ok {
			refIdx = v
		}
	}
	return msgIdx, refIdx
}

func parseTimestamp(raw string) time.Time {
	if raw == "" {
		return time.Now()
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t
	}
	return time.Now()
}

func firstNonEmpty(vs ...string) string {
	for _, v := range vs {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// FileSessionStore persists Gateway session_id and last_seq to a JSON file.
type FileSessionStore struct {
	Path string
	mu   sync.Mutex
}

func (f *FileSessionStore) Load() (*PersistedSession, error) {
	if f == nil || f.Path == "" {
		return nil, nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	raw, err := os.ReadFile(f.Path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var ps PersistedSession
	if err := json.Unmarshal(raw, &ps); err != nil {
		return nil, err
	}
	return &ps, nil
}

func (f *FileSessionStore) Save(s *PersistedSession) error {
	if f == nil || f.Path == "" || s == nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(f.Path), 0o755); err != nil {
		return err
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp := f.Path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f.Path)
}

func (f *FileSessionStore) Clear() error {
	if f == nil || f.Path == "" {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	err := os.Remove(f.Path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func fmtClose(code int) string {
	return fmt.Sprintf("%d", code)
}
