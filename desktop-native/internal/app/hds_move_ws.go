package app

// A chat moved to another workspace: its row dragged onto the workspace's
// card or chip, or picked in the row's menu, Move to ›. Only where the
// sidebar lists it changes; the agent goes on in the folder it is in, and
// the chats on screen stay.

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// onto is the workspace the dragged row would move to if let go now.
func (d *hdsSplitDrag) onto(c *ui.Context) *herdr.Workspace {
	if d == nil || !d.moved || d.overAt != c.Frame() {
		return nil
	}
	return d.over
}

// hdsMoveTargets is the workspaces t can go to, in the cards' order.
func (a *App) hdsMoveTargets(sel hdsSel, t herdr.Tab) []*herdr.Workspace {
	if sel.Store == nil {
		return nil
	}
	var out []*herdr.Workspace
	for _, w := range a.hdsWsSpacesOf(sel) {
		if w != nil && herdr.CanMoveTabTo(sel.State, t, *w) {
			out = append(out, w)
		}
	}
	return out
}

// hdsMoveOver is whether a row dragged now would move to ws, whose card or
// chip b is. Built before the rows, it tells the drag so.
func (a *App) hdsMoveOver(c *ui.Context, b ui.Element, sel hdsSel, ws *herdr.Workspace) bool {
	d := a.hds.split
	if d == nil || !d.moved || ws == nil || sel.Host == nil || sel.Store == nil {
		return false
	}
	if host, _ := hdcSplitParts(d.id); host != sel.Host.ID {
		return false
	}
	x, y, _ := b.PointerPosition()
	r := b.Bounds()
	if x < 0 || y < 0 || x > r.W || y > r.H || !a.hdsMoveSeen(r.Y+y) || !herdr.CanMoveTabTo(sel.State, d.tab, *ws) {
		return false
	}
	w := *ws
	d.over, d.overAt, d.store = &w, c.Frame(), sel.Store
	return true
}

// hdsMoveSeen is whether the list shows at y: the cards scroll with it, and
// go on under the header.
func (a *App) hdsMoveSeen(y float32) bool { return y >= a.hds.navTop }

// hdsMoveTabTo moves t to ws.
func (a *App) hdsMoveTabTo(st *herdr.Store, t herdr.Tab, ws herdr.Workspace) {
	if st == nil {
		return
	}
	go func() {
		if err := st.MoveTabTo(a.ctx, t, ws); err != nil {
			a.hdsFail("herdr.menu.moveFailed", "Couldn't move it: {{error}}", err)
		}
	}()
}

// hdsMoveSubmenu is Move to ›: the workspaces t can go to.
func (a *App) hdsMoveSubmenu(c *ui.Context, p *theme.Palette, sel hdsSel, t herdr.Tab, x, y float32, open bool) ui.Element {
	s := &a.hds
	sub := ctxMenuPanel(c, "hds-ctx-sub-move", p, 196).Absolute().Left(x).Top(y).Label(i18n.T("herdr.menu.moveToWorkspace", "Move to"))
	sub.Children(func() {
		for _, w := range a.hdsMoveTargets(sel, t) {
			if sbMenuItemSingleLine(c, p, "mv-"+w.ID, cmpFolderOpen, p.MutedForeground, w.Label, p.Foreground, nil).Clicked() && open {
				s.ctxMenu, s.ctxSubOpen = nil, ""
				a.hdsMoveTabTo(sel.Store, t, *w)
			}
		}
	})
	return sub
}
