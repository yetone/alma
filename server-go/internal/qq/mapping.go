package qq

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/yetone/alma/server-go/internal/chanbind"
	"github.com/yetone/alma/server-go/internal/channelcontinue"
	"github.com/yetone/alma/server-go/internal/chanops"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

const qqHelpText = "/new — 开始新对话 (Start a new conversation)\n/stop — 停止当前回复 (Stop generation)\n/help — 显示帮助 (Show this help)"

// parseChatID splits a canonical chatId ("c2c:<openid>" or "group:<openid>")
// into its ChatScope and raw openid.
func parseChatID(chatID string) (ChatScope, string) {
	if id, ok := strings.CutPrefix(chatID, "group:"); ok && id != "" {
		return ScopeGroup, id
	}
	if id, ok := strings.CutPrefix(chatID, "c2c:"); ok && id != "" {
		return ScopeC2C, id
	}
	return ScopeC2C, strings.TrimSpace(chatID)
}

func randomUUID() string {
	var u [16]byte
	_, _ = rand.Read(u[:])
	u[6] = u[6]&0x0f | 0x40
	u[8] = u[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", u[0:4], u[4:6], u[6:8], u[8:10], u[10:16])
}

// resolveThread maps (chatID, userID) to an Alma threadId, respecting chanbind
// partner bindings first and falling back to channel_mappings + chanops.CreateThread.
func (b *bridge) resolveThread(ctx context.Context, chatID, userID, title string, defaultModel, workspaceID any) (threadID string, boundModel string, err error) {
	db, err := b.db()
	if err != nil {
		return "", "", err
	}
	if b.s.cfg.BoundChannel != nil {
		if binding, ok := b.s.cfg.BoundChannel(ctx, Platform, chatID); ok && binding.ThreadID != "" {
			tid, err := chanbind.Route(ctx, db, Platform, chatID, userID, binding)
			if err != nil {
				return "", "", err
			}
			return tid, binding.Model, nil
		}
	}

	err = db.QueryRowContext(ctx,
		`SELECT thread_id FROM channel_mappings WHERE platform = ? AND external_chat_id = ? AND is_active = 1 ORDER BY updated_at DESC LIMIT 1`,
		Platform, chatID,
	).Scan(&threadID)
	if err == nil {
		return threadID, "", nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", "", err
	}

	threadID, err = chanops.CreateThread(ctx, db, title, defaultModel, workspaceID, nil)
	if err != nil {
		return "", "", err
	}
	now := b.s.cfg.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	if _, err := db.ExecContext(ctx,
		`INSERT INTO channel_mappings (id, platform, external_chat_id, external_user_id, thread_id, is_active, created_at, updated_at) VALUES (?, ?, ?, ?, ?, 1, ?, ?)`,
		randomUUID(), Platform, chatID, userID, threadID, now, now,
	); err != nil {
		return "", "", err
	}
	return threadID, "", nil
}

func (b *bridge) endMapping(ctx context.Context, chatID string) error {
	db, err := b.db()
	if err != nil {
		return err
	}
	now := b.s.cfg.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	_, err = db.ExecContext(ctx,
		`UPDATE channel_mappings SET is_active = 0, updated_at = ? WHERE platform = ? AND external_chat_id = ? AND is_active = 1`,
		now, Platform, chatID,
	)
	return err
}

func (b *bridge) activeThreadID(ctx context.Context, chatID string) string {
	db, err := b.db()
	if err != nil {
		return ""
	}
	var tid string
	_ = db.QueryRowContext(ctx,
		`SELECT thread_id FROM channel_mappings WHERE platform = ? AND external_chat_id = ? AND is_active = 1 ORDER BY updated_at DESC LIMIT 1`,
		Platform, chatID,
	).Scan(&tid)
	return tid
}

func (b *bridge) threadModel(ctx context.Context, threadID string) any {
	db, err := b.db()
	if err != nil {
		return nil
	}
	var m sql.NullString
	if db.QueryRowContext(ctx, `SELECT model FROM chat_threads WHERE id = ?`, threadID).Scan(&m) != nil || !m.Valid {
		return nil
	}
	return m.String
}

// handleCommand processes slash commands (/new, /reset, /clear, /help, /start, /stop, /model).
// Returns handled=true when the message was consumed as a command.
func (b *bridge) handleCommand(ctx context.Context, m *InboundMessage, text string) (bool, error) {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "/") {
		return false, nil
	}
	fields := strings.Fields(trimmed)
	cmd := strings.ToLower(fields[0])
	chatID := m.ReplyTarget.ChatID()

	switch cmd {
	case "/new", "/reset", "/clear":
		if b.s.cfg.BoundChannel != nil {
			if binding, ok := b.s.cfg.BoundChannel(ctx, Platform, chatID); ok {
				b.replyText(ctx, m.ReplyTarget, chanbind.LockedReply(channelcontinue.ZH, binding.BotName))
				return true, nil
			}
		}
		if err := b.endMapping(ctx, chatID); err != nil {
			return true, err
		}
		b.replyText(ctx, m.ReplyTarget, "已开始新对话 (New conversation started)")
		return true, nil

	case "/help", "/start":
		b.replyText(ctx, m.ReplyTarget, qqHelpText)
		return true, nil

	case "/stop":
		tid := b.activeThreadID(ctx, chatID)
		if tid == "" {
			b.replyText(ctx, m.ReplyTarget, "当前没有进行中的对话")
			return true, nil
		}
		_ = b.wsSend("stop_generation", obj("threadId", tid))
		b.mu.Lock()
		if pt := b.pending[tid]; pt != nil {
			if pt.stream != nil {
				pt.stream.Cancel()
			}
			delete(b.pending, tid)
		}
		b.mu.Unlock()
		b.replyText(ctx, m.ReplyTarget, "已停止生成 (Stopped)")
		return true, nil

	case "/model":
		if len(fields) < 2 {
			tid := b.activeThreadID(ctx, chatID)
			cur := jsonx.ToString(b.threadModel(ctx, tid))
			if cur == "" {
				cur = "(default)"
			}
			b.replyText(ctx, m.ReplyTarget, "当前模型: "+cur+"\n切换用法: /model <provider:model>")
			return true, nil
		}
		tid := b.activeThreadID(ctx, chatID)
		if tid == "" {
			b.replyText(ctx, m.ReplyTarget, "请先发送一条消息建立会话后再切换模型")
			return true, nil
		}
		db, err := b.db()
		if err != nil {
			return true, err
		}
		if err := chanops.UpdateThread(ctx, db, tid, "model", fields[1]); err != nil {
			return true, err
		}
		b.replyText(ctx, m.ReplyTarget, "已切换模型为: "+fields[1])
		return true, nil
	}
	return false, nil
}
