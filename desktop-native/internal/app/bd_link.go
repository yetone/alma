package app

// Link existing work adopts one native record. Looking through the list
// only reads the board computer's services. Only Link changes the board.
import (
	"cmp"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

type bdLinkState struct {
	open, draft, busy, loading bool
	pres                       presence
	boardID, cardID, kind      string
	kindSel, fieldSel          selectState
	manual                     bool
	field, id, query, prefer   string
	items                      []bdLinkItem
	list                       *ui.ListState
	pick                       bdLinkItem
	loadErr, err, owner        string
	seq                        int
}

// field names the id on the wire. A room, its goal and each task are
// different records, even when their titles coincide.
type bdLinkItem struct {
	field, id, title, detail, status string
}

func bdLinkFields(kind string) []tcSelItem {
	T := i18n.T
	switch kind {
	case "bot":
		return []tcSelItem{
			{value: "runId", label: T("board.link.runId", "Bot run ID")},
			{value: "threadId", label: T("board.link.threadId", "Bot thread ID")},
		}
	case "room":
		return []tcSelItem{
			{value: "roomId", label: T("board.link.roomId", "Room ID")},
			{value: "goalId", label: T("board.link.goalId", "Goal ID")},
			{value: "taskId", label: T("board.link.taskId", "Task ID")},
		}
	case "squad":
		return []tcSelItem{{value: "operationId", label: T("board.link.operationId", "Operation ID")}}
	default:
		return []tcSelItem{{value: "paneId", label: T("board.link.paneId", "Pane ID")}}
	}
}

func (a *App) bdOpenLink(st *bdState, kind, cardID string, draft bool) {
	if st.link.busy {
		return
	}
	switch kind {
	case "bot", "room", "squad":
	default:
		kind = "agent"
	}
	st.link = bdLinkState{open: true, pres: st.link.pres, seq: st.link.seq,
		boardID: st.boardID, cardID: cardID, draft: draft, kind: kind}
	a.bdLoadLinks(st)
}

func (a *App) bdLoadLinks(st *bdState) {
	f := &st.link
	f.seq++
	f.list = &ui.ListState{}
	f.items, f.pick, f.loadErr, f.err, f.owner = nil, bdLinkItem{}, "", "", ""
	f.loading = false
	f.field, f.id, f.prefer = bdLinkFields(f.kind)[0].value, "", ""
	if f.kind == "agent" {
		if a.hds.reg != nil {
			if s := a.hds.reg.Store(st.host); s != nil {
				f.items = bdLinkPanes(s.State().Snapshot)
			}
		}
		return
	}
	if a.bdBackend(st) == nil {
		f.loadErr = i18n.T("chat.notConnectedYet", "Not connected to the Alma server yet")
		return
	}
	f.loading = true
	kind, seq := f.kind, f.seq
	go func() {
		items, err := a.bdFetchLinks(st, kind)
		a.update(func() {
			if !f.open || f.seq != seq || f.boardID != st.boardID {
				return
			}
			f.loading, f.items = false, items
			if err != nil {
				f.loadErr = err.Error()
			}
		})
	}()
}

func bdLinkPanes(s herdr.Snapshot) []bdLinkItem {
	chats := herdr.Conversations(s, nil, "")
	slices.SortStableFunc(chats, func(a, b herdr.Conversation) int { return cmp.Compare(b.Time, a.Time) })
	var items []bdLinkItem
	for _, chat := range chats {
		p := chat.Pane
		if p.Agent == "" || p.ID == "" {
			continue
		}
		detail := herdr.PaneAgentName(p)
		if p.Cwd != "" {
			detail += " · " + herdr.ShortCwd(p.Cwd)
		} else if w := s.SpaceOf(p.WorkspaceID); w != nil {
			detail += " · " + w.Title()
		}
		items = append(items, bdLinkItem{"paneId", p.ID, chat.Title, detail, hdcStatusLabel(string(p.AgentStatus))})
	}
	return items
}

// Ask for the human-readable bot and squad names alongside the records.
// The ids still identify each run if its owner is no longer listed.
func (a *App) bdFetchLinks(st *bdState, kind string) ([]bdLinkItem, error) {
	var out struct {
		Rooms []api.BotRoom  `json:"rooms"`
		Ops   []api.LegionOp `json:"ops"`
		Runs  []struct {
			api.D6BackgroundRun
			BotID, BotName, RoomThreadID, GoalTaskID string
		} `json:"runs"`
	}
	path := map[string]string{"bot": "/api/personal/runs?limit=100", "room": "/api/rooms", "squad": "/api/legion/ops"}[kind]
	var targets []bdTarget
	var targetErr error
	var wg sync.WaitGroup
	if kind != "room" {
		wg.Go(func() { targets, targetErr = a.bdFetchTargets(st, kind) })
	}
	err := a.bdCall(st, http.MethodGet, path, nil, &out)
	wg.Wait()
	// A squad name is optional, but bots also supply their DM threads.
	// Keep successful results visible when the other index is unavailable.
	if kind == "bot" && err == nil {
		err = targetErr
	}
	names := make(map[string]string)
	var items []bdLinkItem
	for _, t := range targets {
		names[t.ID] = t.Name
		if t.Note != "" && kind == "squad" {
			names[t.ID] += " · " + t.Note
		}
	}
	for _, op := range out.Ops {
		status := d6StatusLabel("running")
		switch op.State {
		case "won":
			status = i18n.T("legion.op.wonShort", "Won")
		case "lost":
			status = i18n.T("legion.op.lostShort", "Lost")
		case "ended":
			status = i18n.T("legion.op.endedShort", "Ended")
		default:
			if op.Paused {
				status = lgPausedText(&op)
			}
		}
		items = append(items, bdLinkItem{"operationId", op.ID, bdOneLine(op.Task), cmp.Or(names[op.SquadID], op.SquadID), status})
	}
	for _, r := range out.Runs {
		if r.BotID == "" || r.RoomThreadID != "" || r.GoalTaskID != "" {
			continue // room work is picked by room, goal or task
		}
		items = append(items, bdLinkItem{"runId", r.ID, r.Title, cmp.Or(r.BotName, names[r.BotID], r.BotID), d6StatusLabel(r.Status)})
	}
	for _, t := range targets {
		if t.DMThreadID != "" {
			items = append(items, bdLinkItem{"threadId", t.DMThreadID, t.Name, t.Note, i18n.T("navigation.chat", "Chat")})
		}
	}
	for _, room := range out.Rooms {
		g := room.Goal
		// With a live goal, roomId would adopt the very same goal.
		if g == nil || g.ID == "" || g.Status == "done" || g.Status == "cancelled" {
			items = append(items, bdLinkItem{"roomId", room.ThreadID, room.Title, "", i18n.T("navigation.chat", "Chat")})
		}
		if g == nil || g.ID == "" {
			continue
		}
		items = append(items, bdLinkItem{"goalId", g.ID, g.Title, room.Title, botGoalStatusLabel(g.Status)})
		for _, task := range g.Tasks {
			items = append(items, bdLinkItem{"taskId", task.ID, task.Title, room.Title, botTaskStatusLabel(task.Status)})
		}
	}
	return items, err
}

// Hide records this board already follows. The service checks across
// boards again when it adopts one. A task and its whole goal can coexist.
func (st *bdState) bdLinkMatches() []bdLinkItem {
	seen := map[[2]string]bool{}
	for _, card := range st.cards {
		if ch := card.Chat; ch != nil {
			seen[[2]string{"paneId", ch.PaneID}] = true
		}
		if e := card.Execution; e != nil {
			seen[[2]string{"paneId", e.PaneID}] = true
			switch {
			case e.OperationID != "":
				seen[[2]string{"operationId", e.OperationID}] = true
			case e.TaskID != "":
				seen[[2]string{"taskId", e.TaskID}] = true
			case e.GoalID != "":
				seen[[2]string{"goalId", e.GoalID}] = true
			case e.Kind == "room":
				seen[[2]string{"roomId", cmp.Or(e.ThreadID, e.ID)}] = true
			case e.RunID != "":
				seen[[2]string{"runId", e.RunID}] = true
			case e.Kind == "bot":
				seen[[2]string{"threadId", e.ThreadID}] = true
			}
		}
	}
	q := strings.ToLower(strings.TrimSpace(st.link.query))
	matches := make([]bdLinkItem, 0, len(st.link.items))
	for _, it := range st.link.items {
		key := [2]string{it.field, it.id}
		if it.id == "" || seen[key] {
			continue
		}
		seen[key] = true
		if q == "" || strings.Contains(strings.ToLower(it.title+" "+it.detail+" "+it.id), q) {
			matches = append(matches, it)
		}
	}
	return matches
}

func (f *bdLinkState) selection() bdLinkItem {
	if f.manual {
		return bdLinkItem{field: f.field, id: strings.TrimSpace(f.id)}
	}
	return f.pick
}

func (st *bdState) bdLinkRecent(c *ui.Context, p *theme.Palette, fields []tcSelItem) {
	f := &st.link
	label := i18n.T("board.link.search", "Search by title or ID")
	in := g3Input(c.Key("bd-link-query"), p, &f.query, label).FillWidth().Label(label)
	if g3Mounted(in) || f.pres.entering {
		in.Focus()
	}
	if in.Changed() {
		f.list.ScrollTo(0, ui.Start)
		f.err, f.prefer = "", ""
	}
	items := st.bdLinkMatches()
	if !f.loading && f.prefer != "" {
		for i, it := range items {
			if it.id == f.prefer && (it.field == "goalId" || it.field == "operationId") {
				f.pick = it
				f.list.ScrollIntoView(i)
				break
			}
		}
		f.prefer = ""
	}
	const rowH = 44
	_, wh := c.Size()
	// Keep the search field still as matches narrow. Show whole rows.
	rows := max(2, min(6, int((wh*.86-244)/rowH)))
	listH := float32(rowH * min(rows, max(2, len(f.items))))
	if f.loadErr != "" {
		g4Sm(c, f.loadErr, p.Destructive).Selectable()
	}
	if len(items) == 0 {
		f.pick = bdLinkItem{}
		if f.loadErr == "" {
			msg := i18n.T("board.link.empty", "No matches")
			if f.loading {
				msg = i18n.T("common.loading", "Loading…")
			} else if len(f.items) > 0 && strings.TrimSpace(f.query) == "" {
				msg = i18n.T("board.link.allTracked", "All recent tasks are already on this board.")
			}
			g4Sm(c, msg, p.MutedForeground).Height(listH).TextAlign(ui.Center).Padding(24, 0)
		}
		return
	}
	if slices.Index(items, f.pick) < 0 {
		f.pick = bdLinkItem{} // never submit a row hidden by the search
	}
	if in.Submitted() && len(items) == 1 {
		f.pick = items[0]
	}
	in.OnTextKey(func(k ui.TextKey) bool {
		if k.Mods != 0 || k.Key != ui.KeyDown && k.Key != ui.KeyUp {
			return false
		}
		i := slices.Index(items, f.pick)
		if k.Key == ui.KeyDown {
			i = min(i+1, len(items)-1)
		} else {
			i = max(i-1, 0)
		}
		f.pick, f.err = items[i], ""
		f.list.ScrollIntoView(i)
		return true
	})
	f.list.Estimate = rowH
	f.list.Key = func(i int) any { return [2]string{items[i].field, items[i].id} }
	ui.List(c.Key("bd-link-list"), f.list, len(items), func(i int) {
		it := items[i]
		selected := it == f.pick
		title := cmp.Or(it.title, it.id)
		sub := it.id
		if len(fields) > 1 {
			for _, o := range fields {
				if o.value == it.field {
					sub = o.label + " · " + sub
				}
			}
		}
		if it.detail != "" {
			sub = it.detail + " · " + sub
		}
		b := ui.ButtonBase(c.Key(it.field+":"+it.id)).Height(rowH).FillWidth().Padding(0, 9.75).Gap(8).AlignItems(ui.Center).
			Radius(radiusMd).Label(title + " · " + sub).Tooltip(title + "\n" + sub).Selected(selected)
		if selected {
			b.Background(p.Foreground.Alpha(.08))
		} else if b.Hovered() {
			b.Background(hoverFill(p))
		}
		b.Transition(colorFade(hoverDuration)).Children(func() {
			icon, fg := bdKindIcon(f.kind), p.MutedForeground
			if selected {
				icon, fg = bdICheck, p.Foreground
			}
			ui.Icon(c, icon).Size(13, 13).Shrink(0).TextColor(fg)
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				g4Sm(c, title, p.Foreground).TextAlign(ui.Start).MaxLines(1).Ellipsis("…")
				g4Xs(c, sub, p.MutedForeground).TextAlign(ui.Start).MaxLines(1).Ellipsis("…")
			})
			g4Xs(c, it.status, p.MutedForeground).MaxWidth(115).MaxLines(1).Ellipsis("…")
		})
		if b.Clicked() && !f.busy {
			f.pick, f.err = it, ""
		}
	}).FillWidth().Height(listH)
}

func (f *bdLinkState) linkFailed(err error) {
	f.err, f.owner = err.Error(), ""
	var failure *bdServiceError
	if errors.As(err, &failure) {
		f.owner = failure.owner
		if failure.status == http.StatusNotFound {
			f.err = i18n.T("board.link.missing", "Couldn't find this task. Check the ID or refresh the list.")
		}
	}
}

func (a *App) bdLinkDialog(c *ui.Context, p *theme.Palette, st *bdState) {
	f := &st.link
	if f.open && !f.busy {
		if f.boardID != st.boardID || f.draft && !st.adding || f.cardID != "" && (f.cardID != st.detail || !st.card(f.cardID).canLink()) {
			f.open = false
		}
	}
	cancel := func() {
		if !f.busy {
			f.open = false
		}
	}
	submit := func() {
		it := f.selection()
		if !f.open || f.busy || it.id == "" || f.boardID != st.boardID {
			return
		}
		f.busy, f.err = true, ""
		seq := f.seq
		a.bdSubmitLink(st, f.cardID, f.draft, map[string]any{it.field: it.id}, hdcClip(bdOneLine(it.title), 99), func(err error) {
			if f.seq != seq {
				return
			}
			f.busy = false
			if err != nil {
				f.linkFailed(err)
				return
			}
			f.open = false
		})
	}
	T := i18n.T
	bdDialogSheet(c, p, "bd-link-dialog", &f.pres, f.open, cancel, 490,
		func() {
			g4DlgHeader(c, p, T("board.link.title", "Link existing work"), T("board.link.hint", "Follow progress on this board without starting another task."))
		},
		func() {
			ui.Column(c).FillWidth().Padding(14, 18).Gap(10).Disabled(f.busy).Children(func() {
				ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Grow(1).MinWidth(0).Children(func() {
						if kind, ok := bdKindSelect(c, p, "bd-link-kind", &f.kindSel, f.kind, -1); ok && !f.busy && kind != f.kind {
							f.kind, f.query = kind, ""
							a.bdLoadLinks(st)
						}
					})
					if !f.manual && g4Btn(c.Key("bd-link-refresh"), p, g4B{v: g4Ghost, icon: bdISync, tip: T("common.refresh", "Refresh"), spin: f.loading, disabled: f.busy || f.loading}).Clicked() {
						a.bdLoadLinks(st)
					}
				})
				fields := bdLinkFields(f.kind)
				if f.manual {
					if len(fields) > 1 {
						if v, ok := tcSelect(c.Key("bd-link-field"), p, &f.fieldSel, f.field, "", -1, fields); ok && !f.busy && v != f.field {
							f.field, f.id, f.err = v, "", ""
						}
					} else {
						bdFieldLabel(c, p, fields[0].label)
					}
					for _, o := range fields {
						if o.value == f.field {
							in := g3Input(c.Key("bd-link-id:"+f.field), p, &f.id, o.label).FillWidth().Label(o.label)
							if g3Mounted(in) {
								in.Focus()
							}
							if in.Changed() {
								f.err = ""
							}
							if in.Submitted() {
								submit()
							}
						}
					}
				} else {
					st.bdLinkRecent(c, p, fields)
				}
				if f.err != "" {
					if existing := st.card(f.owner); f.cardID == "" && f.owner != "" && existing != nil {
						if bdExistingCard(c, p, existing, true) && !f.busy {
							f.open = false
							a.bdOpenCard(existing.ID)
						}
					} else {
						g4Sm(c, f.err, p.Destructive).Selectable()
					}
				}
			})
		},
		func() {
			mode := T("board.link.byID", "Enter ID")
			if f.manual {
				mode = T("board.link.recent", "Recent")
			}
			if g4Btn(c.Key("bd-link-mode"), p, g4B{v: g4Ghost, label: mode, disabled: f.busy}).Clicked() {
				f.manual, f.err = !f.manual, ""
			}
			ui.Spacer(c).Grow(1)
			if g4Btn(c.Key("bd-link-cancel"), p, g4B{v: g4Outline, label: T("common.cancel", "Cancel"), disabled: f.busy}).Clicked() {
				cancel()
			}
			if g4Btn(c.Key("bd-link-submit"), p, g4B{v: g4Primary, label: T("board.link.action", "Link"), spin: f.busy, disabled: f.busy || f.selection().id == ""}).Clicked() {
				submit()
			}
		},
	)
}
