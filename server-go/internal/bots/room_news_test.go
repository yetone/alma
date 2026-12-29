package bots

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// newsHost is a fakeHost with one piece of news, for bot.
type newsHost struct {
	*fakeHost
	bot  string
	has  atomic.Bool
	told atomic.Int32
}

func (h *newsHost) MemberNews(_, botID string) (string, func()) {
	if botID != h.bot || !h.has.Load() {
		return "", nil
	}
	return "[p1 stopped]", func() { h.told.Add(1); h.has.Store(false) }
}

// newsFixture is a room whose designer has news.
func newsFixture(t *testing.T) (*groupFixture, *newsHost) {
	g := soloFixture(t)
	h := &newsHost{fakeHost: g.host, bot: g.des.ID}
	h.has.Store(true)
	g.orch.Attach(h)
	return g, h
}

func (g *groupFixture) wake(t *testing.T) {
	t.Helper()
	if there, err := g.orch.WakeMember(g.ctx, g.room.ThreadID, g.des.ID); !there || err != nil {
		t.Fatal(there, err)
	}
}

// News wakes its member alone, with no triage call, and what it says is
// posted, also after so many bot posts that talk is cut off. Told, a wake
// that comes to nothing starts no turn.
func TestRoomNewsWakesOnlyItsMember(t *testing.T) {
	g, h := newsFixture(t)
	g.host.human("go")
	for i := range roomHardLoopCap + 1 {
		g.host.PostRoomMessage(g.ctx, g.room.ThreadID, fmt.Sprint("talk ", i), &BotAuthorMeta{BotID: g.dev.ID, Slug: g.dev.Slug, Name: g.dev.Name}, nil, "bot-room")
	}
	before := len(g.posts())
	g.set(func(f *fakeHost) {
		g.designs(f, func(StartBotTurnOpts, <-chan struct{}) (string, string) { return "Merged and released.", "" })
	})
	g.wake(t)
	g.waitDesigns(t, 1)
	g.settle(t)
	if got := g.posts(); len(got) != before+1 || got[before].text != "Merged and released." {
		t.Fatalf("posts %q", postTexts(got[before:]))
	}
	turn := g.turns()[0]
	if turn.BotID != g.des.ID || !strings.HasPrefix(turn.UserText, "[p1 stopped]") || !strings.Contains(turn.EphemeralContext, roomNewsWhy) {
		t.Fatalf("turn %+v", turn)
	}
	g.wake(t)
	g.settle(t)
	if n := len(g.turnsOf(g.des.ID)); n != 1 || h.told.Load() != 1 {
		t.Fatalf("%d turns, told %d times", n, h.told.Load())
	}
}

// Silence is an answer too. A turn that fails is tried again, and given up
// when it keeps failing.
func TestRoomNewsFailedTurns(t *testing.T) {
	for _, c := range []struct{ fails, wakes, turns int }{{0, 1, 1}, {1, 1, 2}, {100, 2, 3}} {
		g, h := newsFixture(t)
		var n atomic.Int32
		g.set(func(f *fakeHost) {
			g.designs(f, func(StartBotTurnOpts, <-chan struct{}) (string, string) {
				if int(n.Add(1)) <= c.fails {
					return "", "the stream broke"
				}
				return "(no output)", ""
			})
		})
		for i := range c.wakes {
			if i > 0 {
				waitForCondition(t, 5*time.Second, func() bool { return n.Load() == 2 })
				g.settle(t)
			}
			g.wake(t)
		}
		waitForCondition(t, 5*time.Second, func() bool { return h.told.Load() == 1 })
		g.settle(t)
		if int(n.Load()) != c.turns {
			t.Errorf("%d failures: %d turns, want %d", c.fails, n.Load(), c.turns)
		}
	}
}

// A pause keeps the news for later; the owner's Stop is the end of it; the
// owner asking somebody else does not touch the turn.
func TestRoomNewsCutOff(t *testing.T) {
	yes := true
	for name, c := range map[string]struct {
		cut  func(g *groupFixture)
		told int32
	}{
		"pause": {func(g *groupFixture) {
			_, _ = g.orch.UpdateRoom(g.ctx, g.room.ThreadID, UpdateRoomInput{Paused: &yes})
		}, 0},
		"stop":  {func(g *groupFixture) { g.orch.StopRoom(g.room.ThreadID) }, 1},
		"other": {nil, 1},
	} {
		g, h := newsFixture(t)
		release := make(chan struct{})
		g.set(func(f *fakeHost) {
			f.smallFn = gateFn(`{"responseMode":"me"}`, `{"actionable": false, "reason": "-"}`)
			g.designs(f, func(_ StartBotTurnOpts, stop <-chan struct{}) (string, string) {
				select {
				case <-release:
					return "It is released.", ""
				case <-stop:
					return "cut", ""
				}
			})
		})
		g.wake(t)
		g.waitDesigns(t, 1)
		if c.cut == nil {
			g.owner(t, "@"+g.dev.Slug+" what time is it?")
			close(release)
		} else {
			c.cut(g)
		}
		g.settle(t)
		posts := 0
		for _, p := range postTexts(g.posts()) {
			if p == "It is released." {
				posts++
			}
		}
		if h.told.Load() != c.told || (posts == 1) != (c.cut == nil) || len(g.turnsOf(g.des.ID)) != 1 {
			t.Errorf("%s: told %d, posts %d, %d turns", name, h.told.Load(), posts, len(g.turnsOf(g.des.ID)))
		}
	}
}

// A paused room's member is left alone; one that was turned off or removed,
// or whose room is gone, is not there.
func TestWakeMemberNotThere(t *testing.T) {
	g, _ := newsFixture(t)
	yes, off := true, false
	if _, err := g.orch.UpdateRoom(g.ctx, g.room.ThreadID, UpdateRoomInput{Paused: &yes}); err != nil {
		t.Fatal(err)
	}
	g.wake(t)
	g.settle(t)
	if _, err := g.orch.Registry.UpdateBot(g.ctx, g.dev.ID, UpdateBotInput{Enabled: &off}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.orch.RemoveMember(g.ctx, g.room.ThreadID, g.des.ID); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{{g.room.ThreadID, g.dev.ID}, {g.room.ThreadID, g.des.ID}, {"gone", DefaultBotID}} {
		if there, err := g.orch.WakeMember(g.ctx, c[0], c[1]); there || err != nil {
			t.Errorf("%v: there %v, %v", c, there, err)
		}
	}
	if len(g.turns()) != 0 {
		t.Fatalf("turns of %v", g.started())
	}
}

func TestRoomPromptSaysHerdrIsFollowed(t *testing.T) {
	g := newGroupFixture(t)
	p := g.orch.buildRoomPromptContext(g.ctx, g.room, g.des, "", nil)
	for _, want := range []string{"alma herdr new", "end your turn", "no polling"} {
		if !strings.Contains(p, want) {
			t.Errorf("no %q in the room prompt", want)
		}
	}
}
