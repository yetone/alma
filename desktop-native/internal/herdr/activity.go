package herdr

import (
	"context"
	"net/http"
	"net/url"
	"sort"
	"sync"
	"time"
)

// ActivityState is when each conversation on a host last moved and which
// ones the user has read since (activity.ts). Times are Unix ms. Published
// states are never mutated.
type ActivityState struct {
	// Times is when each pane last moved; missing when nothing says.
	Times map[string]int64 `json:"times"`
	// Seen is when the user last looked at each pane.
	Seen map[string]int64 `json:"seen"`
	// Baseline is when this computer was first followed: nothing before it
	// counts as unread.
	Baseline int64 `json:"baseline"`
}

// Prefs is where the renderer's localStorage keys live natively.
type Prefs interface {
	// Get decodes key into out; false when unset.
	Get(key string, out any) bool
	Set(key string, v any)
}

const activityFetches = 3

// activityBatch is how many panes one POST /api/herdr/chat/last asks for.
const activityBatch = 100

// emptyRunSlack is how long before a run is seen its message may have been
// sent. A Claude Code run with none since had nothing said in it: a session
// resumed reads as working for a moment, and that moves no conversation.
const emptyRunSlack = 60_000

// emptyRunWait is how long after a run its last message is looked for:
// Claude Code writes its session file a little after it says it is done.
const emptyRunWait = time.Second

// Activity follows one host's store: herdr's snapshot carries no times, so
// a conversation's time is its transcript's last item, and after that the
// moment its status changed.
type Activity struct {
	store *Store
	prefs Prefs

	mu       sync.Mutex
	st       ActivityState
	subs     map[int]func()
	nsub     int
	statuses map[string]AgentStatus
	fetched  map[string]string
	queue    []string
	running  int
	// perPane: the host has no POST /api/herdr/chat/last (an older Alma);
	// each pane's time is a GET /api/herdr/chat of its own.
	perPane bool
	lastSeq uint64
	// stopped: panes the user stopped, until when; the status change
	// that follows is theirs, read already (T3Code: a stopped run is
	// not news).
	stopped map[string]int64
	// live: panes whose time a run starting or ending set in this launch,
	// newer than their transcript may say yet.
	live map[string]bool
	// began is when each run under way was seen to start; ended, by pane, is
	// when the Claude Code run that just ended had begun, until its last
	// message's time is read again (emptyRunSlack).
	began, ended map[string]int64
	// met: every pane sighted in this launch. fresh: those the saved
	// state knew nothing of, and when they were first sighted. A reply
	// older than that is not news: after an update herdr can bring
	// its conversations back under ids this computer never followed,
	// and each would otherwise come back unread (Discord: Cerk).
	met   map[string]bool
	fresh map[string]int64
}

func activityKey(host string) string { return "alma.herdr.activity." + host }

func nowMs() int64 { return time.Now().UnixMilli() }

// NewActivity follows store; prefs (nil for none) keeps the state across
// launches under alma.herdr.activity.<host>.
func NewActivity(store *Store, prefs Prefs) *Activity {
	a := &Activity{store: store, prefs: prefs, subs: map[int]func(){}, statuses: map[string]AgentStatus{}, fetched: map[string]string{}}
	var saved ActivityState
	if prefs != nil && prefs.Get(activityKey(store.Backend.HostID), &saved) && saved.Baseline > 0 {
		if saved.Times == nil {
			saved.Times = map[string]int64{}
		}
		if saved.Seen == nil {
			saved.Seen = map[string]int64{}
		}
		a.st = saved
	} else {
		a.st = ActivityState{Times: map[string]int64{}, Seen: map[string]int64{}, Baseline: nowMs()}
	}
	a.save(a.st)
	store.Subscribe(a.sync)
	a.sync()
	return a
}

// State is the current state.
func (a *Activity) State() ActivityState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.st
}

// Subscribe calls fn after every change, on whatever goroutine made it.
func (a *Activity) Subscribe(fn func()) (unsubscribe func()) {
	a.mu.Lock()
	id := a.nsub
	a.nsub++
	a.subs[id] = fn
	a.mu.Unlock()
	return func() {
		a.mu.Lock()
		delete(a.subs, id)
		a.mu.Unlock()
	}
}

func (a *Activity) save(st ActivityState) {
	if a.prefs != nil {
		a.prefs.Set(activityKey(a.store.Backend.HostID), st)
	}
}

// publish replaces the state (called with a.mu held), and returns the
// listeners to call once it is released.
func (a *Activity) publish(st ActivityState) []func() {
	a.st = st
	fns := make([]func(), 0, len(a.subs))
	for _, fn := range a.subs {
		fns = append(fns, fn)
	}
	return fns
}

func notify(fns []func()) {
	for _, fn := range fns {
		fn()
	}
}

func copyTimes(m map[string]int64) map[string]int64 {
	out := make(map[string]int64, len(m)+1)
	for k, v := range m {
		out[k] = v
	}
	return out
}

func (a *Activity) sync() {
	s := a.store.State()
	a.mu.Lock()
	if !s.Live || s.Seq == a.lastSeq {
		a.mu.Unlock()
		return
	}
	a.lastSeq = s.Seq
	now := nowMs()
	ids := make(map[string]bool, len(s.Snapshot.Panes))
	times := a.st.Times
	seen := a.st.Seen
	changed := false
	if a.met == nil {
		a.met, a.fresh = map[string]bool{}, map[string]int64{}
	}
	for _, p := range s.Snapshot.Panes {
		ids[p.ID] = true
		if !a.met[p.ID] {
			a.met[p.ID] = true
			_, timed := a.st.Times[p.ID]
			_, looked := a.st.Seen[p.ID]
			if !timed && !looked {
				a.fresh[p.ID] = now
			}
		}
		before, had := a.statuses[p.ID]
		a.statuses[p.ID] = p.AgentStatus
		// A run starting or ending moves a conversation; its agent's other
		// flips don't (done → idle when it is opened, unknown → done as a
		// host comes back after an update): the time is its last reply
		// (Discord: Cerk).
		if had && before != p.AgentStatus && (before == StatusWorking || p.AgentStatus == StatusWorking) {
			if !changed {
				times = copyTimes(times)
			}
			times[p.ID] = now
			if a.live == nil {
				a.live = map[string]bool{}
			}
			a.live[p.ID] = true
			delete(a.fresh, p.ID) // a run seen here is news
			changed = true
			if a.began == nil {
				a.began, a.ended = map[string]int64{}, map[string]int64{}
			}
			delete(a.ended, p.ID)
			if p.AgentStatus == StatusWorking {
				a.began[p.ID] = now
			} else if at, ok := a.began[p.ID]; ok {
				delete(a.began, p.ID)
				if p.SessionAgent == "claude" && PaneHasChat(p) {
					a.ended[p.ID] = at
					id := p.ID
					time.AfterFunc(emptyRunWait, func() { a.readEnded(id, at) })
				}
			}
			// Until it works again (a new turn) or the minute is out.
			if until, ok := a.stopped[p.ID]; ok {
				if now > until || p.AgentStatus == StatusWorking {
					delete(a.stopped, p.ID)
				} else {
					seen = copyTimes(seen)
					seen[p.ID] = now
				}
			}
		}
		if f, ok := a.fetched[p.ID]; p.Agent != "" && PaneHasChat(p) && (!ok || f != p.SessionID) {
			a.fetched[p.ID] = p.SessionID
			a.queue = append(a.queue, p.ID)
		}
	}
	// One that leaves and comes back is sighted afresh.
	for id := range a.met {
		if !ids[id] {
			delete(a.met, id)
			delete(a.fresh, id)
			delete(a.began, id)
			delete(a.ended, id)
		}
	}
	// Closed panes are forgotten, so the stored map stays the size of the host.
	keep := func(m map[string]int64) (map[string]int64, bool) {
		gone := false
		for id := range m {
			if !ids[id] {
				gone = true
				break
			}
		}
		if !gone {
			return m, false
		}
		out := map[string]int64{}
		for id, v := range m {
			if ids[id] {
				out[id] = v
			}
		}
		return out, true
	}
	times, g1 := keep(times)
	seen, g2 := keep(seen)
	var fns []func()
	if changed || g1 || g2 {
		st := ActivityState{Times: times, Seen: seen, Baseline: a.st.Baseline}
		fns = a.publish(st)
		a.save(st)
	}
	a.mu.Unlock()
	notify(fns)
	a.pump()
}

// readEnded reads id's last message again after its run that began at began,
// unless another has started since.
func (a *Activity) readEnded(id string, began int64) {
	a.mu.Lock()
	at, ok := a.ended[id]
	if ok = ok && at == began; ok {
		a.queue = append(a.queue, id)
	}
	a.mu.Unlock()
	if ok {
		a.pump()
	}
}

func (a *Activity) pump() {
	a.mu.Lock()
	var start [][]string
	for a.running < activityFetches && len(a.queue) > 0 {
		n := 1
		if !a.perPane {
			n = min(activityBatch, len(a.queue))
		}
		start = append(start, a.queue[:n:n])
		a.queue = a.queue[n:]
		a.running++
	}
	a.mu.Unlock()
	for _, ids := range start {
		go func(ids []string) {
			a.readTimes(ids)
			a.mu.Lock()
			a.running--
			a.mu.Unlock()
			a.pump()
		}(ids)
	}
}

// readTimes reads ids' times: one POST /api/herdr/chat/last for them
// all, and GET /api/herdr/chat for any it leaves out (each, when the
// host has no such route).
func (a *Activity) readTimes(ids []string) {
	// Also for one alone: the chat's last item may be a recap written while
	// it sat idle, whose time readTime would take for the chat's.
	a.mu.Lock()
	perPane := a.perPane
	a.mu.Unlock()
	if !perPane {
		ids = a.readLast(ids)
	}
	for _, id := range ids {
		a.readTime(id)
	}
}

// readLast asks POST /api/herdr/chat/last for ids' last transcript items
// and applies each as readTime would; it returns the ids left for
// readTime: all of them when the route fails or is missing.
func (a *Activity) readLast(ids []string) (rest []string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	r, err := a.store.Backend.Post(ctx, "/api/herdr/chat/last", map[string]any{"panes": ids})
	if err != nil {
		return ids
	}
	last, ok := jobj(r.JSON)["last"].(map[string]any)
	if !r.OK || !ok {
		if r.Status == http.StatusNotFound || r.Status == http.StatusMethodNotAllowed {
			a.mu.Lock()
			a.perPane = true
			a.mu.Unlock()
		}
		return ids
	}
	for _, id := range ids {
		v, ok := last[id]
		if !ok {
			rest = append(rest, id)
			continue
		}
		it := jobj(v)
		if iid, _ := it["id"].(string); iid == "" {
			continue
		}
		if t, ok := chatItemTime(it); ok {
			a.transcriptTime(id, t)
		}
	}
	return rest
}

// chatItemTime is the "time" of a transcript item, the one field of H2's
// chat item activity needs.
func chatItemTime(v any) (int64, bool) {
	s, ok := jobj(v)["time"].(string)
	if !ok || s == "" {
		return 0, false
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return 0, false
	}
	return t.UnixMilli(), true
}

func (a *Activity) readTime(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	r, err := a.store.Backend.Get(ctx, "/api/herdr/chat?"+url.Values{"pane": {id}, "limit": {"1"}}.Encode())
	if err != nil {
		a.mu.Lock()
		delete(a.fetched, id)
		a.mu.Unlock()
		return
	}
	items, _ := jobj(jobj(r.JSON)["page"])["items"].([]any)
	if len(items) == 0 {
		return
	}
	last := jobj(items[len(items)-1])
	if id, _ := last["id"].(string); id == "" {
		return
	}
	t, ok := chatItemTime(last)
	if !ok {
		return
	}
	a.transcriptTime(id, t)
}

// transcriptTime applies t, the time of id's last transcript item.
func (a *Activity) transcriptTime(id string, t int64) {
	a.mu.Lock()
	var fns []func()
	// A run seen starting or ending here is newer than anything the
	// transcript says; otherwise the transcript is the time, also over an
	// older launch's (a status flip it took for news).
	t = min(t, nowMs())
	if began, ok := a.ended[id]; ok {
		delete(a.ended, id)
		if t < began-emptyRunSlack {
			delete(a.live, id)
		}
	}
	seen := a.st.Seen
	if first, ok := a.fresh[id]; ok {
		delete(a.fresh, id)
		if t <= first && seen[id] < first {
			seen = copyTimes(seen)
			seen[id] = first
		}
	}
	times := a.st.Times
	if cur := times[id]; t > cur || (t < cur && !a.live[id]) {
		times = copyTimes(times)
		times[id] = t
	}
	if len(times) != len(a.st.Times) || times[id] != a.st.Times[id] || seen[id] != a.st.Seen[id] {
		st := ActivityState{Times: times, Seen: seen, Baseline: a.st.Baseline}
		fns = a.publish(st)
		a.save(st)
	}
	a.mu.Unlock()
	notify(fns)
}

// MarkSeen: the user is looking at paneID now.
func (a *Activity) MarkSeen(paneID string) {
	a.mu.Lock()
	at := max(nowMs(), a.st.Times[paneID])
	if a.st.Seen[paneID] >= at {
		a.mu.Unlock()
		return
	}
	seen := copyTimes(a.st.Seen)
	seen[paneID] = at
	st := ActivityState{Times: a.st.Times, Seen: seen, Baseline: a.st.Baseline}
	fns := a.publish(st)
	a.save(st)
	a.mu.Unlock()
	notify(fns)
}

// MarkAllSeen: the user read every one of paneIDs at once.
func (a *Activity) MarkAllSeen(paneIDs []string) {
	a.mu.Lock()
	now := nowMs()
	var seen map[string]int64
	for _, id := range paneIDs {
		at := max(now, a.st.Times[id])
		if a.st.Seen[id] >= at {
			continue
		}
		if seen == nil {
			seen = copyTimes(a.st.Seen)
		}
		seen[id] = at
	}
	if seen == nil {
		a.mu.Unlock()
		return
	}
	st := ActivityState{Times: a.st.Times, Seen: seen, Baseline: a.st.Baseline}
	fns := a.publish(st)
	a.save(st)
	a.mu.Unlock()
	notify(fns)
}

// Stopped: the user stopped paneID's agent; the status changes that
// follow, until it works again or for a minute, are read already.
func (a *Activity) Stopped(paneID string) {
	a.mu.Lock()
	if a.stopped == nil {
		a.stopped = map[string]int64{}
	}
	a.stopped[paneID] = nowMs() + 60_000
	a.mu.Unlock()
}

// MarkUnread: the user wants paneID back as news, as if not read since
// it finished. A pane finished before the baseline is moved just past it,
// keeping its place among the older ones.
func (a *Activity) MarkUnread(paneID string) {
	a.mu.Lock()
	t, ok := a.st.Times[paneID]
	if !ok || t <= 0 {
		t = a.st.Baseline + 1
	}
	t = max(t, a.st.Baseline+1)
	seen := copyTimes(a.st.Seen)
	delete(seen, paneID)
	if a.live == nil {
		a.live = map[string]bool{}
	}
	a.live[paneID] = true
	times := a.st.Times
	if times[paneID] != t {
		times = copyTimes(times)
		times[paneID] = t
	}
	st := ActivityState{Times: times, Seen: seen, Baseline: a.st.Baseline}
	fns := a.publish(st)
	a.save(st)
	a.mu.Unlock()
	notify(fns)
}

// IsUnread is finished since the user last looked. a may be nil.
func IsUnread(a *ActivityState, p Pane) bool {
	if a == nil || p.Agent == "" || p.AgentStatus != StatusDone {
		return false
	}
	t, ok := a.Times[p.ID]
	return ok && t > max(a.Seen[p.ID], a.Baseline)
}

// AttentionCount is the conversations that ask something of the user:
// one per tab. A finished run is news, not a request, and is not counted
// (T3 badges approvals and questions, not completions). Snoozed panes
// (e.g. auto-snoozed on a usage limit) are excluded, and so are the chats
// the user put away with their question (PutAway).
func AttentionCount(s *State) int {
	return attentionCount(s, func(*Pane) bool { return false })
}

// attentionCount is AttentionCount without the chats elsewhere says another
// computer speaks for (mesh.go).
func attentionCount(s *State, elsewhere func(*Pane) bool) int {
	nowMs := time.Now().UnixMilli()
	away := s.PutAway(nowMs)
	n := 0
	for _, p := range Leads(s.Snapshot) {
		if p != nil && p.Agent != "" && p.AgentStatus == StatusBlocked && !p.IsSnoozed(nowMs) && !away(p.TabID) && !elsewhere(p) {
			n++
		}
	}
	return n
}

// Conversation is one agent as the sidebar lists it: a tab's lead pane,
// or another agent pane in the same tab.
type Conversation struct {
	Tab   Tab
	Pane  Pane
	Title string
	// Key is the row's identity: the tab's id for its lead pane, the tab's
	// and the pane's for another agent in the tab. Use RowID.
	Key string
	// Time is when it last moved (Unix ms), 0 when nothing says.
	Time   int64
	Unread bool
	// Under is the tab whose row this one is listed under, "" for none:
	// a swarm worker's coordinator (the app fills it in, app/hds_swarms.go).
	Under string
}

// RowID is the conversation's row identity: the tab's id for its lead
// pane, the tab's and the pane's for another agent in it.
func (c Conversation) RowID() string {
	if c.Key != "" {
		return c.Key
	}
	return c.Tab.ID
}

// ConversationRowID is the row a pane is listed under: its own when it is
// one of a tab's further agents, the tab's otherwise.
func ConversationRowID(s Snapshot, paneID string) string {
	p := s.FindPane(paneID)
	if p == nil {
		return ""
	}
	if p.Agent != "" {
		if t := s.FindTab(p.TabID); t != nil {
			if lead := PrimaryPane(s, *t); lead != nil && lead.ID != p.ID {
				return p.TabID + "/" + p.ID
			}
		}
	}
	return p.TabID
}

// Conversations is a host's conversations, in herdr's own order: its
// workspaces as it lists them, each one's tabs as its tab bar has them.
// A tab is one conversation for its lead pane, and one more for every
// other agent in it (an agent that opened another in a split): herdr's
// own sidebar lists each agent, and so does this. workspaceID ("" for
// all) narrows to one project.
func Conversations(s Snapshot, a *ActivityState, workspaceID string) []Conversation {
	var list []Conversation
	var space *Workspace
	if workspaceID != "" {
		if space = s.SpaceOf(workspaceID); space == nil {
			space = &Workspace{ID: workspaceID}
		}
	}
	add := func(t Tab, p Pane, key, title string) {
		tm := p.LastActive // the server's, when it says
		if a != nil {
			tm = max(tm, a.Times[p.ID])
		}
		list = append(list, Conversation{Tab: t, Pane: p, Title: title, Key: key, Time: tm, Unread: IsUnread(a, p)})
	}
	byTab := tabsPanes(s)
	var firstTab map[string]*Tab // FindTab, for every tab at once
	for ti, t := range s.Tabs {
		if space != nil && !space.Has(t.WorkspaceID) {
			continue
		}
		panes := byTab[ti]
		p := primaryOf(panes)
		if p == nil {
			continue
		}
		if firstTab == nil {
			firstTab = make(map[string]*Tab, len(s.Tabs))
			for i := range s.Tabs {
				if _, ok := firstTab[s.Tabs[i].ID]; !ok {
					firstTab[s.Tabs[i].ID] = &s.Tabs[i]
				}
			}
		}
		ft := firstTab[p.TabID] // ConversationTitle(s, *p)
		add(t, *p, t.ID, conversationTitle(ft.Label, ft.Number, true, p.Label, p.Title, p.TurnTitle, PaneDisplayName(*p)))
		for _, o := range panes {
			if o.Agent != "" && o.ID != p.ID {
				// Its own title, not the tab's label the lead row wears.
				add(t, *o, t.ID+"/"+o.ID, conversationTitle("", 0, false, o.Label, o.Title, o.TurnTitle, PaneDisplayName(*o)))
			}
		}
	}
	place := make(map[string]int, len(s.Workspaces))
	for i, w := range s.Workspaces {
		place[w.ID] = i
		for _, id := range w.Also {
			place[id] = i
		}
	}
	at := func(c Conversation) int {
		if i, ok := place[c.Tab.WorkspaceID]; ok {
			return i
		}
		return len(s.Workspaces)
	}
	sort.SliceStable(list, func(i, j int) bool { return at(list[i]) < at(list[j]) })
	return list
}
