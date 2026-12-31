package telegrambridge

import (
	"os"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// Update preprocessing (TelegramBot.handleUpdate) moves here slice by
// slice. Go's getUpdates poll (internal/telegram) asks Claim about each
// update of a bot whose brain is Go's; a claimed update still goes to Node,
// which keeps the transport (offset, the seen set) but skips handleUpdate,
// and Go then runs HandleUpdate for it. Each slice has its own kill switch,
// read from Go's env (server-go/PLAN.md "Telegram handleUpdate in Go").

// EnvNodeCallback keeps callback_query routing in Node's handleUpdate.
const EnvNodeCallback = "ALMA_NODE_TG_CALLBACK"

func nodeKeeps(env string) bool { return os.Getenv(env) == "1" }

// Claim reports whether Go preprocesses this update of brain's bot.
func (s *Service) Claim(brain string, update any) bool {
	b := s.bot(brain)
	if brain == OwnedID || (b != nil && b.own != nil) {
		// Go's own bot (owned.go) takes every update; none goes to Node's
		// poll handler, which has no bot under this id.
		return true
	}
	if b == nil {
		// No Go bot under that id: Node's handleUpdate posts it, and the
		// brain answers 410 as before.
		return false
	}
	if get(update, "callback_query") != nil {
		return !nodeKeeps(EnvNodeCallback)
	}
	return false
}

// HandleUpdate runs one claimed update (Node had not seen it).
func (s *Service) HandleUpdate(brain string, update any) {
	b := s.bot(brain)
	if b == nil {
		return
	}
	if b.own != nil {
		b.enqueue(update)
		return
	}
	if cq := get(update, "callback_query"); cq != nil {
		s.callbackQuery(b, cq)
	}
}

// callbackQuery is handleUpdate's first branch: an inline keyboard press
// with a chat and data goes to the brain's handleCallbackQuery (on its
// own, as Node's fire-and-forget onCallbackQuery post); anything else is
// dropped.
func (s *Service) callbackQuery(b *Bot, cq any) {
	chatID := get(cq, "message", "chat", "id")
	data := get(cq, "data")
	if !jsTruthy(chatID) || !jsTruthy(data) {
		return
	}
	id := jsonx.ToString(get(cq, "id"))
	s.cfg.Logf("[TelegramBrain] callback_query %s handled in Go", id)
	go func() {
		defer func() {
			if p := recover(); p != nil {
				s.cfg.Logf("[TelegramBrain] callback handler panic: %v", p)
			}
		}()
		b.handleCallbackQuery(id, num(chatID), str(data), num(get(cq, "message", "message_id")))
	}()
}

// jsTruthy is JavaScript's truthiness for a JSON value.
func jsTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0 && x == x
	case string:
		return x != ""
	}
	return true
}
