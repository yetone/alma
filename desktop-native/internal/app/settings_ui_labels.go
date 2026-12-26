package app

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// The GTD sidebar's label manager (UISettings.tsx's Label Management),
// its LabelDialog and the delete AlertDialog.

// uiSLabelColors is LABEL_COLORS (src/types/threadLabel.ts).
var uiSLabelColors = []string{"#ef4444", "#f97316", "#eab308", "#22c55e", "#14b8a6", "#3b82f6", "#8b5cf6", "#ec4899", "#6b7280"}

type uiSLabels struct {
	asked bool
	list  []api.UISThreadLabel

	// LabelDialog
	open    bool
	pres    presence
	editing *api.UISThreadLabel
	name    string
	color   string
	focused bool
	saving  bool

	// the delete AlertDialog
	del     *api.UISThreadLabel
	delShow bool
	delPres presence
}

// uiSFetchLabels is fetchLabels: GET /api/thread-labels.
func (a *App) uiSFetchLabels(l *uiSLabels) {
	l.asked = true
	if a.client == nil {
		return
	}
	client := a.client
	go func() {
		list, err := client.UISThreadLabels(a.ctx)
		if err != nil {
			return
		}
		a.update(func() { l.list = list })
	}()
}

type uiSRowBgKey struct{}

// uiSLabelSection is the pt-4 border-t block: the "Manage Labels" header
// with its outline sm Add button, and the space-y-2 list of labels.
func (a *App) uiSLabelSection(c *ui.Context, p *theme.Palette, st *uiSPage) {
	l := &st.labels
	if !l.asked {
		a.uiSFetchLabels(l)
	}
	T := i18n.T
	ui.Column(c.Key("labels")).Padding(sgStep12, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(p.Border).Children(func() {
		ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Margin(0, 0, sgStep10, 0).Children(func() {
			sLabel(c, p, T("settings.ui.manageLabels", "Manage Labels"))
			add := T("settings.ui.addLabel", "Add Label")
			b := mgBtn(c.Key("add"), p, btnOpt{V: btnOutline, Sm: true, Icon: siUiPlus, Label: add}).Shrink(0)
			if b.Clicked() {
				a.uiSOpenLabelDialog(l, nil)
			}
		})
		sStack(c, 6.5, func() {
			if len(l.list) == 0 {
				ui.Text(c, T("settings.ui.noLabels", "No labels created yet")).Padding(sgStep12, 0).
					FontSize(textSm).LineHeight(lhSm).TextAlign(ui.Center).TextColor(p.MutedForeground)
				return
			}
			for i := range l.list {
				lb := l.list[i]
				row := ui.Row(c.Key("label-"+lb.ID)).Justify(ui.SpaceBetween).AlignItems(ui.Center).Padding(sgStep6).
					Radius(swCardRadius).Border(1, p.Border)
				bg := p.Background
				if row.Hovered() {
					bg = p.Muted.Alpha(0.5)
				}
				row.Background(fadeColor(row, uiSRowBgKey{}, bg, hoverDuration))
				row.Children(func() {
					ui.Row(c).Gap(sgStep6).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
						ui.Box(c).Size(13, 13).Radius(6.5).Shrink(0).Background(ui.Hex(lb.Color))
						ui.Text(c, lb.Name).FontSize(textSm).FontWeight(500).LineHeight(lhSm).TextColor(p.Foreground).MaxLines(1)
					})
					ui.Row(c).Gap(sgStep4).AlignItems(ui.Center).Shrink(0).Children(func() {
						if uiSGhostIcon(c.Key("edit"), p, siUiPencil, "Edit label", p.Foreground) {
							a.uiSOpenLabelDialog(l, &lb)
						}
						if uiSGhostIcon(c.Key("delete"), p, siUiTrash2, "Delete label", p.Destructive) {
							l.del = &lb
							l.delShow = true
						}
					})
				})
			}
		})
	})
}

// uiSGhostIcon is Button variant="ghost" size="icon" className="h-7 w-7"
// holding one 13px icon (hover:bg-muted/50).
func uiSGhostIcon(c *ui.Context, p *theme.Palette, icon *ui.SVG, label string, fg ui.Color) bool {
	b := ui.ButtonBase(c).Size(22.75, 22.75).Radius(swCardRadius).Justify(ui.Center).AlignItems(ui.Center).Label(label)
	if b.Hovered() {
		b.Background(rowHover(p))
	}
	b.Transition(colorFade(hoverDuration)).Children(func() {
		ui.Icon(c, icon).Size(13, 13).TextColor(fg)
	})
	return b.Clicked()
}

func (a *App) uiSOpenLabelDialog(l *uiSLabels, lb *api.UISThreadLabel) {
	l.editing = lb
	l.name, l.color = "", uiSLabelColors[0]
	if lb != nil {
		l.name, l.color = lb.Name, lb.Color
	}
	l.open, l.focused, l.saving = true, false, false
}

// uiSSaveLabel is handleSaveLabel: create or update, refetch, close.
func (a *App) uiSSaveLabel(l *uiSLabels) {
	name := strings.TrimSpace(l.name)
	if name == "" || l.saving || a.client == nil {
		return
	}
	l.saving = true
	client, color := a.client, l.color
	var id string
	if l.editing != nil {
		id = l.editing.ID
	}
	go func() {
		var err error
		if id != "" {
			_, err = client.UISUpdateThreadLabel(a.ctx, id, name, color)
		} else {
			_, err = client.UISCreateThreadLabel(a.ctx, name, color)
		}
		list, lerr := client.UISThreadLabels(a.ctx)
		a.update(func() {
			l.saving = false
			if lerr == nil {
				l.list = list
			}
			if err == nil {
				l.open = false
			}
		})
	}()
}

type uiSSwatchKey struct{}

// uiSLabelDialog is LabelDialog: a 400 wide Dialog over a black/30
// backdrop-blur-sm overlay, with the name Input, the 5-column color grid
// and the Cancel / Create (Save) footer.
func (a *App) uiSLabelDialog(c *ui.Context, p *theme.Palette, st *uiSPage) {
	l := &st.labels
	if !l.pres.shown(l.open) {
		return
	}
	T := i18n.T
	open := l.open
	edit := l.editing != nil
	// The backdrop is a layer of its own under the dialog's: an absolute
	// sibling would paint (and take presses) over the centered panel.
	var v float32
	ui.Overlay(c, func() {
		back := ui.Box(c.Key("label-dialog-back")).Absolute().Left(0).Top(0).Right(0).Bottom(0).IgnoreInput(true)
		v = l.pres.progress(back, open, dialogDuration, cssEaseOut)
		dnFrostFade(back, p, v, 3, ui.RGBA(0, 0, 0, 0.3)) // dn_modal.go
	})
	ui.Overlay(c, func() {
		root := ui.Column(c.Key("label-dialog")).Absolute().Left(0).Top(0).Right(0).Bottom(0).Modal().
			Justify(ui.Center).AlignItems(ui.Center)
		if root.OverlayShortcut(0, ui.KeyEscape) {
			l.open = false
		}
		root.Children(func() {
			bg, border := ui.Hex("#ffffff"), ui.Hex("#e5e7eb").Alpha(0.6)
			title, desc, label := ui.Hex("#374151"), ui.Hex("#6b7280"), ui.Hex("#1f2937")
			if p.Dark {
				bg, border = ui.Hex("#262626"), ui.Hex("#404040").Alpha(0.5)
				title, desc, label = ui.Hex("#e5e7eb"), ui.Hex("#9ca3af"), ui.Hex("#e5e7eb")
			}
			panel := ui.Column(c.Key("panel")).Width(400).Radius(12.125).Background(bg).Border(1, border).
				Shadow(n1DlgShadow(p.Dark))
			l.pres.dialogPanel(panel, open)
			// A press outside the panel (on the overlay) closes it; the
			// backdrop's own Clicked would also see presses on the panel.
			if open && panel.PressedOutside() {
				l.open = false
			}
			panel.Children(func() {
				// DialogHeader
				ui.Column(c).Padding(sgDialogPad, sgDialogPad, sgStackY, sgDialogPad).Gap(sgStep4).Children(func() {
					ui.Row(c).Gap(sgStep6).AlignItems(ui.Center).Children(func() {
						ui.Box(c).Size(13, 13).Radius(6.5).Shrink(0).Background(ui.Hex(l.color))
						t := T("label.dialog.addTitle", "Add Label")
						if edit {
							t = T("label.dialog.editTitle", "Edit Label")
						}
						ui.Text(c, t).FontSize(13).FontWeight(500).LineHeight(1).TextColor(title)
					})
					d := T("label.dialog.addDesc", "")
					if edit {
						d = T("label.dialog.editDesc", "")
					}
					ui.Text(c, d).FontSize(textSm).LineHeight(lhSm).TextColor(desc)
				})
				// The fields
				ui.Column(c).Padding(sgStep6, sgDialogPad).Gap(sgDialogGap).Children(func() {
					ui.Column(c).Children(func() {
						ui.Text(c, T("label.dialog.name", "Label Name")).FontSize(textSm).FontWeight(500).LineHeight(lhSm).
							TextColor(label).Margin(0, 0, sgStep10, 0)
						ph := T("label.dialog.namePlaceholder", "")
						in := ui.TextInputBase(c.Key("name"), &l.name).Placeholder(ph).Label(T("label.dialog.name", "Label Name"))
						uiSDialogInput(in, p, label)
						if !l.focused && open {
							in.Focus()
							l.focused = true
						}
						if in.Submitted() {
							a.uiSSaveLabel(l)
						}
					})
					ui.Column(c).Children(func() {
						ui.Text(c, T("label.dialog.color", "Label Color")).FontSize(textSm).FontWeight(500).LineHeight(lhSm).
							TextColor(label).Margin(0, 0, sgStep10, 0)
						var cells []func()
						for _, col := range uiSLabelColors {
							cells = append(cells, func() {
								sel := strings.EqualFold(col, l.color)
								b := ui.ButtonBase(c.Key("swatch-"+col)).Size(32.5, 32.5).Radius(16.25).Label(col).
									AlignSelf(ui.Start).Background(ui.Hex(col)).TransformOrigin(0.5, 0.5)
								ring := ui.Transparent
								s := float32(1)
								switch {
								case sel:
									ring, s = p.Foreground, 1.1
									b.Shadow(0, 4, 6, -1, ui.RGBA(0, 0, 0, 0.1)).Shadow(0, 2, 4, -2, ui.RGBA(0, 0, 0, 0.1))
								default:
									if b.Hovered() {
										s = 1.05
									}
									b.Shadow(0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.1)).Shadow(0, 1, 2, -1, ui.RGBA(0, 0, 0, 0.1))
								}
								s = fadeValue(b, uiSSwatchKey{}, s, hoverDuration)
								b.Border(2, fadeColor(b, fgKey{}, ring, hoverDuration)).Scale(s, s)
								if b.Clicked() {
									l.color = col
								}
							})
						}
						uiSGrid(c, 9.75, 5, cells)
					})
				})
				// DialogFooter
				ui.Row(c).Justify(ui.End).Gap(sgStep6).Padding(sgStackY, sgDialogPad, sgDialogPad, sgDialogPad).Children(func() {
					if sButton(c.Key("cancel"), p, btnOutline, T("common.cancel", "Cancel"), false).Clicked() {
						l.open = false
					}
					ok := T("common.create", "Create")
					if edit {
						ok = T("common.save", "Save")
					}
					if sButton(c.Key("ok"), p, btnPrimary, ok, strings.TrimSpace(l.name) == "").Clicked() {
						a.uiSSaveLabel(l)
					}
				})
			})
		})
	})
}

// uiSDialogInput is the dialog's Input, as the LabelDialog's own classes
// leave it: rounded-md, border-gray-300, py-1 px-3, h-9 at the density.
func uiSDialogInput(in ui.Element, p *theme.Palette, fg ui.Color) {
	border := ui.Hex("#cbd5e1")
	if p.Dark {
		border = ui.Hex("#4b5563")
	}
	in.Height(swControlH).Padding(sgStep4, sgStep10).Radius(radiusMd).FontSize(textSm).LineHeight(lhSm).TextColor(fg).
		PlaceholderColor(p.MutedForeground.Alpha(0.6)).Background(ui.Transparent)
	ring := float32(0)
	if in.Focused() {
		border, ring = p.Ring, 3
	}
	ring = fadeValue(in, netSRingKey{}, ring, hoverDuration)
	in.Border(1, fadeColor(in, fgKey{}, border, hoverDuration))
	if ring > 0.01 {
		in.Shadow(0, 0, 0, ring, p.Ring.Alpha(0.5))
	}
}

// uiSDeleteDialog is the AlertDialog asking before a label is deleted:
// black/50 over the page, a 416 wide panel (p-6 gap-4, rounded-lg,
// shadow-lg) fading and zooming in over 200ms. Only Cancel and Escape
// dismiss it.
func (a *App) uiSDeleteDialog(c *ui.Context, p *theme.Palette, st *uiSPage) {
	l := &st.labels
	if !l.delPres.shown(l.delShow) {
		return
	}
	T := i18n.T
	open := l.delShow
	var v float32
	ui.Overlay(c, func() {
		back := ui.Box(c.Key("label-delete-back")).Absolute().Left(0).Top(0).Right(0).Bottom(0).IgnoreInput(true)
		v = l.delPres.progress(back, open, dialogDuration, cssEaseOut)
		back.Background(lightScrim(ui.RGBA(0, 0, 0, 0.5))).Opacity(v)
	})
	ui.Overlay(c, func() {
		root := ui.Column(c.Key("label-delete")).Absolute().Left(0).Top(0).Right(0).Bottom(0).Modal().
			Justify(ui.Center).AlignItems(ui.Center)
		if root.OverlayShortcut(0, ui.KeyEscape) {
			l.delShow = false
		}
		root.Children(func() {
			// Radix centres it with top-50% translate-y-[-50%]: it is laid
			// out half its height lower than the flex centre puts it.
			panel := ui.Column(c.Key("panel"))
			panel.SnapLifted(panel.LayoutBounds().H/2).Width(416).Padding(sgDialogPad).Gap(sgDialogGap).Radius(sgRadius).Border(1, p.Border).Background(p.Background).
				Shadow(n1DlgShadow(p.Dark))
			l.delPres.dialogPanel(panel, open)
			panel.Children(func() {
				ui.Column(c).Gap(sgStep6).Children(func() {
					ui.Text(c, T(fa1LabelDelKey(l, "deleteLabelTitle"), "Delete Label")).FontSize(14.625).FontWeight(600).
						LineHeight(22.75 / 14.625).TextColor(p.Foreground)
					ui.Text(c, T(fa1LabelDelKey(l, "deleteLabelDesc"), "")).FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground)
				})
				ui.Row(c).Justify(ui.End).Gap(sgStep6).Children(func() {
					cancel := T("common.cancel", "Cancel")
					cb := uiSAlertButton(c.Key("cancel"), p, cancel, false)
					if cb.Clicked() && open {
						l.delShow = false
					}
					del := T("common.delete", "Delete")
					if uiSAlertButton(c.Key("delete"), p, del, true).Clicked() && open && l.del != nil {
						id := l.del.ID
						l.delShow = false
						if a.client != nil {
							client := a.client
							go func() {
								err := client.UISDeleteThreadLabel(a.ctx, id)
								list, lerr := client.UISThreadLabels(a.ctx)
								a.update(func() {
									if err == nil && lerr == nil {
										l.list = list
									}
								})
							}()
						}
					}
				})
			})
		})
	})
}

// uiSAlertButton is AlertDialogCancel (secondary) or the destructive
// AlertDialogAction, as Alma's one text button.
func uiSAlertButton(c *ui.Context, p *theme.Palette, label string, destructive bool) ui.Element {
	v := btnOutline
	if destructive {
		v = btnDanger // the outline destructive action: Magpie's danger text
	}
	return sButton(c, p, v, label, false)
}
