package app

// The dock's Subagents tab ("右边的侧边栏能否有个sub agents？"): the
// subagents the chat started, newest first, each a quiet line with its
// state, its task and its kind. A click opens it (a herdr chat's subagent
// log, an Alma chat's tool call in the transcript); the panel glyph on
// hover shows what it made in Outputs. The tab is there once the chat (or
// any split pane open beside it) has started one. Alma chats list the runs
// they dispatched too, under a heading of their own.
//
// When split-screen is active, a quiet monochrome pane switcher surfaces
// every visible split pane (with its title, running state and count) plus
// an All view that groups panes in visual order; focusing or clicking any
// split pane or its subagent card follows that pane smoothly.

import (
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const artAgentsAll = "*"

// artAgentPane is one chat pane visible in the window: the sole chat in
// normal mode, or each pane of the active split tree in visual order.
type artAgentPane struct {
	id      string
	title   string
	pos     string // "Left"/"Right", "Top"/"Bottom" for 2-pane splits; "1".."N" for 3+
	tasks   []outTask
	running int
	routed  bool
}

// artAgentsState keeps split-screen pane focus, scope selection, and
// inline tabbed inspector state for the Subagents dock tab.
type artAgentsState struct {
	focus           string // split pane last focused or clicked in the main area
	lastFocusWithin string // pane holding FocusWithin() last frame (for edge detection)
	picked          string // selected pane id, artAgentsAll ("*"), or "" (auto-follow)
	manual          bool   // true after an explicit click in the dock's pane switcher
	splitSig        string // active split pane ids joined, to clear stale state on split changes
	insp            *artAgentInspector
}

func artAgentRunningCount(tasks []outTask) int {
	n := 0
	for i := range tasks {
		if tasks[i].running {
			n++
		}
	}
	return n
}

func artAgentTotalTasks(panes []artAgentPane) int {
	n := 0
	for i := range panes {
		n += len(panes[i].tasks)
	}
	return n
}

func artAgentPanePos(tree *cvSplitBranch, idx, total int) string {
	if tree == nil || total <= 1 {
		return ""
	}
	if total == 2 {
		if tree.axis == "column" {
			if idx == 0 {
				return i18n.T("outputs.paneTop", "Top")
			}
			return i18n.T("outputs.paneBottom", "Bottom")
		}
		if idx == 0 {
			return i18n.T("outputs.paneLeft", "Left")
		}
		return i18n.T("outputs.paneRight", "Right")
	}
	return strconv.Itoa(idx + 1)
}

func (a *App) artAgentThreadTitle(id string) string {
	if a.persThread(id) {
		return persName()
	}
	if t := a.threadByID(id); t != nil && t.Title != "" && t.Title != api.NewThreadTitle {
		return t.Title
	}
	if ts := a.states[id]; ts != nil && ts.data != nil && ts.data.Title != "" && ts.data.Title != api.NewThreadTitle {
		return ts.data.Title
	}
	return i18n.T("chat.newChat", "New Chat")
}

// artAgentPanes returns the chat panes visible in the current window along
// with their subagent tasks, in visual order. Single-pane mode returns a
// single entry; split-screen returns every pane in the active split tree.
func (a *App) artAgentPanes(s *artState) []artAgentPane {
	if !s.hd {
		cur := a.artChatThread(s)
		if cur == "" {
			return nil
		}
		tree := cvSplitTreeOf(a.cvs.trees, cur)
		if tree == nil {
			var tasks []outTask
			if ts := a.states[cur]; ts != nil && ts.data != nil {
				_, tasks = a.artOutputs(s, cur, ts.data.Messages, false)
			}
			return []artAgentPane{{
				id:      cur,
				title:   a.artAgentThreadTitle(cur),
				tasks:   tasks,
				running: artAgentRunningCount(tasks),
				routed:  true,
			}}
		}
		leaves := cvSplitLeaves(cvSplitNode{br: tree}, nil)
		out := make([]artAgentPane, 0, len(leaves))
		for i, id := range leaves {
			var tasks []outTask
			if ts := a.states[id]; ts != nil && ts.data != nil {
				_, tasks = a.artOutputs(s, id, ts.data.Messages, false)
			}
			out = append(out, artAgentPane{
				id:      id,
				title:   a.artAgentThreadTitle(id),
				pos:     artAgentPanePos(tree, i, len(leaves)),
				tasks:   tasks,
				running: artAgentRunningCount(tasks),
				routed:  id == cur,
			})
		}
		return out
	}

	sel := a.hdcSelection()
	if sel == nil {
		return nil
	}
	cur := hdcSplitID(sel.HostID, sel.Pane.ID)
	tree := a.hdcSplitTree(cur)
	if tree == nil {
		hs := a.hdcSt()
		var tasks []outTask
		if hs.store != nil && hs.key == sel.HostID+":"+sel.Pane.ID {
			ps := hs.pane(sel)
			st := hs.store.State()
			_, tasks = a.hdcOutputs(ps, herdr.WithCommandEchoes(st.Items, st.Queued, ps.echoes), false)
		}
		return []artAgentPane{{
			id:      cur,
			title:   sel.Pane.ConversationTitle(),
			tasks:   tasks,
			running: artAgentRunningCount(tasks),
			routed:  true,
		}}
	}
	leaves := cvSplitLeaves(cvSplitNode{br: tree}, nil)
	out := make([]artAgentPane, 0, len(leaves))
	for i, id := range leaves {
		spSel, spSt, spPs := a.hdcSplitPaneState(id)
		title := ""
		if spSel != nil {
			title = spSel.Pane.ConversationTitle()
		}
		if title == "" {
			title = a.hdsSplitTitle(id)
		}
		var tasks []outTask
		if spSt != nil && spSt.store != nil && spPs != nil {
			st := spSt.store.State()
			_, tasks = a.hdcOutputs(spPs, herdr.WithCommandEchoes(st.Items, st.Queued, spPs.echoes), false)
		}
		out = append(out, artAgentPane{
			id:      id,
			title:   title,
			pos:     artAgentPanePos(tree, i, len(leaves)),
			tasks:   tasks,
			running: artAgentRunningCount(tasks),
			routed:  id == cur,
		})
	}
	return out
}

// artAgentsSyncSplitFocus updates the Subagents dock's focused split pane
// from keyboard focus transitions and pointer presses inside split leaves,
// without adding interactive flags that would interfere with text selection.
func (a *App) artAgentsSyncSplitFocus(hd bool, leaves []splitLeafEl) {
	if len(leaves) <= 1 {
		return
	}
	s := a.artSFor(hd)
	focusedID := ""
	for _, lf := range leaves {
		if lf.el.FocusWithin() {
			focusedID = lf.id
			break
		}
	}
	if focusedID != "" && focusedID != s.agents.lastFocusWithin {
		a.artAgentsNoteFocus(s, focusedID)
	}
	s.agents.lastFocusWithin = focusedID

	anyOutside := false
	insideID := ""
	insideCount := 0
	insideHovered := false
	for _, lf := range leaves {
		if lf.el.PressedOutside() {
			anyOutside = true
		} else {
			insideID = lf.id
			insideCount++
			if lf.el.Hovered() {
				insideHovered = true
			}
		}
	}
	if anyOutside && insideCount == 1 && insideHovered && insideID != "" {
		a.artAgentsNoteFocus(s, insideID)
	}
}

// artAgentsNotePaneActive marks pane id as active after a direct
// interaction inside it (e.g. opening a subagent card).
func (a *App) artAgentsNotePaneActive(hd bool, id string) {
	if id == "" {
		return
	}
	a.artAgentsNoteFocus(a.artSFor(hd), id)
}

func (a *App) artAgentsNoteFocus(s *artState, id string) {
	if s == nil || id == "" {
		return
	}
	changed := s.agents.focus != id
	s.agents.focus = id
	if s.agents.picked != artAgentsAll && (changed || (s.agents.manual && s.agents.picked != id)) {
		s.agents.picked = id
		s.agents.manual = false
	}
}

// artAgentsPick resolves which split pane (or All) the Subagents tab
// displays, clearing stale selection when panes are added, switched or closed.
func (a *App) artAgentsPick(s *artState, panes []artAgentPane) (pickedID string, showAll bool) {
	if len(panes) <= 1 {
		s.agents.focus, s.agents.lastFocusWithin, s.agents.picked, s.agents.manual, s.agents.splitSig = "", "", "", false, ""
		if len(panes) == 1 {
			return panes[0].id, false
		}
		return "", false
	}
	ids := make([]string, len(panes))
	for i := range panes {
		ids[i] = panes[i].id
	}
	sig := strings.Join(ids, "\x1f")
	find := func(id string) *artAgentPane {
		if id == "" {
			return nil
		}
		for i := range panes {
			if panes[i].id == id {
				return &panes[i]
			}
		}
		return nil
	}
	if s.agents.splitSig != sig {
		s.agents.splitSig = sig
		if s.agents.focus != "" && find(s.agents.focus) == nil {
			s.agents.focus, s.agents.lastFocusWithin = "", ""
		}
		if s.agents.picked != "" && s.agents.picked != artAgentsAll && find(s.agents.picked) == nil {
			s.agents.picked, s.agents.manual = "", false
		}
	}
	if s.agents.picked == artAgentsAll {
		return "", true
	}
	if s.agents.manual && s.agents.picked != "" && find(s.agents.picked) != nil {
		return s.agents.picked, false
	}
	if s.agents.focus != "" && find(s.agents.focus) != nil {
		return s.agents.focus, false
	}
	routed := &panes[0]
	for i := range panes {
		if panes[i].routed {
			routed = &panes[i]
			break
		}
	}
	if len(routed.tasks) > 0 {
		return routed.id, false
	}
	for i := range panes {
		if len(panes[i].tasks) > 0 {
			return panes[i].id, false
		}
	}
	return routed.id, false
}

// artAgentTasks is the subagents (and an Alma chat's dispatched runs) of
// the chat or active split scope shown in the Subagents dock tab.
func (a *App) artAgentTasks(s *artState) []outTask {
	panes := a.artAgentPanes(s)
	if len(panes) == 0 {
		return nil
	}
	if len(panes) == 1 {
		return panes[0].tasks
	}
	pickedID, showAll := a.artAgentsPick(s, panes)
	if showAll {
		var all []outTask
		for i := range panes {
			all = append(all, panes[i].tasks...)
		}
		return all
	}
	for i := range panes {
		if panes[i].id == pickedID {
			return panes[i].tasks
		}
	}
	return panes[0].tasks
}

// artChatThread is the Alma chat whose transcript the Subagents and
// Outputs tabs read: the chat on screen. s.threadID is set only once a
// workspace binds, so a chat with no folder showed nothing — or, after a
// switch, the last bound chat's subagents (Discord: GuanM).
func (a *App) artChatThread(s *artState) string {
	if id := a.artThread(); id != "" && !artIsHd(id) {
		return id
	}
	return s.threadID
}

// artAgentsFrame keeps the tab shown while the chat (or any split pane
// beside it) has a subagent.
func (a *App) artAgentsFrame() {
	s := a.artS()
	panes := a.artAgentPanes(s)
	s.agentsVisible = artAgentTotalTasks(panes) > 0
	clear(s.agentPanes)
	if len(panes) > 1 {
		if s.agentPanes == nil {
			s.agentPanes = map[string]int{}
		}
		for _, pn := range panes {
			s.agentPanes[pn.id] = len(pn.tasks)
		}
	}
}

// artAgentsPaneEntry is a split pane's own way into the Subagents tab, in
// the pane's header beside Close: the top bar's dock toggle is the routed
// pane's, so a pane beside it needed the switcher to reach its own
// (Discord: tangcuyu). Shown once the pane has started one; a click opens
// the tab on this pane, again closes it.
func (a *App) artAgentsPaneEntry(c *ui.Context, p *theme.Palette, id string) {
	s := a.artS()
	if s.hd || s.agentPanes[id] == 0 {
		return
	}
	on := s.open && s.tab == artTabAgents && s.agents.manual && s.agents.picked == id
	fg := p.MutedForeground
	if on {
		fg = p.Foreground
	}
	label := i18n.T("outputs.subagents", "Subagents")
	b := ghostIcon{w: 19.5, radius: radiusMd, icon: 11.375, fg: fg, hoverFg: p.Foreground, hoverBg: p.Muted.Alpha(0.5)}
	if b.build(c, p, hdciUsers, label).Clicked() {
		if on {
			a.artSetOpen(false)
			return
		}
		s.agents.picked, s.agents.manual = id, true
		a.artOpen(artTabAgents)
	}
}

func artAgentDupTitles(panes []artAgentPane) bool {
	seen := make(map[string]bool, len(panes))
	for i := range panes {
		if seen[panes[i].title] {
			return true
		}
		seen[panes[i].title] = true
	}
	return false
}

func artAgentPanePillLabel(pane artAgentPane, dupTitle bool) string {
	if pane.title == "" {
		return pane.pos
	}
	if dupTitle && pane.pos != "" {
		return pane.pos + " · " + pane.title
	}
	return pane.title
}

func artAgentPaneSectionLabel(pane artAgentPane) string {
	if pane.pos != "" && pane.title != "" {
		return pane.pos + " · " + pane.title
	}
	if pane.title != "" {
		return pane.title
	}
	return pane.pos
}

func artAgentPaneTooltip(pane artAgentPane) string {
	label := artAgentPaneSectionLabel(pane)
	if len(pane.tasks) > 0 {
		return label + " (" + strconv.Itoa(len(pane.tasks)) + ")"
	}
	return label
}

func (a *App) artAgentsTab(c *ui.Context, p *theme.Palette, s *artState) {
	panes := a.artAgentPanes(s)
	split := len(panes) > 1
	pickedID, showAll := a.artAgentsPick(s, panes)
	total := artAgentTotalTasks(panes)

	colGap := float32(9.75)
	if split {
		colGap = 8.125
	}
	ui.Column(c.Key("art-agents")).Grow(1).FillWidth().FillHeight().MinHeight(0).Padding(9.75, 9.75, 0, 9.75).Gap(colGap).Children(func() {
		ui.Row(c.Key("head")).FillWidth().Height(25.25).Shrink(0).AlignItems(ui.Center).Gap(6.5).Children(func() {
			ui.Text(c, i18n.T("outputs.subagents", "Subagents")).Grow(1).Shrink(1).MinWidth(0).Padding(0, 0, 0, 6.5).
				FontSize(textSm).LineHeight(lhSm).FontWeight(600).TextColor(p.Foreground).SingleLine().Ellipsis("…").TextAlign(ui.Start)
			if split {
				a.artAgentsAllToggle(c, p, s, showAll, total)
			}
		})
		if split {
			a.artAgentsPaneBar(c, p, s, panes, pickedID, showAll)
		}
		if a.artAgentsInspectorView(c, p, s, panes) {
			return
		}
		tabScope := ""
		if split && !showAll {
			tabScope = pickedID
		}
		a.artAgentsTabStrip(c, p, s, false, tabScope)
		if !split {
			var tasks []outTask
			if len(panes) == 1 {
				tasks = panes[0].tasks
			}
			if len(tasks) == 0 {
				outEmpty(c, p, i18n.T("outputs.noSubtasks", "No subtasks yet"))
				return
			}
			a.artAgentsFilterBar(c, p, s, tasks)
			filter := ""
			if s.agents.insp != nil {
				filter = s.agents.insp.filter
			}
			shown := artAgentFilterTasks(tasks, filter)
			ui.Scroll(c.Key("list")).Grow(1).FillWidth().MinHeight(0).Children(func() {
				ui.Column(c).FillWidth().Gap(3.25).Padding(0, 0, 9.75, 0).Children(func() {
					a.artAgentTaskRows(c, p, s, "", shown)
				})
			})
			return
		}

		if showAll {
			if total == 0 {
				outEmpty(c, p, i18n.T("outputs.noSubtasks", "No subtasks yet"))
				return
			}
			ui.Scroll(c.Key("list-all")).Grow(1).FillWidth().MinHeight(0).Children(func() {
				ui.Column(c).FillWidth().Gap(1.625).Padding(0, 0, 9.75, 0).Children(func() {
					for i := range panes {
						pane := panes[i]
						ui.Column(c.Key("sec:" + pane.id)).FillWidth().Gap(1.625).Children(func() {
							if i > 0 {
								ui.Box(c.Key("sep")).FillWidth().Height(1).Margin(6.5, 6.5, 3.25, 6.5).Background(p.Border.Alpha(.5))
							}
							a.artAgentsSectionHead(c, p, s, pane)
							if len(pane.tasks) == 0 {
								ui.Text(c.Key("empty"), i18n.T("outputs.noSubtasks", "No subtasks yet")).
									Padding(3.25, 8.125, 4.875, 8.125).FontSize(textXs).LineHeight(lhXs).
									TextColor(p.MutedForeground.Alpha(.7)).TextAlign(ui.Start)
								return
							}
							a.artAgentTaskRows(c, p, s, pane.id, pane.tasks)
						})
					}
				})
			})
			return
		}

		var cur *artAgentPane
		for i := range panes {
			if panes[i].id == pickedID {
				cur = &panes[i]
				break
			}
		}
		if cur == nil || len(cur.tasks) == 0 {
			outEmpty(c, p, i18n.T("outputs.noSubtasks", "No subtasks yet"))
			return
		}
		ui.Scroll(c.Key("list")).Grow(1).FillWidth().MinHeight(0).Children(func() {
			ui.Column(c.Key("pane:"+cur.id)).FillWidth().Gap(1.625).Padding(0, 0, 9.75, 0).Children(func() {
				a.artAgentTaskRows(c, p, s, cur.id, cur.tasks)
			})
		})
	})
}

// artAgentsAllToggle is the quiet monochrome header toggle for viewing
// all split panes' subagents grouped together.
func (a *App) artAgentsAllToggle(c *ui.Context, p *theme.Palette, s *artState, showAll bool, total int) {
	label := i18n.T("outputs.allPanes", "All")
	b := ui.ButtonBase(c.Key("agents-all")).Height(22).Shrink(0).Padding(0, 6.5).Gap(4).Radius(radiusSm).
		AlignItems(ui.Center).Label(label)
	fg := p.MutedForeground
	switch {
	case showAll:
		fg = p.Foreground
		b.Background(p.Foreground.Alpha(.09))
	case b.Hovered():
		fg = p.Foreground
		b.Background(p.Foreground.Alpha(.06))
	}
	b.Transition(colorFade(hoverDuration))
	fg = fadeColor(b, fgKey{}, fg, hoverDuration)
	w := 400
	if showAll {
		w = 500
	}
	b.Children(func() {
		ui.Text(c, label).FontSize(textXs).LineHeight(lhXs).FontWeight(w).TextColor(fg).SingleLine()
		if total > 0 {
			ui.Text(c, strconv.Itoa(total)).FontSize(11).LineHeight(lhXs).FontFeatures("tnum").
				TextColor(p.MutedForeground).SingleLine()
		}
	})
	if b.Clicked() {
		a.artAgentsBackToList(s)
		if showAll {
			if s.agents.focus != "" {
				s.agents.picked = s.agents.focus
			} else {
				s.agents.picked = ""
			}
			s.agents.manual = false
		} else {
			s.agents.picked = artAgentsAll
			s.agents.manual = true
		}
	}
}

// artAgentsPaneBar is the quiet monochrome segmented selector for the
// split panes open in the window.
func (a *App) artAgentsPaneBar(c *ui.Context, p *theme.Palette, s *artState, panes []artAgentPane, pickedID string, showAll bool) {
	dup := artAgentDupTitles(panes)
	buildPills := func(scrollable bool) {
		for i := range panes {
			pane := panes[i]
			active := !showAll && pane.id == pickedID
			label := artAgentPanePillLabel(pane, dup)
			b := ui.ButtonBase(c.Key("pane-pill:"+pane.id)).Height(24).Radius(radiusSm).Padding(0, 6.5).Gap(4.875).
				AlignItems(ui.Center).Label(artAgentPaneSectionLabel(pane))
			if scrollable {
				b.Shrink(0).MinWidth(76).MaxWidth(150)
			} else {
				b.Grow(1).Shrink(1).MinWidth(0)
			}
			szTitleTip(c, p, b, artAgentPaneTooltip(pane))
			fg := p.MutedForeground
			switch {
			case active:
				fg = p.Foreground
				if p.Dark {
					b.Background(p.Foreground.Alpha(.1))
				} else {
					b.Background(p.Background).Border(0.5, p.Border)
				}
			case b.Hovered():
				fg = p.Foreground
				b.Background(p.Foreground.Alpha(.045))
			}
			b.Transition(colorFade(hoverDuration))
			fg = fadeColor(b, fgKey{}, fg, hoverDuration)
			w := 400
			if active {
				w = 500
			}
			b.Children(func() {
				if pane.running > 0 {
					msgSpin(c, 10, fg)
				}
				ui.Text(c, label).Grow(1).Shrink(1).MinWidth(0).FontSize(textXs).LineHeight(lhXs).FontWeight(w).
					TextColor(fg).SingleLine().Ellipsis("…").TextAlign(ui.Start)
				if len(pane.tasks) > 0 {
					ui.Text(c, strconv.Itoa(len(pane.tasks))).Shrink(0).FontSize(11).LineHeight(lhXs).
						FontFeatures("tnum").TextColor(p.MutedForeground).SingleLine()
				}
			})
			if b.Clicked() {
				a.artAgentsBackToList(s)
				s.agents.picked = pane.id
				s.agents.manual = true
			}
		}
	}

	bar := ui.Row(c.Key("pane-bar")).FillWidth().Shrink(0).Radius(radiusMd).Background(p.Foreground.Alpha(.045)).Padding(2).Gap(2)
	if len(panes) <= 3 {
		bar.AlignItems(ui.Center).Children(func() { buildPills(false) })
		return
	}
	bar.Children(func() {
		ui.ScrollHorizontal(c.Key("pane-scroll")).Grow(1).MinWidth(0).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(2).Children(func() { buildPills(true) })
		})
	})
}

// artAgentsSectionHead is one split pane's quiet heading in the All view.
func (a *App) artAgentsSectionHead(c *ui.Context, p *theme.Palette, s *artState, pane artAgentPane) {
	label := artAgentPaneSectionLabel(pane)
	b := ui.ButtonBase(c.Key("sec-head")).FillWidth().Height(24).Padding(0, 6.5).Gap(4.875).Radius(radiusSm).
		AlignItems(ui.Center).Label(label)
	fg := p.MutedForeground
	if b.Hovered() {
		fg = p.Foreground
		b.Background(rowHover(p))
	}
	b.Transition(colorFade(hoverDuration))
	fg = fadeColor(b, fgKey{}, fg, hoverDuration)
	b.Children(func() {
		if pane.running > 0 {
			msgSpin(c, 10, fg)
		}
		ui.Text(c, label).Grow(1).Shrink(1).MinWidth(0).FontSize(textXs).LineHeight(lhXs).FontWeight(500).
			TextColor(fg).SingleLine().Ellipsis("…").TextAlign(ui.Start)
		ui.Text(c, strconv.Itoa(len(pane.tasks))).Shrink(0).FontSize(11).LineHeight(lhXs).
			FontFeatures("tnum").TextColor(p.MutedForeground).SingleLine()
	})
	if b.Clicked() {
		s.agents.picked = pane.id
		s.agents.manual = true
	}
}

func (a *App) artAgentTaskRows(c *ui.Context, p *theme.Palette, s *artState, paneID string, tasks []outTask) {
	head := false
	for i := range tasks {
		t := &tasks[i]
		if t.run && !head {
			// Only an Alma chat dispatches runs: a heading parts them from
			// its subagents.
			head = true
			ui.Text(c.Key("runs-head"), i18n.T("outputs.dispatched", "Dispatched runs")).Padding(9.75, 6.5, 3.25, 6.5).
				FontSize(textXs).LineHeight(lhXs).FontWeight(500).TextColor(p.MutedForeground).TextAlign(ui.Start)
		}
		a.artAgentRow(c.Key("t:"+t.id), p, s, paneID, t)
	}
}

// artAgentRow is one subagent card: state, task, kind, live step/prompt
// preview, elapsed timer when running, and Outputs on hover. Clicking
// opens it as a live tab inside the Subagents dock inspector.
func (a *App) artAgentRow(c *ui.Context, p *theme.Palette, s *artState, paneID string, t *outTask) {
	act := artAgentLiveActivity(t)
	clock := t.running && !t.at.IsZero() && t.at.Before(time.Now().Add(time.Minute)) && time.Since(t.at) < 6*time.Hour
	if clock {
		hdcTick(c, t.at)
	}
	row := ui.Row(c).FillWidth().MinHeight(38).AlignItems(ui.Center).Radius(radiusMd).
		Border(1, p.Border.Alpha(.35)).Background(p.Card.Alpha(.5))
	hot := row.Hovered()
	if hot {
		row.Background(rowHover(p)).Border(1, p.Border.Alpha(.75))
	}
	row.Transition(colorFade(hoverDuration))
	row.Children(func() {
		b := ui.ButtonBase(c.Key("open")).Grow(1).Shrink(1).MinWidth(0).Padding(6.5, 4.875, 6.5, 8.125).Gap(8.125).
			AlignItems(ui.Center).Label(t.title)
		if b.Clicked() {
			a.artAgentsInspect(s, paneID, t)
		}
		b.Children(func() {
			outTaskState(c, p, t, 13)
			fg := p.Foreground
			if !t.running {
				fg = p.Foreground.Alpha(.88)
			}
			ui.Column(c.Key("txt")).Grow(1).Shrink(1).MinWidth(0).Gap(1.5).Children(func() {
				ui.Row(c.Key("top")).FillWidth().MinWidth(0).AlignItems(ui.Center).Gap(6.5).Children(func() {
					ui.Text(c, t.title).Grow(1).Shrink(1).MinWidth(0).FontSize(textSm).LineHeight(lhSm).FontWeight(500).
						TextColor(fg).SingleLine().Ellipsis("…").TextAlign(ui.Start)
					if clock {
						ui.Text(c, hdcStopwatch(time.Since(t.at))).Shrink(0).FontSize(11).LineHeight(lhXs).
							FontFeatures("tnum").TextColor(p.MutedForeground).SingleLine()
					}
				})
				if t.kind != "" || act != "" {
					ui.Row(c.Key("sub")).FillWidth().MinWidth(0).AlignItems(ui.Center).Gap(4.875).Children(func() {
						if t.kind != "" {
							ui.Text(c, t.kind).Shrink(0).MaxWidth(120).FontSize(textXs).LineHeight(lhXs).
								TextColor(p.MutedForeground).SingleLine().Ellipsis("…")
						}
						if t.kind != "" && act != "" {
							ui.Text(c, "·").Shrink(0).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground.Alpha(.6)).SingleLine()
						}
						if act != "" {
							ui.Text(c, act).Grow(1).Shrink(1).MinWidth(0).FontSize(textXs).LineHeight(lhXs).
								TextColor(p.MutedForeground.Alpha(.85)).SingleLine().Ellipsis("…").TextAlign(ui.Start)
						}
					})
				}
			})
		})
		if t.output == nil {
			ui.Box(c.Key("pad")).Width(4.875).Shrink(0)
			return
		}
		o := ui.ButtonBase(c.Key("outputs")).Size(24, 24).Shrink(0).Margin(0, 4.875, 0, 0).Radius(radiusSm).
			AlignItems(ui.Center).Justify(ui.Center).Label(i18n.T("outputs.pick", "Show outputs of") + ": " + t.title)
		szTitleTip(c, p, o, i18n.T("outputs.files", "Outputs"))
		if o.Hovered() {
			o.Background(p.Foreground.Alpha(.06))
		}
		o.Opacity(0)
		if hot {
			o.Opacity(1)
		}
		o.Children(func() {
			ui.Icon(c, outIPanel).Size(12, 12).TextColor(p.MutedForeground)
		})
		if o.Clicked() {
			a.artAgentsShowOutputsFor(s, paneID, t.id)
		}
	})
}

// artAgentsShowOutputs moves the dock to Outputs, on subagent id's.
func (a *App) artAgentsShowOutputs(s *artState, id string) {
	a.artAgentsShowOutputsFor(s, "", id)
}

// artAgentsShowOutputsFor moves the dock to Outputs for subagent id in
// paneID ("" for the routed pane).
func (a *App) artAgentsShowOutputsFor(s *artState, paneID, id string) {
	s.outputs.task, s.outputs.taskPane, s.outputs.sel, s.outputs.pick = id, paneID, "", false
	a.artSetTab(artTabOutputs)
}
