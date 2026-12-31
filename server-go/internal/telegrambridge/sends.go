package telegrambridge

import (
	"context"
	"errors"
	"time"
	"unicode/utf16"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// The brain's Bot API sends (G13d): TelegramBot.sendMessage,
// sendMessageWithInlineKeyboard, editMessageWithInlineKeyboard,
// answerCallbackQuery, sendChatAction and setReaction (telegram-bot.ts),
// composed and sent here with the bot's token from Go's poll
// (Config.Send), where Node's bot answered {op:'bridge', call:'bot'}.
//
// A group's send reads TelegramBot.activeTopicId (the topic the group last
// wrote in) and a group reply goes into the history and the group log
// (G13f): those are Go's with the group metadata (groupmeta.go), else the
// group's sends stay Node's. A parse mode is sent, and a rejected one is
// retried as plain text, as Node does. Every send stays Node's when Go has no poll for
// the bot or cannot make the request (ErrSendDefer), when the ledger or
// the chat logs are Node's (sendMessage writes both), and with
// ALMA_NODE_TG_SEND=1 or the channel's kill switch (nodeChannel).

// EnvNodeSend keeps the brain's sends in Node's TelegramBot.
const EnvNodeSend = "ALMA_NODE_TG_SEND"

// ErrSendDefer from Config.Send: Node is to send it.
var ErrSendDefer = errors.New("telegram send: defer to Node")

func sendsInGo() bool { return !nodeChannel() && !nodeKeeps(EnvNodeSend) }

// truncateTelegramText is TelegramBot.truncateTelegramText(text, 4096):
// the first 4096 code points.
func truncateTelegramText(text string) string {
	n := 0
	for i := range text {
		if n == 4096 {
			return text[:i]
		}
		n++
	}
	return text
}

// sub16 is text.substring(0, n) (UTF-16 units; a cut pair's half is
// written as U+FFFD, as Node's utf-8 file write does).
func sub16(text string, n int) string {
	u := utf16.Encode([]rune(text))
	if len(u) <= n {
		return text
	}
	return string(utf16.Decode(u[:n]))
}

// argNum is a numeric argument as the brain passed it (int64 or a JSON
// number); ok is false for anything else.
func argNum(v any) (float64, bool) {
	switch x := v.(type) {
	case int64:
		return float64(x), true
	case int:
		return float64(x), true
	case float64:
		return x, true
	}
	return 0, false
}

// argTruthy is jsTruthy for an argument (int64 included).
func argTruthy(v any) bool {
	if f, ok := argNum(v); ok {
		return f != 0 && f == f
	}
	return jsTruthy(v)
}

// setDef sets k unless v is undefined (a nil argument: JSON.stringify
// leaves the key out).
func setDef(o *jsonx.Object, k string, v any) *jsonx.Object {
	if v != nil {
		o.Set(k, v)
	}
	return o
}

// sendGo makes one request; deferred when Node is to send it.
func (b *Bot) sendGo(method string, body *jsonx.Object) (v any, deferred bool, err error) {
	ctx, cancel := context.WithTimeout(b.ctx, 2*time.Minute)
	defer cancel()
	v, err = b.s.cfg.Send(ctx, b.id, method, jsonx.Marshal(body))
	if errors.Is(err, ErrSendDefer) {
		return nil, true, nil
	}
	return v, false, err
}

// splitTelegramPlainText splits text into chunks of at most maxRunes Unicode
// code points, preferring newline boundaries when possible.
func splitTelegramPlainText(text string, maxRunes int) []string {
	if maxRunes <= 0 {
		maxRunes = 4096
	}
	return splitRunes(text, maxRunes)
}

func (b *Bot) recordSentText(chat float64, text string, mid any) {
	l := b.ledger()
	if l == nil {
		return
	}
	if chat < 0 {
		// addToGroupHistory(chatId, 'Alma', text.substring(0, 200), true, undefined, true, undefined, mid)
		short := sub16(text, 200)
		in := obj("from", "Alma", "text", short, "isBot", true)
		if mid != nil {
			in.Set("messageId", mid)
		}
		l.add(int64(chat), in)
		if b.groups != nil {
			b.groups.added(int64(chat), "Alma", short, true, nil, true, nil, float64(nowMS()), mid)
		}
	} else {
		line := obj("chatId", chat, "from", "Alma", "text", sub16(text, 500), "isBot", true, "timestamp", float64(nowMS()))
		if mid != nil {
			line.Set("messageId", mid)
		}
		b.chatLog(line)
	}
	l.replied(int64(chat))
}

func (b *Bot) sendRichChunks(chat float64, richMsgs []*jsonx.Object, replyTo, tid, replyMarkup any) (lastMid any, deferred bool, sentAny bool) {
	for i, rm := range richMsgs {
		body := obj("chat_id", chat, "rich_message", rm)
		if i == 0 && argTruthy(replyTo) {
			body.Set("reply_parameters", obj("message_id", replyTo))
		}
		if argTruthy(tid) {
			body.Set("message_thread_id", tid)
		}
		if i == len(richMsgs)-1 && replyMarkup != nil {
			body.Set("reply_markup", replyMarkup)
		}
		v, def, err := b.sendGo("sendRichMessage", body)
		if def {
			if !sentAny {
				return nil, true, false
			}
			return lastMid, false, true
		}
		if err == nil && jsTruthy(get(v, "ok")) && jsTruthy(get(v, "result")) {
			lastMid = get(v, "result", "message_id")
			sentAny = true
			continue
		}
		reason := "unknown error"
		if err != nil {
			reason = err.Error()
		} else if desc := str(get(v, "description")); desc != "" {
			reason = desc
		}
		b.s.cfg.Logf("[TelegramBot] sendRichMessage failed for chat %v (%s), falling back to sendMessage", chat, reason)
		if !sentAny {
			return nil, false, false
		}
		// Earlier chunks already went out; deliver this remaining chunk as plain text so nothing is lost.
		plain := richMessageText(rm)
		if plain == "" {
			continue
		}
		for _, part := range splitTelegramPlainText(plain, 4096) {
			fb := obj("chat_id", chat, "text", part)
			if argTruthy(tid) {
				fb.Set("message_thread_id", tid)
			}
			if i == len(richMsgs)-1 && replyMarkup != nil {
				fb.Set("reply_markup", replyMarkup)
			}
			fv, _, ferr := b.sendGo("sendMessage", fb)
			if ferr == nil && jsTruthy(get(fv, "ok")) && jsTruthy(get(fv, "result")) {
				lastMid = get(fv, "result", "message_id")
			}
		}
	}
	return lastMid, false, sentAny
}

// goBotCall answers botCall(method, args...) from Go; handled is false
// when Node's bot is to answer it.
func (b *Bot) goBotCall(method string, args []any) (result any, handled bool, err error) {
	if b.s.cfg.Send == nil || !sendsInGo() {
		return nil, false, nil
	}
	arg := func(i int) any {
		if i < len(args) {
			return args[i]
		}
		return nil
	}
	chat, chatOK := argNum(arg(0))
	// topic is `messageThreadId || this.activeTopicId.get(chatId)`; ok is
	// false when a group's topic is Node's.
	topic := func(given any) (any, bool) {
		if argTruthy(given) {
			return given, true
		}
		if chat >= 0 {
			return nil, true // activeTopicId holds groups only
		}
		if b.groups == nil {
			return nil, false
		}
		return b.groups.topic(int64(chat)), true
	}
	switch method {
	case "sendRichMessage": // (chatId, richMessage, replyToMessageId, messageThreadId, replyMarkup, logText)
		richMsg, isObj := jsonx.AsObject(arg(1))
		l := b.ledger()
		if !chatOK || chat == 0 || !isObj || l == nil || (chat > 0 && !chatLogInGo()) || (chat < 0 && b.groups == nil) {
			return nil, false, nil
		}
		tid, ok := topic(arg(3))
		if !ok {
			return nil, false, nil
		}
		body := obj("chat_id", chat, "rich_message", richMsg)
		if r := arg(2); argTruthy(r) {
			body.Set("reply_parameters", obj("message_id", r))
		}
		if argTruthy(tid) {
			body.Set("message_thread_id", tid)
		}
		if rm := arg(4); rm != nil {
			body.Set("reply_markup", rm)
		}
		v, deferred, err := b.sendGo("sendRichMessage", body)
		if deferred {
			return nil, false, nil
		}
		if err != nil {
			return nil, true, err
		}
		if jsTruthy(get(v, "ok")) && jsTruthy(get(v, "result")) {
			mid := get(v, "result", "message_id")
			logText := str(arg(5))
			if logText == "" {
				logText = richMessageText(richMsg)
			}
			b.recordSentText(chat, logText, mid)
			return mid, true, nil
		}
		return nil, true, nil
	case "sendMessage": // (chatId, text, parseMode, replyToMessageId, messageThreadId)
		text, isStr := arg(1).(string)
		l := b.ledger()
		if !chatOK || chat == 0 || !isStr || l == nil || (chat > 0 && !chatLogInGo()) || (chat < 0 && b.groups == nil) {
			return nil, false, nil
		}
		tid, ok := topic(arg(4))
		if !ok {
			return nil, false, nil
		}
		parseMode := arg(2)
		replyTo := arg(3)

		// Bot API 10.1: automatically convert Markdown with rich formatting (tables,
		// headings, code blocks, lists, quotes, dividers, inline styles) into native
		// sendRichMessage, falling back cleanly to plain sendMessage on any error.
		richFallback := false
		if !argTruthy(parseMode) && shouldSendAsRichMessage(text) {
			richMsgs := markdownToRichMessages(text)
			if len(richMsgs) > 0 {
				mid, deferred, sentAny := b.sendRichChunks(chat, richMsgs, replyTo, tid, nil)
				if deferred {
					return nil, false, nil
				}
				if sentAny {
					b.recordSentText(chat, text, mid)
					return mid, true, nil
				}
				richFallback = true
			}
		}

		if richFallback {
			parts := splitTelegramPlainText(text, 4096)
			if len(parts) > 1 {
				var lastMid any
				for idx, part := range parts {
					body := obj("chat_id", chat, "text", part)
					if idx == 0 && argTruthy(replyTo) {
						body.Set("reply_parameters", obj("message_id", replyTo))
					}
					if argTruthy(tid) {
						body.Set("message_thread_id", tid)
					}
					v, deferred, err := b.sendGo("sendMessage", body)
					if deferred {
						if idx == 0 {
							return nil, false, nil
						}
						break
					}
					if err != nil {
						if lastMid != nil {
							break
						}
						return nil, true, err
					}
					if jsTruthy(get(v, "ok")) && jsTruthy(get(v, "result")) {
						lastMid = get(v, "result", "message_id")
					}
				}
				if lastMid != nil {
					b.recordSentText(chat, text, lastMid)
					return lastMid, true, nil
				}
				return nil, true, nil
			}
		}

		prepared := truncateTelegramText(text)
		body := obj("chat_id", chat, "text", prepared)
		if argTruthy(parseMode) {
			body.Set("parse_mode", parseMode)
		}
		if argTruthy(replyTo) {
			body.Set("reply_parameters", obj("message_id", replyTo))
		}
		if argTruthy(tid) {
			body.Set("message_thread_id", tid)
		}
		v, deferred, err := b.sendGo("sendMessage", body)
		if deferred {
			return nil, false, nil
		}
		if err != nil {
			return nil, true, err
		}
		if !jsTruthy(get(v, "ok")) || !jsTruthy(get(v, "result")) {
			if !argTruthy(parseMode) || jsTruthy(get(v, "ok")) {
				return nil, true, nil
			}
			// A rejected parse mode: plain text, no reply, nothing logged.
			retry := obj("chat_id", chat, "text", prepared)
			if argTruthy(tid) {
				retry.Set("message_thread_id", tid)
			}
			rv, _, err := b.sendGo("sendMessage", retry)
			if err != nil {
				return nil, true, err
			}
			if jsTruthy(get(rv, "ok")) && jsTruthy(get(rv, "result")) {
				return get(rv, "result", "message_id"), true, nil
			}
			return nil, true, nil
		}
		mid := get(v, "result", "message_id")
		b.recordSentText(chat, prepared, mid)
		return mid, true, nil
	case "sendMessageWithInlineKeyboard": // (chatId, text, inlineKeyboard, parseMode)
		text, isStr := arg(1).(string)
		tid, ok := topic(nil)
		if !chatOK || !isStr || !ok {
			return nil, false, nil
		}
		replyMarkup := setDef(obj(), "inline_keyboard", arg(2))
		if !argTruthy(arg(3)) && shouldSendAsRichMessage(text) {
			richMsgs := markdownToRichMessages(text)
			if len(richMsgs) == 1 {
				mid, deferred, sentAny := b.sendRichChunks(chat, richMsgs, nil, tid, replyMarkup)
				if deferred {
					return nil, false, nil
				}
				if sentAny {
					return mid, true, nil
				}
			}
		}
		body := obj("chat_id", chat, "text", truncateTelegramText(text), "reply_markup", replyMarkup)
		if argTruthy(arg(3)) {
			body.Set("parse_mode", arg(3))
		}
		if argTruthy(tid) {
			body.Set("message_thread_id", tid)
		}
		v, deferred, err := b.sendGo("sendMessage", body)
		if deferred {
			return nil, false, nil
		}
		if err != nil {
			return nil, true, err
		}
		if jsTruthy(get(v, "ok")) && jsTruthy(get(v, "result")) {
			return get(v, "result", "message_id"), true, nil
		}
		return nil, true, nil
	case "editMessageWithInlineKeyboard": // (chatId, messageId, text, inlineKeyboard, parseMode)
		text, isStr := arg(2).(string)
		if !chatOK || !isStr {
			return nil, false, nil
		}
		body := setDef(obj("chat_id", chat), "message_id", arg(1))
		body.Set("text", truncateTelegramText(text))
		body.Set("reply_markup", setDef(obj(), "inline_keyboard", arg(3)))
		if argTruthy(arg(4)) {
			body.Set("parse_mode", arg(4))
		}
		v, deferred, err := b.sendGo("editMessageText", body)
		if deferred {
			return nil, false, nil
		}
		if err != nil {
			return nil, true, err
		}
		return get(v, "ok"), true, nil
	case "answerCallbackQuery": // (callbackQueryId, text)
		body := setDef(setDef(obj(), "callback_query_id", arg(0)), "text", arg(1))
		_, deferred, err := b.sendGo("answerCallbackQuery", body)
		if deferred {
			return nil, false, nil
		}
		return nil, true, err
	case "sendChatAction": // (chatId, action, messageThreadId): errors swallowed
		action, isStr := arg(1).(string)
		if arg(1) == nil {
			action, isStr = "typing", true
		}
		tid, ok := topic(arg(2))
		if !chatOK || !isStr || !ok {
			return nil, false, nil
		}
		body := obj("chat_id", chat, "action", action)
		if argTruthy(tid) {
			body.Set("message_thread_id", tid)
		}
		if _, deferred, _ := b.sendGo("sendChatAction", body); deferred {
			return nil, false, nil
		}
		return nil, true, nil
	case "setReaction": // (chatId, messageId, emoji): false on any failure
		if !chatOK {
			return nil, false, nil
		}
		body := setDef(obj("chat_id", chat), "message_id", arg(1))
		body.Set("reaction", []any{setDef(obj("type", "emoji"), "emoji", arg(2))})
		v, deferred, err := b.sendGo("setMessageReaction", body)
		if deferred {
			return nil, false, nil
		}
		if err != nil {
			return false, true, nil
		}
		if ok := get(v, "ok"); ok != nil {
			return ok, true, nil
		}
		return false, true, nil
	}
	return nil, false, nil
}
