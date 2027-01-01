package app

// Which folder a herdr chat's dock is on: where the agent works now, not
// only where its pane was started. An agent that makes a git worktree and
// goes on there (`git worktree add ../x && cd ../x`, Claude Code's
// EnterWorktree) has its edits, commits and builds in the worktree, while
// the pane's folder stays the first one: Files, Commit and Terminal showed
// that folder, and none of the agent's work.
//
// The folder is, in this order:
//   - the session's own folder (the transcript's newest cwd) when it is no
//     longer the pane's: EnterWorktree and the like moved it;
//   - else the last place the chat's tool calls went into among the
//     project's worktrees (git worktree list) and those it made itself:
//     a file written or edited there, a `cd` or `git -C` into it, a
//     worktree just added;
//   - else the pane's folder.
// Places outside them all (a plan file, /tmp) leave it where it is.

import (
	"context"
	"path"
	"strings"
	"time"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// artHdWorkDir is the folder for a chat with these tool calls (see above).
// trees are the project's worktrees' folders, as far as they are known.
func artHdWorkDir(items []herdr.ChatItem, paneCwd, sessionCwd, home string, trees []string) string {
	paneCwd = hdwClean(paneCwd)
	if !strings.HasPrefix(paneCwd, "/") {
		// A Windows computer's pane: its paths are not read here.
		if sessionCwd != "" {
			return sessionCwd
		}
		return paneCwd
	}
	if s := hdwClean(sessionCwd); strings.HasPrefix(s, "/") && s != paneCwd {
		return s
	}
	roots := []string{paneCwd}
	for _, t := range trees {
		if t = hdwClean(t); strings.HasPrefix(t, "/") {
			roots = append(roots, t)
		}
	}
	cur := paneCwd
	// at is where p belongs: its worktree's folder, or the pane's own
	// folder for a place in the pane's tree; "" outside them all.
	at := func(p string) string {
		best := ""
		for _, r := range roots {
			if hdwWithin(p, r) && len(r) > len(best) {
				best = r
			}
		}
		if best != "" && hdwWithin(paneCwd, best) {
			return paneCwd
		}
		return best
	}
	move := func(p string) {
		if r := at(p); r != "" {
			cur = r
		}
	}
	for i := range items {
		it := &items[i]
		if it.Kind != herdr.KindTool || it.Tool == nil || it.Tool.IsError {
			continue
		}
		t := it.Tool
		switch strings.ToLower(t.Name) {
		case "write", "edit", "multiedit", "notebookedit":
			p := herdr.ChatFirstString("file_path", t.Input)
			if p == "" {
				p = herdr.ChatFirstString("notebook_path", t.Input)
			}
			if p = hdcResolvePath(p, cur, home); p != "" {
				move(path.Dir(p))
			}
		case "bash":
			cmd, _ := hdcStr(t.Input["command"])
			base, _ := hdcStr(t.Input["cwd"])
			if !strings.HasPrefix(base, "/") {
				base = cur
			}
			for _, m := range hdwBashMoves(cmd, base, home) {
				if m.added {
					roots = append(roots, m.dir)
				}
				move(m.dir)
			}
		}
	}
	return cur
}

func hdwClean(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	return path.Clean(p)
}

// hdwWithin is whether p is root or inside it.
func hdwWithin(p, root string) bool {
	return p == root || root == "/" || strings.HasPrefix(p, root+"/")
}

// hdwMove is a folder a shell command went into: cd, git -C, or a
// worktree it added (added).
type hdwMove struct {
	dir   string
	added bool
}

// hdwBashMoves reads the folders a shell command goes into, in order: each
// `cd`/`pushd` (which the rest of the command runs in), `git -C <dir>`,
// and `git worktree add <dir>`.
func hdwBashMoves(cmd, base, home string) []hdwMove {
	var out []hdwMove
	dir := base
	abs := func(p, from string) string {
		p = strings.TrimSpace(p)
		switch {
		case p == "~" && home != "":
			return home
		case strings.HasPrefix(p, "~/") && home != "":
			return path.Join(home, p[2:])
		case strings.HasPrefix(p, "/"):
			return path.Clean(p)
		case p == "" || strings.ContainsAny(p, "$`*?"):
			return ""
		}
		if !strings.HasPrefix(from, "/") {
			return ""
		}
		return path.Join(from, p)
	}
	for _, seg := range hdwShellSegments(cmd) {
		if len(seg) == 0 {
			continue
		}
		switch seg[0] {
		case "cd", "pushd":
			if len(seg) > 1 && seg[1] != "-" {
				if d := abs(seg[1], dir); d != "" {
					dir = d
					out = append(out, hdwMove{dir: d})
				}
			}
		case "git":
			gdir := dir
			i := 1
			for i < len(seg) && strings.HasPrefix(seg[i], "-") {
				switch seg[i] {
				case "-C":
					if i+1 < len(seg) {
						if d := abs(seg[i+1], gdir); d != "" {
							gdir = d
						}
					}
					i++
				case "-c", "--git-dir", "--work-tree":
					i++
				}
				i++
			}
			if gdir != dir {
				out = append(out, hdwMove{dir: gdir})
			}
			if i+1 < len(seg) && seg[i] == "worktree" && seg[i+1] == "add" {
				for j := i + 2; j < len(seg); j++ {
					a := seg[j]
					if a == "-b" || a == "-B" || a == "--reason" {
						j++
						continue
					}
					if strings.HasPrefix(a, "-") && a != "-" {
						continue
					}
					if d := abs(a, gdir); d != "" {
						out = append(out, hdwMove{dir: d, added: true})
					}
					break
				}
			}
		}
	}
	return out
}

// hdwShellSegments splits a command into its simple commands' words: at
// newlines, ;, &&, || and |, with quotes and backslashes taken as a shell
// takes them (well enough for paths).
func hdwShellSegments(cmd string) [][]string {
	var segs [][]string
	var words []string
	var w strings.Builder
	inWord := false
	endWord := func() {
		if inWord {
			words = append(words, w.String())
			w.Reset()
			inWord = false
		}
	}
	endSeg := func() {
		endWord()
		if len(words) > 0 {
			segs = append(segs, words)
		}
		words = nil
	}
	rs := []rune(cmd)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case r == '\'':
			inWord = true
			for i++; i < len(rs) && rs[i] != '\''; i++ {
				w.WriteRune(rs[i])
			}
		case r == '"':
			inWord = true
			for i++; i < len(rs) && rs[i] != '"'; i++ {
				if rs[i] == '\\' && i+1 < len(rs) {
					i++
				}
				w.WriteRune(rs[i])
			}
		case r == '\\' && i+1 < len(rs):
			i++
			if rs[i] != '\n' {
				inWord = true
				w.WriteRune(rs[i])
			}
		case r == '\n' || r == ';' || r == '|' || r == '&' || r == '(' || r == ')':
			endSeg()
		case r == ' ' || r == '\t':
			endWord()
		default:
			inWord = true
			w.WriteRune(r)
		}
	}
	endSeg()
	return segs
}

// artHdDir is the folder the dock binds for sel: the chat's work folder
// once worked out (artHdFollow), else the pane's.
func (a *App) artHdDir(s *artState, sel *hdcSel) string {
	owner := artHdOwnerOf(sel)
	if s.hdWantOwner == owner && s.hdWant != "" && !s.hdBad[s.hdWant] {
		return s.hdWant
	}
	return sel.Pane.Cwd
}

// artHdFollow works out the chat's folder again when its tool calls, its
// session's folder or the project's worktrees change, and moves the dock
// there.
func (a *App) artHdFollow(s *artState, sel *hdcSel, st herdr.ChatState) {
	a.artHdWork(s, sel, st)
	want := a.artHdDir(s, sel)
	if s.binding || s.hdCwd == "" || want == s.hdCwd || time.Since(s.bindTried) < artHealEvery {
		return
	}
	a.artHdBind(artHdOwnerOf(sel))
}

// artHdWork works out the chat's folder (s.hdWant) when something it goes
// by has changed.
func (a *App) artHdWork(s *artState, sel *hdcSel, st herdr.ChatState) {
	owner := artHdOwnerOf(sel)
	sessionCwd := ""
	if st.Settings != nil {
		sessionCwd = st.Settings.Cwd
	}
	sig := outSig(0, owner+"\x00"+sel.Pane.Cwd+"\x00"+sessionCwd+"\x00"+strings.Join(s.hdTrees, "\x00"), len(st.Items))
	for i := range st.Items {
		if it := &st.Items[i]; it.Kind == herdr.KindTool && it.Tool != nil {
			n := len(it.Tool.Input)
			if it.Tool.IsError {
				n++
			}
			sig = outSig(sig, it.ID, n)
		}
	}
	if s.hdWantOwner != owner {
		s.hdWantOwner, s.hdWant, s.hdWantSig = owner, "", 0
	}
	if sig != s.hdWantSig {
		s.hdWantSig = sig
		s.hdWant = artHdWorkDir(st.Items, sel.Pane.Cwd, sessionCwd, sel.home(), s.hdTrees)
	}
}

// artHdLoadTrees fetches the project's worktrees for the workspace just
// bound, so going into one the chat didn't make itself moves the dock too.
func (a *App) artHdLoadTrees(s *artState, wsID string) {
	c := s.cl(a)
	if c == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
		defer cancel()
		// An error is no worktrees: not a repository, or an Alma without
		// the route.
		list, _ := c.CmpGitWorktrees(ctx, wsID)
		var trees []string
		for _, t := range list {
			trees = append(trees, t.Path)
		}
		a.update(func() {
			if s.wsID == wsID {
				s.hdTrees, s.hdTreesWS = trees, wsID
			}
		})
	}()
}
