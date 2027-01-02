package weixinbridge

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
	"unicode/utf16"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/weixinbot"
)

// G13b: the WeixinBot transport is Go's too (internal/weixinbot), unless
// ALMA_NODE_CHANNEL_WEIXIN=1 (or ALMA_NODE_GEN_OWNER / _REGISTRY). Node's
// WeixinBridge then keeps only the brain's thread and settings calls
// (workspace, create-thread, update-thread, model-choices, set-model) and
// its object's lifecycle: 'start' and 'stop' still come from Node
// (initializeWeixinBot, restartWeixinBot), and the QR login's Node ops
// (internal/weixin) say when Node made its bridge. 'deliver', 'send-text'
// and 'turn-input' are answered here, without Node.

// EnvBot is the child env that leaves Node's WeixinBridge without a
// WeixinBot: the transport runs here.
const EnvBot = "ALMA_GO_WEIXIN_BOT"

// errBridgeStopped is what a message still waiting gets when the bridge
// stops (Node rejects its goReplies with it).
var errBridgeStopped = errors.New("Bridge stopped")

// pendingReply is goReplies' entry: the reply the brain settles, and the
// message's downloaded media until turn-input takes them.
type pendingReply struct {
	ch    chan weixinbot.Reply
	media []weixinbot.Media
	taken bool
}

// BotInGo reports whether the transport is Go's.
func (s *Service) BotInGo() bool { return s.cfg.BotInGo }

// ensureTransport is ensureBotForGo / new WeixinBot: the bot, made once;
// Node's bridge exists from here on.
func (s *Service) ensureTransport() *weixinbot.Bot {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nodeBridge = true
	if s.transport == nil {
		s.transport = weixinbot.New(weixinbot.Config{
			StateDir:  filepath.Join(s.cfg.DataDir, "weixin-state"),
			HTTP:      s.cfg.HTTP,
			OnMessage: s.onMessage,
			Logf:      s.cfg.Logf,
		})
	}
	return s.transport
}

// Transport is WeixinBridge.getBot(): nil without one.
func (s *Service) Transport() *weixinbot.Bot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transport
}

// dropTransport is WeixinBridge.stop's bot half: the bot stops and the
// bridge is gone (restartWeixinBot nulls it).
func (s *Service) dropTransport() {
	s.mu.Lock()
	t := s.transport
	s.transport = nil
	s.nodeBridge = false
	pend := s.pending
	s.pending = map[string]*pendingReply{}
	s.mu.Unlock()
	for _, p := range pend {
		close(p.ch)
	}
	if t != nil {
		t.Stop()
	}
}

// Prepare is the QR login's 'prepare' with the bot here: the bridge and
// its bot exist, and whether it is logged in (and its token not stale).
func (s *Service) Prepare() bool {
	t := s.ensureTransport()
	return t.UserLoggedIn() && !t.TokenStale()
}

// Adopt is the QR login's 'start': adoptGoLogin.
func (s *Service) Adopt() { s.ensureTransport().Adopt() }

// Logout is the QR login's 'logout': forgetLoginForGo; whether there was a
// bot (the files are removed only then).
func (s *Service) Logout() bool {
	t := s.Transport()
	if t == nil {
		return false
	}
	t.Forget()
	return true
}

// CronSend is cronSendToWeixin: the chat id is the user id.
func (s *Service) CronSend(ctx context.Context, userID, text string) error {
	t := s.Transport()
	if t == nil || !t.IsLoggedIn() {
		return errors.New("WeChat bot not active (Settings → WeChat)")
	}
	return t.SendText(ctx, userID, text)
}

// LoggedInBot is chatSendHost().weixin(): the bot when it is logged in.
func (s *Service) LoggedInBot() *weixinbot.Bot {
	t := s.Transport()
	if t == nil || !t.IsLoggedIn() {
		return nil
	}
	return t
}

// Status is GET /api/weixin/status.
func (s *Service) Status() *jsonx.Object {
	s.mu.Lock()
	on, t := s.nodeBridge, s.transport
	s.mu.Unlock()
	if !on {
		return obj("running", false, "loggedIn", false, "startedAt", nil, "lastEventTime", nil, "logFile", "", "bridgeLogFile", "")
	}
	var st *jsonx.Object
	if t != nil {
		st = t.Status()
	} else {
		st = obj("running", false, "loggedIn", false, "startedAt", nil, "lastEventTime", nil, "logFile", "")
	}
	st.Set("bridgeLogFile", filepath.Join(weixinbot.LogDir(), "weixin-bridge-"+time.Now().UTC().Format("2006-01-02")+".log"))
	return st
}

// brain is the bridge Node registered (one WeixinBridge per Node).
func (s *Service) brain() *Bot {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, b := range s.bots {
		return b
	}
	return nil
}

// onMessage is handleMessageInGo for the bot here: the brain answers the
// message, and its reply (the 'deliver' with this reqId) is returned.
func (s *Service) onMessage(userID, text, _ string, media []weixinbot.Media) (weixinbot.Reply, error) {
	b := s.brain()
	for i := 0; b == nil && i < 100; i++ {
		// Node's 'start' (connectForGo after a QR login) may still be on
		// its way.
		time.Sleep(100 * time.Millisecond)
		b = s.brain()
	}
	if b == nil {
		return weixinbot.Reply{}, errBridgeStopped
	}
	s.mu.Lock()
	s.reqSeq++
	reqID := "wx-" + strconv.Itoa(s.reqSeq)
	p := &pendingReply{ch: make(chan weixinbot.Reply, 1), media: media}
	s.pending[reqID] = p
	s.mu.Unlock()
	types := make([]string, len(media))
	for i, m := range media {
		types[i] = m.Type
	}
	m := inboundMessage{reqID: reqID, conversationID: userID, text: text, mediaTypes: types}
	go func() {
		defer func() {
			if r := recover(); r != nil {
				s.cfg.Logf("[WeixinBrain] message handler panic: %v", r)
				b.deliverTo(m.reqID, m.conversationID, reply{text: "⚠️ Error:\n" + jsonx.ToString(r)})
			}
		}()
		b.handleMessage(m)
	}()
	select {
	case r, ok := <-p.ch:
		if !ok {
			return weixinbot.Reply{}, errBridgeStopped
		}
		return r, nil
	case <-b.ctx.Done():
		s.mu.Lock()
		delete(s.pending, reqID)
		s.mu.Unlock()
		return weixinbot.Reply{}, errBridgeStopped
	}
}

// deliverLocal is goBridgeCall('deliver') with the bot here.
func (b *Bot) deliverLocal(reqID, conversationID string, r reply) {
	s := b.s
	var voice []byte
	if r.voiceFile != "" {
		voice, _ = os.ReadFile(r.voiceFile)
	} else if r.tts && r.text != "" {
		voice = s.textToSpeech(r.text)
	}
	out := weixinbot.Reply{MediaFiles: r.mediaFiles, Voice: voice}
	if voice == nil {
		out.Text = r.text
	}
	if reqID != "" {
		s.mu.Lock()
		p := s.pending[reqID]
		delete(s.pending, reqID)
		s.mu.Unlock()
		if p != nil {
			p.ch <- out
		}
		return
	}
	t := s.Transport()
	if t == nil {
		return
	}
	if err := t.SendReply(context.Background(), conversationID, out); err != nil {
		b.logf("Late delivery failed: %v", err)
	}
}

// turnPartsLocal is goBridgeCall('turn-input'): buildWeixinParts with the
// message's media (taken once).
func (b *Bot) turnPartsLocal(reqID, text string) []any {
	s := b.s
	s.mu.Lock()
	var media []weixinbot.Media
	if p := s.pending[reqID]; p != nil && !p.taken {
		media, p.media, p.taken = p.media, nil, true
	}
	s.mu.Unlock()
	return buildWeixinParts(text, media)
}

// buildWeixinParts is buildWeixinParts: the turn's user parts.
func buildWeixinParts(text string, media []weixinbot.Media) []any {
	parts := []any{}
	if jsonx.TrimJS(text) != "" {
		parts = append(parts, obj("type", "text", "text", text))
	}
	for _, m := range media {
		p := obj("type", "file", "mediaType", m.MimeType, "url", "data:"+m.MimeType+";base64,"+b64(m.Data))
		if m.FileName != "" {
			p.Set("filename", m.FileName)
		}
		parts = append(parts, p)
	}
	// These parts are saved as the user's message. A photo is a complete
	// message on its own, so don't invent a caption for it.
	if jsonx.TrimJS(text) == "" && len(media) > 0 && media[0].Type != "image" {
		var desc string
		switch media[0].Type {
		case "audio":
			desc = "Please transcribe this audio."
		default:
			desc = "Received a " + media[0].Type + " file"
			if media[0].FileName != "" {
				desc += ": " + media[0].FileName
			}
			desc += "."
		}
		parts = append([]any{obj("type", "text", "text", desc)}, parts...)
	}
	return parts
}

// textToSpeech is WeixinBridge.textToSpeech: POST /api/tts/generate on
// this server; nil on any failure.
func (s *Service) textToSpeech(text string) []byte {
	if s.cfg.BaseURL == nil {
		return nil
	}
	if u := utf16.Encode([]rune(text)); len(u) > 4000 {
		text = string(utf16.Decode(u[:4000])) + "..."
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.BaseURL()+"/api/tts/generate", bytes.NewReader(jsonx.Marshal(obj("text", text))))
	if err != nil {
		return nil
	}
	req.Header.Set("Content-Type", "application/json")
	c := s.cfg.LocalHTTP
	if c == nil {
		c = http.DefaultClient
	}
	res, err := c.Do(req)
	if err != nil {
		s.cfg.Logf("[WeixinBridge] TTS error: fetch failed")
		return nil
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode < 200 || res.StatusCode > 299 {
		s.cfg.Logf("[WeixinBridge] TTS failed: %d", res.StatusCode)
		return nil
	}
	return data
}

// ChatSend is chatSend's WeChat branch (go-chat-send-bridge.ts) with the
// bot here: chatsend.Service.Weixin. A filePath that is not a string is
// left to Node.
func (s *Service) ChatSend(ctx context.Context, req *jsonx.Object) (*jsonx.Object, bool) {
	path, ok := req.Val("filePath").(string)
	text, isText := req.Val("text").(string)
	isText = isText && req.Val("kind") == "text"
	if !ok && !isText {
		return nil, false
	}
	t := s.LoggedInBot()
	if t == nil {
		return obj("inactive", true), true
	}
	user := jsonx.ToString(req.Val("chatId"))
	var err error
	if isText {
		err = t.SendText(ctx, user, text)
	} else if req.Val("kind") == "voice" {
		var audio []byte
		if audio, err = weixinbot.ReadFile(path); err == nil {
			err = t.SendVoice(ctx, user, audio)
		}
	} else {
		caption, _ := req.Get("caption")
		err = t.SendMedia(ctx, user, path, caption)
	}
	if err != nil {
		return obj("failed", true, "message", err.Error()), true
	}
	return obj("sent", true), true
}
