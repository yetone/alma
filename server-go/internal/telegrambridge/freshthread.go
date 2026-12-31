package telegrambridge

import (
	"errors"
	"strconv"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/msgindex"
	"github.com/yetone/alma/server-go/internal/msgtree"
	"github.com/yetone/alma/server-go/internal/recovery"
)

// G42: the string-too-long recovery's storage half
// (MessageBridge.freshThreadForTooLong) done here: a fresh thread with the
// old title and model, the chat's mapping moved to it, and the user's
// message added when there is one to retry.

// freshThread is the 'fresh-thread' call: Go's own when the thread ops are
// Go's and a message's time clues can be read here, else Node's.
func (b *Bot) freshThread(threadID string, chatID int64, userMessageText string) (any, error) {
	if threadsInGo() && b.s.cfg.TimeClues != nil {
		if v, err := b.goFreshThread(threadID, chatID, userMessageText); !errors.Is(err, errThreadsNode) {
			return v, err
		}
	}
	var umt any
	if userMessageText != "" {
		umt = userMessageText
	}
	return b.call("fresh-thread", obj("threadId", threadID, "chatId", chatID, "userMessageText", umt))
}

func (b *Bot) goFreshThread(threadID string, chatID int64, userMessageText string) (any, error) {
	db, err := b.db()
	if err != nil {
		return nil, errThreadsNode
	}
	// getChannelMappingsByThreadId(threadId).find(…): the same query, the
	// first active Telegram mapping of this chat.
	rows, err := db.Query(`SELECT "platform", "external_chat_id", "external_user_id", "is_active" FROM "channel_mappings" WHERE "channel_mappings"."thread_id" = ?`, threadID)
	if err != nil {
		return nil, err
	}
	chatKey := strconv.FormatInt(chatID, 10)
	found := false
	var userID string
	for rows.Next() {
		var plat, chat string
		var user *string
		var active *int64
		if err := rows.Scan(&plat, &chat, &user, &active); err != nil {
			rows.Close()
			return nil, err
		}
		if plat == b.mappingPlatform() && active != nil && *active == 1 && chat == chatKey {
			found = true
			if user != nil {
				userID = *user
			}
			break
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if !found {
		return nil, errors.New("No active Telegram mapping for this generation")
	}
	old, err := b.thread(threadID)
	if err != nil {
		return nil, err
	}
	title := "Chat (recovered)"
	var model any
	if old != nil {
		if old.title.Valid && old.title.String != "" {
			title = old.title.String
		}
		if old.model.Valid && old.model.String != "" {
			model = old.model.String
		}
	}
	newID, err := b.createThread(title, model, nil, nil)
	if err != nil {
		return nil, err
	}
	if err := b.setActiveThread(chatKey, userID, newID); err != nil {
		return nil, err
	}
	if userMessageText != "" {
		if err := b.addUserMessage(newID, userMessageText); err != nil {
			return nil, err
		}
	}
	return obj("threadId", newID, "model", model), nil
}

// addUserMessage is addMessage(threadId, {id: `msg-${Date.now()}`, role:
// 'user', parts: [{type: 'text', text}]}, {appendToActivePath: true}): the
// row, then its FTS entry and reference links, then its time clues.
func (b *Bot) addUserMessage(threadID, text string) error {
	db, err := b.db()
	if err != nil {
		return err
	}
	uiID := "msg-" + strconv.FormatInt(time.Now().UnixMilli(), 10)
	id := threadID + "--" + uiID
	msg := obj("id", uiID, "role", "user", "parts", []any{obj("type", "text", "text", text)})
	participation := !recovery.EnvelopeText(text)
	ctx, cancel := b.opCtx()
	defer cancel()
	if err := msgtree.Insert(ctx, db, msgtree.Request{
		ThreadID:           threadID,
		Row:                msgtree.Row{ID: id, Message: jsonx.MarshalString(msg), Metadata: "{}", SlotID: id},
		AppendToActivePath: true,
		UserParticipation:  participation,
		Role:               "user",
	}); err != nil {
		return err
	}
	if err := msgindex.Reindex(ctx, db, id, time.Now()); err != nil {
		b.logf("fresh-thread index %s: %v", id, err)
	}
	if participation {
		if err := b.s.cfg.TimeClues(ctx, id); err != nil {
			b.logf("fresh-thread time clues %s: %v", id, err)
		}
	}
	return nil
}
