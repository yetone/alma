package herdr

import (
	"fmt"
	"os"
	"strings"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// InboxPane is an agent's pane as the inbox looks at it (internal/inbox).
type InboxPane struct {
	ID, Agent, Status string
	// Up is the pane of the main chat this one is nested under, "" for a main
	// chat itself.
	Up string
	// Title and Project are the words of its phone notifications.
	Title, Project string
	Cwd            string
	Tab, Workspace string
	Muted          bool
	// Quota is one that stopped for its limit: every client says so already.
	Quota bool
	// Later is when it comes back by itself, 0 for not put off; LaterAsked is
	// the panes of its chat that asked something when it was.
	Later      int64
	LaterAsked []string
}

// InboxPanes reads the agents' panes of the hub's snapshot; false without one.
func (s *Service) InboxPanes() ([]InboxPane, bool) {
	snap := s.snapshotNow()
	if snap == nil {
		return nil, false
	}
	list := asAnyList(ccGet(snap, "panes"))
	up := map[string]string{}
	if s.MainChats != nil {
		for kid, lead := range s.MainChats() {
			up[kid] = lead
		}
	}
	later, asked := s.laterAskedNow()
	var out []InboxPane
	for _, v := range list {
		p := objOf(v)
		if p == nil || !jsonx.Truthy(p.Val("agent")) {
			continue
		}
		x := InboxPane{ID: jsonx.ToString(p.Val("pane_id")), Agent: strVal(p, "agent"), Status: strVal(p, "agent_status"),
			Tab: strVal(p, "tab_id"), Workspace: strVal(p, "workspace_id"), Cwd: strVal(p, "cwd")}
		x.Up = up[x.ID]
		if x.Up == "" {
			x.Up = strVal(p, "parent_pane_id")
		}
		if x.Up == x.ID {
			x.Up = ""
		}
		x.Muted = s.Muted(x.Workspace, x.Tab)
		x.Quota = p.Val("usage_limit") != nil || s.Runtime != nil && s.Runtime.waitsForLimit(x.ID)
		x.Later = later[x.Tab]
		if x.Later > 0 {
			x.LaterAsked = asked[x.Tab]
		}
		turn := ""
		if s.Runtime != nil && s.Runtime.Turns != nil {
			turn = s.Runtime.Turns.TurnTitle(x.ID, 0)
		}
		x.Title, _ = AlertText(AlertFacts{PaneID: x.ID, TabID: x.Tab, WorkspaceID: x.Workspace, Agent: x.Agent, Title: strVal(p, "terminal_title")}, snap, "", turn)
		for _, w := range asAnyList(ccGet(snap, "workspaces")) {
			if ccGet(w, "workspace_id") == p.Val("workspace_id") {
				x.Project = strVal(objOf(w), "label")
				break
			}
		}
		out = append(out, x)
	}
	return out, true
}

// InboxMark changes when something the inbox shows of the panes may have: the
// hub has a new snapshot many times a second while agents work.
func (s *Service) InboxMark() string {
	snap := s.snapshotNow()
	if snap == nil {
		return ""
	}
	var b strings.Builder
	later, _ := s.laterAskedNow()
	for _, v := range asAnyList(ccGet(snap, "panes")) {
		p := objOf(v)
		if p == nil || !jsonx.Truthy(p.Val("agent")) {
			continue
		}
		status, tab, ws := strVal(p, "agent_status"), strVal(p, "tab_id"), strVal(p, "workspace_id")
		fmt.Fprintf(&b, "%s %s %s %s %s %t %t %d", jsonx.ToString(p.Val("pane_id")), status, tab, ws, strVal(p, "parent_pane_id"),
			p.Val("usage_limit") != nil, s.Muted(ws, tab), later[tab])
		if status != "working" { // one that works turns a spinner in it
			b.WriteString(strVal(p, "terminal_title"))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// LastWrote is when a pane's agent last wrote in its session, Unix ms, 0 for
// not known.
func (s *Service) LastWrote(pane string) int64 {
	if s.Runtime == nil || s.Runtime.Transcripts == nil {
		return 0
	}
	t := s.Runtime.Transcripts.For(pane)
	if t.Code != "" || t.Path == "" {
		return 0
	}
	info, err := os.Stat(t.Path)
	if err != nil {
		return 0
	}
	return info.ModTime().UnixMilli()
}
