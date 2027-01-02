package herdr

// G53 (PLAN.md): HerdrHub's state between snapshots (hub.ts apply,
// decorate, rollUp, setOnline, herdrMessage, onEvent's title rule), apart
// from its reads and timers: what Go's hub sends for each snapshot is what
// Node's sends.

import (
	"bytes"
	"sync/atomic"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// pressing is hub.ts PRESSING: statuses by how much they need the person.
var pressing = []string{"blocked", "working", "done", "idle"}

// HubState is HerdrHub's memory of the snapshots it sent.
type HubState struct {
	// PaneExtras adds Alma's own fields to a pane (setPaneExtras); nil
	// answers are undefined.
	PaneExtras func(paneID string, pane *jsonx.Object) *jsonx.Object
	// WorkspaceExtras adds Alma's own fields to a workspace
	// (setWorkspaceExtras); panes are the decorated snapshot's.
	WorkspaceExtras func(workspaceID string, panes []any) *jsonx.Object
	// TabExtras is the tabs with Alma's own fields on them, the same list
	// when there are none; panes are the decorated snapshot's.
	TabExtras func(tabs, panes []any) []any

	// AskedAt is since when a pane has waited on the person for what it asks
	// now (0: not known). Two approvals with hardly any work between them
	// leave its status "blocked" in every snapshot: the later time is what
	// tells the second one.
	AskedAt func(paneID string) float64
	asked   map[string]float64

	// enc is the last snapshot's JSON (nil: none sent since online);
	// scratch is a buffer a snapshot like the last one was written into,
	// for the next.
	enc      *snapEnc
	encSize  int
	scratch  []byte
	snapshot *jsonx.Object
	// current is snapshot, for readers outside the hub's lock (Current).
	current    atomic.Pointer[jsonx.Object]
	rawCurrent atomic.Pointer[jsonx.Object]
	raw        *jsonx.Object
	agents  map[string]paneAgent
	exited  map[string]*jsonx.Object
	status  map[string]string
	// agentsSpare and idsSpare are Decorate's maps to fill next.
	agentsSpare map[string]paneAgent
	idsSpare    map[string]bool
	titles  map[string]string
	online  bool
	reason  *string
}

type paneAgent struct{ agent, status string }

// key is a JS Map key for an id value.
func key(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return "\x00" + jsonx.MarshalString(v)
}

// orEmpty is v ?? "".
func orEmpty(v any) any {
	if v == nil {
		return ""
	}
	return v
}

// sameJSONAt is JSON.stringify(a[k]) === JSON.stringify(b[k]), undefined
// only equal to undefined. One value, or two equal strings, are the same
// without marshalling; others are written into bufs, kept by the caller
// for the next pane (a string of each, per pane per read, was the most of
// a still read's roll-up).
func sameJSONAt(a, b *jsonx.Object, k string, bufs *[2]bytes.Buffer) bool {
	av, aok := a.Get(k)
	bv, bok := b.Get(k)
	if aok != bok {
		return false
	}
	if !aok {
		return true
	}
	switch x := av.(type) {
	case *jsonx.Object:
		if y, ok := bv.(*jsonx.Object); ok && x == y {
			return true
		}
	case string:
		if y, ok := bv.(string); ok && x == y {
			return true
		}
	case nil:
		if bv == nil {
			return true
		}
	}
	bufs[0].Reset()
	bufs[1].Reset()
	jsonx.MarshalTo(&bufs[0], av)
	jsonx.MarshalTo(&bufs[1], bv)
	return bytes.Equal(bufs[0].Bytes(), bufs[1].Bytes())
}

// RollUp is hub.ts rollUp: the snapshot with the decorated panes, and the
// tabs' statuses and the agents list made to agree with them.
func RollUp(raw *jsonx.Object, panes []any) *jsonx.Object {
	before := map[string]*jsonx.Object{}
	rawPanes, _ := raw.Val("panes").([]any)
	for _, v := range rawPanes {
		if p := objOf(v); p != nil {
			before[key(p.Val("pane_id"))] = p
		}
	}
	var changed []*jsonx.Object
	var bufs [2]bytes.Buffer
	for _, v := range panes {
		p := objOf(v)
		if p == nil {
			continue
		}
		was := before[key(p.Val("pane_id"))]
		if was == nil || was == p {
			continue
		}
		if !sameJS(was.Val("agent_status"), p.Val("agent_status")) || !sameJSONAt(was, p, "agent_session", &bufs) {
			changed = append(changed, p)
		}
	}
	out := raw.Clone()
	out.Set("panes", panes)
	if len(changed) == 0 {
		return out
	}
	tabsChanged := map[string]bool{}
	for _, p := range changed {
		if !sameJS(before[key(p.Val("pane_id"))].Val("agent_status"), p.Val("agent_status")) {
			tabsChanged[key(p.Val("tab_id"))] = true
		}
	}
	if tabs, ok := raw.Val("tabs").([]any); ok && len(tabsChanged) > 0 {
		// The agents' statuses by tab, in pane order, gathered once: a
		// walk of every pane for each changed tab was most of a read's
		// roll-up with hundreds of agents asleep at once.
		var byTab map[any][]any
		next := make([]any, len(tabs))
		for i, v := range tabs {
			next[i] = v
			t := objOf(v)
			if t == nil || !jsonx.Truthy(t.Val("tab_id")) || !tabsChanged[key(t.Val("tab_id"))] {
				continue
			}
			var statuses []any
			if tid := t.Val("tab_id"); scalarJS(tid) {
				if byTab == nil {
					byTab = agentStatusesByTab(panes)
				}
				statuses = byTab[tid]
			} else {
				for _, pv := range panes {
					if p := objOf(pv); p != nil && sameJS(p.Val("tab_id"), tid) && jsonx.Truthy(p.Val("agent")) {
						statuses = append(statuses, orEmpty(p.Val("agent_status")))
					}
				}
			}
			for _, s := range pressing {
				if !includes(statuses, s) {
					continue
				}
				if !sameJS(s, t.Val("agent_status")) {
					c := t.Clone()
					c.Set("agent_status", s)
					next[i] = c
				}
				break
			}
		}
		out.Set("tabs", next)
	}
	if agents, ok := raw.Val("agents").([]any); ok {
		byPane := map[string]*jsonx.Object{}
		for _, p := range changed {
			byPane[key(p.Val("pane_id"))] = p
		}
		next := make([]any, len(agents))
		for i, v := range agents {
			next[i] = v
			a := objOf(v)
			if a == nil || !jsonx.Truthy(a.Val("pane_id")) {
				continue
			}
			p := byPane[key(a.Val("pane_id"))]
			if p == nil {
				continue
			}
			c := a.Clone()
			if st, ok := p.Get("agent_status"); ok {
				c.Set("agent_status", st)
			} else {
				c.Delete("agent_status")
			}
			if s := p.Val("agent_session"); jsonx.Truthy(s) {
				c.Set("agent_session", s)
			}
			next[i] = c
		}
		out.Set("agents", next)
	}
	return out
}

// scalarJS is whether v is a JSON value sameJS compares as Go's == does,
// so it can key a map: a string, number or boolean.
func scalarJS(v any) bool {
	switch v.(type) {
	case string, float64, bool:
		return true
	}
	return false
}

// agentStatusesByTab is, for each tab id that is a scalar, the statuses
// (orEmpty) of the panes in it that have an agent, in pane order.
func agentStatusesByTab(panes []any) map[any][]any {
	out := map[any][]any{}
	for _, pv := range panes {
		p := objOf(pv)
		if p == nil {
			continue
		}
		tid := p.Val("tab_id")
		if !scalarJS(tid) || !jsonx.Truthy(p.Val("agent")) {
			continue
		}
		out[tid] = append(out[tid], orEmpty(p.Val("agent_status")))
	}
	return out
}

// sameJS is === for JSON values (objects by identity).
func sameJS(a, b any) bool {
	switch x := a.(type) {
	case *jsonx.Object:
		y, ok := b.(*jsonx.Object)
		return ok && x == y
	case []any:
		y, ok := b.([]any)
		return ok && len(x) == len(y) && (len(x) == 0 && false || len(x) > 0 && &x[0] == &y[0])
	}
	return a == b
}

func includes(list []any, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// Decorate is hub.ts decorate: Alma's fields on the panes, agent_exited on
// a pane whose agent left mid-turn, the roll-up and the workspaces' fields.
func (h *HubState) Decorate(raw *jsonx.Object, now float64) *jsonx.Object {
	h.rawCurrent.Store(raw)
	rawPanes, ok := raw.Val("panes").([]any)
	if !ok {
		return raw
	}
	if h.exited == nil {
		h.exited = map[string]*jsonx.Object{}
	}
	// The last read but one's maps, emptied: two of 485 entries were made
	// for every read.
	agents, ids := h.agentsSpare, h.idsSpare
	if agents == nil {
		agents, ids = map[string]paneAgent{}, map[string]bool{}
	}
	clear(agents)
	clear(ids)
	panes := make([]any, len(rawPanes))
	for i, v := range rawPanes {
		p := objOf(v)
		if p == nil {
			panes[i] = v
			continue
		}
		pane := p
		if h.PaneExtras != nil {
			if more := h.PaneExtras(jsonx.ToString(p.Val("pane_id")), p); more != nil {
				pane = jsonx.Assign(p, more)
			}
		}
		id := key(pane.Val("pane_id"))
		ids[id] = true
		if a := pane.Val("agent"); jsonx.Truthy(a) {
			agents[id] = paneAgent{agent: jsonx.ToString(a), status: jsonx.ToString(orEmpty(pane.Val("agent_status")))}
			delete(h.exited, id)
			panes[i] = pane
			continue
		}
		if was, ok := h.agents[id]; ok && (was.status == "working" || was.status == "blocked") {
			e := jsonx.NewRecord(2)
			e.Set("agent", was.agent)
			e.Set("at", now)
			h.exited[id] = e
		}
		if e := h.exited[id]; e != nil {
			c := pane.Clone()
			c.Set("agent_exited", e)
			pane = c
		}
		panes[i] = pane
	}
	for id := range h.exited {
		if !ids[id] {
			delete(h.exited, id)
		}
	}
	h.agentsSpare, h.idsSpare = h.agents, ids
	h.agents = agents
	out := RollUp(raw, panes)
	if tabs, ok := out.Val("tabs").([]any); ok && h.TabExtras != nil && len(tabs) > 0 {
		out.Set("tabs", h.TabExtras(tabs, panes)) // RollUp's own copy
	}
	ws, ok := out.Val("workspaces").([]any)
	if h.WorkspaceExtras == nil || !ok {
		return out
	}
	next := make([]any, len(ws))
	for i, v := range ws {
		next[i] = v
		w := objOf(v)
		if w == nil {
			continue
		}
		if more := h.WorkspaceExtras(jsonx.ToString(w.Val("workspace_id")), panes); more != nil {
			next[i] = jsonx.Assign(w, more)
		}
	}
	res := out.Clone()
	res.Set("workspaces", next)
	return res
}

// Apply is hub.ts apply: the decorated snapshot, whether it differs from
// the last one sent, and the agents' status changes (none on the first).
func (h *HubState) Apply(raw *jsonx.Object, now float64) (snap *jsonx.Object, changed bool, changes []*jsonx.Object) {
	h.raw = raw
	h.rawCurrent.Store(raw)
	snap = h.Decorate(raw, now)
	e := encodeSnapshot(snap, h.scratch, h.encSize)
	h.encSize = len(e.b)
	first := h.enc == nil
	changed = first || !bytes.Equal(h.enc.b, e.b)
	if changed {
		h.scratch = nil // the bytes go out to the clients
	} else {
		// The same bytes: the last encoding serves this snapshot too, and
		// the new one's buffer the next read.
		h.scratch = e.msg
		e = &snapEnc{snap: snap, b: h.enc.b, vals: h.enc.vals, lists: h.enc.lists, msg: h.enc.msg, sum: h.enc.sum}
	}
	h.enc = e
	keepSnapEnc(e)
	h.snapshot = snap
	h.current.Store(snap)

	panes, _ := snap.Val("panes").([]any)
	next := map[string]string{}
	asked, nextAsked := h.asked, map[string]float64{}
	for _, v := range panes {
		p := objOf(v)
		if p == nil || !jsonx.Truthy(p.Val("agent")) {
			continue
		}
		to := jsonx.ToString(orEmpty(p.Val("agent_status")))
		id := key(p.Val("pane_id"))
		next[id] = to
		prev, had := h.status[id]
		if to == "blocked" && h.AskedAt != nil {
			if at := h.AskedAt(id); at > 0 {
				if was := asked[id]; prev == to && was > 0 && at > was {
					prev = "working" // as it was, too short to be seen
				}
				nextAsked[id] = at
			}
		}
		if !first && had && prev != to {
			c := jsonx.NewRecord(8)
			setDefined(c, "pane_id", p)
			setDefined(c, "tab_id", p)
			setDefined(c, "workspace_id", p)
			c.Set("agent", p.Val("agent"))
			c.Set("title", orEmpty(p.Val("terminal_title_stripped")))
			c.Set("from", prev)
			c.Set("to", to)
			c.Set("at", now)
			changes = append(changes, c)
		}
	}
	h.status, h.asked = next, nextAsked
	if len(h.titles) > 0 {
		live := map[string]bool{}
		for _, v := range panes {
			if p := objOf(v); p != nil {
				live[key(p.Val("terminal_id"))] = true
			}
		}
		for id := range h.titles {
			if !live[id] {
				delete(h.titles, id)
			}
		}
	}
	return snap, changed, changes
}

func setDefined(dst *jsonx.Object, k string, src *jsonx.Object) {
	if v, ok := src.Get(k); ok {
		dst.Set(k, v)
	}
}

// Redecorate is hub.ts redecorate: the last snapshot again, its extras
// read anew (ok false: nothing to send).
func (h *HubState) Redecorate(now float64) (snap *jsonx.Object, changed bool, changes []*jsonx.Object, ok bool) {
	if h.raw == nil || !h.online {
		return nil, false, nil, false
	}
	snap, changed, changes = h.Apply(h.raw, now)
	return snap, changed, changes, true
}

// Snapshot is the last snapshot sent (currentSnapshot), nil before one.
func (h *HubState) Snapshot() *jsonx.Object { return h.snapshot }

// Current is Snapshot without the hub's lock: the pane and workspace
// extras run under it and read the snapshot sent last, as Node's do
// while decorating the next one.
func (h *HubState) Current() *jsonx.Object { return h.current.Load() }

// RawCurrent is the raw snapshot currently being decorated or last applied.
func (h *HubState) RawCurrent() *jsonx.Object { return h.rawCurrent.Load() }

// Online is isOnline.
func (h *HubState) Online() bool { return h.online }

// Reason is whyOffline ("" with ok false: undefined).
func (h *HubState) Reason() (string, bool) {
	if h.reason == nil {
		return "", false
	}
	return *h.reason, true
}

// SetOnline is hub.ts setOnline: whether the herdr message goes out.
// reason nil is undefined.
func (h *HubState) SetOnline(on bool, reason *string) bool {
	changed := h.online != on || (!on && !sameReason(reason, h.reason))
	if on {
		h.reason = nil
	} else {
		h.reason = reason
	}
	if !changed {
		return false
	}
	h.online = on
	if !on {
		h.status = map[string]string{}
		h.enc = nil
	}
	return true
}

func sameReason(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// HerdrMessage is hub.ts herdrMessage; setup is setup?.() (nil:
// undefined).
func (h *HubState) HerdrMessage(setup *jsonx.Object) *jsonx.Object {
	m := jsonx.NewRecord(4)
	m.Set("type", "herdr")
	m.Set("online", h.online)
	if h.reason != nil {
		m.Set("reason", *h.reason)
	}
	if !h.online {
		if setup != nil {
			m.Set("setup", setup)
		}
		return m
	}
	if setup != nil {
		if agents, ok := setup.Val("agents").([]any); ok && len(agents) > 0 {
			s := jsonx.NewRecord(3)
			setDefined(s, "phase", setup)
			s.Set("agents", agents)
			setDefined(s, "installable", setup)
			m.Set("setup", s)
		}
	}
	return m
}

// TitleOnly is onEvent's title rule: a title event whose title, without
// its spinner, is the terminal's last one (it waits SPINNER_TITLE_MS).
func (h *HubState) TitleOnly(terminal, title string) bool {
	if h.titles == nil {
		h.titles = map[string]string{}
	}
	t := Spinnerless(title)
	was, had := h.titles[terminal]
	h.titles[terminal] = t
	return had && was == t
}
