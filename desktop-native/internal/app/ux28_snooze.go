package app

// Snooze, after T3Code's thread snooze (Sidebar.snooze.ts): a thread that
// can wait is put out of the list until a chosen time, then comes back on
// its own. Mark Done (ux17_settle.go) is for a finished thread; Snooze is
// for one that isn't finished yet, but isn't for now.
//
//   - the row's menu has Snooze: In 1 hour, In 3 hours, This evening
//     (while it is before 18:00), Tomorrow, Next week (Monday 09:00); the
//     toast says until when, with Undo;
//   - a snoozed thread is gone from every sidebar view; the footer's
//     Snoozed pill lists them, soonest first, each opened by a click or
//     woken by its own button;
//   - at the time, the thread comes back at the top of the list, and a
//     toast says so with Open. One that came due while Alma was closed
//     comes back when it starts.
//
// The time is metadata.snoozedUntil, so every window and device that
// reads the thread sees it.

import (
	"encoding/json"
	"sort"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ux28Snooze is the sidebar's snooze state (sbState.sz).
type ux28Snooze struct {
	armed  time.Time       // the wake the timer is set for
	waking map[string]bool // threads being woken
	// woke is the wake time each thread was last woken from. A copy of
	// the thread that still carries that time (the list fetched before
	// the unsnooze reached the server) must not wake it, and toast, again.
	woke map[string]time.Time
	open bool // the Snoozed pill's list
	// rowMenu is the thread whose row Snooze button has its times open.
	rowMenu string
	rowOpen bool
	rowPres presence
	pres    presence
	ids     []string // snoozed threads at the last scan, soonest first
}

// ux28Until is when t wakes; zero when it isn't snoozed.
func ux28Until(t *api.Thread) time.Time {
	if t == nil || len(t.Metadata) == 0 {
		return time.Time{}
	}
	return sbThreadMeta(t).snoozedUntil
}

// ux28Reason returns the thread's snoozeReason metadata (e.g. "usage_limit"), or "".
func ux28Reason(t *api.Thread) string {
	if t == nil || len(t.Metadata) == 0 {
		return ""
	}
	return sbThreadMeta(t).snoozeReason
}

// ux28IsLimitSnooze reports whether t is snoozed waiting for a rate/usage limit auto-resume.
func ux28IsLimitSnooze(t *api.Thread) bool {
	return ux28Reason(t) == "usage_limit" || api.ThreadScheduledSend(t) != nil
}

// ux28Snoozed reports whether t is out of the list at now.
func ux28Snoozed(t *api.Thread, now time.Time) bool {
	u := ux28Until(t)
	return !u.IsZero() && u.After(now)
}

// ux28Preset is one row of the Snooze menu.
type ux28Preset struct {
	id, key, en string
	at          time.Time
}

// ux28Presets are the menu's times at now, soonest first, one per minute
// (on a Sunday, Next week is Tomorrow, so it is left out).
func ux28Presets(now time.Time) []ux28Preset {
	day := func(d, h int) time.Time {
		y, m, dd := now.Date()
		return time.Date(y, m, dd+d, h, 0, 0, 0, now.Location())
	}
	monday := (int(time.Monday) - int(now.Weekday()) + 7) % 7
	if monday == 0 {
		monday = 7
	}
	all := []ux28Preset{
		{"1h", "sidebar.snooze.in1h", "In 1 hour", now.Add(time.Hour)},
		{"3h", "sidebar.snooze.in3h", "In 3 hours", now.Add(3 * time.Hour)},
		{"evening", "sidebar.snooze.evening", "This evening", day(0, 18)},
		{"tomorrow", "sidebar.snooze.tomorrow", "Tomorrow", day(1, 9)},
		{"week", "sidebar.snooze.nextWeek", "Next week", day(monday, 9)},
	}
	out := all[:0:0]
	seen := map[int64]bool{}
	for _, p := range all {
		mn := p.at.Unix() / 60
		if !p.at.After(now) || seen[mn] {
			continue
		}
		seen[mn] = true
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].at.Before(out[j].at) })
	return out
}

// ux28When is a wake time as the menu and the list show it: the time
// today, Tomorrow and the time, else the date and the time.
func ux28When(at, now time.Time) string {
	at, now = at.Local(), now.Local()
	hm := at.Format("15:04")
	y, m, d := now.Date()
	ay, am, ad := at.Date()
	switch {
	case y == ay && m == am && d == ad:
		return hm
	case time.Date(y, m, d+1, 0, 0, 0, 0, now.Location()).Equal(time.Date(ay, am, ad, 0, 0, 0, 0, now.Location())):
		return i18n.T("sidebar.snooze.tomorrow", "Tomorrow") + " " + hm
	}
	return at.Format("1/2") + " " + hm
}

// ux28SnoozeThread puts id out of the list until at.
func (a *App) ux28SnoozeThread(id string, at time.Time) {
	t := a.threadByID(id)
	if t == nil {
		return
	}
	now := time.Now()
	a.sbPatchMeta(id, map[string]any{
		"snoozedUntil": at.UTC().Format(time.RFC3339),
		"snoozedAt":    now.UTC().Format(time.RFC3339),
	})
	a.ux28Arm(at)
	it := a.pushToast(toastSuccess, i18n.T("sidebar.snooze.snoozed", "Snoozed until {{when}}", "when", ux28When(at, now)), "")
	it.action = i18n.T("common.undo", "Undo")
	it.onAction = func() { a.ux28Unsnooze(id, false) }
}

// ux28Unsnooze takes id's snooze off; bump moves it to the top of the
// list, as a thread that just came back.
func (a *App) ux28Unsnooze(id string, bump bool) {
	t := a.threadByID(id)
	if t == nil {
		return
	}
	m := map[string]any{}
	if len(t.Metadata) > 0 {
		_ = json.Unmarshal(t.Metadata, &m)
	}
	delete(m, "snoozedUntil")
	delete(m, "snoozedAt")
	delete(m, "snoozeReason")
	b, _ := json.Marshal(m)
	t.Metadata = b
	// The server spreads a metadata patch over what it has, so a key left
	// out stays: it is cleared with null. Leaving it out kept the old wake
	// time, and every refetch woke the thread and toasted again, forever.
	patch := map[string]any{"metadata": ux28ClearPatch(m), "skipUpdatedAt": true}
	if bump {
		t.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		delete(patch, "skipUpdatedAt")
	}
	a.sbTouch()
	a.sbUpdateThread(id, patch)
}

// ux28ClearPatch is metadata m to send with the snooze keys cleared.
func ux28ClearPatch(m map[string]any) map[string]any {
	sent := make(map[string]any, len(m)+3)
	for k, v := range m {
		sent[k] = v
	}
	sent["snoozedUntil"], sent["snoozedAt"], sent["snoozeReason"] = nil, nil, nil
	return sent
}

// ux28Scan runs as the sidebar rebuilds its rows: it wakes the threads
// that came due and sets the timer for the next.
func (a *App) ux28Scan(now time.Time) {
	sz := &a.sb.sz
	var next time.Time
	var due []string
	type snz struct {
		id string
		at time.Time
	}
	var on []snz
	for i := range a.threads {
		t := &a.threads[i]
		u := ux28Until(t)
		switch {
		case u.IsZero():
		case !sz.woke[t.ID].IsZero() && sz.woke[t.ID].Equal(u):
			// already woken from this snooze; a stale copy
		case u.After(now):
			if next.IsZero() || u.Before(next) {
				next = u
			}
			if !hiddenFromThreadList(*t) && !a.goneThreads[t.ID] {
				on = append(on, snz{t.ID, u})
			}
		case !sz.waking[t.ID]:
			if sz.waking == nil {
				sz.waking = map[string]bool{}
			}
			sz.waking[t.ID] = true
			due = append(due, t.ID)
		}
	}
	sort.SliceStable(on, func(i, j int) bool { return on[i].at.Before(on[j].at) })
	sz.ids = sz.ids[:0]
	for _, s := range on {
		sz.ids = append(sz.ids, s.id)
	}
	if !next.IsZero() {
		a.ux28Arm(next)
	}
	if len(due) > 0 {
		go a.update(func() { a.ux28Wake(due) })
	}
}

// ux28Arm sets the wake timer for at, unless one is set sooner.
func (a *App) ux28Arm(at time.Time) {
	sz := &a.sb.sz
	if now := time.Now(); !sz.armed.IsZero() && sz.armed.After(now) && !sz.armed.After(at) {
		return
	}
	sz.armed = at
	time.AfterFunc(time.Until(at)+time.Second, func() {
		a.update(func() {
			if a.sb.sz.armed.Equal(at) {
				a.sb.sz.armed = time.Time{}
			}
			a.sbTouch() // the rows rebuild, and ux28Scan wakes what is due
		})
	})
}

// ux28Wake brings ids back to the top of the list and says so.
func (a *App) ux28Wake(ids []string) {
	sz := &a.sb.sz
	var back []string
	for _, id := range ids {
		delete(sz.waking, id)
		t := a.threadByID(id)
		if t == nil || ux28Until(t).IsZero() || ux28Snoozed(t, time.Now()) {
			continue
		}
		if w := sz.woke[id]; !w.IsZero() && w.Equal(ux28Until(t)) {
			continue // woken from this snooze already
		}
		if sz.woke == nil {
			sz.woke = map[string]time.Time{}
		}
		sz.woke[id] = ux28Until(t)
		a.ux28Unsnooze(id, true)
		back = append(back, id)
	}
	switch {
	case len(back) == 1:
		id := back[0]
		title := ""
		if t := a.threadByID(id); t != nil {
			title = sbTitle(t)
		}
		it := a.pushToast(toastPlain, i18n.T("sidebar.snooze.back", "Back from snooze"), title)
		it.action = i18n.T("sidebar.snooze.open", "Open")
		it.onAction = func() { a.navigate(id) }
	case len(back) > 1:
		a.pushToast(toastPlain, i18n.T("sidebar.snooze.backMany", "{{count}} threads are back from snooze", "count", len(back)), "")
	}
}

// ux28OnEvent wakes a snoozed thread early, as T3Code's hand-raise does,
// when it stops on something only the user can answer: a question, an
// approval, or a failed turn.
func (a *App) ux28OnEvent(ev api.Event) {
	if len(a.sb.sz.ids) == 0 {
		return
	}
	id := ev.ThreadID()
	snoozed := false
	for _, s := range a.sb.sz.ids {
		if s == id {
			snoozed = true
			break
		}
	}
	if !snoozed {
		return
	}
	switch {
	case ev.Type == "generation_error":
		// If this is a rate/usage limit while auto-resume is enabled, let the
		// server keep/re-arm the snooze instead of waking the thread early.
		if ok, _ := ux33Parse(ev.Data); ok && a.rcRoot().settingAt("general.autoResumeUsageLimit") != false {
			return
		}
		a.ux28RaiseHand(id, i18n.T("sidebar.snooze.backFailed", "Failed while snoozed"))
	case sbWaitingCounts != nil:
		if ap, q := sbWaitingCounts(a, id); ap+q > 0 {
			a.ux28RaiseHand(id, i18n.T("sidebar.snooze.backAsk", "Needs you — woken from snooze"))
		}
	}
}

// ux28RaiseHand brings snoozed id back now, saying why.
func (a *App) ux28RaiseHand(id, why string) {
	t := a.threadByID(id)
	if t == nil || !ux28Snoozed(t, time.Now()) {
		return
	}
	title := sbTitle(t)
	a.ux28Unsnooze(id, true)
	it := a.pushToast(toastPlain, why, title)
	it.action = i18n.T("sidebar.snooze.open", "Open")
	it.onAction = func() { a.navigate(id) }
}

// ux28Banner is the open thread's snooze, when it is opened while
// snoozed (from the Snoozed pill): until when (with live countdown), and
// Resume now / Cancel snooze (or Wake now for manual snoozes).
func (a *App) ux28Banner(c *ui.Context, p *theme.Palette, id string) {
	t := a.threadByID(id)
	if t == nil {
		return
	}
	now := c.Now()
	if !ux28Snoozed(t, now) {
		return
	}
	until := ux28Until(t)
	c.After(snoozeNextTick(until, now))
	limitSnooze := ux28IsLimitSnooze(t)
	ss := api.ThreadScheduledSend(t)
	cd := snoozeCountdown(until, now)
	copyText := i18n.T("sidebar.snooze.snoozed", "Snoozed until {{when}}", "when", ux28When(until, now))
	if limitSnooze {
		copyText = i18n.T("herdr.snooze.resumesIn", "Snoozed · resumes in {{in}}", "in", cd)
	}
	cvBanner(c, p, "cvb-snooze", sbIClock, func() {
		ui.Text(c, copyText).
			FontSize(textXs).FontWeight(500).LineHeight(lhXs).FontFeatures("tnum").TextColor(p.Foreground).Grow(1).Shrink(1).MinWidth(0).MaxLines(1).Ellipsis("…")
		if limitSnooze {
			if cvBannerAction(c, p, "cvb-snooze-resume", i18n.T("herdr.snooze.resumeNow", "Resume now")) {
				a.ux28Unsnooze(id, true)
				if ss != nil {
					a.ssSendNow(id, ss)
				} else {
					a.ux33Schedule(id, time.Now())
				}
			}
			if cvBannerAction(c, p, "cvb-snooze-cancel", i18n.T("herdr.snooze.cancel", "Cancel snooze")) {
				a.ux28Unsnooze(id, true)
				if ss != nil {
					a.ssCancel(id)
				}
			}
		} else {
			if cvBannerAction(c, p, "cvb-snooze-wake", i18n.T("sidebar.snooze.wake", "Wake now")) {
				a.ux28Unsnooze(id, true)
			}
		}
	})
}

// ux28List is the snoozed threads, soonest wake first, as the sidebar's
// last scan found them.
func (a *App) ux28List() []*api.Thread {
	var out []*api.Thread
	for _, id := range a.sb.sz.ids {
		if t := a.threadByID(id); t != nil {
			out = append(out, t)
		}
	}
	return out
}

// ux28SubMenu is the row menu's Snooze submenu; fs is its keyboard stop.
func (a *App) ux28SubMenu(c *ui.Context, p *theme.Palette, t *api.Thread, fs func(ui.Element) ui.Element, close func()) {
	now := time.Now()
	for _, ps := range ux28Presets(now) {
		when := ux28When(ps.at, now)
		if ps.id == "tomorrow" {
			when = ps.at.Format("15:04") // the label already says Tomorrow
		}
		tr := func() {
			ui.Text(c, when).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).NoWrap().MarginStart(13)
		}
		if fs(sbMenuItem(c, p, "sz-"+ps.id, nil, p.Foreground, i18n.T(ps.key, ps.en), p.Foreground, tr)).Clicked() {
			a.ux28SnoozeThread(t.ID, ps.at)
			close()
		}
	}
	if fs(sbMenuItem(c, p, "sz-custom", nil, p.Foreground, i18n.T("sidebar.snooze.custom", "Custom…"), p.Foreground, nil)).Clicked() {
		a.ux49Open(t.ID) // ux49_custom_snooze.go
		close()
	}
}

// ux28RowButton is the row's hover Snooze button, beside Delete, as
// T3Code's SnoozeMenuButton: a click lists the times under it.
func (a *App) ux28RowButton(c *ui.Context, p, menuP *theme.Palette, t *api.Thread) {
	if sbIsCron(t) {
		return
	}
	sz := &a.sb.sz
	id := t.ID
	mine := sz.rowMenu == id
	lbl := i18n.T("sidebar.snooze.menu", "Snooze")
	b := ui.ButtonBase(c.Key("sbSnooze")).Size(22, 22).Radius(radiusMd).AlignItems(ui.Center).Justify(ui.Center).Shrink(0).Label(lbl)
	if !mine || !sz.rowOpen {
		b.Tooltip(lbl)
	}
	mpFadePresence(b, rowDuration)
	col := p.MutedForeground.Alpha(0.4)
	if b.Hovered() || mine && sz.rowOpen {
		col = p.Foreground.Alpha(0.75)
	}
	col = fadeColor(b, mpDelFgKey{}, col, rowDuration)
	b.Children(func() { ui.Icon(c, sbIClock).Size(13, 13).TextColor(col) })
	if b.Clicked() {
		if mine && sz.rowOpen {
			sz.rowOpen = false
		} else {
			sz.rowMenu, sz.rowOpen, sz.rowPres = id, true, presence{}
		}
	}
	if !mine || !sz.rowPres.shown(sz.rowOpen) {
		if mine && !sz.rowOpen {
			sz.rowMenu = ""
		}
		return
	}
	keep := true
	ui.PopoverBase(c, b, &keep, func(panel ui.Element) {
		menuPanel(panel, menuP, 200)
		panel.AttachTo(b, ui.AnchorTopRight, ui.AnchorBottomRight).Margin(4, 0, 0, 0)
		touchMenuCapture(panel, sz.rowOpen)
		v := sz.rowPres.progress(panel, sz.rowOpen, radixDuration, ui.CubicBezier(.23, 1, .32, 1))
		sc := .95 + .05*v
		panel.TransformOrigin(1, 0).Opacity(v).Scale(sc, sc)
		if !sz.rowOpen {
			panel.IgnoreInput(true)
		}
		panel.FocusGroup(ui.Vertical)
		panel.Children(func() {
			a.ux28SubMenu(c, menuP, t, func(e ui.Element) ui.Element { return e }, func() { sz.rowOpen = false })
		})
	})
	if !keep {
		sz.rowOpen = false
	}
}

// ux28Pill is the footer's Snoozed pill and its list; nothing while no
// thread is snoozed.
func (a *App) ux28Pill(c *ui.Context, p *theme.Palette) {
	now := time.Now()
	list := a.ux28List()
	sz := &a.sb.sz
	if len(list) == 0 {
		sz.open = false
		return
	}
	label := i18n.T("sidebar.snooze.shelf", "Snoozed") + " " + itoa(len(list))
	a.sbFootGap(c)
	b := footIcon(c, p, "ux28-pill", sbIClock, label, sz.open, nil)
	if b.Clicked() {
		sz.open = !sz.open
	}
	if !sz.pres.shown(sz.open) {
		return
	}
	keep := true
	minTick := time.Minute
	for _, t := range list {
		if tick := snoozeNextTick(ux28Until(t), now); tick < minTick {
			minTick = tick
		}
	}
	c.After(minTick)
	ui.PopoverBase(c, b, &keep, func(panel ui.Element) {
		menuPanel(panel, p, 280).MaxHeight(sbShelfRoom(b, 360))
		panel.AttachTo(b, ui.AnchorTopLeft, ui.AnchorBottomLeft).Margin(0, 0, 6.5, 0)
		// Grows up out of the pill: ease-out in, the same out, 150ms.
		touchMenuCapture(panel, sz.open)
		v := sz.pres.progress(panel, sz.open, radixDuration, ui.CubicBezier(.23, 1, .32, 1))
		sc := .95 + .05*v
		panel.TransformOrigin(0, 1).Opacity(v).Scale(sc, sc)
		if !sz.open {
			panel.IgnoreInput(true)
		}
		panel.Children(func() {
			ui.Scroll(c.Key("ux28-list")).Grow(1).Shrink(1).Children(func() {
				for _, t := range list {
					a.ux28Row(c, p, t, now)
				}
			})
		})
	})
	if !keep {
		sz.open = false
	}
}

// ux28Row is one snoozed thread in the pill's list: its title and live
// countdown; a click opens it, Resume now / Wake now brings it back now.
func (a *App) ux28Row(c *ui.Context, p *theme.Palette, t *api.Thread, now time.Time) {
	id := t.ID
	title := sbTitle(t)
	until := ux28Until(t)
	limitSnooze := ux28IsLimitSnooze(t)
	ss := api.ThreadScheduledSend(t)
	sub := ux28When(until, now)
	if limitSnooze {
		sub = i18n.T("herdr.snooze.resumesIn", "Snoozed · resumes in {{in}}", "in", snoozeCountdown(until, now))
	} else {
		sub = i18n.T("herdr.snooze.wakesIn", "Snoozed · wakes in {{in}}", "in", snoozeCountdown(until, now))
	}
	r := ui.ButtonBase(c.Key("sz-"+id)).MinHeight(sbTouchHeight(34)).Radius(radiusSm).Padding(4.875, 6.5).Gap(6.5).AlignItems(ui.Center).Label(title)
	hov := r.Hovered()
	if hov || r.FocusVisible() {
		r.Background(p.Muted)
	}
	wake, cancelSnooze := false, false
	r.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			ui.Text(c, title).FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground).MaxLines(1).Ellipsis("…").TextAlign(ui.Start)
			ui.Text(c, sub).FontSize(textXs).LineHeight(lhXs).FontFeatures("tnum").TextColor(p.MutedForeground).MaxLines(1).Ellipsis("…").TextAlign(ui.Start)
		})
		if limitSnooze {
			lbl := i18n.T("herdr.snooze.resumeNow", "Resume now")
			w := ui.ButtonBase(c.Key("resume")).Shrink(0).Padding(1.625, 6.5).Radius(999).Label(lbl)
			sbShelfAction(w)
			if w.Hovered() || touchMode() && touchPressed(w) {
				w.Background(p.Foreground.Alpha(0.08))
			}
			w.Opacity(boolf(touchMode() || hov || w.FocusVisible()))
			w.Children(func() {
				ui.Text(c, lbl).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).NoWrap()
			})
			wake = w.Clicked()
			xLbl := i18n.T("herdr.snooze.cancel", "Cancel snooze")
			xb := ui.ButtonBase(c.Key("cancel")).Size(sbTouchTarget(20), sbTouchTarget(20)).Radius(999).AlignItems(ui.Center).Justify(ui.Center).Shrink(0).Label(xLbl).Tooltip(xLbl)
			if xb.Hovered() {
				xb.Background(p.Foreground.Alpha(0.08))
			}
			xb.Opacity(boolf(touchMode() || hov || xb.FocusVisible()))
			xb.Children(func() {
				ui.Icon(c, hdsIX).Size(11, 11).TextColor(p.MutedForeground)
			})
			cancelSnooze = xb.Clicked()
		} else {
			lbl := i18n.T("sidebar.snooze.wake", "Wake now")
			w := ui.ButtonBase(c.Key("wake")).Shrink(0).Padding(1.625, 6.5).Radius(999).Label(lbl)
			sbShelfAction(w)
			if w.Hovered() || touchMode() && touchPressed(w) {
				w.Background(p.Foreground.Alpha(0.08))
			}
			w.Opacity(boolf(touchMode() || hov || w.FocusVisible()))
			w.Children(func() {
				ui.Text(c, lbl).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground).NoWrap()
			})
			wake = w.Clicked()
		}
	})
	switch {
	case cancelSnooze:
		a.ux28Unsnooze(id, true)
		if ss != nil {
			a.ssCancel(id)
		}
	case wake:
		a.ux28Unsnooze(id, true)
		if limitSnooze {
			if ss != nil {
				a.ssSendNow(id, ss)
			} else {
				a.ux33Schedule(id, time.Now())
			}
		}
	case r.Clicked():
		a.sb.sz.open = false
		a.navigate(id)
	}
}
