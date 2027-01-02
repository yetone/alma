package app

import (
	"context"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// The thinking level of a chat made without the home composer: a project's
// +, New chat in group, a category's, a split's. The level picked last rode
// only on the home composer's chats, and these fell back to medium (GitHub:
// #1662).

// newChatLevel is the level a new chat on model starts at: Settings' when
// it names one, else the one picked last; "" for the server's own medium.
func (a *App) newChatLevel(model string) string {
	e := a.cmp.lastEffort
	if f := a.newChatEffort(); f != "" { // settings_newchat.go
		e = f
	}
	if e == "" || e == "medium" {
		return ""
	}
	return cmpClampEffort(e, cmpAllowedEfforts(a.cmpModel(model)))
}

// createChatAt is CreateThread with level, off the UI thread. A project that
// has a level of its own gives it: the server seeds it when none is sent, so
// a project that could not be asked is left to do so.
func createChatAt(ctx context.Context, c *api.Client, level string, body map[string]any) (*api.Thread, error) {
	if ws, _ := body["workspaceId"].(string); ws != "" && level != "" {
		if _, own, _, err := c.CmpProjectDefaults(ctx, ws); err != nil || own != "" {
			level = ""
		}
	}
	if level != "" {
		body["reasoningEffort"] = level
	}
	t, err := c.CreateThread(ctx, body)
	if err == nil && t != nil {
		if botID, _ := body["botId"].(string); botID != "" && sbThreadMeta(t).BotChat != botID {
			if u, perr := c.UpdateThread(ctx, t.ID, map[string]any{
				"metadata": map[string]any{"botChat": map[string]any{"botId": botID}},
			}); perr == nil && u != nil {
				t = u
			}
		}
	}
	return t, err
}
