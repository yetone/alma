package app

// A herdr chat's scheduled send: what a thread has (ss_scheduled_send.go)
// for an agent — "继续" at 15:00, when its usage limit resets. The server
// keeps one per pane and types it in once it is due and the agent is idle
// (sched_send.go), so it goes out with the window closed; the pane's
// scheduled_send shows it everywhere.
//
//   - the clock by the goal button in the composer opens the thread's
//     dialog on what is typed (or the send already set);
//   - while one is set, the thread's banner stands over the composer:
//     what goes out when (a click edits it), Send now and a cancel X.

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// hdcSsSt is what this window just did to the pane's send, shown till the
// snapshot says the same (or hdcSsHold passes), so the banner follows the
// click at once.
type hdcSsSt struct {
	set bool
	v   *herdr.PaneScheduledSend
	at  time.Time
}

const hdcSsHold = 10 * time.Second

func hdcSsSame(a, b *herdr.PaneScheduledSend) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Text == b.Text && a.At == b.At
}

// hdcSsCurrent is the pane's send as shown: the local change while the
// snapshot catches up, else the snapshot's.
func hdcSsCurrent(ps *hdcPaneSt, now time.Time) *herdr.PaneScheduledSend {
	var snap *herdr.PaneScheduledSend
	if ps.sel != nil {
		snap = ps.sel.Pane.ScheduledSend
	}
	l := &ps.ss
	if l.set {
		if hdcSsSame(snap, l.v) || now.Sub(l.at) > hdcSsHold {
			l.set = false
		} else {
			return l.v
		}
	}
	return snap
}

func (ps *hdcPaneSt) ssLocal(v *herdr.PaneScheduledSend) {
	ps.ss = hdcSsSt{set: true, v: v, at: time.Now()}
}

// hdcDraftMessage is what Send would send: the attachments' paths, the
// quoted passages and the text.
func hdcDraftMessage(d *hdcDraft) string {
	msg := hdcJoinMessage(d.atts, d.text)
	if len(d.cites) > 0 {
		msg = hdcCitesSend(d.cites, msg)
	}
	if d.quote != nil {
		msg = hdQuoteSend(d.quote, msg)
	}
	return strings.TrimSpace(msg)
}

// hdcSsOpen opens the dialog for ps: on the draft when fromDraft and one
// is typed, else on the send already set; at the set send's time, else an
// hour from now.
func (a *App) hdcSsOpen(ps *hdcPaneSt, d *hdcDraft, fromDraft bool) {
	now := time.Now()
	at, text := now.Add(time.Hour), ""
	cur := hdcSsCurrent(ps, now)
	if cur != nil {
		at, text = cur.Time(), cur.Text
	}
	draft := ""
	if fromDraft && d != nil {
		if m := hdcDraftMessage(d); m != "" {
			text, draft = m, d.text
		} else {
			fromDraft = false
		}
	}
	if text == "" {
		text, fromDraft = i18n.T("chat.scheduledSend.continue", "Continue"), false
	}
	ssDlg.open, ssDlg.thread, ssDlg.focus, ssDlg.busy = true, "", true, false
	ssDlg.hd, ssDlg.hdDraft = ps, draft
	ssDlg.text, ssDlg.fromDraft = text, fromDraft
	ssDlg.date, ssDlg.clock = at.Format("2006-01-02"), at.Format("15:04")
}

// hdcSsSchedule sets ps's send; fromDraft clears the composer it came
// from, unless something else was typed meanwhile.
func (a *App) hdcSsSchedule(ps *hdcPaneSt, text string, at time.Time, fromDraft bool, draft string) {
	if ps.sel == nil || ps.sel.Backend == nil {
		return
	}
	b, paneID, key := ps.sel.Backend, ps.sel.Pane.ID, ps.key
	if d := a.hdcSt().draft(key); fromDraft && d.text == draft && !d.sending && d.edit == "" {
		a.poCancel("herdr:"+key, true)
	}
	ssDlg.busy = true
	go func() {
		ctx, cancel := context.WithTimeout(a.ctxOrBg(), 15*time.Second)
		defer cancel()
		s, err := b.SetScheduledSend(ctx, paneID, text, at)
		a.update(func() {
			ssDlg.busy = false
			if err != nil {
				a.showError(err.Error())
				return
			}
			ssDlg.open = false
			if s == nil {
				s = &herdr.PaneScheduledSend{Text: text, At: at.UnixMilli()}
			}
			ps.ssLocal(s)
			if d := a.hdcSt().draft(key); fromDraft && d.text == draft && !d.sending && d.edit == "" {
				a.poCancel("herdr:"+key, true)
				d.text, d.atts, d.cites, d.quote, d.caret = "", nil, nil, nil, 0
				artPrefDel(hdcDraftKey(key))
			}
		})
	}()
}

// hdcSsSendNow sends it now: the same send, due now — the server types
// it in as soon as the agent is idle.
func (a *App) hdcSsSendNow(ps *hdcPaneSt, s *herdr.PaneScheduledSend) {
	a.hdcSsDo(ps, func(ctx context.Context, b *herdr.ChatBackend, paneID string) error {
		_, err := b.SetScheduledSend(ctx, paneID, s.Text, time.Now())
		return err
	})
}

// hdcSsCancel takes ps's send off.
func (a *App) hdcSsCancel(ps *hdcPaneSt) {
	a.hdcSsDo(ps, func(ctx context.Context, b *herdr.ChatBackend, paneID string) error {
		return b.CancelScheduledSend(ctx, paneID)
	})
}

// hdcSsDo hides the banner and runs do; a failure brings the snapshot's
// banner back with the error.
func (a *App) hdcSsDo(ps *hdcPaneSt, do func(context.Context, *herdr.ChatBackend, string) error) {
	if ps.sel == nil || ps.sel.Backend == nil {
		return
	}
	b, paneID := ps.sel.Backend, ps.sel.Pane.ID
	ps.ssLocal(nil)
	go func() {
		ctx, cancel := context.WithTimeout(a.ctxOrBg(), 15*time.Second)
		defer cancel()
		if err := do(ctx, b, paneID); err != nil {
			a.update(func() {
				ps.ss = hdcSsSt{}
				a.showError(err.Error())
			})
		}
	}()
}

// hdcSsButton is the clock in the composer's tools, by the goal button.
func (a *App) hdcSsButton(c *ui.Context, p *theme.Palette, ps *hdcPaneSt, d *hdcDraft) {
	if ps.readOnly || ps.sel == nil || ps.sel.Backend == nil {
		return
	}
	cur := hdcSsCurrent(ps, time.Now())
	if cur == nil && !a.featOn(featSchedule) { // features_shown.go
		return
	}
	can := d.edit == "" && (cur != nil || d.canSend() && hdcDraftMessage(d) != "")
	b := ghostIcon{w: 22.75, radius: 11.375, icon: 13, fg: p.Foreground, disabled: !can}.
		build(c.Key("sched-send"), p, sbIClock, i18n.T("chat.scheduledSend.menu", "Schedule a send…"))
	if ssDlg.open && ssDlg.hd == ps {
		b.Background(p.Muted)
	}
	if b.Clicked() && can {
		a.hdcSsOpen(ps, d, true)
	}
}

// hdcSsBanner is the pane's send, while one is set: the thread's banner.
func (a *App) hdcSsBanner(c *ui.Context, p *theme.Palette, ps *hdcPaneSt, d *hdcDraft) {
	if ps.readOnly {
		return
	}
	now := time.Now()
	s := hdcSsCurrent(ps, now)
	if ps.ss.set {
		c.After(hdcSsHold) // the hold runs out with no frame to see it
	}
	if s == nil {
		return
	}
	// The thread's pill, as wide as the composer under it.
	cvBannerPill(c, p, "hdc-ssend", sbIClock, 0, func() {
		msg := i18n.T("chat.scheduledSend.banner", "Sends “{{text}}” at {{when}}", "when", ux28When(s.Time(), now), "text", ssOneLine(s.Text))
		t := ui.ButtonBase(c.Key("hdc-ssend-edit")).Grow(1).Shrink(1).MinWidth(0).Justify(ui.Start).Label(msg)
		t.Children(func() {
			ui.Text(c, msg).FontSize(textXs).FontWeight(500).LineHeight(lhXs).TextColor(p.Foreground).MinWidth(0).MaxLines(1).Ellipsis("…")
		})
		if t.Clicked() {
			a.hdcSsOpen(ps, d, false)
		}
		if cvBannerAction(c, p, "hdc-ssend-now", i18n.T("chat.scheduledSend.sendNow", "Send now")) {
			a.hdcSsSendNow(ps, s)
		}
		if cvBannerClose(c, p, "hdc-ssend-x", i18n.T("chat.scheduledSend.cancel", "Cancel scheduled send")) {
			a.hdcSsCancel(ps)
		}
	})
	// Re-read while it is pending, as the thread's banner does.
	c.After(30 * time.Second)
}
