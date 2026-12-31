package app

import (
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// botsState holds the multi-bot roster, collaborative Bot Rooms, pending
// proposals, discoverable group targets, and live speaking-bot state.
type botsState struct {
	bots             []api.BotProfile
	proposals        []api.BotProposal
	templates        []api.BotTemplate
	agents           []api.BotAgentOption
	rooms            []api.BotRoom
	groupTargets     []api.GroupTarget
	groupMemberships []api.BotGroupMembership
	channelBindings  []api.BotChannelBinding

	loaded   bool
	loading  bool
	dirty    bool
	loadedAt time.Time
	failure  string               // why the last read of the bots or rooms failed (server_problem.go)
	picAsked map[string]time.Time // pictures asked for (bots_picture.go)
	// changedAt is when something here was last changed from this app: a
	// list asked for before that is thrown away, not shown.
	changedAt time.Time
	newChat   bool // a new chat is being made (bots_new_chat.go)

	speaking map[string]*api.BotAuthorMeta // threadId -> currently generating bot
	// thinking is each room's members thinking now, as the newest
	// room_state_changed said (thinkingAt: when), so they light up at
	// once and a reread that started before it cannot put back an older
	// set.
	thinking      map[string][]string
	thinkingAt    map[string]time.Time
	goalCollapsed map[string]bool
	catCollapsed  map[string]bool
	// roomMemberAddOpen is the room whose members popover is open, and
	// roomMembersFor the one it was last opened for, which plays its exit
	// (bots_room_header.go).
	roomMemberAddOpen string
	roomMembersFor    string
	roomMembersPres   presence

	// imLists and imW are the bot rooms' and bot DMs' IM stream
	// (bots_im.go): each thread's list, and its width as last laid out.
	imLists map[string]*ui.ListState
	imW     map[string]float32

	// del is the sidebar rows' "Delete Bot…" confirmation (sbConfirms).
	del botDeleteConfirm
	// catDlg is the sidebar custom category assign/rename dialog (bots_categories.go).
	catDlg botCatDialog
	// catDrag tracks sidebar category-header reordering and bot-into-category drops.
	catDrag botCatDragState
	// newRoom is the sidebar's "New room" popover (bots_newroom.go).
	newRoom botsNewRoom
	// roomCreate is a room's "Create bot…" dialog (bots_room_create.go).
	roomCreate botRoomCreate
	order      botsOrder // bots_order.go
}

func (a *App) botsEnsureMaps() {
	if a.bots.speaking == nil {
		a.bots.speaking = map[string]*api.BotAuthorMeta{}
	}
	if a.bots.thinking == nil {
		a.bots.thinking = map[string][]string{}
		a.bots.thinkingAt = map[string]time.Time{}
	}
	if a.bots.goalCollapsed == nil {
		a.bots.goalCollapsed = map[string]bool{}
	}
	if a.bots.imLists == nil {
		a.bots.imLists = map[string]*ui.ListState{}
	}
	if a.bots.imW == nil {
		a.bots.imW = map[string]float32{}
	}
}

// botsRefresh reloads bots, proposals, rooms, templates, and group targets.
func (a *App) botsRefresh() {
	client := a.client
	if client == nil || a.bots.loading {
		return
	}
	a.bots.loading = true
	a.bots.dirty = false
	started := time.Now()
	go func() {
		botsRes, botsErr := client.ListBots(a.ctx, true)
		rooms, roomsErr := client.ListRooms(a.ctx)
		templates, _ := client.ListBotTemplates(a.ctx)
		agents, _ := client.ListBotAgents(a.ctx)
		groupsRes, _ := client.ListGroupTargets(a.ctx)
		a.update(func() {
			a.bots.loading = false
			if started.Before(a.bots.changedAt) {
				a.botsRefresh()
				return
			}
			a.bots.loaded = true
			a.bots.loadedAt = time.Now()
			if f := botsFailure(botsErr, roomsErr); f != a.bots.failure {
				if a.bots.failure = f; f != "" {
					log.Printf("bots: %v", errors.Join(botsErr, roomsErr))
				}
			}
			if botsErr == nil && botsRes != nil {
				a.bots.bots = botsInOrder(botsRes.Bots, a.bots.order.saving)
				if a.bots.order.saving == nil {
					a.bots.order.arranged = botsRes.Arranged
				}
				a.botPicNeedAll(a.bots.bots)
				a.bots.proposals = botsRes.Proposals
				a.sbTouch()
			}
			if roomsErr == nil {
				a.bots.rooms = rooms
				a.sbTouch()
				// The reread is newer than an event it started after.
				for id, at := range a.bots.thinkingAt {
					if at.Before(started) {
						delete(a.bots.thinking, id)
						delete(a.bots.thinkingAt, id)
					}
				}
			}
			if templates != nil {
				a.bots.templates = templates
			}
			if agents != nil {
				a.bots.agents = agents
			}
			if groupsRes != nil {
				a.bots.groupTargets = groupsRes.Targets
				a.bots.groupMemberships = groupsRes.Memberships
				a.bots.channelBindings = groupsRes.Bindings
			}
			// A change came in while this was being read: read again, or
			// the room keeps what it looked like before it.
			if a.bots.dirty {
				a.botsRefresh()
			}
		})
	}()
}

const botUncategorizedLabel = "未分类"

func (a *App) botAllCategories() []string {
	if a.bots.catDrag.dragged != "" && len(a.bots.catDrag.local) > 0 {
		return slices.Clone(a.bots.catDrag.local)
	}
	saved := a.botSavedCategories()
	out := make([]string, 0, len(saved)+4)
	seen := map[string]bool{}
	add := func(s string) {
		s = botCleanCategory(s)
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, p := range saved {
		add(p)
	}
	var custom []string
	for i := range a.bots.bots {
		c := botCleanCategory(a.bots.bots[i].Category)
		if c != "" && !seen[c] {
			custom = append(custom, c)
		}
	}
	slices.Sort(custom)
	for _, c := range custom {
		add(c)
	}
	return out
}

func (a *App) botSetCategory(botID, category string) {
	client := a.client
	if client == nil || botID == "" {
		return
	}
	cat := botCleanCategory(category)
	if cat != "" {
		a.botAddCategory(cat)
	}
	prevCat := ""
	for i := range a.bots.bots {
		if a.bots.bots[i].ID == botID {
			prevCat = a.bots.bots[i].Category
			a.bots.bots[i].Category = cat
			break
		}
	}
	a.botsChanged()
	go func() {
		b, err := client.UpdateBot(a.ctx, botID, map[string]any{"category": cat})
		a.update(func() {
			if err != nil {
				for i := range a.bots.bots {
					if a.bots.bots[i].ID == botID && botCleanCategory(a.bots.bots[i].Category) == cat {
						a.bots.bots[i].Category = prevCat
						break
					}
				}
				a.botsChanged()
				a.showError("更新分类失败：" + d6ErrText(err))
				return
			}
			if b != nil {
				a.botPut(b)
			}
			a.botsChanged()
		})
	}()
}

type botCatGroup struct {
	name string
	bots []api.BotProfile
}

func (a *App) groupBotsByCategory(list []api.BotProfile) (groups []botCatGroup, categorized bool) {
	buckets := map[string][]api.BotProfile{}
	for _, b := range list {
		cat := botCleanCategory(b.Category)
		if cat != "" {
			categorized = true
		}
		buckets[cat] = append(buckets[cat], b)
	}
	if !categorized {
		return nil, false
	}
	seen := map[string]bool{}
	for _, ordered := range a.botAllCategories() {
		if items := buckets[ordered]; len(items) > 0 {
			groups = append(groups, botCatGroup{name: ordered, bots: items})
			seen[ordered] = true
		}
	}
	var custom []string
	for k := range buckets {
		if k != "" && !seen[k] {
			custom = append(custom, k)
		}
	}
	slices.Sort(custom)
	for _, k := range custom {
		groups = append(groups, botCatGroup{name: k, bots: buckets[k]})
	}
	if items := buckets[""]; len(items) > 0 {
		groups = append(groups, botCatGroup{name: botUncategorizedLabel, bots: items})
	}
	return groups, true
}

func (a *App) groupBotsByCategoryForSidebar(list []api.BotProfile, showDrop bool, dragBotCat string) (groups []botCatGroup, showHeaders bool) {
	buckets := map[string][]api.BotProfile{}
	hasCategorized := false
	for _, b := range list {
		cat := botCleanCategory(b.Category)
		if cat != "" {
			hasCategorized = true
		}
		buckets[cat] = append(buckets[cat], b)
	}
	allCats := a.botAllCategories()
	showHeaders = hasCategorized || (showDrop && len(allCats) > 0)
	if !showHeaders {
		return []botCatGroup{{name: botUncategorizedLabel, bots: list}}, false
	}
	seen := map[string]bool{}
	for _, ordered := range allCats {
		items := buckets[ordered]
		if len(items) > 0 || showDrop {
			groups = append(groups, botCatGroup{name: ordered, bots: items})
			seen[ordered] = true
		}
	}
	var custom []string
	for k := range buckets {
		if k != "" && !seen[k] {
			custom = append(custom, k)
		}
	}
	slices.Sort(custom)
	for _, k := range custom {
		groups = append(groups, botCatGroup{name: k, bots: buckets[k]})
	}
	uncat := buckets[""]
	if len(uncat) > 0 || (showDrop && dragBotCat != "") {
		groups = append(groups, botCatGroup{name: botUncategorizedLabel, bots: uncat})
	}
	return groups, true
}

// botAgentLabel returns the display name for a server-configured agent ID.
func (a *App) botAgentLabel(agentID string) string {
	trimmed := strings.TrimSpace(agentID)
	if trimmed == "" {
		return ""
	}
	zhBuiltin := map[string]string{
		"designer":        "设计师",
		"product-manager": "产品经理",
		"developer":       "开发者",
		"researcher":      "研究员",
		"operator":        "运维专家",
		"planner":         "规划师",
		"evaluator":       "评估师",
	}
	for _, ag := range a.bots.agents {
		if ag.ID != trimmed {
			continue
		}
		shown := agShown(agProfile{id: ag.ID, name: ag.Name, builtIn: ag.BuiltIn}).name
		if ag.BuiltIn && strings.HasPrefix(strings.ToLower(i18n.Language()), "zh") {
			if zh, ok := zhBuiltin[ag.ID]; ok && shown == ag.Name {
				return zh
			}
		}
		if shown != "" {
			return shown
		}
		return ag.ID
	}
	if strings.HasPrefix(strings.ToLower(i18n.Language()), "zh") {
		if zh, ok := zhBuiltin[trimmed]; ok {
			return zh
		}
	}
	return trimmed
}

// botAgentSelectOpts builds dropdown choices for assigning a server agent to a bot.
func (a *App) botAgentSelectOpts(currentID string) []selOpt {
	opts := []selOpt{{value: "", label: "默认智能体（" + a.brandName() + " 通用）"}}
	seen := map[string]bool{}
	for _, ag := range a.bots.agents {
		if ag.ID == "" {
			continue
		}
		seen[ag.ID] = true
		opts = append(opts, selOpt{value: ag.ID, label: a.botAgentLabel(ag.ID)})
	}
	if cur := strings.TrimSpace(currentID); cur != "" && !seen[cur] {
		opts = append(opts, selOpt{value: cur, label: a.botAgentLabel(cur)})
	}
	return opts
}

// botsHasExtras reports whether the user has custom bots, rooms, or proposals.
func (a *App) botsHasExtras() bool {
	if len(a.bots.rooms) > 0 || len(a.bots.proposals) > 0 {
		return true
	}
	for i := range a.bots.bots {
		if !a.bots.bots[i].IsDefault {
			return true
		}
	}
	return false
}

// botDefault is Alma among the bots, nil before they are read.
func (a *App) botDefault() *api.BotProfile {
	for i := range a.bots.bots {
		if b := &a.bots.bots[i]; b.IsDefault && b.Enabled {
			return b
		}
	}
	return nil
}

// botsOnEvent handles multi-bot & room WebSocket broadcasts.
func (a *App) botsOnEvent(ev api.Event) {
	a.botsEnsureMaps()
	switch ev.Type {
	case "bot_state_changed", "room_state_changed":
		var d struct {
			ThreadID       string    `json:"threadId"`
			ThinkingBotIDs *[]string `json:"thinkingBotIds"`
		}
		if ev.Type == "room_state_changed" && json.Unmarshal(ev.Data, &d) == nil && d.ThreadID != "" && d.ThinkingBotIDs != nil {
			a.bots.thinking[d.ThreadID] = *d.ThinkingBotIDs
			a.bots.thinkingAt[d.ThreadID] = time.Now()
		}
		a.bots.dirty = true
		a.botsRefresh()
		if st, ok := a.sw.pages["bots"].(*botsSettingsState); ok {
			st.stale = true
		}
	case "thread_generating":
		var d struct {
			ID           string             `json:"id"`
			IsGenerating bool               `json:"isGenerating"`
			Reason       string             `json:"reason"`
			BotAuthor    *api.BotAuthorMeta `json:"botAuthor"`
		}
		if json.Unmarshal(ev.Data, &d) == nil && d.ID != "" {
			if d.IsGenerating && d.BotAuthor != nil && d.BotAuthor.Name != "" {
				a.bots.speaking[d.ID] = d.BotAuthor
			} else if !d.IsGenerating && d.Reason != "reset" {
				delete(a.bots.speaking, d.ID)
				// A room stops generating when no member thinks any more.
				if a.botRoomFor(d.ID) != nil {
					a.bots.thinking[d.ID] = nil
					a.bots.thinkingAt[d.ID] = time.Now()
				}
			}
		}
	}
}

func (a *App) botRoomFor(threadID string) *api.BotRoom {
	if threadID == "" {
		return nil
	}
	for i := range a.bots.rooms {
		if a.bots.rooms[i].ThreadID == threadID {
			return &a.bots.rooms[i]
		}
	}
	return nil
}

// sbBotCardThread reports whether threadID is already represented in the
// sidebar's Bots or Rooms groups (every room's thread and each enabled
// non-default bot's 1:1 DM), so the chat list below doesn't list it twice
// (aligned with iOS BotsSidebar.cardThreadIds). Search still finds them.
func (a *App) sbBotCardThread(threadID string) bool {
	if threadID == "" {
		return false
	}
	for i := range a.bots.rooms {
		if a.bots.rooms[i].ThreadID == threadID {
			return true
		}
	}
	for i := range a.bots.bots {
		b := &a.bots.bots[i]
		if b.Enabled && !b.IsDefault && b.DmThreadID != nil && *b.DmThreadID == threadID {
			return true
		}
	}
	return false
}

// botsChanged reads the bots again after a change made here. A list already
// on its way was asked for before the change, so another follows it.
func (a *App) botsChanged() {
	a.bots.dirty = true
	a.bots.changedAt = time.Now()
	a.botsRefresh()
}

// botPut shows a bot as the server answered it, without waiting for the list
// to be read again: over a slow line that is seconds of the old one.
func (a *App) botPut(b *api.BotProfile) {
	if b == nil || b.ID == "" {
		return
	}
	a.sbTouch()
	old := a.botByID(b.ID)
	if old == nil {
		a.bots.bots = append(a.bots.bots, *b)
		return
	}
	n := *b
	// What only the list says.
	if n.Channels == nil {
		n.Channels = old.Channels
	}
	if n.Groups == nil {
		n.Groups = old.Groups
	}
	if n.SpentTodayUsd == 0 {
		n.SpentTodayUsd = old.SpentTodayUsd
	}
	*old = n
}

// botDrop takes a deleted bot off the list at once.
func (a *App) botDrop(id string) {
	a.sbTouch()
	a.bots.bots = slices.DeleteFunc(slices.Clone(a.bots.bots), func(b api.BotProfile) bool { return b.ID == id })
}

func (a *App) botByID(id string) *api.BotProfile {
	for i := range a.bots.bots {
		if a.bots.bots[i].ID == id {
			return &a.bots.bots[i]
		}
	}
	return nil
}

func (a *App) openBotDM(botID string) {
	client := a.client
	if client == nil || botID == "" {
		return
	}
	go func() {
		tid, err := client.OpenBotDM(a.ctx, botID)
		a.update(func() {
			if err != nil {
				a.showError(i18n.T("bots.errOpenDM", "Couldn't open bot DM: {{error}}", "error", d6ErrText(err)))
				return
			}
			a.fetchThreads()
			a.botsChanged()
			a.closeSettings()
			a.navigate(tid)
			a.menusShowWindow()
		})
	}()
}

// botAccentColor safely parses a bot hex color, falling back when invalid.
func botAccentColor(hex string, fallback ui.Color) ui.Color {
	s := strings.TrimSpace(hex)
	if len(s) == 7 && s[0] == '#' {
		for i := 1; i < 7; i++ {
			ch := s[i]
			if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F')) {
				return fallback
			}
		}
		return ui.Hex(s)
	}
	return fallback
}
