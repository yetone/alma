package app

// Improved Add Project modal dialog: browse or paste folder path, customize
// project name, live-preview the auto-detected project type icon (or pick a
// custom icon), and choose a highlight color before creating the workspace.

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

type sbAddProjDialogState struct {
	path       string
	name       string
	nameEdited bool
	color      string
	icon       string
	busy       bool
	err        string
}

func sbExpandHome(p string) string {
	p = strings.TrimSpace(p)
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

// sbOpenAddProjectDialog opens the Add Project modal on local machines.
// On remote hosts, it keeps the direct remote folder browser flow.
func (a *App) sbOpenAddProjectDialog() {
	if a.rcRemote() {
		a.sbAddProjectRemote()
		return
	}
	a.sb.addProjDlg = &sbAddProjDialogState{}
}

func (a *App) sbAddProjectRemote() {
	c := a.client
	if c == nil {
		return
	}
	a.rcPickDir(func(path string) {
		name := rcBase(path)
		if name == "" || name == "." {
			name = path
		}
		ws, err := c.CreateWorkspace(a.ctx, path, name)
		if err != nil && !strings.Contains(err.Error(), "already exists") {
			a.update(func() { a.showError(err.Error()) })
			return
		}
		a.update(func() {
			if err == nil && ws != nil {
				a.ux72Joined(ws.ID)
			}
			a.sbFetchWorkspaces()
		})
	}, nil)
}

func (a *App) sbAddProjectDialog(c *ui.Context, p *theme.Palette) {
	s := &a.sb
	open := s.addProjDlg != nil
	if open {
		s.addProjDlgShown = *s.addProjDlg
	}
	dlg := s.addProjDlg
	if dlg == nil {
		dlg = &s.addProjDlgShown
	}

	cancel := func() {
		if s.addProjDlg != nil && s.addProjDlg.busy {
			return
		}
		s.addProjDlg = nil
	}

	submit := func() {
		if s.addProjDlg == nil || s.addProjDlg.busy {
			return
		}
		rawPath := sbExpandHome(s.addProjDlg.path)
		if rawPath == "" {
			s.addProjDlg.err = i18n.T("workspace.add.emptyPath", "Choose or enter a project folder path")
			return
		}
		name := strings.TrimSpace(s.addProjDlg.name)
		if name == "" {
			name = rcBase(rawPath)
			if name == "" || name == "." {
				name = rawPath
			}
		}
		cl := a.client
		if cl == nil {
			s.addProjDlg.err = i18n.T("common.disconnected", "Server not connected")
			return
		}
		colorID := s.addProjDlg.color
		iconID := s.addProjDlg.icon
		s.addProjDlg.busy = true
		s.addProjDlg.err = ""

		go func() {
			ws, err := cl.CreateWorkspace(a.ctx, rawPath, name)
			a.update(func() {
				if err != nil && !strings.Contains(err.Error(), "already exists") {
					if s.addProjDlg != nil {
						s.addProjDlg.busy = false
						s.addProjDlg.err = err.Error()
					}
					return
				}
				if err == nil && ws != nil {
					if colorID != "" {
						a.sbSetProjectHighlight(ws.ID, colorID)
					}
					if iconID != "" {
						a.sbSetProjectIcon(ws.ID, iconID)
					}
					a.ux72Joined(ws.ID)
				}
				s.addProjDlg = nil
				a.sbFetchWorkspaces()
			})
		}()
	}

	msgDialog(c, p, "sb-add-proj-dlg", &s.addProjDlgPres, open, cancel, 440, func() {
		g4DlgHeader(c, p,
			i18n.T("workspace.addWorkspace", "Add Project"),
			i18n.T("workspace.add.subtitle", "Pick a folder, customize its name, icon, and highlight color."),
		)

		ui.Column(c).Gap(10).Padding(6.5, 19.5).Children(func() {
			// Live sidebar header preview
			expanded := sbExpandHome(dlg.path)
			previewName := strings.TrimSpace(dlg.name)
			if previewName == "" && expanded != "" {
				previewName = rcBase(expanded)
			}
			if previewName == "" {
				previewName = i18n.T("workspace.add.previewPlaceholder", "New Project")
			}
			previewWs := &api.Workspace{Name: previewName, Path: expanded}
			detID := sbDetectProjectIcon(previewWs)
			_, detLabel, _ := sbProjectIconByID(detID)
			if detLabel == "" {
				detLabel = "Folder"
			}
			effIconID := detID
			if dlg.icon != "" {
				effIconID = dlg.icon
			}
			effSVG, effLabel, ok := sbProjectIconByID(effIconID)
			if !ok || effSVG == nil {
				effSVG, effLabel = luFolder, "Folder"
			}
			hlCol, hasHl := sbColorByID(dlg.color)
			accent := p.Primary
			if hasHl {
				accent = hlCol
			}

			preview := ui.Row(c.Key("ap-preview")).FillWidth().Height(34).Radius(mgRowRadius).
				Padding(0, 10).Gap(8).AlignItems(ui.Center)
			if hasHl {
				tintA := float32(0.14)
				if p.Dark {
					tintA = 0.20
				}
				preview.Background(hlCol.Alpha(tintA)).Border(1, hlCol.Alpha(0.35))
			} else {
				preview.Background(p.Muted.Alpha(0.45)).Border(1, p.Border.Alpha(0.5))
			}
			preview.Children(func() {
				if hasHl {
					ui.Box(c.Key("ap-bar")).Absolute().Left(2).Top(5).Bottom(5).Width(2.5).Radius(1.25).Background(hlCol)
				}
				iconFg := p.MutedForeground
				if hasHl {
					iconFg = hlCol
				}
				ui.Icon(c, effSVG).Size(14, 14).TextColor(iconFg).Shrink(0)
				ui.Text(c, previewName).Grow(1).Shrink(1).MinWidth(0).FontSize(sbProjHeaderFs).FontWeight(500).
					TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
				badgeTxt := effLabel
				if dlg.icon == "" {
					badgeTxt = i18n.T("common.auto", "Auto") + ": " + detLabel
				}
				ui.Box(c.Key("ap-badge")).Padding(2, 6).Radius(999).Background(accent.Alpha(0.14)).Children(func() {
					ui.Text(c, badgeTxt).FontSize(10).LineHeight(1.2).FontWeight(500).TextColor(accent).SingleLine()
				})
			})

			// Folder path + Browse button
			ui.Column(c.Key("ap-path-col")).Gap(4).Children(func() {
				ui.Text(c, i18n.T("workspace.add.folderLabel", "Folder")).FontSize(textXs).LineHeight(lhXs).
					FontWeight(500).TextColor(p.MutedForeground).SingleLine()
				ui.Row(c.Key("ap-path-row")).Gap(6).AlignItems(ui.Center).Children(func() {
					prevPath := dlg.path
					pathIn := g3Input(c.Key("ap-path-in"), p, &dlg.path, i18n.T("workspace.add.folderPlaceholder", "/path/to/project"))
					pathIn.Grow(1).Shrink(1).MinWidth(0)
					if s.addProjDlgPres.entering {
						pathIn.Focus()
					}
					if dlg.path != prevPath && s.addProjDlg != nil {
						s.addProjDlg.err = ""
						if !s.addProjDlg.nameEdited {
							if base := rcBase(sbExpandHome(dlg.path)); base != "" && base != "." && base != "/" {
								s.addProjDlg.name = base
							}
						}
					}
					if pathIn.Submitted() {
						submit()
					}
					browseBtn := g4Btn(c.Key("ap-browse"), p, g4B{
						v:     g4Outline,
						icon:  luFolder,
						label: i18n.T("workspace.add.browse", "Browse…"),
					})
					if browseBtn.Clicked() && !dlg.busy {
						a.rcPickDir(func(picked string) {
							a.update(func() {
								if s.addProjDlg == nil {
									return
								}
								s.addProjDlg.path = picked
								s.addProjDlg.err = ""
								if !s.addProjDlg.nameEdited || strings.TrimSpace(s.addProjDlg.name) == "" {
									if base := rcBase(picked); base != "" && base != "." {
										s.addProjDlg.name = base
									}
								}
							})
						}, nil)
					}
				})
			})

			// Project name
			ui.Column(c.Key("ap-name-col")).Gap(4).Children(func() {
				ui.Text(c, i18n.T("workspace.add.nameLabel", "Name")).FontSize(textXs).LineHeight(lhXs).
					FontWeight(500).TextColor(p.MutedForeground).SingleLine()
				prevName := dlg.name
				nameIn := g3Input(c.Key("ap-name-in"), p, &dlg.name, i18n.T("workspace.add.namePlaceholder", "Project name"))
				if dlg.name != prevName && s.addProjDlg != nil {
					s.addProjDlg.nameEdited = strings.TrimSpace(dlg.name) != ""
				}
				if nameIn.Submitted() {
					submit()
				}
			})

			// Highlight color picker
			ui.Row(c.Key("ap-col-row")).Gap(10).AlignItems(ui.Center).Padding(2, 0).Children(func() {
				ui.Text(c, i18n.T("sidebar.highlight.label", "Highlight")).FontSize(textXs).LineHeight(lhXs).
					FontWeight(500).TextColor(p.MutedForeground).SingleLine()
				sbColorDotRow(c, p, "ap-hl-dots", dlg.color, func(cid string) {
					if s.addProjDlg != nil {
						s.addProjDlg.color = cid
					}
				})
			})

			// Project icon picker (Auto + 12 icons)
			ui.Column(c.Key("ap-ic-col")).Gap(5).Children(func() {
				ui.Text(c, i18n.T("sidebar.projectIcon.label", "Icon")).FontSize(textXs).LineHeight(lhXs).
					FontWeight(500).TextColor(p.MutedForeground).SingleLine()
				autoTip := i18n.T("sidebar.projectIcon.auto", "Auto-detect") + " (" + detLabel + ")"
				ui.Row(c.Key("ap-ic-row")).Gap(4).AlignItems(ui.Center).Wrap().Children(func() {
					autoOn := dlg.icon == ""
					ab := ui.ButtonBase(c.Key("ap-ic-auto")).Height(22).Padding(0, 7).Radius(radiusSm).Shrink(0).
						AlignItems(ui.Center).Justify(ui.Center).Label(autoTip).Tooltip(autoTip)
					afg := p.MutedForeground
					if autoOn {
						ab.Background(accent.Alpha(0.18)).Border(1, accent.Alpha(0.65))
						afg = accent
					} else if ab.Hovered() {
						ab.Background(p.Muted)
						afg = p.Foreground
					}
					ab.Children(func() {
						ui.Text(c, i18n.T("common.auto", "Auto")).FontSize(10).LineHeight(1).FontWeight(500).TextColor(afg).SingleLine()
					})
					if ab.Clicked() && s.addProjDlg != nil {
						s.addProjDlg.icon = ""
					}
					for _, opt := range sbProjectIconPalette {
						opt := opt
						sbProjectIconBtn(c, p, opt, dlg.icon == opt.ID, accent, func(id string) {
							if s.addProjDlg != nil {
								s.addProjDlg.icon = id
							}
						})
					}
				})
			})

			if dlg.err != "" {
				g4Xs(c, dlg.err, p.Destructive)
			}
		})

		g4DlgFooter(c, func() {
			if g4Btn(c, p, g4B{v: g4Outline, label: i18n.T("common.cancel", "Cancel"), disabled: dlg.busy}).Clicked() {
				cancel()
			}
			createLbl := i18n.T("workspace.add.create", "Add Project")
			if dlg.busy {
				createLbl = i18n.T("common.creating", "Creating…")
			}
			if g4Btn(c, p, g4B{v: g4Primary, label: createLbl, disabled: dlg.busy}).Clicked() {
				submit()
			}
		})
	})
}
