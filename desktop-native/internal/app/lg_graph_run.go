package app

// A graph operation uses its own snapshot throughout the briefing, battle
// and debrief. The server starts the members. This panel reviews their work
// and never infers approval from a member's chat going idle.
import (
	"bytes"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

type lgGraphRunUI struct {
	open       string
	refreshing bool
	drafts     map[string]*lgGraphRunDraft
	changed    uint64
}

// A draft belongs to a single attempt, even when another client sends the
// work back while the user is typing.
type lgGraphRunDraft struct {
	action, state, text string
	attempt             int
	focus               bool
}

func (st *lgBattleState) lgRefreshGraph(id string, reload bool) {
	st.graphVersion++
	st.opUI(id).graph.changed = st.graphVersion
	for key, e := range st.ops {
		if key != "op:"+id && (e.view == nil || e.view.Op.ID != id) {
			continue
		}
		if e.fetching || reload {
			e.invalidate()
		}
	}
}

func lgGraphCanDebrief(op *api.LegionOp) bool {
	if op.Graph == nil {
		return true
	}
	return op.State == "active" && op.Phase == "battle" && !op.Paused && len(op.Graph.Nodes) > 0 &&
		!slices.ContainsFunc(op.Graph.Nodes, func(n api.LegionGraphRunNode) bool { return n.State != "approved" })
}

func lgGraphCanOrder(op *api.LegionOp, to string) bool {
	if op.Graph == nil {
		return true
	}
	if op.State != "active" || op.Phase != "battle" || op.Paused {
		return false
	}
	if to == "" || slices.ContainsFunc(op.Members, func(m api.LegionMember) bool {
		return m.Callsign == to && m.Role == "cmd"
	}) {
		return true
	}
	return slices.ContainsFunc(op.Graph.Nodes, func(n api.LegionGraphRunNode) bool {
		return n.Callsign == to && n.State == "running"
	})
}

func lgGraphCanAct(op *api.LegionOp, n *api.LegionGraphRunNode, action string) bool {
	if op.Graph == nil || op.State != "active" || op.Phase != "battle" || op.Stopped() {
		return false
	}
	switch action {
	case "submit":
		// An ordinary pause still lets a member finish its current step.
		return n.State == "running"
	case "approve":
		return !op.Paused && n.State == "review" && len(n.Result) > 0
	case "rework":
		return !op.Paused && (n.State == "approved" || n.State == "review" || n.State == "failed" || n.State == "running")
	}
	return false
}

func lgGraphProgress(g *api.LegionGraphRun) string {
	done := 0
	for i := range g.Nodes {
		if g.Nodes[i].State == "approved" {
			done++
		}
	}
	return i18n.T("legion.graphLive.progress", "{{done}}/{{total}} approved", "done", strconv.Itoa(done), "total", strconv.Itoa(len(g.Nodes)))
}

// The bar opens the first node it counts, expanded and scrolled into view.
func lgGraphAttention(g *api.LegionGraphRun) (first string, count int) {
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if n.State == "review" || n.State == "failed" {
			if first == "" {
				first = n.ID
			}
			count++
		}
	}
	return
}

func (r *lgGraphRunView) state(n *api.LegionGraphRunNode) string {
	switch n.State {
	case "blocked":
		// A unit can hold more than one node but works on one at a time.
		if !slices.ContainsFunc(r.inputs[n.ID], func(from *api.LegionGraphRunNode) bool { return from.State != "approved" }) {
			return i18n.T("legion.graphLive.waiting", "Waiting for member")
		}
		return i18n.T("legion.graphLive.blocked", "Waiting on inputs")
	case "ready":
		return i18n.T("legion.graphLive.ready", "Ready")
	case "starting":
		return i18n.T("legion.m.starting", "Starting")
	case "running":
		if n.Why != "" && n.Attempt > 1 {
			return i18n.T("legion.m.reworking", "Reworking")
		}
		return i18n.T("legion.graphLive.running", "Running")
	case "review":
		return i18n.T("legion.graphLive.review", "Needs review")
	case "approved":
		return i18n.T("legion.graphLive.approved", "Approved")
	case "failed":
		return i18n.T("common.failed", "Failed")
	}
	return n.State
}

// lgGraphRunView derives the miniature and direct inputs once per server
// snapshot. Results can be long; format only the ones the user opens.
type lgGraphRunView struct {
	src     *api.LegionGraphRun
	plan    api.LegionGraph
	states  map[string]string
	inputs  map[string][]*api.LegionGraphRunNode
	results map[string]string
}

func lgGraphRunViewOf(g *api.LegionGraphRun) lgGraphRunView {
	r := lgGraphRunView{
		src: g, plan: api.LegionGraph{Edges: g.Edges}, states: map[string]string{},
		inputs: map[string][]*api.LegionGraphRunNode{}, results: map[string]string{},
	}
	byID := map[string]*api.LegionGraphRunNode{}
	for i := range g.Nodes {
		n := &g.Nodes[i]
		byID[n.ID] = n
		r.plan.Nodes = append(r.plan.Nodes, n.LegionGraphNode)
		r.states[n.ID] = n.State
	}
	for _, e := range g.Edges {
		if n := byID[e.From]; n != nil {
			r.inputs[e.To] = append(r.inputs[e.To], n)
		}
	}
	return r
}

func (r *lgGraphRunView) result(n *api.LegionGraphRunNode) string {
	if s, ok := r.results[n.ID]; ok {
		return s
	}
	raw := n.Result
	if len(raw) == 0 {
		raw = n.LastResult
	}
	var text string
	if len(raw) > 0 && json.Unmarshal(raw, &text) != nil {
		// Indent the original bytes so large integer identifiers survive.
		var buf bytes.Buffer
		if json.Indent(&buf, raw, "", "  ") == nil {
			text = buf.String()
		}
	}
	r.results[n.ID] = text
	return text
}

type lgGraphRunKey struct{}

func (a *App) lgGraphRun(c *ui.Context, p *theme.Palette, v *api.LegionOpView, u *lgOpUI) {
	op, st := &v.Op, a.lgb()
	panel := ui.Column(c.Key("lg-graph-run-"+op.ID)).FillWidth().Gap(6).Padding(8).Radius(9).Border(1, p.Border)
	r := ui.Local(panel, lgGraphRunKey{}, func() lgGraphRunView { return lgGraphRunView{} })
	if r.src != op.Graph {
		*r = lgGraphRunViewOf(op.Graph)
	}
	reveal, jump := strings.CutPrefix(u.reveal, "graph:")
	if jump {
		u.graph.open, u.reveal = reveal, ""
	}
	panel.Children(func() {
		ui.Row(c.Key("graph-head")).FillWidth().Gap(8).Padding(0, 4).AlignItems(ui.Center).Children(func() {
			ui.Text(c, lgFormation("graph")).Grow(1).MinWidth(0).Shrink(1).FontSize(textSm).FontWeight(600).LineHeight(lhSm).TextColor(p.Foreground).SingleLine().Ellipsis("…")
			ui.Text(c, lgGraphProgress(op.Graph)).FontSize(textXs).LineHeight(lhXs).FontFeatures("tnum").TextColor(p.MutedForeground).Shrink(0)
			if op.State == "active" {
				if g4Btn(c.Key("refresh"), p, g4B{v: g4Ghost, sm: true, icon: lgIRefresh, tip: i18n.T("legion.refresh", "Refresh"), spin: u.graph.refreshing, disabled: st.busy != "" || u.graph.refreshing}).Clicked() {
					u.graph.refreshing = true
					st.lgRefreshGraph(op.ID, true)
				}
			}
		})
		if id := lgGraphMini(c, p, r.plan, r.states); id != "" {
			u.graph.open, jump = id, true
		}
		for i := range op.Graph.Nodes {
			n := &op.Graph.Nodes[i]
			row := ui.Column(c.Key("node-" + n.ID)).FillWidth().Radius(7)
			if u.graph.open == n.ID {
				row.Background(p.Foreground.Alpha(.04))
				if jump {
					row.ScrollIntoView()
				}
			}
			row.Children(func() {
				if lgGraphRunRow(c, p, n, r.state(n), u.graph.open == n.ID) {
					if u.graph.open == n.ID {
						u.graph.open = ""
					} else {
						u.graph.open = n.ID
						row.ScrollIntoView()
					}
				}
				if u.graph.open == n.ID {
					a.lgGraphRunDetail(c, p, v, u, r, n)
				}
			})
		}
	})
}

func lgGraphRunRow(c *ui.Context, p *theme.Palette, n *api.LegionGraphRunNode, state string, open bool) bool {
	title := lgOr(n.Title, n.ID)
	b := ui.ButtonBase(c.Key("head")).FillWidth().MinHeight(32).AlignItems(ui.Center).Gap(8).Padding(4, 8).Radius(7).Label(title)
	if b.Hovered() {
		b.Background(p.Foreground.Alpha(.04))
	}
	b.Transition(colorFade(hoverDuration))
	b.Children(func() {
		fg := p.MutedForeground
		switch n.State {
		case "review":
			fg = p.Primary
		case "failed":
			fg = p.Destructive
		case "approved", "running":
			fg = p.Foreground
		}
		switch n.State {
		case "approved":
			ui.Icon(c, luCheck).Size(12, 12).TextColor(fg).Shrink(0)
		case "review", "failed":
			ui.Icon(c, luCircleAlert).Size(12, 12).TextColor(fg).Shrink(0)
		default:
			ui.Box(c).Size(12, 12).AlignItems(ui.Center).Justify(ui.Center).Shrink(0).Children(func() {
				dot := ui.Box(c).Size(7, 7).Radius(4).Border(1, fg)
				if n.State == "running" || n.State == "starting" {
					dot.Background(fg)
				}
			})
		}
		ui.Text(c, title).FontSize(textSm).FontWeight(500).LineHeight(lhSm).TextColor(p.Foreground).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1).Tooltip(title)
		who := lgCallsign(n.Callsign)
		ui.Text(c, who).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).SingleLine().Ellipsis("…").MaxWidth(68).Shrink(0).Tooltip(who)
		ui.Spacer(c).Grow(1)
		ui.Text(c, state).FontSize(textXs).LineHeight(lhXs).TextColor(fg).Shrink(0)
		rot := float32(-90)
		if open {
			rot = 0
		}
		ic := ui.Icon(c, bdIChevron).Size(12, 12).Shrink(0).TextColor(p.MutedForeground)
		ic.Rotate(ic.AnimateWith(lgAdvChevKey{}, rot, 150*time.Millisecond, bdEaseOut))
	})
	return b.Clicked()
}

// lgGraphRunDetail keeps the current handoff and the approved inputs that
// led to it together. An upstream row jumps to that node for targeted rework.
func (a *App) lgGraphRunDetail(c *ui.Context, p *theme.Palette, v *api.LegionOpView, u *lgOpUI, r *lgGraphRunView, n *api.LegionGraphRunNode) {
	ui.Column(c.Key("detail-"+strconv.Itoa(n.Attempt))).FillWidth().Gap(8).Padding(0, 10, 10, 10).Children(func() {
		who := lgCallsign(n.Callsign)
		if n.Agent != "" {
			who += " · " + a.lgAgentModel(n.Agent, n.Model)
		}
		if n.Attempt > 0 {
			who += " · " + i18n.T("legion.graphLive.attempt", "Attempt {{n}}", "n", strconv.Itoa(n.Attempt))
		}
		ui.Text(c, who).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Selectable()
		ui.Scroll(c.Key("work")).FillWidth().MaxHeight(180).Children(func() {
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				field := func(key, label, text string) {
					if text == "" {
						return
					}
					ui.Column(c.Key(key)).FillWidth().Gap(2).Children(func() {
						ui.Text(c, label).FontSize(textXs).LineHeight(lhXs).FontWeight(500).TextColor(p.MutedForeground)
						lgGraphRunText(c, text, p.Foreground)
					})
				}
				if n.Why != "" {
					fg := p.MutedForeground
					if n.State == "failed" {
						fg = p.Destructive
					}
					lgGraphRunText(c, n.Why, fg)
				}
				field("task", i18n.T("legion.graph.task", "Task"), n.Task)
				field("deliverable", i18n.T("legion.graph.deliverable", "Deliverable"), n.Deliverable)
			})
		})
		if result := r.result(n); result != "" {
			ui.Row(c.Key("result-head")).FillWidth().AlignItems(ui.Center).Children(func() {
				label := i18n.T("legion.graphLive.result", "Result")
				if len(n.Result) == 0 {
					label = i18n.T("legion.graphLive.previous", "Previous result")
				}
				ui.Text(c, label).FontSize(textXs).LineHeight(lhXs).FontWeight(500).TextColor(p.MutedForeground).Grow(1)
				a.ux58Copy(c, p, "lg-result-"+v.Op.ID+"-"+n.ID, result)
			})
			ui.Scroll(c.Key("result")).FillWidth().MaxHeight(180).Children(func() {
				lgGraphRunText(c, result, p.Foreground)
			})
		}
		if inputs := r.inputs[n.ID]; len(inputs) > 0 {
			ui.Text(c, i18n.T("legion.graph.dependencies", "Dependencies")).FontSize(textXs).LineHeight(lhXs).FontWeight(500).TextColor(p.MutedForeground)
			ui.Scroll(c.Key("inputs")).FillWidth().MaxHeight(150).Children(func() {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					for _, from := range inputs {
						a.lgGraphRunInput(c, p, v.Op.ID, u, r, from)
					}
				})
			})
		}
		a.lgGraphRunActions(c, p, v, u, n)
	})
}

func (a *App) lgGraphRunInput(c *ui.Context, p *theme.Palette, op string, u *lgOpUI, r *lgGraphRunView, from *api.LegionGraphRunNode) {
	title := lgOr(from.Title, from.ID)
	ui.Column(c.Key("input-" + from.ID)).FillWidth().Gap(2).Children(func() {
		value := ""
		if from.State == "approved" && len(from.Result) > 0 {
			value = r.result(from)
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			b := ui.ButtonBase(c.Key("jump")).Grow(1).MinWidth(0).Shrink(1).AlignItems(ui.Center).Justify(ui.Start).Gap(6).Label(title)
			b.Children(func() {
				t := ui.Text(c, title).FontSize(textXs).FontWeight(500).LineHeight(lhXs).TextColor(p.Foreground).MinWidth(0).Shrink(1).SingleLine().Ellipsis("…")
				if b.Hovered() {
					t.Underline()
				}
				ui.Icon(c, lgIOpen).Size(10, 10).TextColor(p.MutedForeground).Shrink(0)
			})
			if b.Clicked() {
				u.reveal = "graph:" + from.ID
			}
			ui.Text(c, r.state(from)).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).Shrink(0)
			if value != "" {
				a.ux58Copy(c, p, "lg-input-"+op+"-"+from.ID, value)
			}
		})
		if value != "" {
			lgGraphRunText(c, value, p.Foreground.Alpha(.86))
		}
	})
}

func lgGraphRunText(c *ui.Context, text string, fg ui.Color) {
	ui.Text(c, text).FillWidth().FontSize(textSm).LineHeight(lhSm).TextColor(fg).TextAlign(ui.Start).Selectable()
}

func (a *App) lgGraphRunActions(c *ui.Context, p *theme.Palette, v *api.LegionOpView, u *lgOpUI, n *api.LegionGraphRunNode) {
	op, g, st := &v.Op, &u.graph, a.lgb()
	can := func(action string) bool { return lgGraphCanAct(op, n, action) }
	draft := g.drafts[n.ID]
	if draft != nil && (n.Attempt != draft.attempt || n.State != draft.state || op.State != "active") {
		delete(g.drafts, n.ID)
		draft = nil
	}
	edit := func(action string) {
		if g.drafts == nil {
			g.drafts = map[string]*lgGraphRunDraft{}
		}
		g.drafts[n.ID] = &lgGraphRunDraft{action: action, attempt: n.Attempt, state: n.State, focus: true}
	}
	busy := "graph:" + n.ID
	post := func(action, text string) {
		if !can(action) || st.busy != "" {
			return
		}
		body := map[string]any{"node": n.ID, "attempt": n.Attempt, "view": true}
		switch action {
		case "submit":
			body["result"] = text
		case "rework":
			body["why"] = text
		}
		a.lgOpDo(v, busy+":"+action, "graph/"+action, body, func() { delete(g.drafts, n.ID) })
	}
	rework := i18n.T("legion.tl.rework", "Rework")
	if draft != nil {
		label, placeholder := i18n.T("common.submit", "Submit"), i18n.T("legion.graphLive.resultPlaceholder", "Describe what you delivered…")
		if draft.action == "rework" {
			label, placeholder = rework, i18n.T("legion.graphLive.why", "What needs to change?")
			if n.State == "approved" && slices.ContainsFunc(op.Graph.Edges, func(e api.LegionGraphEdge) bool { return e.From == n.ID }) {
				lgGraphRunText(c, i18n.T("legion.graphLive.reset", "Rework also resets all nodes that depend on this one."), p.MutedForeground)
			}
		}
		in := g3Textarea(c.Key("input-"+draft.action), p, &draft.text, placeholder, 6).Label(placeholder).Disabled(st.busy != "")
		if draft.focus {
			draft.focus = false
			in.Focus().ScrollIntoView()
		}
		ui.Row(c.Key("edit-actions")).FillWidth().Wrap().GapX(6).GapY(6).Justify(ui.End).Children(func() {
			if g4Btn(c.Key("cancel"), p, g4B{v: g4Ghost, sm: true, label: i18n.T("common.cancel", "Cancel"), disabled: st.busy != ""}).Clicked() {
				delete(g.drafts, n.ID)
			}
			text := strings.TrimSpace(draft.text)
			if g4Btn(c.Key("send"), p, g4B{v: g4Primary, sm: true, label: label, spin: st.busy == busy+":"+draft.action, disabled: !can(draft.action) || text == "" || st.busy != ""}).Clicked() && text != "" {
				post(draft.action, text)
			}
		})
		return
	}
	actions := ui.Row(c.Key("actions")).FillWidth().Wrap().GapX(6).GapY(6).AlignItems(ui.Center).Justify(ui.End)
	actions.Children(func() {
		if n.Ref != "" {
			label := i18n.T("legion.m.open", "Open chat")
			compact := actions.LayoutBounds().W < 340 && can("rework") && (can("approve") || can("submit"))
			if g4Btn(c.Key("open"), p, g4B{v: g4Ghost, sm: true, icon: lgIOpen, label: label, iconOnly: compact, tip: label}).Clicked() {
				a.lgOpenRef(n.Ref)
			}
		}
		ui.Spacer(c).Grow(1)
		if can("rework") && g4Btn(c.Key("rework"), p, g4B{v: g4Outline, sm: true, label: rework, disabled: st.busy != ""}).Clicked() {
			edit("rework")
		}
		if can("submit") && g4Btn(c.Key("submit"), p, g4B{v: g4Primary, sm: true, label: i18n.T("legion.graphLive.submit", "Submit result"), disabled: st.busy != ""}).Clicked() {
			edit("submit")
		}
		if can("approve") && g4Btn(c.Key("approve"), p, g4B{v: g4Primary, sm: true, label: i18n.T("legion.graphLive.approve", "Approve"), spin: st.busy == busy+":approve", disabled: st.busy != ""}).Clicked() {
			post("approve", "")
		}
	})
}
