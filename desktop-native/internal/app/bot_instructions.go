package app

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// The library is shared across selections. Writes return a complete snapshot,
// so switching bots while a save is in flight cannot retarget that save.
type instructionState struct {
	client   *api.Client
	lib      api.InstructionLibrary
	busy     bool
	err      string
	draft    *api.Instruction
	deleteID string
	preview  bool
}

func (a *App) instructionRequest(st *instructionState, request func(*api.Client, context.Context) (api.InstructionLibrary, error)) {
	if st.busy || a.client == nil {
		return
	}
	client, ctx := a.client, a.ctx
	st.busy, st.err = true, ""
	go func() {
		lib, err := request(client, ctx)
		a.update(func() {
			if st.client != client {
				return
			}
			st.busy = false
			if err != nil {
				st.err = err.Error()
				return
			}
			st.lib, st.draft, st.deleteID = lib, nil, ""
		})
	}()
}

func (a *App) bindInstructions(st *instructionState, botID string, refs []api.InstructionRef) {
	a.instructionRequest(st, func(client *api.Client, ctx context.Context) (api.InstructionLibrary, error) {
		return client.SetBotInstructions(ctx, botID, refs)
	})
}

func instructionPreview(items map[string]api.Instruction, refs []api.InstructionRef) string {
	var bodies []string
	for _, ref := range refs {
		if item, ok := items[ref.ID]; ok && ref.Enabled {
			bodies = append(bodies, item.Content)
		}
	}
	if len(bodies) == 0 {
		return ""
	}
	return "<alma-bot-instructions>\n" + strings.Join(bodies, "\n\n") + "\n</alma-bot-instructions>"
}

func (a *App) instructionUsers(lib api.InstructionLibrary, id string) []string {
	var users []string
	for botID, refs := range lib.Bindings {
		for _, ref := range refs {
			if ref.ID != id {
				continue
			}
			name := botID
			if bot := a.botByID(botID); bot != nil {
				name = bot.Name + " (@" + bot.Slug + ")"
			}
			if !ref.Enabled {
				name += " · " + i18n.T("settings.bots.badgeDisabled", "Disabled")
			}
			users = append(users, name)
		}
	}
	slices.Sort(users)
	return users
}

func (a *App) botInstructionsSection(c *ui.Context, p *theme.Palette, st *instructionState, botID string) {
	T := i18n.T
	if st.client != a.client {
		*st = instructionState{client: a.client}
	}
	sFold(c, p, "bot-instructions", T("settings.bots.instructions", "Instructions"), nil, false, func() {
		panel := ui.Column(c).Gap(8).Padding(sgCardPadX)
		if g3Mounted(panel) && st.draft == nil && sCap == nil {
			a.instructionRequest(st, (*api.Client).Instructions)
		}
		panel.Children(func() {
			d6Xs(c, p, T("settings.bots.instructionsHint", "Enabled instructions are sent in this order every turn. Shared edits apply on the next turn. Unlink all bots before deleting."))
			if st.err != "" {
				d6Xs(c, p, st.err).TextColor(p.Destructive)
			}
			if st.busy {
				d6Xs(c, p, T("common.loading", "Loading..."))
			}
			if st.draft != nil {
				a.instructionEditor(c, p, st)
				return
			}
			items := make(map[string]api.Instruction, len(st.lib.Items))
			for _, item := range st.lib.Items {
				items[item.ID] = item
			}
			refs := st.lib.Bindings[botID]
			linked := make(map[string]bool)
			for i, ref := range refs {
				linked[ref.ID] = true
				ui.Row(c.Key("bound-" + botID + ref.ID)).Gap(5).Wrap().AlignItems(ui.Center).Children(func() {
					label := fmt.Sprintf("%d. %s", i+1, items[ref.ID].Name)
					action := T("common.disable", "Disable")
					if !ref.Enabled {
						label += " · " + T("settings.bots.badgeDisabled", "Disabled")
						action = T("common.enable", "Enable")
					}
					d6H3(c, p, label).Grow(1).MinWidth(100)
					if d6SmButton(c.Key("up"), p, btnOutline, "↑", st.busy || i == 0).Clicked() && i > 0 {
						next := slices.Clone(refs)
						next[i-1], next[i] = next[i], next[i-1]
						a.bindInstructions(st, botID, next)
					}
					if d6SmButton(c.Key("down"), p, btnOutline, "↓", st.busy || i == len(refs)-1).Clicked() && i+1 < len(refs) {
						next := slices.Clone(refs)
						next[i+1], next[i] = next[i], next[i+1]
						a.bindInstructions(st, botID, next)
					}
					if d6SmButton(c.Key("toggle"), p, btnOutline, action, st.busy).Clicked() {
						next := slices.Clone(refs)
						next[i].Enabled = !ref.Enabled
						a.bindInstructions(st, botID, next)
					}
					if d6SmButton(c.Key("unlink"), p, btnOutline, T("settings.bots.unbind", "Unbind"), st.busy).Clicked() {
						a.bindInstructions(st, botID, slices.Delete(slices.Clone(refs), i, i+1))
					}
				})
			}
			if len(refs) > 0 {
				if d6SmButton(c.Key("preview"), p, btnOutline, T("settings.bots.instructionPreview", "Preview instructions"), false).Clicked() {
					st.preview = !st.preview
				}
				if st.preview {
					text := instructionPreview(items, refs)
					ui.TextAreaBase(c.Key("preview-"+botID), &text).ReadOnly(true).Lines(3, 12).FillWidth().FontSize(textXs).TextColor(p.Foreground).Placeholder(T("settings.bots.noneEnabled", "No enabled instructions"))
				}
			}
			ui.Row(c).Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
				d6H3(c, p, T("settings.bots.instructionLibrary", "Shared library")).Grow(1)
				if d6SmButton(c.Key("refresh"), p, btnOutline, T("common.refresh", "Refresh"), st.busy).Clicked() {
					a.instructionRequest(st, (*api.Client).Instructions)
				}
				if d6SmButton(c.Key("create"), p, btnPrimary, T("common.create", "Create"), st.busy || st.lib.Items == nil).Clicked() {
					st.draft = &api.Instruction{}
				}
			})
			for _, item := range st.lib.Items {
				ui.Row(c.Key("item-" + item.ID)).Gap(5).Wrap().AlignItems(ui.Center).Children(func() {
					users := a.instructionUsers(st.lib, item.ID)
					ui.Column(c).Grow(1).MinWidth(135).Children(func() {
						d6H3(c, p, item.Name)
						if len(users) > 0 {
							d6Xs(c, p, strings.Join(users, ", "))
						}
					})
					if !linked[item.ID] && d6SmButton(c.Key("add"), p, btnOutline, T("common.add", "Add"), st.busy).Clicked() {
						a.bindInstructions(st, botID, append(slices.Clone(refs), api.InstructionRef{ID: item.ID, Enabled: true}))
					}
					if d6SmButton(c.Key("edit"), p, btnOutline, T("common.edit", "Edit"), st.busy).Clicked() {
						st.draft, st.deleteID = &item, ""
					}
					if st.deleteID == item.ID && len(users) == 0 {
						if d6SmButton(c.Key("cancel"), p, btnOutline, T("common.cancel", "Cancel"), st.busy).Clicked() {
							st.deleteID = ""
						}
						if d6SmButton(c.Key("confirm"), p, btnDanger, T("common.confirmDelete", "Click again to confirm"), st.busy).Clicked() {
							a.instructionRequest(st, func(client *api.Client, ctx context.Context) (api.InstructionLibrary, error) {
								return client.DeleteInstruction(ctx, item.ID)
							})
						}
					} else if d6SmButton(c.Key("delete"), p, btnOutline, T("common.delete", "Delete"), st.busy || len(users) > 0).Clicked() {
						st.deleteID = item.ID
					}
				})
			}
		})
	})
}

func (a *App) instructionEditor(c *ui.Context, p *theme.Palette, st *instructionState) {
	T := i18n.T
	d := st.draft
	if users := a.instructionUsers(st.lib, d.ID); len(users) > 0 {
		d6Xs(c, p, T("settings.bots.instructionUsers", "Linked bots: {{bots}}", "bots", strings.Join(users, ", ")))
	}
	g3ShellInput(c.Key("name-"+d.ID), p, &d.Name, T("settings.bots.name", "Name")).ReadOnly(st.busy).FillWidth()
	ui.Box(c).FillWidth().Radius(radiusMd).Border(1, p.Border).Background(p.Background).Padding(6, 8).Children(func() {
		ui.TextAreaBase(c.Key("body-"+d.ID), &d.Content).Lines(5, 16).MinHeight(110).FillWidth().ReadOnly(st.busy).FontSize(textXs).TextColor(p.Foreground).Placeholder(T("settings.bots.instructions", "Instructions"))
	})
	ui.Row(c).Gap(6).Justify(ui.End).Children(func() {
		if d6SmButton(c.Key("cancel"), p, btnOutline, T("common.cancel", "Cancel"), st.busy).Clicked() {
			st.draft = nil
		}
		if d6SmButton(c.Key("save"), p, btnPrimary, T("common.save", "Save"), st.busy || strings.TrimSpace(d.Name) == "" || strings.TrimSpace(d.Content) == "").Clicked() {
			item := *d
			a.instructionRequest(st, func(client *api.Client, ctx context.Context) (api.InstructionLibrary, error) {
				return client.SaveInstruction(ctx, item)
			})
		}
	})
}
