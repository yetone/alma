package app

// The artifacts dock in a herdr chat: the same dock as an Alma thread's
// (artifacts_*.go), on the folder the chat's pane runs in. A herdr chat has
// no Alma thread, so the dock keeps a second artState for the herdr page
// (artS picks it there), owned by "hd:<host>:<pane>" where a thread's is
// owned by its id. The folder's workspace comes from POST
// /api/workspaces/resolve-path on the pane's computer: its git top level,
// so a chat in a worktree shows that worktree. A remembered computer's
// panes go through its tunnel, with a client of their own (s.client).
//
// Files, Commit, Terminal and Browser read the workspace as for a thread.
// Changes, which for a thread lists its file writes, lists what the chat's
// own tool calls wrote and edited, and Outputs the files and subagents its
// tool calls made. Terminal has the agent's own terminal first (hd_term.go).
// Side chats are about the session (ux34_side_agent.go).
// Tools and Mentions are thread things, left out. The dock opens from the
// rail, as a thread's.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

var artHdStates = map[*App]*artState{} // under artStatesMu

// artHdMode is whether the dock on screen is a herdr chat's: the herdr page,
// no thread routed.
// A side chat drawn in that dock has its own thread routed meanwhile (sideHd,
// ux34DockTab).
// A dock App (ux34_side_home.go) has no other page.
func (a *App) artHdMode() bool {
	return a.rc.dock || a.sideHd != "" || a.current == "" && a.hdsOn()
}

// artIsHd is whether a dock owner is a herdr pane.
func artIsHd(owner string) bool { return strings.HasPrefix(owner, "hd:") }

func artHdOwnerOf(sel *hdcSel) string { return "hd:" + sel.HostID + ":" + sel.Pane.ID }

// artOwner is what the dock on screen belongs to: the thread, or on the
// herdr page the selected pane ("" with none, or a pane without a folder).
func (a *App) artOwner() string {
	if a.rc.dock {
		return a.rc.parent.artOwner()
	}
	if a.sideHd != "" {
		return a.sideHd
	}
	if a.current != "" {
		return a.current
	}
	if !a.hdsOn() {
		return ""
	}
	if sel := a.hdcSelection(); sel != nil && sel.Pane.Cwd != "" {
		return artHdOwnerOf(sel)
	}
	return ""
}

// cl is the client s's workspace is reached through.
func (s *artState) cl(a *App) *api.Client {
	if s.client != nil {
		return s.client
	}
	return a.client
}

// artCl is the client the dock's workspace is reached through: a remote
// herdr pane's computer, else this one's.
func (a *App) artCl() *api.Client {
	if s := a.artS(); s.client != nil {
		return s.client
	}
	return a.client
}

// artSide is the computer s's paths are on (rc_files.go): a remote herdr
// pane's, reached through s.client, else the chat's (rcSide).
func (a *App) artSide(s *artState) rcSide {
	if s == nil || !s.hd || s.client == nil {
		return a.rcSide()
	}
	if s.hdSide.cl == s.client {
		return s.hdSide
	}
	host := artHdHost(s.threadID)
	name := host
	if sel := a.hdcSelection(); sel != nil && sel.HostID == host && sel.HostName != "" {
		name = sel.HostName
	}
	return rcSide{remote: true, cl: s.client, host: host, name: name}
}

// hdcSide is the computer the selected herdr chat's paths are on: another
// one's (hdcSel.far), else this one. Without a way there, reads fail and say
// so (sideFileError) rather than open this computer's file of the same name.
func (a *App) hdcSide() rcSide {
	sel := a.hdcSelection()
	if !sel.far() {
		return a.rcSide()
	}
	s := a.artSFor(true)
	cl, _ := a.artHdClient(s, sel)
	return a.hdcSideOf(s, sel, cl)
}

// apClientFor is the client whose server u is on (ap_server.go): this
// computer's, or a remote herdr pane's (dock client or herdr chat backend).
// A machine's is behind the server that has it, on a path below its own
// (hd_far.go), so the longest base is the one. Else this computer's, which
// the preview server then refuses, as it did any other URL.
func (a *App) apClientFor(u string) *api.Client {
	var best *api.Client
	on := func(c *api.Client) {
		if c != nil && c.Base != "" && strings.HasPrefix(u, c.Base+"/") && (best == nil || len(c.Base) > len(best.Base)) {
			best = c
		}
	}
	on(a.client)
	artStatesMu.Lock()
	s := artHdStates[a.artHost()]
	artStatesMu.Unlock()
	if s != nil {
		if s.hdMach != nil {
			on(s.hdMach.cl)
		}
		for _, c := range s.hdClients {
			on(c)
		}
	}
	chat := func(cb *herdr.ChatBackend) {
		if cb == nil {
			return
		}
		hc := cb.HTTP
		if hc == nil {
			hc = http.DefaultClient
		}
		on(&api.Client{Base: cb.Base, HTTP: hc})
	}
	if sel := a.hdcSelection(); sel != nil {
		chat(sel.Backend)
	}
	hdGlueMu.Lock()
	g := hdGlues[a]
	hdGlueMu.Unlock()
	if g != nil {
		for _, cb := range g.chat {
			chat(cb)
		}
	}
	if best == nil {
		return a.client
	}
	return best
}

// artHdHost is the host of a herdr dock owner "hd:<host>:<pane>" (a pane's
// id can have ":" in it, a host's has none).
func artHdHost(owner string) string {
	host, _, _ := strings.Cut(strings.TrimPrefix(owner, "hd:"), ":")
	return host
}

// artHdNew is the herdr page's dock state. The chat on screen brings its own
// open or closed and its tab (artHdSwitch).
func artHdNew() *artState {
	s := &artState{hd: true, tab: artTabFiles, width: artDefaultWidth, explorerW: artExplorerDefault}
	s.railPinned = artPrefBool("alma:artifact-rail-pinned", true)
	// The one switch all the chats shared, and the panel before it.
	artPrefDel("herdr.artifactDock")
	artPrefDel("herdr.outputsPanel")
	return s
}

// artHdBind is artBind for a herdr pane: the pane's folder's workspace.
func (a *App) artHdBind(owner string) {
	s := a.artS()
	sel := a.hdcSelection()
	if !s.hd || sel == nil || artHdOwnerOf(sel) != owner || sel.Pane.Cwd == "" {
		return
	}
	cl, err := a.artHdClient(s, sel)
	if err != nil {
		s.hdErr = i18n.T("artifactsUi.hdUnavailable", "This chat's folder can't be opened from here.")
		return
	}
	if s.hdFarNone(sel) {
		// No Alma on that machine: its folder is only listed and read,
		// through the host's hc (hd_machine_files.go).
		s.bindSeq++
		s.binding, s.bindTried = false, time.Now()
		a.artHdReadOnly(s, owner, sel, cl)
		return
	}
	if m := s.hdMach; m == nil || m.owner != owner || sel.Machine == "" {
		s.hdMach, s.hdErr = nil, ""
	} // else the folder stays on screen to read while the whole dock is asked for
	c := cl
	if c == nil {
		c = a.client
	}
	s.bindSeq++
	seq := s.bindSeq
	s.binding, s.bindTried = true, time.Now()
	if s.threadID != owner {
		s.hdTrees, s.hdTreesWS = nil, "" // the chat before's project's
	}
	if hs := a.hdcSt(); hs.store != nil && hs.key == sel.HostID+":"+sel.Pane.ID {
		a.artHdWork(s, sel, hs.store.State())
	}
	cwd := a.artHdDir(s, sel) // hd_workdir.go: the worktree the agent went on in
	host := sel.computer()    // a remote pane: its browser tabs go through it
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
		defer cancel()
		ws, err := c.ArtWorkspaceForPath(ctx, cwd)
		a.update(func() {
			if s.bindSeq != seq {
				return
			}
			s.binding = false
			if a.artS() != s {
				// An Alma chat is on screen, with a dock of its own: this
				// one is bound on coming back (artHealBinding).
				s.bindTried = time.Time{}
				return
			}
			if err != nil || ws == nil || ws.ID == "" {
				var he *api.Error
				noAlma := sel.Machine != "" && hdFarNoAlma(err)
				gone := !noAlma && errors.As(err, &he) && (he.Status == 404 || he.Status == 400)
				if cwd != sel.Pane.Cwd && gone {
					// The worktree is gone (removed when the work was done): the pane's folder.
					if s.hdBad == nil {
						s.hdBad = map[string]bool{}
					}
					s.hdBad[cwd] = true
					a.artHdBind(owner)
					return
				}
				if gone {
					// The folder is gone, or the computer's Alma predates the route.
					// Still keep the pane's client and owner so absolute file links
					// on this computer can preview in the Files tab (artifacts_dock.go).
					a.artWorkspaceLeft()
					s.hdMach = nil
					s.threadID, s.client, s.hdSide = owner, cl, a.hdcSideOf(s, sel, cl)
					s.wsID, s.wsPath, s.wsRemoteHostID = "", "", ""
					a.bpSetHost(owner, host) // its own browser strip's (stripID)
					s.hdErr = i18n.T("artifactsUi.hdUnavailable", "This chat's folder can't be opened from here.")
					return
				}
				if sel.Machine != "" {
					// Its Alma isn't there or didn't answer: read-only until
					// it does (artHealBinding).
					s.hdFarSaw(sel, err)
					a.artHdReadOnly(s, owner, sel, cl)
					return
				}
				a.artA3BindRetry(owner, seq)
				return
			}
			s.hdFarSaw(sel, nil)
			if m := s.hdMach; m != nil && m.owner == owner && m.view.path != "" && s.files.pending == "" {
				s.files.pending = m.view.path // the file being read stays open
			}
			s.hdMach, s.hdErr = nil, ""
			same := s.wsID == ws.ID && s.client == cl
			s.threadID, s.hdCwd = owner, cwd
			a.bpSetHost(ws.ID, host)
			a.artHdLanded(s, ws.ID) // hd_dock_keep.go
			if same {
				// Another chat in the same folder: the files are the same,
				// the terminals are this chat's own.
				s.term.bind(a, s)
				if s.hdTreesWS != ws.ID {
					a.artHdLoadTrees(s, ws.ID)
				}
				return
			}
			a.artWorkspaceLeft()
			s.client, s.hdSide = cl, a.hdcSideOf(s, sel, cl)
			s.wsID, s.wsPath = ws.ID, ws.Path
			if ws.RemoteHostID != nil {
				s.wsRemoteHostID = *ws.RemoteHostID
			} else {
				s.wsRemoteHostID = ""
			}
			s.wsArtifacts, s.wsHidden = false, false
			s.git, s.fileWrites, s.preview = nil, nil, nil
			s.hdWritesSig = 0
			s.hdTrees, s.hdTreesWS = nil, ""
			a.artHdLoadTrees(s, ws.ID) // hd_workdir.go
			s.pollAt = time.Time{}
			a.artWatch(ws.ID)
			a.artWorkspaceBound()
		})
	}()
}

// artHdTab is whether a tab is in a herdr chat's dock.
func artHdTab(id string) bool {
	return id != artTabMentions
}

// artHdFrame keeps the Changes tab's rows, the chat's own writes and
// edits, in step with the chat (worked out again only when its tool calls
// change).
func (a *App) artHdFrame() {
	s := a.artS()
	if !s.hd || s.threadID == "" || s.threadID != a.artOwner() {
		return
	}
	hs := a.hdcSt()
	sel := a.hdcSelection()
	if sel == nil || hs.store == nil || hs.key != sel.HostID+":"+sel.Pane.ID {
		return
	}
	if sel.Machine != "" && !s.binding && time.Since(s.bindTried) >= artHealEvery {
		// This computer's server moved, and the way to the machine with it.
		if cl, err := a.artHdClient(s, sel); err == nil && cl != s.client {
			a.artHdBind(s.threadID)
		}
	}
	cs := hs.store.State()
	a.artHdFollow(s, sel, cs) // hd_workdir.go
	items := cs.Items
	sig := outSig(0, s.threadID+"\x00"+sel.Pane.Cwd, len(items))
	for i := range items {
		if it := &items[i]; it.Kind == herdr.KindTool && it.Tool != nil {
			n := len(it.Tool.Input) * 4
			if it.Tool.Done {
				n += 2
			}
			if it.Tool.IsError {
				n++
			}
			sig = outSig(sig, it.ID, n)
		}
	}
	if s.hdWritesSig == sig && s.fileWrites != nil {
		return
	}
	s.hdWritesSig = sig
	s.fileWrites = artHdWrites(items, sel.Pane.Cwd, sel.home())
	s.diff.loaded = true
}

// artHdChange is a ThreadFileChange row, as the Changes tab reads them.
type artHdChange struct {
	Type            string  `json:"type"`
	FilePath        string  `json:"filePath"`
	Content         string  `json:"content,omitempty"`
	PreviousContent *string `json:"previousContent"`
	BytesWritten    int     `json:"bytesWritten,omitempty"`
	OldString       string  `json:"oldString,omitempty"`
	NewString       string  `json:"newString,omitempty"`
	ToolCallID      string  `json:"toolCallId"`
}

// artHdWrites is a herdr chat's file writes and edits: every Write, Edit,
// MultiEdit and apply_patch hunk that did not fail, oldest first, paths
// resolved against the chat's folder. Never nil: an empty list is a
// fetched "No file changes".
func artHdWrites(items []herdr.ChatItem, cwd, home string) []json.RawMessage {
	out := []json.RawMessage{}
	put := func(ch artHdChange) {
		if p := hdcResolvePath(ch.FilePath, cwd, home); p != "" {
			ch.FilePath = p
		}
		if b, err := json.Marshal(ch); err == nil {
			out = append(out, b)
		}
	}
	for i := range items {
		it := &items[i]
		if it.Kind != herdr.KindTool || it.Tool == nil || it.Tool.IsError {
			continue
		}
		t := it.Tool
		path := herdr.ChatFirstString("file_path", t.Input)
		if path == "" {
			path = herdr.ChatFirstString("path", t.Input)
		}
		id := t.ID
		if id == "" {
			id = it.ID
		}
		switch strings.ToLower(t.Name) {
		case "write":
			if path == "" {
				continue
			}
			content, _ := hdcStr(t.Input["content"])
			put(artHdChange{Type: "write", FilePath: path, Content: content, BytesWritten: len(content), ToolCallID: id})
		case "edit":
			if path == "" {
				continue
			}
			o, _ := hdcStr(t.Input["old_string"])
			n, _ := hdcStr(t.Input["new_string"])
			put(artHdChange{Type: "edit", FilePath: path, OldString: o, NewString: n, ToolCallID: id})
		case "multiedit":
			if path == "" {
				continue
			}
			edits, _ := t.Input["edits"].([]any)
			for j, e := range edits {
				m, _ := e.(map[string]any)
				o, _ := hdcStr(m["old_string"])
				n, _ := hdcStr(m["new_string"])
				put(artHdChange{Type: "edit", FilePath: path, OldString: o, NewString: n, ToolCallID: id + "#" + itoa(j)})
			}
		case "apply_patch":
			var h hdcChanges
			for _, v := range t.Input {
				if s, ok := v.(string); ok && strings.Contains(s, "*** Begin Patch") {
					h.patch(s)
				}
			}
			for _, f := range h.files {
				for j, ch := range f.changes {
					put(artHdChange{Type: "edit", FilePath: f.path, OldString: ch.old, NewString: ch.new, ToolCallID: id + "#" + f.path + "#" + itoa(j)})
				}
			}
		}
	}
	return out
}

// artHdMention is "Mention in chat" in a herdr chat's dock: @path into the
// chat's composer, relative to the chat's folder when inside it.
func (a *App) artHdMention(s *artState, rel string) bool {
	if !s.hd {
		return false
	}
	sel := a.hdcSelection()
	if sel == nil || artHdOwnerOf(sel) != s.threadID {
		return true
	}
	p := hdcRelPath(rcJoin(s.gitRoot(), rel), sel.Pane.Cwd)
	d := a.hdcSt().draft(sel.HostID + ":" + sel.Pane.ID)
	d.text = outMention(d.text, p)
	d.caret, d.focus = len([]rune(d.text)), true
	return true
}

// artHdUnavailable stands where "Preparing workspace…" would, once the
// pane's folder could not be resolved.
func (a *App) artHdUnavailable(c *ui.Context, p *theme.Palette, msg string) {
	ui.Column(c).Grow(1).FillWidth().AlignItems(ui.Center).Justify(ui.Center).Padding(13).Children(func() {
		ui.Text(c, msg).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).TextAlign(ui.Center)
	})
}

// artHdSend sends text to the herdr chat owner is: false, and the user
// told, when that chat is gone.
func (a *App) artHdSend(owner, text string) bool { return a.artHdSendThen(owner, text, nil) }

// artHdSendThen is artHdSend with failed run once the send fails. The
// draft is not the message: what is being typed stays where it is
// (hdcPrompt), and a send of the composer's still in flight does not
// swallow this one. A failure says why, and leaves the text in an empty
// composer to be sent again.
func (a *App) artHdSendThen(owner, text string, failed func()) bool {
	sel := a.hdcSelection()
	if sel == nil || sel.Backend == nil || artHdOwnerOf(sel) != owner {
		a.showError(i18n.T("herdr.dock.chatGone", "That Herdr chat is no longer open, so nothing was added."))
		return false
	}
	hs := a.hdcSt()
	ps, key := hs.pane(sel), sel.HostID+":"+sel.Pane.ID
	a.hdcPrompt(ps, text, false, func(err error) {
		if err == nil {
			return
		}
		a.showError(i18n.T("herdr.dock.sendFailed", "Couldn't send it to the agent: {{error}}", "error", err.Error()))
		if d := hs.draft(key); strings.TrimSpace(d.text) == "" && len(d.atts) == 0 && d.quote == nil {
			d.text, d.caret = text, utf8.RuneCountInString(text)
		}
		if failed != nil {
			failed()
		}
	})
	return true
}

// artGenerating is whether the dock's owner is at work: the thread's
// generation, or the herdr pane's agent working.
func (a *App) artGenerating(owner string) bool {
	if !artIsHd(owner) {
		return a.generating[owner]
	}
	sel := a.hdcSelection()
	return sel != nil && artHdOwnerOf(sel) == owner && sel.Pane.AgentStatus == "working"
}

// artHdTerm is a herdr chat that has had terminals in its dock.
type artHdTerm struct {
	host, machine, pane string
	client              *api.Client // nil: a.client
}

// artHdTermUsed notes that the chat s is bound to has terminals, so they
// are killed once the chat is closed (artHdReap).
func (a *App) artHdTermUsed(s *artState) {
	if !s.hd || !artIsHd(s.threadID) {
		return
	}
	sel := a.hdcSelection()
	if sel == nil || artHdOwnerOf(sel) != s.threadID {
		return
	}
	if s.hdTerms == nil {
		s.hdTerms = map[string]artHdTerm{}
	}
	s.hdTerms[s.threadID] = artHdTerm{host: sel.HostID, machine: sel.Machine, pane: sel.Pane.ID, client: s.client}
}

// artHdOwnRows is a herdr chat's terminals in its folder's workspace: a
// pane id a later herdr gave a chat in another folder does not bring the
// earlier chat's shells along.
func artHdOwnRows(rows []api.ArtTerminalSession, ws string) []api.ArtTerminalSession {
	out := rows[:0:0]
	for _, r := range rows {
		if r.WorkspaceID == "" || r.WorkspaceID == ws {
			out = append(out, r)
		}
	}
	return out
}

const artHdReapEvery = 2 * time.Second

// artHdReap kills the terminals of herdr chats that are gone: a pane its
// computer's live snapshot no longer has. Switching chats only drops the
// sockets (artTermState.leave), as for threads; closing one ends its shells.
func (a *App) artHdReap() {
	s := a.artS()
	if !s.hd || len(s.hdTerms) == 0 || a.hds.reg == nil || time.Since(s.hdReapAt) < artHdReapEvery {
		return
	}
	s.hdReapAt = time.Now()
	for owner, t := range s.hdTerms {
		run := a.hds.reg.Running(t.host)
		if run == nil {
			continue
		}
		st := run.State()
		if !st.Live || st.Snapshot.FindPane(t.pane) != nil {
			continue
		}
		if t.machine != "" && !slices.ContainsFunc(st.Snapshot.Workspaces, func(w herdr.Workspace) bool { return w.Machine == t.machine }) {
			continue // the machine is away and its chats with it: they aren't closed
		}
		delete(s.hdTerms, owner)
		c := t.client
		if c == nil {
			c = a.client
		}
		if c == nil {
			continue
		}
		if s.threadID == owner {
			s.term.closeAll()
		}
		go func() {
			ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
			defer cancel()
			rows, err := c.ArtTerminalSessions(ctx, "", owner)
			if err != nil {
				return
			}
			for _, r := range rows {
				_ = c.ArtTerminalKill(ctx, r.ID)
			}
		}()
	}
}
