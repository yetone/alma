package server

import (
	"context"
	"slices"

	"github.com/yetone/alma/server-go/internal/board"
	"github.com/yetone/alma/server-go/internal/herdr"
	"github.com/yetone/alma/server-go/internal/inbox"
	"github.com/yetone/alma/server-go/internal/lead"
)

// What the user was done with in the inbox stays there to be read again, under
// all that waits. Only what was in the inbox: a row is kept as it leaves, for
// whatever reason it does, so none of the ways to read a chat has to tell.

const (
	// inboxPastMax is how many of them the clients get.
	inboxPastMax = 100
	// inboxPastBegan is the meta key of an inbox that has begun to keep them.
	inboxPastBegan = "past"
)

// inboxNow is what one look saw.
type inboxNow struct {
	items   []inbox.Item
	pasts   []inbox.Past
	events  map[string]inbox.Event
	marks   map[string]inbox.Mark
	panes   map[string]*herdr.InboxPane
	threads map[string]*inboxThread
	leads   map[string]string
	cards   map[string]*board.Waiting // those that wait
	made    func(key string) *inbox.Item
	at      int64
}

// listed are the keys of the last look's rows.
func (b *inboxHub) listed() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	keys := make([]string, len(b.items))
	for i := range b.items {
		keys[i] = b.items[i].Key
	}
	return keys
}

// left keeps the rows that are no longer in the list and gives all that may
// still be read again, the last first.
func (b *inboxHub) left(ctx context.Context, n *inboxNow) ([]inbox.Item, error) {
	b.mu.Lock()
	before := b.items
	b.mu.Unlock()
	live := map[string]bool{}
	for i := range n.items {
		live[n.items[i].Key] = true
	}
	var gone []inbox.Past
	for i := range before {
		it := &before[i]
		// Work that its agent took up again was not dealt with.
		if live[it.Key] || (it.Kind == "card" || it.Kind == "pr") && n.busy(it.Key) || n.made(it.Key) == nil {
			continue
		}
		gone = append(gone, inbox.Past{Key: it.Key, Kind: it.Kind, At: it.At, Preview: it.Preview, Left: n.at})
	}
	oldest := n.at - inboxGone.Milliseconds()
	if !b.blind && b.store.Meta(ctx, inboxPastBegan) == "" {
		// What was read before this inbox kept any.
		for key, e := range n.events {
			at := max(e.At, n.marks[key].Read)
			if p := lead.ParseRef(key); p != nil && n.threads[p.ThreadID] != nil {
				at = max(at, n.threads[p.ThreadID].readAt)
			}
			if live[key] || e.Preview == "" || !slices.Contains([]string{"finished", "failed", "read"}, e.State) || at < oldest {
				continue
			}
			kind := "reply"
			if e.State == "failed" {
				kind = "failed"
			}
			gone = append(gone, inbox.Past{Key: key, Kind: kind, At: e.At, Preview: e.Preview, Left: at})
		}
		if err := b.store.SetMeta(ctx, inboxPastBegan, "1"); err != nil {
			return nil, err
		}
	}
	pasts := n.pasts
	if len(pasts) > 0 && pasts[len(pasts)-1].Left < oldest {
		if err := b.store.DropPasts(ctx, oldest); err != nil {
			return nil, err
		}
	}
	if len(gone) > 0 {
		for _, p := range gone {
			if err := b.store.SetPast(ctx, p); err != nil {
				return nil, err
			}
		}
		var err error
		if pasts, err = b.store.Pasts(ctx); err != nil {
			return nil, err
		}
	}
	var out []inbox.Item
	for _, p := range pasts {
		if len(out) == inboxPastMax || p.Left < oldest {
			break
		}
		if live[p.Key] || n.leads[p.Key] != "" {
			continue
		}
		it := n.made(p.Key)
		if it == nil || it.Pane != "" && n.panes[it.Pane].Up != "" {
			continue
		}
		it.Group, it.Kind, it.At, it.Preview = inbox.Read, p.Kind, p.At, p.Preview
		it.Later, it.ReadAt, it.Back = 0, p.Left, n.back(p.Key)
		out = append(out, *it)
	}
	return out, nil
}

// busy is whether the chat of a row is at work, or waits for an answer.
func (n *inboxNow) busy(key string) bool {
	e := n.events[key]
	return e.State == "working" || e.State == "blocked"
}

// back is whether the row can be put back (again).
func (n *inboxNow) back(key string) bool {
	p := inboxRef(key)
	switch p.Kind {
	case "card":
		return n.cards[p.ThreadID] != nil
	case "alma":
		if n.threads[p.ThreadID].archived {
			return false
		}
	}
	at, _ := n.events[key].Unread()
	// A choice on its screen that the user didn't want to answer.
	put := n.events[key].State == "blocked" && n.marks[key].Dismissed != ""
	return at > 0 || put || !n.busy(key)
}

// again makes the row of a chat that left the inbox one to put back: what it
// said last may not be known any more.
func (b *inboxHub) again(ctx context.Context, key string) error {
	e, err := b.store.Event(ctx, key)
	if err != nil || e.State != "" && e.State != "old" {
		return err
	}
	pasts, err := b.store.Pasts(ctx)
	if err != nil {
		return err
	}
	for _, p := range pasts {
		if p.Key == key && inboxRef(key).Kind != "card" {
			return b.store.SetEvent(ctx, inbox.Event{Key: key, State: "read", At: p.At, Preview: p.Preview})
		}
	}
	return nil
}
