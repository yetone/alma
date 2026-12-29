package app

import (
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// artConv is the conversation the artifacts dock's actions act on: an Alma
// thread, or the herdr chat whose dock it is (hd_art.go). Every action of
// the dock that puts something in the chat — a file's mention or
// reference, a quote, an ask, an element pick, a design edit, a message to
// the agent — goes through it, so it lands in the composer on screen.
//
// On the herdr page there is no Alma thread (a.current is ""): an action
// that wrote to "the thread" there wrote to the home page's invisible
// draft, or started a new Alma chat, and the click looked like it did
// nothing (2026-11-30). In a herdr chat each action goes to the pane's own
// composer or agent; one a herdr chat cannot do is shown disabled with the
// reason (supports), never run against something else.
type artConv struct {
	a     *App
	s     *artState
	owner string    // the dock's owner: a thread id, or "hd:host:pane"
	hd    *hdcDraft // the herdr chat's composer; nil for an Alma thread
}

// artConv is the dock's conversation now.
func (a *App) artConv() artConv { return a.artConvOf(a.artS()) }

// artConvOf is the conversation of the dock state s (a row menu's).
func (a *App) artConvOf(s *artState) artConv {
	x := artConv{a: a, s: s, owner: a.artOwner()}
	if s.hd {
		x.owner = s.threadID
	}
	if x.herdr() {
		if sel := a.hdcSelection(); sel != nil && artHdOwnerOf(sel) == x.owner {
			x.hd = a.hdcSt().draft(sel.HostID + ":" + sel.Pane.ID)
		}
	}
	return x
}

// chatComposerFocus focuses the input for the chat on screen (F6, ⌘L): on
// the herdr page that is the selected pane's terminal while Terminal view is
// shown, otherwise its composer. The Alma composer's request would wait in a
// hidden chat when a Herdr terminal owns the main pane.
func (a *App) chatComposerFocus() {
	if !a.artHdMode() {
		a.f6.cmpReq = true // composer.go
		return
	}
	if sel := a.hdcSelection(); sel != nil {
		if a.hdcMainShowsScreen(sel) {
			if tp := a.hdtPaneOf(sel); tp != nil {
				a.hdtScreenFor(tp).focusReq = true
			}
			return
		}
		a.hdcSt().draft(sel.HostID + ":" + sel.Pane.ID).focus = true
		if b := a.bpS(); a.bpFocusActive() { // the filled dock's floating one
			b.fcExpanded, b.fcHidden = true, false
		}
	}
}

// herdr is whether the dock belongs to a herdr chat. Its composer may be
// gone (the pane closed under it): hd is nil then, and the actions say so.
func (x artConv) herdr() bool { return x.s.hd || artIsHd(x.owner) }

// client is the computer the dock's workspace is on: a remote herdr
// pane's computer, or this one.
func (x artConv) client() *api.Client { return x.s.cl(x.a) }

// artAct is a dock action that not every conversation can do.
type artAct int

const (
	artActAnnotate       artAct = iota // Mermaid / image Annotate & Edit
	artActDeleteWorktree               // the merged PR's Delete worktree
	artActArchiveThread                // the merged PR's Delete and archive thread
)

// supports is whether the conversation can do act, and if not, why — the
// disabled control's tooltip. Nothing here is ever emulated: a herdr chat
// does not delete the worktree its agent works in, nor archive Alma chats
// it has nothing to do with.
func (x artConv) supports(act artAct) (bool, string) {
	if !x.herdr() {
		return true, ""
	}
	switch act {
	case artActAnnotate:
		return false, i18n.T("herdr.dock.noAnnotate", "Annotate & Edit is for Alma chats: it redraws the image with Alma's model and posts it to the thread. A Herdr agent has no Alma thread to post to.")
	case artActDeleteWorktree:
		return false, i18n.T("herdr.dock.noDeleteWorktree", "Not in a Herdr chat: the agent is working in this worktree. Remove it from a terminal once the agent is done with it.")
	case artActArchiveThread:
		return false, i18n.T("herdr.dock.noArchiveThread", "Not in a Herdr chat: it has no Alma conversations to archive, and its worktree is where the agent works.")
	}
	return true, ""
}

// gone tells that the herdr chat the dock was for has no composer any
// more (its pane closed or another one opened): the action did nothing.
func (x artConv) gone() {
	x.a.showError(i18n.T("herdr.dock.chatGone", "That Herdr chat is no longer open, so nothing was added."))
}

// hdPath is a workspace path as the herdr pane's agent reads it: relative
// to the pane's folder when inside it, else absolute.
func (x artConv) hdPath(rel string) string {
	abs := rcJoin(x.s.wsPath, rel)
	if sel := x.a.hdcSelection(); sel != nil {
		return hdcRelPath(abs, sel.Pane.Cwd)
	}
	return abs
}

// mention is the file tree's "Mention in chat": a reference chip in an
// Alma composer, "@path " in a herdr one.
func (x artConv) mention(n *api.ArtFileNode) {
	if !x.herdr() {
		x.a.w1ReferenceInChat(x.s, n) // w1_explorer.go
		return
	}
	if x.hd == nil {
		x.gone()
		return
	}
	p := x.hdPath(n.Path)
	if n.Type == "directory" && !strings.HasSuffix(p, "/") {
		p += "/"
	}
	x.hd.text = outMention(x.hd.text, p)
	x.hd.caret, x.hd.focus = utf8.RuneCountInString(x.hd.text), true
	x.a.hdQuoteShowChat()
}

// reference is the file tree's "Add as reference": a scratch reference on
// an Alma thread; in a herdr chat, which has none, the path as an
// attachment tile the agent reads itself (hdQuoteAttach).
func (x artConv) reference(n *api.ArtFileNode) {
	if !x.herdr() {
		x.a.apAddFileScratch(x.s, n) // ap_scratch.go
		return
	}
	if x.hd == nil {
		x.gone()
		return
	}
	name := n.Name
	if n.Type == "directory" {
		name += "/"
	}
	x.a.hdQuoteAttach(x.hd, x.hdPath(n.Path), name)
}

// quote is a passage quoted into the reply: Alma's quote card over its
// composer, or the herdr composer's.
func (x artConv) quote(q *tkQuote) {
	if q == nil {
		return
	}
	if !x.herdr() {
		x.a.tk.quote = q
		x.a.tk.quoteFocus = true
		return
	}
	if x.hd == nil {
		x.gone()
		return
	}
	x.a.hdQuoteFile(x.hd, q)
}

// ask is a request made from the dock (a selection action, a design
// edit): sent at once when nothing is typed, else put under the draft so
// it goes with it.
func (x artConv) ask(text string) {
	if x.hd == nil {
		x.gone()
		return
	}
	x.a.hdQuoteAsk(x.hd, text)
}

// stage puts text and images (already cut, PNG) in the herdr composer,
// under what is typed, for the user to send: an element pick from the
// browser, whose screenshots go up to the pane's computer as the
// composer's own attachments do.
func (x artConv) stage(text string, pngs map[string][]byte) {
	if x.hd == nil {
		x.gone()
		return
	}
	d := x.hd
	if sel := x.a.hdcSelection(); sel != nil && len(pngs) > 0 {
		var files []hdcFile
		for name, b := range pngs {
			files = append(files, hdcFile{name: name, data: b, mime: "image/png", size: int64(len(b))})
		}
		x.a.hdcAttach(x.a.hdcSt().pane(sel), d, files)
	}
	d.text = strings.TrimRight(d.text, " \t\r\n")
	if d.text != "" {
		d.text += "\n\n"
	}
	d.text += text
	d.caret, d.focus = utf8.RuneCountInString(d.text), true
	x.a.hdQuoteShowChat()
	x.a.showSuccess(i18n.T("herdr.dock.staged", "Added to the message — press Return to send it to the agent"), "")
}

// artUnsupported makes b an action the conversation can't do: dimmed, its
// reason the tooltip, and a click says it again. It is not Disabled:
// mygo gives a disabled control no tooltip, and a dead button is what
// the user took for a lost feature.
func (a *App) artUnsupported(b ui.Element, why string) {
	b.Opacity(0.4).Tooltip(why).Cursor(ui.CursorNotAllowed)
	if b.Clicked() {
		a.showToast(why)
	}
}

// artPostMergeAct is the merged-PR dialog's action as an artAct; keep is
// always there (-1).
func artPostMergeAct(action string) artAct {
	switch action {
	case "delete":
		return artActDeleteWorktree
	case "archive":
		return artActArchiveThread
	}
	return -1
}

// cleanupWorktree is the merged-PR dialog's choice. Only "keep" runs for
// a herdr chat, whatever asked: removing the worktree under a working
// agent, or archiving Alma chats, is never done for it.
func (x artConv) cleanupWorktree(cl *api.Client, ws, action string) error {
	if ok, why := x.supports(artPostMergeAct(action)); !ok {
		return errors.New(why)
	}
	return cl.ArtWorktreeCleanup(x.a.ctx, ws, action)
}
