package app

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// The banners above the composer: references/RecipeReadyBanner (合成配方表)
// and projects/ProjectSuggestionBanner with its ProjectSuggestionDialog.

// cvSuggDlg is ProjectSuggestionDialog's local state.
type cvSuggDlg struct {
	current                     *api.CVBannerSuggestion
	seededFor                   *api.CVBannerSuggestion
	name, brief, focus, loc, fb string
	dropped                     map[string]bool
	revising, saving            bool
}

const (
	cvRecipeFetchRetries    = 1
	cvRecipeFetchRetryDelay = 100 * time.Millisecond
)

// cvBannerFetch is both banners' thread-entry effect.
func (a *App) cvBannerFetch(id string) {
	a.cvRecipeFetch(id)
	a.cvSuggestionFetch(id)
}

func (a *App) cvRecipeFetch(id string) {
	client := a.client
	if client == nil {
		return
	}
	t := a.cvIndThread(id)
	lang := i18n.Tag()
	t.recipeSeq++
	seq := t.recipeSeq
	t.recipeLang = lang
	t.recipes = nil
	a.cvRecipeFetchAttempt(id, lang, seq, 0, client)
}

func (a *App) cvRecipeFetchAttempt(id, lang string, seq uint64, attempt int, client *api.Client) {
	go func() {
		rs, err := client.CVBannerRecipes(a.ctx, id, lang)
		a.update(func() {
			t := a.cvIndThread(id)
			if seq != t.recipeSeq || lang != i18n.Tag() || a.client != client {
				return
			}
			if err != nil {
				if attempt < cvRecipeFetchRetries {
					time.AfterFunc(cvRecipeFetchRetryDelay, func() {
						a.update(func() {
							t := a.cvIndThread(id)
							if seq != t.recipeSeq || lang != i18n.Tag() || a.client != client {
								return
							}
							a.cvRecipeFetchAttempt(id, lang, seq, attempt+1, client)
						})
					})
				}
				return
			}
			if t.recipeHidden == nil {
				t.recipeHidden = map[string]bool{}
			}
			open := make(map[string]bool, len(rs))
			filtered := make([]api.CVBannerRecipe, 0, len(rs))
			for _, r := range rs {
				open[r.ID] = true
				if !t.recipeHidden[r.ID] {
					filtered = append(filtered, r)
				}
			}
			for rid := range t.recipeHidden {
				if !open[rid] {
					delete(t.recipeHidden, rid)
				}
			}
			t.recipes = filtered
		})
	}()
}

func (a *App) cvSuggestionFetch(id string) {
	if a.client == nil {
		return
	}
	go func() {
		ss, err := a.client.CVBannerSuggestions(a.ctx)
		a.update(func() {
			if err != nil {
				return
			}
			t := a.cvIndThread(id)
			t.sugg = nil
			for i := range ss {
				if ss[i].Has(id) {
					s := ss[i]
					t.sugg = &s
					break
				}
			}
		})
	}()
}

// cvIndOnEvent applies the indicators' and banners' broadcasts.
func (a *App) cvIndOnEvent(ev api.Event) {
	switch ev.Type {
	case "todo_update":
		var d struct {
			ThreadID string          `json:"threadId"`
			Todos    []api.CVIndTodo `json:"todos"`
		}
		if json.Unmarshal(ev.Data, &d) != nil || d.ThreadID == "" {
			return
		}
		t := a.cvIndThread(d.ThreadID)
		t.rt, t.hasRT = d.Todos, true
		delete(a.cvInd().cleared, d.ThreadID)
	case "plan_update":
		var d api.CVIndPlanUpdate
		if json.Unmarshal(ev.Data, &d) != nil || d.ThreadID == "" {
			return
		}
		if d.Snapshot != nil && d.Snapshot.Exists && d.Snapshot.OwnerThreadID != d.ThreadID {
			return
		}
		t := a.cvIndThread(d.ThreadID)
		t.plan, t.planAt = d.Snapshot, nowMs()
	case "recipe_ready":
		var d struct {
			ThreadID string              `json:"threadId"`
			Recipe   *api.CVBannerRecipe `json:"recipe"`
		}
		if json.Unmarshal(ev.Data, &d) != nil || d.ThreadID == "" || d.Recipe == nil {
			return
		}
		// The broadcast has no per-client locale. Re-fetch only the recipe
		// banner so an open suggestion dialog keeps its edits.
		a.cvRecipeFetch(d.ThreadID)
	case "project_suggestion":
		var d api.CVBannerSuggestion
		if json.Unmarshal(ev.Data, &d) != nil {
			return
		}
		for _, id := range d.ThreadIDs {
			s := d
			a.cvIndThread(id).sugg = &s
		}
	}
}

// cvBanner is the shared pill: mx-auto mb-2 w-full max-w-[720px]
// rounded-xl border-border/70 bg-popover/90 px-3 py-2 shadow-sm
// backdrop-blur, gap-2.5.
func cvBanner(c *ui.Context, p *theme.Palette, key string, icon *ui.SVG, fn func()) {
	ui.Row(c.Key(key+"-wrap")).Shrink(0).Justify(ui.Center).Margin(0, 0, 6.5, 0).Children(func() {
		cvBannerPill(c, p, key, icon, 720, fn)
	})
}

// cvBannerPill is the pill itself, at most maxW wide (0: no limit), for a
// column that spaces it on its own (a herdr chat's composer, hdc_sched_send.go).
func cvBannerPill(c *ui.Context, p *theme.Palette, key string, icon *ui.SVG, maxW float32, fn func()) {
	r := ui.Row(c.Key(key)).Grow(1)
	if maxW > 0 {
		r.MaxWidth(maxW)
	}
	r.AlignItems(ui.Center).Gap(8.125).Padding(6.5, 9.75).Radius(radiusXl).
		Border(1, p.Border.Alpha(0.7)).Background(p.Popover.Alpha(0.95)).
		Shadow(0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.1)).Shadow(0, 1, 2, -1, ui.RGBA(0, 0, 0, 0.1)).Children(func() {
		ui.Icon(c, icon).Size(15, 15).TextColor(p.Primary.Alpha(0.8)).Shrink(0)
		fn()
	})
}

// cvBannerAction is the banner's small secondary button (mgBtn).
func cvBannerAction(c *ui.Context, p *theme.Palette, key, label string) bool {
	return mgBtn(c.Key(key), p, btnOpt{V: btnOutline, Sm: true, Label: label}).Shrink(0).Clicked()
}

// cvBannerClose is the size-6 X.
func cvBannerClose(c *ui.Context, p *theme.Palette, key, label string) bool {
	b := ui.ButtonBase(c.Key(key)).Shrink(0).Size(19.5, 19.5).Radius(radiusMd).Justify(ui.Center).AlignItems(ui.Center).Label(label)
	fg := p.MutedForeground
	if b.Hovered() {
		b.Background(p.Muted)
		fg = p.Foreground
	}
	b.Transition(colorFade(hoverDuration))
	b.Children(func() { ui.Icon(c, cviiX).Size(13, 13).TextColor(fg) })
	return b.Clicked()
}

// ---- RecipeReadyBanner ----

func (a *App) cvRecipeBanner(c *ui.Context, p *theme.Palette, id string, t *cvIndT) {
	if len(t.recipes) == 0 {
		return
	}
	r := &t.recipes[0]
	cvBanner(c, p, "cvb-recipe", cviiFlaskConical, func() {
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
			ui.Text(c, i18n.T("references.recipes.ready", "“{{title}}” — these materials can be extracted into a repeatable task", "title", r.Title)).
				FontSize(textXs).FontWeight(500).LineHeight(lhXs).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
			ui.Row(c).Wrap().GapX(6.5).GapY(1.625).AlignItems(ui.Center).Margin(1.625, 0, 0, 0).Children(func() {
				for i := range r.Slots {
					ui.Row(c).AlignItems(ui.Center).Gap(1.625).Children(func() {
						ui.Icon(c, cviiCheck).Size(9, 9).TextColor(p.Primary.Alpha(0.7))
						ui.Text(c, r.Slots[i].Label).FontSize(10).LineHeight(1.4).TextColor(p.MutedForeground)
					})
				}
			})
		})
		if cvBannerAction(c, p, "cvb-recipe-extract", i18n.T("references.recipes.extract", "Extract")) {
			rid, prompt := r.ID, r.ExtractPrompt
			a.draft[id] = prompt
			a.cvRecipeDrop(id, rid, "extracted")
			a.showToast(i18n.T("references.recipes.prefilled", "Extraction prompt prefilled — review and send"))
			return
		}
		if cvBannerClose(c, p, "cvb-recipe-x", i18n.T("references.recipes.dismiss", "Dismiss")) {
			a.cvRecipeDrop(id, r.ID, "dismissed")
		}
	})
}

func (a *App) cvRecipeDrop(id, rid, state string) {
	t := a.cvIndThread(id)
	t.recipeSeq++
	if t.recipeHidden == nil {
		t.recipeHidden = map[string]bool{}
	}
	t.recipeHidden[rid] = true
	next := t.recipes[:0:0]
	for _, r := range t.recipes {
		if r.ID != rid {
			next = append(next, r)
		}
	}
	t.recipes = next
	go func() { _ = a.client.CVBannerRecipeState(a.ctx, id, rid, state) }()
}

// ---- ProjectSuggestionBanner ----

func (a *App) cvSuggestionBanner(c *ui.Context, p *theme.Palette, id string, t *cvIndT) {
	s := t.sugg
	if s != nil {
		cvBanner(c, p, "cvb-sugg", cviiFolderPlus, func() {
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
				var title string
				if s.Kind == "link" {
					name := s.Draft.WorkspaceName
					if name == "" {
						name = s.Draft.Name
					}
					title = i18n.T("projectSuggestion.bannerLink", "This looks like part of a project you already have", "name", name)
				} else {
					title = i18n.T("projectSuggestion.bannerCreate", "A few of your conversations look like one ongoing effort", "count", len(s.ThreadIDs))
				}
				ui.Text(c, title).FontSize(textXs).FontWeight(500).LineHeight(lhXs).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
				ui.Text(c, s.Reason).FontSize(10).LineHeight(1.4).TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…").Margin(1.625, 0, 0, 0)
			})
			if cvBannerAction(c, p, "cvb-sugg-view", i18n.T("projectSuggestion.viewDraft", "See the draft")) {
				t.dlgOpen = true
			}
			if cvBannerClose(c, p, "cvb-sugg-x", i18n.T("projectSuggestion.notNow", "Not now")) {
				t.sugg = nil
				sid := s.ID
				go func() { _ = a.client.CVBannerSuggestionDismiss(a.ctx, sid) }()
			}
		})
	}
	if t.sugg == nil {
		t.dlgOpen = false
	}
	a.cvSuggestionDialog(c, p, t)
}

// ---- ProjectSuggestionDialog ----

func (d *cvSuggDlg) seed(s *api.CVBannerSuggestion) {
	d.current = s
	d.name, d.brief, d.focus, d.loc = s.Draft.Name, s.Draft.Brief, s.Draft.Focus, s.Draft.Location
	d.dropped = map[string]bool{}
	d.fb = ""
}

const cvSuggDlgW = 560

// cvDialog is g3Dialog at sm:max-w-[560px] max-h-[85vh] overflow-y-auto:
// header, body and footer all scroll inside the panel.
func cvDialog(c *ui.Context, p *theme.Palette, key string, pres *presence, open bool, onClose func(), fn func()) {
	if !pres.shown(open) {
		return
	}
	ww, wh := c.Size()
	ui.Overlay(c, func() {
		root := ui.Box(c.Key(key)).Absolute().Left(0).Top(0).Right(0).Bottom(0)
		if open {
			root.Modal()
		} else {
			root.PassThrough()
		}
		v := pres.progress(root, open, dialogDuration, cssEaseOut)
		if open && root.OverlayShortcut(0, ui.KeyEscape) {
			onClose()
		}
		root.Children(func() {
			back := ui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0)
			dnFrostFade(back, v, 3, ui.RGBA(0, 0, 0, 0.3)) // dn_modal.go: the panel fades, not the root
			if open && back.Clicked() {
				onClose()
			}
			w := min(float32(cvSuggDlgW), ww-26)
			bg, fg, edge := ui.Hex("#ffffff"), ui.Hex("#1e2939"), ui.Hex("#e5e7eb").Alpha(0.6)
			shadow := ui.RGBA(0, 0, 0, 0.25)
			if p.Dark {
				bg, fg, edge = ui.Hex("#262626"), ui.Hex("#f3f4f6"), ui.Hex("#404040").Alpha(0.5)
				shadow = ui.RGBA(0, 0, 0, 0.3)
			}
			panel := ui.Column(c.Key("panel"))
			h := panel.LayoutBounds().H
			panel.Absolute().Left((ww-w)/2).Top((wh-h)/2).Width(w).MaxHeight(wh*0.85).Radius(radiusXl).Border(1, edge).Background(bg).
				TextColor(fg).Shadow(n1DlgShadow(p.Dark, shadow)).TransformOrigin(0.5, 0.5).Clip()
			pres.dialogPanel(panel, open)
			panel.Children(func() {
				ui.Scroll(c.Key("scroll")).Shrink(1).MinHeight(0).Children(fn)
			})
		})
	})
}

func (a *App) cvSuggestionDialog(c *ui.Context, p *theme.Palette, t *cvIndT) {
	d := &t.dlg
	if t.sugg != nil && d.seededFor != t.sugg {
		d.seededFor = t.sugg
		d.seed(t.sugg)
	}
	if d.current == nil {
		return
	}
	cur := d.current
	isLink := cur.Kind == "link"
	kept := 0
	for i := range cur.Draft.Threads {
		if !d.dropped[cur.Draft.Threads[i].ID] {
			kept++
		}
	}
	closeDlg := func() { t.dlgOpen = false }
	muted := p.MutedForeground
	label := func(s string) ui.Element {
		return ui.Text(c, s).FontSize(textSm).FontWeight(500).LineHeight(lhSm).TextColor(p.Foreground)
	}
	// A label over its control gets index.css's 12px caption gap; an
	// inline <label> over anything else gets none (space-y skips inlines).
	section := func(fn func()) { ui.Column(c).Gap(9.75).Children(fn) }
	plain := func(fn func()) { ui.Column(c).Children(fn) }
	cvDialog(c, p, "cv-sugg-dlg", &t.dlgPres, t.dlgOpen, closeDlg, func() {
		// DialogHeader with a description.
		ui.Column(c).Padding(16.25, 16.25, 9.75, 16.25).Gap(4.875).Children(func() {
			title := i18n.T("projectSuggestion.createTitle", "Make these conversations a project?")
			if isLink {
				title = i18n.T("projectSuggestion.linkTitle", "Add this conversation to a project?")
			}
			tc, dc := ui.Hex("#364153"), ui.Hex("#6a7282")
			if p.Dark {
				tc, dc = ui.Hex("#e5e7eb"), ui.Hex("#99a1af")
			}
			ui.Text(c, title).FontSize(13).FontWeight(500).LineHeight(1).LetterSpacing(-0.325).TextColor(tc)
			reason := cur.Reason
			if reason == "" {
				reason = i18n.T("projectSuggestion.defaultReason", "These conversations keep coming back to the same thing.")
			}
			ui.Text(c, reason).FontSize(textSm).LineHeight(lhSm).TextColor(dc)
		})
		ui.Column(c).Padding(6.5, 19.5).Gap(13).Children(func() {
			if !isLink {
				section(func() {
					label(i18n.T("projectSuggestion.name", "Project name"))
					in := ui.TextInputBase(c.Key("cvsd-name"), &d.name).Height(29.25).Padding(0, 9.75)
					cvField(in, p, "")
				})
			}
			section(func() {
				label(i18n.T("projectSuggestion.understanding", "What Alma thinks this is"))
				ta := cvField(ui.TextAreaBase(c.Key("cvsd-brief"), &d.brief).Lines(1, 8).MinHeight(52).Padding(7.5, 9.75), p, "")
				if isLink {
					ta.Disabled(true) // disabled:opacity-50: Disabled fades by half
				}
			})
			if !isLink {
				section(func() {
					label(i18n.T("projectSuggestion.focus", "Where it stands"))
					cvField(ui.TextAreaBase(c.Key("cvsd-focus"), &d.focus).Lines(1, 6).MinHeight(52).Padding(7.5, 9.75), p, "")
				})
			}
			plain(func() {
				// An inline label sits in the body's 1.625 line box.
				label(i18n.T("projectSuggestion.threads", "Conversations included", "count", kept)).LineHeight(1.625)
				ui.Column(c).Gap(3.25).Children(func() {
					for i := range cur.Draft.Threads {
						th := &cur.Draft.Threads[i]
						off := d.dropped[th.ID]
						row := ui.Row(c.Key("cvsd-th-"+th.ID)).AlignItems(ui.Start).Gap(6.5).Radius(radiusMd).Padding(4.875, 8.125)
						if off {
							row.Border(1, p.Border).BorderStyle(ui.BorderDashed).Opacity(0.45)
						} else {
							row.Border(1, p.Border.Alpha(0.7))
						}
						row.Children(func() {
							ui.Icon(c, cviiMessageSquare).Size(13, 13).TextColor(muted).Shrink(0).Margin(1.625, 0, 0, 0)
							ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
								tt := ui.Text(c, th.Title).FontSize(textXs).FontWeight(500).LineHeight(lhXs).TextColor(p.Foreground).MaxLines(1).Ellipsis("…")
								if off {
									tt.Strikethrough()
								}
								ui.Text(c, th.Topic).FontSize(11).LineHeight(1.4).TextColor(muted).MaxLines(1).Ellipsis("…")
							})
							lbl := i18n.T("projectSuggestion.remove", "Not part of this")
							icon := cviiX
							if off {
								lbl, icon = i18n.T("projectSuggestion.putBack", "Put back"), cviiCheck
							}
							b := ui.ButtonBase(c.Key("x")).Size(16.25, 16.25).Margin(1.625, 0, 0, 0).Radius(3.25).Justify(ui.Center).
								AlignItems(ui.Center).Shrink(0).Label(lbl)
							fg := muted
							if b.Hovered() {
								b.Background(p.Muted)
								fg = p.Foreground
							}
							b.Transition(colorFade(hoverDuration))
							b.Children(func() { ui.Icon(c, icon).Size(12, 12).TextColor(fg) })
							if b.Clicked() {
								if off {
									delete(d.dropped, th.ID)
								} else {
									d.dropped[th.ID] = true
								}
							}
						})
					}
				})
			})
			if len(cur.Draft.Conclusions) > 0 {
				ui.Column(c).Margin(1.1, 0, 0, 0).Children(func() {
					label(i18n.T("projectSuggestion.conclusions", "Already settled"))
					ui.Column(c).Gap(1.625).Children(func() {
						for _, s := range cur.Draft.Conclusions {
							ui.Text(c, "· "+s).FontSize(textXs).LineHeight(lhXs).TextColor(muted)
						}
					})
				})
			}
			section(func() {
				label(i18n.T("projectSuggestion.location", "Save location"))
				ui.Row(c).AlignItems(ui.Center).Gap(6.5).Children(func() {
					in := ui.TextInputBase(c.Key("cvsd-loc"), &d.loc).Height(29.25).Padding(0, 9.75).Grow(1).Shrink(1).MinWidth(0)
					cvField(in, p, "") // text-xs loses to Input's md:text-sm
					if isLink {
						in.Disabled(true) // disabled:opacity-50: Disabled fades by half
					} else if g3SmallIconButton(c.Key("cvsd-choose"), p, false, cviiFolder, 12, i18n.T("projectSuggestion.choose", "Choose…"), false).Clicked() {
						a.cvSuggPickFolder(d)
					}
				})
				ui.Text(c, i18n.T("projectSuggestion.noMigration", "Only links these conversations to the project.")).Margin(-4.875, 0, 0, 0).FontSize(11).LineHeight(1.4).TextColor(muted)
			})
			ui.Column(c).Gap(4.875).Padding(9.75).Radius(8.125).Border(1, p.Border).BorderStyle(ui.BorderDashed).Children(func() {
				ui.Text(c, i18n.T("projectSuggestion.feedbackIntro", "Something off? Tell Alma in your own words and it will redraft.")).
					FontSize(textXs).LineHeight(lhXs).TextColor(muted)
				ui.Row(c).AlignItems(ui.Center).Gap(6.5).Children(func() {
					in := ui.TextInputBase(c.Key("cvsd-fb"), &d.fb).Height(29.25).Padding(0, 9.75).Grow(1).Shrink(1).MinWidth(0)
					cvField(in, p, i18n.T("projectSuggestion.feedbackPlaceholder", ""))
					if in.Submitted() {
						a.cvSuggRevise(t)
					}
					lbl := i18n.T("projectSuggestion.revise", "Redraft")
					if d.revising {
						lbl = i18n.T("projectSuggestion.revising", "Redrafting…")
					}
					dis := d.revising || strings.TrimSpace(d.fb) == ""
					b := g3SmallIconButton(c.Key("cvsd-revise"), p, false, cviiSend, 12, lbl, dis)
					if !dis && b.Clicked() { // Disabled already dims it
						a.cvSuggRevise(t)
					}
				})
				if len(cur.Draft.Revisions) > 0 {
					ui.Column(c).Gap(1.625).Padding(3.25, 0, 0, 0).Children(func() {
						for _, r := range cur.Draft.Revisions {
							ui.Text(c, "“"+r.Feedback+"”").FontSize(11).LineHeight(1.4).Italic().TextColor(muted).MaxLines(1).Ellipsis("…")
						}
					})
				}
			})
		})
		g3DialogFooter(c, func() {
			nb := ui.ButtonBase(c.Key("cvsd-notnow")).Height(26).Padding(0, 9.75).Radius(swCardRadius).AlignItems(ui.Center).
				Label(i18n.T("projectSuggestion.notNow", "Not now"))
			polDenBtn(nb, 26, false) // ui.density, size sm (cz)
			if nb.Hovered() {
				nb.Background(rowHover(p))
			}
			nb.Transition(colorFade(hoverDuration))
			nb.Children(func() {
				ui.Text(c, i18n.T("projectSuggestion.notNow", "Not now")).FontSize(textSm).FontWeight(500).LineHeight(lhSm).TextColor(g3DialogFg(p))
			})
			if nb.Clicked() && t.dlgOpen {
				sid := cur.ID
				go func() { _ = a.client.CVBannerSuggestionDismiss(a.ctx, sid) }()
				t.sugg, t.dlgOpen = nil, false
			}
			lbl := i18n.T("projectSuggestion.confirmCreate", "Create project")
			if isLink {
				lbl = i18n.T("projectSuggestion.confirmLink", "Add to project")
			}
			dis := d.saving || kept == 0 || (!isLink && strings.TrimSpace(d.name) == "")
			cb := g3SmallIconButton(c.Key("cvsd-confirm"), p, true, cviiCheck, 13, lbl, dis)
			if !dis && cb.Clicked() && t.dlgOpen {
				a.cvSuggAccept(t)
			}
		})
	})
}

func (a *App) cvSuggPickFolder(d *cvSuggDlg) {
	a.rcPickDir(func(dir string) { // rc_browse.go: the chat's computer's folders
		a.update(func() { d.loc = dir })
	}, nil)
}

func (a *App) cvSuggRevise(t *cvIndT) {
	d := &t.dlg
	text := strings.TrimSpace(d.fb)
	if text == "" || d.revising || d.current == nil {
		return
	}
	d.revising = true
	sid := d.current.ID
	go func() {
		next, err := a.client.CVBannerSuggestionRevise(a.ctx, sid, text)
		a.update(func() {
			d.revising = false
			if err != nil {
				a.showError(err.Error())
				return
			}
			d.seed(next)
		})
	}()
}

func (a *App) cvSuggAccept(t *cvIndT) {
	d := &t.dlg
	if d.saving || d.current == nil {
		return
	}
	cur := d.current
	ids := make([]string, 0, len(cur.Draft.Threads))
	for i := range cur.Draft.Threads {
		if !d.dropped[cur.Draft.Threads[i].ID] {
			ids = append(ids, cur.Draft.Threads[i].ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	d.saving = true
	name := strings.TrimSpace(d.name)
	edits := api.CVBannerSuggestionEdits{Name: name, Brief: strings.TrimSpace(d.brief), Focus: strings.TrimSpace(d.focus),
		Location: strings.TrimSpace(d.loc), ThreadIDs: ids}
	go func() {
		_, err := a.client.CVBannerSuggestionAccept(a.ctx, cur.ID, edits)
		a.update(func() {
			d.saving = false
			if err != nil {
				a.showError(err.Error())
				return
			}
			a.showSuccess(i18n.T("projectSuggestion.created", "Created “{{name}}”", "name", name), "")
			t.sugg, t.dlgOpen = nil, false
		})
	}()
}

// cvField is g3Field with Input's focus-visible ring: a dialog's
// programmatic focus shows no ring, only keyboard focus does.
func cvField(e ui.Element, p *theme.Palette, placeholder string) ui.Element {
	border := p.Input
	e.Radius(radiusMd).Placeholder(placeholder).PlaceholderColor(p.MutedForeground.Alpha(0.6)).TextColor(p.Foreground).
		FontSize(textSm).LineHeight(lhSm)
	if e.FocusVisible() {
		border = p.Ring
		e.InsetShadow(0, 0, 0, 3, p.Ring.Alpha(0.5))
	}
	bg := ui.Transparent
	if p.Dark {
		bg = p.Input.Alpha(0.3)
	}
	return e.Background(bg).Border(1, border).Transition(colorFade(hoverDuration))
}
