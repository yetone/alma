package app

// Tabbed inline Subagent Inspector inside the right-hand Subagents dock:
// inspect one or more subagents side-by-side without a blocking modal,
// switch between open subagent tabs, filter by Running/Done, view live
// tool-call timelines, jump to Outputs, or pop out to the full dialog.

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const artAgentInspMaxTabs = 8

type artAgentInspTab struct {
	id       string
	paneID   string
	title    string
	kind     string
	running  bool
	failed   bool
	at       time.Time
	prompt   string
	result   string
	hdPane   *hdcPaneSt
	hdTool   *herdr.ToolCall
	open     func()
	hasOut   bool
	phase    string // loading | ready | missing | outdated | failed
	message  string
	typ      string
	finished bool
	items    []herdr.ChatItem
}

type artAgentInspector struct {
	tabs   []*artAgentInspTab
	active string // id of the currently inspected tab; "" shows the list
	filter string // "" | "running" | "done"
}

func (s *artState) agentInsp() *artAgentInspector {
	if s.agents.insp == nil {
		s.agents.insp = &artAgentInspector{}
	}
	return s.agents.insp
}

func (a *App) artAgentsInspect(s *artState, paneID string, t *outTask) {
	if s == nil || t == nil || t.id == "" {
		return
	}
	if t.run {
		if t.open != nil {
			t.open()
		}
		return
	}
	// Always keep the Alma chat scrolled to the subagent call when inspecting.
	if t.hdPane == nil && t.open != nil {
		t.open()
	}
	insp := s.agentInsp()
	for _, tab := range insp.tabs {
		if tab.id == t.id {
			artAgentSyncTabFromTask(tab, paneID, t)
			insp.active = tab.id
			return
		}
	}
	tab := &artAgentInspTab{
		id:    t.id,
		phase: "loading",
	}
	artAgentSyncTabFromTask(tab, paneID, t)
	if len(insp.tabs) >= artAgentInspMaxTabs {
		insp.tabs = insp.tabs[1:]
	}
	insp.tabs = append(insp.tabs, tab)
	insp.active = tab.id
}

func artAgentSyncTabFromTask(tab *artAgentInspTab, paneID string, t *outTask) {
	tab.paneID = paneID
	tab.title = t.title
	tab.kind = t.kind
	tab.running = t.running
	tab.failed = t.failed
	tab.at = t.at
	if t.prompt != "" {
		tab.prompt = t.prompt
	}
	if t.result != "" {
		tab.result = t.result
	}
	tab.hdPane = t.hdPane
	tab.hdTool = t.hdTool
	tab.open = t.open
	tab.hasOut = t.output != nil
}

func (a *App) artAgentsCloseTab(s *artState, id string) {
	if s == nil || s.agents.insp == nil {
		return
	}
	insp := s.agents.insp
	idx := -1
	for i, tab := range insp.tabs {
		if tab.id == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	tab := insp.tabs[idx]
	if tab.hdPane != nil {
		tab.hdPane.stopEffect("dock-sub-insp:" + tab.id)
	}
	insp.tabs = append(insp.tabs[:idx], insp.tabs[idx+1:]...)
	if insp.active == id {
		switch {
		case len(insp.tabs) == 0:
			insp.active = ""
		case idx < len(insp.tabs):
			insp.active = insp.tabs[idx].id
		default:
			insp.active = insp.tabs[len(insp.tabs)-1].id
		}
	}
}

func (a *App) artAgentsBackToList(s *artState) {
	if s == nil || s.agents.insp == nil {
		return
	}
	s.agents.insp.active = ""
}

func artAgentFindTaskInPanes(panes []artAgentPane, id string) (string, *outTask) {
	for i := range panes {
		for j := range panes[i].tasks {
			if panes[i].tasks[j].id == id {
				return panes[i].id, &panes[i].tasks[j]
			}
		}
	}
	return "", nil
}

func artAgentLiveActivity(t *outTask) string {
	if t == nil {
		return ""
	}
	if t.running && t.hdPane != nil && t.hdTool != nil {
		if act := strings.TrimSpace(t.hdPane.subAct[t.hdTool.ID]); act != "" {
			return act
		}
	}
	if t.prompt != "" {
		for _, line := range strings.Split(t.prompt, "\n") {
			if line = strings.TrimSpace(line); line != "" {
				return line
			}
		}
	}
	return ""
}

func artAgentFilterTasks(tasks []outTask, filter string) []outTask {
	if filter == "" {
		return tasks
	}
	out := make([]outTask, 0, len(tasks))
	for i := range tasks {
		switch filter {
		case "running":
			if tasks[i].running {
				out = append(out, tasks[i])
			}
		case "done":
			if !tasks[i].running {
				out = append(out, tasks[i])
			}
		}
	}
	return out
}

// artAgentsFilterBar renders quiet Running / Done toggle pills when a list
// has both active and finished subagents. Clicking the active pill clears
// the filter (never uses the "All" label in single-pane mode).
func (a *App) artAgentsFilterBar(c *ui.Context, p *theme.Palette, s *artState, tasks []outTask) {
	running := artAgentRunningCount(tasks)
	done := len(tasks) - running
	if running == 0 || done == 0 {
		if s.agents.insp != nil && s.agents.insp.filter != "" {
			s.agents.insp.filter = ""
		}
		return
	}
	ui.Row(c.Key("agents-filter")).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(4.875).Padding(0, 3.25).Children(func() {
		a.artAgentFilterPill(c.Key("f-run"), p, s, "running", i18n.T("herdr.subagent.working", "Working"), running, true)
		a.artAgentFilterPill(c.Key("f-done"), p, s, "done", i18n.T("herdr.subagent.done", "Done"), done, false)
	})
}

func (a *App) artAgentFilterPill(c *ui.Context, p *theme.Palette, s *artState, value, label string, count int, spinning bool) {
	active := s.agents.insp != nil && s.agents.insp.filter == value
	b := ui.ButtonBase(c).Height(22).Shrink(0).Padding(0, 7.5).Gap(4.5).Radius(radiusSm).
		AlignItems(ui.Center).Label(label)
	fg := p.MutedForeground
	switch {
	case active:
		fg = p.Foreground
		b.Background(p.Foreground.Alpha(.1))
	case b.Hovered():
		fg = p.Foreground
		b.Background(p.Foreground.Alpha(.055))
	default:
		b.Background(p.Foreground.Alpha(.03))
	}
	b.Transition(colorFade(hoverDuration))
	fg = fadeColor(b, fgKey{}, fg, hoverDuration)
	w := 400
	if active {
		w = 500
	}
	b.Children(func() {
		if spinning {
			msgSpin(c, 9.5, fg)
		}
		ui.Text(c, label).FontSize(textXs).LineHeight(lhXs).FontWeight(w).TextColor(fg).SingleLine()
		ui.Text(c, strconv.Itoa(count)).FontSize(11).LineHeight(lhXs).FontFeatures("tnum").
			TextColor(p.MutedForeground).SingleLine()
	})
	if b.Clicked() {
		insp := s.agentInsp()
		if active {
			insp.filter = ""
		} else {
			insp.filter = value
		}
	}
}

// artAgentsTabStrip renders the horizontal tab bar for open subagent
// inspector tabs (both inside the inspector and as a quick-return bar on
// the list view).
func (a *App) artAgentsTabStrip(c *ui.Context, p *theme.Palette, s *artState, inInspector bool, paneFilter string) {
	insp := s.agents.insp
	if insp == nil || len(insp.tabs) == 0 {
		return
	}
	var vis []*artAgentInspTab
	for _, tab := range insp.tabs {
		if inInspector || paneFilter == "" || tab.paneID == "" || tab.paneID == paneFilter {
			vis = append(vis, tab)
		}
	}
	if len(vis) == 0 {
		return
	}
	ui.Row(c.Key("insp-tabs")).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(3.25).Padding(2).Radius(radiusMd).
		Background(p.Foreground.Alpha(.045)).Children(func() {
		if inInspector {
			backLabel := i18n.T("outputs.subagents", "Subagents")
			back := ui.ButtonBase(c.Key("insp-back")).Height(24).Shrink(0).Padding(0, 6.5).Gap(3.25).Radius(radiusSm).
				AlignItems(ui.Center).Label(backLabel)
			fg := p.MutedForeground
			if back.Hovered() {
				fg = p.Foreground
				back.Background(p.Foreground.Alpha(.06))
			}
			back.Transition(colorFade(hoverDuration))
			back.Children(func() {
				ui.Text(c, "←").FontSize(textXs).LineHeight(lhXs).TextColor(fg).SingleLine()
			})
			if back.Clicked() {
				a.artAgentsBackToList(s)
			}
		}
		ui.ScrollHorizontal(c.Key("insp-tabs-scroll")).Grow(1).MinWidth(0).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(2.5).Children(func() {
				for _, tab := range vis {
					tab := tab
					active := inInspector && insp.active == tab.id
					pill := ui.Row(c.Key("itab:"+tab.id)).Height(24).Shrink(0).MaxWidth(156).Radius(radiusSm).
						AlignItems(ui.Center).Gap(3.25).Padding(0, 3.25, 0, 6.5)
					fg := p.MutedForeground
					switch {
					case active:
						fg = p.Foreground
						if p.Dark {
							pill.Background(p.Foreground.Alpha(.12))
						} else {
							pill.Background(p.Background).Border(0.5, p.Border)
						}
					case pill.Hovered():
						fg = p.Foreground
						pill.Background(p.Foreground.Alpha(.05))
					}
					pill.Transition(colorFade(hoverDuration))
					pill.Children(func() {
						selBtn := ui.ButtonBase(c.Key("sel")).Grow(1).Shrink(1).MinWidth(0).FillHeight().Gap(4.5).
							AlignItems(ui.Center).Label(tab.title)
						selBtn.Children(func() {
							outTaskState(c, p, &outTask{running: tab.running, failed: tab.failed}, 10.5)
							w := 400
							if active {
								w = 500
							}
							ui.Text(c, tab.title).Grow(1).Shrink(1).MinWidth(0).FontSize(textXs).LineHeight(lhXs).
								FontWeight(w).TextColor(fg).SingleLine().Ellipsis("…").TextAlign(ui.Start)
						})
						if selBtn.Clicked() {
							insp.active = tab.id
						}
						closeBtn := ui.ButtonBase(c.Key("x")).Size(16, 16).Shrink(0).Radius(radiusSm).
							AlignItems(ui.Center).Justify(ui.Center).Label(i18n.T("common.close", "Close") + " " + tab.title)
						cf := p.MutedForeground.Alpha(.7)
						if closeBtn.Hovered() {
							cf = p.Foreground
							closeBtn.Background(p.Foreground.Alpha(.08))
						}
						closeBtn.Children(func() {
							ui.Text(c, "×").FontSize(11).LineHeight(1).TextColor(cf).SingleLine()
						})
						if closeBtn.Clicked() {
							a.artAgentsCloseTab(s, tab.id)
						}
					})
				}
			})
		})
	})
}

// artAgentsInspectorView renders the active subagent tab inline inside the
// Subagents dock (non-blocking side-by-side with the parent chat).
func (a *App) artAgentsInspectorView(c *ui.Context, p *theme.Palette, s *artState, panes []artAgentPane) bool {
	insp := s.agents.insp
	if insp == nil || insp.active == "" {
		return false
	}
	var tab *artAgentInspTab
	for _, t := range insp.tabs {
		if t.id == insp.active {
			tab = t
			break
		}
	}
	if tab == nil {
		insp.active = ""
		return false
	}
	// Keep live status/activity synced from the latest pane snapshot.
	if pID, latest := artAgentFindTaskInPanes(panes, tab.id); latest != nil {
		artAgentSyncTabFromTask(tab, pID, latest)
	}

	// Poll herdr subagent transcript live while inspected.
	if tab.hdPane != nil && tab.hdTool != nil {
		a.artAgentsPollHerdrTab(tab)
	}

	a.artAgentsTabStrip(c, p, s, true, "")
	a.artAgentsInspectorHeader(c, p, s, tab)
	ui.Scroll(c.Key("insp-body:"+tab.id)).Grow(1).FillWidth().MinHeight(0).Children(func() {
		ui.Column(c).FillWidth().Padding(0, 3.25, 16.25, 3.25).Gap(11.375).Children(func() {
			if tab.hdPane != nil && tab.hdTool != nil {
				a.artAgentsHerdrBody(c, p, tab)
			} else {
				a.artAgentsAlmaBody(c, p, tab)
			}
		})
	})
	return true
}

func (a *App) artAgentsInspectorHeader(c *ui.Context, p *theme.Palette, s *artState, tab *artAgentInspTab) {
	running := tab.running && !tab.finished
	clock := running && !tab.at.IsZero() && tab.at.Before(time.Now().Add(time.Minute)) && time.Since(tab.at) < 6*time.Hour
	if clock {
		hdcTick(c, tab.at)
	}
	calls := 0
	for _, it := range tab.items {
		if it.Kind == herdr.KindTool {
			calls++
		}
	}

	ui.Column(c.Key("insp-head:"+tab.id)).FillWidth().Shrink(0).Radius(radiusMd).Background(p.Foreground.Alpha(.035)).
		Border(1, p.Border.Alpha(.55)).Padding(8.125, 9.75).Gap(4.875).Children(func() {
		ui.Row(c.Key("top")).FillWidth().AlignItems(ui.Center).Gap(6.5).Children(func() {
			outTaskState(c, p, &outTask{running: running, failed: tab.failed}, 13)
			ui.Text(c, tab.title).Grow(1).Shrink(1).MinWidth(0).FontSize(textSm).LineHeight(lhSm).FontWeight(600).
				TextColor(p.Foreground).SingleLine().Ellipsis("…").TextAlign(ui.Start)
			if tab.hasOut {
				outBtn := ui.ButtonBase(c.Key("insp-out")).Height(22).Shrink(0).Padding(0, 6.5).Gap(4).Radius(radiusSm).
					AlignItems(ui.Center).Label(i18n.T("outputs.files", "Outputs"))
				fg := p.MutedForeground
				if outBtn.Hovered() {
					fg = p.Foreground
					outBtn.Background(p.Foreground.Alpha(.07))
				}
				outBtn.Children(func() {
					ui.Icon(c, outIPanel).Size(11, 11).TextColor(fg)
					ui.Text(c, i18n.T("outputs.files", "Outputs")).FontSize(11).LineHeight(lhXs).TextColor(fg).SingleLine()
				})
				if outBtn.Clicked() {
					a.artAgentsShowOutputsFor(s, tab.paneID, tab.id)
				}
			}
			if tab.open != nil {
				popLabel := i18n.T("herdr.subagent.popOut", "Pop out")
				popBtn := ui.ButtonBase(c.Key("insp-pop")).Height(22).Shrink(0).Padding(0, 6.5).Radius(radiusSm).
					AlignItems(ui.Center).Label(popLabel)
				fg := p.MutedForeground
				if popBtn.Hovered() {
					fg = p.Foreground
					popBtn.Background(p.Foreground.Alpha(.07))
				}
				popBtn.Children(func() {
					ui.Text(c, popLabel).FontSize(11).LineHeight(lhXs).TextColor(fg).SingleLine()
				})
				if popBtn.Clicked() {
					tab.open()
				}
			}
		})
		ui.Row(c.Key("meta")).FillWidth().AlignItems(ui.Center).Gap(6.5).Children(func() {
			var parts []string
			if kind := tab.kind; kind != "" {
				parts = append(parts, kind)
			} else if tab.typ != "" {
				parts = append(parts, tab.typ)
			}
			switch {
			case running:
				parts = append(parts, i18n.T("herdr.subagent.working", "Working"))
			case tab.failed:
				parts = append(parts, i18n.T("herdr.subagent.failed", "Failed"))
			default:
				parts = append(parts, i18n.T("herdr.subagent.done", "Done"))
			}
			if calls > 0 {
				parts = append(parts, hdcPlural("herdr.subagent.calls", "{{count}} tool call", "{{count}} tool calls", calls))
			}
			if clock {
				parts = append(parts, hdcStopwatch(time.Since(tab.at)))
			}
			ui.Text(c, strings.Join(parts, " · ")).Grow(1).Shrink(1).MinWidth(0).FontSize(11.5).LineHeight(lhXs).
				FontFeatures("tnum").TextColor(p.MutedForeground).SingleLine().Ellipsis("…").TextAlign(ui.Start)
		})
	})
}

func (a *App) artAgentsPollHerdrTab(tab *artAgentInspTab) {
	ps := tab.hdPane
	opened := tab.hdTool
	sel := ps.sel
	if sel == nil || sel.Backend == nil || opened == nil {
		return
	}
	dep := sel.Pane.ID + "|" + opened.ID
	if ps.readOnly && ps.archiveID != "" {
		dep = "arch:" + ps.archiveID + "|" + opened.ID
	}
	readOnly, archID := ps.readOnly, ps.archiveID
	ps.effect("dock-sub-insp:"+tab.id, dep, func(ctx context.Context) {
		if readOnly && archID != "" {
			r := sel.Backend.ArchiveSubagent(ctx, archID, opened.ID, 400)
			if ctx.Err() != nil {
				return
			}
			a.update(func() {
				switch r.Phase {
				case "ready":
					tab.items, tab.typ, tab.finished, tab.phase = r.Items, r.Type, true, "ready"
				default:
					tab.phase, tab.message = r.Phase, r.Message
				}
			})
			return
		}
		got := false
		for ctx.Err() == nil {
			r := sel.Backend.Subagent(ctx, sel.Pane.ID, opened.ID)
			if ctx.Err() != nil {
				return
			}
			if r.Phase == "ready" {
				got = true
			}
			a.update(func() {
				switch {
				case r.Phase == "ready":
					tab.items, tab.typ, tab.finished, tab.phase = r.Items, r.Type, r.Finished, "ready"
				case !got:
					tab.phase, tab.message = r.Phase, r.Message
					if r.Phase == "failed" && r.Message == "" && r.Status != 0 {
						tab.message = i18n.T("herdr.errors.http", "The computer answered with HTTP {{status}}.", "status", strconv.Itoa(r.Status))
					}
				}
			})
			if r.Done || (r.Phase == "ready" && r.Finished) {
				return
			}
			if !hdcSleep(ctx, 2*time.Second) {
				return
			}
		}
	})
}

func (a *App) artAgentsHerdrBody(c *ui.Context, p *theme.Palette, tab *artAgentInspTab) {
	ps := tab.hdPane
	running := tab.running && !tab.finished
	switch tab.phase {
	case "loading":
		if tab.prompt != "" {
			artAgentPromptBox(c.Key("prompt-pre"), p, tab.prompt)
		}
		ui.Row(c.Key("load")).FillWidth().Justify(ui.Center).Padding(24, 0).Children(func() {
			hdcSpin(c, 15, p.MutedForeground)
		})
	case "missing", "outdated":
		msg := i18n.T("herdr.subagent.missing", "No transcript was found for this subagent.")
		if tab.phase == "outdated" {
			msg = i18n.T("herdr.subagent.outdated", "Update Alma on your computer to follow the subagent's own steps. Its result is below.")
		}
		ui.Text(c, msg).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).TextAlign(ui.Start).FillWidth()
		if tab.result != "" {
			a.hdcAssistant(c, p, ps, "", tab.result, false)
		}
	case "failed":
		ui.Column(c.Key("fail")).FillWidth().AlignItems(ui.Center).Gap(3.25).Padding(24, 0).Children(func() {
			ui.Icon(c, hdciCircleAlert).Size(15, 15).TextColor(p.MutedForeground)
			ui.Text(c, i18n.T("herdr.subagent.loadFailed", "Couldn't load the subagent")).FontSize(textSm).FontWeight(500).TextColor(p.Foreground)
			if tab.message != "" {
				ui.Text(c, tab.message).FontSize(textXs).TextColor(p.MutedForeground).TextAlign(ui.Center)
			}
		})
	case "ready":
		items := tab.items
		if len(items) > 0 && items[0].Kind == herdr.KindUser {
			hdcSubagentPrompt(c.Key("prompt"), p, ps, &items[0])
			items = items[1:]
		}
		subGroups := hdcStepGroups(items)
		subSpans := hdcStepsSpans(items, 0, len(items))
		for gi, g := range subGroups {
			ui.Column(c.Key("sg-" + g[0].ID)).FillWidth().Children(func() {
				if hdcIsStepsGroup(g) {
					settled := !running || gi < len(subGroups)-1
					var span time.Duration
					if settled {
						span = subSpans[g[0].ID]
					}
					a.hdcStepsGroup(c.Key("steps"), p, ps, g, settled, span)
				} else {
					a.hdcItemView(c.Key("item"), p, ps, &g[0], nil)
				}
			})
		}
		last := len(tab.items) > 0 && tab.items[len(tab.items)-1].Kind == herdr.KindTool &&
			tab.items[len(tab.items)-1].Tool != nil && !tab.items[len(tab.items)-1].Tool.Done
		if running && !last {
			ui.Row(c.Key("more")).FillWidth().Justify(ui.Center).Padding(6.5, 0).Children(func() {
				hdcSpin(c, 13, p.MutedForeground)
			})
		}
	}
}

func (a *App) artAgentsAlmaBody(c *ui.Context, p *theme.Palette, tab *artAgentInspTab) {
	if tab.prompt != "" {
		artAgentPromptBox(c.Key("alma-prompt"), p, tab.prompt)
	}
	if tab.running {
		ui.Row(c.Key("alma-run")).FillWidth().AlignItems(ui.Center).Gap(6.5).Padding(8.125, 9.75).Radius(radiusMd).
			Background(p.Foreground.Alpha(.03)).Children(func() {
			msgSpin(c, 12, p.MutedForeground)
			ui.Text(c, i18n.T("herdr.subagent.working", "Working")).FontSize(textXs).LineHeight(lhXs).
				TextColor(p.MutedForeground).SingleLine()
		})
	}
	if res := strings.TrimSpace(tab.result); res != "" {
		ui.Column(c.Key("alma-res")).FillWidth().Radius(radiusMd).Background(p.Card).
			Border(1, p.Border.Alpha(.5)).Padding(9.75, 11.375).Gap(4.875).Children(func() {
			ui.Text(c, i18n.T("outputs.result", "Result")).FontSize(11).FontWeight(600).LineHeight(lhXs).
				TextColor(p.MutedForeground).TextAlign(ui.Start)
			ui.Text(c, res).FontSize(textSm).LineHeight(1.5).TextColor(p.Foreground).TextAlign(ui.Start).FillWidth()
		})
	} else if !tab.running {
		ui.Text(c, i18n.T("herdr.subagent.missing", "No transcript was found for this subagent.")).
			FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).TextAlign(ui.Start).FillWidth()
	}
}

func artAgentPromptBox(c *ui.Context, p *theme.Palette, prompt string) {
	ui.Column(c).FillWidth().Radius(radiusMd).Background(p.Muted.Alpha(.55)).Padding(8.125, 9.75).Gap(3.25).Children(func() {
		ui.Text(c, i18n.T("herdr.subagent.prompt", "Prompt")).FontSize(11).FontWeight(600).LineHeight(lhXs).
			TextColor(p.MutedForeground).TextAlign(ui.Start)
		ui.Text(c, strings.TrimSpace(prompt)).FontSize(textXs).LineHeight(1.5).TextColor(p.Foreground.Alpha(.9)).
			TextAlign(ui.Start).FillWidth().MaxLines(6).Ellipsis("…")
	})
}
