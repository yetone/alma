package app

import (
	"encoding/json"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// botLaneReloadDelay debounces lane rereads while a room's members think and
// post (room_state_changed / room message storms).
var botLaneReloadDelay = 350 * time.Millisecond

// botLaneRef is a room member's hidden lane thread ("Room lane · <bot> ·
// <room>"): the room and bot it belongs to, remembered when the lane is
// opened and read back from the thread's metadata.botLane.
type botLaneRef struct {
	RoomID    string
	BotID     string
	BotName   string
	RoomTitle string
}

// openBotLane opens laneID, a room member's hidden lane thread, and remembers
// the room and bot it belongs to so the lane's header can lead back.
func (a *App) openBotLane(laneID, roomID, botID, botName, roomTitle string) {
	if laneID == "" {
		return
	}
	a.botsEnsureMaps()
	a.bots.lanes[laneID] = botLaneRef{RoomID: roomID, BotID: botID, BotName: botName, RoomTitle: roomTitle}
	a.navigate(laneID)
}

// botLaneFor reads threadID as a room lane: from the thread's
// metadata.botLane when it is loaded, else from the lane remembered when it
// was opened or from the rooms' member lanes.
func (a *App) botLaneFor(threadID string) (botLaneRef, bool) {
	if threadID == "" {
		return botLaneRef{}, false
	}
	var ref botLaneRef
	ok := false
	if ts := a.states[threadID]; ts != nil && ts.data != nil && len(ts.data.Metadata) > 0 && sbThreadMeta(&ts.data.Thread).hasBotLane {
		var meta struct {
			BotLane *struct {
				BotID        string `json:"botId"`
				RoomThreadID string `json:"roomThreadId"`
			} `json:"botLane"`
		}
		if json.Unmarshal(ts.data.Metadata, &meta) == nil && meta.BotLane != nil &&
			(meta.BotLane.BotID != "" || meta.BotLane.RoomThreadID != "") {
			ref = botLaneRef{RoomID: meta.BotLane.RoomThreadID, BotID: meta.BotLane.BotID}
			ok = true
		}
	}
	if rem, found := a.bots.lanes[threadID]; found {
		if !ok {
			ref, ok = rem, true
		} else {
			if ref.RoomID == "" {
				ref.RoomID = rem.RoomID
			}
			if ref.BotID == "" {
				ref.BotID = rem.BotID
			}
			if ref.BotName == "" {
				ref.BotName = rem.BotName
			}
			if ref.RoomTitle == "" {
				ref.RoomTitle = rem.RoomTitle
			}
		}
	}
	if !ok {
		if ts := a.states[threadID]; ts != nil && ts.data != nil && len(ts.data.Metadata) > 0 && !sbThreadMeta(&ts.data.Thread).hasBotLane {
			return botLaneRef{}, false
		}
		for i := range a.bots.rooms {
			room := &a.bots.rooms[i]
			for j := range room.Members {
				m := &room.Members[j]
				if m.LaneThreadID != "" && m.LaneThreadID == threadID {
					ref = botLaneRef{RoomID: room.ThreadID, BotID: m.BotID, BotName: m.Name, RoomTitle: room.Title}
					ok = true
					break
				}
			}
			if ok {
				break
			}
		}
	}
	if !ok {
		return botLaneRef{}, false
	}
	if room := a.botRoomFor(ref.RoomID); room != nil {
		if room.Title != "" {
			ref.RoomTitle = room.Title
		}
		for i := range room.Members {
			if room.Members[i].BotID == ref.BotID && room.Members[i].Name != "" {
				ref.BotName = room.Members[i].Name
				break
			}
		}
	}
	if ref.BotName == "" {
		if b := a.botByID(ref.BotID); b != nil {
			ref.BotName = b.Name
		}
	}
	return ref, true
}

// isBotLane reports whether threadID is a room member's hidden lane thread.
func (a *App) isBotLane(threadID string) bool {
	_, ok := a.botLaneFor(threadID)
	return ok
}

// threadGenerating reports whether ts is at work: a normal thread by its
// generating flag, a room lane by its bot thinking in its room (lane frames
// stay hidden server-side, postmortem 450), falling back to the last fetch's
// IsGenerating.
func (a *App) threadGenerating(ts *threadState) bool {
	if ts == nil {
		return false
	}
	if a.generating[ts.id] {
		return true
	}
	ref, ok := a.botLaneFor(ts.id)
	if !ok {
		return false
	}
	if room := a.botRoomFor(ref.RoomID); room != nil {
		for _, id := range a.botRoomThinking(room) {
			if id == ref.BotID {
				return true
			}
		}
		if _, ok := a.bots.thinking[room.ThreadID]; ok || room.Runtime.ThinkingBotIDs != nil {
			return false
		}
	}
	return ts.data != nil && ts.data.IsGenerating
}

// botLaneRoomActivity rereads the open room lane when its room changed, so
// the lane page follows the bot's turns without lane WS frames.
func (a *App) botLaneRoomActivity(roomID string) {
	if roomID == "" || a.current == "" {
		return
	}
	ref, ok := a.botLaneFor(a.current)
	if !ok || ref.RoomID != roomID {
		return
	}
	a.botLaneReloadSoon(a.current)
}

// botLaneReloadSoon debounces a lane reread; while the lane is open the last
// event within botLaneReloadDelay wins.
func (a *App) botLaneReloadSoon(laneID string) {
	if laneID == "" || a.states[laneID] == nil {
		return
	}
	a.botsEnsureMaps()
	if t := a.bots.laneReload[laneID]; t != nil {
		t.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(botLaneReloadDelay, func() {
		a.update(func() {
			if a.bots.laneReload[laneID] != timer {
				return
			}
			delete(a.bots.laneReload, laneID)
			if a.ctx != nil && a.ctx.Err() != nil {
				return
			}
			ts := a.states[laneID]
			if ts == nil {
				return
			}
			if a.current != laneID {
				ts.stale = true
				return
			}
			if ts.fetching > 0 {
				ts.stale = true
				return
			}
			a.fetchThread(laneID)
		})
	})
	a.bots.laneReload[laneID] = timer
}

// leaveBotLane enters roomID from laneID without leaving the lane on the
// history stack: if Back already lands on roomID it pops that entry, else it
// navigates without pushing the lane.
func (a *App) leaveBotLane(laneID, roomID string) {
	if roomID == "" {
		return
	}
	if n := len(a.navBack); n > 0 && a.navBack[n-1] == roomID {
		a.goBack()
		return
	}
	prev := a.current
	a.navigate(roomID)
	if (prev == laneID || prev == "") && len(a.navBack) > 0 && a.navBack[len(a.navBack)-1] == prev {
		a.navBack = a.navBack[:len(a.navBack)-1]
	}
}

// botAuthorLane is the lane a bot's message badge in the current room opens:
// the room's member with BotID and its non-empty lane thread id.
func (a *App) botAuthorLane(ba api.BotAuthorMeta) (string, *api.BotRoom, bool) {
	room := a.botRoomFor(a.current)
	if room == nil || ba.BotID == "" {
		return "", nil, false
	}
	for i := range room.Members {
		m := &room.Members[i]
		if m.BotID == ba.BotID && m.LaneThreadID != "" {
			return m.LaneThreadID, room, true
		}
	}
	return "", nil, false
}

// botLaneBanner is the lane page's header over the message list: which bot's
// lane this is, in which room, and the way back to the room.
func (a *App) botLaneBanner(c *ui.Context, p *theme.Palette, ts *threadState) {
	if ts == nil {
		return
	}
	ref, ok := a.botLaneFor(ts.id)
	if !ok {
		return
	}
	a.botsEnsureMaps()
	outer := ui.Column(c.Key("lane-banner-" + ts.id)).FillWidth().Shrink(0)
	split := cvSplitTreeOf(a.cvs.trees, a.current) != nil || a.cvTeamPaneBuilding()
	w := a.paneComposerW(outer, split)
	if w <= 0 {
		w = a.bots.imW[ts.id]
	}
	el, er := ccwExtra(w, a.ccwMaxW(), botIMPadX, botIMPadX)
	botName := ref.BotName
	if botName == "" {
		botName = ref.BotID
	}
	roomTitle := ref.RoomTitle
	if roomTitle == "" {
		roomTitle = ref.RoomID
	}
	outer.Padding(0, botIMPadX+er, 0, botIMPadX+el).Children(func() {
		ui.Column(c.Key("lane-bar")).FillWidth().BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(.6)).Children(func() {
			ui.Row(c.Key("lane-row")).FillWidth().Height(roomBarH).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c.Key("lane-title"), i18n.T("bots.lane.title", "Room lane · {{bot}} · {{room}}", "bot", botName, "room", roomTitle)).
					FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…").Shrink(1).MinWidth(0)
				ui.Box(c).Grow(1)
				label := i18n.T("bots.lane.backToRoom", "← Back to room")
				b := ui.ButtonBase(c.Key("lane-back")).Height(tbToolW).Padding(0, 8).Radius(radiusMd).AlignItems(ui.Center).Shrink(0).Label(label)
				fg := p.MutedForeground
				if b.Hovered() {
					fg = p.Foreground
					b.Background(rowHover(p))
				}
				b.Transition(colorFade(hoverDuration))
				fg = fadeColor(b, fgKey{}, fg, hoverDuration)
				mgPress(b, .97, b.Pressed())
				if b.Clicked() && ref.RoomID != "" {
					a.leaveBotLane(ts.id, ref.RoomID)
				}
				b.Children(func() {
					ui.Text(c, label).FontSize(textXs).LineHeight(lhXs).FontWeight(500).TextColor(fg).Unselectable()
				})
			})
		})
	})
}
