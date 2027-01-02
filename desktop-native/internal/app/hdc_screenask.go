package app

import (
	"context"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// hdcScreenAskEffect watches the screen for a question the agent doesn't
// report itself blocked on: Claude Code's own dialogs ("Teach auto mode
// about your environment?") and pi's ask-user extensions leave the pane
// idle or working, so the prompt banner never came up and the chat showed
// nothing to answer (Discord: melvin0713_nnm, heliar0352).
func (a *App) hdcScreenAskEffect(sel *hdcSel, ps *hdcPaneSt) {
	pane := sel.Pane
	dep := pane.ID + "|" + pane.Agent + "|" + pane.AgentStatus
	tap := ps.screenTap(sel.Backend, pane.ID)
	if pane.AgentStatus != "blocked" {
		ps.refused = false
	}
	if pane.Agent == "agy" && pane.AgentStatus == "blocked" {
		// Blocked while its input box is up: an Alma on another computer
		// from before the agy fix judged it (herdr.InputBoxShows). What the
		// screen showed before it was blocked is no answer; the watch below
		// says anew (only on the change: this runs every frame).
		if e := ps.effects["screen-ask"]; e == nil || e.dep != dep {
			ps.screenAsk = false
		}
		ps.effect("screen-ask", dep, func(ctx context.Context) {
			sub := tap.join(hdcScreenAskPoll)
			defer sub.leave()
			for ctx.Err() == nil {
				box, ask := false, false
				read, ok := sub.next(ctx)
				if !ok {
					return
				}
				if screen, err := read.screen, read.err; err == nil {
					box = herdr.InputBoxShows(screen)
					// A dialog of agy's own that its transcript never
					// mentions (the quota limit's "Add AI credits / Switch
					// model / Not now"): the question is up, though the
					// chat ends in the person's message and reads as at work.
					ask = !box && hdcScreenAsks(screen)
				} else if ctx.Err() != nil {
					return
				}
				a.updateIf(func() bool { // a redraw only when the answer changed
					changed := false
					if ctx.Err() == nil && ps.boxShows != box {
						ps.boxShows = box
						changed = true
					}
					if ctx.Err() == nil && ps.screenAsk != ask {
						ps.screenAsk = ask
						changed = true
					}
					return changed
				})
			}
		})
		return
	}
	ps.boxShows = false
	// Blocked, the screen is watched too: the chat may not hold the call it
	// waits on (yetone/alma-releases#963, an agent started with hc run
	// claude), and its last word, the person's message, read as at work.
	if pane.Agent == "" {
		ps.screenAsk = false
		ps.effect("screen-ask", dep, func(context.Context) {})
		return
	}
	ps.effect("screen-ask", dep, func(ctx context.Context) {
		sub := tap.join(hdcScreenAskPoll)
		defer sub.leave()
		for ctx.Err() == nil {
			ask := false
			read, ok := sub.next(ctx)
			if !ok {
				return
			}
			if screen, err := read.screen, read.err; err == nil {
				ask = hdcScreenAsks(screen)
			} else if ctx.Err() != nil {
				return
			}
			a.updateIf(func() bool { // a redraw only when the answer changed
				if ctx.Err() == nil && ps.screenAsk != ask {
					ps.screenAsk = ask
					return true
				}
				return false
			})
		}
	})
}

// hdcScreenAskPoll is how often the question watch reads the screen (at
// least: the status line's reads, when more often, come too).
var hdcScreenAskPoll = 1500 * time.Millisecond

// hdcScreenAsks: the screen ends in a choice the banner can answer.
func hdcScreenAsks(screen string) bool {
	return herdr.ScreenDialog(screen) && herdr.ParsePrompt(herdr.PromptStripAnsi(screen)) != nil
}

var hdcaChevronLeft = lucide(`<path d="m15 18-6-6 6-6"></path>`)

// hdcPromptField is a field's row: its name, then its value at the end,
// ‹ Mixed › with both ways to turn it, or a plain value (true) that a click
// on the row turns.
func (a *App) hdcPromptField(c *ui.Context, p *theme.Palette, ps *hdcPaneSt, prompt *herdr.PendingPrompt, index int) {
	o := prompt.Options[index]
	pr := &ps.prompt
	fg, bg := p.Foreground.Alpha(.8), ui.Transparent
	at := hdcPromptKbRow(pr) == index // the agent's cursor, or the row ↑/↓ moved to
	if at {
		fg, bg = p.Foreground, p.Foreground.Alpha(.045)
	}
	line := ui.Row(c).FillWidth().MinHeight(touchDim(34, 52)).AlignItems(ui.Center).Gap(6.5).Radius(6.5).Padding(0, 4.875, 0, 0)
	if at && pr.kbScroll {
		line.ScrollIntoView()
		pr.kbScroll = false
	}
	line.Background(bg).Transition(colorFade(hoverDuration)).Children(func() {
		row := ui.ButtonBase(c.Key("name")).Grow(1).MinWidth(0).AlignSelf(ui.Stretch).AlignItems(ui.Center).Padding(4.875, 9.75).Label(o.Label)
		if touchMode() {
			row.MinWidth(touchTarget).MinHeight(touchTarget).Radius(radiusMd)
			pickerHighlight(row, p, row.Hovered())
		}
		row.Children(func() {
			if touchMode() {
				// Stack the value with its name so it cannot push either
				// arrow out of a narrow pane.
				ui.Column(c).Grow(1).MinWidth(0).Children(func() {
					ui.Text(c, o.Label).FontSize(15).TextColor(fg).FillWidth().TextAlign(ui.Start)
					ui.Text(c, o.Value).FontSize(13).TextColor(p.MutedForeground).FillWidth().TextAlign(ui.Start)
				})
			} else {
				ui.Text(c, o.Label).FontSize(13.5).TextColor(fg).Grow(1).MinWidth(0).TextAlign(ui.Start)
			}
		})
		if row.Clicked() {
			a.hdcPromptCycle(ps, index, prompt, "right")
		}
		arrow := func(key string, icon *ui.SVG, dir string) {
			if !o.Cycles {
				return
			}
			if hdcPromptIcon(c.Key(key), p, icon, dir).Clicked() {
				a.hdcPromptCycle(ps, index, prompt, dir)
			}
		}
		arrow("left", hdcaChevronLeft, "left")
		if !touchMode() {
			ui.Text(c, o.Value).FontSize(12.5).TextColor(p.MutedForeground).Shrink(0)
		}
		arrow("right", hdciChevronRight, "right")
	})
}

// hdcPromptCycle turns a field's value: the cursor to its row, then ←/→;
// a Free field (agy's Effort) turns from wherever the cursor is.
func (a *App) hdcPromptCycle(ps *hdcPaneSt, index int, seen *herdr.PendingPrompt, dir string) {
	gen, sel := ps.prompt.gen, ps.sel
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		now := a.hdcPromptConfirm(ctx, ps, gen, seen)
		if now == nil {
			return
		}
		steps, ok := now.StepsTo(now.RowOfOption(index))
		if index < len(now.Options) && now.Options[index].Free {
			steps, ok = 0, true
		}
		if !ok {
			return
		}
		_ = sel.Backend.SendKeys(ctx, sel.Pane.ID, append(herdr.MoveKeys(steps), dir)...)
		hdcSleep(ctx, 300*time.Millisecond)
		a.hdcPromptReread(ctx, ps, gen)
	}()
}

// hdcPromptEsc dismisses the question, if it is still the one on screen.
func (a *App) hdcPromptEsc(ps *hdcPaneSt, seen *herdr.PendingPrompt) {
	gen, sel := ps.prompt.gen, ps.sel
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if a.hdcPromptConfirm(ctx, ps, gen, seen) == nil {
			return
		}
		if err := sel.Backend.SendKeys(ctx, sel.Pane.ID, "esc"); err != nil {
			return
		}
		for _, d := range []time.Duration{150, 450} {
			if !hdcSleep(ctx, d*time.Millisecond) {
				return
			}
			cur, ok := a.hdcPromptRereadPrompt(ctx, ps, gen)
			if ok && (cur == nil || !herdr.IsSameAsk(cur, seen)) {
				return
			}
		}
	}()
}
