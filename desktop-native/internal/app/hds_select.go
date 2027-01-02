package app

// Select Mode for agents' chats, as Alma's own chats have: a bot or a Lead
// that went the wrong way leaves a handful of agents behind, and stopping
// and deleting them one by one takes a menu and a dialog each (X:
// @s4588054013171). A row's menu, or a ⌘-click, starts it; a click then
// ticks a row, a Shift-click the rows between, and the bar over the foot
// stops, archives or deletes what is ticked.

import (
	"context"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// hdsPickKey is a chat ticked: its computer and pane.
type hdsPickKey struct{ host, pane string }

type hdsPickState struct {
	on     bool
	at     map[hdsPickKey]bool
	anchor hdsPickKey // where a Shift-click's span starts
	busy   bool       // Stop is on its way
	// bar: the strip over the foot is drawn, or was until left.
	bar  bool
	left time.Time
}

// hdsPicked is one ticked chat with what acts on it.
type hdsPicked struct {
	sel  hdsSel
	pane herdr.Pane
}

// hdsPickStopAtOnce is how many agents are stopped side by side: each takes
// a few looks at its screen (StopTurn).
const hdsPickStopAtOnce = 4

func (a *App) hdsPickEnter(k hdsPickKey) {
	if k.host == "" || k.pane == "" {
		return
	}
	if a.selectMode {
		a.sbLeaveSelect() // Alma's own chats are picked apart from agents
	}
	a.hds.pick = hdsPickState{on: true, at: map[hdsPickKey]bool{k: true}, anchor: k}
}

func (a *App) hdsPickLeave() { a.hds.pick = hdsPickState{} }

// hdsPickClick is a click on k's row: whether Select Mode took it.
func (a *App) hdsPickClick(row ui.Element, k hdsPickKey) bool {
	s := &a.hds.pick
	mods := row.ClickModifiers()
	if !s.on {
		if mods&ui.Cmd == 0 || k.pane == "" {
			return false
		}
		a.hdsPickEnter(k)
		return true
	}
	if k.pane == "" {
		return true
	}
	from := s.anchor
	s.anchor = k
	if mods&ui.Shift != 0 {
		if span := hdsPickSpan(a.hdsPickRows(), from, k); len(span) > 0 {
			for _, r := range span {
				s.at[r] = true
			}
			return true
		}
	}
	if s.at[k] {
		delete(s.at, k)
	} else {
		s.at[k] = true
	}
	return true
}

// hdsPickRows is the list's chats from top to bottom, those out of sight
// included (ux3_jump.go), each once.
func (a *App) hdsPickRows() []hdsPickKey {
	var out []hdsPickKey
	seen := map[hdsPickKey]bool{}
	for _, t := range a.ux3Side().ux3.steps {
		k := hdsPickKey{t.Host, t.Pane}
		if t.Pane == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, k)
	}
	return out
}

// hdsPickSpan is rows from one to the other, whichever comes first.
func hdsPickSpan(rows []hdsPickKey, from, to hdsPickKey) []hdsPickKey {
	i, j := -1, -1
	for n, r := range rows {
		if r == from {
			i = n
		}
		if r == to {
			j = n
		}
	}
	if i < 0 || j < 0 {
		return nil
	}
	return rows[min(i, j) : max(i, j)+1]
}

// hdsPickedNow is what is ticked and still there. A chat that closed by
// itself loses its tick; one on a computer out of reach keeps it.
func (a *App) hdsPickedNow() []hdsPicked {
	s := &a.hds.pick
	if !s.on || len(s.at) == 0 {
		return nil
	}
	base := a.hdsSelected()
	sels := map[string]hdsSel{}
	var out []hdsPicked
	add := func(k hdsPickKey) {
		sel, ok := sels[k.host]
		if !ok {
			sel = a.hdsOnHost(base, k.host)
			sels[k.host] = sel
		}
		if sel.Host == nil || sel.Host.ID != k.host || sel.Store == nil {
			return
		}
		if pn := sel.State.Snapshot.FindPane(k.pane); pn != nil {
			out = append(out, hdsPicked{sel, *pn})
		} else if sel.State.Live {
			delete(s.at, k)
		}
	}
	// In the list's order, then any the list has folded away since.
	done := map[hdsPickKey]bool{}
	for _, k := range a.hdsPickRows() {
		if s.at[k] {
			done[k] = true
			add(k)
		}
	}
	for k := range s.at {
		if !done[k] {
			add(k)
		}
	}
	return out
}

// hdsPickRuns: pn is in the middle of something to stop. An idle agent gets
// no Esc: on some it opens a menu or clears what was typed.
func hdsPickRuns(pn herdr.Pane) bool {
	return pn.Agent != "" && !pn.Sleeping && (pn.AgentStatus == herdr.StatusWorking || pn.AgentStatus == herdr.StatusBlocked)
}

// hdsPickBar is the bar over the sidebar's foot while chats are ticked.
func (a *App) hdsPickBar(c *ui.Context, p *theme.Palette) {
	a = a.rcRoot()
	s := &a.hds.pick
	// Nothing at all in the sidebar outside Select Mode: a closed fold is
	// still a child of its column.
	switch now := time.Now(); {
	case s.on:
		s.bar, s.left = true, time.Time{}
	case !s.bar:
		return
	case s.left.IsZero():
		s.left = now
	case now.Sub(s.left) > time.Second:
		s.bar = false
		return
	}
	a.msgCollapse(c, "hds-pick", s.on, func() {
		picked := a.hdsPickedNow()
		var runs, archive []hdsPicked
		canDelete := false
		for _, k := range picked {
			if hdsPickRuns(k.pane) {
				runs = append(runs, k)
			}
			if k.sel.State.CanArchive {
				canDelete = true
				if a.hdsArchivable(k.sel, k.pane.TabID) == k.pane.ID {
					archive = append(archive, k)
				}
			}
		}
		ui.Column(c.Key("bar")).FillWidth().Shrink(0).Padding(6.5, 9.75).Gap(6.5).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
			ui.Row(c.Key("top")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c.Key("n"), i18n.T("sidebar.gtd.selected", "{{count}} selected", "count", len(s.at))).
					FontSize(textXs).LineHeight(lhXs).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
				rows := a.hdsPickRows()
				all := len(rows) > 0
				for _, k := range rows {
					all = all && s.at[k]
				}
				label := i18n.T("sidebar.gtd.selectAll", "Select All")
				if all {
					label = i18n.T("sidebar.gtd.deselectAll", "Deselect All")
				}
				b := ui.ButtonBase(c.Key("all")).Shrink(0).Label(label)
				if touchMode() {
					b.MinHeight(sbTouchButton).MinWidth(sbTouchButton).AlignItems(ui.Center).Justify(ui.Center)
				}
				fg := p.MutedForeground
				if b.Hovered() {
					fg = p.Foreground
				}
				fg = fadeColor(b, fgKey{}, fg, 150*time.Millisecond)
				b.Children(func() {
					ui.Text(c, label).FontSize(textXs).LineHeight(lhXs).TextColor(fg).NoWrap()
				})
				if b.Clicked() {
					s.at = map[hdsPickKey]bool{}
					if !all {
						for _, k := range rows {
							s.at[k] = true
						}
					}
				}
				ui.Spacer(c)
				x := ghostIcon{w: sbTouchTarget(22), radius: radiusSm, icon: 14, fg: p.MutedForeground}.build(c, p, sbIX, i18n.T("common.cancel", "Cancel"))
				if x.Clicked() && s.on {
					a.hdsPickLeave()
				}
			})
			ui.Row(c.Key("acts")).FillWidth().Gap(6).Children(func() {
				btn := func(key string, v btnVariant, label string, off bool) bool {
					b := mgBtn(c.Key(key), p, btnOpt{V: v, Sm: true, Label: label, Disabled: off})
					b.Grow(1).Basis(0).MinWidth(0)
					if touchMode() {
						b.MinHeight(sbTouchButton).PaddingX(2)
					}
					return b.Clicked() && !off && s.on
				}
				if btn("stop", btnOutline, i18n.T("common.stop", "Stop"), len(runs) == 0 || s.busy) {
					a.hdsPickStop(runs)
				}
				if btn("archive", btnOutline, i18n.T("herdr.menu.archive", "Archive"), len(archive) == 0) {
					a.hdsPickArchive(archive)
				}
				if btn("delete", btnOutline, i18n.T("common.delete", "Delete"), !canDelete) {
					a.hdsAsk(&hdsPending{kind: "deletePicked", picked: picked})
				}
			})
		})
	})
}

// hdsPickTick is a row's box in Select Mode, in its mark's place.
func hdsPickTick(c *ui.Context, p *theme.Palette, on, twoLine bool) ui.Element {
	ic, fg := sbISquare, p.MutedForeground
	if on {
		ic, fg = luSquareCheckBig, p.Primary
	}
	m := mcIconSwap(c, "pick", ic, 14, fg, 0, 0, 0)
	if twoLine {
		m.Margin(qq2006Num(4.5, 8), 0, 0, 0)
	}
	return m
}

// hdsPickStop stops the turns of ones, and the squad behind a Lead with it
// as its own Stop does. The ticks stay: what was stopped is often deleted
// next.
func (a *App) hdsPickStop(ones []hdsPicked) {
	a.hds.pick.busy = true
	a.uxCommitHaptic()
	type job struct {
		b     *herdr.ChatBackend
		pane  string
		squad func(bool)
	}
	jobs := make([]job, 0, len(ones))
	for _, k := range ones {
		b := a.hdg().chatOf(k.sel.Store.Backend)
		if b == nil {
			continue
		}
		if a.hds.reg != nil {
			a.hds.reg.Activity(k.sel.Host.ID).Stopped(k.pane.ID) // read, not news
		}
		cs := &hdcSel{HostID: k.sel.Host.ID, Remote: k.sel.Host.Remote}
		cs.Pane.ID = k.pane.ID
		jobs = append(jobs, job{b, k.pane.ID, a.lgStopWithLead(cs)})
	}
	go func() {
		var (
			wg      sync.WaitGroup
			mu      sync.Mutex
			stopped int
			first   error
		)
		slots := make(chan struct{}, hdsPickStopAtOnce)
		for _, j := range jobs {
			wg.Add(1)
			slots <- struct{}{}
			go func() {
				defer wg.Done()
				defer func() { <-slots }()
				ctx, cancel := context.WithTimeout(a.ctxOrBg(), 10*time.Second)
				defer cancel()
				err := j.b.StopTurn(ctx, j.pane)
				mu.Lock()
				if err == nil {
					stopped++
				} else if first == nil {
					first = err
				}
				mu.Unlock()
				j.squad(err == nil)
			}()
		}
		wg.Wait()
		a.update(func() {
			a.hds.pick.busy = false
			if first != nil {
				headline, _ := uxSplitError(first.Error())
				a.showToast(i18n.T("herdr.stop.failed", "Couldn't stop it: {{error}}", "error", headline))
				return
			}
			if stopped > 1 { // one shows on its row
				a.pushToast(toastSuccess, i18n.T("herdr.stop.doneCount", "Stopped {{count}} agents", "count", stopped), "")
			}
		})
	}()
}

// hdsPickArchive archives ones, each computer's together, and leaves.
func (a *App) hdsPickArchive(ones []hdsPicked) {
	a.uxCommitHaptic()
	var hosts []string
	by := map[string][]string{}
	sels := map[string]hdsSel{}
	for _, k := range ones {
		id := k.sel.Host.ID
		if by[id] == nil {
			hosts = append(hosts, id)
		}
		by[id], sels[id] = append(by[id], k.pane.ID), k.sel
	}
	a.hdsPickLeave()
	for _, id := range hosts {
		a.hdsArchiveAllDone(sels[id], by[id]) // hds_done.go
	}
}

// hdsDeletePickedDialog asks before the ticked chats go.
func (a *App) hdsDeletePickedDialog(c *ui.Context, p *theme.Palette, pd hdsPending, open bool) {
	s := &a.hds
	n := len(pd.picked)
	title := i18n.T("herdr.delete.titleMany", "Delete {{count}} chats?", "count", n)
	desc := i18n.T("herdr.delete.descriptionMany", "The agents quit and the chats leave Alma, its archive and past sessions included.")
	if n == 1 {
		name := herdr.PaneAgentName(pd.picked[0].pane)
		if t := pd.picked[0].sel.State.Snapshot.FindTab(pd.picked[0].pane.TabID); t != nil {
			name = herdr.TabDisplayName(*t)
		}
		title = i18n.T("herdr.delete.title", "Delete {{name}}?", "name", name)
		desc = i18n.T("herdr.delete.description", "The agent quits and the chat leaves Alma, its archive and past sessions included.")
	}
	cancel := func() { s.pending = nil }
	g3AlertDialog(c, p, "hds-delete-picked", &s.pickPres, open, cancel, title, desc, func() {
		if g3AlertButton(c.Key("cancel"), p, false, i18n.T("common.cancel", "Cancel")).Clicked() && open {
			cancel()
		}
		if g3AlertButton(c.Key("ok"), p, true, i18n.T("herdr.delete.action", "Delete")).Clicked() && open {
			ones := pd.picked
			s.pending = nil
			a.hdsPickLeave()
			a.hdsDeletePanes(ones, false)
		}
	})
}
