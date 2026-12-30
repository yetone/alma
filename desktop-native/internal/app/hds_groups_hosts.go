package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// A thread group over several computers (GitHub: alma-releases#1164). Each
// computer keeps the groups of its own tabs, so a group with chats on two
// computers is the same {id, name} kept by both. In All computers the Pinned
// section draws it as one group, its chats under their computer's name.

// hdsGroupsAnyHost keys the fold of a group drawn over several computers.
// No computer has this id.
const hdsGroupsAnyHost = "*"

// hdsHostUnits is one computer's units.
type hdsHostUnits struct {
	sel       hdsSel
	units     []hdsUnit
	activeTab string
}

func (u hdsHostUnits) host() string {
	if u.sel.Host == nil {
		return ""
	}
	return u.sel.Host.ID
}

// hdsSharedGroup is a group with units on more than one computer.
type hdsSharedGroup struct {
	Group herdr.ThreadGroup // named as on the first computer that has it
	Parts []hdsHostUnits
}

// hdsGroupPart is what a group's menu acts on, on one computer.
type hdsGroupPart struct {
	host string
	tabs []string
}

// hdsSplitShared takes the groups found on two or more computers out of
// parts, in the order they first show; rest keeps every computer's place.
func hdsSplitShared(parts []hdsHostUnits, groupsOf func(host string) map[string]herdr.ThreadGroup) (shared []hdsSharedGroup, rest []hdsHostUnits) {
	hosts := map[string]int{} // group id → how many computers show it
	for _, part := range parts {
		groups, seen := groupsOf(part.host()), map[string]bool{}
		for _, u := range part.units {
			if g := groups[u.Lead.Tab.ID]; g.ID != "" && !seen[g.ID] {
				seen[g.ID] = true
				hosts[g.ID]++
			}
		}
	}
	at := map[string]int{}
	for _, part := range parts {
		groups := groupsOf(part.host())
		left := part
		left.units = nil
		for _, u := range part.units {
			g := groups[u.Lead.Tab.ID]
			if hosts[g.ID] < 2 {
				left.units = append(left.units, u)
				continue
			}
			i, ok := at[g.ID]
			if !ok {
				i = len(shared)
				at[g.ID] = i
				shared = append(shared, hdsSharedGroup{Group: g})
			}
			sg := &shared[i]
			if n := len(sg.Parts); n == 0 || sg.Parts[n-1].host() != part.host() {
				sg.Parts = append(sg.Parts, hdsHostUnits{sel: part.sel, activeTab: part.activeTab})
			}
			last := &sg.Parts[len(sg.Parts)-1]
			last.units = append(last.units, u)
		}
		rest = append(rest, left)
	}
	return shared, rest
}

// hdsPartsStatus is hdsGroupStatus over several computers.
func (a *App) hdsPartsStatus(parts []hdsHostUnits) herdr.AgentStatus {
	var best herdr.AgentStatus
	for _, part := range parts {
		switch st := hdsGroupStatusWithLeads(part.units, a.hdsActiveHerdrLeads(part.host())); st {
		case herdr.StatusBlocked:
			return st
		case herdr.StatusWorking:
			best = st
		case herdr.StatusDone:
			if best == "" {
				best = st
			}
		}
	}
	return best
}

// hdsOtherGroup is a group a chat's own computer does not have yet.
type hdsOtherGroup struct {
	herdr.ThreadGroup
	host *herdr.Host
}

// hdsGroupsElsewhere is the groups only other computers have, offered while
// the sidebar lists every computer.
func (a *App) hdsGroupsElsewhere(sel hdsSel, host string) []hdsOtherGroup {
	if !a.hdsAllHostsOn(sel) {
		return nil
	}
	seen := map[string]bool{}
	for _, g := range a.hdsAllGroups(host) {
		seen[g.ID] = true
	}
	var out []hdsOtherGroup
	for i := range sel.Hosts.Hosts {
		h := &sel.Hosts.Hosts[i]
		if h.ID == host {
			continue
		}
		for _, g := range a.hdsAllGroups(h.ID) {
			if !seen[g.ID] {
				seen[g.ID] = true
				out = append(out, hdsOtherGroup{g, h})
			}
		}
	}
	return out
}

const hdsHostCaptionH = 20

func (a *App) hdsRenderSharedGroup(c *ui.Context, p *theme.Palette, keyPrefix string, sg hdsSharedGroup, now int64, dim bool) {
	s := &a.hds
	collapsed := a.hdsGroupCollapsed(hdsGroupsAnyHost, sg.Group.ID)
	parts := sg.Parts
	if collapsed { // only the open chat stays
		parts = nil
		for _, part := range sg.Parts {
			for _, u := range part.units {
				if hdsUnitHasActive(u, part.activeTab) {
					parts = append(parts, hdsHostUnits{sel: part.sel, units: []hdsUnit{u}, activeTab: part.activeTab})
				}
			}
		}
	}
	gKey := keyPrefix + ":grp:" + sg.Group.ID
	ui.Column(c.Key(gKey)).Shrink(0).Margin(0, 0, 2, 0).Transition(hdsItem()).Children(func() {
		head := a.hdsGroupHeader(c, p, gKey, sg.Group, sg.Parts, nil, false, collapsed)
		above := hdsGroupHeadReach(head)
		members := func() {
			for pi, part := range parts {
				// Rows are keyed by tab id, which two computers can share.
				ui.Column(c.Key("h:" + part.host())).Shrink(0).FillWidth().Children(func() {
					ui.Row(c.Key("host")).Shrink(0).Height(hdsHostCaptionH).Padding(0, 8, 0, hdsKidIndent+8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, hdsHostName(part.sel.Host)).FontSize(hdsSubFs()).TextColor(p.MutedForeground.Alpha(0.8)).
							MaxLines(1).Ellipsis("…").Shrink(1).MinWidth(0)
					})
					for i, u := range part.units {
						reach := float32(0)
						if i == 0 {
							reach = hdsHostCaptionH
							if pi == 0 {
								reach += above
							}
						}
						last := pi == len(parts)-1 && i == len(part.units)-1
						a.hdsGroupMember(c, p, part.sel, keyPrefix, u, reach, last, true, part.activeTab, now, dim, false)
					}
				})
			}
		}
		if collapsed {
			members()
		} else if hdsReveal(c, gKey+"-body", true, func(body ui.Element) { body.Children(members) }) {
			s.folding = true
		}
	})
}
