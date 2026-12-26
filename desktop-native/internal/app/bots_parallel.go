package app

import (
	"context"
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Parallel chats are empty botChat threads. The primary DM
// still owns inbound messages and /new. Keep the normal project list intact.
func botParallelOwner(t *api.Thread) string {
	m := sbThreadMeta(t)
	if m.BotChat == "" || m.BotDm != "" || m.GtdStatus == "archived" || t.IsIncognito ||
		t.ParentThreadID != nil || m.hasPersonalRun || hiddenFromThreadList(*t) {
		return ""
	}
	return m.BotChat
}

// Reuse the sidebar revision so a redraw does not scan the full history.
func (a *App) botParallelChats() map[string][]int {
	state := &a.bots
	if state.parallel != nil && state.parallelVer == a.sb.ver && state.parallelLen == len(a.threads) {
		return state.parallel
	}
	byBot := make(map[string][]int)
	for i := range a.threads {
		t := &a.threads[i]
		id := botParallelOwner(t)
		if id == "" {
			continue
		}
		b := a.botByID(id)
		if b == nil || b.IsDefault || !b.Enabled || b.DmThreadID != nil && *b.DmThreadID == t.ID {
			continue
		}
		byBot[id] = append(byBot[id], i)
	}
	state.parallel, state.parallelVer, state.parallelLen = byBot, a.sb.ver, len(a.threads)
	return byBot
}

func (a *App) sbParallelBotRow(c *ui.Context, p *theme.Palette, b api.BotProfile, active, hasChats bool) ui.Element {
	if a.bots.expanded == nil {
		a.bots.expanded = map[string]bool{}
	}
	var row ui.Element
	ui.Row(c.Key("sb-bot-" + b.ID)).Height(28).AlignItems(ui.Center).Gap(2).Children(func() {
		if hasChats {
			fold := ui.ButtonBase(c.Key("fold")).Size(sbNavSubInset, 26).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).Label(i18n.T("bots.sidebar.toggleChats", "Toggle chats with {{name}}", "name", b.Name))
			if fold.Clicked() {
				a.bots.expanded[b.ID] = !a.bots.expanded[b.ID]
			}
			fold.Children(func() {
				ch := ui.Icon(c, sbIChevronRight).Size(11, 11).TextColor(p.MutedForeground)
				if a.bots.expanded[b.ID] {
					ch.Rotate(90)
				}
			})
		} else {
			ui.Box(c).Width(sbNavSubInset).Shrink(0)
		}
		row = ui.ButtonBase(c.Key("dm")).Height(28).PaddingX(6).Grow(1).MinWidth(0).Gap(7).Radius(mgNavSubRadius).Label(b.Name).AlignItems(ui.Center)
		if active {
			sbOnLook(row, p)
		} else if row.Hovered() {
			row.Background(sbHoverFill(p))
		}
		add := ui.ButtonBase(c.Key("add")).Size(24, 24).Radius(radiusMd).AlignItems(ui.Center).Justify(ui.Center).Shrink(0).Label(i18n.T("bots.sidebar.addChat", "Add a chat with {{name}}", "name", b.Name))
		if add.Hovered() {
			add.Background(sbHoverFill(p))
		}
		if add.Clicked() {
			a.botAddChat(b)
		}
		add.Children(func() { ui.Icon(c, sbIPlus).Size(12, 12).TextColor(p.MutedForeground) })
	})
	return row
}

func (a *App) sbParallelChat(c *ui.Context, p *theme.Palette, t *api.Thread) {
	ui.Box(c.Key("bot-chat-" + t.ID)).PaddingStart(18).Children(func() {
		row := a.sbBotsRow(c, p, "parallel-"+t.ID, sbTitle(t), a.current == t.ID)
		if row.Clicked() {
			a.navigate(t.ID)
		}
		if row.RightClicked() {
			b := row.Bounds()
			x, y, _ := row.PointerPosition()
			a.sbOpenMenu(t.ID, b.X+x, b.Y+y)
		}
		row.Children(func() {
			ui.Icon(c, luMessageSquare).Size(13, 13).TextColor(p.MutedForeground).Shrink(0)
			sbBotsRowText(c, p, sbTitle(t), a.current == t.ID)
		})
	})
}

// POST /threads does not persist botChat. Never open the new thread until
// the server has acknowledged the identity on the same thread.
func createParallelChat(ctx context.Context, client *api.Client, b api.BotProfile, title string) (string, error) {
	if b.ID == "" || !b.Enabled || b.IsDefault {
		return "", fmt.Errorf("invalid bot")
	}
	fields := map[string]any{"title": title}
	if b.Model != nil {
		fields["model"] = *b.Model
	}
	if b.WorkspaceID != nil {
		fields["workspaceId"] = *b.WorkspaceID
	}
	if b.ReasoningEffort != nil {
		fields["reasoningEffort"] = *b.ReasoningEffort
	}
	t, err := client.CreateThread(ctx, fields)
	if err != nil {
		return "", err
	}
	if t.ID == "" || b.DmThreadID != nil && t.ID == *b.DmThreadID {
		return "", fmt.Errorf("expected a new thread")
	}
	fields["metadata"] = map[string]any{"botChat": map[string]string{"botId": b.ID}}
	bound, err := client.UpdateThread(ctx, t.ID, fields)
	if err != nil {
		return "", err
	}
	if bound.ID != t.ID || botParallelOwner(bound) != b.ID {
		return "", fmt.Errorf("bot binding not confirmed")
	}
	return t.ID, nil
}

func (a *App) botAddChat(b api.BotProfile) {
	client := a.client
	if client == nil || a.bots.newChat {
		return
	}
	a.bots.newChat = true
	used := map[string]bool{}
	for _, index := range a.botParallelChats()[b.ID] {
		used[a.threads[index].Title] = true
	}
	var title string
	for i := 1; ; i++ {
		title = i18n.T("bots.sidebar.numberedChat", "Chat {{number}}", "number", i)
		if !used[title] {
			break
		}
	}
	previous := a.current
	go func() {
		tid, err := createParallelChat(a.ctx, client, b, title)
		a.update(func() {
			a.bots.newChat = false
			if err != nil {
				a.showError(i18n.T("bots.newChat.failed", "Couldn't start a new chat: {{error}}", "error", err.Error()))
				return
			}
			if a.bots.expanded == nil {
				a.bots.expanded = map[string]bool{}
			}
			a.bots.expanded[b.ID] = true
			a.fetchThreads()
			if a.current == previous {
				a.navigate(tid)
			}
		})
	}()
}
