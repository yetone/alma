package herdr

import (
	"cmp"
	"fmt"
	"os"
	"strings"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/lazyre"
)

// InboxPane is an agent's pane as the inbox looks at it (internal/inbox).
type InboxPane struct {
	ID, Agent, Status string
	// Up is the pane of the main chat this one is nested under, "" for a main
	// chat itself.
	Up string
	// Title is the chat's name as the clients' lists have it.
	Title, Project string
	Cwd            string
	Tab, Workspace string
	// Mesh names its terminal the same on every computer whose hc lists it
	// (MeshOf), "" while that isn't known.
	Mesh string
	// Quota is one that stopped for its limit: every client says so already.
	Quota bool
	// Later is when it comes back by itself, 0 for not put off; LaterAsked is
	// the panes of its chat that asked something when it was.
	Later      int64
	LaterAsked []string
	// DoneAsked is the panes of its chat that asked something when it was
	// marked Done: the user lets those questions be.
	DoneAsked []string
	// Asleep is one put to sleep: idle, whether it was read or not.
	Asleep bool
	// Cut is one whose agent is connecting again: blocked, though it asks
	// nothing and began nothing.
	Cut bool
	// Away is one that isn't in the snapshot now, as it last was: the inbox's
	// own, never InboxPanes'.
	Away bool
}

// Computer is the name of the other computer the pane is on, "" for this one.
func (p *InboxPane) Computer() string { return MachineOf(strings.TrimPrefix(p.ID, "hc:")) }

// InboxPanes reads the agents' panes of the hub's snapshot; false without one.
// The muted ones too: muting stops notifications, and the inbox is where what
// they would have said is found.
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
	_, doneAsked := s.doneAskedNow()
	tabs := tabNames(snap)
	var out []InboxPane
	for _, v := range list {
		p := objOf(v)
		if p == nil || !jsonx.Truthy(p.Val("agent")) {
			continue
		}
		x := InboxPane{ID: jsonx.ToString(p.Val("pane_id")), Agent: strVal(p, "agent"), Status: strVal(p, "agent_status"),
			Tab: strVal(p, "tab_id"), Workspace: strVal(p, "workspace_id"), Cwd: strVal(p, "cwd")}
		if isCoreID(x.ID) {
			x.Mesh, _, _ = MeshOf(fromCoreID(x.ID), strVal(p, "machine_id"))
		}
		x.Up = up[x.ID]
		if x.Up == "" {
			x.Up = strVal(p, "parent_pane_id")
		}
		if x.Up == x.ID {
			x.Up = ""
		}
		x.Asleep = jsonx.Truthy(p.Val("sleeping"))
		x.Cut = p.Val("disconnected") != nil
		x.Quota = p.Val("usage_limit") != nil || s.Runtime != nil && s.Runtime.waitsForLimit(x.ID)
		x.Later = later[x.Tab]
		if x.Later > 0 {
			x.LaterAsked = asked[x.Tab]
		}
		x.DoneAsked = doneAsked[x.Tab]
		for _, w := range asAnyList(ccGet(snap, "workspaces")) {
			if ccGet(w, "workspace_id") == p.Val("workspace_id") {
				x.Project = strVal(objOf(w), "label")
				break
			}
		}
		x.Title = cmp.Or(chatName(p, tabs[x.Tab]), x.Project, jsCapitalize(x.Agent))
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
	_, doneAsked := s.doneAskedNow()
	tabs := tabNames(snap)
	for _, v := range asAnyList(ccGet(snap, "panes")) {
		p := objOf(v)
		if p == nil || !jsonx.Truthy(p.Val("agent")) {
			continue
		}
		status, tab, ws := strVal(p, "agent_status"), strVal(p, "tab_id"), strVal(p, "workspace_id")
		fmt.Fprintf(&b, "%s %s %s %s %s %s %t %d %q", jsonx.ToString(p.Val("pane_id")), strVal(p, "machine_id"), status, tab, ws, strVal(p, "parent_pane_id"),
			p.Val("usage_limit") != nil, later[tab], doneAsked[tab])
		for _, name := range []string{tabs[tab], strVal(p, "label"), strVal(p, "turn_title")} {
			fmt.Fprintf(&b, " %q", name)
		}
		if status != "working" { // one that works may count in it
			b.WriteString(strVal(p, "terminal_title_stripped"))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// CoreID is the permanent id of this computer's own herdr-core: what the Mesh
// of a terminal that lives here begins with. "" while unknown.
func (s *Service) CoreID() string {
	if s.Runtime == nil || s.Runtime.CoreIds == nil {
		return ""
	}
	return s.Runtime.CoreIds.Of("self") // an address with no machine in it
}

// Listed is whether the snapshot has the pane, an agent in it or not.
func (s *Service) Listed(pane string) bool {
	return s.Runtime != nil && s.Runtime.Hub != nil && s.Runtime.PaneSession(pane) != nil
}

// LookedAt is whether Herdr.app showed the user the pane's terminal after at.
func (s *Service) LookedAt(pane string, at int64) bool {
	return s.Runtime != nil && s.Runtime.lookedAt(pane, at)
}

func (rt *Runtime) lookedAt(pane string, at int64) bool {
	if rt.CoreSource == nil {
		return false
	}
	seenAt, terms := rt.CoreSource.seen()
	return terms[strings.TrimPrefix(pane, "hc:")] && int64(seenAt) >= at
}

func tabNames(snap any) map[string]string {
	out := map[string]string{}
	for _, v := range asAnyList(ccGet(snap, "tabs")) {
		if t := objOf(v); t != nil {
			out[strVal(t, "tab_id")] = strVal(t, "label")
		}
	}
	return out
}

var (
	unnamedTab = lazyre.New(`(?i)^(\d+|tab \d+)$`)
	// unnamedTitle is a terminal title that names only the agent, the shell or
	// a path (the desktop's genericTitle, internal/herdr/types.go).
	unnamedTitle = lazyre.New(`(?i)^(lead mode is (on|off) for this conversation.*|<?lead-report>.*|claude( code)?|codex|pi|omp|agy|antigravity|opencode|amp|devin|hermes|codebuddy( code)?|dim|π( - .*)?|zsh|bash|fish|sh|pwsh|powershell|cmd|~.*|/.*|[a-z]:\\.*|.*\.exe( .*)?)$`)
)

// chatName is what the clients' lists call an agent's chat: the name someone
// gave its tab or its pane, the topic in the terminal's title, what the latest
// turn was about; "" for none of these.
func chatName(pane *jsonx.Object, tab string) string {
	said := func(s string) string {
		s = jsonx.TrimJS(s)
		if jsonx.TrimJS(pastePlaceholder.ReplaceAllString(s, "")) == "" {
			return ""
		}
		return s
	}
	if tab = said(tab); tab != "" && !unnamedTab.MatchString(tab) {
		return tab
	}
	if label := said(strVal(pane, "label")); label != "" {
		return label
	}
	if title := said(stripTitleMarks(strVal(pane, "terminal_title_stripped"))); title != "" && !unnamedTitle.MatchString(title) && !shellPromptTitle.MatchString(title) {
		return title
	}
	return said(strVal(pane, "turn_title"))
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
