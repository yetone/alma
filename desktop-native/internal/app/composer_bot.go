package app

import (
	"context"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// composer_bot.go: pick which custom bot owns a new chat (or an empty
// regular chat before its first turn), defaulting to the active workspace's
// bound bot (ux72_spaces.go).

const cmpBotCardW = 228

// cmpCustomBots returns enabled non-default bots in list order.
func (a *App) cmpCustomBots() []*api.BotProfile {
	var out []*api.BotProfile
	for i := range a.bots.bots {
		b := &a.bots.bots[i]
		if b.Enabled && !b.IsDefault {
			out = append(out, b)
		}
	}
	return out
}

// cmpDefaultBot returns the default bot profile, if loaded.
func (a *App) cmpDefaultBot() *api.BotProfile {
	for i := range a.bots.bots {
		if a.bots.bots[i].IsDefault {
			return &a.bots.bots[i]
		}
	}
	return nil
}

// botChatForThread returns the non-default custom bot bound via
// metadata.botChat on a regular/workspace thread (distinct from a bot's
// DM/topic under Bots).
func (a *App) botChatForThread(t *api.Thread) *api.BotProfile {
	if t == nil || len(a.bots.bots) == 0 {
		return nil
	}
	m := sbThreadMeta(t)
	if m.BotChat == "" || m.BotDm != "" {
		return nil
	}
	if b := a.botByID(m.BotChat); b != nil && !b.IsDefault {
		return b
	}
	return nil
}

// botChatFor returns the non-default custom bot bound via metadata.botChat on
// a regular/workspace thread (distinct from a bot's DM/topic under Bots).
func (a *App) botChatFor(threadID string) *api.BotProfile {
	if threadID == "" || len(a.bots.bots) == 0 {
		return nil
	}
	return a.botChatForThread(a.threadByID(threadID))
}

// sbBotFace draws a static mini bot face for sidebar badges and hover cards
// (no pointer-follow overhead across dozens of list rows).
func sbBotFace(c *ui.Context, p *theme.Palette, bot *api.BotProfile, size float32) ui.Element {
	mood := botMoodIdle
	if !bot.Enabled {
		mood = botMoodSleep
	}
	return botAvatarLive(c.Key("sb-bot-face"), p, bot.Avatar, bot.Color, bot.Slug, size, mood, "", false)
}

// sbChatBotTag renders a compact avatar + name badge after a sidebar row's
// title when the regular/workspace thread is bound to a non-default custom bot.
func (a *App) sbChatBotTag(c *ui.Context, p *theme.Palette, t *api.Thread) (ui.Element, bool) {
	bot := a.botChatForThread(t)
	if bot == nil {
		return ui.Element{}, false
	}
	fg := p.MutedForeground.Alpha(0.85)
	tip := i18n.T("chat.botPicker.speakingAs", "Chat with {{name}}", "name", bot.Name)
	pill := ui.Row(c.Key("sbBotTag")).Shrink(6).MinWidth(17).MaxWidth(88).Clip().
		Padding(0.5, 5, 0.5, 2).Gap(3.5).Radius(999).AlignItems(ui.Center).
		Background(p.Muted.Alpha(0.75)).Border(1, p.Border.Alpha(0.55)).Tooltip(tip)
	pill.Children(func() {
		sbBotFace(c, p, bot, 13)
		a.gwcRedact(ui.Text(c, bot.Name).FontSize(sbProjSubFs).LineHeight(1.25).FontWeight(500).
			TextColor(fg).MaxLines(1).Ellipsis("…").Shrink(1).MinWidth(0), fg, gwcBar)
	})
	return pill, true
}

// cmpBotHomeReset clears the explicit home-composer bot override after a
// new chat is created.
func (a *App) cmpBotHomeReset() {
	a.cmp.botPending = ""
	a.cmp.botPendingSet = false
}

// cmpBotChatPatch merges metadata.botChat onto a thread update patch so
// servers that predate POST /api/threads botId still bind the custom bot
// before the first turn is generated.
func cmpBotChatPatch(patch map[string]any, botID string) {
	if botID == "" {
		return
	}
	meta, _ := patch["metadata"].(map[string]any)
	if meta == nil {
		meta = map[string]any{}
		patch["metadata"] = meta
	}
	meta["botChat"] = map[string]any{"botId": botID}
}

// cmpBotResolved returns the effective non-default custom bot ID for a
// composer key ("" = home new-chat composer; non-empty = existing thread).
func (a *App) cmpBotResolved(key, wsID string) string {
	if key == "" {
		if a.cmp.botPendingSet {
			if a.cmp.botPending == "" {
				return ""
			}
			if b := a.botByID(a.cmp.botPending); b != nil && b.Enabled && !b.IsDefault {
				return b.ID
			}
			return ""
		}
		return a.ux72DefaultBotID(wsID)
	}
	if b := a.botChatFor(key); b != nil {
		return b.ID
	}
	return ""
}

// cmpBotEditable reports whether the composer for key can pick/switch its bot:
// only on the new-chat home composer or an empty regular thread before any
// message is sent.
func (a *App) cmpBotEditable(key string) bool {
	if ux34IsDraftKey(key) {
		return false
	}
	if key == "" {
		return true
	}
	if a.botDMFor(key) != nil || a.botRoomFor(key) != nil || a.persThread(key) {
		return false
	}
	if ts := a.states[key]; ts != nil && ts.data != nil && len(ts.data.Messages) > 0 {
		return false
	}
	return true
}

// cmpBotSet assigns botID ("" for default bot) on home or an empty thread.
func (a *App) cmpBotSet(key, botID string) {
	if key == "" {
		a.cmp.botPending = botID
		a.cmp.botPendingSet = true
		return
	}
	c := a.client
	if c == nil {
		return
	}
	var bc any
	if botID != "" {
		bc = map[string]any{"botId": botID}
	}
	patch := map[string]any{
		"metadata": map[string]any{"botChat": bc},
	}
	if b := a.botByID(botID); b != nil && b.Model != nil && *b.Model != "" {
		patch["model"] = *b.Model
	}
	go func() {
		ctx, cancel := context.WithTimeout(a.ctxOrBg(), 15*time.Second)
		defer cancel()
		u, err := c.UpdateThread(ctx, key, patch)
		a.update(func() {
			if err != nil {
				a.showError(i18n.T("errors.updateChat", "Couldn't update chat: {{error}}", "error", err.Error()))
				return
			}
			if u != nil {
				a.mergeThreadMeta(*u)
				if ts := a.states[key]; ts != nil && ts.data != nil {
					ts.data.Thread = *u
				}
			}
		})
	}()
}

// cmpBotAction renders the bot picker pill in the composer toolbar for new
// and empty regular chats when at least one custom bot is enabled.
func (a *App) cmpBotAction(c *ui.Context, p *theme.Palette, key string, home, disabled bool) {
	custom := a.cmpCustomBots()
	if len(custom) == 0 || !a.cmpBotEditable(key) {
		if a.cmp.botP.owner == key {
			a.cmp.botP.open = false
		}
		return
	}
	wsID := ""
	if key == "" {
		wsID = a.cmpWsSelection("").id
	}
	activeID := a.cmpBotResolved(key, wsID)
	var activeBot *api.BotProfile
	if activeID != "" {
		activeBot = a.botByID(activeID)
	}
	defName := i18n.T("chat.botPicker.default", "Default")
	if db := a.cmpDefaultBot(); db != nil && db.Name != "" {
		defName = db.Name
	}
	label := i18n.T("chat.botPicker.choose", "Choose bot")
	tip := label
	if activeBot != nil {
		label = activeBot.Name
		tip = i18n.T("chat.botPicker.speakingAs", "Chat with {{name}}", "name", activeBot.Name)
	} else {
		tip = i18n.T("chat.botPicker.speakingAs", "Chat with {{name}}", "name", defName)
	}

	h := &a.cmp.botP
	mine := h.open && h.owner == key
	b := ui.ButtonBase(c.Key("cmp-bot")).Height(iconBtn).Radius(radiusMd).AlignItems(ui.Center).
		Justify(ui.Center).Gap(4.5).Label(tip)
	if activeBot != nil {
		b.Padding(0, 7.5, 0, 5.5).MinWidth(26).Shrink(4).Clip()
	} else {
		b.Width(29.3).Shrink(0)
	}
	if !disabled && (b.Hovered() || mine) {
		b.Background(p.Muted)
	} else if activeBot != nil {
		b.Background(p.Muted.Alpha(0.55))
	}
	b.Transition(colorFade(hoverDuration))
	a.mrTooltip(c, p, b, "bot|"+key, mrTop, 0, !mine, func() { mrTipText(c, p, tip) })
	b.Children(func() {
		if activeBot != nil {
			botTitleFace(c, p, activeBot, 14, "cmp-bot")
			ui.Text(c, activeBot.Name).FontSize(textXs).LineHeight(lhXs).FontWeight(500).
				TextColor(p.Foreground).MaxLines(1).Ellipsis("…").Shrink(1).MinWidth(0)
		} else {
			ui.Icon(c, bdIBot).Size(iconSize, iconSize).TextColor(p.MutedForeground).Shrink(0)
		}
	})
	if b.Clicked() && !disabled {
		if a.cmp.botSkipClick {
			a.cmp.botSkipClick = false
		} else {
			h.open = !h.open || h.owner != key
			h.owner = key
			h.gen++
		}
	}
	if h.owner != key {
		return
	}
	wasOpen := h.open
	h.top = true
	a.cmpCard(c, p, b, h, cmpBotCardW, 4, func(ui.Element) {
		a.cmpBotPickerBody(c, p, activeID, defName, custom, func(picked string) {
			h.open = false
			h.gen++
			a.cmpBotSet(key, picked)
		})
	})
	if wasOpen && !h.open && b.Hovered() {
		a.cmp.botSkipClick = true
	}
}

func (a *App) cmpBotPickerBody(c *ui.Context, p *theme.Palette, currentID, defName string, custom []*api.BotProfile, onPick func(botID string)) {
	ui.Column(c.Key("cmp-bot-pop")).FillWidth().Padding(4, 4).Gap(1).Children(func() {
		hdsSection(c, p, i18n.T("chat.botPicker.title", "Bot for this chat"), 3.25)
		rowBtn := func(key, title string, bot *api.BotProfile, selected bool, onClick func()) {
			r := ui.ButtonBase(c.Key(key)).FillWidth().Padding(5, 7.5).Gap(6.5).Radius(radiusMd).
				AlignItems(ui.Center).Label(title)
			if r.Hovered() {
				r.Background(p.Muted)
			}
			r.Children(func() {
				if bot != nil {
					botTitleFace(c, p, bot, 16, "pick-"+bot.ID)
				} else {
					ui.Icon(c, bdIBot).Size(14, 14).TextColor(p.MutedForeground).Shrink(0)
				}
				ui.Text(c, title).FontSize(12.5).LineHeight(16.0 / 12.5).FontWeight(500).
					TextColor(p.Foreground).Grow(1).Shrink(1).MinWidth(0).TextAlign(ui.Start).SingleLine().Ellipsis("…")
				if selected {
					ui.Icon(c, luCheck).Size(13, 13).TextColor(p.Foreground).Shrink(0)
				}
			})
			if r.Clicked() {
				onClick()
			}
		}
		defBot := a.cmpDefaultBot()
		defLabel := defName
		if defBot != nil && defBot.Name != "" {
			defLabel = defBot.Name + " (" + i18n.T("chat.botPicker.default", "Default") + ")"
		}
		rowBtn("bot-default", defLabel, defBot, currentID == "", func() { onPick("") })
		for _, bot := range custom {
			b := bot
			rowBtn("bot-"+b.ID, b.Name, b, currentID == b.ID, func() { onPick(b.ID) })
		}
	})
}
