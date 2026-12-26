package app

// Team Workspace surfaces per channel: Slack-style view tabs
// (Messages | Canvas | Whiteboard | Board) turning every Team channel
// into a complete collaboration hub with a Doc Canvas, draggable Visual
// Whiteboard, and Linear-lite Project Management Board.

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	cvTeamTabMessages   = "messages"
	cvTeamTabCanvas     = "canvas"
	cvTeamTabWhiteboard = "whiteboard"
	cvTeamTabBoard      = "board"

	cvTeamWSKeyPrefix = "alma.team.ws."
)

type cvTeamChecklistItem struct {
	ID      string `json:"id"`
	Text    string `json:"text"`
	Checked bool   `json:"checked"`
}

type cvTeamWBNode struct {
	ID    string  `json:"id"`
	Title string  `json:"title"`
	Body  string  `json:"body"`
	X     float32 `json:"x"`
	Y     float32 `json:"y"`
	Color string  `json:"color"` // amber | indigo | emerald | rose
}

type cvTeamBoardCard struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Status   string `json:"status"`   // todo | in_progress | review | done
	Priority string `json:"priority"` // high | medium | low
	Assignee string `json:"assignee"`
}

type cvTeamWSData struct {
	DocTitle  string                `json:"docTitle"`
	DocBody   string                `json:"docBody"`
	Checklist []cvTeamChecklistItem `json:"checklist"`
	Nodes     []cvTeamWBNode        `json:"nodes"`
	Cards     []cvTeamBoardCard     `json:"cards"`
	NextID    int                   `json:"nextId"`
}

type cvTeamWorkspace struct {
	tab        string // messages | canvas | whiteboard | board
	loadedID   string
	data       cvTeamWSData
	newCheck   string
	newNodeTxt string
	newNodeCol string
	newTask    string
	newTaskCol string
	dragID     string
	dragOX     float32
	dragOY     float32
	dragAccX   float32
	dragAccY   float32
}

func (st *cvTeamState) wsTab() string {
	if st.ws.tab == "" {
		return cvTeamTabMessages
	}
	return st.ws.tab
}

func cvTeamWSDefault(channelName string) cvTeamWSData {
	if channelName == "" {
		channelName = "team"
	}
	return cvTeamWSData{
		DocTitle: "#" + channelName + " — Canvas",
		DocBody:  "Capture decisions, specs, and meeting notes for #" + channelName + ".",
		Checklist: []cvTeamChecklistItem{
			{ID: "chk-1", Text: "Align on goals & milestones", Checked: false},
			{ID: "chk-2", Text: "Turn key action items into Board tasks", Checked: false},
		},
		Nodes: []cvTeamWBNode{
			{ID: "wb-1", Title: "Problem", Body: "Outline user pain points & constraints", X: 24, Y: 24, Color: "amber"},
			{ID: "wb-2", Title: "Architecture", Body: "Sketch components, sync & agent flow", X: 264, Y: 24, Color: "indigo"},
			{ID: "wb-3", Title: "Ship Plan", Body: "Promote sticky notes to Board tasks", X: 504, Y: 24, Color: "emerald"},
		},
		Cards: []cvTeamBoardCard{
			{ID: "tsk-1", Title: "Review channel goals in Doc Canvas", Status: "todo", Priority: "medium", Assignee: "@alma"},
		},
		NextID: 10,
	}
}

func (st *cvTeamState) wsEnsure(channelID, channelName string) *cvTeamWSData {
	if channelID == "" {
		return &st.ws.data
	}
	if st.ws.loadedID == channelID {
		return &st.ws.data
	}
	st.ws.loadedID = channelID
	if st.ws.newNodeCol == "" {
		st.ws.newNodeCol = "amber"
	}
	if st.ws.newTaskCol == "" {
		st.ws.newTaskCol = "todo"
	}
	if raw, ok := cvLocalGet(cvTeamWSKeyPrefix + channelID); ok && raw != "" {
		var d cvTeamWSData
		if json.Unmarshal([]byte(raw), &d) == nil {
			if d.NextID <= 0 {
				d.NextID = 10
			}
			st.ws.data = d
			return &st.ws.data
		}
	}
	st.ws.data = cvTeamWSDefault(channelName)
	return &st.ws.data
}

func (st *cvTeamState) wsSave() {
	if st.ws.loadedID == "" {
		return
	}
	if b, err := json.Marshal(st.ws.data); err == nil {
		cvLocalSet(cvTeamWSKeyPrefix+st.ws.loadedID, string(b))
	}
}

func (st *cvTeamState) wsNextID(prefix string) string {
	st.ws.data.NextID++
	return fmt.Sprintf("%s-%d", prefix, st.ws.data.NextID)
}

// cvTeamWorkspaceTabs renders the Slack-style channel view tabs in the
// Team header: Messages | Canvas | Whiteboard | Board.
func (a *App) cvTeamWorkspaceTabs(c *ui.Context, p *theme.Palette, st *cvTeamState) {
	T := i18n.T
	cur := st.wsTab()
	tabs := []struct {
		id, label string
	}{
		{cvTeamTabMessages, T("team.ws.messages", "Messages")},
		{cvTeamTabCanvas, T("team.ws.canvas", "Canvas")},
		{cvTeamTabWhiteboard, T("team.ws.whiteboard", "Whiteboard")},
		{cvTeamTabBoard, T("team.ws.board", "Board")},
	}
	ui.Row(c.Key("tm-ws-tabs")).Shrink(0).AlignItems(ui.Center).Gap(2).Padding(2).Radius(radiusMd).
		Background(p.Foreground.Alpha(.045)).Children(func() {
		for _, tb := range tabs {
			active := cur == tb.id
			b := ui.ButtonBase(c.Key("tab:"+tb.id)).Height(21).Shrink(0).Padding(0, 7.5).Radius(radiusSm).
				AlignItems(ui.Center).Label(tb.label)
			fg := p.MutedForeground
			switch {
			case active:
				fg = p.Foreground
				if p.Dark {
					b.Background(p.Foreground.Alpha(.12))
				} else {
					b.Background(p.Background).Border(0.5, p.Border)
				}
			case b.Hovered():
				fg = p.Foreground
				b.Background(p.Foreground.Alpha(.05))
			}
			b.Transition(colorFade(hoverDuration))
			w := 400
			if active {
				w = 500
			}
			b.Children(func() {
				ui.Text(c, tb.label).FontSize(textXs).LineHeight(lhXs).FontWeight(w).TextColor(fg).SingleLine()
			})
			if b.Clicked() {
				st.ws.tab = tb.id
				if tb.id != cvTeamTabMessages {
					st.searchOn = false
				}
			}
		}
	})
}

// cvTeamWorkspaceBody renders Canvas, Whiteboard, or Board when selected.
// Returns true if a non-Messages workspace tab was rendered.
func (a *App) cvTeamWorkspaceBody(c *ui.Context, p *theme.Palette, st *cvTeamState) bool {
	tab := st.wsTab()
	if tab == cvTeamTabMessages {
		return false
	}
	chName := ""
	if ch := st.channel(); ch != nil {
		chName = ch.Name
	}
	st.wsEnsure(st.channelID(), chName)
	switch tab {
	case cvTeamTabCanvas:
		a.cvTeamDocCanvasView(c, p, st)
	case cvTeamTabWhiteboard:
		a.cvTeamWhiteboardView(c, p, st)
	case cvTeamTabBoard:
		a.cvTeamBoardView(c, p, st)
	default:
		return false
	}
	return true
}

// ---- 1. Collaborative Doc Canvas ----

func (a *App) cvTeamDocCanvasView(c *ui.Context, p *theme.Palette, st *cvTeamState) {
	T := i18n.T
	d := &st.ws.data
	ui.Scroll(c.Key("tm-doc-scroll")).Grow(1).FillWidth().MinHeight(0).Children(func() {
		ui.Column(c.Key("tm-doc")).FillWidth().MaxWidth(780).Padding(16.25, 22, 32, 22).Gap(13).Children(func() {
			// Toolbar
			ui.Row(c.Key("doc-bar")).FillWidth().AlignItems(ui.Center).Gap(8.125).Children(func() {
				ui.Text(c, T("team.ws.docCanvas", "Doc Canvas")).FontSize(textXs).FontWeight(600).
					TextColor(p.MutedForeground).SingleLine()
				ui.Spacer(c)
				if len(st.rows) > 0 {
					pullLabel := T("team.ws.pullThread", "Pull recent messages")
					pull := ui.ButtonBase(c.Key("doc-pull")).Height(24).Padding(0, 8.125).Radius(radiusSm).
						AlignItems(ui.Center).Background(p.Foreground.Alpha(.06)).Label(pullLabel)
					if pull.Hovered() {
						pull.Background(p.Foreground.Alpha(.11))
					}
					pull.Children(func() {
						ui.Text(c, pullLabel).FontSize(textXs).LineHeight(lhXs).TextColor(p.Foreground).SingleLine()
					})
					if pull.Clicked() {
						a.cvTeamPullMessagesToCanvas(st)
					}
				}
			})

			// Editable Title
			tIn := ui.TextInputBase(c.Key("doc-title"), &d.DocTitle).
				Placeholder(T("team.ws.docTitlePlaceholder", "Untitled Canvas")).
				PlaceholderColor(p.MutedForeground.Alpha(.6)).
				FontSize(18).FontWeight(600).LineHeight(1.3).TextColor(p.Foreground).
				Background(ui.Transparent).BorderWidth(0).Padding(4, 0).FillWidth()
			if tIn.FocusWithin() {
				st.wsSave()
			}

			// Editable Body
			ui.Column(c.Key("doc-body-wrap")).FillWidth().Radius(radiusMd).Background(p.Card).
				Border(1, p.Border.Alpha(.55)).Padding(11.375, 13).Children(func() {
				bIn := ui.TextAreaBase(c.Key("doc-body"), &d.DocBody).
					Lines(5, 18).
					Placeholder(T("team.ws.docBodyPlaceholder", "Write specs, decisions, or notes…")).
					PlaceholderColor(p.MutedForeground.Alpha(.6)).
					FontSize(textSm).LineHeight(1.55).TextColor(p.Foreground).
					Background(ui.Transparent).BorderWidth(0).Padding(0).FillWidth().MinHeight(120)
				if bIn.FocusWithin() {
					st.wsSave()
				}
			})

			// Action Checklist
			ui.Column(c.Key("doc-checks")).FillWidth().Radius(radiusMd).Background(p.Foreground.Alpha(.03)).
				Border(1, p.Border.Alpha(.45)).Padding(11.375, 13).Gap(6.5).Children(func() {
				ui.Text(c, T("team.ws.checklist", "Action Checklist")).FontSize(textXs).FontWeight(600).
					TextColor(p.MutedForeground).TextAlign(ui.Start)
				for i := range d.Checklist {
					idx := i
					item := &d.Checklist[idx]
					ui.Row(c.Key("chk:"+item.ID)).FillWidth().AlignItems(ui.Center).Gap(8.125).Children(func() {
						mark := "☐"
						if item.Checked {
							mark = "☑"
						}
						chk := ui.ButtonBase(c.Key("tog")).Height(24).Grow(1).Shrink(1).MinWidth(0).Gap(8.125).
							AlignItems(ui.Center).Radius(radiusSm).Padding(0, 4.875).Label(item.Text)
						if chk.Hovered() {
							chk.Background(rowHover(p))
						}
						fg := p.Foreground
						if item.Checked {
							fg = p.MutedForeground
						}
						chk.Children(func() {
							ui.Text(c, mark).FontSize(13).TextColor(fg).Shrink(0)
							ui.Text(c, item.Text).Grow(1).Shrink(1).MinWidth(0).FontSize(textSm).LineHeight(lhSm).
								TextColor(fg).SingleLine().Ellipsis("…").TextAlign(ui.Start)
						})
						if chk.Clicked() {
							d.Checklist[idx].Checked = !d.Checklist[idx].Checked
							st.wsSave()
						}
						toTask := ui.ButtonBase(c.Key("to-board")).Height(21).Shrink(0).Padding(0, 6.5).Radius(radiusSm).
							AlignItems(ui.Center).Label(T("team.ws.toBoard", "→ Board"))
						if toTask.Hovered() {
							toTask.Background(p.Foreground.Alpha(.08))
						}
						toTask.Children(func() {
							ui.Text(c, T("team.ws.toBoard", "→ Board")).FontSize(11).TextColor(p.MutedForeground).SingleLine()
						})
						if toTask.Clicked() {
							st.wsAddBoardCard(item.Text, "todo", "medium", "@alma")
							st.ws.tab = cvTeamTabBoard
						}
					})
				}
				// Add checklist item row
				ui.Row(c.Key("chk-add")).FillWidth().AlignItems(ui.Center).Gap(6.5).Padding(4.875, 0, 0, 0).Children(func() {
					ui.TextInputBase(c.Key("chk-in"), &st.ws.newCheck).
						Placeholder(T("team.ws.addChecklist", "Add checklist item…")).
						PlaceholderColor(p.MutedForeground.Alpha(.6)).
						FontSize(textXs).LineHeight(lhXs).TextColor(p.Foreground).
						Background(p.Background).Border(1, p.Border.Alpha(.6)).Radius(radiusSm).Padding(4.875, 8.125).
						Grow(1).MinWidth(0).
						OnTextKey(func(k ui.TextKey) bool {
							if k.Key == ui.KeyEnter {
								if txt := strings.TrimSpace(k.Text()); txt != "" {
									d.Checklist = append(d.Checklist, cvTeamChecklistItem{ID: st.wsNextID("chk"), Text: txt})
									st.ws.newCheck = ""
									k.SetText("")
									st.wsSave()
								}
								return true
							}
							return false
						})
					addBtn := ui.ButtonBase(c.Key("chk-btn")).Height(26).Shrink(0).Padding(0, 9.75).Radius(radiusSm).
						Background(p.Primary).AlignItems(ui.Center).Label(T("common.add", "Add"))
					addBtn.Children(func() {
						ui.Text(c, T("common.add", "Add")).FontSize(textXs).FontWeight(500).TextColor(p.PrimaryForeground).SingleLine()
					})
					if addBtn.Clicked() {
						if txt := strings.TrimSpace(st.ws.newCheck); txt != "" {
							d.Checklist = append(d.Checklist, cvTeamChecklistItem{ID: st.wsNextID("chk"), Text: txt})
							st.ws.newCheck = ""
							st.wsSave()
						}
					}
				})
			})
		})
	})
}

func (a *App) cvTeamPullMessagesToCanvas(st *cvTeamState) {
	if len(st.rows) == 0 {
		return
	}
	start := max(0, len(st.rows)-5)
	var b strings.Builder
	if strings.TrimSpace(st.ws.data.DocBody) != "" {
		b.WriteString(strings.TrimRight(st.ws.data.DocBody, "\n"))
		b.WriteString("\n\n---\nRecent channel notes:\n")
	}
	for i := start; i < len(st.rows); i++ {
		r := st.rows[i]
		txt := strings.TrimSpace(r.text)
		if txt == "" {
			continue
		}
		author := r.name
		if author == "" {
			author = "Member"
		}
		b.WriteString("- ")
		b.WriteString(author)
		b.WriteString(": ")
		b.WriteString(txt)
		b.WriteString("\n")
	}
	st.ws.data.DocBody = b.String()
	st.wsSave()
}

// ---- 2. Visual Whiteboard Canvas ----

func cvTeamWBColors(p *theme.Palette, col string) (bg, border ui.Color) {
	switch col {
	case "indigo":
		return ui.RGBA(99, 102, 241, .14), ui.RGBA(99, 102, 241, .45)
	case "emerald":
		return ui.RGBA(16, 185, 129, .14), ui.RGBA(16, 185, 129, .45)
	case "rose":
		return ui.RGBA(244, 63, 94, .14), ui.RGBA(244, 63, 94, .45)
	default: // amber
		return ui.RGBA(245, 158, 11, .15), ui.RGBA(245, 158, 11, .45)
	}
}

func (a *App) cvTeamWhiteboardView(c *ui.Context, p *theme.Palette, st *cvTeamState) {
	T := i18n.T
	d := &st.ws.data
	ui.Column(c.Key("tm-wb")).Grow(1).FillWidth().MinHeight(0).Children(func() {
		// Whiteboard toolbar
		ui.Row(c.Key("wb-bar")).FillWidth().Shrink(0).Padding(8.125, 16.25).Gap(6.5).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(.5)).Children(func() {
			ui.TextInputBase(c.Key("wb-in"), &st.ws.newNodeTxt).
				Placeholder(T("team.ws.addSticky", "Add sticky note or architecture box…")).
				PlaceholderColor(p.MutedForeground.Alpha(.6)).
				FontSize(textXs).LineHeight(lhXs).TextColor(p.Foreground).
				Background(p.Background).Border(1, p.Border.Alpha(.6)).Radius(radiusSm).Padding(4.875, 8.125).
				Grow(1).MinWidth(0)
			for _, col := range []string{"amber", "indigo", "emerald", "rose"} {
				col := col
				bg, bd := cvTeamWBColors(p, col)
				dot := ui.ButtonBase(c.Key("col:"+col)).Size(20, 20).Shrink(0).Radius(9999).Background(bg).Border(1.5, bd).Label(col)
				if st.ws.newNodeCol == col {
					dot.Border(2, p.Foreground)
				}
				if dot.Clicked() {
					st.ws.newNodeCol = col
				}
			}
			addLabel := T("team.ws.addNode", "+ Note")
			addBtn := ui.ButtonBase(c.Key("wb-add")).Height(26).Shrink(0).Padding(0, 9.75).Radius(radiusSm).
				Background(p.Primary).AlignItems(ui.Center).Label(addLabel)
			addBtn.Children(func() {
				ui.Text(c, addLabel).FontSize(textXs).FontWeight(500).TextColor(p.PrimaryForeground).SingleLine()
			})
			if addBtn.Clicked() {
				title := strings.TrimSpace(st.ws.newNodeTxt)
				if title == "" {
					title = "Idea #" + strconv.Itoa(len(d.Nodes)+1)
				}
				col := st.ws.newNodeCol
				if col == "" {
					col = "amber"
				}
				x := float32(28 + (len(d.Nodes)%3)*240)
				y := float32(28 + (len(d.Nodes)/3)*150)
				d.Nodes = append(d.Nodes, cvTeamWBNode{
					ID:    st.wsNextID("wb"),
					Title: title,
					Body:  "Drag to position · click → Board to create task",
					X:     x,
					Y:     y,
					Color: col,
				})
				st.ws.newNodeTxt = ""
				st.wsSave()
			}
		})

		// Infinite-feel scrollable board surface with draggable cards
		ui.Scroll(c.Key("wb-scroll")).Grow(1).FillWidth().MinHeight(0).Children(func() {
			surface := ui.Box(c.Key("wb-surface")).FillWidth().MinHeight(560).Background(p.Muted.Alpha(.22))
			surface.Children(func() {
				for i := range d.Nodes {
					idx := i
					n := &d.Nodes[idx]
					bg, bd := cvTeamWBColors(p, n.Color)
					card := ui.Column(c.Key("wbn:"+n.ID)).Absolute().Left(n.X).Top(n.Y).Width(216).MinHeight(104).
						Radius(12).Background(bg).Border(1, bd).Padding(9.75, 11.375).Gap(4.875).Cursor(ui.CursorGrab)
					dx, dy, pressed := card.Dragged()
					switch {
					case pressed && st.ws.dragID != n.ID:
						st.ws.dragID, st.ws.dragOX, st.ws.dragOY, st.ws.dragAccX, st.ws.dragAccY = n.ID, n.X, n.Y, 0, 0
					case pressed && st.ws.dragID == n.ID:
						st.ws.dragAccX += dx
						st.ws.dragAccY += dy
						n.X = max(8, st.ws.dragOX+st.ws.dragAccX)
						n.Y = max(8, st.ws.dragOY+st.ws.dragAccY)
					case !pressed && st.ws.dragID == n.ID:
						st.ws.dragID = ""
						st.wsSave()
					}
					card.Children(func() {
						ui.Row(c.Key("h")).FillWidth().AlignItems(ui.Center).Gap(4.875).Children(func() {
							ui.Text(c, n.Title).Grow(1).Shrink(1).MinWidth(0).FontSize(textSm).FontWeight(600).
								TextColor(p.Foreground).SingleLine().Ellipsis("…").TextAlign(ui.Start)
							del := ui.ButtonBase(c.Key("del")).Size(18, 18).Shrink(0).Radius(radiusSm).
								AlignItems(ui.Center).Justify(ui.Center).Label("Delete " + n.Title)
							del.Children(func() {
								ui.Text(c, "×").FontSize(11).TextColor(p.MutedForeground).SingleLine()
							})
							if del.Clicked() {
								d.Nodes = append(d.Nodes[:idx], d.Nodes[idx+1:]...)
								st.wsSave()
								return
							}
						})
						ui.Text(c, n.Body).FontSize(textXs).LineHeight(1.45).TextColor(p.Foreground.Alpha(.85)).
							TextAlign(ui.Start).FillWidth().Wrap()
						ui.Row(c.Key("f")).FillWidth().Padding(3.25, 0, 0, 0).Justify(ui.End).Children(func() {
							toB := ui.ButtonBase(c.Key("to-b")).Height(20).Padding(0, 6.5).Radius(radiusSm).
								Background(p.Background.Alpha(.7)).AlignItems(ui.Center).Label("Promote " + n.Title)
							toB.Children(func() {
								ui.Text(c, T("team.ws.toBoard", "→ Board")).FontSize(10.5).TextColor(p.Foreground).SingleLine()
							})
							if toB.Clicked() {
								st.wsAddBoardCard(n.Title, "todo", "medium", "@alma")
								st.ws.tab = cvTeamTabBoard
							}
						})
					})
				}
			})
		})
	})
}

// ---- 3. Linear-lite Project Management Board ----

var cvTeamBoardCols = []struct {
	id, label string
}{
	{"todo", "To Do"},
	{"in_progress", "In Progress"},
	{"review", "Review"},
	{"done", "Done"},
}

func (st *cvTeamState) wsAddBoardCard(title, status, priority, assignee string) {
	title = strings.TrimSpace(title)
	if title == "" {
		return
	}
	if status == "" {
		status = "todo"
	}
	if priority == "" {
		priority = "medium"
	}
	if assignee == "" {
		assignee = "@alma"
	}
	st.ws.data.Cards = append(st.ws.data.Cards, cvTeamBoardCard{
		ID:       st.wsNextID("tsk"),
		Title:    title,
		Status:   status,
		Priority: priority,
		Assignee: assignee,
	})
	st.wsSave()
}

func cvTeamBoardMoveStatus(status string, dir int) string {
	for i, col := range cvTeamBoardCols {
		if col.id == status {
			ni := i + dir
			if ni >= 0 && ni < len(cvTeamBoardCols) {
				return cvTeamBoardCols[ni].id
			}
			return status
		}
	}
	return "todo"
}

func (a *App) cvTeamBoardAssignees(st *cvTeamState) []string {
	list := []string{"@alma", "@coder"}
	if st.members != nil {
		if st.members.Organizer.Name != "" {
			list = append(list, st.members.Organizer.Name)
		}
		for _, m := range st.members.Members {
			if m.Name != "" {
				list = append(list, m.Name)
			}
		}
	}
	return list
}

func (a *App) cvTeamBoardView(c *ui.Context, p *theme.Palette, st *cvTeamState) {
	T := i18n.T
	d := &st.ws.data
	assignees := a.cvTeamBoardAssignees(st)
	ui.Column(c.Key("tm-board")).Grow(1).FillWidth().MinHeight(0).Children(func() {
		// Quick-add task bar
		ui.Row(c.Key("bd-bar")).FillWidth().Shrink(0).Padding(8.125, 16.25).Gap(6.5).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(p.Border.Alpha(.5)).Children(func() {
			ui.TextInputBase(c.Key("bd-in"), &st.ws.newTask).
				Placeholder(T("team.ws.addTaskPlaceholder", "New task title (assign to teammate or @alma)…")).
				PlaceholderColor(p.MutedForeground.Alpha(.6)).
				FontSize(textXs).LineHeight(lhXs).TextColor(p.Foreground).
				Background(p.Background).Border(1, p.Border.Alpha(.6)).Radius(radiusSm).Padding(4.875, 8.125).
				Grow(1).MinWidth(0).
				OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyEnter {
						if txt := strings.TrimSpace(k.Text()); txt != "" {
							st.wsAddBoardCard(txt, "todo", "medium", "@alma")
							st.ws.newTask = ""
							k.SetText("")
						}
						return true
					}
					return false
				})
			addLabel := T("team.ws.addTask", "+ Task")
			addBtn := ui.ButtonBase(c.Key("bd-add")).Height(26).Shrink(0).Padding(0, 9.75).Radius(radiusSm).
				Background(p.Primary).AlignItems(ui.Center).Label(addLabel)
			addBtn.Children(func() {
				ui.Text(c, addLabel).FontSize(textXs).FontWeight(500).TextColor(p.PrimaryForeground).SingleLine()
			})
			if addBtn.Clicked() {
				if txt := strings.TrimSpace(st.ws.newTask); txt != "" {
					st.wsAddBoardCard(txt, "todo", "medium", "@alma")
					st.ws.newTask = ""
				}
			}
		})

		// 4 Kanban columns
		ui.Scroll(c.Key("bd-scroll")).Grow(1).FillWidth().MinHeight(0).Children(func() {
			ui.Row(c.Key("bd-cols")).FillWidth().Padding(13, 16.25, 24, 16.25).Gap(11.375).AlignItems(ui.Start).Children(func() {
				for _, col := range cvTeamBoardCols {
					col := col
					var colIdxs []int
					for i := range d.Cards {
						if d.Cards[i].Status == col.id {
							colIdxs = append(colIdxs, i)
						}
					}
					ui.Column(c.Key("col:"+col.id)).Grow(1).Shrink(1).MinWidth(140).Radius(12).
						Background(p.Foreground.Alpha(.03)).Border(1, p.Border.Alpha(.45)).Padding(8.125).Gap(6.5).Children(func() {
						ui.Row(c.Key("head")).FillWidth().AlignItems(ui.Center).Gap(6.5).Padding(0, 3.25, 3.25, 3.25).Children(func() {
							ui.Text(c, col.label).FontSize(textXs).FontWeight(600).TextColor(p.Foreground).Grow(1).SingleLine()
							ui.Text(c, strconv.Itoa(len(colIdxs))).FontSize(11).FontFeatures("tnum").
								TextColor(p.MutedForeground).SingleLine()
						})
						if len(colIdxs) == 0 {
							ui.Text(c, T("team.ws.emptyCol", "No tasks")).FontSize(11).TextColor(p.MutedForeground.Alpha(.6)).
								Padding(6.5, 3.25).TextAlign(ui.Start)
						}
						for _, ci := range colIdxs {
							cardIdx := ci
							card := &d.Cards[cardIdx]
							ui.Column(c.Key("card:"+card.ID)).FillWidth().Radius(9.75).Background(p.Card).
								Border(1, p.Border.Alpha(.55)).Padding(8.125, 9.75).Gap(6.5).Children(func() {
								ui.Text(c, card.Title).FontSize(textXs).FontWeight(500).LineHeight(1.4).
									TextColor(p.Foreground).TextAlign(ui.Start).FillWidth().Wrap()
								ui.Row(c.Key("meta")).FillWidth().AlignItems(ui.Center).Gap(4.875).Children(func() {
									// Assignee cycle pill
									asBtn := ui.ButtonBase(c.Key("as")).Height(20).Padding(0, 6).Radius(radiusSm).
										Background(p.Foreground.Alpha(.06)).AlignItems(ui.Center).Label("Assign " + card.Title)
									asBtn.Children(func() {
										ui.Text(c, card.Assignee).FontSize(10.5).TextColor(p.MutedForeground).SingleLine()
									})
									if asBtn.Clicked() && len(assignees) > 0 {
										next := assignees[0]
										for ai, name := range assignees {
											if name == card.Assignee {
												next = assignees[(ai+1)%len(assignees)]
												break
											}
										}
										d.Cards[cardIdx].Assignee = next
										st.wsSave()
									}
									ui.Spacer(c)
									if col.id != "todo" {
										prev := ui.ButtonBase(c.Key("prev")).Size(20, 20).Radius(radiusSm).
											AlignItems(ui.Center).Justify(ui.Center).Label("Move left " + card.Title)
										if prev.Hovered() {
											prev.Background(p.Foreground.Alpha(.08))
										}
										prev.Children(func() {
											ui.Text(c, "←").FontSize(11).TextColor(p.MutedForeground).SingleLine()
										})
										if prev.Clicked() {
											d.Cards[cardIdx].Status = cvTeamBoardMoveStatus(card.Status, -1)
											st.wsSave()
										}
									}
									if col.id != "done" {
										next := ui.ButtonBase(c.Key("next")).Size(20, 20).Radius(radiusSm).
											AlignItems(ui.Center).Justify(ui.Center).Label("Move right " + card.Title)
										if next.Hovered() {
											next.Background(p.Foreground.Alpha(.08))
										}
										next.Children(func() {
											ui.Text(c, "→").FontSize(11).TextColor(p.MutedForeground).SingleLine()
										})
										if next.Clicked() {
											d.Cards[cardIdx].Status = cvTeamBoardMoveStatus(card.Status, 1)
											st.wsSave()
										}
									}
								})
							})
						}
					})
				}
			})
		})
	})
}
