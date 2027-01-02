package app

import (
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// hdsSplitSnoozedRef works on a private copy, without the list memo.
func hdsSplitSnoozedRef(list []herdr.Conversation, nowMs int64) (snoozed, rest []herdr.Conversation) {
	type item struct {
		rows   []herdr.Conversation
		sendAt int64
	}
	var snz []item
	for _, cv := range list {
		if cv.Under != "" && cv.Pane.IsSnoozed(nowMs) {
			for i := range list {
				if list[i].Tab.ID == cv.Tab.ID {
					list[i].Under = ""
				}
			}
		}
	}
	for _, u := range hdsUnitsRef(list) {
		if _, sr := hdsUnitSnooze(u, nowMs); sr != nil {
			snz = append(snz, item{u.rows(), sr.SendAt})
		} else {
			rest = append(rest, u.rows()...)
		}
	}
	slices.SortStableFunc(snz, func(a, b item) int { return int(a.sendAt - b.sendAt) })
	for _, it := range snz {
		snoozed = append(snoozed, it.rows...)
	}
	return snoozed, rest
}

// hdsDeepList is a copy of rows that shares nothing they can be changed by.
func hdsDeepList(rows []herdr.Conversation) []herdr.Conversation {
	out := slices.Clone(rows)
	for i := range out {
		if sr := out[i].Pane.ScheduledResume; sr != nil {
			c := *sr
			out[i].Pane.ScheduledResume = &c
		}
	}
	return out
}

func sameRowsEqual(a, b []herdr.Conversation) bool {
	return len(a) == len(b) && (len(a) == 0 || reflect.DeepEqual(a, b))
}

func sameUnitsEqual(a, b []hdsUnit) bool {
	return len(a) == len(b) && (len(a) == 0 || reflect.DeepEqual(a, b))
}

// TestHdsListMemoMatches walks two apps through the same changes, a few
// frames after each: one keeps every step of the list (hds_listmemo.go), the
// other works each out anew every time. They agree at every frame, and
// nothing the kept steps share is ever written to.
func TestHdsListMemoMatches(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	base := time.Date(2026, 12, 20, 23, 0, 0, 0, time.Local)
	hits := 0
	for feed := range 1500 {
		kept, ref := &App{}, &App{}
		now := base
		var list, was []herdr.Conversation
		var pins []string
		var groups map[string]herdr.ThreadGroup
		tab, unread := "", false
		newList := func() {
			list = hdsUnitsFeed(r)
			for i := range list {
				list[i].Unread = r.Intn(3) == 0
				if r.Intn(12) == 0 {
					list[i].Pane.ScheduledResume = &herdr.PaneScheduledResume{SendAt: now.UnixMilli() + int64(r.Intn(7200_000)) - 1800_000}
				}
			}
			was = hdsDeepList(list)
		}
		newList()
		for step := range 14 {
			switch r.Intn(9) {
			case 0:
				newList()
			case 1:
				pins = nil
				for range r.Intn(3) {
					if id := fmt.Sprintf("t%d", r.Intn(12)); !slices.Contains(pins, id) {
						pins = append(pins, id)
					}
				}
			case 2:
				groups = map[string]herdr.ThreadGroup{}
				for range r.Intn(6) {
					groups[fmt.Sprintf("t%d", r.Intn(12))] = herdr.ThreadGroup{ID: fmt.Sprintf("g%d", r.Intn(2))}
				}
			case 3:
				tab = fmt.Sprintf("t%d", r.Intn(12))
			case 4:
				unread = !unread
			case 5:
				now = now.Add(time.Duration(r.Intn(70)) * time.Minute)
			}
			ms := now.UnixMilli()

			// As it was: every step worked out from copies.
			own := hdsDeepList(list)
			wSnoozed, wRest := hdsSplitSnoozedRef(own, ms)
			wUrgent := hdsUrgent(wRest)
			wNeeds := hdsTabsOf(wRest, wUrgent)
			wPinned, wList := hdsSplitPinned(pins, wRest)
			wShown := wList
			if unread {
				wShown = hdsUnreadOf(wList, tab)
			}
			wWorking, wSettled := ref.hdsSectionUnits("", wShown, wUrgent, tab, groups)
			wTimes := hdsByTimeGroupedUnits(slices.Clone(wSettled), groups, now)

			split := kept.hds.lists.split.of(list, ms)
			parts := kept.hds.lists.pins.of(split.rest, pins)
			shown := parts.rest
			if unread {
				shown = kept.hds.lists.shown.of(parts.rest, tab)
			}
			before := kept.hds.lists.sec
			secs := kept.hdsSectionUnitsKept("", shown, split.urgent, tab, groups)
			if before.ok && len(secs.settled) > 0 && sameList(before.settled, secs.settled) {
				hits++
			}
			times := kept.hds.lists.times.of(secs.settled, groups, hdsDayKeyOf(now), ms)

			fail := func(what string) {
				t.Fatalf("feed %d step %d: %s differs", feed, step, what)
			}
			switch {
			case !sameRowsEqual(split.snoozed, wSnoozed):
				fail("snoozed")
			case !sameRowsEqual(split.rest, wRest):
				fail("the rest")
			case !sameRowsEqual(split.urgent, wUrgent), !sameRowsEqual(split.needs, wNeeds):
				fail("Needs you")
			case split.needUnits != len(hdsUnits(wNeeds)):
				fail("Needs you's count")
			case !sameRowsEqual(parts.pinned, wPinned), !sameRowsEqual(parts.rest, wList):
				fail("pinned")
			case parts.done != hdsDoneUnread(wList):
				fail("the finished count")
			case !sameRowsEqual(shown, wShown):
				fail("shown")
			case !sameUnitsEqual(secs.working, wWorking):
				fail("Working")
			case kept.hds.pinTab != ref.hds.pinTab, kept.hds.pinSec != ref.hds.pinSec:
				fail("where the open one is held")
			}
			for sec := range wTimes {
				if !sameUnitsEqual(times.secs[sec], wTimes[sec]) {
					fail(fmt.Sprint("time section ", sec))
				}
			}
			doneID, doneTime := "", int64(0)
			for _, cv := range hdsQueue(wList) {
				if cv.Pane.AgentStatus == herdr.StatusDone {
					doneID, doneTime = cv.RowID(), cv.Time
					break
				}
			}
			if parts.doneID != doneID || parts.doneTime != doneTime {
				fail("the newest finished one")
			}
			if !reflect.DeepEqual(list, was) {
				fail("the list given, written to: it")
			}
		}
	}
	if hits < 5000 {
		t.Fatalf("the sections were kept %d times only", hits)
	}
}

// TestHdsListKeepsStill builds the whole list again and again with nothing
// changed: every step is the one kept, and none of what is shared changes.
func TestHdsListKeepsStill(t *testing.T) {
	l := newHdsCullList(t, 110, hdsCullMargin)
	m := &l.a.hds.lists
	before := *m
	type copies struct {
		split, pinned, rest []herdr.Conversation
		working, settled    []hdsUnit
	}
	snap := func() copies {
		return copies{hdsDeepList(m.split.list), hdsDeepList(m.pins.pinned), hdsDeepList(m.pins.rest),
			slices.Clone(m.sec.working), slices.Clone(m.sec.settled)}
	}
	was := snap()
	grid := l.a.hds.scrub.grid
	if len(was.settled) == 0 || len(was.working) == 0 || !l.a.hds.scrub.on {
		t.Fatalf("the list has %d settled units, %d working, scrubber %v", len(was.settled), len(was.working), l.a.hds.scrub.on)
	}
	for i := range 40 {
		l.tt.Scroll(140, 400, 0, float32(20*(i%5)-30))
		l.tt.Invalidate()
		l.tt.Frame()
		if !sameList(m.split.list, before.split.list) || !sameList(m.pins.rest, before.pins.rest) ||
			!sameList(m.sec.settled, before.sec.settled) || !sameList(m.sec.working, before.sec.working) {
			t.Fatalf("frame %d: a step was worked out again with nothing changed", i)
		}
		if !l.a.hds.scrub.on {
			t.Fatalf("frame %d: the scrubber went", i)
		}
	}
	if !reflect.DeepEqual(was, snap()) {
		t.Fatal("what the steps share was written to")
	}
	if !reflect.DeepEqual(grid, l.a.hds.scrub.grid) {
		t.Fatal("the scrubber's grid changed")
	}
	// A change is seen at once.
	l.pane(3)["agent_status"] = "blocked"
	l.changed()
	if sameList(m.split.list, before.split.list) || len(m.split.urgent) != len(before.split.urgent)+1 {
		t.Fatalf("an agent that asks is not under Needs you: %d waiting, %d before", len(m.split.urgent), len(before.split.urgent))
	}
}
