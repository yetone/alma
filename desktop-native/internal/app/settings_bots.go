package app

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func init() { settingsPages["bots"] = (*App).settingsBots }

type botsSettingsState struct {
	stale bool
	busy  bool
	msg   string
	err   string
	// What of them a toast has said already (botsTell).
	toldMsg, toldErr string

	// Selected bot for editing
	selectedBotID  string
	loadedBotID    string
	editName       string
	editAvatar     string
	editColor      string
	editDesc       string
	editCategory   string
	editAgentID    string
	editHarness    string
	editModel      string
	editBudget     string
	editEnabled    bool
	editProactive  bool
	soulDraft      string
	soulSaved      string // what SOUL.md holds
	soulErr        string // why it could not be read
	soulLoading    bool
	soulOf         string // the bot whose SOUL.md soulDraft was read from
	editPicker     botAvatarPickerState
	editPickerOpen bool

	// The selected bot's Routines and Memory (bots_routines.go,
	// bots_memory.go): a fresh state each when another bot is picked.
	rt  *cronState
	mem *botMemState

	// The selected bot's own USER.md (bots_user.go).
	user *botUserState

	// Create new bot form
	newOpen       bool
	newName       string
	newAvatar     string
	newColor      string
	newDesc       string
	newCategory   string
	newAgentID    string
	newHarness    string
	newModel      string
	newSoul       string
	newPickerOpen bool
	newPicker     botAvatarPickerState

	// Joining a group chat that is not in the list
	groupManualOpen bool
	manualPlatform  string
	manualTargetID  string
	manualGroupName string

	// Channel binding: the manual entry (folded)
	chanManualOpen bool
	chanPlatform   string
	chanChatID     string
	chanName       string

	// Create room form
	roomOpen    bool
	roomTitle   string
	roomBudget  string
	roomMembers map[string]bool

	// Custom categories management
	catAddOpen   bool
	catAddText   string
	catEditOld   string
	catEditText  string
	catDragName  string
	catDragInit  []string
	catDragLocal []string
	catDragOver  string

	// "Delete Bot…" confirmation
	del botDeleteConfirm
}

func (st *botsSettingsState) ensureDefaults() {
	if st.chanPlatform == "" {
		st.chanPlatform = "feishu"
	}
	if st.manualPlatform == "" {
		st.manualPlatform = "telegram"
	}
	if st.roomMembers == nil {
		st.roomMembers = map[string]bool{"alma": true}
	}
	if st.newAvatar == "" && !st.newPicker.emojiMode {
		st.newAvatar = "f:orb:calm"
	}
	if st.newColor == "" {
		st.newColor = botAvatarDefaultColor
	}
}

func (a *App) botsSettingsSyncSelected(st *botsSettingsState) {
	if st.selectedBotID == "" && len(a.bots.bots) > 0 {
		st.selectedBotID = a.bots.bots[0].ID
	}
	b := a.botByID(st.selectedBotID)
	if b == nil {
		if len(a.bots.bots) > 0 {
			b = &a.bots.bots[0]
			st.selectedBotID = b.ID
		} else {
			return
		}
	}
	if st.loadedBotID == b.ID {
		return
	}
	st.loadedBotID = b.ID
	st.fill(botEditOf(b))
	st.editHarness = a.etBotHarnessOfModel(botsQualifyModel(a.models, st.editModel))
	st.soulDraft, st.soulSaved = b.Soul, b.Soul
	st.user = nil
	a.botsLoadSoul(st, b.ID)
}

// botEdit is what the editor's fields hold, Save Profile's part of them.
type botEdit struct {
	name, avatar, color, desc, category, agentID, model, budget string
	enabled, proactive                                          bool
}

func botEditOf(b *api.BotProfile) botEdit {
	e := botEdit{name: b.Name, color: b.Color, desc: b.Description, category: b.Category, enabled: b.Enabled, proactive: b.Proactive}
	if b.Avatar != nil {
		e.avatar = *b.Avatar
	}
	if b.AgentID != nil {
		e.agentID = *b.AgentID
	}
	if b.Model != nil {
		e.model = *b.Model
	}
	if b.DailyBudgetUsd != nil {
		e.budget = d6BudgetString(b.DailyBudgetUsd)
	}
	return e
}

func (st *botsSettingsState) edit() botEdit {
	return botEdit{name: st.editName, avatar: st.editAvatar, color: st.editColor, desc: st.editDesc, category: st.editCategory,
		agentID: st.editAgentID, model: st.editModel, budget: st.editBudget, enabled: st.editEnabled, proactive: st.editProactive}
}

func (st *botsSettingsState) fill(e botEdit) {
	st.editName, st.editAvatar, st.editColor, st.editDesc, st.editCategory = e.name, e.avatar, e.color, e.desc, e.category
	st.editAgentID, st.editModel, st.editBudget = e.agentID, e.model, e.budget
	st.editEnabled, st.editProactive = e.enabled, e.proactive
	st.editPicker.syncedFor = ""
}

// soulReady is whether SOUL.md is the selected bot's, read: until then it
// can't be typed in or saved, or an empty box would replace it.
func (st *botsSettingsState) soulReady() bool {
	return !st.soulLoading && st.soulOf != "" && st.soulOf == st.selectedBotID
}

func (a *App) botsLoadSoul(st *botsSettingsState, botID string) {
	st.soulOf, st.soulErr = "", ""
	if a.client == nil {
		return
	}
	st.soulLoading = true
	go func() {
		soul, err := a.client.GetBotSoul(a.ctx, botID)
		a.update(func() {
			if st.selectedBotID != botID {
				return
			}
			st.soulLoading = false
			if err != nil {
				st.err, st.soulErr = d6ErrText(err), d6ErrText(err)
				st.toldErr = st.err // the Personality group says it, with Retry
				return
			}
			st.soulDraft, st.soulSaved, st.soulOf = soul, soul, botID
		})
	}()
}

func (a *App) settingsBots(c *ui.Context, p *theme.Palette) {
	st := pageState[botsSettingsState](&a.sw, "bots")
	a.botsSettingsEnsureDefaults(st)
	page := ui.Column(c.Key("bots-page")).Gap(sgCardGap)
	if g3Mounted(page) || st.stale || !a.bots.loaded {
		st.stale = false
		a.botsRefresh()
	}
	page.Children(func() {
		a.botsSettingsSyncSelected(st)
		a.botsFailureCard(c.Key("bots-failure"), p) // server_problem.go
		if a.bots.failure != "" && len(a.bots.bots) == 0 {
			return // nothing was read: "No rooms yet" would be a guess
		}
		if a.easytierMode {
			a.botsRoster(c.Key("bots-roster"), p, st)
			if st.newOpen {
				a.botsNewForm(c.Key("bots-new"), p, st)
			}
			if bot := a.botByID(st.selectedBotID); bot != nil {
				bc := c.Key("bot-" + bot.ID)
				a.botsProfile(bc.Key("profile"), p, st, bot)
				a.botsPersonality(bc.Key("soul"), p, st, bot)
			}
			a.botsCategoriesSection(c.Key("categories"), p, st)
			a.botsRoomsSection(c.Key("rooms"), p, st)
			return
		}
		a.botsProposals(c.Key("bots-proposals"), p, st)
		a.botsRoster(c.Key("bots-roster"), p, st)
		if st.newOpen {
			a.botsNewForm(c.Key("bots-new"), p, st)
		}
		if bot := a.botByID(st.selectedBotID); bot != nil {
			c := c.Key("bot-" + bot.ID)
			a.botsProfile(c.Key("profile"), p, st, bot)
			a.botsPersonality(c.Key("soul"), p, st, bot)
			a.botsUserSection(c.Key("user"), p, st, bot)
			a.botsRoutinesSection(c.Key("routines"), p, st, bot)
			a.botsMemorySection(c.Key("memory"), p, st, bot)
			a.botsChannelSection(c.Key("channels"), p, st, bot)
			a.botsGroupSection(c.Key("groups"), p, st, bot)
		}
		a.botsRoomsSection(c.Key("rooms"), p, st)
	})

	a.botDeleteDialog(c, p, "bots-del", &st.del, func(id string) { a.botsDelete(st, id) })
	if st.rt != nil {
		a.cronEditDialog(c, p, st.rt)
		a.cronDeleteDialog(c, p, st.rt)
	}
	if st.mem != nil {
		a.botsMemoryNoteDialog(c, p, st.mem)
	}
	a.botsTell(st)
	a.dataSToaster(c, p)
}

// botDeleteConfirm is one window's "Delete {{bot}}?" alert: the editor's
// Delete Bot button and the bot rows' Delete and context menus ask it.
type botDeleteConfirm struct {
	id   string // the bot asked about; "" once answered
	name string // kept for the title while the alert fades out
	pres presence
}

func (d *botDeleteConfirm) ask(b api.BotProfile) {
	if b.IsDefault || b.ID == "" {
		return
	}
	d.id, d.name = b.ID, b.Name
}

// botDeleteDialog draws d's alert; Delete runs del with the bot's id.
func (a *App) botDeleteDialog(c *ui.Context, p *theme.Palette, key string, d *botDeleteConfirm, del func(id string)) {
	T := i18n.T
	g3AlertDialog(c, p, key, &d.pres, d.id != "", func() { d.id = "" },
		T("settings.bots.deleteConfirmTitle", "Delete {{bot}}?", "bot", d.name),
		T("settings.bots.deleteConfirmDesc", "It leaves its rooms and group chats. Its 1:1 chat stays in your threads."),
		func() {
			if g3AlertButton(c, p, false, T("common.cancel", "Cancel")).Clicked() {
				d.id = ""
			}
			if g3AlertButton(c, p, true, T("common.delete", "Delete")).Clicked() && d.id != "" {
				id := d.id
				d.id = ""
				del(id)
			}
		})
}

// botsChannelSection lists the chats that belong to the bot: their messages
// continue the bot's DM thread, so the user keeps one conversation with it
// in the app and in Telegram/Discord/Feishu/Lark/WeChat (X: Ari_Yin_).
func (a *App) botsChannelSection(c *ui.Context, p *theme.Palette, st *botsSettingsState, bot *api.BotProfile) {
	T := i18n.T
	owner := map[string]string{} // platform:chatId → bot name
	for _, b := range a.bots.channelBindings {
		if o := a.botByID(b.BotID); o != nil {
			owner[b.Platform+":"+b.ChatID] = o.Name
		}
	}
	mine := map[string]bool{}
	for _, b := range bot.Channels {
		mine[b.Platform+":"+b.ChatID] = true
	}
	chats, others := a.botPluginChats(bot)
	var avail []api.GroupTarget
	for _, t := range a.bots.groupTargets {
		if t.TargetKind != "team_channel" && t.Platform != "team" && !mine[t.Platform+":"+t.TargetID] {
			avail = append(avail, t)
		}
	}
	// A chat another bot answers in says whose it is: adding it here takes
	// it from that one.
	from := func(label, bot string) string {
		if bot == "" {
			return label
		}
		return label + " · " + bot
	}
	unbind := func(c *ui.Context, off bool, do func()) func(op float32) {
		return func(op float32) {
			if sItemDel(c.Key("unbind"), p, luX, T("settings.bots.unbind", "Unbind"), op) && !off {
				do()
			}
		}
	}

	sGroupActs(c, p, T("settings.bots.channels", "Channels"), "", func() {
		botsAddMenu(c.Key("add"), p, T("settings.bots.addChat", "Add a chat"), st.busy, func(m *ui.Menu) {
			for _, o := range others {
				who := ""
				for i := range a.bots.bots {
					if b := &a.bots.bots[i]; b.ID == chStr(o, "bot") || b.IsDefault && chStr(o, "bot") == "" {
						who = b.Name
					}
				}
				if m.Item(from(chPluginLabel(o), who)).Chosen() {
					chPluginSet(&a.sw, chStr(o, "channel"), chStr(o, "chat"), func(m map[string]any) { m["bot"] = bot.ID })
				}
			}
			for _, t := range avail {
				if m.Item(from(botTargetLabel(t), owner[t.Platform+":"+t.TargetID])).Chosen() {
					a.botsBindChannel(st, bot.ID, t.Platform, t.TargetID, t.TargetName)
				}
			}
			if len(others)+len(avail) > 0 {
				m.Separator()
			}
			if m.Item(T("settings.bots.bindById", "By chat ID…")).Chosen() {
				st.chanManualOpen = true
			}
		})
	}, func() {
		for _, ch := range bot.Channels {
			key := "chan-" + ch.Platform + ":" + ch.ChatID
			it := botsChat(c, p, cmp.Or(ch.Name, ch.ChatID), botPlatformLabel(ch.Platform))
			it.acts = unbind(c, st.busy, func() { a.botsUnbindChannel(st, bot.ID, ch.Platform, ch.ChatID) })
			sItemRow(c, p, key, it)
		}
		for _, m := range chats {
			channel, chat := chStr(m, "channel"), chStr(m, "chat")
			it := botsChat(c, p, cmp.Or(chStr(m, "name"), chat), cmp.Or(chStr(m, "channelName"), channel))
			it.sub = T("settings.bots.pluginChatsHint", "Keeps a conversation of its own")
			if !bot.IsDefault {
				it.acts = unbind(c, st.busy, func() {
					chPluginSet(&a.sw, channel, chat, func(m map[string]any) { delete(m, "bot") })
				})
			}
			sItemRow(c, p, "chan-"+channel+":"+chat, it)
		}
		if st.chanManualOpen {
			a.botsChatByID(c.Key("by-id"), p, "chan-plat-"+bot.ID, &st.chanPlatform, &st.chanChatID, &st.chanName, T("settings.bots.bind", "Add"), st.busy,
				func() { st.chanManualOpen = false }, func() {
					a.botsBindChannel(st, bot.ID, st.chanPlatform, strings.TrimSpace(st.chanChatID), strings.TrimSpace(st.chanName))
					st.chanChatID, st.chanName, st.chanManualOpen = "", "", false
				})
		} else if len(bot.Channels)+len(chats) == 0 {
			sEmptyRow(c.Key("none"), p, T("settings.bots.noChannels", "No chats yet"),
				T("settings.bots.channelsHint", "Write to it from Telegram, Discord, Feishu or WeChat and carry on the same conversation there."))
		}
	})
}

// botPluginChats splits the allowed chats of plugin channels into those bot
// answers in and the others. A chat nobody was picked for is the default
// bot's.
func (a *App) botPluginChats(bot *api.BotProfile) (its, others []map[string]any) {
	for _, m := range chPluginChats(&a.sw) {
		if id := chStr(m, "bot"); id == bot.ID || id == "" && bot.IsDefault {
			its = append(its, m)
		} else {
			others = append(others, m)
		}
	}
	return its, others
}

// chPluginLabel names an allowed chat: "[QQ] Reading club".
func chPluginLabel(m map[string]any) string {
	return fmt.Sprintf("[%s] %s", cmp.Or(chStr(m, "channelName"), chStr(m, "channel")), cmp.Or(chStr(m, "name"), chStr(m, "chat")))
}

func (a *App) botsBindChannel(st *botsSettingsState, botID, platform, chatID, name string) {
	if a.client == nil {
		return
	}
	st.busy, st.err, st.msg = true, "", ""
	go func() {
		_, err := a.client.BindBotChannel(a.ctx, botID, platform, chatID, name)
		a.update(func() {
			st.busy = false
			if err != nil {
				st.err = d6ErrText(err)
				return
			}
			st.msg = i18n.T("settings.bots.msgBound", "Chat bound")
			a.botsChanged()
		})
	}()
}

func (a *App) botsUnbindChannel(st *botsSettingsState, botID, platform, chatID string) {
	if a.client == nil {
		return
	}
	st.busy, st.err, st.msg = true, "", ""
	go func() {
		err := a.client.UnbindBotChannel(a.ctx, botID, platform, chatID)
		a.update(func() {
			st.busy = false
			if err != nil {
				st.err = d6ErrText(err)
				return
			}
			st.msg = i18n.T("settings.bots.msgUnbound", "Chat unbound")
			a.botsChanged()
		})
	}()
}

// botsGroupSection is the group chats the bot sits in, and when it speaks up
// in each.
func (a *App) botsGroupSection(c *ui.Context, p *theme.Palette, st *botsSettingsState, bot *api.BotProfile) {
	T := i18n.T
	var modes []selOpt
	for _, m := range []string{"on_mention", "active", "silent"} {
		modes = append(modes, selOpt{value: m, label: botGroupModeLabel(m)})
	}
	// Joining a group it is in already sets how it answers there.
	join := func(kind, platform, id, name, mode string) {
		a.botsJoinGroup(st, bot.ID, map[string]any{
			"targetKind": kind, "platform": platform, "targetId": id, "targetName": name, "mode": mode,
		})
	}
	joined := map[string]bool{}
	for _, g := range bot.Groups {
		joined[g.Platform+":"+g.TargetID] = true
	}

	sGroupActs(c, p, T("settings.bots.groupChats", "Group chats"), "", func() {
		botsAddMenu(c.Key("add"), p, T("settings.bots.joinGroup", "Join a group"), st.busy, func(m *ui.Menu) {
			n := 0
			for _, t := range a.bots.groupTargets {
				if joined[t.Platform+":"+t.TargetID] {
					continue
				}
				n++
				if m.Item(botTargetLabel(t)).Chosen() {
					join(t.TargetKind, t.Platform, t.TargetID, t.TargetName, "on_mention")
				}
			}
			if n > 0 {
				m.Separator()
			}
			if m.Item(T("settings.bots.bindById", "By chat ID…")).Chosen() {
				st.groupManualOpen = true
			}
		})
	}, func() {
		for _, g := range bot.Groups {
			name := g.TargetID
			if g.TargetName != nil && *g.TargetName != "" {
				name = *g.TargetName
			}
			it := botsChat(c, p, name, botPlatformLabel(g.Platform))
			it.tail = func() {
				if v, ok := a.sw.rowSelect(c, p, "grp-mode-"+g.ID, g.Mode, modes); ok && v != g.Mode && !st.busy {
					join(g.TargetKind, g.Platform, g.TargetID, name, v)
				}
			}
			it.acts = func(op float32) {
				if sItemDel(c.Key("leave"), p, luX, T("settings.bots.leave", "Leave"), op) && !st.busy {
					a.botsLeaveGroup(st, bot.ID, g.ID)
				}
			}
			sItemRow(c, p, "gmem-"+g.ID, it)
		}
		if st.groupManualOpen {
			a.botsChatByID(c.Key("by-id"), p, "grp-plat-"+bot.ID, &st.manualPlatform, &st.manualTargetID, &st.manualGroupName, T("settings.bots.join", "Join"), st.busy,
				func() { st.groupManualOpen = false }, func() {
					join("external_group", st.manualPlatform, strings.TrimSpace(st.manualTargetID), strings.TrimSpace(st.manualGroupName), "on_mention")
					st.manualTargetID, st.manualGroupName, st.groupManualOpen = "", "", false
				})
		} else if len(bot.Groups) == 0 {
			sEmptyRow(c.Key("none"), p, T("settings.bots.noGroups", "Not in any group yet"),
				T("settings.bots.groupChatsHint", "It can join channels of your Alma Team, and groups in Telegram, Discord, Feishu, Lark and WeChat."))
		}
	})
}

func (a *App) botsCreateFromTemplate(st *botsSettingsState, templateID string) {
	if a.client == nil {
		return
	}
	st.busy, st.err, st.msg = true, "", ""
	go func() {
		b, err := a.client.CreateBotFromTemplate(a.ctx, templateID)
		a.update(func() {
			st.busy = false
			if err != nil {
				st.err = d6ErrText(err)
				return
			}
			a.botPut(b)
			st.newOpen = false
			st.selectedBotID = b.ID
			st.loadedBotID = ""
			st.msg = i18n.T("settings.bots.msgCreated", "Created bot {{name}}", "name", b.Name)
			a.botsChanged()
		})
	}()
}

func (a *App) botsCreateCustom(st *botsSettingsState) {
	if a.client == nil {
		return
	}
	body := map[string]any{
		"name":        strings.TrimSpace(st.newName),
		"avatar":      strings.TrimSpace(st.newAvatar),
		"description": strings.TrimSpace(st.newDesc),
		"category":    botCleanCategory(st.newCategory),
	}
	if strings.TrimSpace(st.newColor) != "" {
		body["color"] = strings.TrimSpace(st.newColor)
	}
	if strings.TrimSpace(st.newAgentID) != "" {
		body["agentId"] = strings.TrimSpace(st.newAgentID)
	}
	if strings.TrimSpace(st.newModel) != "" {
		body["model"] = strings.TrimSpace(st.newModel)
	}
	if strings.TrimSpace(st.newSoul) != "" {
		body["soul"] = st.newSoul
	}
	st.busy, st.err, st.msg = true, "", ""
	go func() {
		b, err := a.client.CreateBot(a.ctx, body)
		a.update(func() {
			st.busy = false
			if err != nil {
				st.err = d6ErrText(err)
				return
			}
			st.newName, st.newAvatar, st.newColor, st.newDesc, st.newCategory, st.newAgentID, st.newHarness, st.newModel, st.newSoul = "", "", "", "", "", "", "", "", ""
			st.newPickerOpen = false
			st.newPicker = botAvatarPickerState{}
			if cat := botCleanCategory(b.Category); cat != "" {
				a.botAddCategory(cat)
			}
			a.botPut(b)
			st.newOpen = false
			st.selectedBotID = b.ID
			st.loadedBotID = ""
			st.msg = i18n.T("settings.bots.msgCreated", "Created bot {{name}}", "name", b.Name)
			a.botsChanged()
		})
	}()
}

func (a *App) botsSaveProfile(st *botsSettingsState, botID string) {
	if a.client == nil {
		return
	}
	patch := map[string]any{
		"name":     strings.TrimSpace(st.editName),
		"avatar":   strings.TrimSpace(st.editAvatar),
		"color":    strings.TrimSpace(st.editColor),
		"category": botCleanCategory(st.editCategory),
	}
	if strings.TrimSpace(st.editModel) == "" {
		patch["model"] = nil
	} else {
		patch["model"] = strings.TrimSpace(st.editModel)
	}
	if !a.easytierMode {
		if strings.TrimSpace(st.editAgentID) == "" {
			patch["agentId"] = nil
		} else {
			patch["agentId"] = strings.TrimSpace(st.editAgentID)
		}
		patch["description"] = strings.TrimSpace(st.editDesc)
		patch["enabled"] = st.editEnabled
		patch["proactive"] = st.editProactive
		if strings.TrimSpace(st.editBudget) == "" {
			patch["dailyBudgetUsd"] = nil
		} else if v, err := strconv.ParseFloat(strings.TrimSpace(st.editBudget), 64); err == nil && v >= 0 {
			patch["dailyBudgetUsd"] = v
		}
	}
	sent := st.edit()
	st.busy, st.err, st.msg = true, "", ""
	go func() {
		b, err := a.client.UpdateBot(a.ctx, botID, patch)
		a.update(func() {
			st.busy = false
			if err != nil {
				st.err = d6ErrText(err)
				return
			}
			st.msg = i18n.T("settings.bots.msgSavedProfile", "Saved bot profile")
			// The fields show what the server kept, unless they were changed
			// again meanwhile. They never go back to the list: it is the old
			// one until it is read again, and the next Save would write it
			// back (Discord: Ringe).
			untouched := st.edit() == sent
			if old := a.botByID(botID); old != nil {
				untouched = untouched || st.edit() == botEditOf(old) // left and picked again
			}
			a.botPut(b)
			if cat := botCleanCategory(b.Category); cat != "" {
				a.botAddCategory(cat)
			}
			if st.selectedBotID == botID && st.loadedBotID == botID && untouched && b.ID == botID {
				st.fill(botEditOf(b))
			}
			a.botsChanged()
		})
	}()
}

func (a *App) botsSaveSoul(st *botsSettingsState, botID string) {
	if a.client == nil {
		return
	}
	content := st.soulDraft
	st.busy, st.err, st.msg = true, "", ""
	go func() {
		err := a.client.UpdateBotSoul(a.ctx, botID, content)
		a.update(func() {
			st.busy = false
			if err != nil {
				st.err = d6ErrText(err)
				return
			}
			st.soulSaved = content
			st.msg = i18n.T("settings.bots.msgSavedSoul", "Saved SOUL.md")
			a.botsChanged()
		})
	}()
}

func (a *App) botsDelete(st *botsSettingsState, botID string) {
	if a.client == nil {
		return
	}
	st.busy, st.err, st.msg = true, "", ""
	go func() {
		err := a.client.DeleteBot(a.ctx, botID)
		a.update(func() {
			st.busy = false
			if err != nil {
				st.err = d6ErrText(err)
				return
			}
			a.botDrop(botID)
			st.selectedBotID = ""
			st.loadedBotID = ""
			st.msg = i18n.T("settings.bots.msgDeleted", "Deleted bot")
			a.botsChanged()
		})
	}()
}

func (a *App) botsDecideProposal(st *botsSettingsState, proposalID, decision string) {
	if a.client == nil {
		return
	}
	st.busy, st.err, st.msg = true, "", ""
	go func() {
		err := a.client.DecideBotProposal(a.ctx, proposalID, decision)
		a.update(func() {
			st.busy = false
			if err != nil {
				st.err = d6ErrText(err)
				return
			}
			if decision == "approve" {
				st.msg = i18n.T("settings.bots.msgProposalApproved", "Proposal approved")
			} else {
				st.msg = i18n.T("settings.bots.msgProposalDismissed", "Proposal dismissed")
			}
			a.botsChanged()
		})
	}()
}

func (a *App) botsJoinGroup(st *botsSettingsState, botID string, body map[string]any) {
	if a.client == nil {
		return
	}
	st.busy, st.err, st.msg = true, "", ""
	go func() {
		_, err := a.client.JoinBotGroup(a.ctx, botID, body)
		a.update(func() {
			st.busy = false
			if err != nil {
				st.err = d6ErrText(err)
				return
			}
			st.msg = i18n.T("settings.bots.msgJoinedGroup", "Bot joined group chat")
			a.botsChanged()
		})
	}()
}

func (a *App) botsLeaveGroup(st *botsSettingsState, botID, membershipID string) {
	if a.client == nil {
		return
	}
	st.busy, st.err, st.msg = true, "", ""
	go func() {
		err := a.client.LeaveBotGroup(a.ctx, botID, membershipID)
		a.update(func() {
			st.busy = false
			if err != nil {
				st.err = d6ErrText(err)
				return
			}
			st.msg = i18n.T("settings.bots.msgLeftGroup", "Bot left group chat")
			a.botsChanged()
		})
	}()
}

func (a *App) botsCreateRoom(st *botsSettingsState) {
	if a.client == nil {
		return
	}
	var members []string
	for id, on := range st.roomMembers {
		if on {
			members = append(members, id)
		}
	}
	if len(members) == 0 {
		st.err = i18n.T("settings.bots.errPickMember", "Pick at least one bot member")
		return
	}
	body := map[string]any{
		"title":        strings.TrimSpace(st.roomTitle),
		"memberBotIds": members,
	}
	if v, err := strconv.ParseFloat(strings.TrimSpace(st.roomBudget), 64); err == nil && v >= 0 {
		body["budgetUsd"] = v
	}
	st.busy, st.err, st.msg = true, "", ""
	go func() {
		room, err := a.client.CreateRoom(a.ctx, body)
		a.update(func() {
			st.busy = false
			if err != nil {
				st.err = d6ErrText(err)
				return
			}
			st.roomTitle, st.roomOpen = "", false
			a.fetchThreads()
			a.botsChanged()
			a.d6OpenThread(room.ThreadID)
		})
	}()
}

func (a *App) botsDeleteRoom(st *botsSettingsState, threadID string) {
	if a.client == nil {
		return
	}
	deleteThread := a.easytierMode
	st.busy, st.err, st.msg = true, "", ""
	go func() {
		err := a.client.DeleteRoom(a.ctx, threadID, deleteThread)
		a.update(func() {
			st.busy = false
			if err != nil {
				st.err = d6ErrText(err)
				return
			}
			if a.easytierMode {
				st.msg = "已删除群聊"
			} else {
				st.msg = i18n.T("settings.bots.msgDeletedRoom", "Deleted room")
			}
			if deleteThread {
				a.fetchThreads()
				if a.current == threadID {
					a.navigate("")
				}
			}
			a.botsChanged()
		})
	}()
}

func botTemplateLabel(t api.BotTemplate) string {
	return i18n.T("settings.bots.templates."+t.ID, t.Name)
}

func botGroupModeLabel(mode string) string {
	switch mode {
	case "on_mention":
		return i18n.T("settings.bots.groupMode.on_mention", "When mentioned")
	case "active":
		return i18n.T("settings.bots.groupMode.active", "Every message")
	case "silent":
		return i18n.T("settings.bots.groupMode.silent", "Listens only")
	default:
		return mode
	}
}

func botPlatformLabel(platform string) string {
	switch platform {
	case "telegram":
		return i18n.T("settings.bots.platform.telegram", "Telegram")
	case "discord":
		return i18n.T("settings.bots.platform.discord", "Discord")
	case "feishu":
		return i18n.T("settings.bots.platform.feishu", "Feishu")
	case "lark":
		return i18n.T("settings.bots.platform.lark", "Lark")
	case "weixin":
		return i18n.T("settings.bots.platform.weixin", "WeChat")
	case "team":
		return i18n.T("settings.bots.platform.team", "Team")
	default:
		return platform
	}
}

func botGoalStatusLabel(status string) string {
	switch status {
	case "planning":
		return i18n.T("bots.goal.status.planning", "Planning")
	case "awaiting_plan_ok":
		return i18n.T("bots.goal.status.awaiting_plan_ok", "Awaiting approval")
	case "executing":
		return i18n.T("bots.goal.status.executing", "Executing")
	case "review":
		return i18n.T("bots.goal.status.review", "In review")
	case "done":
		return i18n.T("bots.goal.status.done", "Done")
	case "cancelled":
		return i18n.T("bots.goal.status.cancelled", "Cancelled")
	default:
		return status
	}
}

func botTaskStatusLabel(status string) string {
	switch status {
	case "todo":
		return i18n.T("bots.goal.taskStatus.todo", "To do")
	case "running":
		return i18n.T("bots.goal.taskStatus.running", "Running")
	case "waiting_approval":
		return i18n.T("bots.goal.taskStatus.waiting_approval", "Waiting approval")
	case "review":
		return i18n.T("bots.goal.taskStatus.review", "In review")
	case "done":
		return i18n.T("bots.goal.taskStatus.done", "Done")
	case "failed":
		return i18n.T("bots.goal.taskStatus.failed", "Failed")
	case "blocked":
		return i18n.T("bots.goal.taskStatus.blocked", "Blocked")
	default:
		return status
	}
}

// botsQualifyModel is a bot model saved by its bare id (before the editor
// saved "providerId:modelId") as the one model it names, so the picker
// shows it and the next save stores it whole; else model as it is.
func botsQualifyModel(models []api.Model, model string) string {
	if model == "" {
		return model
	}
	var hit string
	for _, m := range models {
		full := m.ProviderID + ":" + m.ID
		if full == model {
			return model
		}
		if m.ID == model {
			if hit != "" {
				return model // more than one provider has it
			}
			hit = full
		}
	}
	if hit != "" {
		return hit
	}
	return model
}

// botsTell says once, in a toast, what the last action came to.
func (a *App) botsTell(st *botsSettingsState) {
	if st.msg != st.toldMsg {
		if st.toldMsg = st.msg; st.msg != "" {
			a.dataSToast(toastSuccess, st.msg)
		}
	}
	if st.err != st.toldErr {
		if st.toldErr = st.err; st.err != "" {
			a.dataSToast(toastError, st.err)
		}
	}
}

// botsProposals are the bots Alma would like to make, waiting for a yes.
func (a *App) botsProposals(c *ui.Context, p *theme.Palette, st *botsSettingsState) {
	T := i18n.T
	if len(a.bots.proposals) == 0 {
		return
	}
	sGroup(c, p, T("settings.bots.proposals", "Proposed bots"), func() {
		for _, prop := range a.bots.proposals {
			id, in := prop.ID, prop.Input
			sItemRow(c, p, "prop-"+id, sItem{
				name: in.Name, sub: prop.Reason, subLines: 2,
				lead: func() {
					var av *string
					if strings.TrimSpace(in.Avatar) != "" {
						av = &in.Avatar
					}
					botAvatar(c.Key("av"), p, av, "", in.Name, 28, false)
				},
				tail: func() {
					if sButton(c.Key("no"), p, btnOutline, T("settings.bots.dismiss", "Dismiss"), st.busy).Clicked() {
						a.botsDecideProposal(st, id, "deny")
					}
					if sButton(c.Key("ok"), p, btnPrimary, T("settings.bots.approve", "Approve"), st.busy).Clicked() {
						a.botsDecideProposal(st, id, "approve")
					}
				},
			})
		}
	})
}

// botsRoster lists the bots; the one picked is set up in the groups below.
func (a *App) botsRoster(c *ui.Context, p *theme.Palette, st *botsSettingsState) {
	T := i18n.T
	n := ""
	if len(a.bots.bots) > 0 {
		n = strconv.Itoa(len(a.bots.bots))
	}
	heading := T("settings.bots.heading", "Personal bots")
	if a.easytierMode {
		heading = "机器人"
	}
	a2Mark(c, p, "settings-bots-roster", sGroupActs(c, p, heading, n, func() {
		if sActText(c.Key("new"), p, btnGhost, artXIPlus, T("settings.bots.newBot", "New bot"), st.newOpen) {
			st.newOpen = true
		}
	}, func() {
		if len(a.bots.bots) == 0 {
			sLoadingRow(c, p) // there is always the default bot
			return
		}
		ui.Column(c).Gap(sgTextY).Padding(sgCardPadX - sgListItemPad).Children(func() {
			for i := range a.bots.bots {
				a.botsRosterItem(c.Key("bot-row-"+a.bots.bots[i].ID), p, st, a.bots.bots[i])
			}
		})
	}))
}

// botsRosterItem is one bot of the roster. Its Delete sits on the row
// itself: the page opens on the default bot, which can't be deleted, so a
// Delete only in the groups below went unseen (X: @AXmake110).
func (a *App) botsRosterItem(c *ui.Context, p *theme.Palette, st *botsSettingsState, b api.BotProfile) {
	T := i18n.T
	sel := b.ID == st.selectedBotID
	pick := func() {
		st.selectedBotID = b.ID
		st.loadedBotID = ""
	}
	row := ui.Row(c).AlignItems(ui.Center).Padding(sgIconX, sgListItemPad).Gap(sgListItemPad).Radius(radiusMd)
	shown := float32(0)
	if sel || row.Hovered() {
		shown = 1
	}
	switch {
	case sel:
		row.Background(p.Muted)
	case row.Hovered():
		row.Background(rowHover(p))
	}
	row.Transition(colorFade(hoverDuration))
	op := fadeValue(row, sItemActKey{}, shown, hoverDuration)
	row.Children(func() {
		rowLabel := b.Name + "  @" + b.Slug
		if a.easytierMode && b.IsDefault {
			rowLabel = b.Name
		}
		it := ui.ButtonBase(c.Key("pick")).Grow(1).Shrink(1).MinWidth(0).Gap(sgListItemPad).AlignItems(ui.Center).
			Label(rowLabel)
		if it.Clicked() {
			pick()
		}
		it.Children(func() {
			if b.IsDefault {
				if a.easytierMode {
					usePix := b.Avatar == nil || strings.TrimSpace(*b.Avatar) == "" || strings.TrimSpace(*b.Avatar) == "f:pebble:calm" || strings.TrimSpace(*b.Avatar) == "p:9"
					if usePix {
						if bm := pixAvatar(); bm != nil {
							ui.Box(c.Key("av-pix")).Size(30, 30).ForceRadius(15).Clip().Shrink(0).
								Background(mascotDisc(p)).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
								ui.Image(c, bm).Size(30, 30).Shrink(0)
							})
						} else {
							botAvatarLive(c.Key("av"), p, b.Avatar, b.Color, b.Slug, 30, a.botMoodOf(&b), "set", true)
						}
					} else {
						botAvatarLive(c.Key("av"), p, b.Avatar, b.Color, b.Slug, 30, a.botMoodOf(&b), "set", true)
					}
				} else {
					hdsBitmaps()
					if icon := hdsAlmaIcon(); icon != nil {
						ui.Box(c.Key("av-alma")).Size(30, 30).ForceRadius(15).Clip().Shrink(0).
							Background(mascotDisc(p)).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
							ui.Image(c, icon).Size(30, 30).Shrink(0)
						})
					} else {
						botAvatarLive(c.Key("av"), p, b.Avatar, b.Color, b.Slug, 30, a.botMoodOf(&b), "set", true)
					}
				}
			} else {
				botAvatarLive(c.Key("av"), p, b.Avatar, b.Color, b.Slug, 30, a.botMoodOf(&b), "set", true)
			}
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(sgTextY).Children(func() {
				ui.Row(c).Gap(sgBadgeX).AlignItems(ui.Center).MinWidth(0).Children(func() {
					sItemName(c, p, sItem{name: b.Name, dim: !b.Enabled})
					quiet := "@" + b.Slug
					if a.easytierMode && b.IsDefault {
						quiet = T("settings.bots.badgeDefault", "Default")
					} else if b.IsDefault {
						quiet += " · " + T("settings.bots.badgeDefault", "Default")
					} else if a.easytierMode && strings.TrimSpace(b.Category) != "" {
						quiet = strings.TrimSpace(b.Category) + " · @" + b.Slug
					}
					if !b.Enabled {
						quiet += " · " + T("settings.bots.badgeDisabled", "Off")
					}
					ui.Text(c, quiet).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).MaxLines(1).Shrink(0)
				})
				if sub := a.botRosterSubText(&b); sub != "" {
					sItemSub(c, p, sItem{sub: sub}).MaxLines(1).Ellipsis("…")
				}
			})
		})
		ui.Row(c).Gap(sgTextY).AlignItems(ui.Center).Shrink(0).Children(func() {
			if b.Enabled && sItemAct(c.Key("dm"), p, siPeopleMessageCircle, T("settings.bots.openDM", "Open 1:1 DM"), op) {
				a.openBotDM(b.ID)
			}
			if !b.IsDefault && sItemDel(c.Key("del"), p, luTrash2, T("settings.bots.delete", "Delete"), op) && !st.busy {
				st.del.ask(b)
			}
		})
	})
	row.ContextMenu(func(m *ui.Menu) {
		if m.Item(T("settings.bots.openDM", "Open 1:1 DM")).Disabled(!b.Enabled).Chosen() {
			a.openBotDM(b.ID)
		}
		if m.Item(T("settings.bots.edit", "Edit")).Chosen() {
			pick()
		}
		if !b.IsDefault {
			m.Separator()
			if m.Item(T("settings.bots.deleteBotMenu", "Delete bot…")).Disabled(st.busy).Chosen() {
				st.del.ask(b)
			}
		}
	})
}

func (a *App) botsSettingsEnsureDefaults(st *botsSettingsState) {
	st.ensureDefaults()
	if a.easytierMode && st.newAvatar == "f:orb:calm" && !st.newPicker.emojiMode {
		st.newAvatar = "p:1"
	}
	if a.easytierMode && st.newHarness == "" {
		st.newHarness = etHarnessAlma
	}
}

const etHarnessAlma = "__alma__"

func (a *App) etBotHarnessOptions() []selOpt {
	opts := []selOpt{{value: etHarnessAlma, label: etBrandName + "（内置）"}}
	seen := map[string]bool{}
	for i := range a.models {
		m := &a.models[i]
		if m.ProviderType != "acp" || m.ProviderID == "" || seen[m.ProviderID] {
			continue
		}
		seen[m.ProviderID] = true
		opts = append(opts, selOpt{value: m.ProviderID, label: botHarness(m)})
	}
	return opts
}

func (a *App) etBotHarnessOfModel(modelKey string) string {
	trimmed := strings.TrimSpace(modelKey)
	if trimmed == "" {
		return etHarnessAlma
	}
	pid, id, hasColon := strings.Cut(trimmed, ":")
	for i := range a.models {
		m := &a.models[i]
		if hasColon && m.ProviderID == pid && m.ID == id {
			if m.ProviderType == "acp" {
				return m.ProviderID
			}
			return etHarnessAlma
		}
		if !hasColon && m.ID == trimmed {
			if m.ProviderType == "acp" {
				return m.ProviderID
			}
			return etHarnessAlma
		}
	}
	return etHarnessAlma
}

func etBotCleanModelLabel(m *api.Model) string {
	label := cmp.Or(m.Name, m.ID)
	if m.ProviderID == "pi-acp" {
		label = strings.TrimPrefix(label, "magpie/")
	}
	return label
}

func etIsNonChatModel(m *api.Model) bool {
	if m == nil {
		return false
	}
	if m.Capabilities.FunctionCalling {
		return false
	}
	lower := strings.ToLower(m.ID)
	return strings.Contains(lower, "embed") || strings.Contains(lower, "image")
}

func (a *App) etBotModelOptsForHarness(harnessID string) []selOpt {
	if harnessID == "" || harnessID == etHarnessAlma {
		opts := []selOpt{{value: "", label: "跟随默认模型"}}
		for i := range a.models {
			m := &a.models[i]
			if m.ProviderType == "acp" {
				continue
			}
			if etIsNonChatModel(m) {
				continue
			}
			opts = append(opts, selOpt{value: m.Key(), label: etBotCleanModelLabel(m)})
		}
		return opts
	}
	opts := []selOpt{}
	for i := range a.models {
		m := &a.models[i]
		if m.ProviderID != harnessID {
			continue
		}
		opts = append(opts, selOpt{value: m.Key(), label: etBotCleanModelLabel(m)})
	}
	return opts
}

func (a *App) etBotSwitchHarnessModel(curModelKey, nextHarnessID string) string {
	bare := strings.TrimSpace(curModelKey)
	if _, rest, ok := strings.Cut(bare, ":"); ok {
		bare = rest
	}
	bare = strings.TrimPrefix(bare, "magpie/")

	first := ""
	for i := range a.models {
		m := &a.models[i]
		matchesHarness := false
		if nextHarnessID == "" || nextHarnessID == etHarnessAlma {
			matchesHarness = m.ProviderType != "acp" && !etIsNonChatModel(m)
		} else {
			matchesHarness = m.ProviderID == nextHarnessID
		}
		if !matchesHarness {
			continue
		}
		if first == "" {
			first = m.Key()
		}
		if bare != "" && (m.ID == bare || strings.TrimPrefix(m.ID, "magpie/") == bare) {
			return m.Key()
		}
	}
	if nextHarnessID == "" || nextHarnessID == etHarnessAlma {
		return ""
	}
	return first
}

func (a *App) botRosterSubText(b *api.BotProfile) string {
	if a.easytierMode {
		key := ""
		if b.Model != nil {
			key = strings.TrimSpace(*b.Model)
		}
		if key == "" && b.DmThreadID != nil {
			if t := a.threadByID(*b.DmThreadID); t != nil {
				key = t.Model
			}
		}
		if key == "" {
			key = a.defaultModel
		}
		key = botsQualifyModel(a.models, key)
		harness, model := a.botRunsOn(key)
		if harness == "" || harness == almaHarness {
			harness = etBrandName
		}
		model = strings.TrimPrefix(model, "magpie/")
		if model == "" {
			model = "默认模型"
		}
		return harness + " · " + model
	}
	var agentPart string
	if b.AgentID != nil && strings.TrimSpace(*b.AgentID) != "" {
		agentPart = a.botAgentLabel(*b.AgentID)
	}
	runs := a.botRunsLabel(b)
	if agentPart != "" {
		if runs != "" {
			runs = agentPart + " · " + runs
		} else {
			runs = agentPart
		}
	}
	return botRosterSub(runs, *b)
}

// botRosterSub is what the bot runs on, what it is for, what it spent today
// of its budget, and how many group chats it is in.
func botRosterSub(runs string, b api.BotProfile) string {
	T := i18n.T
	var parts []string
	if runs != "" {
		parts = append(parts, runs)
	}
	if d := strings.TrimSpace(b.Description); d != "" {
		parts = append(parts, d)
	}
	if b.DailyBudgetUsd != nil {
		parts = append(parts, T("settings.bots.spentBudget", "Spent {{spent}} / {{budget}}", "spent", d6Money(b.SpentTodayUsd), "budget", d6Money(*b.DailyBudgetUsd)))
	}
	switch n := len(b.Groups); {
	case n == 1:
		parts = append(parts, T("settings.bots.groupCount_one", "{{count}} group", "count", n))
	case n > 1:
		parts = append(parts, T("settings.bots.groupCount_other", "{{count}} groups", "count", n))
	}
	return strings.Join(parts, " · ")
}

// botsAvatarRow shows the face and opens the picker under itself.
func (a *App) botsAvatarRow(c *ui.Context, p *theme.Palette, key string, open *bool, ps *botAvatarPickerState, avatar, color *string, seed string) {
	T := i18n.T
	title := T("settings.bots.avatar", "Avatar")
	spec := sRowSpec{title: title, control: func() {
		if mgPick(c, p, "face", pickOpt{label: T("settings.bots.change", "Change"), open: *open, lead: func(ui.Color) {
			if a.easytierMode && seed == "alma" && (*avatar == "" || *avatar == "f:pebble:calm") {
				if bm := pixAvatar(); bm != nil {
					ui.Box(c.Key("av-pix-sm")).Size(18, 18).ForceRadius(9).Clip().Shrink(0).
						Background(mascotDisc(p)).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
						ui.Image(c, bm).Size(18, 18).Shrink(0)
					})
					return
				}
			}
			av := *avatar
			botAvatar(c.Key("av"), p, &av, *color, seed, 18, false)
		}}).Clicked() {
			*open = !*open
		}
	}}
	if *open {
		spec.below = func() { botAvatarPicker(c, p, key, a.botPicPick, ps, avatar, color, seed) }
	}
	sRowOf(c.Key("avatar"), p, spec)
}

// botsNewForm makes a bot: from a template at once, or from a name.
func (a *App) botsNewForm(c *ui.Context, p *theme.Palette, st *botsSettingsState) {
	T := i18n.T
	if a.easytierMode && st.newHarness == "" {
		st.newHarness = etHarnessAlma
	}
	var harnessOpts, modelOpts []selOpt
	if a.easytierMode {
		harnessOpts = a.etBotHarnessOptions()
		modelOpts = a.etBotModelOptsForHarness(st.newHarness)
	} else {
		modelOpts = []selOpt{{value: "", label: T("settings.bots.defaultModel", "Default model")}}
		for i := range a.models {
			m := &a.models[i]
			label := cmp.Or(m.Name, m.ID)
			if h := botHarness(m); h != almaHarness {
				label = botRanLabel("", h, label)
			}
			modelOpts = append(modelOpts, selOpt{value: m.ProviderID + ":" + m.ID, label: label})
		}
	}
	sGroup(c, p, T("settings.bots.newBot", "New bot"), func() {
		if !a.easytierMode && len(a.bots.templates) > 0 {
			sAreaRow(c.Key("tpl"), p, T("settings.bots.fromTemplate", "From a template"), "", func() {
				ui.Row(c).Gap(sgStep6).Wrap().Children(func() {
					for _, t := range a.bots.templates {
						av := t.Avatar
						if botChipButton(c.Key("tpl-"+t.ID), p, btnOutline, &av, t.Color, t.ID, botTemplateLabel(t), st.busy).Clicked() {
							a.botsCreateFromTemplate(st, t.ID)
						}
					}
				})
			})
		}
		a.botsAvatarRow(c.Key("av"), p, "nb-picker", &st.newPickerOpen, &st.newPicker, &st.newAvatar, &st.newColor, "new")
		name := T("settings.bots.name", "Name")
		sRow(c.Key("name"), p, name, "", func() {
			g3ShellInput(c.Key("nb-name"), p, &st.newName, T("settings.bots.namePlaceholder", "Designer")).Label(name).Width(sTextW)
		})
		if a.easytierMode {
			a.botsCategoryRow(c.Key("cat"), p, "nb-cat", &st.newCategory)
			sRow(c.Key("agent"), p, "Agent", "服务端配置", func() {
				if v, ok := a.sw.rowSelect(c, p, "nb-agent", st.newHarness, harnessOpts); ok {
					st.newHarness = v
					st.newModel = a.etBotSwitchHarnessModel(st.newModel, v)
				}
			})
			sRow(c.Key("model"), p, "模型", "服务端 Magpie", func() {
				if v, ok := a.sw.rowSelect(c, p, "nb-model", st.newModel, modelOpts); ok {
					st.newModel = v
				}
			})
			sAreaRow(c.Key("soul"), p, "灵魂（SOUL.md）", "可选，使用 Markdown 描述性格与职责", func() {
				botsArea(c.Key("nb-soul"), p, &st.newSoul, "使用 Markdown 定义这个机器人的灵魂、性格、专长与边界…").Label("SOUL.md")
			})
		} else {
			role := T("settings.bots.description", "Role")
			sRow(c.Key("role"), p, role, "", func() {
				g3ShellInput(c.Key("nb-desc"), p, &st.newDesc, T("settings.bots.rolePlaceholder", "What it is good at")).Label(role).Width(sTextW)
			})
		}
		botsFormFoot(c.Key("foot"), p, T("settings.bots.createBot", "Create bot"), st.busy, strings.TrimSpace(st.newName) == "",
			func() { st.newOpen = false }, func() { a.botsCreateCustom(st) })
	})
}

// botsFormFoot ends a form of the page: Cancel, and what it does.
func botsFormFoot(c *ui.Context, p *theme.Palette, label string, busy, blank bool, cancel, ok func()) {
	sBlock(c, p, func() {
		ui.Row(c).Gap(sgInlineX).Justify(ui.End).Children(func() {
			if sButton(c.Key("cancel"), p, btnOutline, i18n.T("common.cancel", "Cancel"), false).Clicked() {
				cancel()
			}
			if sButton(c.Key("ok"), p, btnPrimary, label, busy || blank).Clicked() {
				ok()
			}
		})
	})
}

// botsProfile is who the picked bot is. Nothing is saved while it is typed;
// the button that saves it is there once something differs.
func (a *App) botsProfile(c *ui.Context, p *theme.Palette, st *botsSettingsState, bot *api.BotProfile) {
	T := i18n.T
	st.editModel = botsQualifyModel(a.models, st.editModel)
	saved := botEditOf(bot)
	saved.model = botsQualifyModel(a.models, saved.model)
	var harnessOpts, modelOpts, agentOpts []selOpt
	if a.easytierMode {
		if st.editHarness == "" || st.edit() == saved {
			st.editHarness = a.etBotHarnessOfModel(st.editModel)
		}
		harnessOpts = a.etBotHarnessOptions()
		modelOpts = a.etBotModelOptsForHarness(st.editHarness)
	} else {
		modelOpts = []selOpt{{value: "", label: T("settings.bots.defaultModel", "Default model")}}
		for i := range a.models {
			m := &a.models[i]
			label := cmp.Or(m.Name, m.ID)
			if h := botHarness(m); h != almaHarness {
				label = botRanLabel("", h, label) // the same model may be on offer in both
			}
			// "providerId:modelId", as every model setting: a bare id read its
			// first ":" as the provider's end, so an Ollama tag
			// "deepseek-v4.1-flash:1214" named no provider (Discord: Pin).
			modelOpts = append(modelOpts, selOpt{value: m.ProviderID + ":" + m.ID, label: label})
		}
		agentOpts = a.botAgentSelectOpts(st.editAgentID)
	}

	sGroupActs(c, p, bot.Name, "", func() {
		if bot.Enabled && sAct(c.Key("dm"), p, siPeopleMessageCircle, T("settings.bots.openDM", "Open 1:1 DM")) {
			a.openBotDM(bot.ID)
		}
	}, func() {
		a.botsAvatarRow(c.Key("av"), p, "ed-picker-"+bot.ID, &st.editPickerOpen, &st.editPicker, &st.editAvatar, &st.editColor, bot.Slug)
		name := T("settings.bots.name", "Name")
		sRow(c.Key("name"), p, name, "", func() {
			g3ShellInput(c.Key("ed-name"), p, &st.editName, "").Label(name).Width(sTextW)
		})
		if !a.easytierMode {
			role := T("settings.bots.description", "Role")
			sRow(c.Key("role"), p, role, "", func() {
				g3ShellInput(c.Key("ed-desc"), p, &st.editDesc, T("settings.bots.rolePlaceholder", "What it is good at")).Label(role).Width(sTextW)
			})
		} else if !bot.IsDefault {
			a.botsCategoryRow(c.Key("cat"), p, "ed-cat-"+bot.ID, &st.editCategory)
		}
		agentDesc := ""
		if a.easytierMode {
			agentDesc = "服务端配置"
			sRow(c.Key("agent"), p, "Agent", agentDesc, func() {
				if v, ok := a.sw.rowSelect(c, p, "bot-agent-"+bot.ID, st.editHarness, harnessOpts); ok {
					st.editHarness = v
					st.editModel = a.etBotSwitchHarnessModel(st.editModel, v)
				}
			})
		} else {
			sRow(c.Key("agent"), p, "Agent", agentDesc, func() {
				if v, ok := a.sw.rowSelect(c, p, "bot-agent-"+bot.ID, st.editAgentID, agentOpts); ok {
					st.editAgentID = v
				}
			})
		}
		modelDesc := ""
		if a.easytierMode {
			modelDesc = "服务端 Magpie"
		}
		sRow(c.Key("model"), p, T("settings.bots.model", "Model"), modelDesc, func() {
			if v, ok := a.sw.rowSelect(c, p, "bot-model-"+bot.ID, st.editModel, modelOpts); ok {
				st.editModel = v
			}
		})
		if !a.easytierMode {
			budget := T("settings.bots.dailyBudget", "Daily budget")
			sRow(c.Key("budget"), p, budget, "", func() {
				sNumUnit(c, p, "USD", 1e8, func() ui.Element {
					return g3ShellInput(c.Key("ed-budget"), p, &st.editBudget, T("settings.bots.noLimit", "No limit")).Label(budget)
				})
			})
			if sSwitchRow(c.Key("proactive"), p, T("settings.bots.proactive", "Proactive"), T("settings.bots.proactiveHint", "Allow this bot to run scheduled check-ins and background tasks."), st.editProactive, false) {
				st.editProactive = !st.editProactive
			}
			if sSwitchRow(c.Key("enabled"), p, T("settings.bots.enabled", "Enabled"), T("settings.bots.enabledHint", "Disabled bots do not answer mentions or join rooms."), st.editEnabled, false) {
				st.editEnabled = !st.editEnabled
			}
		}
		if st.edit() != saved {
			botsFormFoot(c.Key("foot"), p, T("settings.bots.saveProfile", "Save profile"), st.busy, false,
				func() {
					st.fill(saved)
					st.editHarness = a.etBotHarnessOfModel(saved.model)
				}, func() { a.botsSaveProfile(st, bot.ID) })
		}
	})
}

// botsPersonality is the bot's SOUL.md.
func (a *App) botsPersonality(c *ui.Context, p *theme.Palette, st *botsSettingsState, bot *api.BotProfile) {
	T := i18n.T
	title := T("settings.bots.personality", "Personality")
	placeholder := T("settings.bots.soulPlaceholder", "Define this bot's persona, role, strengths, and boundaries…")
	saveLabel := T("settings.bots.saveSoul", "Save SOUL.md")
	if a.easytierMode {
		title = "灵魂"
		placeholder = "使用 Markdown 定义这个机器人的灵魂、性格、专长与边界…"
		saveLabel = "保存 SOUL.md"
	}
	sGroupNote(c, p, title, "SOUL.md", func() {
		sBlock(c, p, func() {
			ui.Column(c).Gap(sgFieldY).Children(func() {
				if st.soulErr != "" {
					ui.Text(c, st.soulErr).FontSize(textXs).LineHeight(lhXs).TextColor(p.Destructive)
				}
				botsArea(c.Key("ed-soul"), p, &st.soulDraft, placeholder).
					ReadOnly(!st.soulReady()).Label("SOUL.md")
				retry := a.client != nil && !st.soulLoading && !st.soulReady()
				if !retry && (!st.soulReady() || st.soulDraft == st.soulSaved) {
					return
				}
				ui.Row(c).Justify(ui.End).Children(func() {
					if retry {
						if sButton(c.Key("retry"), p, btnOutline, T("common.retry", "Retry"), false).Clicked() {
							st.err = ""
							a.botsLoadSoul(st, bot.ID)
						}
						return
					}
					if sButton(c.Key("save"), p, btnPrimary, saveLabel, st.busy).Clicked() {
						a.botsSaveSoul(st, bot.ID)
					}
				})
			})
		})
	})
}

// botsArea is one of the bot's files: as tall as its text up to 14 lines,
// then it scrolls.
func botsArea(c *ui.Context, p *theme.Palette, text *string, placeholder string) ui.Element {
	return g3Textarea(c, p, text, placeholder, 14).MinHeight(110)
}

// botsAddMenu is the button at a group's caption that lists what can be
// added to it.
func botsAddMenu(c *ui.Context, p *theme.Palette, label string, off bool, menu func(m *ui.Menu)) {
	mgBtn(c, p, btnOpt{V: btnGhost, Sm: true, Icon: artXIPlus, Label: label, Disabled: off}).Height(sgActH).Shrink(0).Menu(menu)
}

// botsChat is a chat a bot is in, as a row: its name, and the app it is in
// as a quiet word after it.
func botsChat(c *ui.Context, p *theme.Palette, name, app string) sItem {
	return sItem{name: name, badges: func() {
		ui.Text(c, app).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).MaxLines(1).Shrink(0)
	}}
}

// botsChatByID is the form for a chat that is not in the list: the app it is
// in, its ID, and a name for it.
func (a *App) botsChatByID(c *ui.Context, p *theme.Palette, id string, platform, chat, name *string, ok string, busy bool, cancel, add func()) {
	T := i18n.T
	sRow(c.Key("plat"), p, T("settings.bots.app", "App"), "", func() {
		var opts []selOpt
		for _, pl := range []string{"telegram", "discord", "feishu", "lark", "weixin"} {
			opts = append(opts, selOpt{value: pl, label: botPlatformLabel(pl)})
		}
		if v, picked := a.sw.rowSelect(c, p, id, *platform, opts); picked {
			*platform = v
		}
	})
	idLabel := T("settings.bots.chatIdPlaceholder", "Chat ID")
	sRow(c.Key("id"), p, idLabel, "", func() {
		g3ShellInput(c.Key("in"), p, chat, "").Label(idLabel).Width(sTextW)
	})
	nameLabel := T("settings.bots.name", "Name")
	sRow(c.Key("name"), p, nameLabel, "", func() {
		g3ShellInput(c.Key("in"), p, name, T("settings.bots.groupLabelPlaceholder", "Optional")).Label(nameLabel).Width(sTextW)
	})
	botsFormFoot(c.Key("foot"), p, ok, busy, strings.TrimSpace(*chat) == "", cancel, add)
}

// botTargetLabel names a chat a bot could be in: "[Feishu] Design".
func botTargetLabel(t api.GroupTarget) string {
	return fmt.Sprintf("[%s] %s", botPlatformLabel(t.Platform), t.TargetName)
}

// botsRoomsSection is the rooms where several bots work together, and the
// form for a new one.
func (a *App) botsRoomsSection(c *ui.Context, p *theme.Palette, st *botsSettingsState) {
	T := i18n.T
	n := ""
	if len(a.bots.rooms) > 0 {
		n = strconv.Itoa(len(a.bots.rooms))
	}
	heading := T("settings.bots.roomsHeading", "Bot rooms")
	newLabel := T("settings.bots.newRoom", "New room")
	if a.easytierMode {
		heading = "群聊"
		newLabel = "新建群聊"
	}
	a2Mark(c, p, "settings-bots-rooms", sGroupActs(c, p, heading, n, func() {
		if sActText(c.Key("new"), p, btnGhost, artXIPlus, newLabel, st.roomOpen) {
			st.roomOpen = true
		}
	}, func() {
		for _, r := range a.bots.rooms {
			var names []string
			for _, m := range r.Members {
				if a.easytierMode {
					names = append(names, m.Name)
				} else {
					names = append(names, "@"+m.Slug)
				}
			}
			sub := strings.Join(names, ", ")
			if r.Paused {
				sub += " · " + T("settings.bots.paused", "Paused")
			}
			sItemRow(c, p, "room-"+r.ThreadID, sItem{icon: siPeopleUsers, name: r.Title, sub: sub, dim: r.Paused, acts: func(op float32) {
				if sItemAct(c.Key("open"), p, siPeopleMessageCircle, T("settings.bots.open", "Open"), op) {
					a.d6OpenThread(r.ThreadID)
				}
				if sItemDel(c.Key("del"), p, luTrash2, T("settings.bots.delete", "Delete"), op) && !st.busy {
					a.botsDeleteRoom(st, r.ThreadID)
				}
			}})
		}
		if st.roomOpen {
			a.botsRoomForm(c.Key("form"), p, st)
		} else if len(a.bots.rooms) == 0 {
			emptyTitle := T("settings.bots.noRooms", "No rooms yet")
			emptySub := T("settings.bots.roomsIntro", "Several bots plan, argue and work together in one chat.")
			if a.easytierMode {
				emptyTitle = "暂无群聊"
				emptySub = "可将多个机器人（含 Pix）拉入同一个群聊协作对话。"
			}
			sEmptyRow(c.Key("none"), p, emptyTitle, emptySub)
		}
	}))
}

type botCatSettingsDrag string

func (a *App) botsCategoriesSection(c *ui.Context, p *theme.Palette, st *botsSettingsState) {
	cats := a.botAllCategories()
	if st.catDragName != "" && len(st.catDragLocal) > 0 {
		cats = st.catDragLocal
	}
	n := ""
	if len(cats) > 0 {
		n = strconv.Itoa(len(cats))
	}
	finishCatDrag := func() {
		if st.catDragName == "" {
			return
		}
		was, now := st.catDragInit, st.catDragLocal
		st.catDragName, st.catDragInit, st.catDragLocal, st.catDragOver = "", nil, nil, ""
		if len(now) > 0 && !slices.Equal(was, now) {
			a.botSaveCategories(now)
		}
	}
	counts := map[string]int{}
	for i := range a.bots.bots {
		if a.bots.bots[i].IsDefault {
			continue
		}
		if cat := botCleanCategory(a.bots.bots[i].Category); cat != "" {
			counts[cat]++
		}
	}
	a2Mark(c, p, "settings-bots-categories", sGroupActs(c, p, "分类", n, func() {
		if sActText(c.Key("cat-new"), p, btnGhost, artXIPlus, "新建分类", st.catAddOpen) {
			st.catAddOpen = !st.catAddOpen
			st.catEditOld = ""
		}
	}, func() {
		if st.catAddOpen {
			submitAdd := func() {
				if a.botAddCategory(st.catAddText) {
					st.catAddText = ""
					st.catAddOpen = false
				}
			}
			ui.Row(c.Key("cat-add-row")).FillWidth().AlignItems(ui.Center).Gap(8).Padding(8, 12).Children(func() {
				in := g3ShellInput(c.Key("cat-add-in"), p, &st.catAddText, "输入新分类名").Label("新建分类").Grow(1)
				if in.Submitted() {
					submitAdd()
				}
				if g4Btn(c.Key("cat-add-ok"), p, g4B{v: g4Primary, label: "添加", disabled: botCleanCategory(st.catAddText) == ""}).Clicked() {
					submitAdd()
				}
				if g4Btn(c.Key("cat-add-cancel"), p, g4B{v: g4Outline, label: "取消"}).Clicked() {
					st.catAddOpen = false
					st.catAddText = ""
				}
			})
		}
		anyDragging := false
		over := ""
		for _, cat := range slices.Clone(cats) {
			if st.catEditOld == cat {
				submitRename := func() {
					clean := botCleanCategory(st.catEditText)
					if clean == "" {
						return
					}
					if clean != cat {
						a.botRenameCategory(cat, clean)
					}
					st.catEditOld = ""
					st.catEditText = ""
				}
				ui.Row(c.Key("cat-edit-"+cat)).FillWidth().AlignItems(ui.Center).Gap(8).Padding(8, 12).Children(func() {
					in := g3ShellInput(c.Key("cat-edit-in-"+cat), p, &st.catEditText, "输入新的分类名").Label("重命名分类").Grow(1)
					if in.Submitted() {
						submitRename()
					}
					if g4Btn(c.Key("cat-edit-ok-"+cat), p, g4B{v: g4Primary, label: "保存", disabled: botCleanCategory(st.catEditText) == ""}).Clicked() {
						submitRename()
					}
					if g4Btn(c.Key("cat-edit-cancel-"+cat), p, g4B{v: g4Outline, label: "取消"}).Clicked() {
						st.catEditOld = ""
						st.catEditText = ""
					}
				})
				continue
			}
			sub := fmt.Sprintf("%d 个机器人", counts[cat])
			row := sItemRow(c, p, "cat-"+cat, sItem{
				lead: func() {
					ui.Row(c).AlignItems(ui.Center).Gap(6).Shrink(0).Children(func() {
						ui.Box(c).Shrink(0).Cursor(ui.CursorGrab).Children(func() {
							ui.Icon(c, siPromptsGripVertical).Size(14, 14).TextColor(p.MutedForeground.Alpha(0.55))
						})
						ui.Icon(c, luFolder).Size(15, 15).Shrink(0).TextColor(p.MutedForeground)
					})
				},
				name: cat, sub: sub, acts: func(op float32) {
				if sItemAct(c.Key("ren"), p, hdsIPencil, "重命名", op) {
					st.catAddOpen = false
					st.catEditOld = cat
					st.catEditText = cat
				}
				if sItemDel(c.Key("del"), p, luTrash2, "删除", op) {
					a.botDeleteCategory(cat)
				}
			}}).Drag(botCatSettingsDrag(cat)).Label(cat)
			if row.Dragging() {
				anyDragging = true
				if st.catDragName == "" {
					st.catDragName = cat
					st.catDragInit = slices.Clone(cats)
					st.catDragLocal = slices.Clone(cats)
					st.catDragOver = ""
				}
			}
			if v, ok := ui.DragOver[botCatSettingsDrag](row); ok && st.catDragName == string(v) {
				over = cat
			}
			if _, ok := ui.Drop[botCatSettingsDrag](row); ok && st.catDragName != "" {
				finishCatDrag()
			}
			if st.catDragName == cat {
				row.Background(p.Muted).Opacity(0.5)
			}
		}
		if st.catDragName != "" && over != st.catDragOver {
			st.catDragOver = over
			if over != "" && over != st.catDragName {
				from, to := slices.Index(st.catDragLocal, st.catDragName), slices.Index(st.catDragLocal, over)
				if from >= 0 && to >= 0 {
					st.catDragLocal = slices.Insert(slices.Delete(slices.Clone(st.catDragLocal), from, from+1), to, st.catDragName)
					c.Invalidate()
				}
			}
		}
		if st.catDragName != "" && !anyDragging {
			finishCatDrag()
		}
		if len(cats) == 0 && !st.catAddOpen {
			sEmptyRow(c.Key("none"), p, "暂无自定义分类", "可在此手动新建、拖拽排序、重命名或删除分类，也可在侧边栏直接拖拽分类排序或拖动机器人归类。")
		}
	}))
}

func (a *App) botsCategoryRow(c *ui.Context, p *theme.Palette, key string, val *string) {
	cats := a.botAllCategories()
	sAreaRow(c, p, "分类", "侧边栏自动按分类折叠", func() {
		ui.Column(c).FillWidth().Gap(sgStep6).Children(func() {
			g3ShellInput(c.Key(key), p, val, "输入自定义分类名（留空为未分类）").Label("分类").Width(sTextW)
			cur := strings.TrimSpace(*val)
			if len(cats) > 0 || cur != "" {
				ui.Row(c).Gap(6).Wrap().Children(func() {
					for _, cat := range cats {
						if sCheckChip(c.Key(key+"-"+cat), p, cat, cur == cat) {
							if cur == cat {
								*val = ""
							} else {
								*val = cat
							}
						}
					}
					if cur != "" && sCheckChip(c.Key(key+"-clear"), p, "清除", false) {
						*val = ""
					}
				})
			}
		})
	})
}

func (a *App) botsRoomForm(c *ui.Context, p *theme.Palette, st *botsSettingsState) {
	T := i18n.T
	title := T("settings.bots.name", "Name")
	sRow(c.Key("title"), p, title, "", func() {
		g3ShellInput(c.Key("nr-title"), p, &st.roomTitle, T("settings.bots.roomTitlePlaceholder", "Launch squad")).Label(title).Width(sTextW)
	})
	sAreaRow(c.Key("members"), p, T("settings.bots.members", "Members"), "", func() {
		ui.Row(c).Gap(sgStep6).Wrap().Children(func() {
			for _, b := range a.bots.bots {
				if b.Enabled && sCheckChip(c.Key("nr-mem-"+b.ID), p, b.Name, st.roomMembers[b.ID]) {
					st.roomMembers[b.ID] = !st.roomMembers[b.ID]
				}
			}
		})
	})
	budget := T("settings.bots.budget", "Budget")
	sRow(c.Key("budget"), p, budget, "", func() {
		sNumUnit(c, p, "USD", 1e8, func() ui.Element {
			return g3ShellInput(c.Key("nr-budget"), p, &st.roomBudget, T("settings.bots.noLimit", "No limit")).Label(budget)
		})
	})
	botsFormFoot(c.Key("foot"), p, T("settings.bots.createRoom", "Create room"), st.busy, strings.TrimSpace(st.roomTitle) == "",
		func() { st.roomOpen = false }, func() { a.botsCreateRoom(st) })
}
