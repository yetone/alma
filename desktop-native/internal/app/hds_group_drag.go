package app

import (
	"slices"
	"sort"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// Group membership belongs to the host. Manual order is a desktop display
// preference: a group may span workspaces, where tab.move is not defined.
func hdsOrderKey(host string) string { return "alma.herdr.groupOrder." + host }

func (a *App) hdsGroupOrders(host string) map[string][]string {
	s := &a.hds
	if s.groupOrder == nil {
		s.groupOrder = make(map[string]map[string][]string)
	}
	if v, ok := s.groupOrder[host]; ok {
		return v
	}
	var orders map[string][]string
	if !artPrefGet(hdsOrderKey(host), &orders) || orders == nil {
		orders = map[string][]string{}
	}
	s.groupOrder[host] = orders
	return orders
}

func (a *App) hdsOrderMembers(host, group string, members []hdsUnit) {
	if len(members) < 2 {
		return
	}
	order := a.hdsGroupOrders(host)[group]
	if len(order) == 0 {
		return
	}
	rank := make(map[string]int, len(order))
	for i, id := range order {
		rank[id] = i + 1
	}
	// Unranked tabs retain their relative order after the ordered ones.
	sort.SliceStable(members, func(i, j int) bool {
		x, y := rank[members[i].Lead.Tab.ID], rank[members[j].Lead.Tab.ID]
		return x != 0 && (y == 0 || x < y)
	})
}

type hdsGroupDrop struct {
	frame   uint64
	group   herdr.ThreadGroup
	members []hdsUnit
	allTabs []herdr.Tab // before the unread filter
	anchor  string      // empty for the header, which appends even when folded
	after   bool
}

func (a *App) hdsGroupTarget(c *ui.Context, el ui.Element, sel hdsSel, blk hdsListBlock, anchor string) *hdsGroupDrop {
	d := a.hds.split
	if !d.free() || d.tab == "" || anchor == d.tab || sel.Host == nil {
		return nil
	}
	_, y, over := el.PointerPosition()
	if !over {
		return nil
	}
	host, pane := hdcSplitParts(d.id)
	if host != sel.Host.ID {
		return nil
	}
	// Both a pane and an entire computer can disappear mid-drag.
	src := sel.State.Snapshot.FindPane(pane)
	if src == nil || src.TabID != d.tab || src.Parent != "" {
		return nil
	}
	// The tree places chats by their real working directories. A group
	// change cannot put a row between members of another folder.
	if tree := a.hds.tree.top; a.hdsTreeOn() && tree != nil && anchor != "" {
		if path := tree.Around(anchor); path != nil {
			if from := tree.Around(d.tab); from == nil || !slices.Equal(from, path) {
				return nil
			}
		}
	}
	d.groupDrop = hdsGroupDrop{frame: c.Frame(), group: *blk.Group, members: blk.Units, anchor: anchor, after: y >= el.Bounds().H/2}
	if a.hds.unreadOnly {
		d.groupDrop.allTabs = sel.State.Snapshot.Tabs
	}
	return &d.groupDrop
}

// Keep the slots of members hidden by a filter or shown in another section.
func (dst hdsGroupDrop) insert(order []string, groups map[string]herdr.ThreadGroup, tab string) []string {
	seen := map[string]bool{tab: true}
	ids := make([]string, 0, len(order)+len(dst.members)+1)
	add := func(id string) {
		if id != "" && !seen[id] && groups[id].ID == dst.group.ID {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	for _, id := range order {
		add(id)
	}
	// On the first filtered drop there may be no saved order yet.
	// Include the hidden members before resolving the insertion point.
	for _, t := range dst.allTabs {
		add(t.ID)
	}
	for _, u := range dst.members {
		add(u.Lead.Tab.ID)
	}
	at := len(ids)
	if dst.anchor != "" {
		at = slices.Index(ids, dst.anchor)
		if at < 0 {
			return nil
		}
		if dst.after {
			at++
		}
	}
	return slices.Insert(ids, at, tab)
}

func (a *App) hdsDropInGroup(d *hdsSplitDrag) {
	host, _ := hdcSplitParts(d.id)
	dst := d.groupDrop
	groups := a.hdsTabGroups(host)
	orders := a.hdsGroupOrders(host)
	next := dst.insert(orders[dst.group.ID], groups, d.tab)
	if next == nil {
		return
	}
	if groups[d.tab].ID != dst.group.ID {
		a.hdsSetTabGroup(host, d.tab, &dst.group)
	}
	orders[dst.group.ID] = next
	artPrefSet(hdsOrderKey(host), orders)
}
