package app

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// A click no longer lands on the sidebar row that just slid under the
// pointer, as in T3Code (#23517): a thread that a reply takes to the top,
// or one arriving or leaving above, moves every row under it by a row, and
// a click already on its way opened the neighbour. A row that something
// other than the user moved ignores the pointer's clicks for a moment.

// ux21ShiftDelay is how long a row that moved ignores clicks: a click
// already on its way as the row slid in lands within it.
const ux21ShiftDelay = 500 * time.Millisecond

// ux21OwnFor is how long after the user's own change the rows' moves are
// theirs: a delete's smoke and fold close the rows up over 750ms.
const ux21OwnFor = ux21ShiftDelay + sbmoSmokeLife + sbmoBatchMaxStagger*sbmoBatchStagger

type ux21Shift struct {
	rows    map[string]ux21RowAt
	inputAt time.Time // the user's last own change to the rows
	own     bool      // one is pending: inputAt is the next frame's time
}

// ux21RowAt is where a row last stood, in the window and in its list's
// content, and when it last moved.
type ux21RowAt struct {
	screen, content float32
	movedAt         time.Time
}

// ux21OwnMove marks the moves of the next moment as the user's own: the
// row under a thread they deleted, opened or sent to slides up or down
// because they asked.
func (a *App) ux21OwnMove() { a.sb.shift.own = true }

// ux21Shifted reports whether a click on row, the thread id's row in the
// list ls (nil for one that doesn't scroll), is to be dropped: it slid
// under the pointer an instant ago. Call it before the row's Clicked.
func (a *App) ux21Shifted(c *ui.Context, row ui.Element, ls *ui.ListState, id string) bool {
	b := row.Bounds()
	if b.H <= 0 {
		return false
	}
	s := &a.sb.shift
	if s.rows == nil {
		s.rows = map[string]ux21RowAt{}
	}
	off := float32(0)
	if all := &a.rcRoot().rc.all; all.side != nil {
		off = all.scroll.Y // rc_allhosts.go
	} else if ls != nil {
		off = float32(ls.Offset())
	}
	now := c.Now()
	if s.own {
		s.inputAt, s.own = now, false
	}
	at := ux21RowAt{screen: b.Y, content: b.Y + off}
	p, ok := s.rows[id]
	switch {
	case !ok:
		s.rows[id] = at
		return false
	// Moved by half a row or more both on screen (not a scroll) and in
	// the list (not the list holding its rows in place as some arrive
	// above): a nudge leaves the row the pointer aimed at under it.
	case 2*abs32f(at.screen-p.screen) >= b.H && 2*abs32f(at.content-p.content) >= b.H:
		at.movedAt = now
		if now.Sub(s.inputAt) < ux21OwnFor {
			at.movedAt = time.Time{}
		}
		s.rows[id] = at
	case at.screen != p.screen && at.content == p.content, at.content != p.content && at.screen == p.screen:
		p.screen, p.content = at.screen, at.content // a scroll, or the list holding the row
		s.rows[id] = p
	}
	p = s.rows[id]
	if p.movedAt.IsZero() || now.Sub(p.movedAt) >= ux21ShiftDelay {
		return false
	}
	// Only the pointer's clicks: Enter on a focused row is aimed at it.
	_, _, over := row.PointerPosition()
	return over
}

func abs32f(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}
