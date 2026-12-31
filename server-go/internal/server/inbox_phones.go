package server

// The phones' side of the inbox while their app is shut: the number on the
// icon, and the notifications of what was answered or read on this computer
// (mobilepush.Sender.Inbox). It is said when the inbox changes and there is
// something to correct on a phone, not on every change.

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/inbox"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/mobilepush"
)

const (
	// inboxPhonesWait gathers what is answered one after the other.
	inboxPhonesWait = 6 * time.Second
	// inboxPhonesDesk is how long a number that only grew waits while the user
	// is at this computer, where they see it.
	inboxPhonesDesk = time.Minute
	// inboxPhonesKeep is how long a push that a phone may have missed is
	// repeated in the next, and what a phone was told is remembered.
	inboxPhonesKeep = 24 * time.Hour
	// inboxSkew keeps what was said of a newer ask in the same chat, on a
	// phone whose clock is a little behind.
	inboxSkew = 2 * time.Second
)

type inboxPhones struct {
	send   func(ctx context.Context, count int, gone []mobilepush.Gone) bool
	atDesk func() bool
	after  func(d time.Duration, f func()) *time.Timer

	mu    sync.Mutex
	told  map[string]int64 // ref -> when a phone was last told of it
	gone  []mobilepush.Gone
	left  int // how often something left, and what of it the phones know
	knows int
	began bool
	count int
	said  int // the number the phones have; -1 unknown
	timer *time.Timer
}

func newInboxPhones(s *Server) *inboxPhones {
	return &inboxPhones{said: -1, told: map[string]int64{}, atDesk: s.atDesk, after: time.AfterFunc,
		send: func(ctx context.Context, count int, gone []mobilepush.Gone) bool {
			return s.Push != nil && s.Push.Inbox(ctx, count, gone)
		}}
}

// pushed hears every push that went out, Go's and Node's.
func (p *inboxPhones) pushed(frame *jsonx.Object) {
	refs := mobilepush.Told(frame)
	if len(refs) == 0 {
		return
	}
	now := time.Now().UnixMilli()
	p.mu.Lock()
	defer p.mu.Unlock()
	for r, at := range p.told {
		if now-at > inboxPhonesKeep.Milliseconds() {
			delete(p.told, r)
		}
	}
	for _, r := range refs {
		p.told[r] = now
	}
}

// inboxStands is what each chat in the list is there for: the asks by id, or
// its reply, and since when.
func inboxStands(items []inbox.Item) map[string]map[string]int64 {
	out := map[string]map[string]int64{}
	put := func(ref, what string, at int64) {
		if out[ref] == nil {
			out[ref] = map[string]int64{}
		}
		out[ref][what] = at
	}
	for i := range items {
		it := &items[i]
		if it.Later > 0 {
			continue // put off: out of the way on the phone too
		}
		if it.Group == inbox.Review {
			put(it.Key, "", it.At)
		}
		for _, a := range it.Asks {
			put(a.Ref, a.ID, a.At)
		}
	}
	return out
}

// changed compares the list with the one before it. blind: the terminals
// could not be seen, so their rows are not gone, only out of sight.
func (p *inboxPhones) changed(before, after []inbox.Item, blind bool) {
	was, is := inboxStands(before), inboxStands(after)
	decide, _, _ := inbox.Counts(after)
	now := time.Now().UnixMilli()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.count = decide
	if !p.began {
		// What a phone was told before this start is not known any more.
		p.began = true
		for ref := range is {
			p.told[ref] = now
		}
	}
	for ref, asked := range was {
		if blind && strings.HasPrefix(ref, "herdr:") || p.told[ref] == 0 {
			continue
		}
		over, since := false, int64(0)
		for what := range asked {
			if _, still := is[ref][what]; !still {
				over = true
			}
		}
		for what, at := range is[ref] {
			if _, had := asked[what]; !had && (since == 0 || at < since) {
				since = at
			}
			if _, had := asked[what]; had {
				over = false // something it was told of still waits
			}
		}
		if !over {
			continue
		}
		at := now
		if since > 0 {
			at = since - inboxSkew.Milliseconds()
		} else {
			delete(p.told, ref)
		}
		p.leftLocked(ref, at, now)
	}
	if p.left != p.knows || p.count != p.said {
		p.waitLocked(inboxPhonesWait)
	}
}

func (p *inboxPhones) leftLocked(ref string, at, now int64) {
	kept := p.gone[:0]
	for _, g := range p.gone {
		if g.Ref != ref && now-g.At <= inboxPhonesKeep.Milliseconds() {
			kept = append(kept, g)
		}
	}
	p.gone = append(kept, mobilepush.Gone{Ref: ref, At: at})
	p.left++
}

func (p *inboxPhones) waitLocked(d time.Duration) {
	if p.timer != nil {
		p.timer.Stop()
	}
	p.timer = p.after(d, p.say)
}

func (p *inboxPhones) say() {
	desk := p.atDesk()
	p.mu.Lock()
	if p.left == p.knows && p.count == p.said {
		p.mu.Unlock()
		return
	}
	if desk && p.left == p.knows && p.said >= 0 && p.count > p.said {
		p.waitLocked(inboxPhonesDesk)
		p.mu.Unlock()
		return
	}
	count, left, gone := p.count, p.left, slices.Clone(p.gone)
	p.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if !p.send(ctx, count, gone) {
		return // no phone that follows, or no relay: the next change tries again
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.said, p.knows = count, left
}

func (p *inboxPhones) stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.timer != nil {
		p.timer.Stop()
	}
}
