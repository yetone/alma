package app

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// pjConsultState is ProjectCardConsultPane.
type pjConsultState struct {
	pres        presence
	loaded      bool
	seq         int
	tr          api.PjTranscript
	file        string
	q           string
	pending     string
	err         string // why the last question got no answer, shown under it
	focused     bool
	showSummary bool
	lastN       int
	clearOpen   bool
	clearPres   presence
	md          markdown.Options
	mdDark      bool
	x2gen       int // x2_codetheme.go: a base46 change rebuilds
	mdThemed    bool
}

func (a *App) pjOpenConsult() {
	st := &a.pj().card
	st.consultOpen = true
	st.consult.focused, st.consult.err = false, ""
	a.pjCardLoadOpts()
	a.pjConsultLoad()
}

func (a *App) pjConsultLoad() {
	st := &a.pj().card
	cs := &st.consult
	if a.client == nil {
		return
	}
	cs.seq++
	seq, cl, ws := cs.seq, a.client, st.ws
	go func() {
		tr, file, err := cl.PjConsult(a.ctx, ws)
		a.update(func() {
			if cs.seq != seq || err != nil {
				return
			}
			cs.tr, cs.file, cs.loaded = tr, file, true
		})
	}()
}

func pjOpts(v []pjListOpt) []api.PjOption {
	out := []api.PjOption{}
	for _, o := range v {
		out = append(out, api.PjOption{Value: o.value, Label: o.label, Hint: o.hint})
	}
	return out
}

// pjConsultAsk is buildConsultAsk.
func (a *App) pjConsultAsk(q string) map[string]any {
	st := &a.pj().card
	models, agents, skills, tools, mcp, _ := a.pjCardOptions()
	model := ""
	var cfg any
	if st.cfgEditing {
		model = st.cfgModel
		cfg = st.pjCfgDraft()
	} else if st.data != nil && st.data.Config != nil {
		model = st.data.Config.DefaultModel
	}
	resume := st.resume
	if resume == nil {
		resume = []api.PjResume{}
	}
	ask := map[string]any{
		"question": q,
		"draft": map[string]any{
			"card":      map[string]any{"brief": st.brief, "focus": st.focus, "resume": resume},
			"cardDirty": st.dirty,
			"config":    cfg,
		},
		"options": map[string]any{"models": pjOpts(models), "agents": pjOpts(agents), "skills": pjOpts(skills), "tools": pjOpts(tools), "mcpServers": pjOpts(mcp)},
	}
	if model != "" {
		ask["model"] = model
	}
	return ask
}

func (a *App) pjConsultSend(raw string) {
	st := &a.pj().card
	cs := &st.consult
	q := strings.TrimSpace(raw)
	if q == "" || cs.pending != "" || a.client == nil {
		return
	}
	cs.q, cs.pending, cs.err = "", q, ""
	cl, ws, ask := a.client, st.ws, a.pjConsultAsk(q)
	go func() {
		tr, err := cl.PjAskConsult(a.ctx, ws, ask)
		a.update(func() {
			cs.pending, cs.focused = "", false
			if err != nil {
				// In the pane, under the question: a toast was gone before
				// anyone read it, and the question just sat there unanswered
				// (Discord: 周一凡).
				cs.err = pjErr(err)
				cs.q = q
				a.pjConsultLoad()
				return
			}
			cs.tr = tr
		})
	}()
}

func (a *App) pjConsultDraft() {
	st := &a.pj().card
	cs := &st.consult
	if st.drafting || cs.pending != "" || a.client == nil {
		return
	}
	st.drafting = true
	cl, ws, hint := a.client, st.ws, strings.TrimSpace(cs.q)
	go func() {
		err := cl.PjDraftProjectCard(a.ctx, ws, hint, true)
		a.update(func() {
			st.drafting = false
			if err != nil {
				a.showError(pjErr(err))
				return
			}
			cs.q = ""
			a.showSuccess(i18n.T("projectCard.drafted", "Draft ready — review the pending proposal on the card"), "")
			a.pjCardLoad(false)
		})
	}()
}

func (a *App) pjConsultTheme(p *theme.Palette) *markdown.Options {
	cs := &a.pj().card.consult
	codeFont := a.uiCodeFont()
	ext := a.chatMarkdownExtensions()
	if !cs.mdThemed || cs.mdDark != p.Dark || cs.x2gen != a.x2ThemeGen(p) || cs.md.Theme == nil || cs.md.Theme.CodeFont != codeFont || cs.md.Extensions != ext {
		cs.mdThemed, cs.mdDark = true, p.Dark
		cs.x2gen = a.x2ThemeGen(p)
		fg := p.Foreground.Alpha(0.9)
		cs.md.Theme = &markdown.Theme{
			FontSize: 10.5625, CodeFont: codeFont, LineHeight: 1.625, Text: fg, Muted: p.MutedForeground,
			Link: p.Primary, Strong: fg, StrongWeight: 600, BlockSpacing: 0.75, ItemSpacing: 0.25,
		}
		fb1StreamdownMd(cs.md.Theme, p) // fb1_markdown.go
		cs.md.Extensions = ext
		muted := p.MutedForeground
		cs.md.Math = func(c *ui.Context, tex string) { msgMathBlock(c, tex, 10.5625, fg, muted, codeFont) }
		cs.md.InlineMath = msgInlineMath(fg)
	}
	return &cs.md
}

func (a *App) pjUserBubble(c *ui.Context, p *theme.Palette, key, text string) {
	ui.Row(c.Key(key)).Justify(ui.End).Children(func() {
		ui.Text(c, text).MaxWidth(305).Padding(4.875, 9.75).Radius(radiusXl * 0.75).Background(p.Muted).
			FontSize(10.5625).LineHeight(1.625).TextColor(p.Foreground).Wrap()
	})
}

func (a *App) pjConsultPane(c *ui.Context, p *theme.Palette, ws *api.Workspace) {
	st := &a.pj().card
	cs := &st.consult
	T := i18n.T
	msgs := cs.tr.Messages
	ui.Column(c.Key("consult")).Width(325).Shrink(0).MinHeight(0).BorderWidth(0, 0, 0, 1).BorderColor(p.Border.Alpha(0.6)).Children(func() {
		// Header.
		ui.Row(c).Shrink(0).Padding(13, 13, 6.5, 13).Gap(6.5).AlignItems(ui.Start).Children(func() {
			ui.Icon(c, pjiMessagesSquare).Size(12.2, 12.2).Shrink(0).TextColor(p.MutedForeground).Margin(1.6, 0, 0, 0)
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(1.625).Children(func() {
				ui.Text(c, T("projectCard.consult.paneTitle", "Consultant")).FontSize(textSm).FontWeight(500).LineHeight(lhSm).TextColor(p.Foreground)
				ui.Text(c, T("projectCard.consult.paneSubtitle", "")).FontSize(8.9375).LineHeight(1.4).TextColor(p.MutedForeground).Wrap()
			})
			if len(msgs) > 0 && pjIconBtn(c.Key("clear"), p, pjiEraser, 11.375, T("projectCard.consult.clear", "Clear conversation"), cs.pending != "").Clicked() {
				cs.clearOpen = true
			}
			if pjIconBtn(c.Key("close"), p, pjiX, 11.375, T("projectCard.consult.close", "Close consultant"), false).Clicked() {
				st.consultOpen = false
			}
		})
		// Messages.
		ui.Scroll(c.Key("msgs")).Grow(1).Shrink(1).MinHeight(0).Padding(6.5, 13).Children(func() {
			if len(msgs) == 0 && cs.pending == "" {
				ui.Column(c).Gap(9.75).Padding(6.5, 0, 0, 0).Children(func() {
					k, fb := "projectCard.consult.emptyIntro", ""
					cardEmpty := strings.TrimSpace(st.brief) == "" && strings.TrimSpace(st.focus) == "" && !fa5PjHasProposal(st) // fa5: ProjectCardDialog's !proposal
					if cardEmpty {
						k = "projectCard.consult.emptyIntroNew"
					}
					ui.Text(c, T(k, fb)).FontSize(textXs).LineHeight(1.625).TextColor(p.MutedForeground).Wrap()
					ui.Column(c).Margin(0, -6.5).Children(func() {
						for i := 1; i <= 3; i++ {
							s := T("projectCard.consult.starter"+string(rune('0'+i)), "")
							b := ui.ButtonBase(c.Key("st"+s)).Padding(4.875, 6.5).Radius(radiusMd).Justify(ui.Start).Label(s)
							if b.Hovered() {
								b.Background(p.Muted)
							}
							b.Transition(colorFade(hoverDuration)).Children(func() {
								ui.Text(c, s).Grow(1).FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground.Alpha(0.85)).TextAlign(ui.Start).Wrap()
							})
							if b.Clicked() {
								a.pjConsultSend(s)
							}
						}
					})
				})
			}
			ui.Column(c).Gap(9.75).Children(func() {
				for _, m := range msgs {
					if m.Role == "user" {
						a.pjUserBubble(c, p, "m"+m.ID, m.Content)
					} else {
						ui.Column(c.Key("m" + m.ID)).Children(func() {
							markdown.View(c, m.Content, a.pjConsultTheme(p))
						})
					}
					if sm := cs.tr.Summary; sm != nil && sm.ThroughID == m.ID {
						ui.Column(c.Key("fold")).Gap(4.875).Margin(9.75, 0).Children(func() {
							ui.Row(c).Gap(6.5).AlignItems(ui.Center).Children(func() {
								ui.Box(c).Height(1).Grow(1).Background(p.Border.Alpha(0.7))
								ui.Text(c, T("projectCard.consult.compacted", "{{count}} earlier turns folded into a summary", "count", sm.Count)).
									FontSize(8.9375).TextColor(p.MutedForeground)
								lbl := T("projectCard.consult.showSummary", "Show summary")
								if cs.showSummary {
									lbl = T("projectCard.consult.hideSummary", "Hide summary")
								}
								if pjTextLink(c.Key("tog"), p, lbl, 8.9375, p.MutedForeground, p.MutedForeground).Clicked() {
									cs.showSummary = !cs.showSummary
								}
								ui.Box(c).Height(1).Grow(1).Background(p.Border.Alpha(0.7))
							})
							if cs.showSummary {
								ui.Text(c, sm.Text).Padding(6.5, 8.125).Radius(radiusMd).Border(1, p.Border.Alpha(0.7)).BorderStyle(ui.BorderDashed).
									FontSize(textXs).LineHeight(1.625).TextColor(p.MutedForeground).Wrap()
							}
						})
					}
				}
				if cs.err != "" && cs.pending == "" {
					ui.Text(c.Key("err"), cs.err).FontSize(textXs).LineHeight(1.625).TextColor(p.Destructive).Wrap().Selectable()
				}
				if cs.pending != "" {
					a.pjUserBubble(c, p, "pending", cs.pending)
					ui.Row(c.Key("thinking")).Gap(4.875).AlignItems(ui.Center).Children(func() {
						pjSpinner(c, 9.75, p.MutedForeground)
						ui.Text(c, T("projectCard.consult.thinking", "Thinking…")).FontSize(textXs).TextColor(p.MutedForeground)
					})
				}
				end := ui.Box(c.Key("end")).Height(1)
				n := len(msgs)
				if cs.pending != "" {
					n++
				}
				if n != cs.lastN {
					cs.lastN = n
					end.ScrollIntoView()
				}
			})
		})
		// Composer.
		ui.Column(c).Shrink(0).Padding(6.5, 13, 13, 13).Children(func() {
			box := ui.Column(c.Key("composer")).Radius(radiusXl*0.75).Border(1, p.Border.Alpha(0.7)).Background(p.Background).Padding(6.5, 9.75, 4.875, 9.75)
			box.Children(func() {
				ta := ui.TextAreaBase(c.Key("q"), &cs.q).Lines(1, 5).Placeholder(T("projectCard.consult.placeholder", "Ask about the card…")).
					PlaceholderColor(p.MutedForeground).TextColor(p.Foreground).FontSize(10.5625).LineHeight(19.5 / 10.5625).
					Background(ui.Transparent).BorderWidth(0).Padding(0).Disabled(cs.pending != "" || st.drafting)
				if !cs.focused && cs.pending == "" {
					ta.Focus()
					cs.focused = true
				}
				ta.OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyEnter && k.Mods&ui.Shift == 0 {
						a.pjConsultSend(cs.q)
						return true
					}
					return false
				})
				ui.Row(c).Margin(3.25, 0, 0, 0).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
					disabled := cs.pending != "" || st.drafting || (len(msgs) == 0 && strings.TrimSpace(cs.q) == "")
					lbl := T("projectCard.consult.draft", "Draft card")
					if st.drafting {
						lbl = T("projectCard.drafting", "Drafting…")
					}
					b := ui.ButtonBase(c.Key("draft")).Height(22.75).Padding(0, 6.5).Margin(0, 0, 0, -6.5).Gap(4.875).Radius(radiusMd).AlignItems(ui.Center).
						Label(lbl).Tooltip(T("projectCard.consult.draftTitle", "")).Disabled(disabled)
					fg := p.MutedForeground
					if b.Hovered() && !disabled {
						b.Background(rowHover(p))
						fg = p.Foreground
					}
					b.Children(func() {
						if st.drafting {
							pjSpinner(c, 10.5625, fg)
						} else {
							ui.Icon(c, pjiWand2).Size(10.5625, 10.5625).TextColor(fg)
						}
						ui.Text(c, lbl).FontSize(textXs).FontWeight(500).TextColor(fg)
					})
					if b.Clicked() && !disabled {
						a.pjConsultDraft()
					}
					send := pjPrimaryIconBtn(c.Key("send"), p, pjiArrowUp, 10.5625, T("projectCard.consult.send", "Send"), strings.TrimSpace(cs.q) == "" || cs.pending != "")
					if send.Clicked() {
						a.pjConsultSend(cs.q)
					}
				})
			})
			ui.Row(c).Margin(4.875, 0, 0, 0).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
				hasDraft := st.dirty || st.cfgEditing
				ui.Row(c).Gap(4.875).AlignItems(ui.Center).Children(func() {
					dot := ui.Hex("#7ba791").Alpha(0.8)
					lbl := T("projectCard.consult.seesSaved", "Sees the saved card")
					if hasDraft {
						dot, lbl = ui.Hex("#c8a986"), T("projectCard.consult.seesDraft", "Sees your unsaved draft")
					}
					ui.Box(c).Size(4.875, 4.875).Radius(2.5).Background(dot)
					ui.Text(c, lbl).FontSize(8.9375).TextColor(p.MutedForeground)
				})
				ui.Text(c, T("projectCard.consult.savedIn", "Saved in the project folder")).FontSize(8.9375).TextColor(p.MutedForeground).Tooltip(cs.file)
			})
		})
	})
}

func (a *App) pjConsultClearDialog(c *ui.Context, p *theme.Palette) {
	st := &a.pj().card
	cs := &st.consult
	T := i18n.T
	cancel := func() { cs.clearOpen = false }
	g3AlertDialog(c, p, "pj-consult-clear", &cs.clearPres, cs.clearOpen && st.open, cancel,
		T("projectCard.consult.clearConfirmTitle", "Clear this consultation?"), T("projectCard.consult.clearConfirmBody", ""), func() {
			if g3AlertButton(c.Key("cancel"), p, false, T("common.cancel", "Cancel")).Clicked() {
				cancel()
			}
			if g3AlertButton(c.Key("clear"), p, true, T("projectCard.consult.clear", "Clear conversation")).Clicked() {
				cs.clearOpen = false
				if a.client == nil {
					return
				}
				cl, ws := a.client, st.ws
				go func() {
					tr, err := cl.PjClearConsult(a.ctx, ws)
					a.update(func() {
						if err != nil {
							a.showError(pjErr(err))
							return
						}
						cs.tr, cs.err = tr, ""
						a.showSuccess(T("projectCard.consult.cleared", "Consultation cleared"), "")
					})
				}()
			}
		})
}
