package app

// Expand or collapse every project at once (Discord: Been, "項目需要一個
// 全部展開/關閉的按鍵"): a project's right-click menu has Collapse All
// Projects (Expand All Projects when every one is shut), and Option-click
// on a project's header does the same, as a disclosure triangle in
// Finder.

// paProjIDs are the groups that fold: projects and Uncategorized.
func (a *App) paProjIDs() []string {
	var out []string
	for _, g := range a.sb.proj.groups {
		if g.ws != nil || g.id == sbUncat {
			out = append(out, g.id)
		}
	}
	return out
}

// paAllCollapsed: every project is shut, so the next step opens them all.
func (a *App) paAllCollapsed() bool {
	ids := a.paProjIDs()
	for _, id := range ids {
		if !a.sb.projCollapsed[id] {
			return false
		}
	}
	return len(ids) > 0
}

// paSetAll folds every project, or opens every one, in one step: a
// whole list does not fold group by group.
func (a *App) paSetAll(collapse bool) {
	s := &a.sb
	s.mo.folds.proj.stop()
	if s.projCollapsed == nil {
		s.projCollapsed = map[string]bool{}
	}
	for _, id := range a.paProjIDs() {
		if collapse {
			s.projCollapsed[id] = true
		} else {
			delete(s.projCollapsed, id)
		}
	}
	a.sbSaveCollapsed()
}
