package herdr

// What is started or closed in a workspace of another computer is done by its
// own Alma: a new tab, its agent, a new workspace, a worktree, the closing of
// one. hc could open the terminal from here, and did, but the rest was this
// computer's: its sign-ins weren't there to choose from, a worktree was made
// with its git settings in its folder, its permission setting was used, and
// the other Alma never heard of any of it. Now the call goes over as it is,
// and is made from here, as before, only when that Alma surely wasn't asked.

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
)

const (
	farProgressPath = "/api/herdr/far-progress"
	// farMakes is how long the other Alma has for a worktree, whose set-up
	// script may install a project's packages: just under what hc runs a
	// command for.
	farMakes = 580 * time.Second
	// farLaunchLost is how long a chat being started there is asked about
	// while that computer doesn't answer.
	farLaunchLost = 2 * time.Minute
	// farNotesKept is how long the steps of what was made are kept, and
	// farNotesHold how long a question for the next one is held.
	farNotesKept = 10 * time.Minute
	farNotesHold = 5 * time.Second
	// farNotesMost is how many steps of one thing are kept: a handful is told.
	farNotesMost = 100
)

var farJSON = http.Header{"Content-Type": {"application/json"}}

// farSpace is a workspace of this computer's list as its own computer has it:
// "" for one of this computer's, for one no chat is open in, and while its
// Alma hasn't said.
func (rt *Runtime) farSpace(id string) (machine, there string) {
	if id == "" || rt == nil || rt.Hub == nil || rt.Router == nil {
		return "", ""
	}
	panes, _ := rt.Hub.CurrentSnapshot().Val("panes").([]any)
	machine, there, _ = rt.farPlace("workspace", farIn("workspace_id", id, panes))
	if there == "" {
		return "", ""
	}
	return machine, there
}

// farSpaceHere is the workspace of this computer's list that has the chats of
// one of machine's, "" when it has none or they are in several.
func (rt *Runtime) farSpaceHere(machine, there string) string {
	id := ""
	for _, p := range objsIn(rt.Hub.CurrentSnapshot().Val("panes")) {
		at, _ := p.Val("pane_id").(string)
		if !rt.farPane(at) || MachineOf(fromCoreID(at)) != machine {
			continue
		}
		if _, space, _ := rt.farStates().kept(at); space != there {
			continue
		}
		in, _ := p.Val("workspace_id").(string)
		if id != "" && in != id {
			return ""
		}
		id = in
	}
	return id
}

// farAllIn is whether every chat its own computer has in a workspace is in
// this one here: one that was put elsewhere isn't closed with it.
func (rt *Runtime) farAllIn(machine, there, id string) bool {
	in := map[string]bool{}
	for _, p := range objsIn(rt.Hub.CurrentSnapshot().Val("panes")) {
		if at, _ := p.Val("pane_id").(string); p.Val("workspace_id") == id {
			in[at] = true
		}
	}
	for _, own := range rt.farStates().inSpace(machine, there) {
		if !in[farSleepPrefix(machine)+fromCoreID(own)] {
			return false
		}
	}
	return true
}

// inSpace is the chats machine's Alma has in one of its workspaces.
func (f *farStates) inSpace(machine, spaceID string) (panes []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := f.by[machine]
	if m == nil || m.state == nil {
		return nil
	}
	by := objOf(m.state.Val("panes"))
	for _, id := range by.Keys() {
		if objOf(by.Val(id)).Val("workspace") == spaceID {
			panes = append(panes, id)
		}
	}
	return panes
}

// farCall is one call of POST /api/herdr/rpc made by the Alma of the computer
// it is about, and its answer with this computer's ids. done is false for one
// that is to be made here.
func (s *Service) farCall(ctx context.Context, method string, params any) (status int, answer *jsonx.Object, done bool) {
	if a, ok := s.farRename(ctx, method, params); ok { // farstate.go
		return http.StatusOK, a, true
	}
	p := objOf(params)
	if p == nil || s.Runtime == nil || s.Runtime.Hub == nil || s.Runtime.Router == nil {
		return 0, nil, false
	}
	rt := s.Runtime
	machine, q, took := "", p.Clone(), time.Duration(0)
	space, _ := strAt(p, "workspace_id")
	switch method {
	case "tab.create":
		// In a workspace this computer put together itself the new tab
		// would show up somewhere else, and one opened for a chat of this
		// computer's is this computer's to open.
		m, there := rt.farSpace(space)
		if there == "" || there != space || p.Has(CoreParentParam) || p.Has(CoreLeadParam) {
			return 0, nil, false
		}
		machine = m
		q.Set("focus", false) // somebody may be looking at something else there
	case "workspace.create":
		m, _ := strAt(p, MachineParam)
		if m == "" || rt.Router.elsewhere(farSleepPrefix(m)+"t") == "" {
			return 0, nil, false
		}
		machine = m
		q.Delete(MachineParam)
		q.Set("backend", "hc") // the old herdr's can't be seen from here
		q.Set("focus", false)
	case "agent.start":
		pane, _ := strAt(p, "pane_id")
		address := rt.Router.elsewhere(pane)
		if address == "" {
			return 0, nil, false
		}
		machine = MachineOf(address)
		q.Set("pane_id", coreID(strings.TrimPrefix(address, machine+"/")))
	case "workspace.close":
		m, there := rt.farSpace(space)
		if there == "" || !rt.farAllIn(m, there, space) {
			return 0, nil, false
		}
		machine = m
		q.Set("workspace_id", there)
	default:
		return 0, nil, false
	}
	if wt := objOf(p.Val("worktree")); jsonx.Truthy(p.Val("worktree")) {
		took = farMakes
		if id := trimmedStr(wt.Val("progress")); id != "" {
			defer s.farProgress(ctx, machine, id)()
		}
	}
	body := jsonx.MarshalString(obj("method", method, "params", q))
	a, e := rt.farAlmas().Ask(ctx, machine, FarRequest{Method: http.MethodPost, Path: "/api/herdr/rpc", Header: farJSON, Body: []byte(body), Timeout: took})
	if e != nil {
		if e.Unasked {
			return 0, nil, false
		}
		return e.Status, e.Object(), true
	}
	status, answer = a.Status, a.JSON()
	if farUnknown(status, answer) {
		return 0, nil, false
	}
	if answer == nil {
		return http.StatusBadGateway, obj("error", obj("code", "bad_answer", "message", "Alma on "+machine+" gave no answer that can be read")), true
	}
	if status >= 300 || jsonx.Truthy(answer.Val("error")) {
		return status, answer, true
	}
	result := objOf(answer.Val("result"))
	switch method {
	case "tab.create", "workspace.create":
		s.farOpened(ctx, machine, result)
	case "agent.start":
		pane, _ := strAt(p, "pane_id")
		if on := objOf(result.Val("agent")); on != nil {
			on.Set("pane_id", pane)
		}
		if name, _ := strAt(p, "name"); name != "" {
			if core, ok := rt.Router.Core.(interface{ Named(name, paneID string) }); ok {
				core.Named(name, pane) // agent.prompt is asked for it by its name
			}
		}
		rt.Hub.Kick()
	case "workspace.close":
		s.farClosed(ctx, space)
	}
	return status, answer, true
}

// farOpened gives what tab.create and workspace.create answered this
// computer's ids, once its own list has the new terminal.
func (s *Service) farOpened(ctx context.Context, machine string, result *jsonx.Object) {
	root := objOf(result.Val("root_pane"))
	own, _ := root.Val("pane_id").(string)
	if !isCoreID(own) {
		return
	}
	pane := farSleepPrefix(machine) + fromCoreID(own)
	s.farShow(ctx, machine, obj("pane_id", own))
	// And its Alma's row of it, by which the next call knows whose it is.
	for i := 0; i < 20 && !s.Runtime.farKnown(pane) && ctx.Err() == nil; i++ {
		s.pause(100)
	}
	p := s.Runtime.PaneSession(pane)
	for _, k := range []string{"root_pane", "tab", "workspace"} {
		o := objOf(result.Val(k))
		if o == nil {
			continue
		}
		if o.Has("pane_id") {
			o.Set("pane_id", pane)
		}
		for _, id := range []string{"tab_id", "workspace_id"} {
			// A workspace's id crosses with its terminals; a tab's doesn't.
			if v := p.Val(id); jsonx.Truthy(v) {
				if o.Has(id) || id == "tab_id" && k == "tab" {
					o.Set(id, v)
				}
			} else if id == "tab_id" {
				o.Delete(id)
			}
		}
	}
}

// farClosed takes a workspace that was closed over there out of this
// computer's own window too: only that is left of it.
func (s *Service) farClosed(ctx context.Context, space string) {
	_, _, _ = s.RPC(ctx, "workspace.close", obj("workspace_id", space), true)
	s.Runtime.Hub.Kick()
}

// farAlso is the workspaces a client shows as one with another, as machine's
// Alma has them.
func (s *Service) farAlso(machine string, also []any) []any {
	out := []any{}
	for _, v := range also {
		id, _ := v.(string)
		if m, there := s.Runtime.farSpace(id); there != "" && m == machine {
			out = append(out, there)
		}
	}
	return out
}

// farSpaceIDs names the workspaces of an answer about one as this computer's
// list does; one it hasn't got is left out.
func (s *Service) farSpaceIDs(machine, space string, answer *jsonx.Object) {
	if answer.Has("workspace") {
		answer.Set("workspace", space)
	}
	for _, t := range objsIn(answer.Val("worktrees")) {
		if there, _ := t.Val("workspace").(string); there == "" {
			continue
		} else if id := s.Runtime.farSpaceHere(machine, there); id != "" {
			t.Set("workspace", id)
		} else {
			t.Delete("workspace")
		}
	}
}

// farWorktreeGone: the workspace was closed there with its worktree.
func (s *Service) farWorktreeGone(space string) func(*jsonx.Object) {
	return func(*jsonx.Object) { s.farClosed(context.Background(), space) }
}

// Named is an agent somebody else started in one of hc's terminals, by the
// name it is asked for by.
func (s *CoreSource) Named(name, paneID string) {
	s.typing.mu.Lock()
	defer s.typing.mu.Unlock()
	s.typing.started[name] = fromCoreID(paneID)
}

// farLaunch has the workspace's own Alma start the chat (launch.go), with its
// settings and in its worktrees. done is false when it is to be started here.
func (s *Service) farLaunch(req launchReq) (pane, promptError string, typed bool, failure *jsonx.Object, done bool) {
	rt := s.Runtime
	machine, there := rt.farSpace(req.workspace)
	if there == "" || there != req.workspace || req.body == nil {
		return "", "", false, nil, false
	}
	ctx := context.Background() // the run outlives the client's request
	defer s.farProgress(ctx, machine, req.id)()
	body := req.body.Clone()
	body.Delete("group") // which is this computer's
	var lost time.Time
	for {
		a, e := rt.farAlmas().Ask(ctx, machine, FarRequest{Method: http.MethodPost, Path: "/api/herdr/launch", Header: farJSON, Body: []byte(jsonx.MarshalString(body)), Timeout: launchWait + 15*time.Second})
		first := !body.Has("again")
		var answer *jsonx.Object
		if e == nil {
			status := a.Status
			answer = a.JSON()
			if first && farUnknown(status, answer) {
				return "", "", false, nil, false
			}
			if answer == nil {
				e = &FarError{Code: "bad_answer", Message: "Alma on " + machine + " gave no answer that can be read"}
			}
		}
		if e != nil && first && e.Unasked {
			return "", "", false, nil, false
		}
		// From here on only how it is going is asked: it is started once.
		body.Set("again", true)
		if e != nil {
			if now := time.Now(); lost.IsZero() {
				lost = now
			} else if now.Sub(lost) > farLaunchLost {
				return "", "", false, obj("code", e.Code, "message", e.Message), true
			}
			s.launchSleep(2 * time.Second)
			continue
		}
		lost = time.Time{}
		switch answer.Val("state") {
		case "running":
		case "done":
			own, _ := answer.Val("pane_id").(string)
			if isCoreID(own) {
				pane = farSleepPrefix(machine) + fromCoreID(own)
				s.farShow(ctx, machine, obj("pane_id", own))
				if tab := s.tabIDForPane(pane); req.group != nil && s.GroupsChanged != nil && tab != "" {
					s.setTabGroup(tab, req.group)
				}
			}
			promptError, _ = answer.Val("prompt_error").(string)
			return pane, promptError, answer.Val("typed") == true, nil, true
		default:
			if failure = objOf(answer.Val("error")); failure == nil {
				failure = obj("code", "bad_answer", "message", "Alma on "+machine+" gave no answer that can be read")
			}
			return "", "", false, failure, true
		}
	}
}

// farNotes are the steps of what is being made on this computer (a worktree,
// a chat) by the id its client gave: another computer's Alma, which asked for
// it, asks for them and tells its own clients.
type farNotes struct {
	mu   sync.Mutex
	by   map[string]*farNoted
	news chan struct{} // closed at the next one
}

type farNoted struct {
	list []any
	at   time.Time
}

// note keeps a step that was just told.
func (n *farNotes) note(msg *jsonx.Object, now time.Time) {
	id, _ := msg.Val("id").(string)
	if msg.Val("type") != "worktree_progress" || id == "" {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for k, was := range n.by {
		if now.Sub(was.at) > farNotesKept {
			delete(n.by, k)
		}
	}
	if n.by == nil {
		n.by = map[string]*farNoted{}
	}
	on := n.by[id]
	if on == nil {
		on = &farNoted{}
		n.by[id] = on
	}
	on.at = now
	if len(on.list) < farNotesMost {
		on.list = append(on.list, obj("step", msg.Val("step"), "detail", msg.Val("detail")))
	}
	if n.news != nil {
		close(n.news)
		n.news = nil
	}
}

// after is the steps of id from the after-th on, and a channel closed at the
// next one of anything.
func (n *farNotes) after(id string, after int) ([]any, <-chan struct{}) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.news == nil {
		n.news = make(chan struct{})
	}
	if on := n.by[id]; on != nil && after < len(on.list) {
		return append([]any(nil), on.list[after:]...), n.news
	}
	return []any{}, n.news
}

// notify tells this computer's clients, and keeps a step for another's.
func (rt *Runtime) notify(msg *jsonx.Object) {
	rt.farNotes.note(msg, time.Now())
	rt.Hub.Notify(msg)
}

// farProgressRoute is GET /api/herdr/far-progress?id=&after=&wait=: the steps
// from the after-th on, held up to wait seconds while there is none.
func (s *Service) farProgressRoute(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	q, ok := paneQuery(r)
	if !ok || q["id"] == "" {
		rpcError(w, r, http.StatusBadRequest, "bad_request", "id is required")
		return nil
	}
	after, _ := strconv.Atoi(q["after"])
	wait, _ := strconv.Atoi(q["wait"])
	end := time.NewTimer(min(time.Duration(max(wait, 0))*time.Second, farStateMost))
	defer end.Stop()
	for {
		list, news := s.Runtime.farNotes.after(q["id"], max(after, 0))
		if len(list) == 0 {
			select {
			case <-news:
				continue
			case <-end.C:
			case <-r.Context().Done():
				return nil
			}
		}
		httpx.JSON(w, r, http.StatusOK, obj("steps", list))
		return nil
	}
}

// farProgress tells this computer's clients the steps of what machine's Alma
// is making for one of them, until stop.
func (s *Service) farProgress(ctx context.Context, machine, id string) (stop func()) {
	ctx, stop = context.WithCancel(ctx)
	go func() {
		after := 0
		for ctx.Err() == nil {
			q := url.Values{"id": {id}, "after": {strconv.Itoa(after)}, "wait": {strconv.Itoa(int(farNotesHold / time.Second))}}
			a, e := s.Runtime.farAlmas().Ask(ctx, machine, FarRequest{Method: http.MethodGet, Path: farProgressPath + "?" + q.Encode()})
			if e != nil && e.Code == "too_old" {
				return
			}
			if e != nil {
				s.pause(1000)
				continue
			}
			steps, ok := a.JSON().Val("steps").([]any)
			if !ok {
				return
			}
			for _, v := range steps {
				after++
				if n := objOf(v); n != nil && ctx.Err() == nil {
					s.launchNotify(obj("type", "worktree_progress", "id", id, "step", n.Val("step"), "detail", n.Val("detail")))
				}
			}
		}
	}()
	return stop
}
