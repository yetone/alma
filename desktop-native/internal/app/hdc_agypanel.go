package app

import (
	"context"
	"slices"
	"time"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// What agy draws for a command of its own (/skills, /usage) is under its
// input box and nowhere else, and what Codex answers to one of its (/status,
// /mcp) is over its box or in its place: the chat shows it below the
// command, read from the pane's screen while it is up.

// hdcAgyPanelFor is how long the chat follows a panel: /usage fills in once
// it has loaded.
var hdcAgyPanelFor = time.Minute

// hdcShownReader is what finds, on pane's screen, what the agent shows for
// the command message types; nil when the chat leaves that to the terminal.
func hdcShownReader(ps *hdcPaneSt, pane herdr.ChatPane, message string) func(screen string) string {
	switch {
	case pane.AgyLocalCommand(message) != "":
		return herdr.AgyPanel
	case pane.CodexLocalCommand(message) != "":
		before := ps.codexRest
		return func(screen string) string { return herdr.CodexShown(before, screen, message) }
	}
	return nil
}

// noteCodexRest keeps the screen a message to Codex is sent to, which tells
// what it puts there for the message from what was there. With a panel of
// its own up it is the one before: a panel leaves the talk as it was.
func (ps *hdcPaneSt) noteCodexRest() {
	if ps.slashAgent() != "codex" {
		return
	}
	if screen := ps.screenTap(ps.sel.Backend, ps.sel.Pane.ID).shown(); herdr.CodexAtRest(screen) {
		ps.codexRest = screen
	}
}

// hdcAgyTookTurn: the agent took the command for a message, so the chat
// follows it as one: a turn started, or the person's message is in the transcript.
func hdcAgyTookTurn(before, after string, old, now []herdr.ChatItem) bool {
	if before != "working" && before != "blocked" && after == "working" {
		return true
	}
	last := func(items []herdr.ChatItem) string {
		for i := len(items) - 1; i >= 0; i-- {
			if it := &items[i]; it.Kind == herdr.KindUser && !it.OnTerminal {
				return it.ID
			}
		}
		return ""
	}
	return last(now) != last(old)
}

// hdcAgyPanelWatch puts what the agent shows for the echo id under it, as
// shown finds it on the screen, until the panel closes, the next message is
// sent or hdcAgyPanelFor is over. session is the pane and session the
// command went to. On the UI thread.
func (a *App) hdcAgyPanelWatch(ps *hdcPaneSt, id, session string, shown func(screen string) string) {
	ctx, cancel := context.WithTimeout(context.Background(), hdcAgyPanelFor)
	ps.panelStop = cancel
	sub := ps.screenTap(ps.sel.Backend, ps.sel.Pane.ID).join(hdcScreenAskPoll)
	go func() {
		defer cancel()
		defer sub.leave()
		seen := false
		for {
			read, ok := sub.next(ctx)
			if !ok {
				return
			}
			if read.err != nil {
				continue
			}
			panel := shown(read.screen)
			if panel == "" {
				if seen {
					return
				}
				continue
			}
			seen = true
			a.updateIf(func() bool {
				if p := ps.sel.Pane; ctx.Err() != nil || p.ID+"\x00"+p.SessionID != session {
					return false
				}
				i := slices.IndexFunc(ps.echoes, func(e herdr.LocalCommandEcho) bool { return e.ID == id })
				if i < 0 || ps.echoes[i].Output == panel {
					return false
				}
				ps.echoes = slices.Clone(ps.echoes)
				ps.echoes[i].Output = panel
				return true
			})
		}
	}()
}
