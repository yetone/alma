package app

// A new herdr chat that starts beside the ones on screen rather than in
// their place: from a workspace's menu (New chat on right) or with the
// new-chat pen dragged over a chat. Until its first message goes there is no
// pane in herdr to show, so its place in the split holds the new chat's page
// under an id of its own (hdsCreatingID); the pane takes that place once
// there is one. The route, the sidebar and the other chats stay as they are.

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// hdsBesideAt is where a new chat opens in the split: on side of anchor, a
// chat on screen, or with side "" in a column after all of anchor's group.
type hdsBesideAt struct{ anchor, side string }

// hdsFreshPane is a pane made beside the others that the snapshot has yet
// to list (hdsFresh), until when.
type hdsFreshPane struct {
	pane  herdr.Pane
	until time.Time
}

func (cr *hdsCreating) splitID() string { return hdcSplitID(cr.host, cr.id) }

// hdsBeside is the new chat whose place in the split is id, nil for a pane.
func (a *App) hdsBeside(id string) *hdsCreating { return a.hds.beside[id] }

// hdsPlaceBeside puts id, a new chat's or a pane's, at at.
func (a *App) hdsPlaceBeside(at hdsBesideAt, id string) {
	trees := a.hdcSplit().trees
	if at.side == "" {
		a.hdcSplitSet(cvSplitAppend(trees, at.anchor, id))
		return
	}
	a.hdcSplitSet(cvSplitInsert(trees, at.anchor, id, at.side))
}

// cvSplitAppend puts id in a column of its own after the whole group of
// anchor, however that group is split.
func cvSplitAppend(trees []*cvSplitBranch, anchor, id string) []*cvSplitBranch {
	if anchor == "" || id == "" || anchor == id {
		return trees
	}
	base := cvSplitRemove(trees, id)
	tree := cvSplitTreeOf(base, anchor)
	if tree == nil {
		return append(base, cvSplitPair("row", false, anchor, id))
	}
	if tree.axis == "row" {
		cvSplitWithChild(tree, len(tree.children), cvSplitNode{id: id})
		return base
	}
	out := make([]*cvSplitBranch, 0, len(base))
	for _, t := range base {
		if t != tree {
			out = append(out, t)
		}
	}
	return append(out, &cvSplitBranch{axis: "row", children: []cvSplitNode{{br: tree}, {id: id}}, ratios: []float64{0.5, 0.5}})
}

// hdcSplitRoomRight is whether one more column fits after the group on
// screen, each as wide as the split lets a chat be.
func (a *App) hdcSplitRoomRight(anchor string) bool {
	s := a.hdcSplit()
	tree := cvSplitTreeOf(s.trees, anchor)
	if tree == nil {
		return s.soloW <= 0 || s.soloW >= 2*cvSplitMinPane
	}
	n := 1
	if tree.axis == "row" {
		n = len(tree.children)
	}
	return tree.w >= float32(n+1)*cvSplitMinPane
}

// hdcSplitRename gives the place of a new chat to the pane it became, in
// the same column at the same width.
func (a *App) hdcSplitRename(was, id string) {
	s := a.hdcSplit()
	br, i := (*cvSplitBranch)(nil), -1
	if t := cvSplitTreeOf(s.trees, was); t != nil {
		br, i = cvSplitContainerOf(t, was)
	}
	if br == nil {
		return
	}
	br.children[i].id = id
	if sp := s.panes[was]; sp != nil {
		delete(s.panes, was)
		s.panes[id] = sp
	}
	a.hdcSplitSet(s.trees)
}

// hdcSplitStored is trees as kept across launches: without the new chats,
// which are gone with the window.
func hdcSplitStored(trees []*cvSplitBranch) []*cvSplitBranch {
	var news []string
	for _, t := range trees {
		for _, id := range cvSplitLeaves(cvSplitNode{br: t}, nil) {
			if _, pane := hdcSplitParts(id); strings.HasPrefix(pane, hdsCreatingPrefix) {
				news = append(news, id)
			}
		}
	}
	for _, id := range news {
		trees = cvSplitRemove(trees, id)
	}
	return trees
}

// hdsBesideSweep forgets the new chats taken out of the split. One whose
// message is on its way goes on, and shows in the sidebar.
func (a *App) hdsBesideSweep() {
	for id, cr := range a.hds.beside {
		if !cr.busy && cvSplitTreeOf(a.hdcSplit().trees, id) == nil {
			delete(a.hds.beside, id)
		}
	}
}

// hdsSeedBeside is hdsSeedFresh for a pane beside the routed one: several
// can be on their way at once.
func (a *App) hdsSeedBeside(host string, pane herdr.Pane) {
	s := &a.hds
	if s.besideFresh == nil {
		s.besideFresh = map[string]hdsFreshPane{}
	}
	s.besideFresh[hdcSplitID(host, pane.ID)] = hdsFreshPane{pane: pane, until: time.Now().Add(hdsFreshFor)}
	time.AfterFunc(hdsFreshFor, func() { a.update(func() {}) })
}

// hdsBesideLeaf is a new chat's place in the split: the row every chat
// beside the routed one has, naming where it starts, then its page.
func (a *App) hdsBesideLeaf(c *ui.Context, p *theme.Palette, id, cur string, cr *hdsCreating) {
	st, _ := a.hdsWatch(cr.host)
	sel := hdsSel{Reg: a.hds.reg, Hosts: a.hds.reg.State(), Store: st, State: st.State()}
	for i := range sel.Hosts.Hosts {
		if sel.Hosts.Hosts[i].ID == cr.host {
			sel.Host = &sel.Hosts.Hosts[i]
		}
	}
	title := i18n.T("herdr.newTab.title", "New chat")
	if ws := cr.ws.Title(); ws != "" {
		title = ws + " / " + title
	}
	a.hdcSplitFrame(c, p, id, cur, title, func() {
		if !cr.lazy {
			a.hdsCreatingPage(c, p, sel, cr)
			return
		}
		// What is under it reads the chat it is in from the selection.
		g := a.hdg()
		prev := g.over
		g.over = a.hdsLazyReady(sel, cr).sel
		defer func() { g.over = prev }()
		a.hdsLazyBody(c, p, sel, cr, cr.ps, g.over)
	})
}

// hdsBesideItem is a workspace's New chat on right, then a separator.
// Without the room, or beside a new chat that is not in herdr yet, it is
// greyed and says why.
func (a *App) hdsBesideItem(c *ui.Context, p *theme.Palette, sel hdsSel, m hdsCtxMenu, open bool) {
	if m.ws == nil || sel.Host == nil || sel.Store == nil {
		return
	}
	s := &a.hds
	anchor, why := a.hdcSplitAnchor(), ""
	switch {
	case anchor == "" && s.creating != nil && a.cvRoute() == herdr.PaneRoute(s.creating.host, s.creating.id):
		why = i18n.T("herdr.menu.newChatRightUnsent", "Send the new chat's first message first")
	case anchor == "":
		return // nothing to open beside
	case !a.hdcSplitRoomRight(anchor):
		why = i18n.T("herdr.menu.newChatRightNoRoom", "The window is too narrow for another chat")
	}
	fg := p.Foreground
	if why != "" {
		fg = p.MutedForeground.Alpha(0.6)
	}
	it := sbMenuItem(c, p, "new-right", cvsiColumns2, fg, i18n.T("herdr.menu.newChatRight", "New chat on right"), fg, nil)
	if why != "" {
		it.Disabled(true).Background(ui.Transparent)
		ui.Text(c.Key("new-right-why"), why).FillWidth().Padding(0, sbMenuItemPadX, 4.875, sbMenuItemPadX+sbMenuItemIcon+sbMenuItemGap).
			FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).TextAlign(ui.Start)
	} else if it.Clicked() && open {
		s.ctxMenu, s.ctxSubOpen = nil, ""
		a.hdncNewChatAt(sel, *m.ws, nil, &hdsBesideAt{anchor: anchor})
	}
	menuSeparator(c, p)
}

// hdsPenDrag makes the new-chat pen (b) drag a new chat in ws out over the
// chats, as a row drags its own (hdsSplitDragRow).
func (a *App) hdsPenDrag(c *ui.Context, b ui.Element, p *theme.Palette, sel hdsSel, ws herdr.Workspace) {
	s := &a.hds
	dx, dy, pressed := b.Dragged()
	d := s.split
	if !pressed {
		if d != nil && d.start != nil && !c.PointerHeld() {
			a.hdsSplitEnd()
		}
		return
	}
	if d == nil || d.start == nil {
		agent := ""
		if kind, ok := a.hdsDefaultAgent(); ok {
			agent = string(kind)
		}
		d = &hdsSplitDrag{agent: agent, title: hdsWsTitle(sel.State.Snapshot, sel.Host, &ws)}
		d.start = func(at hdsBesideAt) { a.hdncNewChatAt(a.hdsSelected(), ws, nil, &at) }
		s.split = d
	}
	d.follow(c, b, p, dx, dy)
}
