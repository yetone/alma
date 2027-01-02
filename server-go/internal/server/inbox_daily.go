package server

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/inbox"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

// The inbox's daily reminder (docs/inbox.md): once a day, at the time the
// user set (general.inboxReminder, "HH:MM"; none unless they did), how much
// waits in the inbox. The desktop app is told by a frame on /ws/threads and
// shows a card, the phones get a push while nobody is at this computer.
// Nothing is said of an empty inbox.

const (
	inboxReminder = "inbox_reminder"
	// inboxDailyMeta keeps "<HH:MM> <the day it was last done with>".
	inboxDailyMeta = "reminder"
	// inboxDailyLook is the longest the clock isn't looked at while a
	// reminder is set: a timer stands still while the computer sleeps.
	inboxDailyLook = 5 * time.Minute
	// inboxOld is when a reply is no news any more: the lists fold it away.
	inboxOld = 7 * 24 * time.Hour
	// inboxDailyStart is how long after the start one that is due waits: the
	// terminals aren't known before.
	inboxDailyStart = time.Minute
)

type inboxDaily struct {
	// set is the time, "" for none; known is false while it can't be read.
	set   func() (at string, known bool)
	kept  func() string
	keep  func(string)
	say   func()
	now   func() time.Time
	after func(d time.Duration, f func()) *time.Timer

	mu     sync.Mutex
	timer  *time.Timer
	closed bool
}

func (b *inboxHub) newDaily() *inboxDaily {
	return &inboxDaily{
		set:  b.reminderTime,
		kept: func() string { return b.store.Meta(context.Background(), inboxDailyMeta) },
		keep: func(v string) { _ = b.store.SetMeta(context.Background(), inboxDailyMeta, v) },
		say:  b.remind, now: time.Now, after: time.AfterFunc,
	}
}

// reminderTime is the setting; an inbox the user doesn't show reminds of
// nothing.
func (b *inboxHub) reminderTime() (at string, known bool) {
	db := b.s.DB()
	if db == nil {
		return "", false
	}
	o := storedSettings(context.Background(), db)
	if o == nil {
		return "", false
	}
	g, ok := jsonx.AsObject(o.Val("general"))
	if !ok {
		return "", true
	}
	if hidden, ok := g.Val("hiddenFeatures").([]any); ok {
		for _, f := range hidden {
			if f == "inbox" {
				return "", true
			}
		}
	}
	at, _ = g.Val("inboxReminder").(string)
	return at, true
}

// clockTime reads "HH:MM".
func clockTime(s string) (hour, minute int, ok bool) {
	h, m, ok := strings.Cut(strings.TrimSpace(s), ":")
	if !ok {
		return 0, 0, false
	}
	hour, err1 := strconv.Atoi(h)
	minute, err2 := strconv.Atoi(m)
	return hour, minute, err1 == nil && err2 == nil && hour >= 0 && hour < 24 && minute >= 0 && minute < 60
}

// look speaks when it is time, and waits for the next time.
func (d *inboxDaily) look() {
	if d.due() {
		d.say()
	}
}

func (d *inboxDaily) due() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return false
	}
	at, known := d.set()
	if !known {
		d.waitLocked(inboxDailyLook)
		return false
	}
	kept := d.kept()
	hour, minute, ok := clockTime(at)
	if !ok {
		d.waitLocked(0)
		if kept != "" { // set again, it starts anew
			d.keep("")
		}
		return false
	}
	now := d.now()
	today, next := now.Format(time.DateOnly), time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, now.Location())
	passed := !now.Before(next)
	if passed {
		next = time.Date(now.Year(), now.Month(), now.Day()+1, hour, minute, 0, 0, now.Location())
	}
	d.waitLocked(max(min(next.Sub(now), inboxDailyLook), time.Second))
	was, done, _ := strings.Cut(kept, " ")
	if was != at { // set to a time that is past today: from tomorrow on
		if done = "-"; passed {
			done = today
		}
		d.keep(at + " " + done)
		return false
	}
	if !passed || done == today {
		return false
	}
	d.keep(at + " " + today)
	return true
}

func (d *inboxDaily) waitLocked(wait time.Duration) {
	if d.timer != nil {
		d.timer.Stop()
		d.timer = nil
	}
	if wait > 0 && !d.closed {
		d.timer = d.after(wait, d.look)
	}
}

// changed is told of every change of the settings.
func (d *inboxDaily) changed(wait time.Duration) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.waitLocked(wait)
}

func (d *inboxDaily) stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = true
	d.waitLocked(0)
}

// remind says how much waits. The desktop app also has the inboxes of the
// computers it is connected to, so it is told even when nothing waits here.
func (b *inboxHub) remind() {
	ctx, cancel := context.WithTimeout(context.Background(), inboxLookTime)
	defer cancel()
	b.look(ctx)
	b.mu.Lock()
	decide, review := inboxNews(b.items, time.Now())
	b.mu.Unlock()
	if b.s.Threads != nil {
		o := jsonx.NewObject()
		o.Set("decide", float64(decide))
		o.Set("review", float64(review))
		_ = b.s.Threads.Broadcast(ctx, inboxReminder, json.RawMessage(jsonx.Marshal(o)), nil)
	}
	if decide+review > 0 && b.s.Push != nil && !b.s.atDesk() {
		b.s.Push.Reminder(ctx, decide, review)
	}
}

// inboxNews counts what waits, without the replies the lists fold away as
// old.
func inboxNews(items []inbox.Item, now time.Time) (decide, review int) {
	old := now.Add(-inboxOld).UnixMilli()
	decide, review, _ = inbox.Counts(slices.DeleteFunc(slices.Clone(items), func(it inbox.Item) bool {
		return it.Group == inbox.Review && it.At < old
	}))
	return decide, review
}

// inboxSettingsWritten has the reminder read its time again.
func (s *Server) inboxSettingsWritten() {
	if s.inbox != nil {
		s.inbox.daily.changed(inboxLookWait)
	}
}
