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

// ibxCup is a cup on its saucer, for when nothing waits; the phones have the
// same one.
var ibxCup = lucide(`<path d="M4.5 5h12v6.5a5 5 0 0 1-5 5h-2a5 5 0 0 1-5-5z"></path><path d="M16.5 7H18a2.5 2.5 0 0 1 0 5h-1.5"></path><path d="M3 20h15"></path>`)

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
		hdsEmpty(c, p, ibxCup, false, i18n.T("inbox.empty", "Nothing waits for you"), "")
		return
	}
	k := a.ibxAsk()
	a.ibxBar(c, p, rows)
	a.ibxBody(c, p, k)
	a.ibxFoot(c, p, k)
	if k != nil && !s.elsewhere {
		ui.Spacer(c).Grow(1) // the card stands right under a short answer
	}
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

// ibxBar is what can be done with the open row. Its title is the page's own,
// over the words; it comes up here once that one has scrolled away.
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
		t := ui.Text(c.Key("title"), title).FontSize(13).LineHeight(16.25 / 13).FontWeight(500).TextColor(p.Foreground).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
		v := float32(0)
		if s.reader.Y > ibxHeadingGone {
			v = 1
		}
		t.Opacity(fadeValue(t, ibxBarTitleKey{}, v, 150*time.Millisecond))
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
			if it.Group == ibxReview && it.Later == 0 {
				if ibxWord(c, p, "done", i18n.T("inbox.done", "Done"), "E").Clicked() {
					a.ibxDone()
				}
			}
			if it.Later > 0 {
				if ibxWord(c, p, "back", i18n.T("herdr.later.backToList", "Back to list"), "").Clicked() {
					a.ibxWake([]string{it.Key})
				}
			} else {
				later := ibxWord(c, p, "later", i18n.T("inbox.later", "Later"), "H")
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
		}
		if ibxWord(c, p, "open", i18n.T("inbox.openChat", "Open chat"), "").Clicked() {
			a.ibxOpen(it)
		}
	})
}

type ibxBarTitleKey struct{}

// ibxHeadingGone is how far the page scrolls before its title is under the
// bar.
const ibxHeadingGone = 44

// ibxWord is one of the bar's actions: a quiet word, all of one weight, with
// its key in the tip.
func ibxWord(c *ui.Context, p *theme.Palette, id, label, key string) ui.Element {
	b := ui.ButtonBase(c.Key(id)).Height(26).PaddingX(9).Radius(7).Shrink(0).AlignItems(ui.Center).Label(label).KeepFocus()
	if key != "" {
		b.Tooltip(label + " (" + key + ")")
	}
	fg := p.MutedForeground
	if b.Hovered() {
		b.Background(p.Foreground.Alpha(.05))
		fg = p.Foreground
	}
	b.Transition(colorFade(hoverDuration))
	fg = fadeColor(b, "fg", fg, hoverDuration)
	mgPress(b, .97, b.Pressed())
	b.Children(func() {
		ui.Text(c, label).FontSize(textSm).LineHeight(lhSm).FontWeight(500).TextColor(fg).NoWrap().Unselectable()
	})
	return b
}

// ibxHeading is the page's title, and under it who it is from and when.
func (a *App) ibxHeading(c *ui.Context, p *theme.Palette) {
	it := &a.ibx.cur
	title, _ := ibxTitle(it)
	from := a.ibxFrom(it)
	if when := sbShortAgo(time.UnixMilli(int64(it.At)), time.UnixMilli(nowMs())); when != "" {
		from += " · " + when
	}
	ui.Column(c.Key("heading")).FillWidth().Gap(4).Margin(0, 0, 4, 0).Children(func() {
		ui.Text(c.Key("title"), title).FontSize(17).LineHeight(1.35).FontWeight(600).TextColor(p.Foreground).
			TextAlign(ui.Start).MaxLines(2).Ellipsis("…").Selectable()
		ui.Row(c.Key("meta")).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			if ibxMarked(it) {
				a.ibxMark(c, p, it, "ibx-page", ibxMarkW)
			}
			ui.Text(c.Key("from"), from).FontSize(textSm).LineHeight(lhSm).FontFeatures("tnum").TextColor(p.MutedForeground).
				SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		})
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
	box := ui.Column(c.Key("ibx-read")).Shrink(1).FillWidth().MinHeight(0)
	if k == nil || s.elsewhere {
		box.Grow(1)
	}
	box.Children(func() {
		a.ibxWords(c, p, d, k)
		scrollFades(c, p.Background, &s.reader, ibxFadeH, 1, sbSimpleFadeDur)
	})
}

// ibxFadeH is how much of the words goes out under the bar and over the card.
const ibxFadeH = 28

func (a *App) ibxWords(c *ui.Context, p *theme.Palette, d *ibxDet, k *api.InboxAsk) {
	s := &a.ibx
	body := ui.Scroll(c.Key("ibx-body:" + s.sel)).Shrink(1).FillWidth().MinHeight(0).TrackScroll(&s.reader).Focusable().FocusRing(false)
	if k == nil || s.elsewhere {
		body.Grow(1)
	}
	if s.blur { // Esc in the card's own-words box gives the keys back
		s.blur = false
		body.Focus()
	}
	body.Children(func() {
		ibxColumn(c, 18, 22, 16, func() {
			a.ibxHeading(c, p)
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
				ibxYou(c.Key("you"), p, you)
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
				ui.Row(c.Key("pr")).FillWidth().Children(func() { a.leadPRChip(c, p, pr) })
			}
		})
	})
}

// ibxYou is what the user had asked, in the bubble it has in the chats.
func ibxYou(c *ui.Context, p *theme.Palette, you string) {
	ui.Row(c).FillWidth().Justify(ui.End).Children(func() {
		ui.Column(c.Key("bubble")).MaxWidth(ibxColW*.78).Shrink(1).MinWidth(0).Padding(7.5, 12).Radius(13).Background(p.Muted).Children(func() {
			ui.Text(c, you).FontSize(13).LineHeight(1.5).TextColor(p.Foreground.Alpha(.88)).TextAlign(ui.Start).
				MaxLines(4).Ellipsis("…").Selectable()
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
		ibxColumn(c, 0, 20, 0, func() { a.ibxCardOf(c, p, k) })
	})
}

// ibxCardOf is one ask. A click or a digit picks an answer; only Send, or
// ↩, gives it.
func (a *App) ibxCardOf(c *ui.Context, p *theme.Palette, k *api.InboxAsk) {
	s := &a.ibx
	st := a.ibxDraft(k)
	busy := st.busy != 0
	s.typing = false
	in := func(key string) ui.Element { return ui.Column(c.Key(key)).FillWidth().Padding(0, ibxCardIn) }
	quiet := func(key, t string) {
		in(key).Children(func() {
			ui.Text(c, t).FontSize(textSm).LineHeight(1.5).TextColor(p.MutedForeground).TextAlign(ui.Start).Selectable()
		})
	}
	ui.Column(c.Key("ask:"+k.Ref+k.ID)).FillWidth().Gap(8).Padding(ibxCardIn+2, ibxCardPad, ibxCardPad, ibxCardPad).Radius(12).Background(p.Card).Border(1, p.Border).Children(func() {
		if n := len(s.cur.Asks); n > 1 || len(k.From) > 0 {
			ui.Row(c.Key("which")).FillWidth().MinHeight(20).Gap(4).PaddingX(ibxCardIn).AlignItems(ui.Center).Children(func() {
				ui.Text(c.Key("path"), strings.Join(k.From, " › ")).FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground).
					SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
				if n > 1 {
					ibxPager(c, p, &s.ask, n, func() { s.q = 0 })
				}
			})
		}
		if k.Ask == nil {
			quiet("blind", i18n.T("inbox.blind", "This one can only be answered in its chat."))
			return
		}
		ask := k.Ask
		if t := strings.TrimSpace(ask.Title); t != "" {
			in("title").Children(func() {
				ui.Text(c, t).FontSize(14).LineHeight(1.45).FontWeight(600).TextColor(p.Foreground).TextAlign(ui.Start)
			})
		}
		if t := strings.TrimSpace(ask.Detail); t != "" {
			quiet("why", t)
		}
		if t := strings.TrimRight(ask.Code, "\n "); strings.TrimSpace(t) != "" {
			in("code-in").Children(func() {
				ui.Scroll(c.Key("code")).FillWidth().MaxHeight(156).Radius(8).Background(p.Muted.Alpha(.6)).Children(func() {
					ui.Text(c, t).Font(theme.FontMono).FontSize(11.5).LineHeight(1.6).TextColor(p.Foreground.Alpha(.88)).Padding(8, 11).Selectable()
				})
			})
		}
		if k.ReadOnly {
			quiet("late", i18n.T("inbox.tooLate", "That turn is over, so this can no longer be answered."))
		} else if len(ask.Questions) > 0 {
			s.q = min(max(s.q, 0), len(ask.Questions)-1)
			a.ibxQuestion(c.Key("q"+itoa(s.q)), p, k, st, s.q)
			if k.Expired {
				quiet("late", i18n.T("inbox.expired", "That turn is over. Your answer goes out as a new message."))
			}
		}
		if k.ReadOnly && ask.Source == "approval" {
			return
		}
		ui.Row(c.Key("foot")).FillWidth().AlignItems(ui.Center).Gap(6).Padding(4, 4, 4, 0).Children(func() {
			if ask.Source != "approval" {
				if mgBtn(c.Key("no"), p, btnOpt{V: btnGhost, Label: i18n.T("inbox.noAnswer", "Don't answer"), Spin: st.busy == ibxBusyDismiss, Disabled: busy}).KeepFocus().MarginStart(ibxNoIn).Clicked() {
					a.ibxDismiss(k)
				}
			}
			ui.Spacer(c).Grow(1)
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

const (
	// ibxCardPad is from the card's edge to its rows' fill, ibxCardIn from
	// there to every word in it.
	ibxCardPad = 6
	ibxCardIn  = 10
	// ibxNoIn sets a ghost button's word on the card's words.
	ibxNoIn = ibxCardIn - sgButtonX
)

// ibxOption is an answer: a flat row, filled under the pointer and while it
// is picked.
func ibxOption(c *ui.Context, p *theme.Palette, o api.LeadAskOption, n int, multi, checked, off bool) ui.Element {
	label, _ := msgQRecommended(o.Label)
	b := ui.ButtonBase(c).FillWidth().Padding(7, ibxCardIn).Radius(8).Gap(10).AlignItems(ui.Start).Label(label).KeepFocus()
	ibxAnswerFill(p, b, checked, b.Hovered() && !off)
	if off {
		b.Cursor(ui.CursorNotAllowed).Opacity(.6)
	}
	mgPress(b, .99, b.Pressed() && !off)
	b.Children(func() { leadOptionWords(c, p, o, n, multi, checked, false) })
	return b
}

func ibxAnswerFill(p *theme.Palette, b ui.Element, on, hovered bool) {
	switch {
	case on:
		b.Background(p.Foreground.Alpha(.065))
	case hovered:
		b.Background(p.Foreground.Alpha(.035))
	}
	b.Transition(colorFade(hoverDuration))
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
	ui.Column(c).FillWidth().Gap(1).Children(func() {
		if t := strings.TrimSpace(q.Question); t != "" || len(ask.Questions) > 1 {
			ui.Row(c.Key("head")).FillWidth().Gap(4).Padding(0, ibxCardIn, 7, ibxCardIn).AlignItems(ui.Start).Children(func() {
				ui.Text(c.Key("q"), t).FontSize(14).LineHeight(1.45).FontWeight(600).TextColor(p.Foreground).TextAlign(ui.Start).Selectable().Grow(1).Shrink(1).MinWidth(0)
				if n := len(ask.Questions); n > 1 {
					ibxPager(c, p, &s.q, n, func() {})
				}
			})
		}
		own := func(n int) {
			box, in, written := leadOwnRow(c.Key("own"), p, st, ask, i, n, a.ibxSubmit)
			box.Gap(10).Padding(0, ibxCardIn)
			ibxAnswerFill(p, box, written || in.Focused(), box.Hovered())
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
			if ibxOption(c.Key("o"+itoa(n)), p, o, n, q.Multi, st.picks[i][n], busy).Clicked() && !busy {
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
