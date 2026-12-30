package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const sbRoomActivityMax = 3

type sbRoomActivityItem struct {
	author   api.BotAuthorMeta
	thinking bool
}

// sbRoomDoneRingColor is the full green ring around a bot avatar that posted an
// unread reply in a room.
func sbRoomDoneRingColor(p *theme.Palette) ui.Color {
	if p.Dark {
		return ui.Hex("#30d158")
	}
	return ui.Hex("#16a34a")
}

// sbRoomActivityItems orders a room's sidebar status avatars: members currently
// thinking first (matching botRoomThinking), then distinct unread speakers
// (newest first), deduplicated so a thinking member isn't shown twice, capped
// at sbRoomActivityMax.
func (a *App) sbRoomActivityItems(room *api.BotRoom) []sbRoomActivityItem {
	if room == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []sbRoomActivityItem
	add := func(botID string, thinking bool) {
		if botID == "" || seen[botID] || len(out) >= sbRoomActivityMax {
			return
		}
		ba, ok := a.botCapsuleAuthor(room, botID)
		if !ok {
			return
		}
		seen[botID] = true
		out = append(out, sbRoomActivityItem{author: ba, thinking: thinking})
	}
	for _, id := range a.botRoomThinking(room) {
		add(id, true)
	}
	for _, id := range a.botRoomUnread(room) {
		add(id, false)
	}
	return out
}

// sbRoomActivity renders the room row's trailing activity avatars: thinking
// members first with a rotating working arc around their avatar (matching
// Alma's own working ring), followed by unread speakers wrapped in a full
// green ring. Reports whether anything was drawn; when false, the caller falls
// back to the member count.
func (a *App) sbRoomActivity(c *ui.Context, p *theme.Palette, room *api.BotRoom, _ bool) bool {
	items := a.sbRoomActivityItems(room)
	if len(items) == 0 {
		return false
	}
	doneRing := sbRoomDoneRingColor(p)
	trackCol := p.Foreground.Alpha(0.18)
	arcCol := p.Foreground.Alpha(0.85)
	still := c.Preferences().ReduceMotion || w3On()
	slot := "sb-room-" + room.ThreadID
	ui.Row(c.Key("sb-room-act")).AlignItems(ui.Center).Gap(3).Shrink(0).PassThrough().Children(func() {
		for _, item := range items {
			ba := item.author
			a.botPicNeed(ba.Avatar)
			colorHex := ""
			if ba.Color != nil {
				colorHex = *ba.Color
			}
			seed := ba.Slug
			if seed == "" {
				seed = ba.Name
			}
			id := peerBotID(ba)
			if item.thinking {
				ui.Box(c.Key("act-think-"+id)).Size(20, 20).Shrink(0).
					AlignItems(ui.Center).Justify(ui.Center).PassThrough().Children(func() {
					botAvatarLive(c.Key("av"), p, ba.Avatar, colorHex, seed, 15, botMoodIdle, slot, false)
					ui.Box(c.Key("arc")).Absolute().Left(0).Top(0).Size(20, 20).PassThrough().Draw(func(pt *ui.Painter, r ui.Rect) {
						if rad := min(r.W, r.H)/2 - sbMascotRingWidth/2; rad > 0 {
							var track ui.Path
							track.Circle(r.X+r.W/2, r.Y+r.H/2, rad)
							pt.StrokePath(&track, sbMascotRingWidth, trackCol)
						}
						sbMascotArc(pt, r, arcCol)
						if !still {
							pt.AnimationFrameRate(30)
						}
					})
				})
				continue
			}
			ui.Box(c.Key("act-done-"+id)).Size(20, 20).Shrink(0).Radius(10).Border(sbMascotRingWidth, doneRing).
				AlignItems(ui.Center).Justify(ui.Center).PassThrough().Children(func() {
				botAvatarLive(c.Key("av"), p, ba.Avatar, colorHex, seed, 15, botMoodIdle, slot, false)
			})
		}
	})
	return true
}
