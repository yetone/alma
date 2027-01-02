package app

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/mdline"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ibxLine is a line of the sidebar's list: a part's header, or a row.
type ibxLine struct {
	sec, n int // n: how many of its rows are new to the user
	it     *api.InboxItem
	fold   sbFoldRef // sidebar_fold.go
}

func (l *ibxLine) key() any {
	if l.it == nil {
		return l.sec
	}
	return l.it.Key
}

// ibxFolds is the list for its folds, one a part.
func (a *App) ibxFolds() sbFoldList[ibxLine] {
	s := &a.ibx
	return sbFoldList[ibxLine]{
		set: &s.folds, state: &s.list, items: s.lines,
		key: (*ibxLine).key,
		name: func(l *ibxLine) string {
			if l.it == nil {
				return itoa(l.sec)
			}
			return ""
		},
		gap: func(*ibxLine) float32 { return 0 },
		ref: func(l *ibxLine) *sbFoldRef { return &l.fold },
	}
}

// ibxLines lays the list out, headers and all; empty parts have none.
func (a *App) ibxLines() (out []ibxLine) {
	s := &a.ibx
	for sec, items := range ibxLists(a.ibxAll(), s.gone, nowMs()) {
		if len(items) == 0 {
			continue
		}
		head := ibxLine{sec: sec}
		if sec != ibxSecPast {
			head.n = ibxNews(items)
		}
		out = append(out, head)
		if s.folded(sec) && !s.folds.held(itoa(sec)) {
			continue
		}
		for _, it := range items {
			out = append(out, ibxLine{sec: sec, it: it})
		}
	}
	return out
}

// ibxListRow is where key's row is in the list.
func (a *App) ibxListRow(key string) int {
	lines := a.ibx.lines
	if !a.ibx.folds.moving() {
		lines = a.ibxLines()
	}
	for i, l := range lines {
		if l.it != nil && l.it.Key == key {
			return i
		}
	}
	return 0
}

func ibxSecName(sec int) string {
	switch sec {
	case ibxSecDecide:
		return i18n.T("inbox.decide", "Needs you")
	case ibxSecReview:
		return i18n.T("inbox.review", "To read")
	case ibxSecOlder:
		return i18n.T("inbox.older", "Earlier")
	case ibxSecPast:
		return i18n.T("inbox.read", "Read")
	}
	return i18n.T("inbox.later", "Later")
}

// ibxCard is the sidebar on the inbox's side: the rows, in place of the
// chats.
func (a *App) ibxCard(c *ui.Context, p *theme.Palette, op float32) {
	card := ui.Column(c.Key("sbCard")).Absolute().Left(sidebarMargin).Top(sidebarMargin).Bottom(sidebarMargin).Width(a.sb.width).
		Background(p.Card).Border(1, p.CardEdge).Radius(n1WindowCardRadius()).
		Clip()
	sbCardShadow(card, p)
	w3Card(card)
	sbFlat(card, p, a.sb.width)
	if op < 1 {
		card.Opacity(op)
	}
	defer func() { a.f6.inSide = card.FocusWithin() }()
	card.Children(func() {
		if !a.qq2006SidebarTitleBar(c, p) {
			ui.Box(c).Height(39).Shrink(0).DragWindow()
		}
		a.qq2006ProfileCard(c, p)
		if a.sidebarShown {
			a.hdsToggle(c, p, 0)
			a.ibxList(c, p)
			a.sbFooter(c, p)
		} else {
			ui.Box(c).Grow(1)
		}
		a.sbResizeHandle(c, p)
	})
	a.ibxCtxMenu(c, p)
}

func (a *App) ibxList(c *ui.Context, p *theme.Palette) {
	s := &a.ibx
	a.ibxSettle(a.ibxRows())
	s.folds.tick(c)
	s.lines = a.ibxLines()
	if s.folds.moving() {
		s.lines = a.ibxFolds().built(func() []ibxLine {
			s.lines = a.ibxLines()
			return s.lines
		})
	}
	lines := s.lines
	if len(lines) == 0 && !s.folds.moving() {
		a.ibxNone(c, p).Grow(1).MinHeight(0)
		return
	}
	s.list.Key = func(i int) any {
		if i >= len(lines) {
			return nil
		}
		return lines[i].key()
	}
	s.list.Estimate = ibxRowH + ibxRowGap
	ui.Column(c.Key("ibx-list")).Grow(1).MinHeight(0).Padding(6.5).Children(func() {
		if len(lines) > 0 && lines[0].sec == ibxSecPast { // nothing waits: said over what was read, until that is unfolded
			ui.Box(c.Key("ibx-over")).Absolute().Left(0).Top(ibxOver).Right(0).Bottom(ibxOver).Children(func() {
				v := float32(0)
				if s.folded(ibxSecPast) {
					v = 1
				}
				none := ui.Column(c.Key("in")).Fill()
				if v = fadeValue(none, ibxNoneKey{}, v, rowDuration); v == 0 {
					return // nothing is left lying over the rows
				}
				none.Opacity(v).Children(func() { a.ibxNone(c, p).Grow(1) })
			})
		}
		more := a.ibxFolds().slide()
		list := ui.List(c, &s.list, len(lines)+more, func(i int) {
			if i >= len(lines) {
				s.folds.end(c)
				return
			}
			l := lines[i]
			l.fold.row(a, c, l.key(), func() {
				if l.it != nil {
					a.ibxRow(c, p, l.it, i+1 < len(lines) && lines[i+1].it == nil)
				} else {
					a.ibxHead(c, p, l, i == 0)
				}
			})
		}).Grow(1).TrackScroll(&s.scroll).ScrollbarStart()
		sbBarGutter(list, 6.5)
		sbScrollFades(c, p, &s.scroll, sbSimpleFadeH, 1, sbSimpleFadeDur)
	})
}

// ibxNone is the list with no rows: all of it was dealt with, which is good
// news and is said as such. What to do when the inbox can't be read is on the
// page beside it.
func (a *App) ibxNone(c *ui.Context, p *theme.Palette) ui.Element {
	return ui.Column(c.Key("ibx-none")).Padding(0, 13).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		switch {
		case a.ibx.data != nil:
			ui.Text(c, i18n.T("inbox.none", "Congrats, you're all done")).FontSize(13).LineHeight(1.5).FontWeight(500).TextColor(p.Foreground).TextAlign(ui.Center)
			ui.Text(c, i18n.T("inbox.tea", "Time for a cup of tea")).FontSize(12.5).LineHeight(1.5).TextColor(p.MutedForeground).TextAlign(ui.Center).Margin(2, 0, 0, 0)
		case a.ibx.err != "" && !a.ibx.getting:
			ui.Text(c, i18n.T("personal.today.loadFailed", "Couldn't load")).FontSize(13).LineHeight(1.5).TextColor(p.MutedForeground).TextAlign(ui.Center)
		}
	})
}

// ibxHead is a part's name, small and quiet over its rows, on the line their
// marks start on. Its arrow comes after it, under the pointer or while the
// part is shut; Mark all read at its end, for what is only to be read.
func (a *App) ibxHead(c *ui.Context, p *theme.Palette, l ibxLine, first bool) {
	s := &a.ibx
	name, open := ibxSecName(l.sec), !s.folded(l.sec)
	top := float32(2)
	if first {
		top = 0
	}
	row := sbHeadRow(ui.ButtonBase(c.Key("head")).FillWidth().Label(name)).Margin(top, 0, 1, 0)
	hovered := row.Hovered()
	if w3On() {
		if hovered {
			row.Background(sbHoverFill(p))
		}
	} else {
		row.PaddingStart(ibxRowIn)
	}
	row.Transition(colorFade(rowDuration))
	fg := p.MutedForeground
	if hovered {
		fg = p.Foreground
	}
	fg = fadeColor(row, ibxRowFgKey{}, fg, rowDuration)
	acted := false
	row.Children(func() {
		if w3On() {
			sbHeadLeadBare(c, p, open)
			sbHeadName(c, p, name)
		} else {
			ui.Text(c.Key("name"), name).FontSize(mgTextLabel).LineHeight(1.4).FontWeight(500).TextColor(fg).
				Shrink(1).MinWidth(0).TextAlign(ui.Start).MaxLines(1).Ellipsis("…")
			if l.n > 0 {
				ui.Text(c.Key("n"), itoa(l.n)).FontSize(mgTextLabel).LineHeight(1.4).FontFeatures("tnum").
					TextColor(p.MutedForeground.Alpha(.6)).Shrink(0).NoWrap().MarginStart(6)
			}
			v := float32(0)
			if hovered || !open {
				v = 1
			}
			ch := sbHeadChev(c, p, open).MarginStart(3)
			ch.Opacity(ch.AnimateWith(ibxChevKey{}, v, rowDuration, twDefault))
		}
		ui.Spacer(c).Grow(1)
		if hovered && l.n > 0 && (l.sec == ibxSecReview || l.sec == ibxSecOlder) {
			if sbHeadWord(c, p, "all", i18n.T("inbox.allRead", "Mark all read"), nil, mgTextLabel).MarginEnd(ibxRowOut - sbHeadEnd - sbHeadBtnOut).Clicked() {
				acted = true
				a.ibxReadAll(l.sec)
			}
			return
		}
		if w3On() && l.n > 0 {
			sbHeadCount(c, p, l.n)
		}
	})
	if row.Clicked() && !acted {
		a.ibxFolds().ask(itoa(l.sec), !open, "", 0)
		s.open[l.sec] = 1
		if open {
			s.open[l.sec] = -1
		}
	}
}

// ibxReadAll reads one part of the replies. Work in it stays, looked at.
func (a *App) ibxReadAll(sec int) {
	var items, work []api.InboxItem
	open := false
	for _, it := range ibxLists(a.ibxAll(), a.ibx.gone, nowMs())[sec] {
		if ibxStays(it) {
			work = append(work, *it)
			continue
		}
		items = append(items, *it)
		open = open || it.Key == a.ibx.sel
	}
	a.ibxLook(work)
	if len(items) > 0 {
		a.ibxRead(items, true)
	}
	if open {
		a.ibxAdvance()
	}
}

const (
	// ibxRowH is a row's height: its title and a line of what it is about.
	ibxRowH      = 52
	ibxRowGap    = 1
	ibxSecGap    = 12 // under a part's last row
	ibxOver      = 34 // a lone part's head, which what is said over its rows leaves free
	ibxRowRadius = 8
	// ibxRowIn is from a row's edge to its words: X 16, where the first tab's
	// word and the part's name start too.
	ibxRowIn   = 9.5
	ibxRowOut  = 9.5
	ibxLineGap = 2
	ibxAboutFs = 12
	ibxMarkW   = 14
)

type (
	ibxRowFgKey struct{}
	ibxChevKey  struct{}
	ibxNoneKey  struct{}
)

// ibxRow is a row: its title over a line of what it is about, both on the
// part's edge; when, over who it is from, at the end.
func (a *App) ibxRow(c *ui.Context, p *theme.Palette, it *api.InboxItem, last bool) {
	s := &a.ibx
	active := s.sel == it.Key && !(s.elsewhere && it.Group == ibxPast)
	gap := float32(ibxRowGap)
	if last { // the air under a part shuts with it
		gap += ibxSecGap
	}
	title, _ := ibxTitle(it)
	row := ui.ButtonBase(c.Key("row")).FillWidth().Height(ibxRowH).Radius(ibxRowRadius).PaddingStart(w3Num(ibxRowIn, sbHeadIconX)).PaddingEnd(ibxRowOut).
		AlignItems(ui.Center).Label(title).KeepFocus().Margin(0, 0, gap, 0)
	switch {
	case active:
		// Flat: two lines high, a lifted card stood off the list (the user:
		// 「巨丑」).
		row.Background(ibxPickFill(p))
	case row.Hovered(), s.ctx != nil && s.ctx.key == it.Key:
		row.Background(p.Foreground.Alpha(.03))
	}
	ink, weight := p.Foreground, 500
	away := a.ibxAway(it.Host)
	if it.Seen || it.Group == ibxPast || away { // looked at already, or only to be looked at
		ink, weight = p.Foreground.Alpha(.6), 400
	}
	fg := w3SideRow(c, row, active, ink)
	if active && w3On() {
		p = w3SelPalette(p, fg)
	}
	row.Transition(colorFade(rowDuration))
	fg = fadeColor(row, ibxRowFgKey{}, fg, rowDuration)
	when := ibxWhen(it)
	if it.Later > 0 {
		when = hdsLaterWhen(time.UnixMilli(int64(it.Later)), time.UnixMilli(nowMs()))
	}
	row.Children(func() {
		ui.Column(c.Key("words")).Grow(1).Shrink(1).MinWidth(0).Gap(ibxLineGap).Children(func() {
			ui.Row(c.Key("top")).FillWidth().AlignItems(ui.Baseline).Gap(10).Children(func() {
				ui.Text(c.Key("title"), title).FontSize(mgText).LineHeight(lhSm).FontWeight(weight).TextColor(fg).
					TextAlign(ui.Start).MaxLines(1).Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
				ui.Text(c.Key("when"), when).FontSize(mgTextLabel).LineHeight(lhSm).FontFeatures("tnum").
					TextColor(p.MutedForeground.Alpha(.75)).Shrink(0).NoWrap()
			})
			ui.Row(c.Key("under")).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
				about := a.ibxAbout(it)
				if away {
					about = i18n.T("herdr.route.offline", "Offline") + " · " + about
				}
				ui.Text(c.Key("about"), about).FontSize(ibxAboutFs).LineHeight(lhSm).TextColor(p.MutedForeground).
					TextAlign(ui.Start).MaxLines(1).Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
				if ibxMarked(it) {
					a.ibxMark(c, p, it, "ibx-row", ibxMarkW)
				}
			})
		})
	})
	if row.Clicked() {
		a.ibxPick(it.Key)
	}
	if row.RightClicked() {
		b := row.Bounds()
		x, y, _ := row.PointerPosition()
		s.ctx = &ibxCtx{key: it.Key, x: b.X + x, y: b.Y + y}
	}
}

// ibxPickFill is the open row's fill, quieter than a one-line row's: it
// covers twice as much.
func ibxPickFill(p *theme.Palette) ui.Color {
	if p.Dark {
		return ui.RGBA(255, 255, 255, 0.06)
	}
	return ui.RGBA(0, 0, 0, 0.045)
}

// ibxMarked is whether a row says who it is from: Alma's own chats don't,
// the same mark down the list said nothing.
func ibxMarked(it *api.InboxItem) bool {
	_, cron := ibxTitle(it)
	return cron || it.Source != "alma"
}

// ibxCronPrefix is how the server names a scheduled task's own chat.
const ibxCronPrefix = "⏰ Cron:"

// ibxTitle is a row's title, and whether a scheduled task ran in it: the
// clock is the row's mark, not two more things before the name.
func ibxTitle(it *api.InboxItem) (title string, cron bool) {
	if rest, ok := strings.CutPrefix(it.Title, ibxCronPrefix); ok {
		if rest = strings.TrimSpace(rest); rest != "" {
			return rest, true
		}
	}
	return it.Title, false
}

// ibxAbout is a row's second line: the words it has, or what it wants, or
// where it is from.
func (a *App) ibxAbout(it *api.InboxItem) string {
	if it.Kind == "pr" && it.PR != nil { // what it needs, before a long title cuts it off
		return ibxPRNeed(it.PR) + " · #" + itoa(it.PR.Number) + " " + it.PR.Title
	}
	if t := mdline.Kept(it.Preview); t != "" { // an older server's has its marks
		return t
	}
	switch it.Kind {
	case "card":
		return i18n.T("inbox.about.card", "Waits for you to accept it")
	case "approval":
		return i18n.T("inbox.about.approval", "Asks for permission")
	case "question", "screen", "expired", "legion", "run":
		return i18n.T("inbox.about.question", "Asks you something")
	case "failed":
		return i18n.T("inbox.about.failed", "Stopped with an error")
	}
	return a.ibxFrom(it)
}

// ibxDoneWord is what putting a row away is called: a card isn't done by it.
func ibxDoneWord(it *api.InboxItem) string {
	if it.Card != nil {
		return i18n.T("inbox.keepInReview", "Keep in review")
	}
	return i18n.T("inbox.done", "Done")
}

// ibxOpenWord is where a row leads: its chat, or its card on the board.
func ibxOpenWord(it *api.InboxItem) string {
	if it.Open.CardID != "" {
		return i18n.T("inbox.openCard", "Open card")
	}
	return i18n.T("inbox.openChat", "Open chat")
}

// ibxPRNeed is what a pull request needs, in a word or two.
func ibxPRNeed(pr *api.InboxPR) string {
	switch pr.Need {
	case "fail":
		return i18n.T("inbox.pr.fail", "Checks failed")
	case "conflict":
		return i18n.T("inbox.pr.conflict", "Has conflicts")
	case "changes":
		return i18n.T("inbox.pr.changes", "Changes requested")
	case "merge":
		return i18n.T("inbox.pr.merge", "Ready to merge")
	}
	return i18n.T("inbox.pr.review", "Waits for review")
}

// ibxMark is who the row is from: Alma, the agent, or the bot's face.
func (a *App) ibxMark(c *ui.Context, p *theme.Palette, it *api.InboxItem, slot string, box float32) {
	if it.Source == "bot" {
		if bot := a.ibxBot(it); bot != nil {
			botTitleFace(c, p, bot, box+1, slot+":"+it.Key)
			return
		}
	}
	if _, cron := ibxTitle(it); cron {
		ui.Icon(c, pjiAlarmClock).Size(box-1, box-1).Shrink(0).TextColor(p.Foreground.Alpha(.45))
		return
	}
	if it.Source == "board" {
		ui.Icon(c, bdIKanban).Size(box-1, box-1).Shrink(0).TextColor(p.Foreground.Alpha(.45))
		return
	}
	agent := it.Agent
	if it.Source != "herdr" {
		agent = "alma"
	}
	leadAgentMark(c, p, agent, box)
}

// ibxCtxMenu is a row's own menu.
func (a *App) ibxCtxMenu(c *ui.Context, p *theme.Palette) {
	s := &a.ibx
	open := s.ctx != nil
	if open {
		s.ctxShown = *s.ctx
	}
	if !s.ctxPres.shown(open) {
		return
	}
	m := s.ctxShown
	it := a.ibxAny(m.key)
	if it == nil {
		s.ctx = nil
		return
	}
	row := *it
	w := float32(hdsLaterMenuW)
	ui.Overlay(c, func() {
		if open {
			back := ui.Box(c.Key("ibx-ctx-back")).Absolute().Left(0).Top(0).Right(0).Bottom(0)
			if back.Clicked() || back.RightClicked() || c.Shortcut(0, ui.KeyEscape) {
				s.ctx = nil
			}
		}
		panel := ctxMenuPanel(c, "ibx-ctx", p, w)
		x, y, dx := mrCtxPosC(c, m.x, m.y, w, panel.LayoutBounds().H)
		panel.Absolute().Left(x).Top(y)
		s.ctxPres.radix(panel, open, dx, 0, .5, .5)
		panel.Children(func() {
			if m.later {
				ibxLaterItems(c, p, func(at time.Time) {
					if open {
						s.ctx = nil
						a.ibxLater(row, at)
					}
				})
				return
			}
			item := func(key string, icon *ui.SVG, label string) bool {
				return sbMenuItem(c, p, "ibx-"+key, icon, p.Foreground, label, p.Foreground, nil).Clicked() && open
			}
			if item("open", leadIcOpen, ibxOpenWord(&row)) {
				s.ctx = nil
				a.ibxOpen(row)
			}
			if pr := row.PR; pr != nil && item("pr", artGIGitPullRequest, i18n.T("herdr.pr.open", "Open PR #{{number}}", "number", itoa(pr.Number))) {
				s.ctx = nil
				openExternalWeb(pr.URL)
			}
			if a.ibxAway(row.Host) {
				return
			}
			if row.Group == ibxReview && row.Later == 0 {
				if item("done", sbICircleCheck, ibxDoneWord(&row)) {
					s.ctx = nil
					a.ibxDoneRow(row)
				}
				if item("keep", luMailDot, i18n.T("inbox.keepUnread", "Keep unread")) {
					s.ctx = nil
					a.ibxKeep(row.Key)
				}
			}
			if row.Group == ibxPast {
				if row.Back {
					hdsPopSep(c, p)
					if item("put", luUndo2, i18n.T("inbox.putBack", "Put back in Inbox")) {
						s.ctx = nil
						a.ibxPutBack(row)
					}
				}
				return
			}
			hdsPopSep(c, p)
			if row.Later > 0 {
				if item("back", luUndo2, i18n.T("herdr.later.backToList", "Back to the list")) {
					s.ctx = nil
					a.ibxWake(a.ibxWith([]api.InboxItem{row}))
				}
			} else if item("later", sbIClock, i18n.T("inbox.later", "Later")) {
				s.ctx.later = true
			}
		})
	})
}

// ibxWhen is how long ago a row's chat said it, or for one that was read, when
// it was.
func ibxWhen(it *api.InboxItem) string {
	at := it.At
	if it.Group == ibxPast {
		at = it.ReadAt
	}
	return sbShortAgo(time.UnixMilli(int64(at)), time.UnixMilli(nowMs()))
}

// ibxLaterItems are the times a row can be put off to.
func ibxLaterItems(c *ui.Context, p *theme.Palette, pick func(time.Time)) {
	now := time.Now()
	for _, ps := range hdsLaterPresets(now) {
		when := hdsLaterWhen(ps.at, now)
		if ps.id == "tomorrow" {
			when = ps.at.Format("15:04")
		}
		if sbMenuItem(c, p, "ibx-lt-"+ps.id, nil, p.Foreground, i18n.T(ps.key, ps.en), p.Foreground, func() {
			ui.Text(c, when).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).NoWrap().MarginStart(13)
		}).Clicked() {
			pick(ps.at)
		}
	}
}
