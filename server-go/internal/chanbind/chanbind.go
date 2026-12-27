// Package chanbind is a channel's partner binding: a Telegram, Discord,
// Feishu/Lark or WeChat chat that belongs to one bot. Every message from a
// bound chat lands in that bot's DM thread (its main conversation in the
// Alma app) instead of a thread of the chat's own, so the user can talk to
// the same partner in the app, then in Feishu, then in WeChat, and it is one
// conversation with one context (X/Discord: Ari_Yin_).
//
// The chat's mapping points at the DM thread as an attached mapping, the
// same as /continue: the thread stays the app's (its workspace and model are
// left alone, a busy turn is steered rather than forked), and only the
// chat's own turns are answered in the chat.
package chanbind

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/yetone/alma/server-go/internal/channelcontinue"
)

// Binding is the bot a chat belongs to and the thread its messages go to.
type Binding struct {
	BotID    string
	BotName  string
	ThreadID string
	// Model is the bot's own model, empty when it follows the default.
	Model string
}

// Resolver finds the binding of a chat (platform: telegram, discord,
// feishu, lark or weixin); ok=false when the chat belongs to no bot.
type Resolver func(ctx context.Context, platform, chatID string) (Binding, bool)

// Platforms are the channels a chat can be bound from.
var Platforms = []string{"telegram", "discord", "feishu", "lark", "weixin"}

// ValidPlatform reports whether p is one of Platforms.
func ValidPlatform(p string) bool {
	for _, v := range Platforms {
		if v == p {
			return true
		}
	}
	return false
}

// Route points the chat's mapping key (chatID, userID) at the bound thread,
// attached, unless it already is; it returns the thread.
func Route(ctx context.Context, db *sql.DB, platform, chatID, userID string, b Binding) (string, error) {
	if db == nil {
		return "", errors.New("database not open")
	}
	if b.ThreadID == "" {
		return "", errors.New("binding has no thread")
	}
	var cur string
	var attached int
	err := db.QueryRowContext(ctx, `SELECT thread_id, COALESCE(attached, 0) FROM channel_mappings WHERE platform = ? AND external_chat_id = ? AND external_user_id = ? AND is_active = 1`,
		platform, chatID, userID).Scan(&cur, &attached)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if err == nil && cur == b.ThreadID && attached == 1 {
		return cur, nil
	}
	if err := channelcontinue.Attach(ctx, db, platform, chatID, userID, b.ThreadID); err != nil {
		return "", err
	}
	return b.ThreadID, nil
}

// Release lets go of a chat that was unbound: its mappings onto the bot's
// thread are deactivated, and each sender key goes back to the thread it
// had before the binding (its latest own mapping), or to a new one on its
// next message.
func Release(ctx context.Context, db *sql.DB, platform, chatID, threadID string) error {
	if db == nil || threadID == "" {
		return nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := ReleaseTx(ctx, tx, platform, chatID, threadID); err != nil {
		return err
	}
	return tx.Commit()
}

// ReleaseTx is Release inside the caller's transaction, so a bot's channel
// bindings are let go in the same transaction that deletes the bot.
func ReleaseTx(ctx context.Context, tx *sql.Tx, platform, chatID, threadID string) error {
	if tx == nil || threadID == "" {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT external_user_id FROM channel_mappings WHERE platform = ? AND external_chat_id = ? AND thread_id = ? AND is_active = 1`,
		platform, chatID, threadID)
	if err != nil {
		return err
	}
	var users []string
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			rows.Close()
			return err
		}
		users = append(users, u)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	for _, u := range users {
		if _, err := tx.ExecContext(ctx, `UPDATE channel_mappings SET is_active = 0, updated_at = ? WHERE platform = ? AND external_chat_id = ? AND external_user_id = ? AND thread_id = ?`,
			now, platform, chatID, u, threadID); err != nil {
			return err
		}
		var prev string
		err := tx.QueryRowContext(ctx, `SELECT m.id FROM channel_mappings m JOIN chat_threads t ON t.id = m.thread_id
			WHERE m.platform = ? AND m.external_chat_id = ? AND m.external_user_id = ? AND m.thread_id != ? AND COALESCE(m.attached, 0) = 0
			ORDER BY m.updated_at DESC LIMIT 1`, platform, chatID, u, threadID).Scan(&prev)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE channel_mappings SET is_active = 1, updated_at = ? WHERE id = ?`, now, prev); err != nil {
			return err
		}
	}
	return nil
}

// LockedReply answers a command that would move a bound chat to another
// thread (/new, /thread, /continue): the chat stays with its partner.
func LockedReply(l channelcontinue.Lang, botName string) string {
	if l == channelcontinue.EN {
		return "This chat belongs to " + botName + ": it continues the same conversation you have with " + botName + " in the Alma app. To start a separate conversation here, unbind the chat in Alma (Settings → Bots & Rooms → " + botName + ")."
	}
	return "这个会话属于「" + botName + "」，和 Alma 里跟它的主对话是同一段上下文。要在这里另开对话，请先在 Alma 里解除绑定（设置 → 机器人与房间 → " + botName + "）。"
}
