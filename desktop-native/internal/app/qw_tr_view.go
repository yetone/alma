package app

// Gemini Desktop-inspired compact floating UI for the Clipboard Instant
// Translate popup (qw_tr.go): a sleek rounded upper card (source preview,
// top-right [⤢] expand button, scrollable translation or compact Ask input,
// clean bottom action bar with Copy / target language pill / model badge /
// circular primary action button) floating above a centered segmented
// capsule (Translate | Ask).

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// qwTrView draws the floating clipboard translate popup.
func (a *App) qwTrView(c *ui.Context) {
	main := a.qwTrMain()
	if main == nil {
		return
	}
	st := main.qwTrState()
	p := main.palette(c)
	main.uiSApply(c)
	// Keep the window backdrop clear so the upper rounded card and lower
	// floating segmented pill sit over the desktop with a clean gap.
	c.Root().Background(ui.Transparent)
	main.qwTrKeys(c, st)

	cardBg, cardBorder, cardShadow := qwTrSurface(p)

	cgKoreanRoot(ui.Column(c.Key("tr-root")).Fill().Padding(8, 12, 10, 12).AlignItems(ui.Center).Background(ui.Transparent)).Children(func() {
		card := ui.Column(c.Key("tr-card")).
			Grow(1).FillWidth().MinHeight(0).
			Radius(qwTrCardR).
			Background(cardBg).
			Border(1, cardBorder).
			Shadow(0, 10, 24, -4, cardShadow).
			Padding(11, 14, 10, 14).
			Clip()
		card.Children(func() {
			main.qwTrCardHeader(c, p, st)
			if st.mode == qwTrModeAsk {
				main.qwTrAskBody(c, p, st)
			} else {
				main.qwTrTranslateBody(c, p, st)
			}
			main.qwTrFooter(c, p, st)
		})

		ui.Box(c.Key("tr-pill-gap")).Height(qwTrPillGap).Shrink(0)
		main.qwTrModePill(c, p, st, cardBg, cardBorder, cardShadow)
	})
}

func qwTrSurface(p *theme.Palette) (bg, border, shadow ui.Color) {
	if p.Dark {
		bg = p.Background.Mix(ui.Hex("#000000"), 0.38)
		border = p.Border.Mix(ui.Hex("#ffffff"), 0.08)
		shadow = ui.RGBA(0, 0, 0, 0.52)
		return bg, border, shadow
	}
	return p.Card, p.Border, ui.RGBA(20, 22, 30, 0.14)
}

func (a *App) qwTrKeys(c *ui.Context, st *qwTr) {
	if c.Shortcut(0, ui.KeyEscape) {
		a.qwTrHandleEscape()
		return
	}
	if !c.TextFocused() && c.Shortcut(0, ui.KeyTab) {
		a.qwTrToggleMode()
	}
}

func (a *App) qwTrCardHeader(c *ui.Context, p *theme.Palette, st *qwTr) {
	T := i18n.T
	preview := qwTrPreview(st.source)
	ui.Row(c.Key("tr-header")).Shrink(0).FillWidth().AlignItems(ui.Start).Margin(0, 0, 6, 0).DragWindow().Children(func() {
		ui.Row(c.Key("tr-header-left")).Grow(1).MinWidth(0).Padding(2, 8, 0, 0).AlignItems(ui.Center).Children(func() {
			switch {
			case st.mode == qwTrModeAsk && preview != "":
				chipBg := p.Muted.Alpha(0.75)
				chipBorder := p.Border.Alpha(0.75)
				if p.Dark {
					chipBg = p.Secondary.Alpha(0.7)
				}
				ui.Row(c.Key("tr-ask-chip")).MaxWidth(366).Shrink(1).MinWidth(0).Radius(8).
					Background(chipBg).Border(1, chipBorder).Padding(3, 8).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Width(2).Height(11).Radius(1).Background(p.Primary.Alpha(0.75)).Shrink(0)
					ui.Text(c, preview).FontSize(11.5).LineHeight(1.3).TextColor(p.MutedForeground).
						MaxLines(1).Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
				})
			case preview != "":
				ui.Text(c, preview).FontSize(12).LineHeight(1.35).TextColor(p.MutedForeground).
					MaxLines(2).Ellipsis("…").FillWidth()
			default:
				title := T("clipboardTranslate.title", "Translate")
				if st.mode == qwTrModeAsk {
					title = T("clipboardTranslate.tabAsk", "Ask")
				}
				ui.Text(c, title).FontSize(12.5).LineHeight(1.35).FontWeight(500).TextColor(p.MutedForeground).MaxLines(1)
			}
		})

		hoverBg := p.Muted
		if p.Dark {
			hoverBg = p.Secondary
		}
		g := ghostIcon{w: 24, radius: 8, icon: 14, fg: p.MutedForeground, hoverFg: p.Foreground, hoverBg: hoverBg}
		if g.build(c.Key("tr-expand"), p, qwExpand, T("clipboardTranslate.expand", "Open in Alma")).Clicked() {
			a.qwTrExpand()
		}
	})
}

func (a *App) qwTrTranslateBody(c *ui.Context, p *theme.Palette, st *qwTr) {
	T := i18n.T
	if strings.TrimSpace(st.source) == "" {
		ui.Column(c.Key("tr-empty")).Grow(1).FillWidth().MinHeight(0).Justify(ui.Center).AlignItems(ui.Center).Gap(6).Padding(4, 14).Children(func() {
			ui.Icon(c, bpILanguages).Size(18, 18).TextColor(p.MutedForeground.Alpha(0.65))
			ui.Text(c, T("clipboardTranslate.empty", "Copy or OCR some text first, then press Ctrl+F11")).
				FontSize(12.5).LineHeight(1.45).TextColor(p.MutedForeground).TextAlign(ui.Center)
		})
		return
	}
	if st.loading && st.translated == "" {
		ui.Row(c.Key("tr-loading")).Grow(1).FillWidth().MinHeight(0).AlignItems(ui.Center).Gap(8).Padding(2, 2).Children(func() {
			ui.Spinner(c).FontSize(14).TextColor(p.MutedForeground)
			ui.Text(c, T("clipboardTranslate.translating", "Translating...")).
				FontSize(13.5).LineHeight(1.45).TextColor(p.MutedForeground)
		})
		return
	}
	if st.err != "" && !st.loading {
		ui.Column(c.Key("tr-error")).Grow(1).FillWidth().MinHeight(0).Justify(ui.Center).AlignItems(ui.Start).Gap(8).Padding(2, 2).Children(func() {
			ui.Text(c, st.err).FontSize(12.5).LineHeight(1.4).TextColor(p.Destructive).MaxLines(3).Ellipsis("…").FillWidth()
			rb := ui.ButtonBase(c.Key("tr-retry")).Height(26).Radius(8).Padding(0, 10).Gap(5).
				AlignItems(ui.Center).Justify(ui.Center).
				Label(T("clipboardTranslate.retry", "Retry")).Cursor(ui.CursorPointer)
			bg := p.Muted
			if rb.Hovered() {
				bg = p.Accent
			}
			rb.Background(bg).Border(1, p.Border).Transition(colorFade(hoverDuration)).Children(func() {
				ui.Icon(c, qwRotateCcw).Size(12, 12).TextColor(p.Foreground)
				ui.Text(c, T("clipboardTranslate.retry", "Retry")).FontSize(12).LineHeight(1.2).FontWeight(500).TextColor(p.Foreground).NoWrap()
			})
			if rb.Clicked() {
				a.qwTrRetry()
			}
		})
		return
	}
	ui.Scroll(c.Key("tr-body-scroll")).Grow(1).FillWidth().MinHeight(0).Children(func() {
		ui.Text(c, st.translated).
			FontSize(14.5).LineHeight(1.5).FontWeight(400).
			TextColor(p.Foreground).FillWidth().Selectable()
	})
}

func (a *App) qwTrAskBody(c *ui.Context, p *theme.Palette, st *qwTr) {
	T := i18n.T
	ui.Column(c.Key("tr-ask-body")).Grow(1).FillWidth().MinHeight(0).Justify(ui.Start).Children(func() {
		ta := ui.TextAreaBase(c.Key("tr-ask-input"), &st.askDraft).
			Lines(2, 4).
			Grow(1).FillWidth().MinHeight(56).
			Placeholder(T("clipboardTranslate.askPlaceholder", "Ask Alma about this...")).
			Label(T("clipboardTranslate.sendAsk", "Ask in Alma")).
			FontSize(14).LineHeight(1.45).
			TextColor(p.Foreground).
			Background(ui.Transparent).
			BorderWidth(0).
			Padding(4, 2, 4, 2).
			OnTextKey(func(k ui.TextKey) bool {
				if k.Composing() {
					return false
				}
				if k.Key == ui.KeyEscape && k.Mods == 0 {
					a.qwTrHandleEscape()
					return true
				}
				if k.Key == ui.KeyTab && k.Mods == 0 {
					a.qwTrToggleMode()
					return true
				}
				if k.Key == ui.KeyEnter && k.Mods == 0 {
					st.askDraft = k.Text()
					if strings.TrimSpace(st.askDraft) != "" {
						a.qwTrSubmitAsk()
					}
					return true
				}
				return false
			})
		if st.focusAsk {
			st.focusAsk = false
			ta.Focus()
		}
	})
}

func (a *App) qwTrFooter(c *ui.Context, p *theme.Palette, st *qwTr) {
	T := i18n.T
	now := c.Now()
	copied := !st.copiedUntil.IsZero() && now.Before(st.copiedUntil)
	if copied {
		c.After(st.copiedUntil.Sub(now))
	}
	canCopy := strings.TrimSpace(st.translated) != ""

	ui.Row(c.Key("tr-footer")).Shrink(0).FillWidth().Height(34).Margin(6, 0, 0, 0).AlignItems(ui.Center).Children(func() {
		// Left actions: Copy + Target language pill
		ui.Row(c.Key("tr-footer-left")).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
			copyLabel := T("clipboardTranslate.copy", "Copy")
			copyIcon := qwCopy
			copyFg := p.MutedForeground
			if copied {
				copyLabel = T("clipboardTranslate.copied", "Copied")
				copyIcon = luCheck
				copyFg = ui.Hex("#16a34a")
				if p.Dark {
					copyFg = ui.Hex("#4ade80")
				}
			}
			cb := ui.ButtonBase(c.Key("tr-copy")).Height(26).Radius(8).Padding(0, 8).Gap(5).
				AlignItems(ui.Center).Justify(ui.Center).
				Label(copyLabel).Disabled(!canCopy).Cursor(ui.CursorPointer)
			if cb.Hovered() && canCopy {
				bg := p.Muted
				if p.Dark {
					bg = p.Secondary
				}
				cb.Background(bg)
				if !copied {
					copyFg = p.Foreground
				}
			}
			cb.Transition(colorFade(hoverDuration)).Children(func() {
				ui.Icon(c, copyIcon).Size(13, 13).TextColor(copyFg)
				ui.Text(c, copyLabel).FontSize(12).LineHeight(1.2).FontWeight(500).TextColor(copyFg).NoWrap()
			})
			if cb.Clicked() && canCopy {
				a.qwTrCopyAt(now)
			}

			langLabel := qwTrTargetLabel(st.target)
			lb := ui.ButtonBase(c.Key("tr-lang")).Height(26).Radius(8).Padding(0, 8).Gap(4).
				AlignItems(ui.Center).Justify(ui.Center).
				Label(langLabel).Cursor(ui.CursorPointer)
			lbg := p.Muted.Alpha(0.65)
			if p.Dark {
				lbg = p.Secondary.Alpha(0.65)
			}
			if lb.Hovered() || st.langOpen {
				lbg = p.Accent
			}
			lb.Background(lbg).Border(1, p.Border.Alpha(0.65)).Transition(colorFade(hoverDuration)).Children(func() {
				ui.Text(c, langLabel).FontSize(12).LineHeight(1.2).FontWeight(500).TextColor(p.Foreground).NoWrap()
				ui.Icon(c, icChevDown).Size(11, 11).TextColor(p.MutedForeground)
			})
			if lb.Clicked() {
				st.suppress = time.Now().Add(350 * time.Millisecond)
				st.modelOpen = false
				st.modelQuery = ""
				st.langOpen = !st.langOpen
			}
			if st.langOpen {
				a.qwTrLangPicker(c, p, st, lb)
			}
		})

		ui.Box(c).Grow(1).MinWidth(8)

		// Right actions: interactive model selector pill + circular accent primary button
		ui.Row(c.Key("tr-footer-right")).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
			modelLabel := a.qwTrActiveModelLabel(st)
			mb := ui.ButtonBase(c.Key("tr-model")).Height(26).Radius(8).Padding(0, 8).Gap(4).
				MaxWidth(156).AlignItems(ui.Center).Justify(ui.Center).
				Label(T("clipboardTranslate.chooseModel", "Choose model")).
				Tooltip(T("clipboardTranslate.chooseModel", "Choose model")).
				Cursor(ui.CursorPointer)
			mFg := p.MutedForeground
			if mb.Hovered() || st.modelOpen {
				mbg := p.Muted
				if p.Dark {
					mbg = p.Secondary
				}
				if st.modelOpen {
					mbg = p.Accent
				}
				mb.Background(mbg)
				mFg = p.Foreground
			}
			mb.Transition(colorFade(hoverDuration)).Children(func() {
				ui.Text(c, modelLabel).
					FontSize(11.5).LineHeight(1.2).FontWeight(500).
					TextColor(mFg).
					NoWrap().Ellipsis("…").MaxWidth(124)
				ui.Icon(c, icChevDown).Size(11, 11).TextColor(mFg).Shrink(0)
			})
			if mb.Clicked() {
				st.suppress = time.Now().Add(350 * time.Millisecond)
				st.langOpen = false
				st.modelOpen = !st.modelOpen
				if st.modelOpen {
					st.modelQuery = ""
					st.focusModelSearch = true
				}
			}
			if st.modelOpen {
				a.qwTrModelPicker(c, p, st, mb)
			}

			isAsk := st.mode == qwTrModeAsk
			disabled := isAsk && strings.TrimSpace(st.askDraft) == ""
			tip := T("clipboardTranslate.tabAsk", "Ask")
			icon := piMessageSquare
			if isAsk {
				tip = T("clipboardTranslate.sendAsk", "Ask in Alma")
				icon = icArrowUp
			}
			pb := ui.ButtonBase(c.Key("tr-primary")).Size(30, 30).Radius(15).
				AlignItems(ui.Center).Justify(ui.Center).
				Label(tip).Tooltip(tip).Disabled(disabled).Cursor(ui.CursorPointer)
			pbg := p.Primary
			if pb.Hovered() && !disabled {
				pbg = p.Primary.Mix(p.Foreground, 0.1)
			}
			pb.Background(pbg).Transition(colorFade(hoverDuration)).Children(func() {
				ui.Icon(c, icon).Size(14, 14).TextColor(p.PrimaryForeground)
			})
			if pb.Clicked() && !disabled {
				if isAsk {
					a.qwTrSubmitAsk()
				} else {
					a.qwTrSetMode(qwTrModeAsk)
				}
			}
		})
	})
}

func (a *App) qwTrLangPicker(c *ui.Context, p *theme.Palette, st *qwTr, anchor ui.Element) {
	ui.Overlay(c, func() {
		panel := ui.Box(c.Key("tr-lang-pop")).Role(ui.RolePopup).
			AttachTo(anchor, ui.AnchorTopLeft, ui.AnchorBottomLeft).Margin(0, 0, 6, 0).
			Width(140).MaxHeight(188).Radius(12).Padding(4).
			Background(p.Popover).Border(1, p.Border).
			Shadow(0, 8, 20, -4, ui.RGBA(0, 0, 0, 0.25))
		panel.Children(func() {
			ui.Scroll(c.Key("tr-lang-scroll")).FillWidth().MaxHeight(180).Children(func() {
				for _, opt := range ltTargets {
					active := opt.value == st.target
					row := ui.ButtonBase(c.Key("tr-lang-"+opt.value)).FillWidth().Height(26).Radius(7).Padding(0, 8).
						AlignItems(ui.Center).Label(opt.label).Cursor(ui.CursorPointer)
					if row.Hovered() {
						row.Background(p.Muted)
					} else if active {
						row.Background(p.Sel)
					}
					row.Children(func() {
						w := 400
						if active {
							w = 500
						}
						ui.Text(c, opt.label).FontSize(12).LineHeight(1.2).FontWeight(w).
							TextColor(p.PopoverForeground).Grow(1).TextAlign(ui.Start).NoWrap()
						if active {
							ui.Icon(c, luCheck).Size(12, 12).TextColor(p.Primary).Shrink(0)
						}
					})
					if row.Clicked() {
						a.qwTrSetTarget(opt.value)
					}
				}
			})
		})
		if panel.PressedOutside() {
			st.langOpen = false
		}
	})
}

func (a *App) qwTrModelPicker(c *ui.Context, p *theme.Palette, st *qwTr, anchor ui.Element) {
	T := i18n.T
	models := a.qwTrAvailableModels(st.modelQuery)
	showSearch := len(a.models) > 5 || st.modelQuery != ""
	ui.Overlay(c, func() {
		panel := ui.Box(c.Key("tr-model-pop")).Role(ui.RolePopup).
			AttachTo(anchor, ui.AnchorTopRight, ui.AnchorBottomRight).Margin(0, 0, 6, 0).
			Width(244).MaxHeight(210).Radius(12).Padding(4).
			Background(p.Popover).Border(1, p.Border).
			Shadow(0, 8, 20, -4, ui.RGBA(0, 0, 0, 0.25))
		panel.Children(func() {
			ui.Column(c.Key("tr-model-col")).FillWidth().Gap(3).Children(func() {
				if showSearch {
					searchBg := p.Muted.Alpha(0.55)
					if p.Dark {
						searchBg = p.Secondary.Alpha(0.55)
					}
					ui.Row(c.Key("tr-model-search-box")).FillWidth().Height(26).Radius(7).Padding(0, 8).
						Background(searchBg).AlignItems(ui.Center).Children(func() {
						in := ui.TextInputBase(c.Key("tr-model-search"), &st.modelQuery).
							PlainSelection().FontSize(12).TextColor(p.PopoverForeground).
							Placeholder(T("clipboardTranslate.searchModels", "Search models...")).
							Grow(1).Height(22).
							OnTextKey(func(k ui.TextKey) bool {
								if k.Composing() {
									return false
								}
								if k.Key == ui.KeyEscape && k.Mods == 0 {
									st.modelOpen = false
									st.modelQuery = ""
									return true
								}
								return false
							})
						if st.focusModelSearch {
							st.focusModelSearch = false
							in.Focus()
						}
					})
				}

				listMaxH := float32(198)
				if showSearch {
					listMaxH = 168
				}
				ui.Scroll(c.Key("tr-model-scroll")).FillWidth().MaxHeight(listMaxH).Children(func() {
					if strings.TrimSpace(st.modelQuery) == "" {
						active := st.model == ""
						row := ui.ButtonBase(c.Key("tr-model-default")).FillWidth().Height(28).Radius(7).Padding(0, 8).
							AlignItems(ui.Center).Gap(6).
							Label(T("clipboardTranslate.defaultModel", "Default")).Cursor(ui.CursorPointer)
						if row.Hovered() {
							row.Background(p.Muted)
						} else if active {
							row.Background(p.Sel)
						}
						row.Children(func() {
							w := 400
							if active {
								w = 500
							}
							ui.Text(c, T("clipboardTranslate.defaultModel", "Default")).
								FontSize(12).LineHeight(1.2).FontWeight(w).
								TextColor(p.PopoverForeground).NoWrap()
							if st.defaultModelLabel != "" {
								ui.Text(c, st.defaultModelLabel).
									FontSize(11).LineHeight(1.2).TextColor(p.MutedForeground).
									Grow(1).TextAlign(ui.End).NoWrap().Ellipsis("…")
							} else {
								ui.Box(c).Grow(1)
							}
							if active {
								ui.Icon(c, luCheck).Size(12, 12).TextColor(p.Primary).Shrink(0)
							}
						})
						if row.Clicked() {
							a.qwTrSetModel("")
						}
					}

					for _, m := range models {
						mKey := m.Key()
						active := st.model == mKey
						name := strings.TrimSpace(m.Name)
						if name == "" {
							name = m.ID
						}
						row := ui.ButtonBase(c.Key("tr-model-"+mKey)).FillWidth().Height(30).Radius(7).Padding(0, 8).
							AlignItems(ui.Center).Gap(6).Label(name).Cursor(ui.CursorPointer)
						if row.Hovered() {
							row.Background(p.Muted)
						} else if active {
							row.Background(p.Sel)
						}
						row.Children(func() {
							w := 400
							if active {
								w = 500
							}
							ui.Text(c, name).FontSize(12).LineHeight(1.2).FontWeight(w).
								TextColor(p.PopoverForeground).Grow(1).Shrink(1).MinWidth(0).
								TextAlign(ui.Start).NoWrap().Ellipsis("…")
							if m.ProviderName != "" {
								ui.Text(c, m.ProviderName).FontSize(10.5).LineHeight(1.2).
									TextColor(p.MutedForeground).MaxWidth(76).
									NoWrap().Ellipsis("…").Shrink(0)
							}
							if active {
								ui.Icon(c, luCheck).Size(12, 12).TextColor(p.Primary).Shrink(0)
							}
						})
						if row.Clicked() {
							a.qwTrSetModel(mKey)
						}
					}
				})
			})
		})
		if panel.PressedOutside() {
			st.modelOpen = false
			st.modelQuery = ""
		}
	})
}

func (a *App) qwTrModePill(c *ui.Context, p *theme.Palette, st *qwTr, pillBg, pillBorder, pillShadow ui.Color) {
	T := i18n.T
	ui.Row(c.Key("tr-mode-pill")).Shrink(0).Height(qwTrPillH).Radius(999).Padding(3).Gap(2).
		AlignItems(ui.Center).Background(pillBg).Border(1, pillBorder).
		Shadow(0, 6, 16, -4, pillShadow).Children(func() {
		tabs := []struct {
			mode  qwTrMode
			key   string
			label string
		}{
			{qwTrModeTranslate, "tr-tab-translate", T("clipboardTranslate.tabTranslate", "Translate")},
			{qwTrModeAsk, "tr-tab-ask", T("clipboardTranslate.tabAsk", "Ask")},
		}
		for _, tab := range tabs {
			active := st.mode == tab.mode
			b := ui.ButtonBase(c.Key(tab.key)).Height(qwTrPillH - 8).Radius(999).Padding(0, 16).
				AlignItems(ui.Center).Justify(ui.Center).
				Label(tab.label).Cursor(ui.CursorPointer)
			fg := p.MutedForeground
			weight := 400
			if active {
				segBg := p.Accent
				if p.Dark {
					segBg = p.Secondary
				}
				b.Background(segBg)
				fg = p.Foreground
				weight = 600
			} else if b.Hovered() {
				fg = p.Foreground.Alpha(0.85)
			}
			b.Transition(colorFade(hoverDuration)).Children(func() {
				ui.Text(c, tab.label).FontSize(12).LineHeight(1.2).FontWeight(weight).TextColor(fg).NoWrap()
			})
			if b.Clicked() && !active {
				a.qwTrSetMode(tab.mode)
			}
		}
	})
}
