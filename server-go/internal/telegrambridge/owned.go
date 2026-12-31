package telegrambridge

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lazyre"
	"github.com/yetone/alma/server-go/internal/memplatform"
)

// G39: the Telegram bot in Go. With EnvBot set (server/telegram.go puts it
// in the child's env) Node's initializeTelegramBot starts nothing: Go
// reads settings.telegram itself, polls getUpdates (telegram.Runtime's
// StartOwned), and takes every update. Callback queries and private chats
// run here; a group message, or media Go cannot fetch, goes to a headless
// TelegramBot in Node (MessageBridge.headless, made on the first call), so
// Node starts only for those. server-go/PLAN.md "G39".

const (
	// EnvBot tells Node that Go owns the bot (server.ts GO_TELEGRAM_BOT).
	EnvBot = "ALMA_GO_TELEGRAM_BOT"
	// EnvNodeBot keeps the bot (its poll and handleUpdate) in Node.
	EnvNodeBot = "ALMA_NODE_TG_BOT"
	// OwnedID is the brain and poll id of Go's own bot.
	OwnedID = "go-telegram"
)

// BotInGo is whether Go owns the bot: the brain is Go's, and every slice
// the owned bot leans on is too.
func BotInGo() bool {
	if !Enabled() || nodeChannel() || nodeKeeps(EnvNodeBot) {
		return false
	}
	for _, k := range []string{EnvNodeCallback, "ALMA_NODE_TG_OFFSET", EnvNodeSend, EnvNodeSignals, EnvNodeThreads,
		EnvNodeLedger, EnvNodeDetect, EnvNodeSentiment, EnvNodeChatLog, EnvNodeMedia, EnvNodeGroupMedia,
		EnvNodeDetectedText, EnvNodeGroup} {
		if nodeKeeps(k) {
			return false
		}
	}
	return true
}

// ExternalMsg is TelegramExternalMessage: a message for the owner the bot
// will not answer (server.ts routeTelegramToPersonal).
type ExternalMsg struct {
	Reason       string // stranger_dm | owner_reply | owner_mention
	ChatID       int64
	ChatTitle    string
	IsGroup      bool
	FromID       int64
	FromName     string
	FromUsername string
	Text         string
	MessageID    int64
}

// ownedState is the TelegramBot fields of Go's own bot.
type ownedState struct {
	dmMu    sync.Mutex    // serialize initial generation vs steering on the shared DM
	account *jsonx.Object // nil for the original Telegram account
	token   string
	allowed map[string]bool // allowedUserIds: Set.has(String(userId)) matches string entries only
	ownerID string          // settings.telegram.ownerId
	queue   chan any
	done    chan struct{}

	profiled    map[int64]bool  // profiledGroups (guarded by Bot.mu)
	fetchedURLs map[string]bool // recentlyFetchedUrls (guarded by Bot.mu)
	gate        *groupGate      // the groups served while allowed is set
}

type ownedRun struct {
	bot    *Bot
	cancel context.CancelFunc
	sig    string
}

type ownedCtl struct {
	mu     sync.Mutex // one start/stop at a time
	runs   map[string]*ownedRun
	closed bool
}

// Boot starts Go's own bot from the stored settings (server start).
func (s *Service) Boot() {
	if !s.cfg.BotInGo {
		return
	}
	s.Restart()
}

// SettingsWritten restarts the bot when settings.telegram changed (Node's
// settings handler did that for its bot).
func (s *Service) SettingsWritten(prev, cur *jsonx.Object) {
	if !s.cfg.BotInGo {
		return
	}
	if string(jsonx.Marshal(get(prev, "telegram"))) == string(jsonx.Marshal(get(cur, "telegram"))) {
		return
	}
	go s.Restart()
}

// Restart reconciles by bot ID. Editing an account must not interrupt a
// generation on another account, including the original single-token bot.
func (s *Service) Restart() {
	s.own.mu.Lock()
	defer s.own.mu.Unlock()
	if s.own.closed || s.cfg.Settings == nil || s.cfg.Poll == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	st, err := s.cfg.Settings(ctx)
	if err != nil {
		s.cfg.Logf("[TelegramBot] Init error: %v", err)
		return
	}
	if s.own.runs == nil {
		s.own.runs = make(map[string]*ownedRun)
	}
	accounts := telegramAccounts(st)
	for id, run := range s.own.runs {
		if account := accounts[id]; account == nil || run.sig != string(jsonx.Marshal(account)) {
			s.stopOwnedLocked(id, run)
		}
	}
	for id, account := range accounts {
		if s.own.runs[id] == nil {
			s.startAccount(id, account)
		}
	}
}

func (s *Service) StopOwned() {
	s.own.mu.Lock()
	defer s.own.mu.Unlock()
	s.own.closed = true
	for id, run := range s.own.runs {
		s.stopOwnedLocked(id, run)
	}
}

func (s *Service) stopOwnedLocked(id string, r *ownedRun) {
	delete(s.own.runs, id)
	r.cancel()
	if s.cfg.StopPoll != nil {
		s.cfg.StopPoll(id)
	}
	s.mu.Lock()
	if s.bots[id] == r.bot {
		delete(s.bots, id)
	}
	s.mu.Unlock()
	r.bot.stop()
	select {
	case <-r.bot.own.done:
	case <-time.After(5 * time.Second):
	}
	if id != OwnedID {
		r.bot.closeLedger()
	}
	s.cfg.Logf("[MessageBridge] Stopped")
}

// telegramSettings is initializeTelegramBot's read of settings.telegram.
func telegramSettings(st *jsonx.Object) (enabled bool, token string, allowed map[string]bool, ownerID string) {
	tg := get(st, "telegram")
	token, _ = get(tg, "botToken").(string)
	enabled = jsTruthy(get(tg, "enabled"))
	allowed = map[string]bool{}
	ids := get(tg, "allowedUserIds")
	if s, ok := ids.(string); ok {
		v, err := jsonx.Parse([]byte(s))
		if err == nil {
			ids = v
		}
	}
	if a, ok := ids.([]any); ok {
		for _, v := range a {
			if s, ok := v.(string); ok {
				allowed[s] = true
			}
		}
	}
	switch v := get(tg, "ownerId").(type) {
	case string:
		ownerID = v
	case float64:
		ownerID = jsonx.FormatNumber(v)
	}
	return
}

// telegram.accounts extends the legacy top-level account. The persistent
// profile's ID is the poll key, never a credential or an array index.
func telegramAccounts(st *jsonx.Object) map[string]*jsonx.Object {
	out := make(map[string]*jsonx.Object)
	tg, ok := jsonx.AsObject(get(st, "telegram"))
	if !ok {
		return out
	}
	main := tg.Clone()
	main.Delete("accounts")
	seen := map[string]bool{}
	if enabled, token, _, _ := telegramSettings(st); enabled && token != "" {
		out[OwnedID] = main
		seen[strings.TrimSpace(token)] = true
	}
	for _, raw := range asList(tg.Val("accounts")) {
		a, ok := jsonx.AsObject(raw)
		if !ok || a.Val("enabled") != true {
			continue
		}
		botID := strings.TrimSpace(str(a.Val("botId")))
		token := strings.TrimSpace(str(a.Val("botToken")))
		id := OwnedID + ":" + botID
		if botID == "" || token == "" || seen[token] || out[id] != nil {
			continue
		}
		// A malformed allowlist must not turn into public access.
		ids, valid := a.Val("allowedUserIds").([]any)
		if a.Has("allowedUserIds") && !valid {
			continue
		}
		for _, v := range ids {
			if str(v) == "" {
				valid = false
				break
			}
		}
		if !valid && len(ids) > 0 {
			continue
		}
		a = a.Clone()
		a.Set("botToken", token)
		a.Set("botId", botID)
		out[id], seen[token] = a, true
	}
	return out
}

func (s *Service) startAccount(id string, account *jsonx.Object) {
	_, token, allowed, ownerID := telegramSettings(obj("telegram", account))
	gate := groupGatePath()
	if id == OwnedID {
		s.reloadLedger()
	} else if gate != "" {
		// Never inherit invites made to a different Telegram bot.
		gate = fmt.Sprintf("%s.%x", gate, sha256.Sum256([]byte(token)))
	}
	b := newBot(s, id)
	b.own = &ownedState{token: token, allowed: allowed, ownerID: ownerID, queue: make(chan any, 1024), done: make(chan struct{}),
		gate: newGroupGate(gate)}
	if id != OwnedID {
		b.own.account = account
		// Encode untrusted settings before using them in a filesystem path.
		b.accountHistory = &accountHistory{dir: fmt.Sprintf("telegram-%x", sha256.Sum256([]byte(id))), logf: s.cfg.Logf}
		if b.groups != nil && b.groups.dir != "" {
			b.groups.dir = filepath.Join(b.groups.dir, b.dir)
		}
	}
	s.identify(b)
	s.mu.Lock()
	old := s.bots[id]
	s.bots[id] = b
	s.mu.Unlock()
	if old != nil {
		old.stop()
	}
	b.start()
	if b.groups != nil {
		go b.initGroupMetaFromLogs()
	}
	if id == OwnedID {
		go b.seedGroups()
	}
	rctx, rcancel := context.WithCancel(context.Background())
	run := &ownedRun{bot: b, cancel: rcancel, sig: string(jsonx.Marshal(account))}
	s.own.runs[id] = run
	go b.ownedWorker(rctx)
	if err := s.cfg.Poll(id, token); err != nil {
		s.cfg.Logf("[TelegramBot] Failed to start: %v", err)
	}
	go s.ownedHealth(rctx, run)
	s.cfg.Logf("[MessageBridge] Started (bot in Go)")
}

// identify is start()'s getMe: the bot's id and username, for the reply
// context, the detection and the reactions.
func (s *Service) identify(b *Bot) {
	if s.cfg.API == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	v, err := s.cfg.API(ctx, b.own.token, "getMe", []byte("{}"))
	if err != nil || !jsTruthy(get(v, "ok")) || !jsTruthy(get(v, "result", "id")) {
		s.cfg.Logf("[TelegramBot] Failed to get bot info: %v", err)
		return
	}
	b.mu.Lock()
	b.det.botID = get(v, "result", "id")
	b.det.botUsername = str(get(v, "result", "username"))
	b.mu.Unlock()
	s.cfg.Logf("[TelegramBot] Bot info: @%s (id: %s)", b.det.botUsername, jsonx.ToString(b.det.botID))
}

// ownedHealth is MessageBridge.startHealthCheck: a poll that died is
// started again every 30 s.
func (s *Service) ownedHealth(ctx context.Context, run *ownedRun) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s.own.mu.Lock()
		if s.cfg.Polling != nil && ctx.Err() == nil && !s.cfg.Polling(run.bot.id) {
			s.cfg.Logf("[MessageBridge] Bot polling died unexpectedly, restarting...")
			if err := s.cfg.Poll(run.bot.id, run.bot.own.token); err != nil {
				s.cfg.Logf("[MessageBridge] Failed to restart bot polling: %v", err)
			}
		}
		s.own.mu.Unlock()
	}
}

func (s *Service) owned() *Bot {
	b := s.bot(OwnedID)
	if b == nil || b.own == nil {
		return nil
	}
	return b
}

// ownedWorker runs the updates one by one, in order, as handleUpdate's
// awaits did.
func (b *Bot) ownedWorker(ctx context.Context) {
	defer close(b.own.done)
	for {
		select {
		case <-ctx.Done():
			return
		case u := <-b.own.queue:
			func() {
				defer func() {
					if p := recover(); p != nil {
						b.logf("update handler panic: %v", p)
					}
				}()
				b.ownedUpdate(ctx, u)
			}()
		}
	}
}

func (b *Bot) enqueue(u any) {
	select {
	case b.own.queue <- u:
	default:
		b.logf("update queue full, dropped %s", jsonx.ToString(get(u, "update_id")))
	}
}

// ownedUpdate is TelegramBot.handleUpdate for Go's own bot.
func (b *Bot) ownedUpdate(ctx context.Context, u any) {
	if cq := get(u, "callback_query"); cq != nil {
		if b.admitsCallback(cq) {
			b.s.callbackQuery(b, cq)
		}
		return
	}
	if r := get(u, "message_reaction"); r != nil {
		if !b.admitsReaction(r) {
			return
		}
		b.mu.Lock()
		botID := b.det.botID
		b.mu.Unlock()
		go b.reaction(obj("reaction", r, "botId", botID))
		return
	}
	msg := get(u, "message")
	if msg == nil || get(msg, "from") == nil {
		return
	}
	// A rich message (Bot API 10.1) has its words in rich_message only: give
	// it a text before anything (Node's group branch too) reads text || caption.
	withRichText(msg)
	chatType := str(get(msg, "chat", "type"))
	if chatType == "group" || chatType == "supergroup" {
		if !b.admitsGroup(msg) {
			return
		}
		if !b.groupInGo() {
			b.toNode(u)
			return
		}
		b.groupMessage(ctx, u, msg)
		return
	}
	b.privateMessage(ctx, u, msg)
}

// toNode hands the update to the headless TelegramBot's handleUpdate in
// Node (the group branch, for now): Node starts for it.
func (b *Bot) toNode(u any) {
	if _, err := b.call("update", obj("update", u)); err != nil {
		b.logf("update %s in Node failed: %v", jsonx.ToString(get(u, "update_id")), err)
	}
}

// ownerTelegramID is MessageBridge's ownerId(): USER.md's telegram_id, else
// settings.telegram.ownerId.
func (b *Bot) ownerTelegramID() string {
	if home, err := os.UserHomeDir(); err == nil {
		if id := readOwnerInfo(home).telegramID; id != "" {
			return id
		}
	}
	return b.own.ownerID
}

// privateMessage is handleUpdate for a chat that is not a group.
func (b *Bot) privateMessage(ctx context.Context, u, msg any) {
	from := get(msg, "from")
	userID := num(get(from, "id"))
	chatID := num(get(msg, "chat", "id"))
	if userID == 0 || chatID == 0 {
		return
	}
	username := str(get(from, "username"))
	b.logf("Update received: chat=%d type=%s from=%s", chatID, str(get(msg, "chat", "type")), str(get(from, "first_name")))

	ownerID := b.ownerTelegramID()
	fromOwner := ownerID != "" && strconv.FormatInt(userID, 10) == ownerID
	if fromOwner && username != "" {
		if l := b.ledger(); l != nil {
			l.op(obj("call", "owner", "username", username))
		}
	}

	if len(b.own.allowed) > 0 && !b.own.allowed[strconv.FormatInt(userID, 10)] {
		go func() { _, _ = b.sendMessage(chatID, "⛔ 你没有使用此机器人的权限", 0, 0) }()
		text := str(get(msg, "text"))
		if text == "" {
			text = str(get(msg, "caption"))
		}
		if b.own.account == nil && text != "" && !jsTruthy(get(from, "is_bot")) {
			name := strings.Join(nonEmpty(str(get(from, "first_name")), str(get(from, "last_name"))), " ")
			if name == "" {
				name = or2(username, strconv.FormatInt(userID, 10))
			}
			b.external(ExternalMsg{Reason: "stranger_dm", ChatID: chatID, FromID: userID, FromName: name,
				FromUsername: username, Text: text, MessageID: num(get(msg, "message_id"))})
		}
		return
	}
	b.addressed(ctx, msg, false)
}

// addressed is handleUpdate past the group branch: a private message, or a
// group message for the bot (a mention, a reply to it, a command) — the
// media, the text, then the command or the turn.
func (b *Bot) addressed(ctx context.Context, msg any, isGroup bool) {
	from := get(msg, "from")
	userID := num(get(from, "id"))
	chatID := num(get(msg, "chat", "id"))
	username := str(get(from, "username"))
	replyContext := b.replyContext(get(msg, "reply_to_message"))
	fwdPrefix := forwardPrefix(msg)
	token := b.own.token

	// The media branch: Go's downloads (media.go), else Node's
	// (TelegramBot.goMediaFallback), which also fetches the replied-to
	// photo for the text below.
	var imagePaths []string
	fellBack := false
	if hasMedia(msg) {
		body := obj("msg", msg, "isGroup", isGroup, "replyContext", nilIfEmpty(replyContext), "fwdPrefix", nilIfEmpty(fwdPrefix), "token", token)
		if b.takeMedia(body) {
			return
		}
		handled, paths := b.mediaFallback(msg, isGroup, replyContext, fwdPrefix)
		if handled {
			return
		}
		imagePaths, fellBack = paths, true
	}
	if id, has, ok := largestPhotoID(get(msg, "reply_to_message")); !fellBack && ok && has {
		home, _ := os.UserHomeDir()
		p, err := b.replyPhoto(ctx, token, home, id, true)
		if errors.Is(err, errMediaNode) {
			_, imagePaths = b.mediaFallback(msg, isGroup, replyContext, fwdPrefix)
		} else if p != "" {
			imagePaths = []string{p}
		}
	}

	raw, isStr := get(msg, "text").(string)
	if !isStr || raw == "" {
		return
	}
	text := jsonx.TrimJS(raw)
	if fwdPrefix != "" {
		text = fwdPrefix + " " + text
	}
	b.mu.Lock()
	botUsername := b.det.botUsername
	b.mu.Unlock()
	if botUsername != "" {
		text = jsonx.TrimJS(regexp.MustCompile(`(?i)@`+regexp.QuoteMeta(botUsername)).ReplaceAllString(text, ""))
	}
	if replyContext != "" {
		text = replyContext + " " + text
	}
	messageID := num(get(msg, "message_id"))
	topicID := num(get(msg, "message_thread_id"))
	sn := or2(str(get(from, "first_name")), or2(username, strconv.FormatInt(userID, 10)))
	if isGroup {
		tag := ""
		if username != "" {
			tag = " (@" + username + ")"
		}
		botTag := ""
		if jsTruthy(get(from, "is_bot")) {
			botTag = " [BOT]"
		}
		text = "[From: " + memplatform.SenderName(sn) + tag + " [id:" + strconv.FormatInt(userID, 10) + "] [msg:" + jsonx.ToString(get(msg, "message_id")) + "]" + botTag + "] " + text
	}
	if cmdText := jsonx.TrimJS(raw); strings.HasPrefix(cmdText, "/") {
		command, args := cmdText[1:], ""
		if i := strings.Index(cmdText, " "); i > 0 {
			command, args = cmdText[1:i], jsonx.TrimJS(cmdText[i+1:])
		}
		clean := jsLower(strings.SplitN(command, "@", 2)[0])
		go b.fireAndForget(func() { b.handleCommand(chatID, userID, clean, args) })
		return
	}
	if !isGroup {
		text = "[msg:" + strconv.FormatInt(messageID, 10) + "] " + text
		b.chatLog(obj("chatId", chatID, "from", sn, "text", raw, "isBot", false, "timestamp", float64(nowMS()),
			"messageId", optF(messageID), "userId", userID, "username", nilIfEmpty(username)))
	}
	m := inboundMessage{chatID: chatID, userID: userID, text: text, username: username, messageID: messageID, imagePaths: imagePaths, topicID: topicID}
	b.deliver(m)
}

// fireAndForget is an onMessage / onCommand call.
func (b *Bot) fireAndForget(fn func()) {
	defer func() {
		if p := recover(); p != nil {
			b.logf("handler panic: %v", p)
		}
	}()
	fn()
}

// mediaFallback hands a message whose media Go could not fetch to
// Node's media branch (TelegramBot.goMediaFallback): whether it took the
// message, else the replied-to photo it fetched for the text.
func (b *Bot) mediaFallback(msg any, isGroup bool, replyContext, fwdPrefix string) (bool, []string) {
	v, err := b.call("media-fallback", obj("msg", msg, "isGroup", isGroup, "replyContext", nilIfEmpty(replyContext), "fwdPrefix", nilIfEmpty(fwdPrefix)))
	if err != nil {
		b.logf("media in Node failed: %v", err)
		return false, nil
	}
	return jsTruthy(get(v, "handled")), strList(get(v, "imagePaths"))
}

func (b *Bot) external(m ExternalMsg) {
	b.logf("external message %s from %d", m.Reason, m.FromID)
	if b.s.cfg.External != nil {
		go b.s.cfg.External(m)
	}
}

var logSenderRe = lazyre.New(`\[([^\]]+)\]:`)

// initGroupMetaFromLogs is TelegramBot.initGroupMetaFromLogs: each group
// with logs under groups/ gets its members (the log's senders), its last
// activity and its title (getChat), then README.md is written.
func (b *Bot) initGroupMetaFromLogs() {
	dir := b.groups.dir
	if dir == "" {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var files, gids []string
	seen := map[string]bool{}
	for _, e := range entries {
		n := e.Name()
		if !strings.HasSuffix(n, ".log") {
			continue
		}
		files = append(files, n)
		gid := strings.SplitN(n, "_", 2)[0]
		if !seen[gid] && strings.HasPrefix(gid, "-") {
			seen[gid] = true
			gids = append(gids, gid)
		}
	}
	for _, gid := range gids {
		if b.ctx.Err() != nil {
			return
		}
		chatID, err := strconv.ParseInt(gid, 10, 64)
		if err != nil {
			continue
		}
		var members []any
		has := map[string]bool{}
		lastActive := 0.0
		for _, f := range files {
			if !strings.HasPrefix(f, gid+"_") {
				continue
			}
			p := filepath.Join(dir, f)
			data, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			for _, m := range logSenderRe.FindAllStringSubmatch(string(data), -1) {
				if m[1] != "Alma" && !has[m[1]] {
					has[m[1]] = true
					members = append(members, m[1])
				}
			}
			if st, err := os.Stat(p); err == nil {
				if ms := float64(st.ModTime().UnixMilli()); ms > lastActive {
					lastActive = ms
				}
			}
		}
		title, chatType := "Group "+gid, "supergroup"
		if b.s.cfg.API != nil {
			ctx, cancel := context.WithTimeout(b.ctx, 15*time.Second)
			v, err := b.s.cfg.API(ctx, b.own.token, "getChat", jsonx.Marshal(obj("chat_id", chatID)))
			cancel()
			if err == nil && jsTruthy(get(v, "ok")) && jsTruthy(get(v, "result")) {
				title = jsOr(get(v, "result", "title"), title)
				chatType = jsOr(get(v, "result", "type"), chatType)
			}
		}
		if lastActive == 0 {
			lastActive = float64(nowMS())
		}
		if members == nil {
			members = []any{}
		}
		b.groups.op(obj("call", "meta-init", "chatId", chatID, "title", title, "type", chatType, "members", members, "lastActive", lastActive))
	}
	if len(gids) > 0 {
		b.logf("Initialized metadata for %d groups (with history recovery)", len(gids))
		b.groups.op(obj("call", "readme", "now", true))
	}
}

func hasMedia(msg any) bool {
	if jsTruthy(get(msg, "voice", "file_id")) || jsTruthy(get(msg, "audio", "file_id")) {
		return true
	}
	if a, ok := get(msg, "photo").([]any); ok && len(a) > 0 {
		return true
	}
	for _, k := range []string{"video", "video_note", "document", "sticker"} {
		if jsTruthy(get(msg, k)) {
			return true
		}
	}
	return false
}

func nonEmpty(ss ...string) []string {
	var out []string
	for _, s := range ss {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// replyContext is buildReplyContext: "" for none.
func (b *Bot) replyContext(replyTo any) string {
	if replyTo == nil {
		return ""
	}
	quoted := str(get(replyTo, "text"))
	if quoted == "" {
		quoted = str(get(replyTo, "caption"))
	}
	quoted = jsonx.TrimJS(quoted)
	truncated := quoted
	if u16len(quoted) > 200 {
		truncated = u16cut(quoted, 200) + "..."
	}
	b.mu.Lock()
	botID := b.det.botID
	b.mu.Unlock()
	fromID, fromOK := getP(replyTo, "from", "id")
	isBotMessage := strictEq(fromID, fromOK, botID)
	var parts []string
	if truncated != "" {
		parts = append(parts, `"`+truncated+`"`)
	}
	if a, ok := get(replyTo, "photo").([]any); ok && len(a) > 0 {
		parts = append(parts, "[photo attached]")
	}
	if doc := get(replyTo, "document"); doc != nil {
		parts = append(parts, "[file: "+or2(str(get(doc, "file_name")), "document")+"]")
	}
	if len(parts) == 0 {
		return ""
	}
	quote := strings.Join(parts, " ")
	if isBotMessage {
		return "[Replying to Alma's message: " + quote + "]"
	}
	name := or2(str(get(replyTo, "from", "first_name")), or2(str(get(replyTo, "from", "username")), "someone"))
	botTag := ""
	if jsTruthy(get(replyTo, "from", "is_bot")) && !isBotMessage {
		botTag = " [BOT]"
	}
	return "[Replying to " + name + botTag + "'s message: " + quote + "]"
}

// forwardPrefix is getForwardPrefix: "" for none.
func forwardPrefix(msg any) string {
	o := get(msg, "forward_origin")
	if !jsTruthy(o) {
		return ""
	}
	from := "unknown source"
	switch t := get(o, "type"); {
	case t == "user" && jsTruthy(get(o, "sender_user")):
		u := get(o, "sender_user")
		name := jsStr(get(u, "first_name"))
		if un := get(u, "username"); jsTruthy(un) {
			name += " (@" + jsonx.ToString(un) + ")"
		}
		from = jsonx.TrimJS(name)
	case t == "chat" && jsTruthy(get(o, "chat")):
		from = jsOr(get(o, "chat", "title"), "a group chat")
	case t == "channel" && jsTruthy(get(o, "chat")):
		from = jsOr(get(o, "chat", "title"), "a channel")
	case t == "hidden_user":
		from = jsOr(get(o, "sender_user_name"), "hidden user")
	}
	return "[Forwarded from " + from + "]:"
}

// jsStr is `${v || ""}`.
func jsStr(v any) string {
	if !jsTruthy(v) {
		return ""
	}
	return jsonx.ToString(v)
}

// jsOr is `${v || def}`.
func jsOr(v any, def string) string {
	if !jsTruthy(v) {
		return def
	}
	return jsonx.ToString(v)
}
