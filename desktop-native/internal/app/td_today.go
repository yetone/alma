package app

import (
	"strconv"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Today: what ran for the user today, yesterday or the days before — one
// row a run (GET /api/personal/today), so the output of routines,
// dispatched jobs, routed messages and herdr follow-ups is not buried in
// Alma's own conversation. The conversation's title strip has Chat |
// Today (iOS's PersonalTabSwitch); Today takes the message list's place
// and the composer's. What needs the user comes first; the runs with
// nothing to say fold away; a row opens where its output was said.

type tdState struct {
	on     bool // Alma's conversation shows Today
	seg    int  // tdToday, tdYesterday or tdEarlier
	res    [3]*api.PersonalTodayResult
	day    [3]string    // the date res was asked for; "" asks again
	at     [3]time.Time // when it came
	busy   [3]bool
	failed [3]bool // the last ask failed and there is nothing to show
	quiet  [3]bool // the quiet runs unfolded
	scroll [3]ui.ScrollState
	seen   time.Time // the page's last frame
	jump   *tdJump
	// switchR is where Chat | Today was last frame, metaW the meta's width
	// in the title strip: the strip's meta and tools keep clear of it.
	switchR ui.Rect
	metaW   float32
}

// tdJump is a row's message being brought into the list to be scrolled to.
type tdJump struct {
	thread, msg       string
	fallbackPane      string
	fallbackRunThread string
	deadline          time.Time
}

const (
	tdToday = iota
	tdYesterday
	tdEarlier
)

const (
	tdColW    = 620 // the rows' column, about the conversation's width
	tdRefresh = time.Minute
	tdChipMax = 3 // file chips on a row before +N
)

var (
	tdEaseOut = ui.CubicBezier(.23, 1, .32, 1)
	tdAmber   = ui.Hex("#c8a986")
)

type (
	tdFgKey struct{}
)

// tdPersonal: the open conversation is Alma's own.
func (a *App) tdPersonal() bool { return a.current != "" && a.current == a.sb.pers.id }

// tdShowing: thread id's pane shows Today instead of its messages.
func (a *App) tdShowing(id string) bool {
	return a.td.on && id != "" && id == a.current && id == a.sb.pers.id
}

// tdInvalidate: personal_state_changed — a run, an approval or the main
// conversation changed. What is shown stays until the new answer comes.
func (a *App) tdInvalidate() { a.td.day = [3]string{} }

// tdWindow is the date and the number of days seg asks for: Earlier is the
// week before yesterday.
func tdWindow(seg int, now time.Time) (string, int) {
	switch seg {
	case tdYesterday:
		return now.AddDate(0, 0, -1).Format("2006-01-02"), 1
	case tdEarlier:
		return now.AddDate(0, 0, -2).Format("2006-01-02"), 7
	}
	return now.Format("2006-01-02"), 1
}

// tdFetch asks for seg's rows when they are for another day, older than
// tdRefresh, or invalidated.
func (a *App) tdFetch(c *ui.Context, seg int) {
	s := &a.td
	if a.client == nil || !a.connected || s.busy[seg] {
		return
	}
	now := time.Now()
	date, days := tdWindow(seg, now)
	if s.day[seg] == date {
		if age := now.Sub(s.at[seg]); age < tdRefresh {
			c.After(tdRefresh - age)
			return
		}
	}
	_, off := now.Zone()
	s.busy[seg] = true
	cl := a.client
	go func() {
		res, err := cl.PersonalToday(a.ctx, date, days, off/60)
		a.update(func() {
			s := &a.td
			s.busy[seg] = false
			s.day[seg], s.at[seg] = date, time.Now()
			if err != nil {
				s.failed[seg] = s.res[seg] == nil
				return
			}
			s.failed[seg] = false
			s.res[seg] = res
		})
	}()
}

// tdSwitch is Chat | Today in the title strip, in ThreadMetaSummary's
// place.
func (a *App) tdSwitch(c *ui.Context, p *theme.Palette) {
	on := 0
	if a.td.on {
		on = 1
	}
	ui.Row(c.Key("td-switch-row")).Width(cvMetaW).Justify(ui.Center).Children(func() {
		labels := []string{i18n.T("personal.today.chat", "Chat"), i18n.T("personal.today.tab", "Today")}
		i, r := tdCapsule(c, p, "td-switch", labels, on, 20)
		if i >= 0 && i != on {
			a.td.on = i == 1
		}
		a.td.switchR = r
	})
}

// tdCapsule is a capsule of choices, the picked one a raised chip
// (PersonalTabSwitch); it returns the one clicked, or -1, and where the
// capsule was last frame.
func tdCapsule(c *ui.Context, p *theme.Palette, key string, labels []string, on int, h float32) (int, ui.Rect) {
	clicked := -1
	track := p.Muted
	chip := p.Background
	if p.Dark {
		track, chip = p.Input.Alpha(.5), p.Input
	}
	capsule := ui.Row(c.Key(key)).Shrink(0).Padding(2).Gap(2).Radius(h/2 + 2).Background(track).AlignItems(ui.Center).
		Role(ui.RoleTabList)
	capsule.Children(func() {
		for i, label := range labels {
			b := ui.ButtonBase(c.Key(i)).Height(h).Padding(0, 10.5).Radius(h / 2).Justify(ui.Center).AlignItems(ui.Center).
				Label(label).Role(ui.RoleTab).Selected(i == on)
			fg := p.MutedForeground
			switch {
			case i == on:
				fg = p.Foreground
				if w3On() && p == &w3Cur.band { // on a retro title band: the page's ink on the page-coloured chip
					fg = w3Cur.src.Foreground
				}
				b.Background(chip).Shadow(0, 1, 2, 0, ui.RGBA(0, 0, 0, .1))
			case b.Hovered():
				fg = p.Foreground
			}
			fg = fadeColor(b, tdFgKey{}, fg, hoverDuration)
			b.Transition(colorFade(hoverDuration)).Children(func() {
				ui.Text(c, label).FontSize(11.375).FontWeight(500).LineHeight(1.3).TextColor(fg).NoWrap()
			})
			if b.Clicked() {
				clicked = i
			}
		}
	})
	return clicked, capsule.Bounds()
}

// tdPage is Today in the pane: the day switch, then the rows.
func (a *App) tdPage(c *ui.Context, p *theme.Palette) {
	s := &a.td
	now := time.Now()
	if now.Sub(s.seen) > time.Second { // shown again: read it again
		s.day[s.seg] = ""
	}
	s.seen = now
	a.tdFetch(c, s.seg)
	seg := s.seg
	ui.Column(c.Key("td-page")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).Shrink(0).FillWidth().Justify(ui.Center).Padding(3.25, 0, 9.75, 0).Children(func() {
			labels := []string{
				i18n.T("personal.today.today", "Today"),
				i18n.T("personal.today.yesterday", "Yesterday"),
				i18n.T("personal.today.earlier", "Earlier"),
			}
			if i, _ := tdCapsule(c, p, "td-days", labels, seg, 22); i >= 0 && i != seg {
				s.seg = i
			}
		})
		res := s.res[seg]
		switch {
		case res == nil && s.failed[seg]:
			ui.Column(c.Key("td-failed")).Grow(1).Gap(9.75).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				ui.Text(c, i18n.T("personal.today.loadFailed", "Couldn't load")).FontSize(textBody).TextColor(p.MutedForeground)
				a.cvLink(c, p, i18n.T("personal.today.retry", "Retry"), textSm, p.Foreground, func() {
					s.failed[seg], s.day[seg] = false, ""
				}).AlignSelf(ui.Center)
			})
		case res == nil:
			ui.Column(c.Key("td-loading")).Grow(1).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				ui.Spinner(c).FontSize(textBody).TextColor(p.MutedForeground)
			})
		default:
			a.tdBody(c, p, seg, res)
		}
	})
}

// tdBody is the rows of one answer.
func (a *App) tdBody(c *ui.Context, p *theme.Palette, seg int, res *api.PersonalTodayResult) {
	s := &a.td
	if len(res.Attention)+len(res.Items)+len(res.Quiet) == 0 {
		ui.Column(c.Key("td-empty")).Grow(1).AlignItems(ui.Center).Justify(ui.Center).Padding(0, 0, 47, 0).Children(func() {
			tdEmptyText(c, p, seg)
		})
		return
	}
	ui.Scroll(c.Key("td-scroll-" + strconv.Itoa(seg))).Grow(1).FillWidth().MinHeight(0).TrackScroll(&s.scroll[seg]).Children(func() {
		ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(0, 19.5, 39, 19.5).Children(func() {
			ui.Column(c.Key("td-col")).WidthPercent(100).MaxWidth(tdColW).MinWidth(0).Gap(1.625).Children(func() {
				if len(res.Attention) > 0 {
					tdSection(c, p, i18n.T("personal.today.needsYou", "Needs you"), len(res.Attention), false)
					for _, r := range res.Attention {
						a.tdRow(c, p, r, seg, true, false)
					}
					if len(res.Items) > 0 {
						ui.Box(c).Height(13)
					}
				}
				if len(res.Attention)+len(res.Items) == 0 {
					ui.Column(c.Key("td-empty")).FillWidth().AlignItems(ui.Center).Padding(65, 0, 26, 0).Children(func() {
						tdEmptyText(c, p, seg)
					})
				}
				day := ""
				for _, r := range res.Items {
					if seg == tdEarlier {
						if t, ok := tdTime(r.At); ok && t.Format("2006-01-02") != day {
							first := day == ""
							day = t.Format("2006-01-02")
							if !first || len(res.Attention) > 0 {
								ui.Box(c).Height(9.75)
							}
							tdSection(c, p, czLongWeekday(t), 0, true)
						}
					}
					a.tdRow(c, p, r, seg, false, false)
				}
				if n := len(res.Quiet); n > 0 {
					a.tdQuiet(c, p, seg, res.Quiet)
				}
			})
		})
	})
}

func tdEmptyText(c *ui.Context, p *theme.Palette, seg int) {
	msg := i18n.T("personal.today.emptyToday", "Nothing yet today")
	switch seg {
	case tdYesterday:
		msg = i18n.T("personal.today.emptyYesterday", "Nothing yesterday")
	case tdEarlier:
		msg = i18n.T("personal.today.emptyEarlier", "Nothing in these days")
	}
	ui.Text(c, msg).FontSize(textBody).LineHeight(1.4).TextColor(p.MutedForeground).TextAlign(ui.Center)
}

// tdSection is a section's or a day's heading over its rows.
func tdSection(c *ui.Context, p *theme.Palette, label string, n int, day bool) {
	ui.Row(c).FillWidth().Gap(4.875).Padding(6.5, 9.75, 4.875, 9.75).AlignItems(ui.Center).Children(func() {
		fg := p.MutedForeground
		if !day {
			fg = p.Foreground
		}
		ui.Text(c, label).FontSize(11.375).FontWeight(600).LineHeight(1.3).TextColor(fg)
		if n > 0 {
			ui.Text(c, strconv.Itoa(n)).FontSize(10.5).FontWeight(600).LineHeight(1.3).FontFeatures("tnum").
				Padding(0, 5.5).Radius(999).Background(tdAmber.Alpha(.16)).TextColor(tdStatusFg(p, "pending"))
		}
	})
}

// tdQuiet is the fold of the runs that had nothing to say.
func (a *App) tdQuiet(c *ui.Context, p *theme.Palette, seg int, rows []api.TodayRow) {
	s := &a.td
	open := s.quiet[seg]
	label := i18n.T("personal.today.quiet", "{{count}} more with nothing to report", "count", strconv.Itoa(len(rows)))
	ui.Box(c).Height(6.5)
	b := ui.ButtonBase(c.Key("td-quiet")).AlignSelf(ui.Start).Gap(4.875).AlignItems(ui.Center).Padding(4.875, 9.75).
		Radius(radiusMd).Label(label).Expanded(open)
	fg := p.MutedForeground
	if b.Hovered() {
		fg = p.Foreground
		b.Background(rowHover(p))
	}
	fg = fadeColor(b, tdFgKey{}, fg, hoverDuration)
	b.Transition(colorFade(hoverDuration)).Children(func() {
		ui.Text(c, label).FontSize(11.375).LineHeight(1.3).TextColor(fg)
		foldTurn(c, ui.Icon(c, tdIChevronDown).Size(11.375, 11.375).TextColor(fg), open, -90, 0)
	})
	if b.Clicked() {
		s.quiet[seg] = !open
	}
	foldBody(c, "td-quiet-rows", open, foldOpts{}, func(in ui.Element, _ bool) {
		in.Children(func() {
			for _, r := range rows {
				a.tdRow(c, p, r, seg, false, true)
			}
		})
	})
}

// tdStatusFg is an attention row's colour: amber while it waits on the
// user, a muted brick once it failed (never alarm red: the word says it).
func tdStatusFg(p *theme.Palette, status string) ui.Color {
	if status == "failed" {
		if p.Dark {
			return ui.Hex("#b89386")
		}
		return ui.Hex("#926d62")
	}
	if p.Dark {
		return ui.Hex("#d3bf95")
	}
	return ui.Hex("#b08b70")
}

// tdDetail is a row's second line. A failure is said in the reader's
// words, never the raw "[Failed after 3 retries] AI_APICallError…", unless
// the run wrote its reason in a sentence of its own (CJK).
func tdDetail(r api.TodayRow) string {
	if r.Status != "failed" {
		return r.Summary
	}
	switch r.Failure {
	case "quota", "rateLimit", "auth", "network", "overloaded":
		return i18n.T("personal.today.failure."+r.Failure, "")
	}
	for _, ch := range r.Summary {
		if (ch >= 0x3040 && ch <= 0x30ff) || (ch >= 0x4e00 && ch <= 0x9fff) {
			return r.Summary
		}
	}
	if r.Retries > 0 {
		return i18n.T("personal.today.failure.retries", "Still failing after {{count}} retries", "count", strconv.Itoa(r.Retries))
	}
	return i18n.T("personal.today.failure.unknown", "Didn't finish")
}

func tdStatusText(status string) string {
	switch status {
	case "failed":
		return i18n.T("personal.today.failed", "Failed")
	case "waiting":
		return i18n.T("personal.today.waiting", "Waiting")
	case "blocked":
		return i18n.T("personal.today.blocked", "Needs input")
	}
	return i18n.T("personal.today.pending", "Needs your OK")
}

func tdKindIcon(r api.TodayRow) *ui.SVG {
	switch r.Kind {
	case "routine":
		return tdIAlarmClock
	case "inbound":
		return tdIMail
	case "approval":
		return tdIShieldCheck
	case "herdr":
		return tdISquareTerminal
	}
	if r.HerdrPaneID != "" {
		return tdISquareTerminal
	}
	if r.Status == "failed" {
		return tdICircleAlert
	}
	return tdISend
}

func tdTime(iso string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339Nano, iso)
	if err != nil {
		return time.Time{}, false
	}
	return t.Local(), true
}

// tdWhen is a row's time: HH:mm, with the day when it is not the day
// shown (an approval still pending from the day before).
func tdWhen(iso string, seg int) string {
	t, ok := tdTime(iso)
	if !ok {
		return ""
	}
	if seg == tdToday && t.Format("2006-01-02") != time.Now().Format("2006-01-02") {
		return strconv.Itoa(int(t.Month())) + "/" + strconv.Itoa(t.Day()) + " " + t.Format("15:04")
	}
	return t.Format("15:04")
}

// tdOpens reports whether clicking r has a destination to navigate to.
func tdOpens(r api.TodayRow) bool {
	return r.MessageID != "" || r.HerdrPaneID != "" || r.RunThreadID != ""
}

// tdRow is one run: what it is, when, the first line of what it said and
// the files it made. dim is a quiet run's.
func (a *App) tdRow(c *ui.Context, p *theme.Palette, r api.TodayRow, seg int, attention, dim bool) {
	b := ui.ButtonBase(c.Key("td-row-"+r.ID)).FillWidth().Radius(radiusXl-2).Padding(8.125, 9.75).Gap(9.75).
		AlignItems(ui.Start).Label(r.Title)
	tone := tdStatusFg(p, r.Status)
	opens := tdOpens(r)
	hov := opens && b.Hovered()
	switch {
	case attention && hov:
		b.Background(tone.Alpha(.12))
	case attention:
		b.Background(tone.Alpha(.07))
	case hov:
		b.Background(p.Muted.Alpha(.6))
	}
	b.Transition(colorFade(hoverDuration))
	if dim {
		b.Opacity(.6)
	}
	fileHit := false
	b.Children(func() {
		tile := ui.Box(c).Size(26, 26).Radius(7.5).Shrink(0).Justify(ui.Center).AlignItems(ui.Center)
		iconFg := p.MutedForeground
		if attention {
			tile.Background(tone.Alpha(.16))
			iconFg = tone
		} else {
			tile.Background(p.Muted.Alpha(.8))
		}
		tile.Children(func() {
			ui.Icon(c, tdKindIcon(r)).Size(13, 13).TextColor(iconFg)
		})
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(1.625).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6.5).MinHeight(16.25).Children(func() {
				ui.Text(c, r.Title).Grow(1).Shrink(1).MinWidth(0).TextAlign(ui.Start).MaxLines(1).Ellipsis("…").
					FontSize(12.35).FontWeight(600).LineHeight(1.3).TextColor(p.Foreground)
				if attention {
					ui.Text(c, tdStatusText(r.Status)).Shrink(0).FontSize(10.5).FontWeight(600).LineHeight(1.3).TextColor(tone).NoWrap()
				}
				ui.Text(c, tdWhen(r.At, seg)).Shrink(0).FontSize(10.5).LineHeight(1.3).FontFeatures("tnum").
					TextColor(p.MutedForeground).NoWrap()
			})
			if d := tdDetail(r); d != "" {
				ui.Text(c, d).FillWidth().TextAlign(ui.Start).MaxLines(1).Ellipsis("…").
					FontSize(12.35).LineHeight(1.4).TextColor(p.MutedForeground)
			}
			if len(r.Files) > 0 {
				ui.Row(c).FillWidth().Gap(4.875).Margin(4.875, 0, 1.625, 0).AlignItems(ui.Center).Clip().Children(func() {
					for i, f := range r.Files {
						if i == tdChipMax {
							ui.Text(c, "+"+strconv.Itoa(len(r.Files)-tdChipMax)).Shrink(0).FontSize(10.5).LineHeight(1.3).
								FontFeatures("tnum").TextColor(p.MutedForeground)
							break
						}
						if a.tdFileChip(c, p, i, f) {
							fileHit = true
						}
					}
				})
			}
		})
	})
	if opens && b.Clicked() && !fileHit {
		a.tdOpen(r)
	}
}

// tdFileChip is a file the run made; a click opens it as a chat file
// card's does. It reports whether it was clicked.
func (a *App) tdFileChip(c *ui.Context, p *theme.Palette, i int, f api.TodayFile) bool {
	title := f.Title
	if title == "" {
		title = msgBasename(f.Path)
	}
	ch := ui.ButtonBase(c.Key(i)).Height(22).Padding(0, 7.5).Gap(4.875).Radius(radiusMd).AlignItems(ui.Center).
		Shrink(1).MinWidth(0).MaxWidth(200).Border(1, p.Border.Alpha(.7)).Label(title).Tooltip(f.Path)
	if ch.Hovered() {
		ch.Background(p.Muted.Alpha(.7))
	} else {
		ch.Background(p.Background.Alpha(.6))
	}
	ch.Transition(colorFade(hoverDuration)).Children(func() {
		ui.Image(c, msgFileIcon(msgFileKind(f.Path))).Size(12, 12).Shrink(0)
		ui.Text(c, title).Shrink(1).MinWidth(0).MaxLines(1).Ellipsis("…").FontSize(10.5).LineHeight(1.3).TextColor(p.Foreground)
	})
	if ch.Clicked() {
		if mygo.App.IsReady() {
			_ = a.rcOpenPath(f.Path) // rc_files.go
		}
		return true
	}
	return false
}

// tdOpen opens where a row's output is: its message in the conversation
// it was said in (Alma's own unless the row says otherwise), else the
// herdr chat, else the run's own conversation.
func (a *App) tdOpen(r api.TodayRow) {
	main := a.sb.pers.id
	thread := r.ThreadID
	if thread == "" && r.MessageID != "" {
		thread = main // a run's report and an approval's notice are said there
	}
	switch {
	case r.MessageID != "" && thread != "":
		a.td.jump = &tdJump{
			thread:            thread,
			msg:               r.MessageID,
			fallbackPane:      r.HerdrPaneID,
			fallbackRunThread: r.RunThreadID,
			deadline:          time.Now().Add(20 * time.Second),
		}
		if thread == a.current {
			a.td.on = false
		} else {
			a.navigate(thread)
		}
	case r.HerdrPaneID != "":
		host, _ := a.n3aCardHost(n3aHerdrChat{paneID: r.HerdrPaneID})
		a.hdsOpenPane(host, r.HerdrPaneID)
	case r.RunThreadID == main && main != "":
		a.td.on = false
	case r.RunThreadID != "":
		a.navigate(r.RunThreadID)
	}
}

// tdJumpFallback opens a row's secondary target when its report message is
// no longer present in the target conversation (e.g. deleted or branched off).
func (a *App) tdJumpFallback(j *tdJump) {
	if j == nil {
		return
	}
	if j.fallbackPane != "" {
		host, _ := a.n3aCardHost(n3aHerdrChat{paneID: j.fallbackPane})
		a.hdsOpenPane(host, j.fallbackPane)
		return
	}
	if j.fallbackRunThread != "" && j.fallbackRunThread != j.thread {
		a.navigate(j.fallbackRunThread)
	}
}

// tdJumpTick brings a row's message into ts's list, a page of earlier
// history at a time, and scrolls to it with the reply jump's flash.
func (a *App) tdJumpTick(c *ui.Context, ts *threadState) {
	j := a.td.jump
	if j == nil || j.thread != ts.id || a.tdShowing(ts.id) {
		return
	}
	if time.Now().After(j.deadline) {
		a.td.jump = nil
		a.tdJumpFallback(j)
		return
	}
	if ts.data == nil {
		c.After(50 * time.Millisecond)
		return
	}
	msgs := a.y2VisibleMsgs(ts, ts.data.Messages)
	if indexOf(msgs, j.msg) >= 0 {
		a.td.jump = nil
		a.n3aJump(c, ts, msgs, j.msg) // n3a_reply.go: scroll there and flash it
		return
	}
	switch {
	case ts.lt.loading:
	case ts.lt.earlier > 0 && len(ts.data.Messages) > 0 && a.client != nil:
		if wait := time.Until(ts.lt.retryAt); wait > 0 {
			c.After(wait)
			return
		}
		a.ltFetchEarlier(ts, ts.data.Messages[0].ID) // lt_window.go
	default:
		a.td.jump = nil // not on the conversation's path
		a.tdJumpFallback(j)
		return
	}
	c.After(50 * time.Millisecond)
}
