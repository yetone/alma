package app

import (
	"bytes"
	"encoding/json"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// The Team page's private pane (TeamPage.tsx's privatePane and
// components/team/TeamPrivatePane.tsx): a sidebar thread dropped on the
// channel's right edge opens beside it as a conversation of the user's own,
// private until the organizer shares it with the team. It takes the members
// panel's place while open and gives it back when it closes.

const (
	cvTeamPaneKey      = "alma.team.privatePane"
	cvTeamMembersKey   = "alma.team.membersOpen"
	cvTeamPaneDefaultW = 520 // CSS px, as persisted
	cvTeamPaneMinW     = 320 * 0.8125
	cvTeamTeamMinW     = 360 * 0.8125
)

type cvTeamPane struct {
	thread string
	width  float32 // DIPs

	pc       cvSplitPane // the pane's chat view state while it is not routed
	building bool        // the pane's chat is being built (no split drops there)
	sharing  bool

	hidMembers bool // membersHiddenForPane

	resizing bool
	dragFrom float32
	dragAcc  float32

	dropZone string
	dropOver bool

	metaSeen []byte
	shared   bool
}

type cvTeamPaneSaved struct {
	ThreadID string  `json:"threadId"`
	Width    float64 `json:"width"`
}

// cvTeamPaneLoad reads the persisted pane and members panel state, as the
// page's initial useState values.
func cvTeamPaneLoad(st *cvTeamState) {
	// alma.team.membersOpen holds "1" (open) or "0" (hidden), as TeamPage's
	// toggleMembers wrote it; no entry means open.
	membersOpen := true
	if v, ok := cvLocalGet(cvTeamMembersKey); ok {
		membersOpen = v != "0"
	}
	if raw, ok := cvLocalGet(cvTeamPaneKey); ok {
		var s cvTeamPaneSaved
		if json.Unmarshal([]byte(raw), &s) == nil && s.ThreadID != "" {
			st.pane.thread = s.ThreadID
			st.pane.width = float32(s.Width) * 0.8125
		}
	}
	st.membersOpen = membersOpen && st.pane.thread == ""
	st.pane.hidMembers = membersOpen && st.pane.thread != ""
}

func cvTeamPaneSave(st *cvTeamState) {
	if st.pane.thread == "" {
		cvLocalSet(cvTeamPaneKey, "")
		return
	}
	b, _ := json.Marshal(cvTeamPaneSaved{ThreadID: st.pane.thread, Width: float64(st.pane.width / 0.8125)})
	cvLocalSet(cvTeamPaneKey, string(b))
}

// cvTeamOpenPane is openPrivatePane.
func (a *App) cvTeamOpenPane(st *cvTeamState, threadID string) {
	pn := &st.pane
	if pn.width <= 0 {
		pn.width = cvTeamPaneDefaultW * 0.8125
	}
	if pn.thread != threadID {
		pn.pc = cvSplitPane{}
		pn.metaSeen, pn.shared = pn.metaSeen[:0], false
	}
	pn.thread = threadID
	cvTeamPaneSave(st)
	if st.membersOpen {
		pn.hidMembers = true
	}
	st.membersOpen = false
}

// cvTeamClosePane is closePrivatePane.
func (a *App) cvTeamClosePane(st *cvTeamState) {
	pn := &st.pane
	pn.thread = ""
	pn.pc = cvSplitPane{}
	pn.resizing = false
	cvTeamPaneSave(st)
	if pn.hidMembers {
		pn.hidMembers = false
		st.membersOpen = true
	}
}

// cvTeamToggleMembers is toggleMembers: the header toggle and the panel's X.
func (a *App) cvTeamToggleMembers(st *cvTeamState) {
	st.pane.hidMembers = false
	st.membersOpen = !st.membersOpen
	v := "0"
	if st.membersOpen {
		v = "1"
	}
	cvLocalSet(cvTeamMembersKey, v)
}

// cvTeamPaneBuilding reports whether the Team page's private pane is
// building its conversation, which never takes split drops (neverSplit).
func (a *App) cvTeamPaneBuilding() bool {
	st := cvTeamStates[a]
	return st != nil && st.pane.building
}

// cvTeamPaneDrop makes the channel column (col) take a sidebar thread on
// its right edge, with the chat split's cue.
func (a *App) cvTeamPaneDrop(c *ui.Context, p *theme.Palette, st *cvTeamState, col ui.Element) {
	pn := &st.pane
	if d, ok := ui.Drop[cvSplitDrag](col); ok {
		zone := pn.dropZone
		pn.dropZone, pn.dropOver = "", false
		if zone != "" && !d.NewThread && d.ThreadID != "" {
			a.cvTeamOpenPane(st, d.ThreadID)
		}
		return
	}
	d, over := ui.DragOver[cvSplitDrag](col)
	if !over {
		pn.dropZone, pn.dropOver = "", false
		return
	}
	zone := ""
	if !d.NewThread && d.ThreadID != "" {
		x, y, _ := col.PointerPosition()
		r := col.Bounds()
		zone = cvSplitZoneAt(x, y, r.W, r.H, [4]bool{false, true, false, false})
	}
	pn.dropZone, pn.dropOver = zone, true
	var l float32
	if zone != "" {
		l = 0.5
	}
	o := ui.Box(c.Key("tm-pane-drop")).Absolute().PassThrough().Radius(radiusMd).Border(1, p.Primary)
	l = fadeValue(o, cvSplitInsetKey{0}, l, hoverDuration)
	o.LeftPercent(l * 100).Top(0).Right(0).Bottom(0)
	bg := ui.Transparent
	if zone != "" {
		bg = p.Primary.Alpha(0.08)
	}
	o.Background(bg).Transition(colorFade(hoverDuration))
}

// cvTeamPaneShared is the thread's metadata.teamShared, parsed again only
// when the metadata changes.
func (a *App) cvTeamPaneShared(pn *cvTeamPane, md json.RawMessage) bool {
	if bytes.Equal(md, pn.metaSeen) && (len(md) > 0 || pn.metaSeen != nil) {
		return pn.shared
	}
	pn.metaSeen = append(pn.metaSeen[:0], md...)
	pn.shared = false
	if bytes.Contains(md, []byte(`"teamShared"`)) {
		var m struct {
			TeamShared bool `json:"teamShared"`
		}
		if json.Unmarshal(md, &m) == nil {
			pn.shared = m.TeamShared
		}
	}
	return pn.shared
}

// cvTeamPaneView is TeamPrivatePane: the divider, the pane's header and its
// conversation. rowW is the page row's width, for the resize bounds.
func (a *App) cvTeamPaneView(c *ui.Context, p *theme.Palette, st *cvTeamState, rowW float32) {
	pn := &st.pane
	id := pn.thread
	maxW := max(cvTeamPaneMinW, rowW-cvTeamTeamMinW)
	w := pn.width
	if pn.resizing {
		w = min(maxW, max(cvTeamPaneMinW, pn.dragFrom-pn.dragAcc))
		pn.width = w
	}
	pane := ui.Row(c.Key("tm-pane-" + id)).Width(w).MinWidth(cvTeamPaneMinW).Shrink(1).MinHeight(0).AlignItems(ui.Stretch)
	pane.Children(func() {
		line := ui.Box(c.Key("tm-pane-div")).Width(0.8125).Shrink(0)
		ui.Column(c).Grow(1).MinWidth(0).MinHeight(0).Children(func() {
			a.cvTeamPaneHeader(c, p, st, id)
			ui.Column(c.Key("tm-pane-body")).Grow(1).MinHeight(0).Padding(cvSplitLift, 0, 0, 0).Children(func() {
				a.cvTeamPaneChat(c, p, st, id)
			})
		})
		// A wider hit area than the hairline it draws, over both neighbours.
		hit := ui.Box(c.Key("tm-pane-hit")).Absolute().Top(0).Bottom(0).Left(-3.25).Width(0.8125 + 6.5).Cursor(ui.CursorResizeColumn)
		dx, _, pressed := hit.Dragged()
		switch {
		case pressed && !pn.resizing:
			pn.resizing, pn.dragFrom, pn.dragAcc = true, w, 0
		case pressed:
			pn.dragAcc += dx
		case pn.resizing:
			pn.resizing = false
			cvTeamPaneSave(st) // the width, once, on release
		}
		switch {
		case pn.resizing:
			line.Background(p.Primary.Alpha(0.6))
		case hit.Hovered():
			line.Background(p.Primary.Alpha(0.4)).Transition(colorFade(hoverDuration))
		default:
			line.Background(p.Border).Transition(colorFade(hoverDuration))
		}
	})
}

func (a *App) cvTeamPaneHeader(c *ui.Context, p *theme.Palette, st *cvTeamState, id string) {
	T := i18n.T
	pn := &st.pane
	title := ""
	shared := false
	if t := a.threadByID(id); t != nil {
		title = t.Title
		shared = a.cvTeamPaneShared(pn, t.Metadata)
	}
	ui.Row(c.Key("tm-pane-head")).Height(35.75).Shrink(0).AlignItems(ui.Center).Gap(6.5).Padding(0, 9.75, 0, 16.25).Children(func() {
		ui.Text(c, title).FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground).
			Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…").TextAlign(ui.Start)
		if shared {
			ui.Row(c).Shrink(0).Gap(4.875).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, cvtiUsers).Size(11.375, 11.375).TextColor(p.MutedForeground)
				ui.Text(c, T("team.privatePane.sharedWithTeam", "")).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground)
			})
		} else {
			ui.Row(c.Key("tm-only-you")).Shrink(0).Gap(4.875).AlignItems(ui.Center).Tooltip(T("team.privatePane.onlyYouHint", "")).Children(func() {
				ui.Icon(c, cvtiLock).Size(9.75, 9.75).TextColor(p.MutedForeground)
				ui.Text(c, T("team.privatePane.onlyYou", "")).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground)
			})
			if st.status != nil && st.status.Mode == "host" {
				label := T("team.privatePane.shareWithTeam", "")
				b := ui.ButtonBase(c.Key("tm-pane-share")).Label(label).Height(22.75).Padding(0, 6.5).Gap(4.875).
					Radius(radiusMd).AlignItems(ui.Center).Shrink(0).Disabled(pn.sharing)
				if pn.sharing {
					b.Opacity(0.5)
				} else if b.Hovered() {
					b.Background(rowHover(p))
				}
				b.Transition(colorFade(hoverDuration))
				b.Children(func() {
					ui.Icon(c, cvtiUsers).Size(11.375, 11.375).TextColor(p.Foreground)
					ui.Text(c, label).FontSize(textXs).LineHeight(lhXs).FontWeight(500).TextColor(p.Foreground)
				})
				if b.Clicked() && !pn.sharing {
					a.cvTeamPaneShare(st, id)
				}
			}
		}
		label := T("chat.splitPane.close", "Close split")
		x := ghostIcon{w: 19.5, radius: radiusMd, icon: 11.375, fg: p.Foreground, hoverBg: p.Muted.Alpha(0.5)}
		if x.build(c.Key("tm-pane-close"), p, luX, label).Clicked() {
			a.cvTeamClosePane(st)
		}
	})
}

// cvTeamPaneShare is share + onShared: the thread becomes a "Shared
// threads" channel, which the page then opens.
func (a *App) cvTeamPaneShare(st *cvTeamState, id string) {
	client := a.client
	if client == nil {
		return
	}
	st.pane.sharing = true
	go func() {
		_, err := client.CVTeamShareThread(a.ctx, id)
		a.update(func() {
			st.pane.sharing = false
			if err != nil {
				a.showError(teamErr(err))
				return
			}
			if st.pane.thread == id {
				a.cvTeamClosePane(st)
			}
			a.cvTeamFetchChannels(st)
			st.selected = id
			st.searchOn, st.searchText = false, ""
			a.showSuccess("Shared with the team", "")
		})
	}()
}

// cvTeamPaneChat builds the pane's thread as a split pane does: entered as
// openThread does without routing to it, under its own chat view state.
func (a *App) cvTeamPaneChat(c *ui.Context, p *theme.Palette, st *cvTeamState, id string) {
	pn := &st.pane
	pc := &pn.pc
	if pc.ts == nil || a.states[id] != pc.ts {
		ts := a.state(id)
		ts.raiseEntryFence()
		a.fetchThread(id)
		pc.ts = ts
	}
	ts := pc.ts
	ts.usedAt = nowMs()
	routed := a.current
	a.cvSplitSwap(pc, id)
	prevRouted := a.routed
	a.routed = routed
	pn.building = true
	a.chatOrBotIM(c, p, ts)
	ui.Column(c).Shrink(0).Padding(0, 9.1, 9.8, 9.75).Children(func() {
		a.cvIndAbove(c, p, ts)
		a.composer(c, p, false)
	})
	pn.building = false
	a.routed = prevRouted
	moved := a.current
	a.cvSplitSwap(pc, routed)
	if moved != id {
		a.current = moved
	}
}
