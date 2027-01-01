package app

// Recently Deleted: a deleted thread stays on the server for 30 days
// (api/trash.go). More → Recently Deleted (or the palette) lists them,
// each with the days it has left, Restore, and Delete Now behind a
// confirm. A restored thread is back in the sidebar at once, whether or
// not the socket's thread_created arrives.

import (
	"errors"
	"net/http"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

type trashState struct {
	open    bool
	pres    presence
	client  *api.Client // the server the list was read from
	loading bool
	loaded  bool
	err     string
	list    []api.TrashedThread
	busy    map[string]bool // threads being restored or purged
	// purge is the thread Delete Now asks about; purgeShown keeps its
	// title while the confirm fades out.
	purge, purgeShown api.TrashedThread
	purgePres         presence
	// emptying tracks an in-flight Empty Recently Deleted pass;
	// emptyConfirm/emptyShownCnt drive its confirmation dialog.
	emptying      bool
	emptyConfirm  bool
	emptyShownCnt int
	emptyPres     presence
}

func init() {
	palHooks["action:recently-deleted"] = func(a *App) { a.trashOpen() }
	paletteActions = append(paletteActions,
		paletteActionItem{id: "action:recently-deleted", labelKey: "sidebar.trash.title", label: "Recently Deleted",
			keywords: []string{"trash", "deleted", "restore", "recover", "undelete", "bin"}, icon: luTrash2})
}

// trashOpen shows the list. Deletes still waiting on their Undo toast go
// to the server first, so what was just deleted is on it.
func (a *App) trashOpen() {
	s := &a.trash
	if a.client == nil {
		return
	}
	if s.client != a.client {
		s.list, s.loaded, s.emptying, s.emptyConfirm = nil, false, false, false
	}
	s.open, s.client, s.err = true, a.client, ""
	var pending []string
	for _, g := range a.ux7.groups {
		if g.done {
			continue
		}
		g.done = true
		if g.toast != nil && g.toast.removed.IsZero() {
			g.toast.removed = time.Now()
		}
		for _, id := range g.ids {
			a.uxDraftForget(id)
		}
		pending = append(pending, g.ids...)
	}
	a.ux7.groups = nil
	a.trashLoad(pending)
}

// trashLoad reads the list, after deleting pending.
func (a *App) trashLoad(pending []string) {
	s := &a.trash
	cl := s.client
	if cl == nil || s.loading && len(pending) == 0 {
		return
	}
	s.loading = true
	go func() {
		for _, id := range pending {
			if err := cl.DeleteThread(a.ctx, id); err != nil {
				a.update(func() { a.showError(err.Error()); a.fetchThreads() })
				break
			}
		}
		list, err := cl.TrashedThreads(a.ctx)
		a.update(func() {
			s.loading = false
			if s.client != cl {
				return
			}
			if err != nil {
				s.err = err.Error()
				return
			}
			s.err, s.loaded, s.list = "", true, list
		})
	}()
}

func (a *App) trashBusy(id string, on bool) {
	s := &a.trash
	if s.busy == nil {
		s.busy = map[string]bool{}
	}
	if on {
		s.busy[id] = true
	} else {
		delete(s.busy, id)
	}
}

func (a *App) trashDrop(id string) {
	s := &a.trash
	for i, t := range s.list {
		if t.ID == id {
			s.list = append(s.list[:i:i], s.list[i+1:]...)
			return
		}
	}
}

// trashRestore brings t back into the sidebar.
func (a *App) trashRestore(t api.TrashedThread) {
	s := &a.trash
	cl := s.client
	if cl == nil || s.emptying || s.busy[t.ID] {
		return
	}
	a.trashBusy(t.ID, true)
	s.err = ""
	go func() {
		th, err := cl.RestoreThread(a.ctx, t.ID)
		a.update(func() {
			a.trashBusy(t.ID, false)
			if s.client != cl {
				return
			}
			var e *api.Error
			switch {
			case errors.As(err, &e) && e.Status == http.StatusNotFound:
				a.trashDrop(t.ID) // purged or restored elsewhere
				return
			case err != nil:
				s.err = err.Error()
				return
			}
			a.trashDrop(t.ID)
			if a.client == cl {
				a.trashUpsert(*th)
			}
		})
	}()
}

// trashUpsert puts a restored thread in the sidebar: its delete's
// tombstone goes, so neither this nor thread_created is dropped.
func (a *App) trashUpsert(t api.Thread) {
	delete(a.goneThreads, t.ID)
	a.mergeThreadMeta(t)
}

// trashPurge deletes t for good.
func (a *App) trashPurge(t api.TrashedThread) {
	s := &a.trash
	cl := s.client
	if cl == nil || s.emptying || s.busy[t.ID] {
		return
	}
	a.trashBusy(t.ID, true)
	s.err = ""
	go func() {
		err := cl.PurgeTrashedThread(a.ctx, t.ID)
		a.update(func() {
			a.trashBusy(t.ID, false)
			if s.client != cl {
				return
			}
			var e *api.Error
			if err != nil && !(errors.As(err, &e) && e.Status == http.StatusNotFound) {
				s.err = err.Error()
				return
			}
			a.trashDrop(t.ID)
		})
	}()
}

// trashEmptyAll deletes every thread currently in Recently Deleted for good.
func (a *App) trashEmptyAll() {
	s := &a.trash
	cl := s.client
	if cl == nil || s.emptying || len(s.list) == 0 || len(s.busy) > 0 {
		return
	}
	ids := make([]string, len(s.list))
	for i, t := range s.list {
		ids[i] = t.ID
	}
	s.emptying = true
	s.err = ""
	go func() {
		var purged []string
		var firstErr error
		for _, id := range ids {
			err := cl.PurgeTrashedThread(a.ctx, id)
			var e *api.Error
			if err != nil && !(errors.As(err, &e) && e.Status == http.StatusNotFound) {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			purged = append(purged, id)
		}
		a.update(func() {
			s.emptying = false
			if s.client != cl {
				return
			}
			for _, id := range purged {
				a.trashDrop(id)
			}
			if firstErr != nil {
				s.err = firstErr.Error()
			}
		})
	}()
}

// trashDaysLeft is a row's "N days left".
func trashDaysLeft(t api.TrashedThread, now time.Time) string {
	return hdcPlural("sidebar.trash.daysLeft", "{{count}} day left", "{{count}} days left", max(t.DaysLeft(now), 1))
}

// trashEmptyAllDesc is the Empty Recently Deleted confirm's message.
func trashEmptyAllDesc(n int) string {
	return hdcPlural("sidebar.trash.emptyAllDesc",
		"{{count}} chat will be deleted for good. This can't be undone.",
		"{{count}} chats will be deleted for good. This can't be undone.",
		max(n, 1))
}

// trashTitle is an entry's title, as the sidebar names an untitled thread.
func trashTitle(t api.TrashedThread) string {
	if t.Title == "" {
		return api.NewThreadTitle
	}
	return t.Title
}

// trashDialog is the list, and the Delete Now / Empty Recently Deleted
// confirms over it.
func (a *App) trashDialog(c *ui.Context, p *theme.Palette) {
	s := &a.trash
	open := s.open
	closeIt := func() { s.open = false; s.purge = api.TrashedThread{}; s.emptyConfirm = false }
	title := i18n.T("sidebar.trash.title", "Recently Deleted")
	msgDialog(c, p, "trash", &s.pres, open, closeIt, 460, func() {
		tc := ui.RGB(55, 65, 81)
		if p.Dark {
			tc = ui.RGB(229, 231, 235)
		}
		ui.Row(c.Key("trash-header")).FillWidth().Padding(sgStep16, sgStep16, sgStep10, sgStep16).AlignItems(ui.Center).Gap(sgStep8).Children(func() {
			g4Text(c, title, 13, 13, 500, tc).Grow(1).MinWidth(0)
			if s.loaded && len(s.list) > 0 {
				if g4Btn(c.Key("trash-empty-all"), p, g4B{
					v: g4Ghost, sm: true, icon: luTrash2,
					label:    i18n.T("sidebar.trash.emptyAll", "Empty Recently Deleted"),
					disabled: s.emptying || len(s.busy) > 0,
					fg:       p.Destructive.Alpha(0.85),
				}).Clicked() && open {
					s.emptyConfirm = true
				}
			}
		})
		ui.Column(c).Gap(9.75).Padding(0, 16.25).Children(func() {
			a.trashList(c, p, open)
			if s.err != "" {
				g4Xs(c, s.err, p.Destructive)
			}
		})
		g4DlgFooter(c, func() {
			if g4Btn(c, p, g4B{v: g4Outline, label: i18n.T("common.close", "Close")}).Clicked() && open {
				closeIt()
			}
		})
	})
	asking := open && s.purge.ID != ""
	if asking {
		s.purgeShown = s.purge
	}
	g3AlertDialog(c, p, "trash-purge", &s.purgePres, asking, func() { s.purge = api.TrashedThread{} },
		i18n.T("sidebar.trash.deleteNowTitle", "Delete Now"),
		i18n.T("sidebar.trash.deleteNowDesc", "“{{title}}” will be deleted for good. This can't be undone.", "title", trashTitle(s.purgeShown)),
		func() {
			if g3AlertButton(c, p, false, i18n.T("common.cancel", "Cancel")).Clicked() && asking {
				s.purge = api.TrashedThread{}
			}
			if g3AlertButton(c, p, true, i18n.T("common.delete", "Delete")).Clicked() && asking {
				a.trashPurge(s.purge)
				s.purge = api.TrashedThread{}
			}
		})
	askingEmpty := open && s.emptyConfirm && len(s.list) > 0
	if askingEmpty {
		s.emptyShownCnt = len(s.list)
	}
	g3AlertDialog(c, p, "trash-empty-all-confirm", &s.emptyPres, askingEmpty, func() { s.emptyConfirm = false },
		i18n.T("sidebar.trash.emptyAllTitle", "Empty Recently Deleted"),
		trashEmptyAllDesc(s.emptyShownCnt),
		func() {
			if g3AlertButton(c, p, false, i18n.T("common.cancel", "Cancel")).Clicked() && askingEmpty {
				s.emptyConfirm = false
			}
			if g3AlertButton(c, p, true, i18n.T("sidebar.trash.emptyAllConfirm", "Delete All")).Clicked() && askingEmpty {
				s.emptyConfirm = false
				a.trashEmptyAll()
			}
		})
}

func (a *App) trashList(c *ui.Context, p *theme.Palette, open bool) {
	s := &a.trash
	if !s.loaded {
		if s.err == "" {
			g4Sm(c, i18n.T("common.loading", "Loading…"), p.MutedForeground).Padding(9.75, 0)
		}
		return
	}
	if len(s.list) == 0 {
		ui.Column(c.Key("trash-empty")).FillWidth().Padding(26, 0).AlignItems(ui.Center).Gap(6.5).Children(func() {
			ui.Icon(c, luTrash2).Size(20, 20).TextColor(p.MutedForeground.Alpha(0.6))
			g4Sm(c, i18n.T("sidebar.trash.empty", "No Recently Deleted Chats"), p.MutedForeground)
		})
		return
	}
	now := time.Now()
	ui.Scroll(c.Key("trash-list")).FillWidth().MaxHeight(340).Margin(3.25, -6.5, 0, -6.5).Children(func() {
		ui.Column(c.Key("trash-in")).FillWidth().Gap(1.625).Children(func() {
			for _, t := range s.list {
				a.trashRow(c, p, t, now, open)
			}
		})
	})
}

// trashRow is one deleted thread: its title over the days it has left,
// then Restore and Delete Now.
func (a *App) trashRow(c *ui.Context, p *theme.Palette, t api.TrashedThread, now time.Time, open bool) {
	s := &a.trash
	busy := s.busy[t.ID] || s.emptying
	row := ui.Row(c.Key(t.ID)).FillWidth().Gap(9.75).Padding(6.5, 6.5).Radius(swCardRadius).AlignItems(ui.Center)
	if row.Hovered() {
		row.Background(rowHover(p))
	}
	row.Transition(colorFade(hoverDuration))
	row.Children(func() {
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(1.625).Children(func() {
			ui.Text(c, trashTitle(t)).FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground).TextAlign(ui.Start).MaxLines(1).Ellipsis("…")
			g4Xs(c, trashDaysLeft(t, now), p.MutedForeground).TextAlign(ui.Start).MaxLines(1)
		})
		if g4Btn(c.Key("restore"), p, g4B{v: g4Outline, sm: true, icon: luRotateCcw,
			label: i18n.T("sidebar.trash.restore", "Restore"), disabled: busy}).Clicked() && open {
			a.trashRestore(t)
		}
		if g4Btn(c.Key("purge"), p, g4B{v: g4Ghost, sm: true, icon: luTrash2, iconOnly: true,
			tip: i18n.T("sidebar.trash.deleteNow", "Delete Now"), disabled: busy, fg: p.Destructive.Alpha(0.8)}).Clicked() && open {
			s.purge = t
		}
	})
}
