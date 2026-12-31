package app

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// botAuthorBadge renders the bot identity header above an assistant message
// whenever metadata.botAuthor is set (Bot Rooms, custom Bot DMs, Team).
func (a *App) botAuthorBadge(c *ui.Context, p *theme.Palette, m *api.Message, streaming, last bool) {
	if m.Role() != "assistant" {
		return
	}
	var ba api.BotAuthorMeta
	if !m.Metadata.Get("botAuthor", &ba) || ba.Name == "" {
		return
	}
	colorHex := ""
	if ba.Color != nil {
		colorHex = *ba.Color
	}
	seed := ba.Slug
	if seed == "" {
		seed = ba.Name
	}
	a.botPicNeed(ba.Avatar)
	ui.Row(c.Key("bot-author-"+m.ID)).Padding(0, 13, 0, 13).Margin(0, 0, 3.25, 0).Gap(6).AlignItems(ui.Center).Children(func() {
		botAvatarLive(c.Key("av"), p, ba.Avatar, colorHex, seed, 18, a.botMessageMood(m, streaming, last), "msg-"+m.ID, false)
		ui.Text(c, ba.Name).FontSize(textXs).FontWeight(600).LineHeight(lhXs).TextColor(p.Foreground).Unselectable()
		// What wrote it, once the server says; the handle before that.
		harness := ba.Harness
		if a.easytierMode && harness == almaHarness {
			harness = etBrandName
		}
		by := botRanLabel(ba.Name, harness, ba.ModelName)
		if by == "" && ba.Slug != "" {
			by = "@" + ba.Slug
		}
		if by != "" {
			ui.Text(c, by).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…").Shrink(1).MinWidth(0).Unselectable()
		}
	})
}

// botTypingBanner is the speaking capsule above the composer, in a bot room
// and in a bot DM alike: the speaker's avatar, who is thinking, the turn's
// elapsed time and the working spinner, in one pill. It is the turn's only
// timer — a room's member chips carry a pulse and nothing else.
//
// A room's members think at once, so its capsule names all of them, the way
// a group chat says who is typing: "A is thinking", "A and B are thinking",
// "A and 3 more are thinking", with up to three avatars stacked.
func (a *App) botTypingBanner(c *ui.Context, p *theme.Palette, ts *threadState) {
	if ts == nil {
		return
	}
	// A room is at work while a member thinks: the members think in threads
	// of their own, and a server from before postmortem 539 leaves the room
	// out of generating_snapshot.
	room := a.botRoomFor(ts.id)
	if room == nil && !a.generating[ts.id] {
		return
	}
	var who []api.BotAuthorMeta
	if room != nil {
		for _, id := range a.botRoomThinking(room) {
			if ba, ok := a.botCapsuleAuthor(room, id); ok {
				who = append(who, ba)
			}
		}
	} else if ba := a.bots.speaking[ts.id]; ba != nil && ba.Name != "" {
		who = []api.BotAuthorMeta{*ba}
	}
	if len(who) == 0 {
		return
	}
	// AlignSelf(Start): the pill hugs its words instead of spanning the
	// composer column, the way the phone's capsule does.
	fill := p.Muted.Alpha(.45)
	row := ui.Row(c.Key("bot-typing-"+ts.id)).AlignSelf(ui.Start).Margin(0, 0, 6.5, 0).Padding(4, 9.75).Gap(6.5).AlignItems(ui.Center).
		Radius(radiusMd).Background(fill).Border(1, p.Border.Alpha(.5))
	row.Children(func() {
		botCapsuleAvatars(c, p, who, fill.Over(p.Background))
		label := botThinkingLine(who)
		if step := a.botTypingStep(ts); step != "" && len(who) == 1 {
			label = who[0].Name + " · " + step
		}
		ui.Text(c, label).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).
			MaxLines(1).Ellipsis("…").MaxWidth(420).Shrink(1).MinWidth(0).Unselectable()
		botSpeakingClock(c, p, ts.id)
		p3ClockSpinner(c)
	})
}

// botThinkingLine is who is thinking, as a group chat says who is typing.
func botThinkingLine(who []api.BotAuthorMeta) string {
	switch len(who) {
	case 0:
		return ""
	case 1:
		return i18n.T("bots.thinking", "{{name}} is thinking", "name", who[0].Name)
	case 2:
		return i18n.T("bots.thinkingTwo", "{{a}} and {{b}} are thinking", "a", who[0].Name, "b", who[1].Name)
	}
	return i18n.T("bots.thinkingMore", "{{a}} and {{n}} more are thinking", "a", who[0].Name, "n", len(who)-1)
}

// botCapsuleAvatars is the capsule's faces: the first three thinkers, each
// overlapping the one before by a third, ringed in the capsule's fill so the
// edges stay apart.
func botCapsuleAvatars(c *ui.Context, p *theme.Palette, who []api.BotAuthorMeta, ring ui.Color) {
	const size, step, rim = 18, 12, 1.5
	n := min(len(who), 3)
	if n == 1 {
		botCapsuleFace(c.Key("av"), p, who[0], size)
		return
	}
	w := float32(size + step*(n-1))
	ui.Box(c.Key("avs")).Size(w, size).Shrink(0).Children(func() {
		for i := n - 1; i >= 0; i-- {
			ui.Box(c.Key(fmt.Sprintf("av-%d", i))).Absolute().Left(float32(step*i)-rim).Top(-rim).
				Size(size+2*rim, size+2*rim).Radius(999).Background(ring).
				AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				botCapsuleFace(c.Key(peerBotID(who[i])), p, who[i], size)
			})
		}
	})
}

func botCapsuleFace(c *ui.Context, p *theme.Palette, ba api.BotAuthorMeta, size float32) {
	colorHex := ""
	if ba.Color != nil {
		colorHex = *ba.Color
	}
	seed := ba.Slug
	if seed == "" {
		seed = ba.Name
	}
	botAvatar(c, p, ba.Avatar, colorHex, seed, size, true)
}

// botRoomThinking is who in a room is thinking now, longest first: what the
// newest room_state_changed said, else the room as last read, else the one
// speaker a server from before concurrent rooms names.
func (a *App) botRoomThinking(room *api.BotRoom) []string {
	if room == nil {
		return nil
	}
	if ids, ok := a.bots.thinking[room.ThreadID]; ok {
		return ids
	}
	if room.Runtime.ThinkingBotIDs != nil {
		return room.Runtime.ThinkingBotIDs
	}
	if ba := a.bots.speaking[room.ThreadID]; ba != nil && ba.BotID != "" {
		return []string{ba.BotID}
	}
	if room.Runtime.SpeakingBotID != nil && *room.Runtime.SpeakingBotID != "" {
		return []string{*room.Runtime.SpeakingBotID}
	}
	return nil
}

// botTypingStep is the step the turn is on, for the capsule: the live tool
// call's verb and object ("Running git status", "Exploring main.go"), ""
// while the bot thinks or writes. A bot DM's stream draws no tool rows, so
// through a long run the capsule only ever said "is thinking" and nobody
// could tell how far the bot had got (Discord: fan).
func (a *App) botTypingStep(ts *threadState) string {
	if ts == nil || ts.data == nil {
		return ""
	}
	msgs := ts.data.Messages
	for i := len(msgs) - 1; i >= 0; i-- {
		m := &msgs[i]
		switch m.Role() {
		case "user":
			return ""
		case "assistant":
		default:
			continue
		}
		parts := m.Message.Parts
		for j := len(parts) - 1; j >= 0; j-- {
			pt := &parts[j]
			if pt.Type == "step-start" {
				continue
			}
			if !pt.IsTool() {
				return ""
			}
			ph := msgPhase{kind: msgPhaseKind(pt), items: []int{j}}
			verb, rest := msgPhaseLabelHeld(m, &ph, true, 0, a.msgHeld)
			if obj := strings.Join(strings.Fields(msgRowHeld(pt, a.msgHeld(pt)).object), " "); obj != "" {
				rest = obj
			}
			return strings.TrimSpace(verb + " " + rest)
		}
		return ""
	}
	return ""
}

// peerBotID is the bot a BotAuthorMeta names.
func peerBotID(ba api.BotAuthorMeta) string {
	if ba.BotID != "" {
		return ba.BotID
	}
	return ba.Slug
}

// botCapsuleAuthor is a room member as the capsule draws it: its profile when
// the roster has one, else the member the room carries.
func (a *App) botCapsuleAuthor(room *api.BotRoom, botID string) (api.BotAuthorMeta, bool) {
	if b := a.botByID(botID); b != nil {
		return botAuthorMetaOf(b), true
	}
	for _, m := range room.Members {
		if m.BotID != botID {
			continue
		}
		color := m.Color
		return api.BotAuthorMeta{BotID: m.BotID, Slug: m.Slug, Name: m.Name, Avatar: m.Avatar, Color: &color}, true
	}
	return api.BotAuthorMeta{}, false
}

// sbBotsUnderCard reports whether Bots and Rooms go under Alma's card in
// the list (sbBotsGroups at each card), so her conversation stays on top
// (Discord: 一个喷嚏是思念): whenever the list draws her card.
func (a *App) sbBotsUnderCard() bool {
	if !a.persCardShown() {
		return false
	}
	switch a.sidebarMode {
	case "project", "gtd", "smart":
		return !a.selectMode
	}
	return a.threadsReady
}

// sbBotsListed are the bots the Bots group lists. Alma's own row is left
// out while her card is on top of the list: she showed twice, in her
// picture and among the bots (Discord: Kayphoon). With the card off
// (Settings → Chat) her row is the way to her.
func (a *App) sbBotsListed() []api.BotProfile {
	card := a.sbBotsUnderCard()
	out := make([]api.BotProfile, 0, len(a.bots.bots))
	for _, b := range botsInOrder(a.bots.bots, a.bots.order.local) {
		if b.Enabled && !(b.IsDefault && card) {
			out = append(out, b)
		}
	}
	return out
}

// sbBotsShown reports whether the sidebar has Bots and Rooms: with a
// server, unless they are hidden in Settings (features_shown.go). The bots
// are read either way, since their chats stay out of the list by them.
func (a *App) sbBotsShown() bool {
	if a.client == nil {
		return false
	}
	if !a.bots.loaded && !a.bots.loading {
		a.botsRefresh()
	}
	return a.featOn(featBots)
}

// sbBotsGroups is Bots and Rooms as two groups that fold on their own, as
// a project does, each remembering it (settings.ui.botsSidebarSections):
// eight bots fold away and the rooms stay in view (Discord: 一个喷嚏是思念).
// Rooms shows once there is one.
func (a *App) sbBotsGroups(c *ui.Context, p *theme.Palette) {
	if !a.sbBotsShown() {
		return
	}
	T := i18n.T
	ui.Column(c.Key("sb-bots")).Shrink(0).Children(func() {
		title := T("bots.sidebar.bots", "Bots")
		if n := len(a.bots.proposals); n > 0 {
			title = T("bots.sidebar.botsWithNew", "Bots ({{count}} new)", "count", n)
		}
		bots := a.sbUnpinnedBotsListed()
		if a.easytierMode {
			filtered := make([]api.BotProfile, 0, len(bots))
			for _, b := range bots {
				if !a.pixBotHidden(b.ID) {
					filtered = append(filtered, b)
				}
			}
			bots = filtered
		}
		if a.sbBotsHeader(c, p, "bots", title, true, len(bots) == 0) {
			if a.easytierMode {
				groups, showHeaders := a.groupBotsByCategoryForSidebar(bots, a.bots.catDrag.showDrop, a.bots.catDrag.dragBotCat)
				catDropOver := ""
				catDropped := false
				renderCatSec := func(g botCatGroup, isCustom bool) {
					catName := g.name
					targetCat := catName
					if !isCustom {
						targetCat = ""
					}
					collapsed := a.bots.catCollapsed != nil && a.bots.catCollapsed[catName]
					catSec := ui.Column(c.Key("sb-botcat-sec-" + catName)).FillWidth().Radius(radiusMd)
					botOver := false
					if showHeaders {
						catSec.Border(1, ui.Color{})
						if d, ok := ui.Drop[sbBotDrag](catSec); ok {
							a.botMoveToCategory(d.id, targetCat)
						}
						if d, ok := ui.DragOver[sbBotDrag](catSec); ok {
							if src := a.botByID(d.id); src != nil && !src.IsDefault && botCleanCategory(src.Category) != targetCat {
								botOver = true
							}
						}
						if a.bots.catDrag.hoverCat == catName && a.bots.catDrag.showDrop {
							botOver = true
						}
						if botOver {
							catSec.Background(p.Primary.Alpha(0.08)).Border(1, p.Primary.Alpha(0.45))
						}
					}
					catSec.Children(func() {
						if showHeaders {
							hdr := ui.ButtonBase(c.Key("sb-botcat-"+catName)).FillWidth().Height(22).Padding(0, 10).Radius(radiusMd).AlignItems(ui.Center).Justify(ui.Start).Gap(5).Label(catName)
							if isCustom {
								hdr.Drag(sbBotCatDrag{name: catName})
								if hdr.Dragging() {
									a.botsCatOrderStart(catName)
								}
							}
							if botOver {
								hdr.Background(p.Primary.Alpha(0.14))
							} else if hdr.Hovered() {
								hdr.Background(sbHoverFill(p))
							}
							hdr.Children(func() {
								ch := ui.Icon(c.Key("chev"), sbIChevronRight).Size(9.5, 9.5).TextColor(p.MutedForeground.Alpha(0.7))
								if !collapsed {
									ch.Rotate(90)
								}
								ui.Text(c, catName).FontSize(11).FontWeight(500).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…")
								ui.Text(c, strconv.Itoa(len(g.bots))).FontSize(10.5).TextColor(p.MutedForeground.Alpha(0.7)).Shrink(0)
							})
							if hdr.Clicked() {
								if a.bots.catCollapsed == nil {
									a.bots.catCollapsed = map[string]bool{}
								}
								a.bots.catCollapsed[catName] = !collapsed
							}
							if isCustom {
								hdr.ContextMenu(func(m *ui.Menu) {
									if m.Item("重命名分类…").Chosen() {
										a.botsOpenCatRename(catName)
									}
									if m.Item("删除分类").Chosen() {
										a.botDeleteCategory(catName)
									}
								})
							}
						}
						if len(g.bots) == 0 && showHeaders && a.bots.catDrag.showDrop {
							boxBorder := p.Border.Alpha(0.7)
							boxText := p.MutedForeground.Alpha(0.8)
							if botOver {
								boxBorder = p.Primary.Alpha(0.55)
								boxText = p.Primary
							}
							tip := "拖入此处归类"
							if !isCustom {
								tip = "拖入移出分类"
							}
							ui.Box(c.Key("sb-botcat-drop-"+catName)).FillWidth().Height(26).Margin(2, 6, 6, 6).
								Radius(radiusMd).Border(1, boxBorder).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
								ui.Text(c, tip).FontSize(10.5).TextColor(boxText)
							})
						} else if !showHeaders || !collapsed {
							padTop := float32(2)
							if !showHeaders {
								padTop = 2
							}
							ui.Column(c.Key("sb-bots-grid-"+catName)).FillWidth().Gap(2).Padding(padTop, 0, 4, 0).Children(func() {
								for _, bot := range g.bots {
									a.pixSidebarBotRow(c, p, bot, false, false, bots)
								}
							})
						}
					})
				}
				for _, g := range groups {
					isCustom := g.name != botUncategorizedLabel
					if isCustom {
						ord := ui.Column(c.Key("sb-botcat-ord-" + g.name)).FillWidth()
						z5ProjDragOpacity(ord, a.bots.catDrag.dragged == g.name)
						if _, ok := ui.Drop[sbBotCatDrag](ord); ok {
							catDropped = true
						}
						if d, ok := ui.DragOver[sbBotCatDrag](ord); ok && d.name != g.name && a.bots.catDrag.dragged == d.name {
							catDropOver = g.name
						}
						ord.Children(func() {
							renderCatSec(g, true)
						})
					} else {
						renderCatSec(g, false)
					}
				}
				if catDropped {
					a.botsCatOrderEnd()
				} else if catDropOver != "" {
					a.botsCatOrderApplyOver(c, catDropOver)
				}
			} else {
				sbBotsRows(c, "bots", func() {
					for _, bot := range bots {
						active := bot.DmThreadID != nil && *bot.DmThreadID != "" && a.current == *bot.DmThreadID
						row := a.sbBotsRow(c, p, "sb-bot-"+bot.ID, bot.Name, active)
						a.sbBotRowDrag(c, row, &bot, bots)
						if row.Clicked() {
							a.openBotDM(bot.ID)
						}
						row.ContextMenu(func(m *ui.Menu) {
							if m.Item(T("settings.bots.openDM", "Open 1:1 DM")).Chosen() {
								a.openBotDM(bot.ID)
							}
							a.botChatsMenu(m, &bot) // bots_new_chat.go
							if m.Item(T("settings.bots.editBotMenu", "Edit bot…")).Chosen() {
								a.botsOpenEditor(bot.ID)
							}
							if m.Item(T("bots.sidebar.newRoomWith", "New room with @{{slug}}", "slug", bot.Slug)).Chosen() {
								a.botsNewRoomOpen("bots", bot.ID)
							}
							if view, _ := a.botDMViewLabel(); m.Item(view).Chosen() { // bots_dm_view.go
								a.botDMSetChatView(!a.botDMChatView())
							}
							a.botsOrderMenu(m)
							if !bot.IsDefault {
								m.Separator()
								if m.Item(T("settings.bots.deleteBotMenu", "Delete bot…")).Chosen() {
									a.bots.del.ask(bot)
								}
							}
						})
						row.Children(func() {
							botAvatarLive(c.Key("av"), p, bot.Avatar, bot.Color, bot.Slug, 16, a.botMoodOf(&bot), "sb", true)
							sbBotsRowText(c, p, bot.Name, active)
							if bot.IsDefault {
								ui.Text(c, T("bots.sidebar.main", "main")).FontSize(mgTextSub).LineHeight(1.4).TextColor(p.MutedForeground).Shrink(0)
							}
						})
					}
				})
			}
		}
		if !a.easytierMode && len(a.bots.rooms) == 0 {
			return
		}
		roomsTitle := T("bots.sidebar.rooms", "Rooms")
		if a.easytierMode {
			roomsTitle = "群聊"
		}
		if !a.sbBotsHeader(c, p, "rooms", roomsTitle, false, a.easytierMode && len(a.bots.rooms) == 0) {
			return
		}
		if a.easytierMode {
			for _, r := range a.bots.rooms {
				room := r
				active := a.current == room.ThreadID
				rbtn := ui.ButtonBase(c.Key("sb-room-"+room.ThreadID)).FillWidth().Height(46).Padding(5, 10).Radius(10).
					AlignItems(ui.Center).Justify(ui.Start).Gap(10).Label(room.Title)
				switch {
				case active:
					rbtn.Background(p.Muted)
				case rbtn.Hovered():
					rbtn.Background(sbHoverFill(p))
				}
				rbtn.Children(func() {
					ui.Box(c).Size(32, 32).ForceRadius(10).Background(p.Muted.Alpha(0.75)).Shrink(0).
						Justify(ui.Center).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, luHash).Size(14, 14).TextColor(p.Foreground.Alpha(0.75))
					})
					ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
						ui.Text(c, room.Title).FontSize(13).FontWeight(500).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
						ui.Text(c, fmt.Sprintf("%d 位机器人", len(room.Members))).FontSize(11).TextColor(p.MutedForeground).MaxLines(1)
					})
				})
				if rbtn.Clicked() {
					a.pixClosePopovers()
					a.navigate(room.ThreadID)
				}
				rbtn.ContextMenu(func(m *ui.Menu) {
					if m.Item("打开群聊").Chosen() {
						a.navigate(room.ThreadID)
					}
					if m.Item("管理群聊…").Chosen() {
						a.pixOpenManageOrg()
					}
					m.Separator()
					if m.Item("删除群聊").Chosen() {
						st := pageState[botsSettingsState](&a.sw, "bots")
						a.botsDeleteRoom(st, room.ThreadID)
					}
				})
			}
			if hiddenBots := a.pixHiddenBotsListed(); len(hiddenBots) > 0 {
				hdr := ui.ButtonBase(c.Key("pix-hidden-toggle")).FillWidth().Height(26).Padding(0, 10).Radius(radiusMd).
					AlignItems(ui.Center).Justify(ui.Start).Gap(6).Label("已隐藏机器人")
				if hdr.Hovered() {
					hdr.Background(sbHoverFill(p))
				}
				hdr.Children(func() {
					ui.Icon(c, pixIEyeOff).Size(12, 12).TextColor(p.MutedForeground.Alpha(0.75))
					ui.Text(c, fmt.Sprintf("已隐藏 %d", len(hiddenBots))).FontSize(11.5).TextColor(p.MutedForeground)
					ui.Spacer(c)
					ch := ui.Icon(c.Key("hchev"), sbIChevronRight).Size(10, 10).TextColor(p.MutedForeground.Alpha(0.7))
					if a.pixUI.hiddenExpanded {
						ch.Rotate(90)
					}
				})
				if hdr.Clicked() {
					a.pixUI.hiddenExpanded = !a.pixUI.hiddenExpanded
				}
				if a.pixUI.hiddenExpanded {
					ui.Column(c.Key("pix-hidden-list")).FillWidth().Gap(2).Padding(2, 0, 4, 0).Children(func() {
						for _, bot := range hiddenBots {
							a.pixSidebarBotRow(c, p, bot, false, true, nil)
						}
					})
				}
			}
		} else {
			sbBotsRows(c, "rooms", func() {
				for _, r := range a.bots.rooms {
					room := r
					active := a.current == room.ThreadID
					row := a.sbBotsRow(c, p, "sb-room-"+room.ThreadID, room.Title, active)
					if row.Clicked() {
						a.navigate(room.ThreadID)
					}
					row.Children(func() {
						ui.Box(c).Size(16, 16).Shrink(0).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
							ui.Icon(c, luHash).Size(13, 13).TextColor(p.MutedForeground.Alpha(0.75))
						})
						sbBotsRowText(c, p, room.Title, active)
						if n := len(room.Members); n > 0 {
							ui.Text(c, strconv.Itoa(n)).FontSize(mgTextSub).LineHeight(1.4).TextColor(p.MutedForeground).Shrink(0)
						}
					})
				}
			})
		}
	})
}

// sbBotsRows holds a group's rows in one column: the rule down them is one
// line, and the air under the last is a project's.
func sbBotsRows(c *ui.Context, key string, rows func()) {
	ui.Column(c.Key("sb-bots-rows-"+key)).Shrink(0).Padding(0, 0, sbNavSubGap, 0).Children(rows)
}

// sbBotsHeader draws a group's header, Manage after Bots', and reports
// whether the group is open; a click folds or opens it. Under the pointer
// a + shows before Manage (or at Rooms' end): New room, whose popover
// drops from the header (bots_newroom.go). A group with nothing to list
// (empty) stays folded, and a click opens its settings.
func (a *App) sbBotsHeader(c *ui.Context, p *theme.Palette, key, title string, manage, empty bool) bool {
	open := !empty && a.sbBotsOpen(key)
	// Laid out as every group's header (sidebar_head.go), so Bots reads as
	// one more group of the list, not a smaller label over it (Discord:
	// WuSix).
	row := sbHeadRow(ui.Row(c.Key("sb-bots-h-"+key))).PaddingStart(0).Gap(2).Margin(0, 0, sbHeadUnder(), 0)
	hov := row.Hovered()
	if hov {
		row.Background(sbHoverFill(p))
	}
	row.Transition(colorFade(200 * time.Millisecond))
	row.Children(func() {
		hdr := ui.ButtonBase(c.Key("sb-bots-toggle-" + key)).Height(sbHeadH()).Radius(mgRowRadius).PaddingStart(sbHeadPad()).AlignItems(ui.Center).Justify(ui.Start).Grow(1).MinWidth(0).Label(title)
		if hdr.Clicked() {
			if empty {
				if a.easytierMode && key == "rooms" {
					a.botsNewRoomOpen("rooms", "")
				} else {
					a.showSettings("bots", "")
				}
			} else {
				open = !open
				a.sbBotsSetOpen(key, open)
			}
		}
		hdr.Children(func() {
			icon := bpIBot
			if key == "rooms" {
				icon = luUsers
			}
			sbHeadLead(c, p, open, func() { sbHeadIcon(c, p, icon) })
			sbHeadName(c, p, title).Unselectable()
		})
		a.sbBotsAddButton(c, p, key, hov)
		if !manage {
			return
		}
		manageLabel := i18n.T("bots.sidebar.manage", "Manage")
		if sbHeadAction(c, p, "sb-bots-manage", manageLabel, nil).Clicked() {
			if a.easytierMode {
				a.pixOpenManageOrg()
			} else {
				a.showSettings("bots", "")
			}
		}
	})
	a.botsNewRoomPopover(c, p, row, key)
	return open
}

// sbBotsRow is a bot's or a room's row under its header, laid out as a
// chat under its project: inset past the guide rule, 28 tall, the open
// one in a chat's selected look, so their capsules share one left edge
// and size (Discord: WuSix).
func (a *App) sbBotsRow(c *ui.Context, p *theme.Palette, key, label string, active bool) ui.Element {
	var row ui.Element
	ui.Box(c.Key(key+"-box")).Padding(0, 0, 1, sbHeadInset()).Children(func() {
		sbHeadRule(c, p, 0)
		row = ui.ButtonBase(c.Key(key)).FillWidth().Height(28).PaddingStart(sbNavSubPad).PaddingEnd(sbHeadEnd).Gap(7).AlignItems(ui.Center).Radius(mgNavSubRadius).Label(label)
		// The list's sliding pill lives in the projects' track, which
		// this row is outside of: the open one is filled as the pill
		// fills a chat under its project (projGlide's wash).
		switch {
		case active && glideOn():
			row.Background(mgNavHl(p))
		case active:
			sbOnLook(row, p)
		case row.Hovered():
			row.Background(sbHoverFill(p))
		}
		row.Transition(colorFade(rowDuration))
	})
	return row
}

// sbBotsRowText is a bot's or room's name at a chat title's size.
func sbBotsRowText(c *ui.Context, p *theme.Palette, s string, active bool) {
	fg := p.SidebarForeground
	if active {
		fg = p.SidebarAccFg
	}
	ui.Text(c, s).FontSize(mgText).LineHeight(1.4).FontWeight(sbRowWeight(active)).TextColor(fg).MaxLines(1).Ellipsis("…").Grow(1).MinWidth(0)
}

// sbBotsUIKey is settings.ui's {bots, rooms} → open, this computer's.
const sbBotsUIKey = "botsSidebarSections"

// sbBotsOpen is whether the group key is open: as last left, else open
// when it holds something of the user's (a bot of their own or a
// proposal; any room).
func (a *App) sbBotsOpen(key string) bool {
	if u, _ := a.rcRoot().settingsTree["ui"].(map[string]any); u != nil {
		if m, _ := u[sbBotsUIKey].(map[string]any); m != nil {
			if v, ok := m[key].(bool); ok {
				return v
			}
		}
	}
	if key == "rooms" {
		return len(a.bots.rooms) > 0
	}
	return len(a.sbUnpinnedBotsListed()) > 0 || a.botsHasExtras()
}

// sbBotsSetOpen keeps group key open or folded across launches.
func (a *App) sbBotsSetOpen(key string, open bool) {
	r := a.rcRoot()
	m := map[string]any{}
	if u, _ := r.settingsTree["ui"].(map[string]any); u != nil {
		if cur, _ := u[sbBotsUIKey].(map[string]any); cur != nil {
			for k, v := range cur {
				m[k] = v
			}
		}
	}
	m[key] = open
	r.sbSaveLocalUI(map[string]any{sbBotsUIKey: m})
}

// botsOpenEditor opens Settings → Bots with botID's editor showing.
func (a *App) botsOpenEditor(botID string) {
	if a.easytierMode {
		a.pixOpenBotDetails(botID)
		return
	}
	st := pageState[botsSettingsState](&a.sw, "bots")
	st.selectedBotID, st.loadedBotID = botID, ""
	a.showSettings("bots", "")
}

// botsSidebarDeleteDialog is the sidebar's "Delete {{bot}}?" alert.
func (a *App) botsSidebarDeleteDialog(c *ui.Context, p *theme.Palette) {
	a.botDeleteDialog(c, p, "sb-bot-del", &a.bots.del, func(id string) {
		client := a.client
		if client == nil {
			return
		}
		go func() {
			err := client.DeleteBot(a.ctx, id)
			a.update(func() {
				if err != nil {
					a.showError(d6ErrText(err))
					return
				}
				a.sbPrunePinnedBot(id)
				a.botDrop(id)
				a.botsChanged()
				if st, ok := a.sw.pages["bots"].(*botsSettingsState); ok {
					st.stale = true
				}
			})
		}()
	})
}

// botRoomRoleSuffix labels a member's role in an old lead/roundtable room. A
// group chat has no roles, so its members show their names only.
func botRoomRoleSuffix(mode, role string) string {
	if mode == "group" {
		return ""
	}
	switch role {
	case "lead":
		return " · " + i18n.T("bots.room.roleLead", "Lead")
	case "reviewer":
		return " · " + i18n.T("bots.room.roleReviewer", "Rev")
	}
	return ""
}

// msgFoldsWhileLive: the message's live thinking stays folded until opened
// by hand. Settings → Chat "Fold thinking" asks it of every turn;
// a bot's message in a room always does, since a relay where each bot thinks
// in turn laid every bot's thinking out one after another (yetone, room
// "all").
func (a *App) msgFoldsWhileLive(m *api.Message) bool {
	if truthy(a.settingAt("chat.autoCollapseReasoning")) {
		return true
	}
	var ba api.BotAuthorMeta
	return m != nil && m.Role() == "assistant" && m.Metadata.Get("botAuthor", &ba) && ba.Name != ""
}
