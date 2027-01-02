package herdr

// Who answers for a chat on another computer.
//
// The app shows such a chat in two ways: switched to that computer, where
// every request goes to its Alma, and in this computer's own list, where hc
// carries the terminals and this Alma gets the requests. In the second way
// each feature that needed the chat's own computer had to be taught so one
// by one, and most were not: no rewind, no branch, no archive, this
// computer's skills in the slash menu, this computer's disk behind the
// Files panel (yetone). So who answers is decided here, for every
// /api/herdr route, and TestFarRulesCoverEveryRoute fails for a route
// nobody decided about.
//
// farOwner: the chat's own Alma is asked the same thing about the chat as
// it names it (faralma.go), and the ids in its answer are made this
// computer's again. farHere: this Alma answers, with why.

import (
	"context"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/router"
)

type farWho int

const (
	farHere farWho = iota
	farOwner
)

type farRule struct {
	who farWho
	// why, for farHere: what makes this computer's answer the right one.
	why string
	// need: this computer can't do it for a chat there, or would do it to
	// the wrong thing, so an owner that can't be asked is an error. Without
	// it the route's own handler answers then, as it did before.
	need bool
	// needs: the same, for the requests it is true of.
	needs func(body []byte) bool
	// raw: the answer holds no ids of chats, and is given on as it comes.
	raw bool
	// polled: clients ask it over and over by themselves.
	polled bool
	// archived: it is about a chat in the archive, by its ?id=, {id} or :id.
	archived bool
	// space: it is about a workspace, by its ?workspace= or {workspace}.
	space bool
	// makes: its answer names a chat it started, which is waited for.
	makes bool
	// keeps is called before the owner is asked, and what it returns once
	// the owner did it: what this computer keeps about the chat too.
	keeps func(s *Service, pane string) func(answer *jsonx.Object)
	// mends puts what only this computer knows into the owner's answer.
	mends func(s *Service, pane string, answer *jsonx.Object)
	// drops is a query parameter that is about this computer.
	drops string
	// alone: a computer without an Alma leaves it to this one (farpast.go).
	alone bool
}

func here(why string) farRule { return farRule{why: why} }

const (
	farList    = "this computer's own list and settings"
	farByHC    = "hc does it over there itself"
	farNoChat  = "not about one chat"
	farMachine = "names the computer itself and reads it there"
	farMerged  = "asks each chat's owner itself"
)

// farRules is keyed by "METHOD /path" as registered.
var farRules = map[string]farRule{
	// What it says (farchat.go). This computer's copy of the transcript
	// answers while the owner can't.
	"GET /api/herdr/chat":         {who: farOwner, polled: true, mends: (*Service).farPageMends},
	"GET /api/herdr/chat/turns":   {who: farOwner, polled: true},
	"GET /api/herdr/chat/context": {who: farOwner, polled: true, drops: "files"}, // the record's path is one there
	"GET /api/herdr/subagent":     {who: farOwner, polled: true},

	// The chat's past, and going back in it.
	"GET /api/herdr/rewind/points":  {who: farOwner},
	"GET /api/herdr/rewind/preview": {who: farOwner, need: true},
	"POST /api/herdr/rewind":        {who: farOwner, need: true},
	"POST /api/herdr/branch":        {who: farOwner, need: true, makes: true, keeps: (*Service).farBranched},
	"GET /api/herdr/recap":          {who: farOwner},
	"POST /api/herdr/recap":         {who: farOwner},
	"POST /api/herdr/replies":       {who: farOwner},

	// Its folder and its agent's commands and skills.
	"GET /api/herdr/commands":      {who: farOwner},
	"GET /api/herdr/files":         {who: farOwner, need: true},
	"GET /api/herdr/files/content": {who: farOwner, need: true},
	"GET /api/herdr/files/binary":  {who: farOwner, need: true, raw: true},
	"POST /api/herdr/pr/merge":     {who: farOwner, need: true},

	// Its agent: the sign-ins it can go on with are its computer's.
	"GET /api/herdr/failover-candidates": {who: farOwner},
	"POST /api/herdr/handoff":            {who: farOwner, makes: true, keeps: (*Service).farHandedOff},
	"POST /api/herdr/restart-agent":      {who: farOwner},
	"POST /api/herdr/permission-mode":    {who: farOwner},

	// What its Alma does later, this one closed or not.
	"POST /api/herdr/schedule-resume":   {who: farOwner},
	"DELETE /api/herdr/schedule-resume": {who: farOwner},
	"POST /api/herdr/cancel-resume":     {who: farOwner},
	"POST /api/herdr/resume-now":        {who: farOwner},
	"GET /api/herdr/scheduled-send":     {who: farOwner},
	"PUT /api/herdr/scheduled-send":     {who: farOwner},
	"DELETE /api/herdr/scheduled-send":  {who: farOwner},

	// Putting it away: the chat's record and its session are there.
	"POST /api/herdr/archive": {who: farOwner, need: true, keeps: (*Service).farPutAway, alone: true},
	"POST /api/herdr/delete":  {who: farOwner, needs: farDeletesRecord, keeps: (*Service).farPutAway},
	"POST /api/herdr/sleep":   {who: farOwner, need: true},
	"POST /api/herdr/wake":    {who: farOwner},

	// The archives of the others are listed with this one's (farmerge.go).
	"GET /api/herdr/archive/chat":     {who: farOwner, need: true, archived: true},
	"GET /api/herdr/archive/subagent": {who: farOwner, need: true, archived: true},
	"POST /api/herdr/archive/reopen":  {who: farOwner, need: true, archived: true, makes: true, keeps: (*Service).farTakenOut},
	"DELETE /api/herdr/archive/:id":   {who: farOwner, need: true, archived: true, keeps: (*Service).farTakenOut},

	// Several computers' chats in one answer.
	"GET /api/herdr/landed":                           here(farMerged),
	"GET /api/herdr/prs":                              here(farMerged),
	"GET /api/herdr/search":                           here(farMerged),
	"GET /api/herdr/archive":                          here(farMerged),
	"POST /api/herdr/archive/search":                  here(farMerged),
	"GET /api/herdr/swarm":                            here(farMerged), // farswarm.go
	"GET /api/herdr/swarms":                           here(farNoChat),
	"PUT /api/herdr/archive/settings":                 here(farList),
	"GET /api/herdr/sleeping":                         here("the rows of the list say who sleeps, the others' too (farsleep.go)"),
	"POST /api/herdr/chat/last":                       here(farMerged),
	"GET /api/herdr/workspaces":                       here(farList),
	"GET /api/herdr/far-state":                        here("this computer's own chats, for the others (farstate.go)"),
	"GET /api/herdr/far-progress":                     here("what is being made here, for the others (farcall.go)"),
	"GET /api/herdr/sent":                             here("sent.go reads the file there"),
	"POST /api/herdr/queue/take":                      here("types in the terminal and reads the transcript's copy"),
	"POST /api/herdr/answer":                          here(farByHC),
	"POST /api/herdr/follow":                          here("the conversation that follows it is this Alma's"),
	"POST /api/herdr/close":                           here(farByHC),
	"POST /api/herdr/rpc":                             here(farByHC),
	"POST /api/herdr/put":                             here(farByHC),
	"POST /api/herdr/task":                            here("the conversation that hands it on is this Alma's"),
	"GET /api/herdr/info":                             here(farNoChat),
	"GET /api/herdr/screen-file":                      here("a file this Alma drew"),
	"GET /api/herdr/image/:name":                      here("named by what is in it, and looked for on the others (farchat.go)"),
	"POST /api/herdr/upload":                          here("?machine= puts it there"),
	"GET /api/herdr/file":                             here("the uploads of this Alma"),
	"PUT /api/herdr/live-activity":                    here("this Alma's phones"),
	"DELETE /api/herdr/live-activity":                 here("this Alma's phones"),
	"POST /api/herdr/step-summaries":                  here("written from what the request holds"),
	"POST /api/herdr/move-to-tui":                     here(farNoChat),
	"POST /api/herdr/open-url":                        here("the browser in front of the user"),
	"GET /api/herdr/sysinfo":                          here(farNoChat),
	"GET /api/herdr/migrate":                          here(farNoChat),
	"POST /api/herdr/migrate":                         here(farNoChat),
	"GET /api/herdr/computers":                        here(farList),
	"POST /api/herdr/launch":                          here("farcall.go has the workspace's own Alma start it"),
	"GET /api/herdr/agents":                           here("?machine= and ?workspace= ask there (farInstalled)"),
	"GET /api/herdr/agents/versions":                  here(farNoChat),
	"POST /api/herdr/agents/install":                  here(farNoChat),
	"POST /api/herdr/agents/dismiss":                  here(farNoChat),
	"POST /api/herdr/agents/update":                   here(farNoChat),
	"GET /api/herdr/models":                           here(farNoChat),
	"GET /api/herdr/accounts":                         here(farNoChat),
	"POST /api/herdr/accounts":                        here(farNoChat),
	"PUT /api/herdr/accounts/:id":                     here(farNoChat),
	"DELETE /api/herdr/accounts/:id":                  here(farNoChat),
	"GET /api/herdr/setup":                            here(farNoChat),
	"POST /api/herdr/setup/install":                   here(farNoChat),
	"POST /api/herdr/setup/start":                     here(farNoChat),
	"POST /api/herdr/setup/onboard":                   here(farNoChat),
	"GET /api/herdr/dirs":                             here(farNoChat),
	"POST /api/herdr/dirs":                            here(farNoChat),
	"GET /api/herdr/machine/list":                     here(farMachine),
	"GET /api/herdr/files/search":                     here(farMachine), // filesearch.go lists the chat's folder there itself
	"GET /api/herdr/machine-alma/:machine/{*path}":    here(farMachine), // farprefix.go
	"POST /api/herdr/machine-alma/:machine/{*path}":   here(farMachine),
	"PUT /api/herdr/machine-alma/:machine/{*path}":    here(farMachine),
	"PATCH /api/herdr/machine-alma/:machine/{*path}":  here(farMachine),
	"DELETE /api/herdr/machine-alma/:machine/{*path}": here(farMachine),
	"POST /api/herdr/far-sockets/open":                here("another Alma asks this one"), // farsockets.go
	"POST /api/herdr/far-sockets/poll":                here("another Alma asks this one"),
	"POST /api/herdr/far-sockets/send":                here("another Alma asks this one"),
	"GET /api/herdr/machine/read":                     here(farMachine),
	"GET /api/herdr/machine/dirs":                     here(farMachine),
	"POST /api/herdr/machine/dirs":                    here(farMachine),
	"GET /api/herdr/machines":                         here(farList),
	"POST /api/herdr/machines":                        here(farList),
	"POST /api/herdr/machines/rename":                 here(farList),
	"POST /api/herdr/machines/remove":                 here(farList),
	"GET /api/herdr/mutes":                            here(farList),
	"PUT /api/herdr/mutes":                            here(farList),
	"GET /api/herdr/pins":                             here(farList),
	"PUT /api/herdr/pins":                             here(farList),
	"GET /api/herdr/groups":                           here(farList),
	"PUT /api/herdr/groups":                           here(farList),
	"GET /api/herdr/later":                            here(farList),
	"PUT /api/herdr/later":                            here(farList),
	"GET /api/herdr/done":                             here(farList),
	"PUT /api/herdr/done":                             here(farList),
	"GET /api/herdr/workspace-dirs":                   here(farList),
	"PUT /api/herdr/workspace-dirs":                   {who: farOwner, space: true},
	"GET /api/herdr/workspace-icons":                  here(farList),
	"PUT /api/herdr/workspace-icons":                  here(farList),
	"GET /api/herdr/worktree-settings":                {who: farOwner, space: true},
	"PUT /api/herdr/worktree-settings":                {who: farOwner, space: true},
	"GET /api/herdr/worktrees":                        {who: farOwner, space: true},
	"POST /api/herdr/worktrees/remove":                {who: farOwner, space: true, keeps: (*Service).farWorktreeGone},
	"GET /api/herdr/smart-categories":                 here(farList),
	"PUT /api/herdr/smart-categories":                 here(farList),
	"GET /api/herdr/ongoing":                          {who: farOwner, polled: true}, // without ?pane=, ongoing.go adds the others'
	"POST /api/herdr/smart-categories/classify":       here(farList),
}

// farAround has a chat's own computer answer what farRules leaves to it.
func (s *Service) farAround(rt *router.Route, next router.Handler) router.Handler {
	rule := farRules[rt.Method+" "+rt.Path]
	if rule.who != farOwner || s.Runtime == nil || s.Runtime.Router == nil {
		return next
	}
	return func(w http.ResponseWriter, r *http.Request, body []byte, over bool) error {
		if over {
			return next(w, r, body, over)
		}
		q, pane, machine := s.farAsk(rule, r, body)
		if machine == "" {
			return next(w, r, body, over)
		}
		q.Polled = rule.polled
		if !rule.raw {
			q.Header.Del("If-None-Match") // of this answer, whose ids differ
		}
		var keep func(*jsonx.Object)
		if rule.keeps != nil {
			keep = rule.keeps(s, pane)
		}
		a, e := s.Runtime.farAlmas().Ask(r.Context(), machine, q)
		var answer *jsonx.Object
		if e == nil && !rule.raw || e == nil && a.Status >= 400 {
			status := a.Status
			answer = a.JSON()
			if farUnknown(status, answer) {
				// An Alma from before the route: it did nothing.
				e = &FarError{http.StatusBadGateway, "too_old", "Alma on " + machine + " is too old for this. Update it there.", true}
			} else if answer == nil {
				e = &FarError{Status: http.StatusBadGateway, Code: "bad_answer", Message: "Alma on " + machine + " gave no answer that can be read"}
			} else if in := objOf(answer.Val("error")); in != nil && in.Val("code") == farUnseen {
				// It did nothing, and can't: see farUnseen.
				e = &FarError{max(status, http.StatusBadRequest), farUnseen, strOf(in.Val("message")), true}
			} else {
				did := status < 300 && !jsonx.Truthy(answer.Val("error"))
				if did && rule.makes {
					s.farShow(r.Context(), machine, answer)
				}
				s.farIDs(machine, answer)
				if rule.space {
					s.farSpaceIDs(machine, pane, answer)
				}
				if did && keep != nil {
					keep(answer)
				}
				if did && rule.mends != nil {
					rule.mends(s, pane, answer)
				}
				httpx.JSON(w, r, status, answer)
				return nil
			}
		}
		if e == nil {
			farGive(w, r, a)
			return nil
		}
		if rule.alone && farAlone(e) {
			return next(w, r, body, over)
		}
		// A read may be answered from here instead. What changes something
		// may only be done here when the owner surely didn't do it: twice
		// would be two branches, or a message sent twice.
		if !rule.need && (rule.needs == nil || !rule.needs(body)) && (e.Unasked || r.Method == http.MethodGet || r.Method == http.MethodHead) {
			return next(w, r, body, over)
		}
		log.Printf("[herdr] %s %s for %s: %s", r.Method, rt.Path, pane, e.Message)
		httpx.JSON(w, r, e.Status, e.Object())
		return nil
	}
}

// farDeletesRecord: the agent's own record of the chat is to go too, which
// is on its computer. Closing it from here would leave that and say done.
func farDeletesRecord(body []byte) bool {
	v, err := jsonx.Parse(body)
	o := objOf(v)
	return err == nil && o != nil && o.Val("session_record") == true
}

// farUnknown: the answer an Alma gives for a route it hasn't got
// (g401_herdrnoroute.go), which no handler's own "not found" looks like.
func farUnknown(status int, answer *jsonx.Object) bool {
	return status == http.StatusNotFound && answer != nil && answer.Val("error") == "Route not found" ||
		status == http.StatusMethodNotAllowed || status == http.StatusNotImplemented
}

// farPaneKeys name the chat a request is about, in its query or its body.
var farPaneKeys = []string{"pane", "pane_id"}

// farAsk is the request as the chat's own computer is asked it, with the
// chat and the computer; "" for one of this computer.
func (s *Service) farAsk(rule farRule, r *http.Request, body []byte) (q FarRequest, chat, machine string) {
	q = FarRequest{Method: r.Method, Path: r.URL.EscapedPath(), Header: r.Header.Clone()}
	keys := farPaneKeys
	own := func(id string) (string, bool) {
		id = normalizePaneRef(strings.TrimSpace(id))
		address := s.Runtime.Router.elsewhere(id)
		if address == "" {
			return "", false
		}
		chat, machine = id, MachineOf(address)
		return coreID(strings.TrimPrefix(address, machine+"/")), true
	}
	if rule.space {
		keys = []string{"workspace"}
		own = func(id string) (string, bool) {
			m, there := s.Runtime.farSpace(id)
			if there == "" {
				return "", false
			}
			chat, machine = id, m
			return there, true
		}
	}
	if rule.archived {
		keys = []string{"id"}
		own = func(id string) (string, bool) {
			address := s.Runtime.Router.elsewhere(id)
			if address == "" {
				return "", false
			}
			chat, machine = id, MachineOf(address)
			return strings.TrimPrefix(address, machine+"/"), true
		}
		if id, ok := own(router.Param(r, "id")); ok {
			q.Path = "/api/herdr/archive/" + url.PathEscape(id)
		}
	}
	if vals, err := url.ParseQuery(r.URL.RawQuery); err == nil && len(vals) > 0 {
		for _, k := range keys {
			if id, ok := own(vals.Get(k)); ok {
				vals.Set(k, id)
			}
		}
		if rule.drops != "" && machine != "" {
			vals.Del(rule.drops)
		}
		q.Path += "?" + vals.Encode()
	}
	if len(body) > 0 {
		if v, err := jsonx.Parse(body); err == nil {
			if o := objOf(v); o != nil {
				for _, k := range keys {
					if v, _ := o.Val(k).(string); v != "" {
						if id, ok := own(v); ok {
							o.Set(k, id)
						}
					}
				}
				if also, ok := o.Val("also").([]any); ok && rule.space && machine != "" {
					o.Set("also", s.farAlso(machine, also))
				}
				body = []byte(jsonx.MarshalString(o))
			}
		}
		q.Body = body
	}
	return q, chat, machine
}

// farIDs makes the ids of an answer this computer's: the chats' by their
// computer's name, and a tab's or a workspace's, which this computer names
// for itself, by the chat they are given with. Only where answers have
// them: never inside what an agent or a user wrote.
func (s *Service) farIDs(machine string, o *jsonx.Object) {
	s.farIDsIn(machine, o, 0)
}

func (s *Service) farIDsIn(machine string, o *jsonx.Object, depth int) {
	pane := ""
	for _, k := range farPaneKeys {
		id, _ := o.Val(k).(string)
		if !isCoreID(id) || MachineOf(fromCoreID(id)) != "" {
			continue
		}
		pane = farSleepPrefix(machine) + fromCoreID(id)
		o.Set(k, pane)
	}
	var p *jsonx.Object
	if pane != "" && (o.Has("tab_id") || o.Has("workspace_id")) {
		p = s.Runtime.PaneSession(pane)
	}
	for _, k := range []string{"tab_id", "workspace_id"} {
		if !o.Has(k) {
			continue
		}
		if p != nil && jsonx.Truthy(p.Val(k)) {
			o.Set(k, p.Val(k))
		} else {
			o.Set(k, nil)
		}
	}
	if depth >= 2 {
		return
	}
	for _, k := range []string{"result", "from", "to"} {
		if in := objOf(o.Val(k)); in != nil {
			s.farIDsIn(machine, in, depth+1)
		}
	}
	// An archived chat, and what a chat's ongoing is keyed by.
	if c := objOf(o.Val("chat")); c != nil {
		farArchived(machine, c)
	}
	if by := objOf(o.Val("ongoing")); by != nil {
		o.Set("ongoing", farKeyed(machine, by))
	}
}

// farKeyed is an object by chat with this computer's ids.
func farKeyed(machine string, by *jsonx.Object) *jsonx.Object {
	out := jsonx.NewObject()
	for _, id := range by.Keys() {
		if isCoreID(id) && MachineOf(fromCoreID(id)) == "" {
			out.Set(farSleepPrefix(machine)+fromCoreID(id), by.Val(id))
		}
	}
	return out
}

// farArchived is a chat in another computer's archive as this one lists it.
func farArchived(machine string, c *jsonx.Object) {
	if id, _ := c.Val("id").(string); id != "" {
		c.Set("id", farSleepPrefix(machine)+id)
	}
	c.Set("workspace_id", nil)
	c.Set("machine", machine)
}

// farShown is how long a chat its owner just started has to show up here,
// which hc tells within a second.
const farShown = 6 * time.Second

// farShow waits for a chat that was started there to be in this computer's
// list, so its tab can be named to the client, which opens it.
func (s *Service) farShow(ctx context.Context, machine string, answer *jsonx.Object) {
	id := ""
	for _, o := range []*jsonx.Object{answer, objOf(answer.Val("result")), objOf(answer.Val("to"))} {
		if o != nil && id == "" {
			id, _ = o.Val("pane_id").(string)
		}
	}
	if !isCoreID(id) {
		return
	}
	made := farSleepPrefix(machine) + fromCoreID(id)
	s.Runtime.Hub.Kick()
	ctx, cancel := context.WithTimeout(ctx, farShown)
	defer cancel()
	for s.tabIDForPane(made) == "" && ctx.Err() == nil {
		s.pause(150)
	}
}

// farBranched puts the new chat in the group of the one it was branched
// from.
func (s *Service) farBranched(pane string) func(*jsonx.Object) {
	g, ok := s.tabGroupOf(s.tabIDForPane(pane))
	return func(answer *jsonx.Object) {
		if tab, _ := answer.Val("tab_id").(string); ok && tab != "" && s.GroupsChanged != nil {
			s.setTabGroup(tab, &g)
		}
	}
}

// farHandedOff moves what this Alma did for the chat to the one that goes on
// with it there.
func (s *Service) farHandedOff(pane string) func(*jsonx.Object) {
	agent, account := "", ""
	if p := s.Runtime.PaneSession(pane); p != nil {
		agent = agentOf(p)
		if a := objOf(p.Val("account")); a != nil {
			account, _ = a.Val("id").(string)
		}
	}
	return func(answer *jsonx.Object) {
		to := objOf(answer.Val("to"))
		if to == nil {
			return
		}
		str := func(k string) string { v, _ := to.Val(k).(string); return v }
		watch := s.paneHandedOff(context.Background(), pane, &HandoffPaneOutput{
			PaneID: str("pane_id"), Agent: str("agent"), AccountID: str("account"), AccountName: str("account_name"),
			Workspace: str("workspace"), WorkspaceID: str("workspace_id"), Cwd: str("cwd"),
		}, agent, account, "", nil)
		if watch != nil {
			answer.Set("followed", true)
		}
		s.Runtime.Hub.Kick()
	}
}

// farTakenOut: a chat left the archive there, and is off this one's list.
func (s *Service) farTakenOut(string) func(*jsonx.Object) {
	return func(*jsonx.Object) { s.Runtime.farMerges().again() }
}

// farPutAway forgets the chat here too, archived or deleted there.
func (s *Service) farPutAway(pane string) func(*jsonx.Object) {
	tab, alone := s.tabIDForPane(pane), true
	for _, v := range s.Runtime.Router.snapshotPanes() {
		if p := objOf(v); p != nil && p.Val("tab_id") == tab && p.Val("pane_id") != pane {
			alone = false
		}
	}
	return func(*jsonx.Object) {
		if s.Runtime.Sleep != nil {
			s.Runtime.Sleep.Remove(pane)
		}
		if s.Runtime.Use != nil {
			s.Runtime.Use.ForgetUse(pane)
		}
		if tab != "" && alone {
			if s.PinsChanged != nil {
				s.unpin(tab)
			}
			if s.GroupsChanged != nil {
				s.ungroupTab(tab)
			}
			if s.LaterChanged != nil {
				s.unlater(tab)
			}
			if s.DoneChanged != nil {
				s.undone(tab)
			}
		}
		s.Runtime.farMerges().again()
		s.Runtime.Hub.Kick()
	}
}
