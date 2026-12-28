package qq

import (
	"context"
	"strings"

	"github.com/yetone/alma/server-go/internal/chanops"
)

const (
	interactionInlineKeyboard  = 11
	interactionCallbackCommand = 12
)

// handleInteraction processes QQ INTERACTION_CREATE events (inline keyboard clicks).
// Immediately acknowledges type 11/12 interactions and dispatches button_data actions.
func (b *bridge) handleInteraction(ctx context.Context, ev *InteractionEvent) {
	if ev == nil {
		return
	}
	if ev.Type == interactionInlineKeyboard || ev.Type == interactionCallbackCommand {
		_ = b.api.AckInteraction(ctx, ev.ID, 0)
	}
	if ev.ReplyTarget == nil {
		return
	}
	data := strings.TrimSpace(ev.ButtonData)
	if modelID, ok := strings.CutPrefix(data, "model:"); ok && modelID != "" {
		tid := b.activeThreadID(ctx, ev.ReplyTarget.ChatID())
		if tid == "" {
			b.replyText(ctx, *ev.ReplyTarget, "未找到活跃会话")
			return
		}
		if db, err := b.db(); err == nil {
			if err := chanops.UpdateThread(ctx, db, tid, "model", modelID); err == nil {
				b.replyText(ctx, *ev.ReplyTarget, "已切换模型为: "+modelID)
				return
			}
		}
		b.replyText(ctx, *ev.ReplyTarget, "⚠️ 切换模型失败")
	}
}
