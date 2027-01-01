package server

import (
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/inbox"
	"github.com/yetone/alma/server-go/internal/routetest"
)

type dailyRig struct {
	*inboxDaily
	t     *testing.T
	at    string
	blind bool
	memo  string
	clock time.Time
	said  int
	waits time.Duration
}

func newDailyRig(t *testing.T, clock string) *dailyRig {
	g := &dailyRig{t: t}
	g.goes(clock)
	g.inboxDaily = &inboxDaily{
		set:  func() (string, bool) { return g.at, !g.blind },
		kept: func() string { return g.memo },
		keep: func(v string) { g.memo = v },
		say:  func() { g.said++ },
		now:  func() time.Time { return g.clock },
		after: func(d time.Duration, _ func()) *time.Timer {
			g.waits = d
			return time.NewTimer(time.Hour)
		},
	}
	return g
}

func (g *dailyRig) goes(clock string) {
	g.t.Helper()
	at, err := time.ParseInLocation("01-02 15:04", clock, time.Local)
	if err != nil {
		g.t.Fatal(err)
	}
	g.clock = at.AddDate(2026, 0, 0)
}

// looks runs the timer at clock; want is how often it has spoken by then.
func (g *dailyRig) looks(clock string, want int) {
	g.t.Helper()
	g.goes(clock)
	g.look()
	if g.said != want {
		g.t.Fatalf("at %s it has spoken %d times, want %d (%q)", clock, g.said, want, g.memo)
	}
}

func TestInboxDaily(t *testing.T) {
	g := newDailyRig(t, "03-01 08:00")

	// Not set: nothing, and no timer.
	g.looks("03-01 08:00", 0)
	if g.waits != 0 || g.memo != "" {
		t.Fatal("a reminder nobody set waits", g.waits, g.memo)
	}

	// Once a day.
	g.at = "09:30"
	g.looks("03-01 08:01", 0)
	if g.waits != inboxDailyLook {
		t.Fatal("waits", g.waits)
	}
	g.looks("03-01 09:27", 0)
	if g.waits != 3*time.Minute {
		t.Fatal("waits", g.waits)
	}
	g.looks("03-01 09:30", 1)
	g.looks("03-01 09:35", 1)
	g.looks("03-01 23:59", 1)
	g.looks("03-02 09:29", 1)

	// The computer slept, or Alma was closed, at the time: when it is back.
	g.looks("03-02 11:10", 2)
	g.looks("03-02 11:15", 2)

	// Moved to a time that is past: from tomorrow on. Not past: today again.
	g.at = "08:00"
	g.looks("03-02 11:16", 2)
	g.looks("03-02 20:00", 2)
	g.at = "21:00"
	g.looks("03-02 20:01", 2)
	g.looks("03-02 21:00", 3)

	// Unreadable settings change nothing.
	g.blind = true
	g.looks("03-03 21:00", 3)
	if g.memo != "21:00 2026-03-02" {
		t.Fatal(g.memo)
	}
	g.blind = false
	g.looks("03-03 21:05", 4)

	// Off, and on again.
	g.at = ""
	g.looks("03-04 21:00", 4)
	g.at = "21:00"
	g.looks("03-04 21:01", 4)
	g.looks("03-05 21:00", 5)

	g.waits = 0
	g.stop()
	g.looks("03-06 21:00", 5)
	if g.waits != 0 {
		t.Fatal("waits after the stop")
	}
}

func TestClockTime(t *testing.T) {
	for in, want := range map[string]bool{"09:30": true, "0:00": true, "23:59": true, "24:00": false, "9:60": false, "": false, "off": false, "-1:00": false} {
		if _, _, ok := clockTime(in); ok != want {
			t.Errorf("%q: %v", in, ok)
		}
	}
}

// Old questions still wait; old replies are no news.
func TestInboxNews(t *testing.T) {
	now := time.UnixMilli(1_800_000_000_000)
	week := now.Add(-8 * 24 * time.Hour).UnixMilli()
	items := []inbox.Item{
		{Key: "a", Group: inbox.Decide, At: week}, {Key: "b", Group: inbox.Decide, At: now.UnixMilli(), Later: 1},
		{Key: "c", Group: inbox.Review, At: week}, {Key: "d", Group: inbox.Review, At: now.UnixMilli()},
		{Key: "e", Group: inbox.Review, At: now.UnixMilli(), Seen: true},
	}
	if d, r := inboxNews(items, now); d != 1 || r != 1 || len(items) != 5 || items[2].Key != "c" {
		t.Fatal(d, r, items)
	}
}

// Phones show the setting only for a computer that has it.
func TestInboxDailyIsKnown(t *testing.T) {
	g := newInboxRig(t)
	if routetest.Obj(t, g.reg, "GET", "/api/inbox", "", 200).Val("daily") != true {
		t.Fatal("the list does not say it")
	}
}
