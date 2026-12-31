package app

import (
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// The agents an Alma chat started (Claude Code, Codex …) file under that
// chat in the herdr list, as its Alma threads do in Alma's own sidebar
// (lead_nest.go): side by side with everything else, a chat that started
// many read as as many unrelated agents (Discord: 毛丁). A herdr lead's
// agents are nested by hdsConversations, and a Legion's by legion_nest.go.

// hdsAlmaLead is an Alma chat with agents of its own in the list.
type hdsAlmaLead struct {
	id   string // the chat
	n    int    // its agents on this computer
	tree *lgNestTree
}

// hdsAlmaLeads maps the tab of each agent an Alma chat started, on host, to
// that chat. A Legion's are left to it, and a deleted chat's go free.
func (a *App) hdsAlmaLeads(snap herdr.Snapshot, hostID string) map[string]*hdsAlmaLead {
	h := a.leadHub()
	if hostID == "" {
		hostID = herdr.LocalHostID
	}
	var refs []string
	for ref, s := range h.all {
		if !strings.HasPrefix(ref, "alma:") || !hdsHasPaneOn(s.Children, hostID) {
			continue
		}
		if _, legion := h.legionOps[ref]; !legion {
			refs = append(refs, ref)
		}
	}
	sort.Strings(refs)
	var out map[string]*hdsAlmaLead
	for _, ref := range refs {
		id := strings.TrimPrefix(ref, "alma:")
		if id == "" || a.lgThreadGone(id) {
			continue
		}
		s := h.all[ref]
		title := a.lgThreadTitle(id)
		if title == "" {
			title = s.Title
		}
		if title == "" {
			continue
		}
		ld := &hdsAlmaLead{id: id, tree: &lgNestTree{LeadRef: ref, FoldKey: id, LeadOpen: lgOpenForRef(ref, s.Open), Title: title, Agent: "alma"}}
		for _, cr := range s.Children {
			host, pane := hdsLeadPane(cr)
			if pane == "" || host != hostID {
				continue
			}
			p := snap.FindPane(pane)
			if p == nil || p.TabID == "" || out[p.TabID] != nil {
				continue
			}
			if out == nil {
				out = map[string]*hdsAlmaLead{}
			}
			out[p.TabID] = ld
			ld.n++
		}
	}
	return out
}

func hdsHasPaneOn(refs []string, hostID string) bool {
	for _, r := range refs {
		if h, p := hdsLeadPane(r); p != "" && h == hostID {
			return true
		}
	}
	return false
}

// hdsAlmaLeadFolded is whether an Alma chat's agents are folded: the same
// fold as its threads in Alma's sidebar, and the same setting before the
// person chose (leadFoldPath).
func (a *App) hdsAlmaLeadFolded(id string) bool {
	if f, ok := a.leadHub().nest.folded[id]; ok {
		return f
	}
	return truthy(a.settingAt(leadFoldPath))
}

// hdsLeadUnits gathers units by the chat that started them. A chat with a
// single agent has no row of its own: the row would only push that down.
func hdsLeadUnits(leads map[string]*hdsAlmaLead, units []hdsUnit) map[string][]hdsUnit {
	var by map[string][]hdsUnit
	for _, u := range units {
		if ld := leads[u.Lead.Tab.ID]; ld != nil && ld.n > 1 {
			if by == nil {
				by = map[string][]hdsUnit{}
			}
			by[ld.id] = append(by[ld.id], u)
		}
	}
	return by
}

// hdsRenderAlmaLeadBlock draws a chat's row, which speaks for all of its
// agents, and those of units under it. Folded, one that waits on you and
// the open one still show.
func (a *App) hdsRenderAlmaLeadBlock(c *ui.Context, p *theme.Palette, sel hdsSel, keyPrefix string, ld *hdsAlmaLead, all, units []hdsUnit, showProject bool, activeTab string, now int64, dim bool, trackRowAt bool) {
	s := &a.hds
	snap := sel.State.Snapshot
	hostID := ""
	if sel.Host != nil {
		hostID = sel.Host.ID
	}
	folded := a.hdsAlmaLeadFolded(ld.id)
	stays := func(i int) bool {
		for _, cv := range units[i].rows() {
			if hdsKidPinnedWhenParentFolded(cv, activeTab) {
				return true
			}
		}
		return false
	}
	key := keyPrefix + ":lead:" + ld.id
	ui.Column(c.Key(key)).Shrink(0).Radius(7).Transition(a.hdsGroupMotion()).Children(func() {
		head, toggled := a.hdsLegionAlmaCmdHeader(c, p, ld.tree, !folded, hdsGroupStatusWithLeads(all, a.hdsActiveHerdrLeads(hostID)), len(all))
		if toggled {
			n := &a.leadHub().nest
			if n.folded == nil {
				n.folded = map[string]bool{}
			}
			n.folded[ld.id] = !folded
			a.sbTouch() // Alma's sidebar folds with it
		}
		above := hdsLinkAbove(head)
		if sbFoldKept(c, key+"-body", !folded, above, a.hdsGroupMotion, len(units), func(i int) string { return units[i].Lead.RowID() }, stays, func(i int, first, last bool) {
			u := units[i]
			id := u.Lead.RowID()
			space := ""
			if w := snap.FindWorkspace(u.Lead.Tab.WorkspaceID); w != nil {
				space = w.Title()
			}
			el := ui.Column(c.Key("row:"+id)).Shrink(0).Padding(0, 0, 0, hdsKidIndent)
			if trackRowAt {
				if r := el.LayoutBounds(); r.H > 0 {
					s.rowAt[id] = r.Y
				}
			}
			reach := float32(0)
			if first {
				reach = above
			}
			if a.hdsCullUnit(el, key, sel, &u, activeTab) {
				return
			}
			el.Children(func() {
				hdsKidLink(c, p, reach, last)
				hdsUnitIn(c).Children(func() { a.hdsUnitRows(c, p, sel, u, space, showProject, activeTab, now, dim) })
			})
		}) {
			s.folding = true
		}
	})
}
