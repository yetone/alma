package telegrambridge

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/chanbind"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/providers"
	"github.com/yetone/alma/server-go/internal/schema"
	"github.com/yetone/alma/server-go/internal/store"
	"github.com/yetone/alma/server-go/internal/telegram"
)

func TestTelegramAccountsLifecycle(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	rig := &ownedRig{settings: `{"telegram":{"enabled":true,"botToken":"legacy","accounts":[
		{"botId":"trader","botToken":"second","enabled":true,"allowedUserIds":["42"]},
		{"botId":"duplicate","botToken":"legacy","enabled":true},
		{"botId":"invalid","botToken":"invalid","enabled":true,"allowedUserIds":[42]},
		{"botId":"off","botToken":"off","enabled":false}]}}`}
	cfg := rig.cfg(t, &rtLog{}, &sendRec{})
	polls := map[string]string{}
	cfg.Poll = func(id, token string) error { polls[id] = token; return nil }
	cfg.StopPoll = func(id string) { delete(polls, id) }
	cfg.Polling = nil
	s := New(cfg)
	defer s.Close()
	s.Boot()
	const id = OwnedID + ":trader"
	if len(polls) != 2 || polls[OwnedID] != "legacy" || polls[id] != "second" || !s.Claim(id, nil) {
		t.Fatal("expected exactly the two distinct enabled accounts")
	}
	main, trader := s.owned(), s.bot(id)
	if trader.own.gate.path == main.own.gate.path || trader.ledger() == main.ledger() || trader.dir == main.dir {
		t.Fatal("group invitations shared")
	}
	rig.settings = `{"telegram":{"enabled":true,"botToken":"legacy","accounts":[{"botId":"trader","botToken":"rotated","enabled":true}]}}`
	s.Restart()
	if main != s.owned() || trader.ctx.Err() == nil || polls[id] != "rotated" {
		t.Fatal("token rotation affected wrong account")
	}
	trader = s.bot(id)
	rig.settings = `{"telegram":{"enabled":false,"accounts":[{"botId":"trader","botToken":"rotated","enabled":true}]}}`
	s.Restart()
	if s.owned() != nil || s.bot(id) != trader || len(polls) != 1 {
		t.Fatal("main switch disabled extra account")
	}
	rig.settings = `{"telegram":{"accounts":[]}}`
	s.Restart()
	if len(polls) != 0 || s.bot(id) != nil || trader.ctx.Err() == nil {
		t.Fatal("removed poll still running")
	}
}

// Same Telegram user, two BotFather accounts. Exercise intake, mapping,
// WS generation, steering and the actual Bot API send, without a live token.
func TestTelegramAccountDM(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), store.DBFile)
	if _, err := schema.Migrate(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, id := range []string{"alma", "dm", "group"} {
		if _, err := db.Exec("INSERT INTO chat_threads (id,title,created_at,updated_at,model) VALUES (?,?,'c','u','p:thread')", id, id); err != nil {
			t.Fatal(err)
		}
	}
	rig := &ownedRig{settings: `{"telegram":{"enabled":true,"botToken":"legacy","defaultModel":"p:main","accounts":[{"botId":"trader","botToken":"second","enabled":true,"allowedUserIds":["42"],"defaultModel":"p:extra","reasoningEffort":"high"}]}}`}
	send := &sendRec{reply: func(string) (any, error) { return obj("ok", true, "result", obj("message_id", float64(51))), nil }}
	cfg := rig.cfg(t, &rtLog{}, send)
	cfg.DB = func() *sql.DB { return db }
	cfg.PendingRoutes = func() bool { return true }
	cfg.SendForm = func(context.Context, string, string, string, []byte) (any, error) { return nil, ErrSendDefer }
	cfg.MutateSettings = func(ctx context.Context, fn func(*jsonx.Object) error) error {
		current, err := cfg.Settings(ctx)
		if err != nil {
			return err
		}
		if err := fn(current); err != nil {
			return err
		}
		rig.mu.Lock()
		defer rig.mu.Unlock()
		rig.settings = jsonx.MarshalString(current)
		return nil
	}
	cfg.AccountBot = func(_ context.Context, id string) (chanbind.Binding, bool) {
		return chanbind.Binding{BotID: id, BotName: "Trader", ThreadID: "dm", Model: "p:profile"}, id == "trader"
	}
	cfg.ResolveGroupBot = func(_ context.Context, platform, chat, text string) (string, string, string, bool) {
		return "joined", "p:joined", "Joined", platform == "telegram" && chat == "-55"
	}
	s := New(cfg)
	defer s.Close()
	s.Boot()
	b := s.bot(OwnedID + ":trader")
	if b == nil {
		t.Fatal("no trader")
	}
	b.wsMu.Lock()
	b.wsOpen = true
	b.wsMu.Unlock()
	if err := s.owned().setActiveThread("42", "42", "alma"); err != nil {
		t.Fatal(err)
	}
	if err := b.setActiveThread("-55", "group", "group"); err != nil {
		t.Fatal(err)
	}
	next := func(typ, thread, bot, model string) {
		t.Helper()
		select {
		case raw := <-b.wsOut:
			frame := parsed(t, string(raw))
			v := get(frame, "data")
			if get(frame, "type") != typ || get(v, "threadId") != thread || get(v, "botId") != bot || get(v, "model") != model || get(v, "reasoningEffort") != "high" {
				t.Fatalf("wrong turn: %v %v %v %v %v", get(frame, "type"), get(v, "threadId"), get(v, "botId"), get(v, "model"), get(v, "reasoningEffort"))
			}
		case <-time.After(3 * time.Second):
			t.Fatal("no generation")
		}
	}
	s.HandleUpdate(b.id, parsed(t, `{"message":{"chat":{"id":7,"type":"private"},"from":{"id":7},"text":"stranger"}}`))
	waitFor(t, "refusal from trader", func() bool {
		return strings.Contains(strings.Join(send.calls0(), ""), b.id+` sendMessage {"chat_id":7`)
	})
	update := parsed(t, `{"message":{"chat":{"id":42,"type":"private"},"from":{"id":42},"text":"hello"}}`)
	s.HandleUpdate(b.id, update)
	s.HandleUpdate(b.id, update)
	next("generate_response", "dm", "trader", "p:extra")
	next("steer_generation", "dm", "trader", "p:extra")
	if id, ok, _ := s.owned().activeMapping("42", "42"); !ok || id != "alma" {
		t.Fatal("main chat overwritten")
	}
	if id, ok, _ := b.activeMapping("42", "42"); !ok || id != "dm" {
		t.Fatal("missing DM attachment")
	}
	if out, ok := s.ChatSend(context.Background(), obj("kind", "text", "threadId", "dm", "chatId", float64(42), "text", "tool reply")); !ok || get(out, "sent") != true {
		t.Fatal("thread-scoped send failed")
	}
	if !strings.Contains(strings.Join(send.calls0(), ""), b.id+` sendMessage {"chat_id":42,"text":"tool reply"`) {
		t.Fatal("tool send used wrong token")
	}
	// The user could have attached a chat on the original account to
	// this bot too. Its broadcast fallback must not repeat this reply.
	if err := s.owned().setActiveThread("99", "99", "dm"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.owned().mappedChatID("dm"); err != nil || ok {
		t.Fatal("ambiguous fallback")
	}
	for _, bot := range []*Bot{s.owned(), b} {
		bot.handleWsMessage(parsed(t, `{"type":"message_added","data":{"threadId":"dm","id":"a","message":{"role":"assistant","parts":[{"type":"text","text":"from trader"}]}}}`))
		bot.handleWsMessage(parsed(t, `{"type":"generation_completed","data":{"threadId":"dm","assistantMessageId":"a","source":"telegram"}}`))
	}
	waitFor(t, "trader reply", func() bool {
		return strings.Contains(strings.Join(send.calls0(), ""), b.id+` sendMessage {"chat_id":42,"text":"from trader"`)
	})
	waitFor(t, "completion", func() bool { b.mu.Lock(); defer b.mu.Unlock(); return b.gens["dm"] == nil })
	if err := b.command(42, 42, "new", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := b.pickerCall("set-default-model", obj("model", "p:updated")); err != nil {
		t.Fatal(err)
	}
	if s.owned().currentModel() != "p:main" {
		t.Fatal("picker changed primary model")
	}
	s.HandleUpdate(b.id, update)
	next("generate_response", "dm", "trader", "p:updated")
	b.handleMessage(inboundMessage{chatID: -55, userID: 42, text: "hello group"})
	next("generate_response", "group", "joined", "p:joined")
	for _, call := range send.calls0() {
		if strings.HasPrefix(call, OwnedID+" sendMessage") {
			t.Fatal("reply leaked to main account")
		}
	}
	missing := newBot(s, "gone")
	defer missing.stop()
	missing.own = &ownedState{account: obj("botId", "gone")}
	if _, _, _, err := missing.getOrCreateMapping("42", "42", nil, nil); err == nil {
		t.Fatal("missing bot fell through to another thread")
	}
}

// Run the production polling and send transport against a fake Bot API.
// Even the update ID and message ID are identical on the two accounts.
func TestTelegramAccountPollTransport(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	rig := &ownedRig{settings: `{"telegram":{"enabled":true,"botToken":"first","accounts":[{"botId":"trader","botToken":"second","enabled":true,"allowedUserIds":["42"]}]}}`}
	cfg := rig.cfg(t, &rtLog{}, &sendRec{})
	cfg.AccountBot = func(_ context.Context, id string) (chanbind.Binding, bool) {
		return chanbind.Binding{BotID: id, BotName: "Trader", ThreadID: "dm"}, id == "trader"
	}
	var s *Service
	replies := make(chan bool, 4)
	rt := telegram.New(telegram.Config{
		Claim:  func(id string, u any) bool { return s.Claim(id, u) },
		Handle: func(id string, u any) { s.HandleUpdate(id, u) },
		Fetch: func(ctx context.Context, _, _, url string, _ []providers.Header, body []byte) (*providers.FetchResult, error) {
			switch {
			case strings.HasSuffix(url, "/getUpdates"):
				if !strings.Contains(string(body), `"offset":0,`) {
					<-ctx.Done()
					return nil, ctx.Err()
				}
				return &providers.FetchResult{Status: 200, Body: []byte(`{"ok":true,"result":[{"update_id":11,"message":{"chat":{"id":42,"type":"private"},"from":{"id":42},"message_id":5,"text":"/start"}}]}`)}, nil
			case strings.HasSuffix(url, "/sendMessage"):
				correct := strings.HasSuffix(url, "/botfirst/sendMessage") && strings.Contains(string(body), "Welcome to Alma") ||
					strings.HasSuffix(url, "/botsecond/sendMessage") && strings.Contains(string(body), "Trader")
				replies <- correct
			}
			return &providers.FetchResult{Status: 200, Body: []byte(`{"ok":true,"result":{"message_id":6}}`)}, nil
		},
	})
	defer rt.Close()
	cfg.Poll, cfg.Polling, cfg.StopPoll, cfg.Send = rt.StartOwned, rt.Polling, rt.Stop, rt.Send
	s = New(cfg)
	defer s.Close()
	s.Boot()
	for range 2 {
		select {
		case correct := <-replies:
			if !correct {
				t.Fatal("reply used wrong Bot API account")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("did not receive both replies")
		}
	}

	// The API returns before recordSentText finishes writing the chat log.
	for _, id := range []string{OwnedID, OwnedID + ":trader"} {
		l := s.bot(id).ledger()
		waitFor(t, "each account's reply log", func() bool {
			l.mu.Lock()
			defer l.mu.Unlock()
			return l.lastReply[42] != nil
		})
	}
}
