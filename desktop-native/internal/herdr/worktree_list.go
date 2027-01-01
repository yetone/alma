package herdr

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Worktree is one of the worktrees of a workspace's repository, as the
// computer's Alma lists them (server-go/internal/herdr/worktree_list.go).
type Worktree struct {
	Path   string
	Branch string // "" on a detached HEAD
	Main   bool   // the repository's own folder
	Here   bool   // the workspace asked about is in it
	// Workspace: the workspace open in it, "" for none.
	Workspace string
}

// Folder is the name of the worktree's folder.
func (w Worktree) Folder() string {
	p := strings.TrimRight(w.Path, `/\`)
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}
	return p
}

// WorktreeRefused is why the computer left a worktree as it was; Code is
// busy, in_use, dirty, detached, locked or another of its own.
type WorktreeRefused struct{ Code, Message string }

func (e *WorktreeRefused) Error() string { return e.Message }

// Worktrees lists the worktrees of workspace id's repository; none from an
// Alma too old to say.
func (s *Store) Worktrees(ctx context.Context, id string) ([]Worktree, error) {
	r, err := s.Backend.Get(ctx, "/api/herdr/worktrees?workspace="+url.QueryEscape(id))
	if err != nil {
		return nil, err
	}
	if r.Status == 404 {
		return nil, nil
	}
	if !r.OK {
		return nil, worktreeRefusal(r.JSON, r.Status)
	}
	var out []Worktree
	for _, w := range jlist(jobj(r.JSON)["worktrees"]) {
		t := Worktree{Path: jstr(w, "path"), Branch: jstr(w, "branch"), Workspace: jstr(w, "workspace")}
		t.Main, _ = w["main"].(bool)
		t.Here, _ = w["here"].(bool)
		if t.Path != "" {
			out = append(out, t)
		}
	}
	return out, nil
}

// RemoveWorktree removes the worktree ws is in from the computer's disk and
// closes ws. Its branch stays.
func (s *Store) RemoveWorktree(ctx context.Context, ws Workspace) error {
	b := *s.Backend
	b.HTTP = &http.Client{Timeout: 3 * time.Minute} // a big folder takes git a while
	if s.Backend.HTTP != nil {
		b.HTTP.Transport = s.Backend.HTTP.Transport
	}
	r, err := b.Post(ctx, "/api/herdr/worktrees/remove", map[string]any{"workspace": ws.ID, "also": ws.Also})
	if err != nil {
		return err
	}
	if !r.OK {
		return worktreeRefusal(r.JSON, r.Status)
	}
	return nil
}

// NewWorktreeWorkspace makes a new worktree of the repository cwd is in,
// from base ("" for the default branch), and a workspace in it named by its
// branch, on machine as NewWorkspaceOn. It returns the workspace's first pane.
func (s *Store) NewWorktreeWorkspace(ctx context.Context, machine, cwd, base string) (string, error) {
	ask := map[string]any{"name": "branch", "base": nil}
	if base = strings.TrimSpace(base); base != "" {
		ask["base"] = base
	}
	params := map[string]any{"focus": false, "cwd": cwd, "worktree": ask}
	if machine != "" {
		params["machine"] = machine
	}
	res, err := s.RPC(ctx, "workspace.create", params)
	if err != nil {
		return "", err
	}
	id := FirstString("pane_id", res)
	if id != "" {
		s.waitForPane(ctx, id)
	}
	return id, nil
}

func worktreeRefusal(body any, status int) error {
	e := jobj(jobj(body)["error"])
	if msg := jstr(e, "message"); msg != "" {
		return &WorktreeRefused{Code: jstr(e, "code"), Message: msg}
	}
	return &AgentError{fmt.Sprintf("The computer answered with HTTP %d.", status)}
}

// NestWorktrees puts each workspace that is in a worktree right after the
// one of its repository's main folder, when that is open too; the pair (or
// more) stands where the first of them stood. apart keeps a workspace where
// it is (nil: none), as a pinned one.
func NestWorktrees(in []Workspace, apart func(Workspace) bool) []Workspace {
	main := map[string]int{}
	key := func(machine, folder string) string { return machine + "\x00" + normFoldFolder(folder) }
	for i, w := range in {
		if w.WorktreeOf == "" && w.Folder != "" {
			if _, dup := main[key(w.Machine, w.Folder)]; !dup {
				main[key(w.Machine, w.Folder)] = i
			}
		}
	}
	parent := make([]int, len(in)) // -1: stands by itself
	kids := map[int][]int{}
	for i, w := range in {
		parent[i] = -1
		if w.WorktreeOf == "" || apart != nil && apart(w) {
			continue
		}
		if j, ok := main[key(w.Machine, w.WorktreeOf)]; ok && (apart == nil || !apart(in[j])) {
			parent[i] = j
			kids[j] = append(kids[j], i)
		}
	}
	if len(kids) == 0 {
		return in
	}
	out := make([]Workspace, 0, len(in))
	done := make([]bool, len(in))
	for i := range in {
		j := i
		if parent[i] >= 0 {
			j = parent[i]
		}
		if done[j] {
			continue
		}
		done[j] = true
		w := in[j]
		w.Nested = false
		out = append(out, w)
		for _, k := range kids[j] {
			w := in[k]
			w.Nested = true
			out = append(out, w)
		}
	}
	return out
}
