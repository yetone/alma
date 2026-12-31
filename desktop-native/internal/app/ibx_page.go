package app

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ibxColW is the widest a row's words and its card are set.
const ibxColW = 720

// ibxBarMinW is the room the bar needs to go in the window's top strip: its
// buttons and a readable title.
const ibxBarMinW = 420

// ibxPage is the open row: who it is from, what was asked, the last answer,
// and under it what it waits for.
func (a *App) ibxPage(c *ui.Context, p *theme.Palette) {
	s := &a.ibx
	a.hds.shownPane = ""
	if s.data == nil {
		if s.err == "" || s.getting {
			hdsEmpty(c, p, nil, true, i18n.T("herdr.empty.connecting", "Connecting…"), "")
			return
		}
		hdsEmpty(c, p, sbIInbox, false, s.err, "", func() {
			if mgBtn(c.Key("ibx-retry"), p, btnOpt{V: btnOutline, Sm: true, Label: i18n.T("common.retry", "Retry")}).Clicked() {
				a.ibxFetch()
			}
		})
		return
	}
	rows := a.ibxRows()
	a.ibxSettle(rows)
	if s.sel == "" {
		hdsEmpty(c, p, sbIInbox, false, i18n.T("inbox.empty", "Nothing waits for you"), "")
		return
	}
	k := a.ibxAsk()
	a.ibxBar(c, p, rows)
	a.ibxBody(c, p, k)
	a.ibxFoot(c, p, k)
}

// ibxFrom says where the open row lives.
func (a *App) ibxFrom(it *api.InboxItem) string {
	var words []string
	switch it.Source {
	case "herdr":
		words = append(words, "Herdr", leadAgentLabel(it.Agent))
	case "bot":
		words = append(words, "Personal bot")
		if bot := a.botDMFor(it.Open.ThreadID); bot != nil {
			words[0] = bot.Name
		}
	default:
		words = append(words, "Alma")
		if _, cron := ibxTitle(it); cron {
			words = append(words, i18n.T("settings.personal.kind.routine", "Routine"))
		}
	}
	if it.Lead {
		words = append(words, "Lead")
	}
	words = append(words, it.Project)
	out := words[:0]
	for _, w := range words {
		if w = strings.TrimSpace(w); w != "" && w != it.Title {
			out = append(out, w)
		}
	}
	return strings.Join(out, " · ")
}

// ibxBar is the open row's title and what can be done with it.
func (a *App) ibxBar(c *ui.Context, p *theme.Palette, rows []*api.InboxItem) {
	s := &a.ibx
	it := s.cur
	title, _ := ibxTitle(&it)
	padStart, padEnd := float32(16), float32(18)
	head := ui.Row(c.Key("ibx-bar")).Height(39).Shrink(0).AlignItems(ui.Center).Gap(6.5)
	if a.cv.barStart > 0 && sbNavInCluster() {
		// Up in the window's top strip, as a herdr chat's header is
		// (hdc_pane.go). There is no dock on this page, so the window's own
		// buttons on Windows and Linux are always at its end.
		w, _ := c.Size()
		start, end := max(a.cv.barStart, padStart), a.gwmChromeRightPadding(p.Dark)+padEnd
		if w-a.sb.fv.mainLeft-start-end >= ibxBarMinW {
			padStart, padEnd = start, end
			head.Margin(-topBarH+chromeMid-39/2, 0, 0, 0).DragWindow()
		}
	}
	head.PaddingStart(padStart).PaddingEnd(padEnd).Children(func() {
		ui.Row(c.Key("mark")).Size(17, 17).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			a.ibxMark(c, p, &it, "ibx-bar", 15)
		})
		ui.Text(c.Key("title"), title).FontSize(13).LineHeight(16.25 / 13).FontWeight(500).TextColor(p.Foreground).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
		ui.Text(c.Key("from"), a.ibxFrom(&it)).FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground).SingleLine().Ellipsis("…").MinWidth(0).Shrink(3).MarginStart(2)
		ui.Spacer(c).Grow(1)
		icon := func(key string, ic *ui.SVG, label string, off bool) ui.Element {
			return ghostIcon{w: 26, radius: 7, icon: 14, fg: p.MutedForeground, hoverFg: p.Foreground, disabled: off}.build(c.Key(key), p, ic, label).KeepFocus()
		}
		if !a.sidebarShown && len(rows) > 1 { // no list beside it to move in
			at := ibxIndex(rows, s.sel)
			if icon("prev", luChevronLeft, i18n.T("askUserQuestion.previous", "Previous"), at <= 0).Clicked() {
				a.ibxMove(-1)
			}
			if at >= 0 {
				ui.Text(c.Key("of"), itoa(at+1)+" / "+itoa(len(rows))).FontSize(textXs).LineHeight(lhXs).FontFeatures("tnum").TextColor(p.MutedForeground).NoWrap().Shrink(0)
			}
			if icon("next", luChevronRight, i18n.T("askUserQuestion.next", "Next"), at == len(rows)-1).Clicked() {
				a.ibxMove(1)
			}
		}
		if !s.elsewhere {
			if it.Later > 0 {
				if icon("back", luUndo2, i18n.T("herdr.later.backToList", "Back to list"), false).Clicked() {
					a.ibxWake([]string{it.Key})
				}
			} else {
				later := icon("later", sbIClock, i18n.T("inbox.later", "Later")+" (H)", false)
				if later.Clicked() {
					s.later = !s.later
				}
				hdsPopover(c, p, later, &s.later, &s.laterPres, hdsLaterMenuW, true, func() {
					ibxLaterItems(c, p, func(at time.Time) {
						if s.later {
							s.later = false
							a.ibxLater(it, at)
						}
					})
				})
			}
			if it.Group == ibxReview && it.Later == 0 {
				if icon("done", sbICircleCheck, i18n.T("inbox.done", "Done")+" (E)", false).Clicked() {
					a.ibxDone()
				}
			}
		}
		if mgBtn(c.Key("open"), p, btnOpt{V: btnOutline, Sm: true, Label: i18n.T("inbox.openChat", "Open chat")}).KeepFocus().Shrink(0).MarginStart(4).Clicked() {
			a.ibxOpen(it)
		}
	})
}

// ibxColumn sets fn in the page's column.
func ibxColumn(c *ui.Context, top, bottom, gap float32, fn func()) {
	ui.Row(c.Key("ibx-col")).FillWidth().Justify(ui.Center).Padding(top, 24, bottom, 24).Children(func() {
		ui.Column(c.Key("in")).Grow(1).Shrink(1).MinWidth(0).MaxWidth(ibxColW).Gap(gap).Children(fn)
	})
}

// ibxBody is what the user asked and what came of it.
func (a *App) ibxBody(c *ui.Context, p *theme.Palette, k *api.InboxAsk) {
	s := &a.ibx
	d := a.ibxDetail(&s.cur, k)
	body := ui.Scroll(c.Key("ibx-body:" + s.sel)).Grow(1).FillWidth().MinHeight(0).TrackScroll(&s.reader).Focusable().FocusRing(false)
	if s.blur { // Esc in the card's own-words box gives the keys back
		s.blur = false
		body.Focus()
	}
	body.Children(func() {
		ibxColumn(c, 14, 22, 14, func() {
			if d.d == nil {
				if d.err != "" {
					ui.Row(c.Key("err")).Gap(9.75).AlignItems(ui.Center).Children(func() {
						ui.Text(c, d.err).FontSize(textSm).LineHeight(1.5).TextColor(p.MutedForeground).Shrink(1).MinWidth(0)
						if mgBtn(c, p, btnOpt{V: btnOutline, Sm: true, Label: i18n.T("common.retry", "Retry")}).Shrink(0).Clicked() {
							d.at = -1
						}
					})
				} else if s.cur.Preview != "" { // the list has a line of it already
					ui.Text(c.Key("pre"), s.cur.Preview).FontSize(textSm).LineHeight(1.5).TextColor(p.MutedForeground)
				} else {
					ibxWaiting(c, p)
				}
				return
			}
			you, says := strings.TrimSpace(d.d.You), strings.TrimSpace(d.d.Says)
			if you != "" {
				ui.Text(c.Key("you"), you).FillWidth().FontSize(textSm).LineHeight(1.5).TextColor(p.MutedForeground).TextAlign(ui.Start).
					MaxLines(3).Ellipsis("…").Selectable()
			}
			if says != "" {
				md := a.hdcMarkdown(p)
				ui.Column(c.Key("says")).FillWidth().Selectable().Children(func() {
					markdown.View(c.Key("md"), says, &md.reply)
				})
			} else if k == nil {
				// Said outright: with nothing here the page looked broken
				// (the user: 「这个还是白屏，为啥？」).
				ui.Text(c.Key("silent"), ibxSilent(&s.cur)).FontSize(textSm).LineHeight(1.5).TextColor(p.MutedForeground)
			}
			if pr := d.d.PR; pr != nil && pr.Number > 0 {
				a.leadPRRow(c.Key("pr"), p, pr, false)
			}
		})
	})
}

// ibxSilent stands for the answer of a turn that ended without a word.
func ibxSilent(it *api.InboxItem) string {
	if it.Kind == "failed" {
		return i18n.T("inbox.about.failed", "Stopped with an error")
	}
	return i18n.T("inbox.silent", "It finished without saying anything.")
}

type ibxWaitKey struct{}

// ibxWaiting turns while the chat is read; one read at once shows none.
func ibxWaiting(c *ui.Context, p *theme.Palette) {
	ui.Row(c.Key("wait")).FillWidth().Justify(ui.Center).Padding(48, 0).Children(func() {
		ic := hdsSpin(ui.Icon(c, hdsILoader2).Size(16.25, 16.25).TextColor(p.MutedForeground))
		seen := ui.Local(ic, ibxWaitKey{}, func() bool { return false })
		v := float32(0)
		if *seen {
			v = 1
		} else {
			*seen = true
			c.Invalidate()
		}
		ic.Opacity(ic.AnimateTo(ibxWaitKey{}, v, ui.Animation{Duration: 150 * time.Millisecond, Delay: 200 * time.Millisecond, Ease: twDefault}))
	})
}

// ibxFoot is the ask of the open row, or that there is none any more.
func (a *App) ibxFoot(c *ui.Context, p *theme.Palette, k *api.InboxAsk) {
	s := &a.ibx
	if s.elsewhere {
		ibxColumn(c, 0, 18, 0, func() {
			ui.Text(c.Key("gone"), i18n.T("inbox.elsewhere", "No longer in the inbox")).FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground)
		})
		return
	}
	if k == nil {
		return
	}
	_, wh := c.Size()
	ui.Scroll(c.Key("ibx-foot")).Shrink(0).FillWidth().MaxHeight(max(wh*.6, 200)).Children(func() {
		ibxColumn(c, 2, 18, 0, func() { a.ibxCardOf(c, p, k) })
	})
}

// ibxCardOf is one ask. A click or a digit picks an answer; only Send, or
// ↩, gives it.
func (a *App) ibxCardOf(c *ui.Context, p *theme.Palette, k *api.InboxAsk) {
	s := &a.ibx
	st := a.ibxDraft(k)
	busy := st.busy != 0
	s.typing = false
	ui.Column(c.Key("ask:"+k.Ref+k.ID)).FillWidth().Gap(9.75).Padding(11, 11).Radius(10).Background(p.Card).Border(1, p.Border).Children(func() {
		if n := len(s.cur.Asks); n > 1 || len(k.From) > 0 {
			ui.Row(c.Key("which")).FillWidth().MinHeight(20).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Text(c.Key("path"), strings.Join(k.From, " › ")).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).
					SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
				if n > 1 {
					ibxPager(c, p, &s.ask, n, func() { s.q = 0 })
				}
			})
		}
		if k.Ask == nil {
			ui.Text(c.Key("blind"), i18n.T("inbox.blind", "This one can only be answered in its chat.")).FontSize(textSm).LineHeight(1.5).TextColor(p.MutedForeground)
			return
		}
		ask := k.Ask
		if t := strings.TrimSpace(ask.Title); t != "" {
			ui.Text(c.Key("title"), t).FontSize(13).LineHeight(1.4).FontWeight(600).TextColor(p.Foreground).TextAlign(ui.Start)
		}
		if t := strings.TrimSpace(ask.Detail); t != "" {
			ui.Text(c.Key("why"), t).FontSize(textSm).LineHeight(1.5).TextColor(p.MutedForeground).TextAlign(ui.Start).Selectable()
		}
		if t := strings.TrimRight(ask.Code, "\n "); strings.TrimSpace(t) != "" {
			ui.Scroll(c.Key("code")).MaxHeight(156).Radius(8).Border(1, lineSoft(p)).Background(p.Muted.Alpha(.55)).Children(func() {
				ui.Text(c, t).Font(theme.FontMono).FontSize(11.5).LineHeight(1.55).TextColor(p.Foreground.Alpha(.88)).Padding(7, 10).Selectable()
			})
		}
		if k.ReadOnly {
			ui.Text(c.Key("late"), i18n.T("inbox.tooLate", "That turn is over, so this can no longer be answered.")).FontSize(textSm).LineHeight(1.5).TextColor(p.MutedForeground)
		} else if len(ask.Questions) > 0 {
			s.q = min(max(s.q, 0), len(ask.Questions)-1)
			a.ibxQuestion(c.Key("q"+itoa(s.q)), p, k, st, s.q)
			if k.Expired {
				ui.Text(c.Key("late"), i18n.T("inbox.expired", "That turn is over. Your answer goes out as a new message.")).FontSize(textXs).LineHeight(1.5).TextColor(p.MutedForeground)
			}
		}
		if k.ReadOnly && ask.Source == "approval" {
			return
		}
		ui.Row(c.Key("foot")).FillWidth().Justify(ui.End).AlignItems(ui.Center).Gap(6).Children(func() {
			if ask.Source != "approval" {
				if mgBtn(c.Key("no"), p, btnOpt{V: btnGhost, Label: i18n.T("inbox.noAnswer", "Don't answer"), Spin: st.busy == ibxBusyDismiss, Disabled: busy}).KeepFocus().Clicked() {
					a.ibxDismiss(k)
				}
			}
			if k.ReadOnly {
				return
			}
			_, ok := st.answers(ask)
			label := i18n.T("inbox.send", "Send")
			if !ok && len(ask.Questions) > 1 && ibxAnswered(st, s.q) {
				ok, label = true, i18n.T("askUserQuestion.next", "Next")
			}
			v := btnPrimary
			if ask.Danger && ibxAllows(ask, st) {
				v = btnDestructive
			}
			if ibxSendBtn(c.Key("send"), p, v, label, st.busy == -1, busy || !ok) {
				a.ibxSubmit()
			}
		})
	})
}

// ibxPager is "‹ 1 / 3 ›".
func ibxPager(c *ui.Context, p *theme.Palette, at *int, n int, moved func()) {
	step := func(key string, ic *ui.SVG, label string, to int) {
		off := to < 0 || to >= n
		if (ghostIcon{w: 20, radius: 6, icon: 12, fg: p.MutedForeground, hoverFg: p.Foreground, disabled: off, noTip: true}).build(c.Key(key), p, ic, label).KeepFocus().Clicked() && !off {
			*at = to
			moved()
		}
	}
	step("prev", luChevronLeft, i18n.T("askUserQuestion.previous", "Previous"), *at-1)
	ui.Text(c.Key("of"), itoa(*at+1)+" / "+itoa(n)).FontSize(textXs).LineHeight(lhXs).FontFeatures("tnum").TextColor(p.MutedForeground).NoWrap().Shrink(0)
	step("next", luChevronRight, i18n.T("askUserQuestion.next", "Next"), *at+1)
}

// ibxQuestion is question i of an ask, its options numbered.
func (a *App) ibxQuestion(c *ui.Context, p *theme.Palette, k *api.InboxAsk, st *leadDetailSt, i int) {
	s := &a.ibx
	ask, q := k.Ask, k.Ask.Questions[i]
	ui.Column(c).FillWidth().Gap(6.5).Children(func() {
		if t := strings.TrimSpace(q.Question); t != "" || len(ask.Questions) > 1 {
			ui.Row(c.Key("head")).FillWidth().Gap(4).AlignItems(ui.Start).Children(func() {
				ui.Text(c.Key("q"), t).FontSize(13).LineHeight(1.45).FontWeight(500).TextColor(p.Foreground).TextAlign(ui.Start).Selectable().Grow(1).Shrink(1).MinWidth(0)
				if n := len(ask.Questions); n > 1 {
					ibxPager(c, p, &s.q, n, func() {})
				}
			})
		}
		own := func(n int) {
			in := leadOwnBox(c.Key("own"), p, st, ask, i, n, a.ibxSubmit)
			if s.own {
				s.own = false
				in.Focus()
			}
			s.typing = in.Focused()
		}
		for j, o := range q.Options {
			n := j + 1
			if o.Kind == "text" {
				own(n)
				continue
			}
			if ask.Source == "approval" {
				o.Label = leadOptionLabel(o)
			}
			busy := st.busy != 0
			if leadOptionRow(c.Key("o"+itoa(n)), p, o, n, q.Multi, st.picks[i][n], busy, false).KeepFocus().Clicked() && !busy {
				ibxTick(st, q, i, n)
			}
		}
		if n := ibxOwnAt(q); n > len(q.Options) {
			own(n)
		}
	})
}

// ibxOwnAt is the number of the box for the user's own words, 0 without one.
func ibxOwnAt(q api.LeadAskQuestion) int {
	for j, o := range q.Options {
		if o.Kind == "text" {
			return j + 1
		}
	}
	if q.Custom {
		return len(q.Options) + 1
	}
	return 0
}

// ibxTick picks option n of question i, or takes it back where several go.
func ibxTick(st *leadDetailSt, q api.LeadAskQuestion, i, n int) {
	if q.Multi {
		st.picks[i][n] = !st.picks[i][n]
		return
	}
	st.picks[i], st.texts[i] = map[int]bool{n: true}, ""
}

func ibxAnswered(st *leadDetailSt, i int) bool {
	for _, on := range st.picks[i] {
		if on {
			return true
		}
	}
	return strings.TrimSpace(st.texts[i]) != ""
}

// ibxAllows is whether the option picked lets the tool run.
func ibxAllows(ask *api.LeadAsk, st *leadDetailSt) bool {
	if ask.Source != "approval" || len(ask.Questions) == 0 {
		return false
	}
	for j, o := range ask.Questions[0].Options {
		if st.picks[0][j+1] && o.Kind != "deny" {
			return true
		}
	}
	return false
}

// ibxSubmit is Send and ↩: the answer goes once every question has one; else
// the next one without comes up.
func (a *App) ibxSubmit() {
	s := &a.ibx
	k := a.ibxAsk()
	if k == nil || k.Ask == nil || k.ReadOnly || s.elsewhere {
		return
	}
	st := a.ibxDraft(k)
	if st.busy != 0 {
		return
	}
	if an, ok := st.answers(k.Ask); ok {
		a.ibxSend(k, an, -1)
		return
	}
	if n := len(k.Ask.Questions); ibxAnswered(st, s.q) {
		for i := 1; i < n; i++ {
			if at := (s.q + i) % n; !ibxAnswered(st, at) {
				s.q = at
				return
			}
		}
	}
}

// ibxSendBtn is the card's one filled button, with its key on it.
func ibxSendBtn(c *ui.Context, p *theme.Palette, v btnVariant, label string, spin, off bool) bool {
	b, fg := mgBtnShell(c, p, v, false, off, label)
	b.KeepFocus().Padding(0, 6, 0, sgButtonX).Shrink(0)
	b.Children(func() {
		ui.Text(c, label).FontSize(textSm).LineHeight(lhSm).FontWeight(500).TextColor(fg)
		ui.Column(c).Height(17).MinWidth(17).Padding(0, 4).Radius(4).Background(fg.Alpha(.14)).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			if spin {
				mcIconSwap(c, "spin", luLoaderCircle, 11, fg, 0, 0, 900*time.Millisecond)
				return
			}
			ui.Text(c, "↵").FontSize(11).LineHeight(1).TextColor(fg.Alpha(.85))
		})
	})
	return b.Clicked() && !off
}
