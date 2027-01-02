package app

// A herdr chat's agent terminal, in the dock. The pane's own screen (the
// agent's TUI, as herdr shows it) is the first session of the dock's
// Terminal tab, ahead of the shells opened there: the chat page used to
// have a Chat | Terminal switch of its own in its header, a second way to
// a terminal beside the dock's. The dock's fill button (artifacts_dock.go)
// gives it the whole content area, as the switch's Terminal did.
//
// A pane that does not open as a chat shows its screen in the main area
// still, and its dock has only the shells.

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

// artTermAgentID is the agent's session in artTermState.active.
const artTermAgentID = "\x00agent"

// artHdAgentTerm is the selected herdr pane's screen and the agent's name
// when the dock is that pane's, the pane opens as a chat, and its terminal
// is not already shown in the main pane; nil else.
func (a *App) artHdAgentTerm(s *artState) (*hdtPane, string) {
	if !s.hd {
		return nil, ""
	}
	// The selected pane's, bound or not: its screen needs no workspace.
	sel := a.hdcSelection()
	if sel == nil || sel.Backend == nil || sel.Pane.Cwd == "" || sel.Pane.Sleeping {
		return nil, ""
	}
	// herdr forgets the session for a moment while a restart has the agent
	// quit: the chat, and so this, stays through it.
	if !sel.Pane.OpensAsChat() && !a.hdcRestartOf(sel).Running() {
		return nil, ""
	}
	// Yield the dock's duplicate agent session while the main pane shows it,
	// so the same PTY screen is never rendered in two places at once.
	if a.hdcMainShowsScreen(sel) {
		return nil, ""
	}
	return a.hdtPaneOf(sel), sel.Pane.AgentName()
}

// artHdAgentPick settles which session is active once the sessions are
// loaded: the agent when it was asked for, or when there is no shell.
func (a *App) artHdAgentPick(s *artState, agent *hdtPane) {
	st := &s.term
	if agent == nil {
		if st.active == artTermAgentID {
			st.active = ""
		}
		return
	}
	if !a.artReady() {
		// No workspace for this pane: the shells listed are another's.
		st.active = artTermAgentID
		return
	}
	if st.loading || st.threadID != s.threadID {
		return
	}
	switch {
	case st.agentWant:
		st.agentWant = false
		st.active, st.focusReq = artTermAgentID, true
	case st.active == "" && len(st.sessions) == 0:
		st.active = artTermAgentID
	}
}

// artHdAgentTab is the agent's session tab: its name, and no close button
// (the agent is herdr's pane, not a shell of the dock's).
func (a *App) artHdAgentTab(c *ui.Context, p *theme.Palette, s *artState, agent *hdtPane, name string) {
	st := &s.term
	active := st.active == artTermAgentID
	b := ui.ButtonBase(c).Height(19.5).MaxWidth(120).Shrink(0).Padding(3.25, 6.5).Gap(3.25).AlignItems(ui.Center).
		Radius(radiusMd).Label(name)
	fg := p.MutedForeground
	switch {
	case active:
		b.Background(p.Background)
		fg = p.Foreground
	case b.Hovered():
		b.Background(rowHover(p))
		fg = p.Foreground
	}
	b.Transition(colorFade(hoverDuration))
	if b.Clicked() {
		st.active, st.focusReq = artTermAgentID, true
	}
	b.Children(func() {
		ui.Icon(c, hdciSquareTerminal).Size(9.75, 9.75).TextColor(fg).Shrink(0)
		ui.Text(c, name).FontSize(textXs).LineHeight(lhXs).TextColor(fg).SingleLine().Shrink(1).MinWidth(0).
			Margin(artTermTextNudge, 0, 0, 0)
	})
}

// artHdAgentScreen is the agent's screen in the Terminal tab's area.
func (a *App) artHdAgentScreen(c *ui.Context, p *theme.Palette, s *artState, agent *hdtPane) {
	// The prompt dialog owns this pane's grid and keyboard while it is
	// visible. Leave the dock's selected tab intact for when it closes.
	ps := a.hdcSt().panes[agent.HostID+":"+agent.ID]
	if ps != nil && (ps.prompt.screenPres.was || ps.prompt.screenPres.leaving) && !a.bpFocusActive() {
		return
	}
	st := &s.term
	if st.focusReq {
		st.focusReq = false
		a.hdtScreenFor(agent).focusReq = true
	}
	ui.Column(c.Key("art-term-agent")).Grow(1).FillWidth().MinWidth(0).MinHeight(0).Children(func() {
		a.hdtScreenIn(c.Key("hdc-screen-"+agent.ID), p, agent, true)
	})
}

// hdcShowAgentTerm opens the agent's terminal: the dock's Terminal tab on
// the agent, beside the chat. It is only invoked when the user explicitly
// clicks "Show terminal" in the chat (a command's bubble, a failed restart,
// or an unavailable chat) — sending a message or slash command never opens
// it automatically. It never fills the window: fill is the person's saved
// choice, and filling here saved it for every chat after, so a Herdr chat
// opened on its terminal with the conversation and header hidden and the
// floating composer over the agent's screen (Discord: sukkk). false when the
// pane has no dock (no folder).
func (a *App) hdcShowAgentTerm() bool {
	s := a.artS()
	if !s.hd || a.artOwner() == "" {
		return false
	}
	if sel := a.hdcSelection(); sel != nil && sel.Pane.Sleeping {
		return false
	}
	a.artSetTab(artTabTerminal)
	a.artSetOpen(true)
	s.term.agentWant = true // artHdAgentPick, once the sessions are in
	s.term.active, s.term.focusReq = artTermAgentID, true
	return true
}

// artHdUnbound is the content of a herdr chat's dock whose folder has no
// workspace, yet or at all (gone, or a computer out of reach): Outputs and
// the agent's terminal need none. false for the other tabs.
func (a *App) artHdUnbound(c *ui.Context, p *theme.Palette, s *artState) bool {
	if !s.hd {
		return false
	}
	switch s.tab {
	case artTabOutputs, artTabAgents:
	case artTabTerminal:
		if agent, _ := a.artHdAgentTerm(s); agent == nil {
			return false
		}
	default:
		return false
	}
	ui.Column(c.Key("art-hd-unbound")).Grow(1).FillWidth().Shrink(1).MinHeight(0).MinWidth(0).Clip().Children(func() {
		switch s.tab {
		case artTabOutputs:
			a.artOutputsTab(c, p, s)
			return
		case artTabAgents:
			a.artAgentsTab(c, p, s)
			return
		}
		a.artTerminalTab(c, p, s, true)
	})
	return true
}

// hdcFillFrame stands for the herdr chat the filled dock covers: it stays
// the pane open (read as it moves, its chat kept in step for the dock's
// Outputs and Changes), as it is while drawn.
func (a *App) hdcFillFrame() {
	if !a.artHdMode() {
		return
	}
	a.hdsFollowRoute() // hds_page.go: a chat picked in the sidebar
	sel := a.hdcSelection()
	if sel == nil || sel.Backend == nil {
		return
	}
	a.hdcSync(sel)
	a.hdcSeen(sel)
}
