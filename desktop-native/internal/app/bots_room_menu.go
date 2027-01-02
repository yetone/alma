package app

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// What a room's row offers, in the sidebar and on Settings → Bots: its name
// and its end could only be changed from an agent or the settings page
// (GitHub: alma-releases#1076, alma-releases#1155).

// botRoomAsk is one window's two dialogs about a room: its new name, and
// whether to delete it.
type botRoomAsk struct {
	renameID, deleteID string // the room asked about; "" once answered
	name               string // the field's text
	was                string // the room's title, kept while an alert fades out
	renamePres         presence
	deletePres         presence
	selected           bool
}

func (d *botRoomAsk) askRename(r *api.BotRoom) {
	d.renameID, d.name, d.was, d.selected = r.ThreadID, r.Title, r.Title, false
}

func (d *botRoomAsk) askDelete(r *api.BotRoom) { d.deleteID, d.was = r.ThreadID, r.Title }

// botRoomMenu is the room row's context menu.
func (a *App) botRoomMenu(m *ui.Menu, room *api.BotRoom) {
	T := i18n.T
	tid := room.ThreadID
	if m.Item(T("settings.bots.open", "Open")).Chosen() {
		a.navigate(tid)
	}
	if m.Item(T("bots.room.rename", "Rename room") + "…").Chosen() {
		a.bots.roomAsk.askRename(room)
	}
	if room.Paused {
		if m.Item(T("bots.room.resume", "Resume")).Chosen() {
			a.botRoomCall(tid, func(cl *api.Client) (*api.BotRoom, error) { return cl.ResumeRoom(a.ctx, tid) })
		}
	} else if m.Item(T("bots.room.pause", "Pause")).Chosen() {
		a.botRoomCall(tid, func(cl *api.Client) (*api.BotRoom, error) { return cl.PauseRoom(a.ctx, tid, "Paused by user") })
	}
	m.Separator()
	if m.Item(T("bots.room.delete", "Delete room") + "…").Chosen() {
		a.bots.roomAsk.askDelete(room)
	}
}

// botRoomDialogs draws d's two dialogs.
func (a *App) botRoomDialogs(c *ui.Context, p *theme.Palette, key string, d *botRoomAsk) {
	T := i18n.T
	name := strings.TrimSpace(d.name)
	closeRename := func() { d.renameID = "" }
	rename := func() {
		if name == "" || d.renameID == "" {
			return
		}
		tid := d.renameID
		closeRename()
		if name != d.was {
			a.botRoomRename(tid, name)
		}
	}
	msgDialog(c, p, key+"-rename", &d.renamePres, d.renameID != "", closeRename, 400, func() {
		g4DlgHeader(c, p, T("bots.room.rename", "Rename room"), "")
		ui.Column(c).Padding(sgStep6, sgStep16).Children(func() {
			in := g3Input(c.Key("name"), p, &d.name, T("settings.bots.name", "Name"))
			if d.renamePres.entering {
				in.Focus()
				if !d.selected {
					d.selected = true
					in.SetTextSelection(0, len([]rune(d.name)))
				}
			}
			if in.Submitted() {
				rename()
			}
		})
		g4DlgFooter(c, func() {
			if g4Btn(c, p, g4B{v: g4Outline, label: T("common.cancel", "Cancel")}).Clicked() {
				closeRename()
			}
			if g4Btn(c, p, g4B{v: g4Primary, label: T("herdr.rename.rename", "Rename"), disabled: name == ""}).Clicked() {
				rename()
			}
		})
	})

	g3AlertDialog(c, p, key+"-del", &d.deletePres, d.deleteID != "", func() { d.deleteID = "" },
		T("settings.bots.deleteConfirmTitle", "Delete {{bot}}?", "bot", d.was),
		T("bots.room.deleteDesc", "The bots stop working in it. The chat and its messages stay in your chat list."),
		func() {
			if g3AlertButton(c, p, false, T("common.cancel", "Cancel")).Clicked() {
				d.deleteID = ""
			}
			if g3AlertButton(c, p, true, T("common.delete", "Delete")).Clicked() && d.deleteID != "" {
				tid := d.deleteID
				d.deleteID = ""
				a.botRoomDelete(tid)
			}
		})
}

// botRoomRename names the room, and its chat with it, as the server does.
// The new name shows at once; a refusal puts the old one back.
func (a *App) botRoomRename(threadID, name string) {
	if r := a.botRoomFor(threadID); r != nil {
		r.Title = name
		a.sbTouch()
	}
	a.botRoomCall(threadID, func(cl *api.Client) (*api.BotRoom, error) {
		room, err := cl.UpdateRoom(a.ctx, threadID, map[string]any{"title": name})
		if err == nil {
			a.fetchThreads()
		}
		return room, err
	})
}

// botRoomDelete ends the room. Its row goes when the server has answered,
// not when the list has been read again, and its chat joins the others.
func (a *App) botRoomDelete(threadID string) {
	client := a.client
	if client == nil {
		return
	}
	go func() {
		err := client.DeleteRoom(a.ctx, threadID, false)
		a.update(func() {
			if err != nil {
				a.showError(d6ErrText(err))
				return
			}
			a.botRoomDrop(threadID)
			a.botsChanged()
			a.fetchThreads()
		})
	}()
}

// botRoomDrop takes the room out of the lists.
func (a *App) botRoomDrop(threadID string) {
	rooms := make([]api.BotRoom, 0, len(a.bots.rooms))
	for _, r := range a.bots.rooms {
		if r.ThreadID != threadID {
			rooms = append(rooms, r)
		}
	}
	a.bots.rooms = rooms
	a.sbTouch()
}
