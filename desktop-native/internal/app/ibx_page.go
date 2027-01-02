package app

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/mdline"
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
// and at the page's foot what it waits for.
func (a *App) ibxPage(c *ui.Context, p *theme.Palette) {
	s := &a.ibx
	a.hds.shownPane = ""
	if a.ibxAll() == nil {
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
}

// ibxPR is the pull request to show under a reply, nil without one.
func (a *App) ibxPR() *api.InboxPR {
	if a.ibx.cur.Group != ibxReview {
		return nil
	}
	return a.ibx.cur.PR
}

// ibxBot is the bot a row's chat is with, nil while its computer's bots are
// not known here.
func (a *App) ibxBot(it *api.InboxItem) *api.BotProfile {
	if it.Host != "" {
		if a = a.rcRoot().rc.kids[it.Host]; a == nil {
			return nil
		}
	}
	return a.botDMFor(it.Open.ThreadID)
}

func (a *App) ibxHostName(host string) string {
	if h := a.rcHost(host); h != nil {
		return hdsHostName(h)
	}
	return host
}

// ibxFrom says where the open row lives, another computer included.
func (a *App) ibxFrom(it *api.InboxItem) string {
	var words []string
	switch it.Source {
	case "herdr":
		words = append(words, hdsPaneName(it.Open.Pane), leadAgentLabel(it.Agent))
	case "bot":
		words = append(words, "Personal bot")
		if bot := a.ibxBot(it); bot != nil {
			words[0] = bot.Name
		}
	case "board":
		words = append(words, i18n.T("board.title", "Boards"))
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
	if it.Host != "" {
		words = append(words, a.ibxHostName(it.Host))
	}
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
		switch {
		case s.elsewhere || a.ibxAway(it.Host):
		case it.Group == ibxPast:
			if it.Back && ibxWord(c, p, "back", i18n.T("inbox.putBack", "Put back in Inbox"), "U").Clicked() {
				a.ibxPutBack(it)
			}
		default:
			if it.Group == ibxReview && it.Later == 0 && it.Card == nil { // a card has it under its answers
				if ibxWord(c, p, "done", i18n.T("inbox.done", "Done"), "E").Clicked() {
					a.ibxDone()
				}
			}
			if it.Later > 0 {
				if ibxWord(c, p, "back", i18n.T("herdr.later.backToList", "Back to list"), "").Clicked() {
					a.ibxWake(a.ibxWith([]api.InboxItem{it}))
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
		if ibxWord(c, p, "open", ibxOpenWord(&it), "").Clicked() {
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
	when := ibxWhen(it)
	if it.Group == ibxPast {
		when = i18n.T("inbox.read", "Read") + " " + when
	}
	from += " · " + when
	if a.ibxAway(it.Host) {
		from += " · " + i18n.T("herdr.route.offline", "Offline")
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
	ui.Column(c.Key("ibx-read")).Grow(1).Shrink(1).FillWidth().MinHeight(0).Children(func() {
		a.ibxWords(c, p, d, k)
		scrollFades(c, p.Background, &s.reader, ibxFadeH, 1, sbSimpleFadeDur)
	})
}

// ibxFadeH is how much of the words goes out under the bar and over the card.
const ibxFadeH = 28

func (a *App) ibxWords(c *ui.Context, p *theme.Palette, d *ibxDet, k *api.InboxAsk) {
	s := &a.ibx
	body := ui.Scroll(c.Key("ibx-body:" + s.sel)).Grow(1).Shrink(1).FillWidth().MinHeight(0).TrackScroll(&s.reader).Focusable().FocusRing(false)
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
					ui.Text(c.Key("pre"), mdline.Kept(s.cur.Preview)).FontSize(textSm).LineHeight(1.5).TextColor(p.MutedForeground)
				} else if !a.ibxAway(s.cur.Host) {
					ibxWaiting(c, p)
				}
				return
			}
			you, says := strings.TrimSpace(d.d.You), strings.TrimSpace(d.d.Says)
			if you != "" && you != s.cur.Title { // a card with nothing but its title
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
			if pr := d.d.PR; pr != nil && pr.Number > 0 && a.ibxPR() == nil {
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

// ibxFoot is the ask of the open row, or that there is none any more. It
// stands at the foot of the page, however short the words over it, and its
// answers and Send are in sight without a scroll (the user: 「我管它到最下面
// 才能看到这个选择框，它应该固定到下面」).
func (a *App) ibxFoot(c *ui.Context, p *theme.Palette, k *api.InboxAsk) {
	s := &a.ibx
	if s.elsewhere {
		ibxColumn(c, 0, 18, 0, func() {
			ui.Text(c.Key("gone"), i18n.T("inbox.elsewhere", "No longer in the inbox")).FontSize(textSm).LineHeight(lhSm).TextColor(p.MutedForeground)
		})
		return
	}
	pr := a.ibxPR()
	if k == nil && pr == nil {
		return
	}
	const bottom, gap = 20, 8
	_, wh := c.Size()
	room := max(wh*.6, 200) - bottom
	ui.Column(c.Key("ibx-foot")).Shrink(0).FillWidth().Children(func() {
		ibxColumn(c, 0, bottom, gap, func() {
			if pr != nil {
				ibxPRCard(c.Key("pr"), p, pr)
				room -= ibxPRCardH + gap
			}
			if k != nil {
				a.ibxCardOf(c, p, k, room)
			}
		})
	})
}

// ibxPRCardH is how tall the line of a pull request is.
const ibxPRCardH = 44

// ibxPRCard is a pull request on one line, with what it needs at the end. The
// whole of it opens the page on GitHub.
func ibxPRCard(c *ui.Context, p *theme.Palette, pr *api.InboxPR) {
	num := "#" + itoa(pr.Number)
	b := ui.ButtonBase(c).FillWidth().Padding(11, ibxCardPad+ibxCardIn).Radius(12).Background(p.Card).Border(1, p.Border).
		Gap(8).AlignItems(ui.Center).Label(num + " " + pr.Title).KeepFocus()
	if b.Hovered() {
		b.Background(p.Foreground.Alpha(.035))
	}
	b.Transition(colorFade(rowDuration))
	mgPress(b, .99, b.Pressed())
	need := p.MutedForeground
	if pr.Need == "fail" || pr.Need == "conflict" {
		need = leadErrorColor(p)
	}
	b.Children(func() {
		ui.Icon(c, artGIGitPullRequest).Size(14, 14).Shrink(0).TextColor(p.MutedForeground)
		ui.Row(c.Key("name")).Grow(1).Shrink(1).MinWidth(0).Gap(6).AlignItems(ui.Baseline).Children(func() {
			ui.Text(c.Key("n"), num).FontSize(textSm).LineHeight(lhSm).FontFeatures("tnum").TextColor(p.MutedForeground).Shrink(0).NoWrap()
			ui.Text(c.Key("t"), pr.Title).FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		})
		ui.Text(c.Key("need"), ibxPRNeed(pr)).FontSize(textSm).LineHeight(lhSm).TextColor(need).Shrink(0).NoWrap()
		ui.Icon(c, artGIExternalLink).Size(12, 12).Shrink(0).TextColor(p.MutedForeground.Alpha(.6))
	})
	if b.Clicked() {
		openExternalWeb(pr.URL)
	}
}

// ibxAboutH is the least that shows of what an ask is about, ibxAboutMax the
// most, while there is more of it.
const (
	ibxAboutH   = 48
	ibxAboutMax = 240
)

type ibxPartKey struct{}

type ibxPartSt struct {
	scroll ui.ScrollState
	h      float32 // all of it, as last laid out
}

// ibxPart is a part of the card that scrolls by itself once the card has no
// room for the whole of it, down to least.
func ibxPart(c *ui.Context, p *theme.Palette, least float32, fn func()) ui.Element {
	box := ui.Column(c).FillWidth().Shrink(1)
	st := ui.Local(box, ibxPartKey{}, func() ibxPartSt { return ibxPartSt{} })
	return box.MinHeight(min(st.h, least)).Children(func() {
		ui.Scroll(c.Key("scroll")).FillWidth().Shrink(1).MinHeight(0).TrackScroll(&st.scroll).Children(func() {
			all := ui.Column(c.Key("all")).FillWidth().Shrink(0).Gap(8)
			if h := all.LayoutBounds().H; h != st.h {
				st.h = h
				c.Invalidate()
			}
			all.Children(fn)
		})
		scrollFades(c, p.Card, &st.scroll, ibxFadeH, 1, sbSimpleFadeDur)
	})
}

// ibxCardOf is one ask, no taller than room. A click or a digit picks an
// answer; only Send, or ↩, gives it.
func (a *App) ibxCardOf(c *ui.Context, p *theme.Palette, k *api.InboxAsk, room float32) {
	s := &a.ibx
	st := a.ibxDraft(k)
	away := a.ibxAway(k.Host)
	busy := st.busy != 0
	s.typing = false
	in := func(key string) ui.Element { return ui.Column(c.Key(key)).FillWidth().Padding(0, ibxCardIn) }
	quiet := func(key, t string) ui.Element {
		return in(key).Children(func() {
			ui.Text(c, t).FontSize(textSm).LineHeight(1.5).TextColor(p.MutedForeground).TextAlign(ui.Start).Selectable()
		})
	}
	ui.Column(c.Key("ask:"+k.Ref+k.ID)).FillWidth().MaxHeight(room).Gap(8).Padding(ibxCardIn+2, ibxCardPad, ibxCardPad, ibxCardPad).Radius(12).Background(p.Card).Border(1, p.Border).Children(func() {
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
		title, why, code := strings.TrimSpace(ask.Title), strings.TrimSpace(ask.Detail), strings.TrimRight(ask.Code, "\n ")
		if title == s.cur.Title {
			title = ""
		}
		if title != "" || why != "" || strings.TrimSpace(code) != "" {
			// It gives way before the answers do: a screen's worth of it had
			// pushed them and Send out of the card.
			ibxPart(c.Key("about"), p, ibxAboutH, func() {
				if title != "" {
					in("title").Children(func() {
						ui.Text(c, title).FontSize(14).LineHeight(1.45).FontWeight(600).TextColor(p.Foreground).TextAlign(ui.Start)
					})
				}
				if why != "" {
					quiet("why", why)
				}
				if strings.TrimSpace(code) != "" {
					in("code-in").Children(func() {
						ui.Column(c.Key("code")).FillWidth().Radius(8).Background(p.Muted.Alpha(.6)).Children(func() {
							ui.Text(c, code).Font(theme.FontMono).FontSize(11.5).LineHeight(1.6).TextColor(p.Foreground.Alpha(.88)).Padding(8, 11).Selectable()
						})
					})
				}
			}).Shrink(1000).MaxHeight(ibxAboutMax)
		}
		if k.ReadOnly {
			quiet("late", i18n.T("inbox.tooLate", "That turn is over, so this can no longer be answered."))
		} else if len(ask.Questions) > 0 {
			s.q = min(max(s.q, 0), len(ask.Questions)-1)
			ibxPart(c.Key("q-part"+itoa(s.q)), p, 0, func() {
				a.ibxQuestion(c.Key("q"+itoa(s.q)), p, k, st, s.q)
			})
			if k.Expired && !away {
				quiet("late", i18n.T("inbox.expired", "That turn is over. Your answer goes out as a new message."))
			}
		}
		if away {
			quiet("away", i18n.T("inbox.away", "{{name}} can't be reached. You can answer once it's back.", "name", a.ibxHostName(k.Host))).Padding(0, ibxCardIn, ibxCardIn-2, ibxCardIn)
			return
		}
		if k.ReadOnly && ask.Source == "approval" {
			return
		}
		ui.Row(c.Key("foot")).FillWidth().AlignItems(ui.Center).Gap(6).Padding(4, 4, 4, 0).Children(func() {
			switch ask.Source {
			case "approval":
			case ibxCardAsk:
				if mgBtn(c.Key("no"), p, btnOpt{V: btnGhost, Label: ibxDoneWord(&s.cur), Disabled: busy}).KeepFocus().MarginStart(ibxNoIn).Clicked() {
					a.ibxDone()
				}
			default:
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
			if ok && ask.Source == ibxCardAsk {
				if label = i18n.T("board.accept", "Accept"); st.texts[0] != "" {
					label = i18n.T("board.sendBack", "Send back")
				}
			}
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
			if ask.Source == ibxCardAsk {
				ph := i18n.T("inbox.sendBack", "Send back: what's still missing?")
				in.Placeholder(ph).Label(ph)
			}
			ibxAnswerFill(p, box, written || in.Focused(), box.Hovered())
			if s.own {
				s.own = false
				in.Focus()
				box.ScrollIntoView()
			}
			s.typing = in.Focused()
		}
		away := a.ibxAway(k.Host)
		writes := !away || st.texts[i] != "" // what was begun stays on show
		for j, o := range q.Options {
			n := j + 1
			if o.Kind == "text" {
				if writes {
					own(n)
				}
				continue
			}
			o.Label = ibxOptionLabel(ask.Source, o)
			busy := st.busy != 0 || away
			b := ibxOption(c.Key("o"+itoa(n)), p, o, n, q.Multi, st.picks[i][n], busy)
			if s.see == n { // picked with its digit
				s.see = 0
				b.ScrollIntoView()
			}
			if b.Clicked() && !busy {
				ibxTick(st, q, i, n)
			}
		}
		if n := ibxOwnAt(q); n > len(q.Options) && writes {
			own(n)
		}
	})
}

// ibxOptionLabel is an answer in the user's language where Alma wrote it.
func ibxOptionLabel(source string, o api.LeadAskOption) string {
	switch source + ":" + o.Kind {
	case "legion:raise":
		return i18n.T("legion.ask.raise", "Raise the budget")
	case "legion:end":
		return i18n.T("legion.ask.end", "End here")
	case "legion:once_more":
		return i18n.T("legion.ask.onceMore", "Once more")
	case "legion:withdraw":
		return i18n.T("legion.m.withdraw", "Withdraw")
	case "run:resume":
		return i18n.T("board.runs.resume", "Resume")
	case "run:stop":
		return i18n.T("board.runs.stop", "Stop")
	}
	if source == "approval" {
		return leadOptionLabel(o)
	}
	return o.Label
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
	if k == nil || k.Ask == nil || k.ReadOnly || s.elsewhere || a.ibxAway(k.Host) {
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
