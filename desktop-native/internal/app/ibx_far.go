package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// The inboxes of the user's other computers, in this one's list: one place to
// look at, whichever computer the work runs on. Each remembered computer that
// is connected is asked for its own inbox and says when that changes; what is
// done to a row is done on the row's computer.
//
// A chat of a coding agent can be in the inbox of every computer that shows
// it: it is listed once, from the computer it runs on (InboxOpen.Mesh).

// ibxAwayFor is how long a computer is out of reach before its rows say so:
// a link that is redialled is back before that.
var ibxAwayFor = 15 * time.Second

// ibxFeed is another computer's inbox.
type ibxFeed struct {
	host, base string
	client     *api.Client
	stop       context.CancelFunc // while it is followed

	data           *api.Inbox
	rev            float64
	getting, again bool

	down time.Time // out of reach since, zero while it answers
	away bool      // and for long enough to say so
}

// ibxSrc is one computer's list in the merged one.
type ibxSrc struct {
	host string
	v    *api.Inbox
	away bool
}

// ibxKeyOn is a row's key in this app: that of another computer starts with
// the computer.
func ibxKeyOn(host, key string) string {
	if host == "" || host == herdr.LocalHostID {
		return key
	}
	return host + "|" + key
}

// ibxHostID is a row's computer as the registry has it.
func ibxHostID(host string) string { return cmp.Or(host, herdr.LocalHostID) }

// ---- Following them ----

// ibxFarSync follows the computers that are connected now, and lets go of
// the others: what they last said stays, to be looked at.
func (a *App) ibxFarSync() {
	s := &a.ibx
	if a.rc.parent != nil || a.rc.dock || a.hds.reg == nil {
		return
	}
	st := a.hds.reg.State()
	if !st.Ready {
		return
	}
	on := a.ibxOn()
	there := map[string]bool{}
	for i := range st.Hosts {
		h := &st.Hosts[i]
		if !h.Remote || !on {
			continue
		}
		there[h.ID] = true
		if h.Status != nil && h.Status.State == herdr.TunnelReady {
			a.ibxFollow(h.ID)
		} else if f := s.far[h.ID]; f != nil {
			f.halt()
			a.ibxFeedDown(f)
		}
	}
	for id, f := range s.far {
		if !there[id] {
			f.halt()
			delete(s.far, id)
		}
	}
}

// halt stops following a computer.
func (f *ibxFeed) halt() {
	if f.stop != nil {
		f.stop()
		f.stop = nil
	}
}

func (a *App) ibxFollow(id string) {
	s := &a.ibx
	base := bdRemoteBase(id)
	if base == "" {
		return
	}
	f := s.far[id]
	if f != nil && f.stop != nil && f.base == base {
		return
	}
	if f == nil {
		f = &ibxFeed{host: id}
		if s.far == nil {
			s.far = map[string]*ibxFeed{}
		}
		s.far[id] = f
	}
	f.halt()
	ctx, stop := context.WithCancel(a.ctx)
	f.base, f.client, f.stop, f.rev = base, api.NewClient(base), stop, -1
	f.client.Remote = true
	go a.ibxFeedRun(ctx, f, f.client)
}

// ibxFeedRun reads a computer's inbox and listens for its changes until ctx
// is done, over again with a longer wait each time it doesn't answer. One
// from before the inbox is left alone.
func (a *App) ibxFeedRun(ctx context.Context, f *ibxFeed, c *api.Client) {
	wait := time.Second
	for ctx.Err() == nil {
		rctx, cancel := context.WithTimeout(ctx, ibxTimeout)
		v, err := c.Inbox(rctx)
		cancel()
		var ae *api.Error
		if errors.As(err, &ae) && ae.Status == 404 {
			return
		}
		if err == nil {
			wait = time.Second
			took := make(chan struct{}) // before the socket's first word, which is told from it
			a.onUI(func() {
				if ctx.Err() == nil {
					f.rev = -1 // it counts from its own start
					a.ibxFeedTake(f, c, v)
					a.redrawAll()
				}
				close(took)
			})
			select {
			case <-took:
			case <-ctx.Done():
				return
			}
			sctx, over := context.WithCancel(ctx)
			sock := &api.Socket{URL: c.WSURL("/ws/inbox")}
			sock.OnEvent = func(ev api.Event) { a.onUI(func() { a.ibxFeedEvent(f, c, ev) }) }
			sock.OnClose = func(error) { over() }
			sock.Run(sctx)
			over()
		}
		if ctx.Err() != nil {
			return
		}
		a.onUI(func() {
			if ctx.Err() == nil {
				a.ibxFeedDown(f)
			}
		})
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
			wait = min(wait*2, time.Minute)
		}
	}
}

// ibxFeedDown notes that a computer doesn't answer, and says so on its rows
// when it still doesn't in a while.
func (a *App) ibxFeedDown(f *ibxFeed) {
	if !f.down.IsZero() {
		return
	}
	at := time.Now()
	f.down = at
	time.AfterFunc(ibxAwayFor, func() {
		a.onUI(func() {
			if f.down.Equal(at) {
				f.away = true
				a.redrawAll()
			}
		})
	})
}

func (a *App) ibxFeedEvent(f *ibxFeed, c *api.Client, ev api.Event) {
	if ev.Type != "inbox_changed" || f.client != c {
		return
	}
	var d struct {
		Rev float64 `json:"rev"`
	}
	if json.Unmarshal(ev.Data, &d) == nil && d.Rev <= f.rev && !f.getting {
		return
	}
	a.ibxFeedFetch(f)
}

// ibxFeedFetch reads a computer's inbox again; one read at a time, and one
// more after it when something changed meanwhile.
func (a *App) ibxFeedFetch(f *ibxFeed) {
	c := f.client
	if f.stop == nil || f.data == nil {
		return // the first read is on its way
	}
	if f.getting {
		f.again = true
		return
	}
	f.getting = true
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, ibxTimeout)
		v, err := c.Inbox(ctx)
		cancel()
		a.onUI(func() {
			again := f.again
			f.getting, f.again = false, false
			if err == nil {
				a.ibxFeedTake(f, c, v)
			}
			if again {
				a.ibxFeedFetch(f)
			}
			a.redrawAll()
		})
	}()
}

// ibxFeedTake keeps the list a computer answered with, its rows marked as
// that computer's.
func (a *App) ibxFeedTake(f *ibxFeed, c *api.Client, v *api.Inbox) {
	if v == nil || f.client != c || v.Rev < f.rev {
		return
	}
	for _, items := range [][]api.InboxItem{v.Items, v.Read} {
		for i := range items {
			it := &items[i]
			it.Host, it.Key = f.host, ibxKeyOn(f.host, it.Key)
			for j := range it.Asks {
				it.Asks[j].Host = f.host
			}
			if it.Seen {
				delete(a.ibx.looked, it.Key)
			}
		}
	}
	f.data, f.rev, f.down, f.away = v, v.Rev, time.Time{}, false
	a.ibxReadShown()
}

// ---- By computer ----

// ibxAway is whether a row's computer can't be reached: the row can only be
// looked at.
func (a *App) ibxAway(host string) bool {
	if host == "" {
		return false
	}
	f := a.ibx.far[host]
	return f == nil || f.away
}

// ibxClient is what answers for a row's computer, nil while nothing does.
func (a *App) ibxClient(host string) *api.Client {
	if host == "" {
		return a.client
	}
	if f := a.ibx.far[host]; f != nil && !f.away {
		return f.client
	}
	return nil
}

// ibxStill is whether c is still what answers for the computer.
func (a *App) ibxStill(host string, c *api.Client) bool {
	if host == "" {
		return a.client == c
	}
	f := a.ibx.far[host]
	return f != nil && f.client == c
}

// ibxTook keeps the list a computer answered an action with.
func (a *App) ibxTook(host string, c *api.Client, v *api.Inbox) {
	if host == "" {
		a.ibxTake(c, v)
	} else if f := a.ibx.far[host]; f != nil {
		a.ibxFeedTake(f, c, v)
	}
}

func (a *App) ibxFetchOf(host string) {
	if host == "" {
		a.ibxFetch()
	} else if f := a.ibx.far[host]; f != nil {
		a.ibxFeedFetch(f)
	}
}

// ---- One list ----

// ibxAll is every computer's inbox as one, nil until one has said.
func (a *App) ibxAll() *api.Inbox {
	s := &a.ibx
	src := a.ibxSources()
	switch {
	case len(src) == 0:
		s.from, s.all, s.copies = nil, nil, nil
	case len(src) == 1 && src[0].host == "":
		s.from, s.all, s.copies = nil, src[0].v, nil
	case s.from == nil || !slices.Equal(src, s.from):
		s.from = src
		s.all, s.copies = ibxMerge(src)
	}
	return s.all
}

// ibxSources are the lists there are: this computer's, then the others' in
// the order they are remembered.
func (a *App) ibxSources() (src []ibxSrc) {
	s := &a.ibx
	if s.data != nil {
		src = append(src, ibxSrc{v: s.data})
	}
	if len(s.far) == 0 || a.hds.reg == nil {
		return src
	}
	for _, h := range a.hds.reg.State().Hosts {
		if f := s.far[h.ID]; f != nil && f.data != nil {
			src = append(src, ibxSrc{h.ID, f.data, f.away})
		}
	}
	return src
}

// ibxMerge puts the lists together in the order each has by itself, with an
// agent's chat once: from the computer it runs on while that one answers,
// also when it has nothing to say about the chat; else from one that does.
// copies are the rows left out for that, by chat.
func ibxMerge(src []ibxSrc) (all *api.Inbox, copies map[string][]*api.InboxItem) {
	home := map[string]int{}
	for i, x := range src {
		if _, ok := home[x.v.Core]; !ok && x.v.Core != "" && !x.away {
			home[x.v.Core] = i
		}
	}
	type pick struct{ src, rank int }
	from := map[string]pick{}
	each := func(fn func(i int, it *api.InboxItem, past bool)) {
		for i, x := range src {
			for j := range x.v.Items {
				fn(i, &x.v.Items[j], false)
			}
			for j := range x.v.Read {
				fn(i, &x.v.Read[j], true)
			}
		}
	}
	each(func(i int, it *api.InboxItem, _ bool) {
		m := it.Open.Mesh
		if m == "" {
			return
		}
		core, _, _ := strings.Cut(m, "|")
		p := pick{i, 1}
		if h, ok := home[core]; ok {
			p = pick{h, 0}
		} else if src[i].away {
			if p.rank = 3; src[i].v.Core == core {
				p.rank = 2
			}
		}
		if had, ok := from[m]; !ok || p.rank < had.rank {
			from[m] = p
		}
	})
	all, copies = &api.Inbox{}, map[string][]*api.InboxItem{}
	each(func(i int, it *api.InboxItem, past bool) {
		if m := it.Open.Mesh; m != "" && from[m].src != i {
			t := *it
			t.Twin = true
			copies[m] = append(copies[m], &t)
			return
		}
		if past {
			all.Read = append(all.Read, *it)
		} else {
			all.Items = append(all.Items, *it)
		}
	})
	slices.SortStableFunc(all.Items, ibxOrder)
	slices.SortStableFunc(all.Read, func(x, y api.InboxItem) int { return cmp.Compare(y.ReadAt, x.ReadAt) })
	return all, copies
}

// ibxOrder is the servers' own (server-go inbox.Sort): what waits for an
// answer, the oldest first; then what is to be read, the newest first, with
// what was looked at already below.
func ibxOrder(x, y api.InboxItem) int {
	rank := func(it *api.InboxItem) int {
		switch {
		case it.Group == ibxDecide:
			return 0
		case !it.Seen:
			return 1
		}
		return 2
	}
	if c := cmp.Compare(rank(&x), rank(&y)); c != 0 {
		return c
	}
	if x.Group == ibxDecide {
		return cmp.Compare(x.At, y.At)
	}
	return cmp.Compare(y.At, x.At)
}

// ibxOfMesh is the row on show of an agent's chat, whichever computer has it.
func (a *App) ibxOfMesh(mesh string) *api.InboxItem {
	v := a.ibxAll()
	if v == nil || mesh == "" {
		return nil
	}
	for i := range v.Items {
		if v.Items[i].Open.Mesh == mesh {
			return &v.Items[i]
		}
	}
	return nil
}

// ibxNamed is what stands for the row key names on its own computer: that
// row, the one shown for the same chat, or the one left out when none is.
func (a *App) ibxNamed(key string) *api.InboxItem {
	if it := a.ibxItem(key); it != nil {
		return it
	}
	for mesh, cs := range a.ibx.copies {
		for _, t := range cs {
			if t.Key != key {
				continue
			}
			if it := a.ibxOfMesh(mesh); it != nil {
				return it
			}
			if t.Group == ibxPast {
				return nil
			}
			return t
		}
	}
	return nil
}

// ibxTwins are the same chat's rows on the other computers that answer.
func (a *App) ibxTwins(it *api.InboxItem) (twins []api.InboxItem) {
	if it.Open.Mesh == "" {
		return nil
	}
	a.ibxAll()
	for _, t := range a.ibx.copies[it.Open.Mesh] {
		if t.Key != it.Key && !a.ibxAway(t.Host) {
			twins = append(twins, *t)
		}
	}
	return twins
}

// ibxWith is items and their twins: what is dealt with in one place is dealt
// with in all.
func (a *App) ibxWith(items []api.InboxItem) []api.InboxItem {
	out := slices.Clone(items)
	for i := range items {
		out = append(out, a.ibxTwins(&items[i])...)
	}
	return out
}

// ibxSwap follows the open row when its chat is shown from another computer
// now: the one it runs on came back, or went away.
func (a *App) ibxSwap(it *api.InboxItem) {
	s := &a.ibx
	was := s.cur
	if d := s.det[ibxDetKey(was.Key, "")]; d != nil && s.det[ibxDetKey(it.Key, "")] == nil {
		s.det[ibxDetKey(it.Key, "")] = &ibxDet{d: d.d, at: -1, used: d.used} // on show until its own is read
	}
	for i := range min(len(was.Asks), len(it.Asks)) {
		old, k := ibxDraftKey(&was.Asks[i]), &it.Asks[i]
		if d := s.drafts[old]; d != nil && d.busy == 0 && was.Asks[i].ID == k.ID {
			delete(s.drafts, old)
			d.ref = k.Ref
			s.drafts[ibxDraftKey(k)] = d
		}
	}
	if s.keep[was.Key] {
		a.ibxKeepUnread(it.Key)
	}
	s.sel, s.cur = it.Key, *it
}
