package app

import (
	"time"
	"unsafe"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// A bot can have several chats open at once, one for each thing it is on
// (X: @huangqiqiqiqiqi): its main chat, which its row opens, and the topics
// listed under that row. New topic starts one beside the others; archiving
// a topic is archiving the chat, and it is among the bot's Past chats then.
// A topic is a chat with the bot's mark (botDm) that is neither archived nor
// its main one. Alma herself has none: her other chats are ordinary chats.

// botTopics is which bot each of the chats is with, kept until the list or
// a chat in it changes.
type botTopics struct {
	key   botTopicsKey
	bot   map[string]string   // thread → bot
	byBot map[string][]string // bot → its threads, as the list has them
	// fresh is a topic made here that the list doesn't have yet.
	fresh map[string]string
}

type botTopicsKey struct {
	ptr  unsafe.Pointer
	n    int
	ver  int
	some bool
}

func (a *App) botTopicsNow() *botTopics {
	bt := &a.bots.topics
	k := botTopicsKey{n: len(a.threads), ver: int(a.sb.ver), some: true}
	if k.n > 0 {
		k.ptr = unsafe.Pointer(&a.threads[0])
	}
	if k == bt.key {
		return bt
	}
	bt.key = k
	bt.bot, bt.byBot = map[string]string{}, map[string][]string{}
	for i := range a.threads {
		t := &a.threads[i]
		delete(bt.fresh, t.ID)
		if m := sbThreadMeta(t); m.BotDm != "" && m.GtdStatus != "archived" {
			bt.bot[t.ID] = m.BotDm
			bt.byBot[m.BotDm] = append(bt.byBot[m.BotDm], t.ID)
		}
	}
	return bt
}

// botHasTopics is whether the bot's other open chats stand under its row.
func botHasTopics(b *api.BotProfile) bool { return b != nil && b.Enabled && !b.IsDefault }

func botMainIs(b *api.BotProfile, threadID string) bool {
	return b.DmThreadID != nil && *b.DmThreadID == threadID
}

// botTopicFor is the bot one of whose topics the chat is, if any.
func (a *App) botTopicFor(threadID string) *api.BotProfile {
	if threadID == "" || len(a.bots.bots) == 0 {
		return nil
	}
	bt := a.botTopicsNow()
	id := bt.bot[threadID]
	if id == "" {
		id = bt.fresh[threadID]
	}
	if id == "" {
		return nil
	}
	if b := a.botByID(id); botHasTopics(b) && !botMainIs(b, threadID) {
		return b
	}
	return nil
}

// botTopicIDs is the bot's topics, in the list's order.
func (a *App) botTopicIDs(b *api.BotProfile) []string {
	if !botHasTopics(b) {
		return nil
	}
	all := a.botTopicsNow().byBot[b.ID]
	for i, id := range all {
		if botMainIs(b, id) {
			return append(append([]string(nil), all[:i]...), all[i+1:]...)
		}
	}
	return all
}

// botNewTopic opens a chat with the bot beside its others, or in the place
// of one of its topics (replace), with draft in its composer.
func (a *App) botNewTopic(botID, replace, draft string) {
	client := a.client
	if client == nil || botID == "" || a.bots.newChat {
		return
	}
	a.bots.newChat = true
	go func() {
		tid, err := client.OpenBotChat(a.ctx, botID, replace)
		a.update(func() {
			a.bots.newChat = false
			if err != nil {
				a.showError(i18n.T("bots.newChat.failed", "Couldn't start a new chat: {{error}}", "error", d6ErrText(err)))
				return
			}
			if a.threadByID(tid) == nil {
				if a.bots.topics.fresh == nil {
					a.bots.topics.fresh = map[string]string{}
				}
				a.bots.topics.fresh[tid] = botID
			}
			if draft != "" {
				a.draft[tid] = draft
			}
			if replace == "" && !a.sbBotTopicsOpen(botID) {
				a.sbBotsSetOpen(sbBotTopicsKey(botID), true)
			}
			a.fetchThreads()
			a.navigate(tid)
			if a.current == tid {
				a.cmp.refFocus = &tid
			}
			a.menusShowWindow()
		})
	}()
}

func botNewTopicLabel() string { return i18n.T("bots.topics.new", "New topic") }

// sbBotTopicsKey is a bot's topics among the sidebar's groups (sbBotsOpen).
func sbBotTopicsKey(botID string) string { return "bot:" + botID }

// sbBotTopicsOpen is whether the bot's topics show under it: they do until
// they are folded.
func (a *App) sbBotTopicsOpen(botID string) bool {
	if open, ok := a.sbBotsKept(sbBotTopicsKey(botID)); ok {
		return open
	}
	return true
}

// sbBotRowBody is what a bot's row shows after its face: its name, the mark
// that folds its topics, and New topic under the pointer. It reports a
// click that was the mark's or the button's.
func (a *App) sbBotRowBody(c *ui.Context, p *theme.Palette, row ui.Element, b *api.BotProfile, topics int, active bool) (took bool) {
	if !botHasTopics(b) {
		sbBotsRowText(c, p, b.Name, active)
		return false
	}
	var fold func()
	over := false
	if topics > 0 {
		open := a.sbBotTopicsOpen(b.ID)
		tip := i18n.T("bots.topics.hide", "Hide its topics")
		if !open {
			tip = i18n.T("bots.topics.show", "Show its topics")
		}
		fold = func() {
			var clicked bool
			if clicked, over = sbKidsMark(c, tip, open, topics, p.SidebarForeground); clicked {
				a.sbBotsSetOpen(sbBotTopicsKey(b.ID), !open)
				took = true
			}
		}
	}
	sbFoldAfter(c, func() ui.Element { return sbBotsRowText(c, p, b.Name, active) }, fold)
	if a.sbFoldStill("bot"+b.ID, over, row.Hovered()) {
		if sbHeadButton(c, p, "sb-topic-add", sbIPlus, botNewTopicLabel()).Tooltip(botNewTopicLabel()).Clicked() {
			a.botNewTopic(b.ID, "", "")
			took = true
		}
	}
	return took
}

// sbBotTopicRows lists the bot's topics under its row.
func (a *App) sbBotTopicRows(c *ui.Context, p *theme.Palette, b *api.BotProfile, ids []string) {
	if len(ids) == 0 {
		return
	}
	a.sbFoldRows(c, "sb-topics-"+b.ID, a.sbBotTopicsOpen(b.ID), func(body ui.Element) {
		body.Children(func() {
			for _, id := range ids {
				if t := a.threadByID(id); t != nil {
					a.sbBotTopicRow(c, p, t)
				}
			}
		})
	})
}

// sbBotTopicRow is one topic: its title in the column of the bot's name, and
// at the end what a chat's row has there: that it works, its news, its time,
// or Archive under the pointer.
func (a *App) sbBotTopicRow(c *ui.Context, p *theme.Palette, t *api.Thread) {
	id, title := t.ID, sbTitle(t)
	if title == api.NewThreadTitle {
		title = i18n.T("chat.newChat", "New Chat")
	}
	active := a.current == id
	row := a.sbBotsRow(c, p, "sb-topic-"+id, title, active)
	renaming := a.renaming == id
	busy := a.sbBusy(id)
	took := false
	row.Children(func() {
		ui.Box(c).Width(16).Shrink(0) // under the bot's face
		if renaming {
			a.sbRenameInput(c, p, id, title, p.Foreground)
			return
		}
		a.gwcRedact(sbBotsRowText(c, p, title, active || a.threadUnread(id)), p.SidebarForeground, gwcBar)
		switch {
		case busy:
			p3ClockSpinner(c).FontSize(textXs).LineHeight(lhXs)
		case row.Hovered():
			ui.Row(c).Shrink(0).MarginEnd(-sbHeadBtnOut).Children(func() {
				if sbHeadButton(c, p, "sb-topic-archive", sbIArchive, i18n.T("sidebar.contextMenu.archive", "Archive")).MarginEnd(0).
					Tooltip(i18n.T("sidebar.contextMenu.archive", "Archive")).Clicked() {
					a.ux38Archive(id)
					took = true
				}
			})
		case a.threadUnread(id):
			ui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(a.ux26DotColor(p, id)).Tooltip(a.ux26DotTip(id))
		case !w3On() && t.UpdatedAt != "":
			ui.Text(c, sbShortAgo(sbParseTime(t.UpdatedAt), time.Now())).FontSize(mgTextLabel).LineHeight(1.43).FontFeatures("tnum").
				TextColor(p.MutedForeground).NoWrap().Shrink(0)
		}
	})
	if renaming || took {
		return
	}
	if row.RightClicked() {
		b := row.Bounds()
		x, y, _ := row.PointerPosition()
		a.sbOpenMenu(id, b.X+x, b.Y+y)
	}
	if row.Clicked() && !active {
		a.ux21OpenRow(id)
	}
	if row.DoubleClicked() {
		a.renaming, a.renameText = id, sbTitle(t)
	}
}

// cvCrumbBot is the bot before its topic's title in the title bar: its face
// and name, which open its main chat, as a project's name is before a chat's.
func (a *App) cvCrumbBot(c *ui.Context, p *theme.Palette, bot *api.BotProfile) {
	b := ui.ButtonBase(c.Key("cv-crumb-bot")).Shrink(1).MinWidth(0).MaxWidth(cvCrumbProj).Label(bot.Name).
		Padding(1, 4).Margin(0, -4, 0, -4).Gap(6).Radius(radiusSm).AlignItems(ui.Center)
	fg := p.MutedForeground
	if b.Hovered() {
		fg = p.Foreground
		b.Background(rowHover(p))
	}
	b.Transition(colorFade(hoverDuration))
	fg = fadeColor(b, fgKey{}, fg, hoverDuration)
	b.Children(func() {
		botTitleFace(c, p, bot, 18, "crumb")
		a.gwcRedact(ui.Text(c, bot.Name).FontSize(cvCrumbFs).LineHeight(cvCrumbLH).TextColor(fg).MaxLines(1).Ellipsis("…").Shrink(1).MinWidth(0), fg, gwcBar)
	})
	if b.Clicked() {
		a.openBotDM(bot.ID)
	}
	ui.Text(c, "/").FontSize(cvCrumbFs).LineHeight(cvCrumbLH).TextColor(p.MutedForeground.Alpha(.5)).Shrink(0)
}
