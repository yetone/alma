package app

// The inbox (docs/inbox.md): one place for what waits for the user and what
// is there to read, from Alma's chats, the agents in Herdr and the bots. The
// server says what is in it and when a row goes; this file keeps its list and
// which row is open, and sends what the user does. ibx_list.go draws the
// sidebar, ibx_page.go the open row, ibx_keys.go is the keyboard.

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

const (
	ibxRoute = "/inbox"

	ibxDecide = "decide"
	ibxReview = "review"
	ibxPast   = "read" // dealt with, kept a week to look back at

	ibxSeenFor = time.Second        // open this long, a reply was read
	ibxOldFor  = 7 * 24 * time.Hour // a reply this old waits under Earlier
	ibxDetMax  = 60
	ibxTimeout = 20 * time.Second
)

// The list's parts, in its order.
const (
	ibxSecDecide = iota
	ibxSecReview
	ibxSecOlder
	ibxSecLater
	ibxSecPast
	ibxSecs
)

type ibxState struct {
	data *api.Inbox  // this computer's; ibxAll is every computer's
	cl   *api.Client // whose data it is
	off  *api.Client // one that has no inbox
	rev  float64
	err  string

	getting, again bool
	daily          bool // the daily reminder waits for the list

	// The other computers', and one list of all (ibx_far.go).
	far    map[string]*ibxFeed
	from   []ibxSrc
	all    *api.Inbox
	copies map[string][]*api.InboxItem

	// gone are rows hidden while what was done to them is on its way.
	gone map[string]int

	sel       string        // the open row
	cur       api.InboxItem // as it last was
	at        int           // its place in the list
	picked    bool          // the user opened it, not the list
	elsewhere bool          // it went, and not by the user's hand here
	shownAt   time.Time
	want      string          // opened once it is back (undo)
	keep      map[string]bool // stays unread when left
	// looked is how a row was when the server was told it was looked at.
	looked map[string]string

	open  [ibxSecs]int8 // 1 unfolded, -1 folded, 0 as it starts
	folds sbFoldSet
	lines []ibxLine // the list as it was last built

	det    map[string]*ibxDet
	detSeq int
	drafts map[string]*leadDetailSt
	ask    int  // which of the row's asks
	q      int  // which of its questions the digits answer
	see    int  // the answer a digit picked, to bring into sight
	own    bool // the box for the user's own words takes the keys
	typing bool // it has them
	blur   bool // and gives them back

	later     bool // the Later menu
	laterPres presence
	ctx       *ibxCtx
	ctxShown  ibxCtx
	ctxPres   presence

	list   ui.ListState
	scroll ui.ScrollState
	reader ui.ScrollState

	adopted bool
}

// ibxCtx is a row's own menu.
type ibxCtx struct {
	key   string
	x, y  float32
	later bool // showing when to bring it back
}

// ibxDet is what a row's chat was asked and last said.
type ibxDet struct {
	d    *api.InboxDetail
	at   float64 // the row's time when it was read
	err  string
	busy bool
	used int
}

// ibxOn is whether there is an inbox to show: this computer's server has
// one, and Features to show has it on.
func (a *App) ibxOn() bool {
	r := a.rcRoot()
	if !r.featOn(featInbox) || r.gd1IsClientOnly() {
		return false
	}
	return r.client == nil || r.ibx.off != r.client
}

// ibxShown is whether the window shows the inbox.
func (a *App) ibxShown() bool { return a.rcRoot().cvRoute() == ibxRoute }

// ---- The list ----

// ibxFetch reads the inbox again; one read at a time, and one more after it
// when something changed meanwhile.
func (a *App) ibxFetch() {
	s, c := &a.ibx, a.client
	if c == nil || a.rc.dock || a.rc.parent != nil || s.off == c {
		return
	}
	if s.getting {
		s.again = true
		return
	}
	s.getting = true
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, ibxTimeout)
		v, err := c.Inbox(ctx)
		cancel()
		a.onUI(func() {
			s.getting = false
			again := s.again
			s.again = false
			switch {
			case a.client != c:
				again = true
			case err != nil:
				var ae *api.Error
				if errors.As(err, &ae) && ae.Status == 404 {
					s.off, again = c, false // a server from before the inbox
				}
				s.err = leadErrText(err)
			default:
				a.ibxTake(c, v)
			}
			if again {
				a.ibxFetch()
			} else if s.daily {
				s.daily = false
				a.ibxDaily()
			}
			a.redrawAll()
		})
	}()
}

// ibxConnected starts over with a server that was just connected: its
// revisions count from its own start.
func (a *App) ibxConnected() {
	a.ibx.rev = -1
	a.ibxFetch()
	a.ibxFarSync()
}

// ibxTake keeps the list a server answered with.
func (a *App) ibxTake(c *api.Client, v *api.Inbox) {
	s := &a.ibx
	if v == nil || a.client != c || v.Rev < s.rev && s.cl == c {
		return
	}
	s.data, s.cl, s.rev, s.err = v, c, v.Rev, ""
	for i := range v.Items {
		if v.Items[i].Seen {
			delete(s.looked, v.Items[i].Key)
		}
	}
	if v.Adopt && !s.adopted {
		a.ibxAdopt(c)
	}
	a.ibxReadShown()
}

// ibxOnEvent reads the list again when the server says it changed.
func (a *App) ibxOnEvent(ev api.Event) {
	if a.rc.parent != nil {
		return
	}
	switch ev.Type {
	case "inbox_reminder":
		a.ibx.daily = true // said once the list is in (ibx_daily.go)
		a.ibxFetch()
		return
	case "inbox_changed":
	default:
		return
	}
	var d struct {
		Rev float64 `json:"rev"`
	}
	if json.Unmarshal(ev.Data, &d) == nil && a.ibx.cl == a.client && d.Rev <= a.ibx.rev && !a.ibx.getting {
		return
	}
	a.ibxFetch()
}

// ibxAdopt hands over the chats this app kept as unread before there was an
// inbox. The server takes the recent ones, once.
func (a *App) ibxAdopt(c *api.Client) {
	var keys []string
	for id, on := range a.unread {
		if on {
			keys = append(keys, "alma:"+id)
		}
	}
	if len(keys) == 0 {
		return
	}
	a.ibx.adopted = true
	slices.Sort(keys)
	keys = keys[:min(len(keys), 200)]
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, ibxTimeout)
		defer cancel()
		v, err := c.InboxAdopt(ctx, keys)
		a.updateIf(func() bool {
			if err != nil {
				a.ibx.adopted = false // asked again on the next read
				return false
			}
			a.ibxTake(c, v)
			return true
		})
	}()
}

// ibxItem is a row by its key, of those that wait for the user.
func (a *App) ibxItem(key string) *api.InboxItem {
	v := a.ibxAll()
	if v == nil || key == "" {
		return nil
	}
	for i := range v.Items {
		if it := &v.Items[i]; it.Key == key {
			return it
		}
	}
	return nil
}

// ibxAny is a row by its key, one already read too.
func (a *App) ibxAny(key string) *api.InboxItem {
	if it := a.ibxItem(key); it != nil {
		return it
	}
	if v := a.ibxAll(); v != nil {
		for i := range v.Read {
			if it := &v.Read[i]; it.Key == key {
				return it
			}
		}
	}
	return nil
}

// ibxSecOf is the part of the list a row is in.
func ibxSecOf(it *api.InboxItem, now int64) int {
	switch {
	case it.Group == ibxPast:
		return ibxSecPast
	case it.Later > 0:
		return ibxSecLater
	case it.Group == ibxDecide:
		return ibxSecDecide
	case now-int64(it.At) > ibxOldFor.Milliseconds():
		return ibxSecOlder
	}
	return ibxSecReview
}

// ibxLists sorts the rows into the list's parts, without those on their way
// out, each in the server's order.
func ibxLists(v *api.Inbox, gone map[string]int, now int64) (secs [ibxSecs][]*api.InboxItem) {
	if v == nil {
		return secs
	}
	for i := range v.Items {
		it := &v.Items[i]
		if gone[it.Key] > 0 {
			continue
		}
		s := ibxSecOf(it, now)
		secs[s] = append(secs[s], it)
	}
	for i := range v.Read {
		secs[ibxSecPast] = append(secs[ibxSecPast], &v.Read[i])
	}
	return secs
}

// ibxFolded: Earlier, Later and Read start folded.
func (s *ibxState) folded(sec int) bool {
	if s.open[sec] != 0 {
		return s.open[sec] < 0
	}
	return sec >= ibxSecOlder
}

// ibxRows are the rows on show, which the arrows walk.
func (a *App) ibxRows() (rows []*api.InboxItem) {
	for sec, items := range ibxLists(a.ibxAll(), a.ibx.gone, nowMs()) {
		if !a.ibx.folded(sec) {
			rows = append(rows, items...)
		}
	}
	return rows
}

// ibxLive are the rows of those that still wait for the user: what the inbox
// opens by itself.
func ibxLive(rows []*api.InboxItem) []*api.InboxItem {
	if i := slices.IndexFunc(rows, func(it *api.InboxItem) bool { return it.Group == ibxPast }); i >= 0 {
		return rows[:i]
	}
	return rows
}

// ibxBadge is the tab's count: what waits for a decision, or hdsBadgeDot when
// there is only something new to read.
func (a *App) ibxBadge() int {
	r := a.rcRoot()
	secs := ibxLists(r.ibxAll(), r.ibx.gone, nowMs())
	if n := len(secs[ibxSecDecide]); n > 0 {
		return n
	}
	if ibxNews(secs[ibxSecReview]) > 0 {
		return hdsBadgeDot
	}
	return 0
}

// ibxNews is how many of a part's rows the user has yet to look at.
func ibxNews(rows []*api.InboxItem) (n int) {
	for _, it := range rows {
		if !it.Seen {
			n++
		}
	}
	return n
}

// ibxStays is whether a row outlives a look at it: it has a pull request or a
// board's card, which goes once it is merged, accepted or put away.
func ibxStays(it *api.InboxItem) bool { return it.Card != nil || it.PR != nil }

// ---- The open row ----

// ibxSettle follows the open row through a change of the list: it keeps its
// place, and one that went stays open with a word about it, so nothing moves
// under the user's eyes. With none open the first that waits is.
func (a *App) ibxSettle(rows []*api.InboxItem) {
	s := &a.ibx
	if it := a.ibxItem(s.want); it != nil && s.gone[s.want] == 0 {
		if sec := ibxSecOf(it, nowMs()); s.folded(sec) {
			s.open[sec] = 1
			s.folds.stop()
			rows = a.ibxRows()
		}
		a.ibxShow(rows, ibxIndex(rows, s.want), true)
		s.want = ""
	}
	if s.sel != "" {
		it := a.ibxItem(s.sel)
		if it != nil && s.gone[s.sel] > 0 {
			it = nil
		} else if it == nil && s.cur.Group == ibxPast { // one read just now went, to where the list says
			it = a.ibxAny(s.sel)
		}
		if it == nil && s.gone[s.sel] == 0 { // shown from another computer now
			if t := a.ibxOfMesh(s.cur.Open.Mesh); t != nil && s.gone[t.Key] == 0 {
				a.ibxSwap(t)
				it = t
			}
		}
		if it != nil {
			s.cur, s.elsewhere = *it, false
			if i := ibxIndex(rows, s.sel); i >= 0 { // else in a folded part
				s.at = i
			}
			return
		}
		if k := a.ibxAsk(); k != nil && a.ibxDraft(k).busy != 0 {
			return // the answer to it is on its way
		}
		s.elsewhere = true
		s.at = min(s.at, len(rows))
		return
	}
	if len(ibxLive(rows)) > 0 {
		a.ibxShow(rows, 0, false)
	}
}

func ibxIndex(rows []*api.InboxItem, key string) int {
	return slices.IndexFunc(rows, func(it *api.InboxItem) bool { return it.Key == key })
}

// ibxShow opens the row at i.
func (a *App) ibxShow(rows []*api.InboxItem, i int, picked bool) {
	s := &a.ibx
	if i < 0 || i >= len(rows) {
		a.ibxClear()
		return
	}
	if s.sel == rows[i].Key {
		s.picked = s.picked || picked
		return
	}
	s.sel, s.cur, s.at = rows[i].Key, *rows[i], i
	s.picked, s.elsewhere, s.shownAt = picked, false, time.Now()
	s.ask, s.q, s.later = 0, 0, false
	s.reader = ui.ScrollState{}
	a.ibxDetail(&s.cur, a.ibxAsk())
	if i+1 < len(rows) { // the next one is there before it is asked for
		a.ibxDetail(rows[i+1], ibxAskAt(rows[i+1], 0))
	}
}

func (a *App) ibxClear() {
	s := &a.ibx
	s.sel, s.cur, s.elsewhere, s.at, s.later = "", api.InboxItem{}, false, 0, false
}

// ibxPick opens a row the user chose, leaving the one before it.
func (a *App) ibxPick(key string) {
	if key == a.ibx.sel {
		if !a.ibx.elsewhere {
			a.ibx.picked = true
			return
		}
		a.ibxClear() // it went, and is opened where it went to
	}
	a.ibxLeft(true)
	rows := a.ibxRows()
	a.ibxShow(rows, ibxIndex(rows, key), true)
}

// ibxMove goes n rows on from the open one.
func (a *App) ibxMove(n int) {
	s := &a.ibx
	rows := a.ibxRows()
	to := s.at + n
	if (s.elsewhere || s.sel == "") && n > 0 {
		to-- // the row below is in its place already
	}
	if to < 0 || to >= len(rows) || rows[to].Key == s.sel && !s.elsewhere {
		return
	}
	key := rows[to].Key
	a.ibxPick(key)
	if i := ibxIndex(a.ibxRows(), key); i >= 0 {
		s.list.ScrollIntoView(a.ibxListRow(key))
	}
}

// ibxAdvance opens the row now in the place of the one dealt with, else the
// last that waits.
func (a *App) ibxAdvance() {
	at := a.ibx.at
	a.ibxClear()
	if rows := ibxLive(a.ibxRows()); len(rows) > 0 {
		a.ibxShow(rows, min(at, len(rows)-1), false)
	}
}

// ibxLeft marks the open reply as read on the way to another row (moved) or
// off the page: one that was looked at, not merely opened by the list as the
// page came up.
func (a *App) ibxLeft(moved bool) {
	s := &a.ibx
	if s.sel == "" || s.elsewhere || s.cur.Group != ibxReview || s.cur.Later > 0 || s.keep[s.sel] || !moved && !s.picked || a.ibxAway(s.cur.Host) {
		return
	}
	if d := s.det[ibxDetKey(s.sel, "")]; time.Since(s.shownAt) < ibxSeenFor || d == nil || d.d == nil {
		return
	}
	if ibxStays(&s.cur) {
		a.ibxLook([]api.InboxItem{s.cur})
		return
	}
	a.ibxRead([]api.InboxItem{s.cur}, true)
}

// ibxLook marks rows that stay as looked at, once for what is in them.
func (a *App) ibxLook(items []api.InboxItem) {
	s := &a.ibx
	var look []api.InboxItem
	for i := range items {
		it := &items[i]
		sign := ibxSign(it)
		if it.Seen || s.looked[it.Key] == sign {
			continue
		}
		if s.looked == nil {
			s.looked = map[string]string{}
		}
		s.looked[it.Key] = sign
		look = append(look, *it)
	}
	look = a.ibxWith(look)
	for i := range look {
		a.ibxPaneSeen(&look[i])
	}
	a.ibxAct(look, false, func(ctx context.Context, c *api.Client, b *ibxBatch) (*api.Inbox, error) {
		v, err := c.InboxSeen(ctx, b.raw, b.at)
		if err != nil {
			a.onUI(func() { // said again the next time
				for _, k := range b.keys {
					delete(s.looked, k)
				}
			})
		}
		return v, err
	})
}

func ibxSign(it *api.InboxItem) string {
	sign := it.Kind + "@" + strconv.FormatInt(int64(it.At), 10)
	if it.Card != nil {
		sign += " " + it.Card.ID
	}
	if it.PR != nil {
		sign += " " + it.PR.URL + it.PR.Need
	}
	return sign
}

// ibxPaneSeen tells Herdr's own list too.
func (a *App) ibxPaneSeen(it *api.InboxItem) {
	if reg := a.hds.reg; reg != nil && it.Open.Pane != "" {
		if id := ibxHostID(it.Host); id == herdr.LocalHostID || reg.Running(id) != nil {
			reg.Activity(id).MarkSeen(it.Open.Pane)
		}
	}
}

// ibxEnter is the page coming up: a row that went while it was away gives its
// place to the next.
func (a *App) ibxEnter() {
	s := &a.ibx
	if s.elsewhere || s.sel != "" && a.ibxItem(s.sel) == nil && (s.cur.Group != ibxPast || a.ibxAny(s.sel) == nil) {
		a.ibxAdvance()
	}
	s.picked, s.shownAt = false, time.Now()
	a.ibxFetch()
	a.ibxFarSync()
	for _, f := range s.far {
		a.ibxFeedFetch(f)
	}
}

// ---- What a row's chat said ----

func ibxDetKey(key, ref string) string { return key + "|" + ref }

// ibxAsk is the open row's ask on show, nil without one.
func (a *App) ibxAsk() *api.InboxAsk {
	s := &a.ibx
	s.ask = min(max(s.ask, 0), max(len(s.cur.Asks)-1, 0))
	return ibxAskAt(&s.cur, s.ask)
}

// ibxCardAsk is where an ask that is a board's card comes from: accepted, or
// sent back with what is missing, it is answered as a question is.
const ibxCardAsk = "card"

// ibxAskAt is ask i of a row; of one with nothing but a card to accept, that.
func ibxAskAt(it *api.InboxItem, i int) *api.InboxAsk {
	if cd := it.Card; cd != nil && len(it.Asks) == 0 && it.Group == ibxReview {
		ask := &api.LeadAsk{ID: ibxCardAsk + ":" + cd.ID, Source: ibxCardAsk, Questions: []api.LeadAskQuestion{{Options: []api.LeadAskOption{
			{Label: i18n.T("board.accept", "Accept"), Kind: "done"}, {Kind: "text"},
		}}}}
		k := &api.InboxAsk{ID: ask.ID, Ref: it.Raw(), Ask: ask, Host: it.Host}
		if it.Source != "board" { // whose row says all of it already
			k.From = []string{i18n.T("board.title", "Boards"), cd.Board}
			if cd.Title != it.Title {
				ask.Title = cd.Title
			}
		}
		return k
	}
	if i < 0 || i >= len(it.Asks) {
		return nil
	}
	return &it.Asks[i]
}

// ibxDetail is what the chat was asked and last said, k's chat when it is
// another than the row's own; read when the row has moved on.
func (a *App) ibxDetail(it *api.InboxItem, k *api.InboxAsk) *ibxDet {
	s, c := &a.ibx, a.ibxClient(it.Host) // none: read when the computer is back
	ref := ""
	if k != nil && k.Ref != it.Raw() {
		ref = k.Ref
	}
	id, key, at := ibxDetKey(it.Key, ref), it.Raw(), it.At
	d := s.det[id]
	if d == nil {
		if s.det == nil {
			s.det = map[string]*ibxDet{}
		}
		if len(s.det) >= ibxDetMax {
			old := ""
			for k, x := range s.det {
				if !x.busy && (old == "" || x.used < s.det[old].used) {
					old = k
				}
			}
			delete(s.det, old)
		}
		d = &ibxDet{at: -1}
		s.det[id] = d
	}
	s.detSeq++
	d.used = s.detSeq
	if d.busy || d.at == at || c == nil {
		return d
	}
	d.busy, d.at, d.err = true, at, ""
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, ibxTimeout)
		v, err := c.InboxItem(ctx, key, ref)
		cancel()
		a.onUI(func() {
			d.busy = false
			if err != nil {
				d.err = leadErrText(err)
			} else {
				d.d = v
			}
			a.redrawAll()
		})
	}()
	return d
}

func ibxDraftKey(k *api.InboxAsk) string { return k.Host + "|" + k.Ref + "|" + k.ID }

// ibxDraft is the answer being given to k, kept while the user looks at
// another row.
func (a *App) ibxDraft(k *api.InboxAsk) *leadDetailSt {
	s := &a.ibx
	id := ibxDraftKey(k)
	d := s.drafts[id]
	if d == nil {
		if s.drafts == nil {
			s.drafts = map[string]*leadDetailSt{}
		}
		d = &leadDetailSt{ref: k.Ref}
		s.drafts[id] = d
	}
	if k.Ask != nil {
		d.draft(k.Ask)
	}
	return d
}

// ---- What the user does ----

// ibxBatch are the rows of one computer something is done to.
type ibxBatch struct {
	host string
	keys []string // as listed here
	raw  []string // and there
	at   int64    // of the newest
	twin bool     // none of them is on show
}

func ibxBatches(items []api.InboxItem) (bs []*ibxBatch) {
	for i := range items {
		it := &items[i]
		j := slices.IndexFunc(bs, func(b *ibxBatch) bool { return b.host == it.Host })
		if j < 0 {
			j = len(bs)
			bs = append(bs, &ibxBatch{host: it.Host, twin: true})
		}
		b := bs[j]
		b.keys, b.raw = append(b.keys, it.Key), append(b.raw, it.Raw())
		b.at, b.twin = max(b.at, int64(it.At)), b.twin && it.Twin
	}
	return bs
}

// ibxAct sends what was done to rows to the computer each is from. With hide
// they leave the list at once.
func (a *App) ibxAct(items []api.InboxItem, hide bool, do func(context.Context, *api.Client, *ibxBatch) (*api.Inbox, error)) {
	s := &a.ibx
	for _, b := range ibxBatches(items) {
		c := a.ibxClient(b.host)
		if c == nil {
			continue
		}
		if hide {
			if s.gone == nil {
				s.gone = map[string]int{}
			}
			for _, k := range b.keys {
				s.gone[k]++
			}
		}
		go func() {
			// Leaving the page or the window does not take it back.
			ctx, cancel := context.WithTimeout(context.WithoutCancel(a.ctx), ibxTimeout)
			v, err := do(ctx, c, b)
			cancel()
			a.update(func() {
				for _, k := range b.keys {
					if !hide {
						break
					}
					if s.gone[k]--; s.gone[k] <= 0 {
						delete(s.gone, k)
					}
				}
				a.ibxTook(b.host, c, v)
				if err != nil && !b.twin && a.ibxStill(b.host, c) {
					a.ibxFailed(b.host, err)
				}
			})
		}()
	}
}

func (a *App) ibxFailed(host string, err error) {
	var ae *api.Error
	if errors.As(err, &ae) && ae.Status == 409 {
		a.showError(i18n.T("lead.askChanged", "The question has changed. Nothing was sent."))
		a.ibxFetchOf(host)
		return
	}
	a.showError(leadErrText(err))
}

// ibxRead marks replies as read, with a way back when the user meant it.
func (a *App) ibxRead(items []api.InboxItem, undo bool) {
	items = slices.DeleteFunc(slices.Clone(items), func(it api.InboxItem) bool { return a.ibxAway(it.Host) })
	if len(items) == 0 {
		return
	}
	all := a.ibxWith(items)
	for i := range all {
		a.ibxPaneSeen(&all[i])
		delete(a.ibx.keep, all[i].Key)
	}
	a.ibxAct(all, true, func(ctx context.Context, c *api.Client, b *ibxBatch) (*api.Inbox, error) {
		return c.InboxRead(ctx, b.raw, false, b.at)
	})
	if !undo {
		return
	}
	title, _ := ibxTitle(&items[0])
	label := i18n.T("inbox.undo.read", "“{{title}}” read", "title", ibxShort(title))
	if ibxStays(&items[0]) {
		label = i18n.T("inbox.undo.away", "“{{title}}” put away", "title", ibxShort(title))
	}
	if len(items) > 1 {
		label = i18n.T("inbox.undo.readCount", "{{count}} read", "count", strconv.Itoa(len(items)))
	}
	a.sbPushUndo(false, label, func() {
		if len(items) == 1 {
			a.ibx.want = items[0].Key
		}
		a.ibxUnread(all)
	})
}

// ibxUnread brings rows back as they were before anyone looked at them.
func (a *App) ibxUnread(items []api.InboxItem) {
	for i := range items {
		a.ibxKeepUnread(items[i].Key)
	}
	a.ibxAct(items, false, func(ctx context.Context, c *api.Client, b *ibxBatch) (*api.Inbox, error) {
		return c.InboxRead(ctx, b.raw, true, 0)
	})
}

// ibxPutBack makes a row that was read wait for the user again, and has it
// open there. It is not read once more by leaving it.
func (a *App) ibxPutBack(it api.InboxItem) {
	if it.Group != ibxPast || !it.Back || a.ibxAway(it.Host) {
		return
	}
	if it.Key == a.ibx.sel {
		a.ibx.want = it.Key
	}
	a.ibxUnread(a.ibxWith([]api.InboxItem{it}))
}

// ibxLater puts a row off until at.
func (a *App) ibxLater(it api.InboxItem, at time.Time) {
	if a.ibxAway(it.Host) {
		return
	}
	all := a.ibxWith([]api.InboxItem{it})
	open := it.Key == a.ibx.sel
	a.ibxAct(all, true, func(ctx context.Context, c *api.Client, b *ibxBatch) (*api.Inbox, error) {
		return c.InboxLater(ctx, b.raw, at.UnixMilli())
	})
	a.sbPushUndo(false, i18n.T("herdr.later.moved", "Moved to Later · {{when}}", "when", hdsLaterWhen(at, time.Now())), func() {
		if open {
			a.ibx.want = it.Key
		}
		a.ibxWake(all)
	})
	if open {
		a.ibxAdvance()
	}
}

// ibxWake brings rows back that were put off.
func (a *App) ibxWake(items []api.InboxItem) {
	a.ibxAct(items, false, func(ctx context.Context, c *api.Client, b *ibxBatch) (*api.Inbox, error) {
		return c.InboxLater(ctx, b.raw, 0)
	})
}

// ibxKeepUnread: leaving the row does not read it.
func (a *App) ibxKeepUnread(key string) {
	if a.ibx.keep == nil {
		a.ibx.keep = map[string]bool{}
	}
	a.ibx.keep[key] = true
	delete(a.ibx.looked, key)
}

// ibxDone is E: the reply on show is dealt with, or the work in it put away
// until there is more to see.
func (a *App) ibxDone() {
	s := &a.ibx
	if s.elsewhere {
		a.ibxAdvance()
		return
	}
	if s.sel == "" || s.cur.Group != ibxReview || a.ibxAway(s.cur.Host) {
		return
	}
	a.ibxRead([]api.InboxItem{s.cur}, true)
	a.ibxAdvance()
}

// ibxDoneRow is Done from a row's menu.
func (a *App) ibxDoneRow(it api.InboxItem) {
	if it.Key == a.ibx.sel {
		a.ibxDone()
		return
	}
	a.ibxRead([]api.InboxItem{it}, true)
}

// ibxKeep is U: the reply on show stays unread, and the next one opens.
func (a *App) ibxKeep(key string) {
	s := &a.ibx
	it := a.ibxItem(key)
	if it == nil || it.Group != ibxReview || a.ibxAway(it.Host) {
		return
	}
	if it.Seen {
		a.ibxUnread(a.ibxWith([]api.InboxItem{*it}))
	} else {
		a.ibxKeepUnread(key)
	}
	if key == s.sel {
		a.ibxMove(1)
	}
}

// ibxSend sends the answer to k; the row stays until the server has it.
func (a *App) ibxSend(k *api.InboxAsk, answers []api.LeadAnswer, busy int) {
	d := a.ibxDraft(k)
	ref, id := k.Ref, k.ID
	a.ibxAnswer(k.Host, d, busy, func(ctx context.Context, c *api.Client) (*api.Inbox, error) {
		if card, ok := strings.CutPrefix(id, ibxCardAsk+":"); ok && k.Ask != nil && k.Ask.Source == ibxCardAsk {
			if t := strings.TrimSpace(answers[0].Text); t != "" {
				return c.InboxCard(ctx, card, "send", t)
			}
			return c.InboxCard(ctx, card, "done", "")
		}
		return c.InboxAnswer(ctx, ref, id, answers)
	})
}

// ibxDismiss leaves k without an answer.
func (a *App) ibxDismiss(k *api.InboxAsk) {
	d := a.ibxDraft(k)
	ref, id := k.Ref, k.ID
	a.ibxAnswer(k.Host, d, ibxBusyDismiss, func(ctx context.Context, c *api.Client) (*api.Inbox, error) {
		return c.InboxDismiss(ctx, ref, id)
	})
}

const ibxBusyDismiss = -2 // leadDetailSt.busy: No answer

func (a *App) ibxAnswer(host string, d *leadDetailSt, busy int, do func(context.Context, *api.Client) (*api.Inbox, error)) {
	s, c := &a.ibx, a.ibxClient(host)
	if c == nil || d.busy != 0 {
		return
	}
	key, at := s.sel, s.cur.At
	d.busy = busy
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(a.ctx), time.Minute)
		v, err := do(ctx, c)
		cancel()
		a.update(func() {
			d.busy = 0
			a.ibxTook(host, c, v)
			if !a.ibxStill(host, c) {
				return
			}
			if err != nil {
				a.ibxFailed(host, err)
				return
			}
			for k, x := range s.drafts {
				if x == d {
					delete(s.drafts, k)
				}
			}
			if s.sel != key {
				return
			}
			// Another question of the same chat, or of another of the
			// lead's, comes next in the same place.
			if it := a.ibxItem(key); it != nil && it.Group == ibxDecide && it.Later == 0 {
				s.cur, s.ask, s.q = *it, 0, 0
				if it.At != at {
					s.shownAt = time.Now()
				}
				return
			}
			a.ibxAdvance()
		})
	}()
}

// ibxOpen goes to the row's own chat, on its computer. An agent's chat that
// this computer shows as well opens here.
func (a *App) ibxOpen(it api.InboxItem) {
	r := a.rcRoot()
	if ts := r.ibxTwins(&it); it.Host != "" {
		if i := slices.IndexFunc(ts, func(t api.InboxItem) bool { return t.Host == "" }); i >= 0 {
			it = ts[i]
		}
	}
	if it.Open.Pane != "" {
		r.hdsOpenPane(ibxHostID(it.Host), it.Open.Pane)
		return
	}
	switch {
	case it.Open.ThreadID != "":
		x := r
		if it.Host != "" {
			if x = r.rcKid(it.Host); x == nil {
				return
			}
			r.rcPick(it.Host, false)
		} else if r.rc.sel != "" {
			r.rcPick("", true)
		}
		x.navigate(it.Open.ThreadID)
		x.ntFollowThread(it.Open.ThreadID)
	case it.Open.CardID != "":
		if it.Host == "" && r.rc.sel != "" {
			r.rcPick("", true)
		}
		r.bdOpenBoardOf(it.Host, it.Open.BoardID)
		r.bdUse(it.Host).wantCard = it.Open.CardID
	}
}

// ---- Read somewhere else in the app ----

// ibxSeen takes a chat's reply out of the inbox: it was read where it is.
// key is the row's own on a's computer.
func (a *App) ibxSeen(key string) {
	r := a.rcRoot()
	if a.rc.dock || a != r && r.rcFront() != a {
		return
	}
	r.ibxSawRow(ibxKeyOn(a.rcHostID(), key))
}

func (a *App) ibxSawRow(key string) {
	it := a.ibxNamed(key)
	switch {
	case it == nil || it.Group != ibxReview || a.ibx.gone[it.Key] > 0 || a.ibxAway(it.Host):
	case ibxStays(it):
		a.ibxLook([]api.InboxItem{*it})
	default:
		a.ibxRead([]api.InboxItem{*it}, false)
	}
}

// ibxReadShown reads what ended in front of the user: the chat or the agent
// the window shows, in the focused window.
func (a *App) ibxReadShown() {
	if !a.w8().focused {
		return
	}
	if f := a.rcFront(); f.current != "" && f.current != ux36Held { // held: marked unread by hand
		f.ibxSeen("alma:" + f.current)
	}
	if g := a.hdg(); a.hdsOn() && g.seenPane != "" {
		a.ibxSawRow(ibxKeyOn(g.seenHost, "herdr:"+g.seenPane))
	}
}

// ---- Words ----

// ibxShort is a title that fits a line beside other words.
func ibxShort(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 24 {
		return strings.TrimSpace(string(r[:23])) + "…"
	}
	return s
}
