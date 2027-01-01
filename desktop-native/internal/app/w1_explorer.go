package app

// w1_explorer.go: FileExplorer parity — Collapse / Expand All and folder
// toggles while a filter is active act on the filter's own expansion
// (filterExpanded / filterCollapsed, reset for each query), Collapse All
// while files stream stops the streaming auto-expand, and "Reference in
// chat" inserts a reference token at the composer's caret.

import (
	"github.com/yetone/alma/desktop-native/internal/api"
)

// w1FilterExp is the filter's explicit expansion for the current query:
// true opened, false folded (over the filter's auto-expanded ancestors).
// A new query starts it over.
func (a *App) w1FilterExp(s *artState) map[string]bool {
	w := a.w1()
	q := s.files.query
	m := w.filterExp[s]
	if m == nil || w.filterQuery[s] != q {
		m = map[string]bool{}
		w.filterExp[s], w.filterQuery[s] = m, q
	}
	return m
}

// w1VisibleNodes is the tree the explorer shows: the streamed files merged
// in, and filtered while filtering.
func (a *App) w1VisibleNodes(s *artState) ([]*api.ArtFileNode, bool) {
	st := &s.files
	nodes := a.c1ArtStreamTree(s, st.tree)
	tokens := artFilterTokens(st.query)
	if len(tokens) == 0 {
		return nodes, false
	}
	return artFilterTree(nodes, tokens, artFilterLimit).nodes, true
}

// w1CollapseAll is handleCollapseAll.
func (a *App) w1CollapseAll(s *artState) {
	nodes, filtering := a.w1VisibleNodes(s)
	if filtering {
		m := a.w1FilterExp(s)
		clear(m)
		all := map[string]bool{}
		artAllDirs(nodes, all)
		for k := range all {
			m[k] = false
		}
		return
	}
	s.files.expanded = map[string]bool{}
	a.c1ArtUserCollapsed() // c1_art_stream.go: streaming stops auto-expanding
}

// w1ExpandAll is handleExpandAll.
func (a *App) w1ExpandAll(s *artState) {
	nodes, filtering := a.w1VisibleNodes(s)
	if filtering {
		m := a.w1FilterExp(s)
		clear(m)
		artAllDirs(nodes, m)
		return
	}
	artAllDirs(nodes, s.files.expanded)
}

// w1FilterToggle is handleToggleExpand while filtering: only the filter's
// own expansion changes.
func (a *App) w1FilterToggle(s *artState, path string, open bool) {
	a.w1FilterExp(s)[path] = !open
}

// w1ReferenceInChat is FileExplorer's "Reference in chat":
// makeReferenceInsert({label: name (+"/" for a folder), uri:
// formatFileUri(workspaceId, path)}) at the composer's caret.
func (a *App) w1ReferenceInChat(s *artState, n *api.ArtFileNode) {
	if s.wsID == "" || a.draft == nil {
		return
	}
	key := s.threadID
	if key == "" {
		key = a.current
	}
	ref := w1FileReference(s, n)
	a.cmpRefInsertExternal(key, ref.Label, ref.URI, true) // composer_refs.go
}

func w1FileReference(s *artState, n *api.ArtFileNode) cvSplitDrag {
	label := n.Name
	if n.Type == "directory" {
		label += "/"
	}
	return cvSplitDrag{Kind: "file", Label: label, URI: apFileURI(s.wsID, n.Path)}
}
