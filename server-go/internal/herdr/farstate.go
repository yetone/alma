package herdr

// How the other computers' own Almas list their chats. This computer sees
// their terminals through hc, and works out the rest (what the agent is
// doing, its title, its account, what is to be sent later) from what it can
// read of them, which is less than the Alma over there can: the same chat was
// "idle" in this computer's list and "working" in its own, a message it was
// to be sent later didn't show, and a tab named there had no name here.
//
// So that Alma's row is the row. It is asked in one question that it holds
// until its list changes, and what it said is laid over this computer's own
// reading, which is there all the time and stands alone when that computer
// has no Alma, or one from before this route.

import (
	"context"
	"encoding/hex"
	"hash/fnv"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

const (
	farStatePath = "/api/herdr/far-state"
	// farStateHold is how long the question is held while nothing changes,
	// farStateMost the longest anybody may ask for, and farStateLook how
	// often the list is looked at meanwhile (a pointer, as long as it is the
	// same one).
	farStateHold = 20 * time.Second
	farStateMost = 60 * time.Second
	farStateLook = 150 * time.Millisecond
	// farStateRest is between an answer and the next question, and
	// farStateBusy after one that came quicker than that: a chat at work
	// changes its row again and again, and each question is a process there.
	farStateRest = 200 * time.Millisecond
	farStateBusy = time.Second
	// farStateOld is how long an Alma without the route isn't asked again:
	// it may be updated.
	farStateOld = time.Minute
	// farStateSettle is how long the two computers may tell a terminal's
	// status differently before the owner's word is taken: hc says it to
	// both, not at the same moment.
	farStateSettle = 3 * time.Second
)

// farRowKeys are what the owner says of a chat whatever it is doing.
var farRowKeys = []string{"terminal_title_stripped", "turn_title", "agent_session", "last_active", "permission_mode", "account", "scheduled_send", "scheduled_resume"}

// farRowStatus is what it is doing, taken as one.
var farRowStatus = []string{"agent_status", "blocked_kind", "screen_ask", "disconnected", "usage_limit", "account_error"}

// farSpaceKeys are a workspace's.
var farSpaceKeys = []string{"label", "folder", "extra_dirs", "git_repo", "worktree_of", "worktree_setting"}

// farStateOf is this computer's own chats as its list has them: {panes:
// {<pane id>: {raw, tab, tab_label, workspace, …}}, workspaces: {<id>: …}}.
// raw is the status hc gave, before Alma read more into it.
func farStateOf(snap, raw *jsonx.Object) *jsonx.Object {
	first := map[string]any{}
	if raw != nil {
		for _, p := range objsIn(raw.Val("panes")) {
			first[key(p.Val("pane_id"))] = p.Val("agent_status")
		}
	}
	tabs := map[string]any{}
	for _, t := range objsIn(snap.Val("tabs")) {
		tabs[key(t.Val("tab_id"))] = t.Val("label")
	}
	panes, spaces, used := jsonx.NewObject(), jsonx.NewObject(), map[string]bool{}
	for _, p := range objsIn(snap.Val("panes")) {
		id, _ := p.Val("pane_id").(string)
		if !isCoreID(id) || MachineOf(fromCoreID(id)) != "" {
			continue
		}
		row := jsonx.NewObject()
		for _, keys := range [][]string{farRowKeys, farRowStatus} {
			for _, k := range keys {
				if v := p.Val(k); v != nil {
					row.Set(k, v)
				}
			}
		}
		if v := p.Val("agent"); jsonx.Truthy(v) {
			row.Set("agent", v)
		}
		if p.Val("sleeping") == true {
			row.Set("sleeping", true)
		}
		if v, ok := first[key(id)]; ok {
			row.Set("raw", v)
		}
		row.Set("tab", p.Val("tab_id"))
		if l := tabs[key(p.Val("tab_id"))]; jsonx.Truthy(l) {
			row.Set("tab_label", l)
		}
		row.Set("workspace", p.Val("workspace_id"))
		used[key(p.Val("workspace_id"))] = true
		panes.Set(id, row)
	}
	for _, w := range objsIn(snap.Val("workspaces")) {
		id, _ := w.Val("workspace_id").(string)
		if id == "" || !used[key(id)] {
			continue
		}
		o := jsonx.NewObject()
		for _, k := range farSpaceKeys {
			if v := w.Val(k); v != nil {
				o.Set(k, v)
			}
		}
		spaces.Set(id, o)
	}
	return obj("panes", panes, "workspaces", spaces)
}

// farState is GET /api/herdr/far-state?have=&wait=: this computer's own chats
// as its list has them, once they differ from what the asker had, or after
// wait seconds. "archive" is another one when its archive changed.
func (s *Service) farState(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	have := r.URL.Query().Get("have")
	wait, err := strconv.ParseFloat(r.URL.Query().Get("wait"), 64)
	if err != nil || !(wait > 0) {
		wait = 0
	}
	until := time.NewTimer(time.Duration(min(farStateMost.Seconds(), wait) * float64(time.Second)))
	defer until.Stop()
	look := time.NewTicker(farStateLook)
	defer look.Stop()
	var last, state *jsonx.Object
	sum, archive := "", ""
	for over := false; ; {
		if snap, now := s.Runtime.Hub.CurrentSnapshot(), s.Runtime.archiveTurn(0); snap != nil && (snap != last || now != archive) {
			last, archive = snap, now
			state = farStateOf(snap, s.Runtime.Hub.RawSnapshot())
			state.Set("archive", archive)
			h := fnv.New128a()
			h.Write([]byte(jsonx.MarshalString(state)))
			sum = hex.EncodeToString(h.Sum(nil))
		}
		switch {
		case state != nil && sum != have:
			state.Set("sum", sum)
			httpx.JSON(w, r, http.StatusOK, state)
			return nil
		case over:
			httpx.JSON(w, r, http.StatusOK, obj("sum", sum))
			return nil
		}
		select {
		case <-look.C:
		case <-until.C:
			over = true
		case <-r.Context().Done():
			return nil
		}
	}
}

// farStates keeps what the others' Almas said last.
type farStates struct {
	ask func(ctx context.Context, machine string, q FarRequest) (*FarAnswer, *FarError)
	now func() time.Time
	// listed is whether this computer's list has chats of the machine: it is
	// asked for as long as it does.
	listed  func(machine string) bool
	rest    func(time.Duration)
	changed func() // a row here may read differently now
	later   func(time.Duration, func())
	// slept hears that a chat of the machine fell asleep or woke there.
	slept func(machine string)
	// archived hears that the machine's archive may be another one.
	archived func(machine string)

	mu sync.Mutex
	by map[string]*farStateSeen
}

// farStateSeen is one computer's.
type farStateSeen struct {
	state *jsonx.Object // nil: not known
	sum   string
	// raw is each terminal's status as hc told this computer, and since when.
	raw map[string]farRaw
	// ended is since when each chat that is done there has been, nil until it
	// first said.
	ended map[string]time.Time
}

type farRaw struct {
	status any
	at     time.Time
	due    bool // the list is made anew when it has settled
}

// row is the owner's row of a chat here, nil when it isn't known.
func (f *farStates) row(paneID string, raw *jsonx.Object) (row *jsonx.Object, settled bool) {
	address := fromCoreID(paneID)
	machine := MachineOf(address)
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	m := f.by[machine]
	if m == nil {
		m = &farStateSeen{raw: map[string]farRaw{}}
		f.by[machine] = m
		go f.follow(machine, m)
	}
	status := farStatus(raw.Val("agent_status"))
	was, known := m.raw[paneID]
	if !known || was.status != status {
		was = farRaw{status: status, at: now}
		m.raw[paneID] = was
	}
	if m.state == nil {
		return nil, false
	}
	row = objOf(objOf(m.state.Val("panes")).Val(coreID(strings.TrimPrefix(address, machine+"/"))))
	if row == nil {
		return nil, false
	}
	since := now.Sub(was.at)
	if farStatus(row.Val("raw")) == status || since >= farStateSettle {
		return row, true
	}
	if !was.due { // nothing else may happen by then
		was.due = true
		m.raw[paneID] = was
		f.later(farStateSettle-since, f.changed)
	}
	return row, false
}

// known is whether the owner's row of a chat is known.
func (f *farStates) known(paneID string) bool {
	row, _, _ := f.kept(paneID)
	return row != nil
}

// kept is the owner's row of a chat, with the workspace it is in.
func (f *farStates) kept(paneID string) (row *jsonx.Object, spaceID string, space *jsonx.Object) {
	address := fromCoreID(paneID)
	machine := MachineOf(address)
	f.mu.Lock()
	defer f.mu.Unlock()
	m := f.by[machine]
	if m == nil || m.state == nil {
		return nil, "", nil
	}
	row = objOf(objOf(m.state.Val("panes")).Val(coreID(strings.TrimPrefix(address, machine+"/"))))
	spaceID = strOf(row.Val("workspace"))
	return row, spaceID, objOf(objOf(m.state.Val("workspaces")).Val(spaceID))
}

// farStatus is a status as both computers' hc tells it: whether a chat that
// is through was looked at is each one's own.
func farStatus(v any) any {
	if v == "done" {
		return "idle"
	}
	return orEmpty(v)
}

// follow asks machine over and over while its chats are listed here.
func (f *farStates) follow(machine string, m *farStateSeen) {
	for f.listed(machine) {
		began := f.now()
		news, rest := f.once(machine, m)
		if news {
			f.changed()
		}
		if rest == 0 {
			rest = farStateRest
			if f.now().Sub(began) < farStateBusy {
				rest = farStateBusy
			}
		}
		f.rest(rest)
	}
	f.mu.Lock()
	delete(f.by, machine)
	f.mu.Unlock()
	if f.listed(machine) { // again, since it was looked
		f.changed()
	}
}

// once is one question: whether what is known changed, and how long the
// machine is left alone when it couldn't say.
func (f *farStates) once(machine string, m *farStateSeen) (news bool, rest time.Duration) {
	f.mu.Lock()
	have := m.sum
	f.mu.Unlock()
	q := url.Values{"have": {have}, "wait": {strconv.Itoa(int(farStateHold / time.Second))}}
	a, e := f.ask(context.Background(), machine, FarRequest{Method: http.MethodGet, Path: farStatePath + "?" + q.Encode(), Polled: true, Timeout: farStateHold + 10*time.Second})
	var o *jsonx.Object
	rest = farAlmaRetry
	switch {
	case e == nil:
		status := a.Status
		if o = a.JSON(); status != http.StatusOK {
			o = nil
		}
	case e.Code == "too_old":
		rest = farStateOld
	}
	sum, _ := o.Val("sum").(string)
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case sum == "":
		// Its rows are of a moment that is over: this computer's own reading
		// stands alone until it answers again.
		news = m.state != nil
		m.state, m.sum = nil, ""
		return news, rest
	case sum != m.sum && o.Has("panes"):
		if farAsleep(o) != farAsleep(m.state) && f.slept != nil {
			go f.slept(machine)
		}
		if f.archived != nil && o.Val("archive") != m.state.Val("archive") {
			go f.archived(machine)
		}
		m.end(o, f.now())
		m.state, m.sum = o, sum
		return true, 0
	}
	return false, 0
}

// end notes which chats are done as state has them, at now. When one ended
// that already was the first time isn't known; it was last at work then.
func (m *farStateSeen) end(state *jsonx.Object, now time.Time) {
	first, ended := m.ended == nil, map[string]time.Time{}
	panes := objOf(state.Val("panes"))
	for _, id := range panes.Keys() {
		row := objOf(panes.Val(id))
		if row.Val("agent_status") != "done" {
			continue
		}
		at, known := m.ended[id]
		switch active := jsonx.ToNumber(row.Val("last_active")); {
		case known:
		case !first:
			at = now
		case active > 0:
			at = time.UnixMilli(int64(active))
		}
		ended[id] = at
	}
	m.ended = ended
}

// endedAt is since when a chat here is done on its computer.
func (f *farStates) endedAt(paneID string) time.Time {
	address := fromCoreID(paneID)
	machine := MachineOf(address)
	f.mu.Lock()
	defer f.mu.Unlock()
	if m := f.by[machine]; m != nil {
		return m.ended[coreID(strings.TrimPrefix(address, machine+"/"))]
	}
	return time.Time{}
}

// farAsleep is the chats asleep in a state, as one string.
func farAsleep(state *jsonx.Object) string {
	var ids []string
	if state != nil {
		panes := objOf(state.Val("panes"))
		for _, id := range panes.Keys() {
			if objOf(panes.Val(id)).Val("sleeping") == true {
				ids = append(ids, id)
			}
		}
	}
	slices.Sort(ids)
	return strings.Join(ids, " ")
}

// named is the name a tab or a workspace was given there from here, before
// that Alma's next word has it.
func (f *farStates) named(machine, in, id, label string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := f.by[machine]
	if m == nil || m.state == nil {
		return
	}
	// The answers are shared with who is reading them: a copy is changed.
	state := m.state.Clone()
	switch in {
	case "tab":
		panes := jsonx.Assign(jsonx.NewObject(), objOf(state.Val("panes")))
		for _, k := range panes.Keys() {
			if row := objOf(panes.Val(k)); row.Val("tab") == id {
				row = row.Clone()
				row.Set("tab_label", label)
				panes.Set(k, row)
			}
		}
		state.Set("panes", panes)
	case "workspace":
		spaces := jsonx.Assign(jsonx.NewObject(), objOf(state.Val("workspaces")))
		if w := objOf(spaces.Val(id)); w != nil {
			w = w.Clone()
			w.Set("label", label)
			spaces.Set(id, w)
		}
		state.Set("workspaces", spaces)
	}
	m.state = state
}

// farStates is the one there is.
func (rt *Runtime) farStates() *farStates {
	rt.farStateOnce.Do(func() {
		rt.farStateKept = &farStates{ask: rt.farAlmas().Ask, now: time.Now, listed: rt.farListed, rest: time.Sleep, changed: rt.Hub.Redecorate, later: func(d time.Duration, fn func()) { time.AfterFunc(d, fn) }, slept: rt.farSlept, archived: func(machine string) { rt.farMerges().again(machine) }, by: map[string]*farStateSeen{}}
	})
	return rt.farStateKept
}

// farSlept reads which of machine's chats are asleep.
func (rt *Runtime) farSlept(machine string) {
	if rt.CoreSource != nil && rt.CoreSource.Far != nil {
		rt.CoreSource.Far.Again(machine)
	}
}

// farListed is whether this computer's list has a chat of machine.
func (rt *Runtime) farListed(machine string) bool {
	for _, p := range objsIn(rt.Hub.RawSnapshot().Val("panes")) {
		if id, _ := p.Val("pane_id").(string); isCoreID(id) && MachineOf(fromCoreID(id)) == machine {
			return true
		}
	}
	return false
}

// farPane is whether a pane is another computer's, not a WSL distro's.
func (rt *Runtime) farPane(paneID string) bool {
	return isCoreID(paneID) && MachineOf(fromCoreID(paneID)) != "" && rt.Router != nil && rt.Router.elsewhere(paneID) != ""
}

// farKnown is whether the owner's row of another computer's chat is known.
func (rt *Runtime) farKnown(paneID string) bool {
	if !rt.farPane(paneID) {
		return false
	}
	return rt.farStates().known(paneID)
}

// farExtras lays the owner's row of a chat over what this computer adds to
// it: own, the snapshot's extras (paneextras.go).
func (rt *Runtime) farExtras(paneID string, raw, own *jsonx.Object) *jsonx.Object {
	if !rt.farPane(paneID) {
		return own
	}
	row, settled := rt.farStates().row(paneID, raw)
	if row == nil {
		return own
	}
	// One Alma goes on with it after a usage limit, and it is the owner.
	rt.Resume.leave(paneID)
	out := own
	if out == nil {
		out = jsonx.NewObject()
	}
	shown := func(k string) any {
		if v, ok := out.Get(k); ok {
			return v
		}
		return raw.Val(k)
	}
	for _, k := range farRowKeys {
		v := row.Val(k)
		if k == "agent_session" && jsonx.Truthy(shown(k)) && strOf(objOf(v).Val("kind")) != "id" {
			continue // a file there: the transcript is fetched by its id
		}
		if v != nil {
			out.Set(k, v)
		}
	}
	if raw.Val("sleeping") == true || out.Val("sleeping") == true {
		return out
	}
	if v := row.Val("agent"); v != nil && !jsonx.Truthy(shown("agent")) {
		// Its agent quit and it is still a chat there: it is being put to
		// sleep, or the line to it broke.
		out.Set("agent", v)
	} else if !settled {
		if row.Val("agent_status") == "working" && shown("agent_status") == "idle" {
			// It stopped here a moment ago, and its computer is about to say
			// how. Idle in between, it would never go from working to done,
			// which is what the user is told of.
			out.Set("agent_status", "working")
		}
		return out
	}
	theirs := orEmpty(row.Val("agent_status"))
	if theirs == "done" && rt.lookedAt(paneID, rt.farStates().endedAt(paneID).UnixMilli()) {
		theirs = "idle"
	}
	// One that is done here stays so though it was looked at there.
	if ours := orEmpty(shown("agent_status")); ours != theirs && (ours != "done" || theirs != "idle") {
		out.Set("agent_status", theirs)
	}
	for _, k := range farRowStatus[1:] {
		switch v := row.Val(k); {
		case v != nil:
			out.Set(k, v)
		case raw.Val(k) != nil:
			out.Set(k, nil)
		default:
			out.Delete(k)
		}
	}
	return out
}

// farPlace is the tab or the workspace ("tab", "workspace") panes are in on
// their own computer, and one of them; "" when they are not all in one there,
// or it isn't known. One its Alma doesn't list yet is left out.
func (rt *Runtime) farPlace(in string, panes []*jsonx.Object) (machine, id, pane string) {
	for i, p := range panes {
		at, _ := p.Val("pane_id").(string)
		if !rt.farPane(at) || i > 0 && MachineOf(fromCoreID(at)) != machine {
			return "", "", ""
		}
		machine = MachineOf(fromCoreID(at))
		row, there, _ := rt.farStates().kept(at)
		if in == "tab" {
			there = strOf(row.Val("tab"))
		}
		switch {
		case there == "":
		case id == "":
			id, pane = there, at
		case id != there:
			return "", "", ""
		}
	}
	return machine, id, pane
}

// farLabelTabs gives the tabs that have no name here the one they have on
// their own computer.
func (rt *Runtime) farLabelTabs(tabs, panes []any) []any {
	var in map[string][]*jsonx.Object
	for _, p := range objsIn(panes) {
		if id, _ := p.Val("pane_id").(string); isCoreID(id) && MachineOf(fromCoreID(id)) != "" {
			if in == nil {
				in = map[string][]*jsonx.Object{}
			}
			in[key(p.Val("tab_id"))] = nil
		}
	}
	if in == nil {
		return tabs
	}
	for _, p := range objsIn(panes) {
		k := key(p.Val("tab_id"))
		if list, ok := in[k]; ok {
			in[k] = append(list, p)
		}
	}
	out, copied := tabs, false
	for i, v := range tabs {
		t := objOf(v)
		if t == nil || jsonx.Truthy(t.Val("label")) {
			continue
		}
		_, id, pane := rt.farPlace("tab", in[key(t.Val("tab_id"))])
		if id == "" {
			continue
		}
		row, _, _ := rt.farStates().kept(pane)
		label := row.Val("tab_label")
		if !jsonx.Truthy(label) {
			continue
		}
		if !copied {
			out, copied = append([]any(nil), tabs...), true
		}
		t = t.Clone()
		t.Set("label", label)
		out[i] = t
	}
	return out
}

// farSpaceExtras lays the owner's own fields of a workspace over what this
// computer adds to it.
func (rt *Runtime) farSpaceExtras(workspaceID string, panes []any, own *jsonx.Object) *jsonx.Object {
	_, id, pane := rt.farPlace("workspace", farIn("workspace_id", workspaceID, panes))
	if id == "" {
		return own
	}
	_, _, theirs := rt.farStates().kept(pane)
	if theirs == nil {
		return own
	}
	out := own
	if out == nil {
		out = jsonx.NewObject()
	}
	for _, k := range farSpaceKeys[2:] {
		if v := theirs.Val(k); v != nil {
			out.Set(k, v)
		} else {
			out.Delete(k)
		}
	}
	if l := theirs.Val("label"); jsonx.Truthy(l) && !rt.farNamedHere(workspaceID) {
		out.Set("label", l)
	}
	return out
}

// farIn is the panes of one tab ("tab_id") or workspace ("workspace_id").
func farIn(by, id string, panes []any) (out []*jsonx.Object) {
	for _, p := range objsIn(panes) {
		if p.Val(by) == id {
			out = append(out, p)
		}
	}
	return out
}

// farNamedHere is whether a workspace was given its name on this computer:
// without one it goes by its folder.
func (rt *Runtime) farNamedHere(workspaceID string) bool {
	raw := rt.Hub.RawSnapshot()
	for _, w := range objsIn(raw.Val("workspaces")) {
		if w.Val("workspace_id") != workspaceID {
			continue
		}
		label, _ := w.Val("label").(string)
		dirs := []any{w.Val("folder")}
		for _, p := range objsIn(raw.Val("panes")) {
			if p.Val("workspace_id") == workspaceID {
				dirs = append(dirs, p.Val("cwd"), p.Val("foreground_cwd"))
			}
		}
		for _, d := range dirs {
			if label == placeName(d, rt.o.Home) {
				return false
			}
		}
		return label != ""
	}
	return false
}

// farRename names a tab or a workspace of another computer over there, so it
// has the name in that computer's own list too, on every screen of either:
// the answer, or false when this computer is to keep the name to itself, as
// it does with no Alma over there.
func (s *Service) farRename(ctx context.Context, method string, params any) (*jsonx.Object, bool) {
	in, is := strings.CutSuffix(method, ".rename")
	p := objOf(params)
	if !is || p == nil || s.Runtime == nil || s.Runtime.Hub == nil {
		return nil, false
	}
	id, _ := p.Val(in + "_id").(string)
	label, ok := p.Val("label").(string)
	snap := s.Runtime.Hub.CurrentSnapshot()
	panes, _ := snap.Val("panes").([]any)
	machine, there, _ := s.Runtime.farPlace(in, farIn(in+"_id", id, panes))
	if id == "" || !ok || there == "" {
		return nil, false
	}
	head := http.Header{"Content-Type": {"application/json"}}
	body := jsonx.MarshalString(obj("method", method, "params", obj(in+"_id", there, "label", label)))
	a, e := s.Runtime.farAlmas().Ask(ctx, machine, FarRequest{Method: http.MethodPost, Path: "/api/herdr/rpc", Header: head, Body: []byte(body)})
	if e != nil {
		return nil, false // the name is worth having here at least
	}
	status, answer := a.Status, a.JSON()
	if status != http.StatusOK || answer == nil {
		return nil, false
	}
	// A name this computer gave it before would hide that one.
	for _, o := range objsIn(s.Runtime.Hub.RawSnapshot().Val(in + "s")) {
		if o.Val(in+"_id") == id && jsonx.Truthy(o.Val("label")) && (in == "tab" || s.Runtime.farNamedHere(id)) {
			_, _, _ = s.RPC(ctx, method, obj(in+"_id", id, "label", ""), true)
		}
	}
	s.Runtime.farStates().named(machine, in, there, label)
	s.Runtime.Hub.Redecorate()
	return answer, true
}
