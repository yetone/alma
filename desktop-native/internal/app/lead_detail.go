package app

// A lead's thread in its panel (docs/lead.md, "Needs you"): a card opens it
// in place of the list — what it asks the person, answered right there; the
// branch's PR; what it last said. Open, in its head, goes to the chat.

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// leadDetailSt is the thread open in a lead's panel (UI thread).
type leadDetailSt struct {
	ref    string          // "" shows the list
	d      *api.LeadDetail // its last answer, nil until one came
	want   uint64          // the frame that last drew it
	wantAt time.Time
	poll   *leadPoll

	// The answer being made, for the ask named askID.
	askID string
	picks []map[int]bool // by question: its options from 1
	texts []string
	busy  int // the option just clicked (from 1), -1 for Submit; 0 when none
	// What was answered last: a look at the thread from before that is
	// dropped, and one that still finds the same question shows it no more
	// for a moment (a coding agent's screen takes a while to move on).
	answered   string
	answeredAt time.Time
}

const leadAnsweredFor = 4 * time.Second

// leadDetailOpen shows ch in the panel; on an Alma that has no detail to
// give, its chat.
func (a *App) leadDetailOpen(r *leadRef, ch api.LeadChild) {
	if h := a.leadHub(); h.noDetail != nil && h.noDetail == a.client {
		a.leadOpen(ch.Open)
		return
	}
	r.detailClose()
	r.det.ref = ch.Ref
}

// detailClose goes back to the list.
func (r *leadRef) detailClose() {
	if r.det.poll != nil {
		r.det.poll.cancel()
	}
	r.det = leadDetailSt{}
}

// leadDetailWant keeps the open thread's detail coming while it is drawn:
// every 2 s, as the links are (leadFrame stops it).
func (a *App) leadDetailWant(r *leadRef) {
	r.det.want, r.det.wantAt = a.leadHub().frame, time.Now()
	if r.det.poll != nil || a.client == nil {
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	pl := &leadPoll{cancel: cancel, kick: make(chan struct{}, 1)}
	r.det.poll = pl
	c, lead, child := a.client, r.ref, r.det.ref
	go func() {
		for ctx.Err() == nil {
			if !a.leadWindowShown(ctx) {
				a.onUI(func() {
					if r.det.poll == pl {
						r.det.poll = nil
					}
				})
				cancel()
				return
			}
			asked := time.Now()
			d, err := c.LeadDetail(ctx, lead, child)
			if ctx.Err() != nil {
				return
			}
			wait := 2 * time.Second
			var ae *api.Error
			switch {
			case errors.As(err, &ae) && ae.Status == http.StatusNotFound:
				// No such route: an Alma from before this. No such thread:
				// it left the lead.
				old := ae.Message == "Route not found"
				a.update(func() {
					if r.det.poll != pl {
						return
					}
					ch := r.child(child)
					r.detailClose()
					if old {
						a.leadHub().noDetail = c
						if ch != nil {
							a.leadOpen(ch.Open)
						}
					}
				})
				cancel()
				return
			case err != nil:
				wait = 6 * time.Second
			default:
				a.updateIf(func() bool {
					if r.det.poll != pl || r.det.busy != 0 || asked.Before(r.det.answeredAt) || reflect.DeepEqual(r.det.d, d) {
						return false
					}
					r.det.d = d
					return true
				})
			}
			select {
			case <-ctx.Done():
				return
			case <-pl.kick:
			case <-time.After(wait):
			}
		}
	}()
}

// child is a thread in the list's last answer.
func (r *leadRef) child(ref string) *api.LeadChild {
	if r.links == nil {
		return nil
	}
	for i := range r.links.Children {
		if r.links.Children[i].Ref == ref {
			ch := r.links.Children[i]
			return &ch
		}
	}
	return nil
}

// childSet puts a thread's row as an answer gave it in the list and the
// detail, before the next poll brings it.
func (r *leadRef) childSet(ch api.LeadChild) {
	if r.links != nil {
		l := *r.links
		l.Children = slices.Clone(l.Children)
		for i := range l.Children {
			if l.Children[i].Ref == ch.Ref {
				l.Children[i] = ch
			}
		}
		r.links = &l
	}
	if r.det.ref == ch.Ref && r.det.d != nil {
		d := *r.det.d
		d.Child = ch
		r.det.d = &d
	}
}

// leadAskOf is what ch asks now: nil once the person answered it here,
// while the thread still reads as asking.
func (r *leadRef) leadAskOf(ch *api.LeadChild) *api.LeadAsk {
	k := ch.Ask
	if k == nil || ch.State != "needs_you" || len(k.Questions) == 0 {
		return nil
	}
	if k.ID == r.det.answered && time.Since(r.det.answeredAt) < leadAnsweredFor {
		return nil
	}
	return k
}

// draft keeps the answer being made for k: a new ask starts with what is
// ticked on it.
func (d *leadDetailSt) draft(k *api.LeadAsk) {
	if d.askID == k.ID && len(d.picks) == len(k.Questions) {
		return
	}
	d.askID, d.busy = k.ID, 0
	d.picks, d.texts = make([]map[int]bool, len(k.Questions)), make([]string, len(k.Questions))
	for i, q := range k.Questions {
		d.picks[i] = map[int]bool{}
		for j, o := range q.Options {
			if o.Checked && q.Multi {
				d.picks[i][j+1] = true
			}
		}
	}
}

// answers reads the draft, and whether every question has its answer. None
// ticked is one too where the screen has boxes.
func (d *leadDetailSt) answers(k *api.LeadAsk) (out []api.LeadAnswer, ok bool) {
	ok = true
	for i, q := range k.Questions {
		an := api.LeadAnswer{Selected: []int{}, Text: strings.TrimSpace(d.texts[i])}
		for n := range q.Options {
			if d.picks[i][n+1] {
				an.Selected = append(an.Selected, n+1)
			}
		}
		if len(an.Selected) == 0 && an.Text == "" && !(q.Multi && k.Source == "screen") {
			ok = false
		}
		out = append(out, an)
	}
	return out, ok
}

// leadAskAtOnce: a click on an option is the whole answer.
func leadAskAtOnce(k *api.LeadAsk) bool { return len(k.Questions) == 1 && !k.Questions[0].Multi }

// leadAnswer sends the person's answers to k.
func (a *App) leadAnswer(r *leadRef, k *api.LeadAsk, answers []api.LeadAnswer, busy int) {
	c := a.client
	if c == nil || r.det.busy != 0 {
		return
	}
	r.det.busy = busy
	lead, child, id := r.ref, r.det.ref, k.ID
	go func() {
		ch, err := c.LeadAnswer(a.ctx, lead, child, id, answers)
		a.update(func() {
			here := r.det.ref == child
			if here {
				r.det.busy = 0
			}
			var ae *api.Error
			switch {
			case errors.As(err, &ae) && ae.Status == http.StatusConflict:
				a.showError(i18n.T("lead.askChanged", "The question has changed. Nothing was sent."))
			case err != nil:
				a.showError(leadErrText(err))
			case here:
				r.det.answered, r.det.answeredAt, r.det.askID = id, time.Now(), ""
			}
			if ch != nil {
				r.childSet(*ch)
				a.leadHub().allVer++
			}
			a.leadRefresh(lead)
			if here && r.det.poll != nil {
				select {
				case r.det.poll.kick <- struct{}{}:
				default:
				}
			}
		})
	}()
}

// leadAskLine is an ask in one line, for the thread's card.
func leadAskLine(k *api.LeadAsk) string {
	if k == nil {
		return ""
	}
	one := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	for _, q := range k.Questions {
		if s := one(q.Question); s != "" && k.Source == "question" {
			return s
		}
	}
	var parts []string
	for _, s := range []string{k.Title, k.Code} {
		if s = one(s); s != "" {
			parts = append(parts, s)
		}
	}
	if len(parts) == 0 && len(k.Questions) > 0 {
		return one(k.Questions[0].Question)
	}
	return strings.Join(parts, " · ")
}

// leadOptionLabel is an option in the person's language where it is one of
// Alma's own (an approval's), else in the thread's words.
func leadOptionLabel(o api.LeadAskOption) string {
	switch {
	case o.Kind == "allow_once" && o.Label == "Allow":
		return i18n.T("chat.toolPermission.allow", "Allow")
	case o.Kind == "allow_always":
		return i18n.T("chat.toolPermission.alwaysAllowChat", "Allow in This Chat")
	case o.Kind == "deny" && o.Label == "Deny":
		return i18n.T("chat.toolPermission.deny", "Deny")
	}
	return o.Label
}

// ---- The view ----

type leadSwapKey struct{}

// leadSwap brings a page of the panel in: it fades, from the side it comes
// from by a few points; with reduced motion it only fades.
func leadSwap(c *ui.Context, box ui.Element, enter bool, from float32) {
	if enter {
		box.Jump(leadSwapKey{}, 0)
	}
	v := box.AnimateWith(leadSwapKey{}, 1, 200*time.Millisecond, leadEaseOut)
	if v >= 1 {
		return
	}
	box.Opacity(v)
	if !c.Preferences().ReduceMotion {
		box.Translate(from*(1-v), 0)
	}
}

// leadDetailHead is the panel's head with a thread open: back to the list,
// its title, Open.
func (a *App) leadDetailHead(c *ui.Context, p *theme.Palette, r *leadRef, ch *api.LeadChild) {
	if g3GhostIcon(c.Key("back"), p, luChevronLeft, 15, i18n.T("common.back", "Back"), p.MutedForeground, p.Foreground, p.Muted.Alpha(.6)).Clicked() {
		r.detailClose()
		return
	}
	title := leadTitle(ch.Title)
	ui.Text(c.Key("title"), title).FontSize(mgText).FontWeight(600).LineHeight(lhSm).TextColor(p.Foreground).
		Grow(1).Shrink(1).MinWidth(0).SingleLine().Ellipsis("…").TextAlign(ui.Start).Tooltip(title)
	open := g3GhostIcon(c.Key("open"), p, leadIcOpen, 13, i18n.T("lead.openThread", "Open"), p.MutedForeground, p.Foreground, p.Muted.Alpha(.6))
	open.Tooltip(i18n.T("lead.openThread", "Open"))
	if open.Clicked() {
		a.leadOpen(ch.Open)
	}
}

// leadDetailBody is the thread: who and how it is, what it asks, its PR,
// what it last said.
func (a *App) leadDetailBody(c *ui.Context, p *theme.Palette, r *leadRef, ch *api.LeadChild) {
	d := r.det.d
	ui.Scroll(c.Key("detail-" + ch.Ref)).Grow(1).MinHeight(0).Children(func() {
		ui.Column(c.Key("col")).FillWidth().Padding(3.25, 16.25, 19.5, 16.25).Gap(13).Children(func() {
			ui.Row(c.Key("who")).FillWidth().AlignItems(ui.Center).Gap(6.5).Children(func() {
				leadAgentMark(c, p, ch.Agent, 14)
				who := *ch
				who.PR = nil // a row of its own, below
				leadMetaRow(c, p, who, c.Now(), 0)
			})
			ask := r.leadAskOf(ch)
			if ask != nil {
				a.leadAskCard(c.Key("ask-"+ask.ID), p, r, ask)
			}
			pr := ch.PR
			if d != nil && d.PR != nil {
				pr = d.PR
			}
			if pr != nil && pr.Number > 0 {
				a.leadPRRow(c.Key("pr"), p, pr, leadCIFailed(ch))
			}
			says := ""
			switch {
			case d != nil && d.Says != nil:
				says = *d.Says
			case ch.LastReply != nil:
				says = *ch.LastReply
			}
			if says = strings.TrimSpace(says); says != "" {
				md := a.hdcMarkdown(p)
				ui.Column(c.Key("says")).FillWidth().Selectable().Children(func() {
					markdown.View(c.Key("md"), says, &md.note)
				})
			}
			// It waits, and what for can't be told from here: its chat can.
			if ch.State == "needs_you" && ch.Ask == nil && d != nil {
				ui.Row(c.Key("go")).FillWidth().Children(func() {
					if mgBtn(c, p, btnOpt{V: btnOutline, Label: i18n.T("lead.openThread", "Open")}).Clicked() {
						a.leadOpen(ch.Open)
					}
				})
			}
		})
	})
}

// leadCIFailed reports whether a stopped thread needs the user because its
// pull request's CI still fails after it was sent back to fix it.
func leadCIFailed(ch *api.LeadChild) bool {
	return ch.Phase == "ci_failed" && leadAtRest(ch.State)
}

func leadCIFailedText() string { return i18n.T("lead.ciFailed", "CI still fails") }

// leadPRHds is a thread's PR as the sidebar's rows have theirs.
func leadPRHds(v *api.LeadPR) hdsPR {
	return hdsPR{Number: v.Number, URL: v.URL, Title: v.Title, State: v.State, Draft: v.Draft, Branch: v.Branch, Base: v.Base, Checks: v.Checks, Mergeable: v.Mergeable}
}

// leadPRRow is the PR of the thread's branch: number, title, and what it
// waits for in its number's tint; a click opens it. failed says that its
// CI still fails.
func (a *App) leadPRRow(c *ui.Context, p *theme.Palette, v *api.LeadPR, failed bool) {
	a.leadPR(c, p, v, failed, true)
}

// leadPRChip is the row as wide as its words.
func (a *App) leadPRChip(c *ui.Context, p *theme.Palette, v *api.LeadPR) {
	a.leadPR(c, p, v, false, false)
}

func (a *App) leadPR(c *ui.Context, p *theme.Palette, v *api.LeadPR, failed, wide bool) {
	pr := leadPRHds(v)
	label := i18n.T("herdr.pr.open", "Open PR #{{number}}", "number", itoa(pr.Number))
	b := ui.ButtonBase(c).MinHeight(32).Padding(6.5, 9.75).Radius(8).Gap(6.5).AlignItems(ui.Center).Label(label).Tooltip(label)
	bd := p.Border
	if b.Hovered() {
		bd = p.Foreground.Alpha(.3)
	}
	if wide {
		b.FillWidth()
	} else {
		b.Shrink(1).MinWidth(0)
	}
	b.Border(1, fadeColor(b, "bd", bd, hoverDuration))
	b.Children(func() {
		ui.Icon(c.Key("ic"), artGIGitPullRequest).Size(13, 13).Shrink(0).TextColor(hdsPRTint(p, pr))
		hdsPRBadge(c, p, pr)
		t := ui.Text(c.Key("t"), pr.Title).FontSize(textSm).LineHeight(lhSm).TextColor(p.Foreground).
			Shrink(1).MinWidth(0).SingleLine().Ellipsis("…").TextAlign(ui.Start)
		if wide {
			t.Grow(1)
		}
		if failed {
			ui.Text(c.Key("ci"), leadCIFailedText()).FontSize(textXs).LineHeight(lhXs).TextColor(leadErrorColor(p)).SingleLine().Shrink(0)
		}
	})
	if b.Clicked() {
		openExternalWeb(pr.URL)
	}
}

// leadAskCard is what the thread asks, answered here: an approval with its
// buttons, a question (or the choice on an agent's screen) with its options
// one under another.
func (a *App) leadAskCard(c *ui.Context, p *theme.Palette, r *leadRef, k *api.LeadAsk) {
	st := &r.det
	st.draft(k)
	busy := st.busy != 0
	ui.Column(c).FillWidth().Gap(9.75).Padding(11, 11).Radius(10).Background(p.Card).Border(1, p.Border).Children(func() {
		if s := strings.TrimSpace(k.Title); s != "" {
			ui.Text(c.Key("title"), s).FontSize(13).LineHeight(1.4).FontWeight(600).TextColor(p.Foreground).TextAlign(ui.Start)
		}
		if s := strings.TrimSpace(k.Detail); s != "" {
			ui.Text(c.Key("why"), s).FontSize(textSm).LineHeight(1.5).TextColor(p.MutedForeground).TextAlign(ui.Start).Selectable()
		}
		if s := strings.TrimRight(k.Code, "\n "); strings.TrimSpace(s) != "" {
			ui.Scroll(c.Key("code")).MaxHeight(156).Radius(8).Border(1, lineSoft(p)).Background(p.Muted.Alpha(.55)).Children(func() {
				ui.Text(c, s).Font(theme.FontMono).FontSize(11.5).LineHeight(1.55).TextColor(p.Foreground.Alpha(.88)).Padding(7, 10).Selectable()
			})
		}
		if k.Source == "approval" {
			a.leadApprovalButtons(c, p, r, k)
			return
		}
		atOnce := leadAskAtOnce(k)
		written := false
		for i, q := range k.Questions {
			ui.Column(c.Key("q" + itoa(i))).FillWidth().Gap(6.5).Children(func() {
				if s := strings.TrimSpace(q.Question); s != "" {
					ui.Text(c.Key("q"), s).FontSize(13).LineHeight(1.45).FontWeight(500).TextColor(p.Foreground).TextAlign(ui.Start).Selectable()
				}
				own := false // an option takes the person's own words
				for j, o := range q.Options {
					n := j + 1
					if o.Kind == "text" {
						own = true
						a.leadAskOwn(c.Key("own"), p, r, k, i, n)
						continue
					}
					if !a.leadAskOption(c.Key("o"+itoa(n)), p, o, n, q.Multi, st.picks[i][n], busy, st.busy == n && atOnce) || busy {
						continue
					}
					switch {
					case atOnce:
						st.texts[i] = ""
						st.picks[i] = map[int]bool{n: true}
						an, _ := st.answers(k)
						a.leadAnswer(r, k, an, n)
					case q.Multi:
						st.picks[i][n] = !st.picks[i][n]
					default:
						st.picks[i], st.texts[i] = map[int]bool{n: true}, ""
					}
				}
				if q.Custom && !own {
					a.leadAskOwn(c.Key("own"), p, r, k, i, len(q.Options)+1)
				}
				written = written || strings.TrimSpace(st.texts[i]) != ""
			})
		}
		// One question with one answer needs no Submit, until words are
		// written for it.
		if !atOnce || written {
			an, ok := st.answers(k)
			ui.Row(c.Key("foot")).FillWidth().Justify(ui.End).Children(func() {
				if mgBtn(c, p, btnOpt{V: btnPrimary, Sm: true, Label: i18n.T("askUserQuestion.submit", "Submit"), Spin: st.busy == -1, Disabled: busy || !ok}).Clicked() && ok {
					a.leadAnswer(r, k, an, -1)
				}
			})
		}
	})
}

// leadApprovalButtons: Deny, the grant for the chat, Allow, the one filled
// button, as on the chat's own card.
func (a *App) leadApprovalButtons(c *ui.Context, p *theme.Palette, r *leadRef, k *api.LeadAsk) {
	busy := r.det.busy != 0
	opts := k.Questions[0].Options
	ui.Row(c.Key("foot")).FillWidth().Wrap().Justify(ui.End).GapX(6).GapY(6).AlignItems(ui.Center).Children(func() {
		for _, kind := range []string{"deny", "allow_always", "allow_once"} {
			for j, o := range opts {
				if o.Kind != kind {
					continue
				}
				v := map[string]string{"deny": "deny", "allow_always": "outline", "allow_once": "allow"}[kind]
				if v == "allow" && k.Danger {
					v = "danger"
				}
				if a.msgApprBtn(c, p, kind, v, leadOptionLabel(o), busy).Clicked() {
					a.leadAnswer(r, k, []api.LeadAnswer{{Selected: []int{j + 1}}}, j+1)
				}
			}
		}
	})
}

// leadAskOption is one option: its number (a check once ticked), the label,
// what it does under it.
func (a *App) leadAskOption(c *ui.Context, p *theme.Palette, o api.LeadAskOption, n int, multi, checked, disabled, spin bool) bool {
	return leadOptionRow(c, p, o, n, multi, checked, disabled, spin).Clicked() && !disabled
}

func leadOptionRow(c *ui.Context, p *theme.Palette, o api.LeadAskOption, n int, multi, checked, disabled, spin bool) ui.Element {
	label, _ := msgQRecommended(o.Label)
	b := ui.ButtonBase(c).FillWidth().Padding(7, 9).Radius(8).Gap(8).AlignItems(ui.Start).Label(label)
	bd := p.Border
	switch {
	case checked:
		bd = p.Foreground.Alpha(.8)
	case b.Hovered() && !disabled:
		bd = p.Foreground.Alpha(.3)
	}
	b.Border(1, fadeColor(b, "bd", bd, hoverDuration))
	if disabled {
		b.Cursor(ui.CursorNotAllowed)
		if !spin {
			b.Opacity(.6)
		}
	}
	mgPress(b, .985, b.Pressed() && !disabled)
	b.Children(func() { leadOptionWords(c, p, o, n, multi, checked, spin) })
	return b
}

// leadOptionWords is what stands in an option's row: its number, its label
// and what it does.
func leadOptionWords(c *ui.Context, p *theme.Palette, o api.LeadAskOption, n int, multi, checked, spin bool) {
	label, rec := msgQRecommended(o.Label)
	ui.Column(c.Key("n")).Size(18, 18.2).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		if spin {
			mcIconSwap(c, "spin", luLoaderCircle, 13, p.MutedForeground, 0, 0, 900*time.Millisecond)
		} else {
			msgQChip(c, p, n, multi, checked)
		}
	})
	ui.Column(c.Key("l")).Grow(1).Shrink(1).MinWidth(0).Gap(1.5).Children(func() {
		ui.Text(c.Key("t"), label).FontSize(13).LineHeight(1.4).FontWeight(500).TextColor(p.Foreground).TextAlign(ui.Start)
		if s := strings.TrimSpace(o.Description); s != "" {
			ui.Text(c.Key("d"), s).FontSize(textSm).LineHeight(1.45).TextColor(p.MutedForeground).TextAlign(ui.Start)
		}
		if rec {
			ui.Text(c.Key("rec"), i18n.T("askUserQuestion.recommended", "Recommended")).FontSize(textXs).LineHeight(lhXs).TextColor(p.MutedForeground.Alpha(.8)).TextAlign(ui.Start)
		}
	})
}

// leadAskOwn is the answer in the person's own words, numbered after the
// options: Enter sends it when it is the whole answer.
func (a *App) leadAskOwn(c *ui.Context, p *theme.Palette, r *leadRef, k *api.LeadAsk, i, n int) {
	leadOwnBox(c, p, &r.det, k, i, n, func() {
		if an, ok := r.det.answers(k); ok {
			a.leadAnswer(r, k, an, -1)
		}
	})
}

// leadOwnBox is leadAskOwn's box over a draft; send is Enter with something
// written.
func leadOwnBox(c *ui.Context, p *theme.Palette, st *leadDetailSt, k *api.LeadAsk, i, n int, send func()) {
	box, in, written := leadOwnRow(c, p, st, k, i, n, send)
	bd := p.Border
	switch {
	case written:
		bd = p.Foreground.Alpha(.8)
	case in.Focused():
		bd = p.Foreground.Alpha(.45)
	case box.Hovered():
		bd = p.Foreground.Alpha(.3)
	}
	box.Padding(0, 9).Border(1, fadeColor(box, "bd", bd, hoverDuration))
}

// leadOwnRow is the row without its edge: the number, and the field.
func leadOwnRow(c *ui.Context, p *theme.Palette, st *leadDetailSt, k *api.LeadAsk, i, n int, send func()) (box, in ui.Element, written bool) {
	q := k.Questions[i]
	busy := st.busy != 0
	before := st.texts[i]
	written = strings.TrimSpace(before) != ""
	enter := func() {
		if !busy && strings.TrimSpace(st.texts[i]) != "" {
			send()
		}
	}
	box = ui.Row(c).FillWidth().Gap(8).Radius(8).AlignItems(ui.Start)
	box.Children(func() {
		ui.Column(c.Key("n")).Padding(7, 0, 0, 0).Shrink(0).Children(func() { msgQChip(c, p, n, false, written) })
		if q.Secret {
			in = ui.TextInputBase(c.Key("own"), &st.texts[i]).Password().Height(32).Padding(0, 0)
		} else {
			in = ui.TextAreaBase(c.Key("own"), &st.texts[i]).Lines(1, 6).MinHeight(32).Padding(7, 0).
				OnTextKey(func(key ui.TextKey) bool {
					if key.Key != ui.KeyEnter || key.Mods != 0 || key.Composing() {
						return false
					}
					st.texts[i] = key.Text()
					if !q.Multi && st.picks[i] != nil {
						st.picks[i] = map[int]bool{}
					}
					enter()
					return true
				})
		}
		ph := i18n.T("herdr.prompt.typeSomething", "Type something")
		in.Placeholder(ph).Label(ph).Grow(1).Shrink(1).MinWidth(0).
			PlaceholderColor(p.MutedForeground).TextColor(p.Foreground).FontSize(13).LineHeight(1.4)
		if busy {
			in.Disabled(true)
		}
	})
	if st.texts[i] != before && !q.Multi {
		st.picks[i] = map[int]bool{} // one answer: the words
	}
	if q.Secret && in.Submitted() {
		enter()
	}
	return box, in, written
}
