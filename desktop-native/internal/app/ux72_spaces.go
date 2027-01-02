package app

// ux72. With a dozen projects the sidebar is a long scroll to the one in
// hand. Workspaces group projects under a name: the footer's filter
// (ux42) lists All, then each workspace, then New workspace; picking one
// keeps the list to its projects. While a workspace is picked, the
// projects below it check in or out of it, and a project's own menu
// moves it to a workspace. A project sits in one workspace at most.
//
// Workspaces live in settings.ui.sidebarSpaces as [{id, name, projects}]
// (the servers keep ui's keys as given); which one is picked is this
// window's, like the project scope (nwScopeGet: a second window keeps its
// own, Discord: jym). On a remote chat they are the host's (rcHostUIKeys),
// like its projects: workspaces made on that computer show and are edited
// there (Discord: jym).

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
)

const (
	ux72Key   = "alma:sidebar-space"
	ux72UIKey = "sidebarSpaces"
	// ux72None is the scope of a workspace with no projects yet: it keeps
	// the list to nothing rather than reading as All.
	ux72None = "\x00none"
)

type ux72Space struct {
	ID, Name     string
	Projects     []string
	DefaultBotID string
}

var (
	ux72Active string
	ux72Loaded bool
)

// ux72Spaces are the saved workspaces, in order.
func (a *App) ux72Spaces() []ux72Space {
	u := a.sbUI()
	raw, _ := u[ux72UIKey].([]any)
	var out []ux72Space
	for _, r := range raw {
		m, _ := r.(map[string]any)
		id, _ := m["id"].(string)
		if id == "" {
			continue
		}
		name, _ := m["name"].(string)
		defBot, _ := m["defaultBotId"].(string)
		sp := ux72Space{ID: id, Name: name, DefaultBotID: strings.TrimSpace(defBot)}
		ps, _ := m["projects"].([]any)
		for _, p := range ps {
			if s, ok := p.(string); ok && s != "" {
				sp.Projects = append(sp.Projects, s)
			}
		}
		out = append(out, sp)
	}
	return out
}

func (a *App) ux72Save(sps []ux72Space) {
	raw := make([]any, 0, len(sps))
	for _, sp := range sps {
		ps := make([]any, 0, len(sp.Projects))
		for _, p := range sp.Projects {
			ps = append(ps, p)
		}
		entry := map[string]any{"id": sp.ID, "name": sp.Name, "projects": ps}
		if sp.DefaultBotID != "" {
			entry["defaultBotId"] = sp.DefaultBotID
		}
		raw = append(raw, entry)
	}
	a.sbSaveUI(map[string]any{ux72UIKey: raw})
	a.ux72Changed()
}

func (a *App) ux72Changed() {
	a.sbTouch()
	if a.win != nil {
		a.win.Invalidate()
	}
}

// ux72Cur is the picked workspace, nil for none (or one of another computer's).
func (a *App) ux72Cur() *ux72Space {
	_, active := a.nwScopeGet() // nw_window.go: each window has its own
	if active == "" {
		return nil
	}
	for _, sp := range a.ux72Spaces() {
		if sp.ID == active {
			return &sp
		}
	}
	return nil
}

// ux72Scopes are the picked workspace's projects that still exist and
// are not archived, and whether one is picked.
func (a *App) ux72Scopes() ([]string, bool) {
	sp := a.ux72Cur()
	if sp == nil {
		return nil, false
	}
	var out []string
	for _, id := range sp.Projects {
		if a.sbWsLive(id) {
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		return []string{ux72None}, true
	}
	return out, true
}

// ux72Select picks workspace id, "" for none; any one-off project filter
// goes.
func (a *App) ux72Select(id string) {
	a.nwScopeSet("", id)
	a.cmpBotHomeReset()
	a.ux72Changed()
}

// ux72Create adds a workspace named name and picks it.
func (a *App) ux72Create(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	id := "sp" + strconv.FormatInt(time.Now().UnixNano(), 36)
	a.ux72Save(append(a.ux72Spaces(), ux72Space{ID: id, Name: name}))
	a.ux72Select(id)
	return id
}

func (a *App) ux72Rename(id, name string) {
	name = strings.TrimSpace(name)
	if name == "" {
		return
	}
	sps := a.ux72Spaces()
	for i := range sps {
		if sps[i].ID == id {
			sps[i].Name = name
		}
	}
	a.ux72Save(sps)
}

// ux72SetBot binds a default custom bot ("" to clear) to workspace id.
func (a *App) ux72SetBot(id, botID string) {
	botID = strings.TrimSpace(botID)
	sps := a.ux72Spaces()
	changed := false
	for i := range sps {
		if sps[i].ID == id {
			if sps[i].DefaultBotID != botID {
				sps[i].DefaultBotID = botID
				changed = true
			}
		}
	}
	if changed {
		a.ux72Save(sps)
		if cur := a.ux72Cur(); cur != nil && cur.ID == id {
			a.cmpBotHomeReset()
		}
	}
}

// ux72DefaultBotID resolves the bound enabled custom bot for wsID (or the
// currently picked workspace when wsID belongs to none).
func (a *App) ux72DefaultBotID(wsID string) string {
	var cand string
	foundSpace := false
	if wsID != "" {
		root := a.ux39Root(wsID)
		if spID := a.ux72SpaceOf(root); spID != "" {
			foundSpace = true
			for _, sp := range a.ux72Spaces() {
				if sp.ID == spID {
					cand = sp.DefaultBotID
					break
				}
			}
		}
	}
	if !foundSpace {
		if cur := a.ux72Cur(); cur != nil {
			cand = cur.DefaultBotID
		}
	}
	if cand == "" {
		return ""
	}
	if b := a.botByID(cand); b != nil && b.Enabled && !b.IsDefault {
		return b.ID
	}
	return ""
}

// ux72Delete drops workspace id; its projects stay, under All.
func (a *App) ux72Delete(id string) {
	sps := a.ux72Spaces()
	out := sps[:0]
	for _, sp := range sps {
		if sp.ID != id {
			out = append(out, sp)
		}
	}
	if _, active := a.nwScopeGet(); active == id {
		a.ux72Select("")
	}
	a.ux72Save(out)
}

// ux72SpaceOf is the workspace project id sits in, "" for none.
func (a *App) ux72SpaceOf(project string) string {
	for _, sp := range a.ux72Spaces() {
		for _, p := range sp.Projects {
			if p == project {
				return sp.ID
			}
		}
	}
	return ""
}

// ux72Move puts project in workspace to ("" for none), out of any other.
func (a *App) ux72Move(project, to string) {
	sps := a.ux72Spaces()
	for i := range sps {
		ps := sps[i].Projects[:0:0]
		for _, p := range sps[i].Projects {
			if p != project {
				ps = append(ps, p)
			}
		}
		if sps[i].ID == to {
			ps = append(ps, project)
		}
		sps[i].Projects = ps
	}
	a.ux72Save(sps)
}

// ux72Toggle checks project in or out of the picked workspace.
func (a *App) ux72Toggle(project string) {
	sp := a.ux72Cur()
	if sp == nil {
		return
	}
	if a.ux72SpaceOf(project) == sp.ID {
		a.ux72Move(project, "")
	} else {
		a.ux72Move(project, sp.ID)
	}
}

// ux72Joined files a project just added into the picked workspace.
func (a *App) ux72Joined(project string) {
	if sp := a.ux72Cur(); sp != nil && project != "" {
		a.ux72Move(project, sp.ID)
	}
}

// ux72Adopt files a chat just started while a workspace is picked into
// it: the chat's project, or Uncategorized for none, joins the workspace
// when it sits in no workspace yet. A new workspace starts empty, so its
// first chat (no project) landed in Uncategorized, which the workspace
// leaves out, and vanished from the list it was started in (Discord: jym,
// 新建工作区后新建对话落不进这个工作区). A project already in another
// workspace stays there.
func (a *App) ux72Adopt(t *api.Thread) {
	sp := a.ux72Cur()
	if sp == nil || t == nil {
		return
	}
	id := sbUncat
	if t.WorkspaceID != nil && *t.WorkspaceID != "" && a.sbWorkspace(*t.WorkspaceID) != nil {
		id = a.ux39Root(*t.WorkspaceID)
	}
	if a.ux72SpaceOf(id) == "" {
		a.ux72Move(id, sp.ID)
	}
}

// ux72Count is the label of how many listed projects sp holds; an
// archived one stays filed (it comes back if unarchived) but is not
// counted.
func (a *App) ux72Count(sp ux72Space) string {
	n := 0
	for _, id := range sp.Projects {
		if a.sbWsLive(id) {
			n++
		}
	}
	return fmt.Sprint(n)
}
