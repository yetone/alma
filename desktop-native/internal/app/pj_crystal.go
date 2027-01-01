package app

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// pjDockState is CrystalDock: the sidebar-footer Gem popover.
type pjDockState struct {
	open          bool
	showDismissed bool
	pres          presence
	data          *api.PjCrystalOverview
	hasNews       bool
	loading       bool
	stale         bool
	seq           int
}

// pjCrystalDlgState is CrystalDialog; id == "" is closed.
type pjCrystalDlgState struct {
	id            string
	shownID       string // kept through the close animation
	pres          presence
	detail        *api.PjCrystalDetail
	nameDraft     *string
	drafts        map[string]string
	wasFocused    map[string]bool
	prefilling    bool
	prefillNotice string
	prefillErr    bool
	confirming    bool
	seq           int
	openSeq       int
}

var pjCrystalTypes = []string{"entity", "concept", "claim", "process", "rule", "project"}

func (a *App) pjDockLoad() {
	st := &a.pj().dock
	if a.client == nil {
		return
	}
	st.seq++
	seq, cl := st.seq, a.client
	st.loading, st.stale = true, false
	go func() {
		d, err := cl.PjCrystalOverview(a.ctx)
		a.update(func() {
			if st.seq != seq {
				return
			}
			st.loading = false
			if err == nil {
				st.data = &d
			}
		})
	}()
}

// pjCrystalOnEvent: open dock → refetch; closed → the news dot (a contour
// change is deliberately not news). The open dialog refetches too.
func (a *App) pjCrystalOnEvent(ev api.Event) {
	if !strings.HasPrefix(ev.Type, "crystal_") {
		return
	}
	st := &a.pj().dock
	if st.open {
		a.pjDockLoad()
	} else if ev.Type != "crystal_contour_changed" && ev.Type != "crystal_dismissed" && ev.Type != "crystal_restored" {
		st.hasNews = true
	}
	if a.pj().crystal.id != "" {
		a.pjCrystalLoad()
	}
}

// pjCrystalDock is the trigger (replaces the sidebar footer's Gem stub)
// and its popover.
func (a *App) pjCrystalDock(c *ui.Context, p *theme.Palette) {
	if !a.featOn(featCrystal) { // features_shown.go
		return
	}
	st := &a.pj().dock
	T := i18n.T
	b := footIcon(c, p, "crystal-dock", pjiGem, T("crystal.dockTitle", "Crystallization"), st.open, func() {
		if st.hasNews {
			ui.Box(c).Absolute().Right(3.25).Top(3.25).Size(4.875, 4.875).Radius(2.4375).Background(p.Primary)
		}
	})
	if b.Clicked() {
		st.open = !st.open
		if st.open {
			st.hasNews = false
			a.pjDockLoad()
		}
	}
	open := st.open
	shown := st.pres.shown(open)
	if !shown {
		return
	}
	ui.PopoverBase(c, b, &shown, func(panel ui.Element) {
		panel.AttachTo(b, ui.AnchorTopStart, ui.AnchorBottomStart).Margin(0, 0, 4, 0)
		st.pres.radix(panel, open, 0, slide, 0, 1)
		popShadow(panel.Width(208).Padding(6.5).Radius(radiusMd).Background(p.Popover).Border(1, p.Border), p)
		panel.Children(func() { a.pjDockBody(c, p) })
	})
	if open && !shown {
		st.open = false
	}
}

func pjSmall(c *ui.Context, s string, fg ui.Color) ui.Element {
	return ui.Text(c, s).FontSize(11).LineHeight(1.4).TextColor(fg) // text-[11px] is literal px
}

func (a *App) pjDockBody(c *ui.Context, p *theme.Palette) {
	st := &a.pj().dock
	T := i18n.T
	d := st.data
	pjSmall(c, T("crystal.dockTitle", "Crystallization"), p.MutedForeground).FontWeight(500).Padding(0, 4.875, 4.875, 4.875)
	capacity := 3
	var slots, backpack, formal, dismissed []api.PjCrystal
	contour := 0
	if d != nil {
		if d.SlotCapacity > 0 {
			capacity = d.SlotCapacity
		}
		slots, backpack, formal, dismissed, contour = d.Slots, d.Backpack, d.Formal, d.Dismissed, d.ContourCount
	}
	ui.Column(c.Key("slots")).Gap(1.625).Children(func() {
		for i := 1; i <= capacity; i++ {
			var seed *api.PjCrystal
			for j := range slots {
				if slots[j].Slot != nil && *slots[j].Slot == i {
					seed = &slots[j]
				}
			}
			if seed != nil {
				s := *seed
				a.pjDockRow(c.Key("s"+s.ID), p, s, pjiMoon, T("crystal.recall", "Recall to backpack"), func() {
					cl := a.client
					go func() {
						_ = cl.PjSetSlot(a.ctx, s.ID, nil)
						a.update(a.pjDockLoad)
					}()
				})
				continue
			}
			ui.Row(c.Key(fmt.Sprint("e", i))).AlignItems(ui.Center).Padding(3.25, 4.875).Radius(radiusMd).
				Border(1, p.Border.Alpha(0.6)).BorderStyle(ui.BorderDashed).Children(func() {
				pjSmall(c, T("crystal.emptySlot", "Empty slot {{n}}", "n", i), p.MutedForeground.Alpha(0.6))
			})
		}
	})
	if contour > 0 {
		pjSmall(c, T("crystal.contourHint", "Nuclei forming: {{count}}", "count", contour), p.MutedForeground.Alpha(0.7)).Padding(6.5, 4.875, 0, 4.875)
	}
	section := func(key, title string, maxH float32, items []api.PjCrystal, wake bool) {
		ui.Column(c.Key(key)).Margin(6.5, 0, 0, 0).Padding(4.875, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.6)).Children(func() {
			pjSmall(c, title, p.MutedForeground).Padding(0, 4.875, 3.25, 4.875)
			ui.Scroll(c.Key("l")).MaxHeight(maxH).FillWidth().Children(func() {
				ui.Column(c).Gap(1.625).Children(func() {
					for _, it := range items {
						it := it
						if wake && it.Origin == "seed" {
							a.pjDockRow(c.Key(it.ID), p, it, pjiArrowUpFromDot, T("crystal.wake", "Wake into a slot"), func() {
								used := map[int]bool{}
								for _, s := range slots {
									if s.Slot != nil {
										used[*s.Slot] = true
									}
								}
								n := 1
								for used[n] {
									n++
								}
								cl := a.client
								go func() {
									_ = cl.PjSetSlot(a.ctx, it.ID, &n)
									a.update(a.pjDockLoad)
								}()
							})
						} else if wake && it.Origin == "nucleus" {
							a.pjDockRow(c.Key(it.ID), p, it, pjiX, T("crystal.dismiss", "Dismiss"), func() {
								cl := a.client
								if cl == nil {
									return
								}
								go func() {
									err := cl.PjDismissCrystal(a.ctx, it.ID, true)
									a.update(func() {
										if err != nil {
											a.showError(pjErr(err))
										}
										a.pjDockLoad()
									})
								}()
							})
						} else {
							a.pjDockRow(c.Key(it.ID), p, it, nil, "", nil)
						}
					}
				})
			})
		})
	}
	if len(backpack) > 0 {
		section("bp", T("crystal.backpack", "Backpack (dormant)"), 130, backpack, true)
	}
	if len(formal) > 0 {
		section("fm", T("crystal.formal", "Formal crystals"), 104, formal, false)
	}
	if len(dismissed) > 0 {
		ui.Column(c.Key("dm")).Margin(6.5, 0, 0, 0).Padding(4.875, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(p.Border.Alpha(0.6)).Children(func() {
			chev := pjiChevronRight
			if st.showDismissed {
				chev = pjiChevronDown
			}
			lbl := T("crystal.dismissedSection", "Dismissed ({{count}})", "count", len(dismissed))
			hb := ui.ButtonBase(c.Key("toggle")).FillWidth().AlignItems(ui.Center).Gap(3.25).Padding(1.625, 4.875).Radius(radiusSm).Label(lbl)
			if hb.Hovered() {
				hb.Background(p.Muted)
			}
			hb.Children(func() {
				ui.Icon(c, chev).Size(11, 11).TextColor(p.MutedForeground).Shrink(0)
				pjSmall(c, lbl, p.MutedForeground)
			})
			if hb.Clicked() {
				st.showDismissed = !st.showDismissed
			}
			if st.showDismissed {
				ui.Scroll(c.Key("l")).MaxHeight(96).FillWidth().Margin(3.25, 0, 0, 0).Children(func() {
					ui.Column(c).Gap(1.625).Children(func() {
						for _, it := range dismissed {
							it := it
							a.pjDockRow(c.Key(it.ID), p, it, pjiArrowUpFromDot, T("crystal.restore", "Restore to backpack"), func() {
								cl := a.client
								if cl == nil {
									return
								}
								go func() {
									err := cl.PjDismissCrystal(a.ctx, it.ID, false)
									a.update(func() {
										if err != nil {
											a.showError(pjErr(err))
										}
										a.pjDockLoad()
									})
								}()
							})
						}
					})
				})
			}
		})
	}
	if d != nil && len(slots)+len(backpack)+len(formal)+len(dismissed)+contour == 0 {
		pjSmall(c, T("crystal.empty", "No crystallization yet. Recurring appellations grow on their own; you can also multi-select Timeline cards to plant a seed."),
			p.MutedForeground.Alpha(0.7)).Padding(6.5, 4.875).Wrap()
	}
}

func (a *App) pjDockRow(c *ui.Context, p *theme.Palette, cr api.PjCrystal, icon *ui.SVG, label string, act func()) {
	row := ui.Row(c).AlignItems(ui.Center).Gap(4.875).Padding(3.25, 4.875).Radius(radiusMd).Height(26)
	hov := row.Hovered()
	if hov {
		row.Background(p.Muted)
	}
	row.Children(func() {
		fg := p.MutedForeground
		if cr.Stage == "formal" {
			fg = p.Primary
		}
		ui.Icon(c, pjiGem).Size(12, 12).TextColor(fg).Shrink(0)
		nb := ui.ButtonBase(c.Key("n")).Grow(1).Shrink(1).MinWidth(0).Label(cr.Name)
		nb.Children(func() {
			ui.Text(c, cr.Name).FontSize(textXs).LineHeight(lhXs).TextColor(p.Foreground).MaxLines(1).Ellipsis("…").FillWidth().TextAlign(ui.Start)
		})
		if nb.Clicked() {
			a.pjOpenCrystal(cr.ID)
		}
		if cr.Notified == 1 && cr.Stage == "candidate" {
			ui.Box(c).Size(4.875, 4.875).Radius(2.4375).Background(p.Primary).Shrink(0)
		}
		if icon != nil {
			ib := ghostIcon{w: 19.5, radius: radiusMd, icon: 13, fg: p.MutedForeground}.build(c.Key("a"), p, icon, label) // Button svgs are size-4
			ib.Opacity(fadeValue(ib, "op", map[bool]float32{true: 1, false: 0}[hov], hoverDuration))
			if ib.Clicked() && act != nil {
				act()
			}
		}
	})
}

// pjOpenCrystal opens CrystalDialog on a crystal id.
func (a *App) pjOpenCrystal(id string) {
	st := &a.pj().crystal
	st.openSeq++
	st.id, st.shownID = id, id
	st.detail, st.nameDraft = nil, nil
	st.drafts, st.wasFocused = map[string]string{}, map[string]bool{}
	st.prefillNotice, st.prefillErr = "", false
	a.pjCrystalLoad()
}

func (a *App) pjCrystalLoad() {
	st := &a.pj().crystal
	if a.client == nil || st.id == "" {
		return
	}
	st.seq++
	seq, cl, id := st.seq, a.client, st.id
	go func() {
		d, err := cl.PjCrystal(a.ctx, id)
		a.update(func() {
			if st.seq != seq || err != nil {
				return
			}
			if st.detail == nil || st.detail.ID != d.ID {
				st.drafts = map[string]string{}
			}
			st.detail = &d
			for f, e := range d.Checklist {
				if !st.wasFocused[f] {
					st.drafts[f] = e.Value
				}
			}
		})
	}()
}

func (a *App) pjCrystalClose() {
	st := &a.pj().crystal
	st.id = ""
	st.prefillNotice, st.prefillErr = "", false
	if a.pj().dock.open {
		a.pjDockLoad()
	}
}

func (a *App) pjCrystalDialog(c *ui.Context, p *theme.Palette) {
	st := &a.pj().crystal
	T := i18n.T
	d := st.detail
	formal := d != nil && d.Stage == "formal"
	dismissed := d != nil && d.Stage == "dismissed"
	readOnly := formal || dismissed
	ready := d != nil && d.Validation != nil && d.Validation.Ready
	run := func(fn func(cl *api.Client) error, after func()) {
		cl := a.client
		if cl == nil {
			return
		}
		go func() {
			err := fn(cl)
			a.update(func() {
				if after != nil {
					after()
				}
				if err != nil {
					a.showError(pjErr(err))
				}
				a.pjCrystalLoad()
			})
		}()
	}
	pjDialog(c, p, "pj-crystal", &st.pres, st.id != "", a.pjCrystalClose, pjDlgOpts{w: 560, top: -1}, func() {
		// Header: Gem + name + stage pill; termStats or the subtitle.
		ui.Column(c).Padding(16.25, 16.25, 9.75, 16.25).Gap(4.875).Shrink(0).Children(func() { // dn: DialogHeader px-5 pt-5 pb-3 space-y-1.5
			ui.Row(c).AlignItems(ui.Center).Gap(6.5).Children(func() {
				gfg := p.MutedForeground
				if formal {
					gfg = p.Primary
				}
				ui.Icon(c, pjiGem).Size(15, 15).TextColor(gfg).Shrink(0)
				name := "…"
				if d != nil {
					name = d.Name
				}
				ui.Text(c, name).FontSize(13).FontWeight(500).LineHeight(1).LetterSpacing(-0.325).TextColor(pjTitleColor(p)).MaxLines(1).Ellipsis("…").Shrink(1)
				if d != nil {
					pill := T("crystal.stageFormal", "formal")
					if !formal {
						origin := T("crystal.originNucleus", "Nucleus")
						if d.Origin == "seed" {
							origin = T("crystal.originSeed", "Seed")
						}
						if dismissed {
							pill = origin + " · " + T("crystal.stageDismissed", "dismissed")
						} else {
							pill = origin + " · " + T("crystal.stageCandidate", "candidate")
						}
					}
					ui.Text(c, pill).Padding(1.625, 6.5).Radius(999).Border(1, p.Border.Alpha(0.6)).FontSize(11).LineHeight(1.4).TextColor(p.MutedForeground).Shrink(0)
				}
			})
			desc := T("crystal.subtitle", "Becomes a formal @-object only when sources are traceable, the checklist is complete, and YOU approve.")
			if d != nil && d.TermStats != nil {
				ts := d.TermStats
				desc = T("crystal.termStats", "{{count}} mentions · {{turns}} turns · {{threads}} threads · {{days}} days",
					"count", ts.Count, "turns", ts.Turns, "threads", ts.Threads, "days", ts.Days)
			}
			ui.Text(c, desc).FontSize(textSm).LineHeight(lhSm).TextColor(pjDescColor(p)).Wrap()
		})
		_, wh := c.Size()
		maxH := wh * 0.6
		ui.Scroll(c.Key("body")).MaxHeight(maxH).FillWidth().Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c).Gap(13).Padding(0, 19.5, 6.5, 19.5).Children(func() {
				if d == nil {
					return
				}
				head := func(s string) {
					ui.Text(c, s).FontSize(textXs).FontWeight(500).LineHeight(lhXs).TextColor(p.MutedForeground).Margin(0, 0, 3.25, 0)
				}
				// Materials.
				ui.Column(c.Key("mat")).Children(func() {
					head(T("crystal.materials", "Materials ({{count}})", "count", len(d.Materials)))
					ui.Scroll(c.Key("ml")).MaxHeight(91).FillWidth().Radius(radiusMd).Border(1, p.Border.Alpha(0.6)).Children(func() {
						ui.Column(c).Padding(4.875).Gap(1.625).Children(func() {
							if len(d.Materials) == 0 {
								pjSmall(c, T("crystal.noMaterials", "No materials yet."), p.MutedForeground.Alpha(0.7)).Padding(0, 3.25)
							}
							for _, m := range d.Materials {
								a.pjMaterialRow(c.Key(fmt.Sprint("m", m.ID)), p, d.ID, m, !readOnly, run)
							}
						})
					})
				})
				if len(d.Related) > 0 {
					ui.Column(c.Key("rel")).Children(func() {
						head(T("crystal.related", "Related crystals (shared materials)"))
						ui.Row(c).Wrap().Gap(3.25).Children(func() {
							for _, r := range d.Related {
								r := r
								b := ui.ButtonBase(c.Key(r.ID)).AlignItems(ui.Center).Gap(3.25).Padding(1.625, 6.5).Radius(999).Border(1, p.Border.Alpha(0.6)).Label(r.Name)
								fg := p.MutedForeground
								if b.Hovered() {
									b.Background(p.Muted)
									fg = p.Foreground
								}
								b.Transition(colorFade(hoverDuration)).Children(func() {
									gfg := fg
									if r.Stage == "formal" {
										gfg = p.Primary
									}
									ui.Icon(c, pjiGem).Size(10, 10).TextColor(gfg)
									ui.Text(c, r.Name).FontSize(textXs).LineHeight(lhXs).TextColor(fg)
									ui.Text(c, T("crystal.sharedMaterials", "{{count}} shared", "count", r.Shared)).FontSize(10).TextColor(p.MutedForeground.Alpha(0.7))
								})
								if b.Clicked() {
									a.pjOpenCrystal(r.ID)
								}
							}
						})
					})
				}
				if !readOnly {
					ui.Column(c.Key("type")).Children(func() {
						head(T("crystal.type", "Object type"))
						ui.Row(c).Wrap().Gap(3.25).Children(func() {
							for _, ty := range pjCrystalTypes {
								ty := ty
								on := d.Type != nil && *d.Type == ty
								b := ui.ButtonBase(c.Key(ty)).Padding(1.625, 8.125).Radius(999).Label(ty)
								fg := p.MutedForeground
								if on {
									b.Border(1, p.Primary.Alpha(0.5)).Background(p.Primary.Alpha(0.1))
									fg = p.Primary
								} else {
									b.Border(1, p.Border.Alpha(0.6))
									if b.Hovered() {
										b.Background(p.Muted)
									}
								}
								b.Transition(colorFade(hoverDuration)).Children(func() {
									ui.Text(c, T("crystal.type_"+ty, ty)).FontSize(textXs).LineHeight(lhXs).TextColor(fg)
								})
								if b.Clicked() {
									st.prefillNotice, st.prefillErr = "", false
									id := d.ID
									run(func(cl *api.Client) error { return cl.PjSetCrystalType(a.ctx, id, ty) }, nil)
								}
							}
						})
					})
				}
				if len(d.ChecklistSpec) > 0 {
					a.pjCrystalChecklist(c.Key("cl"), p, d, readOnly, run)
				}
				if !readOnly && ready {
					ui.Column(c.Key("ready")).Padding(8.125).Radius(radiusMd).Border(1, p.Primary.Alpha(0.4)).Background(p.Primary.Alpha(0.05)).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(3.25).Margin(0, 0, 4.875, 0).Children(func() {
							ui.Icon(c, pjiCheck).Size(12, 12).TextColor(p.Primary)
							ui.Text(c, T("crystal.readyTitle", "Ready to crystallize")).FontSize(textXs).FontWeight(500).LineHeight(lhXs).TextColor(p.Primary)
						})
						pjSmall(c, T("crystal.readyHint", ""), p.MutedForeground).Wrap().Margin(0, 0, 6.5, 0)
						if st.nameDraft == nil {
							n := d.Name
							st.nameDraft = &n
						}
						g3Input(c.Key("name"), p, st.nameDraft, "").Height(22.75).FontSize(textXs).Background(p.Background)
					})
				}
			})
		})
		g3DialogFooter(c, func() {
			if d == nil {
				return
			}
			if formal {
				if pjGhostBtn(c.Key("close"), p, T("common.close", "Close"), false, true).Clicked() {
					a.pjCrystalClose()
				}
				return
			}
			if dismissed {
				if pjGhostBtn(c.Key("restore"), p, T("crystal.restore", "Restore to backpack"), false, true).Clicked() {
					id := d.ID
					run(func(cl *api.Client) error { return cl.PjDismissCrystal(a.ctx, id, false) }, func() {
						a.pjDockLoad()
					})
				}
				if pjGhostBtn(c.Key("close"), p, T("common.close", "Close"), false, true).Clicked() {
					a.pjCrystalClose()
				}
				return
			}
			if pjGhostBtn(c.Key("dismiss"), p, T("crystal.dismiss", "Dismiss"), false, true).Clicked() {
				id, openSeq := d.ID, st.openSeq
				cl := a.client
				if cl != nil {
					go func() {
						err := cl.PjDismissCrystal(a.ctx, id, true)
						a.update(func() {
							if err != nil {
								a.showError(pjErr(err))
								if st.id == id && st.openSeq == openSeq {
									a.pjCrystalLoad()
								}
								if a.pj().dock.open {
									a.pjDockLoad()
								}
								return
							}
							if st.id == id && st.openSeq == openSeq {
								a.pjCrystalClose()
							} else if a.pj().dock.open {
								a.pjDockLoad()
							}
						})
					}()
				}
			}
			if pjGhostBtn(c.Key("cancel"), p, T("crystal.cancelToBackpack", "Cancel (to backpack)"), false, true).Clicked() {
				id := d.ID
				cl := a.client
				go func() {
					_ = cl.PjCancelCrystal(a.ctx, id, false)
					a.update(a.pjCrystalClose)
				}()
			}
			label := T("crystal.confirm", "Crystallize")
			if st.confirming {
				label = ""
			}
			if pjPrimaryBtn(c.Key("confirm"), p, label, !ready || st.confirming, st.confirming, true).Clicked() {
				st.confirming = true
				id, name := d.ID, ""
				if st.nameDraft != nil {
					name = strings.TrimSpace(*st.nameDraft)
				}
				run(func(cl *api.Client) error { return cl.PjConfirmCrystal(a.ctx, id, name) }, func() { st.confirming = false })
			}
		})
	})
}

func (a *App) pjCrystalChecklist(c *ui.Context, p *theme.Palette, d *api.PjCrystalDetail, formal bool, run func(func(*api.Client) error, func())) {
	st := &a.pj().crystal
	T := i18n.T
	ui.Column(c).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Margin(0, 0, 3.25, 0).Children(func() {
			ui.Text(c, T("crystal.checklist", "Fixed checklist")).FontSize(textXs).FontWeight(500).LineHeight(lhXs).TextColor(p.MutedForeground)
			if !formal {
				dis := st.prefilling || len(d.Materials) == 0
				b := ui.ButtonBase(c.Key("prefill")).Height(19.5).Padding(0, 6.5).Gap(3.25).Radius(swCardRadius).AlignItems(ui.Center).
					Label(T("crystal.prefill", "AI prefill (draft only)")).Disabled(dis)
				if b.Hovered() && !dis {
					b.Background(rowHover(p))
				}
				b.Children(func() {
					if st.prefilling {
						pjSpinner(c, 11, p.MutedForeground)
					} else {
						ui.Icon(c, pjiWand2).Size(11, 11).TextColor(p.MutedForeground)
					}
					ui.Text(c, T("crystal.prefill", "AI prefill (draft only)")).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground)
				})
				if b.Clicked() {
					st.prefilling = true
					st.prefillNotice, st.prefillErr = "", false
					id := d.ID
					none := false
					var errMsg string
					// The fields stay manual on a failure, but it says why
					// (Discord: jym, AI 预填点了无效; tangcuyu, inline feedback on modal).
					run(func(cl *api.Client) error {
						filled, err := cl.PjPrefillCrystal(a.ctx, id)
						if err != nil {
							errMsg = pjPrefillMsg(err)
							return errors.New(errMsg)
						}
						none = len(filled) == 0
						return nil
					}, func() {
						st.prefilling = false
						if errMsg != "" {
							st.prefillNotice, st.prefillErr = errMsg, true
						} else if none {
							msg := T("crystal.prefillNone", "Nothing in the materials fits the empty fields.")
							st.prefillNotice, st.prefillErr = msg, false
							a.showToast(msg)
						}
					})
				}
			}
		})
		if st.prefillNotice != "" && !formal {
			bg := p.Muted.Alpha(0.45)
			bdr := p.Border.Alpha(0.7)
			fg := p.MutedForeground
			if st.prefillErr {
				bg = p.Destructive.Alpha(0.08)
				bdr = p.Destructive.Alpha(0.35)
				fg = p.Destructive
			}
			ui.Row(c.Key("prefill-notice")).AlignItems(ui.Center).Gap(4.875).Padding(4.875, 6.5).Margin(0, 0, 6.5, 0).
				Radius(radiusMd).Border(1, bdr).Background(bg).Children(func() {
				ui.Icon(c, pjiAlertTriangle).Size(11, 11).TextColor(fg).Shrink(0)
				ui.Text(c, st.prefillNotice).FontSize(11).LineHeight(1.4).TextColor(fg).Wrap().Grow(1).Shrink(1).MinWidth(0)
				if pjIconBtn(c.Key("dismiss"), p, pjiX, 10, T("common.close", "Close"), false).Clicked() {
					st.prefillNotice, st.prefillErr = "", false
				}
			})
		}
		missing, conflicted := map[string]bool{}, map[string]bool{}
		if d.Validation != nil {
			for _, f := range d.Validation.Missing {
				missing[f] = true
			}
			for _, f := range d.Validation.Conflicted {
				conflicted[f] = true
			}
		}
		ui.Column(c).Gap(6.5).Children(func() {
			for _, field := range d.ChecklistSpec {
				field := field
				entry, has := d.Checklist[field]
				ui.Column(c.Key(field)).Padding(6.5).Radius(radiusMd).Border(1, p.Border.Alpha(0.6)).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(4.875).Margin(0, 0, 3.25, 0).Children(func() {
						ui.Text(c, T("crystal.field_"+field, field)).FontSize(11).FontWeight(500).LineHeight(1.4).TextColor(p.Foreground)
						if missing[field] {
							ui.Text(c, T("crystal.fieldMissing", "missing value or source")).FontSize(10).TextColor(p.MutedForeground.Alpha(0.7))
						}
						if conflicted[field] {
							amber := ui.Hex("#b08b70")
							ui.Row(c).AlignItems(ui.Center).Gap(1.625).Children(func() {
								ui.Icon(c, pjiAlertTriangle).Size(10, 10).TextColor(amber)
								ui.Text(c, T("crystal.fieldConflict", "unresolved conflict")).FontSize(10).TextColor(amber)
							})
						}
						if !formal && has {
							ui.Spacer(c)
							lbl := T("crystal.markConflict", "Mark conflict")
							if entry.Conflict {
								lbl = T("crystal.clearConflict", "Clear conflict")
							}
							if pjTextLink(c.Key("cf"), p, lbl, 10, p.MutedForeground.Alpha(0.7), p.Foreground).Clicked() {
								id, e := d.ID, entry
								e.Conflict = !e.Conflict
								run(func(cl *api.Client) error { return cl.PjEditChecklist(a.ctx, id, field, e) }, nil)
							}
						}
					})
					if formal {
						ui.Text(c, entry.Value).FontSize(textXs).LineHeight(lhXs).TextColor(p.Foreground).Wrap()
					} else {
						v := st.drafts[field]
						ta := ui.TextAreaBase(c.Key("ta"), &v).Lines(1, 8).MinHeight(27.6).Padding(4.875).Radius(radiusMd).
							Background(p.Muted.Alpha(0.4)).FontSize(textXs).TextColor(p.Foreground).
							Placeholder(T("crystal.fieldPlaceholder", "Content (source recorded on save)")).PlaceholderColor(p.MutedForeground)
						st.drafts[field] = v
						foc := ta.Focused()
						if st.wasFocused[field] && !foc && v != entry.Value {
							st.prefillNotice, st.prefillErr = "", false
							id := d.ID
							src := entry.Sources
							if len(src) == 0 {
								src = []string{"user:manual"}
							}
							e := api.PjChecklistEntry{Value: v, Sources: src, Conflict: entry.Conflict}
							run(func(cl *api.Client) error { return cl.PjEditChecklist(a.ctx, id, field, e) }, nil)
						}
						st.wasFocused[field] = foc
					}
					if len(entry.Sources) > 0 {
						ui.Text(c, T("crystal.sources", "Sources")+": "+strings.Join(entry.Sources, ", ")).Margin(3.25, 0, 0, 0).
							Font(theme.FontMono).FontSize(10).TextColor(p.MutedForeground.Alpha(0.7)).MaxLines(1).Ellipsis("…")
					}
				})
			}
		})
	})
}

// pjPrefillMsg says why the clerk drafted nothing.
func pjPrefillMsg(err error) string {
	T := i18n.T
	switch pjErr(err) {
	case "set a type first":
		return T("crystal.prefillNeedType", "Pick a type first.")
	case "no materials to draw from", "materials have no readable text":
		return T("crystal.prefillNoText", "The materials have no text to draw from.")
	case "no model available for prefill":
		return T("crystal.prefillNoModel", "The tool model gave no answer (not set, or it timed out). Check the tool model in Settings → Models.")
	case "model gave no usable answer":
		return T("crystal.prefillBadAnswer", "The tool model's answer couldn't be read. Try again, or pick another tool model.")
	}
	return pjErr(err)
}

// pjMaterialRow is one material: what it says (a turn's message text, else
// its thread's title), opening its message on click; × removes one that is
// unrelated (Discord: jym, 形成材料无法点进去查看、无法筛选).
func (a *App) pjMaterialRow(c *ui.Context, p *theme.Palette, crystalID string, m api.PjCrystalMaterial, editable bool, run func(func(*api.Client) error, func())) {
	threadID, _ := m.Ref["threadId"].(string)
	anchorID, _ := m.Ref["anchorId"].(string)
	label := m.Preview
	if label == "" {
		if t := a.threadByID(threadID); t != nil && t.Title != "" {
			label = t.Title
		}
	}
	if label == "" {
		for _, k := range []string{"text", "anchorId", "bundleId"} {
			if v, ok := m.Ref[k]; ok && v != nil {
				label = fmt.Sprint(v)
				break
			}
		}
	}
	kind := m.Kind
	if m.Source == "auto" {
		kind += "·auto"
	}
	canOpen := threadID != "" && a.threadByID(threadID) != nil
	ui.Row(c).AlignItems(ui.Start).Gap(1.625).Children(func() {
		b := ui.ButtonBase(c.Key("open")).Grow(1).Shrink(1).MinWidth(0).AlignItems(ui.Start).Gap(4.875).
			Radius(radiusSm).Padding(1.625, 3.25).Disabled(!canOpen).Label(label)
		hot := b.Hovered() && canOpen
		if hot {
			b.Background(rowHover(p))
		}
		b.Children(func() {
			ui.Text(c, kind).Font(theme.FontMono).FontSize(10).LineHeight(1.54).TextColor(p.MutedForeground.Alpha(0.7)).Shrink(0)
			fg := p.MutedForeground
			if hot {
				fg = p.Foreground
			}
			ui.Text(c, label).FontSize(11).LineHeight(1.4).TextColor(fg).MaxLines(2).Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
		})
		if b.Clicked() {
			a.pjCrystalClose()
			a.pjOpenMessage(threadID, anchorID)
		}
		if editable {
			if pjIconBtn(c.Key("rm"), p, pjiX, 10, i18n.T("crystal.removeMaterial", "Remove material"), false).Clicked() {
				id := m.ID
				run(func(cl *api.Client) error { return cl.PjRemoveMaterial(a.ctx, crystalID, id) }, nil)
			}
		}
	})
}

// pjOpenMessage opens threadID and scrolls to anchorID once it has loaded
// (the crew panel's jump; with no anchor it only opens the thread).
func (a *App) pjOpenMessage(threadID, anchorID string) {
	if threadID == "" {
		return
	}
	if anchorID != "" {
		a.crew.jump = &cvCrewJumpReq{thread: threadID, root: anchorID, resolved: true, deadline: time.Now().Add(5 * time.Second)}
	}
	if a.current != threadID {
		a.navigate(threadID)
	}
}
