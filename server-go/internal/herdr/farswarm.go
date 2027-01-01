package herdr

// The swarms of the other computers hc is connected to. A swarm is kept by
// the Alma of the computer its chats run on, in that Alma's own files, and
// this one knows none of them: a chat of a swarm on another computer opened
// here with no swarm over its composer (yetone). That computer's Alma is
// asked instead (faralma.go). Its answer is given with the ids the panes have here
// (hc:<machine>/t1), and the swarm's own id is given a machine the same
// way, so what a client sends back about the swarm (a post, a kill, its
// end) finds its computer with nothing new in the client.

import (
	"context"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

const (
	// farSwarmIdle is how long "in no swarm" is good for a chat whose
	// relations to other chats stay as they are.
	farSwarmIdle = 30 * time.Second
	// For farSwarmWatch after they changed (a swarm's workers are filed
	// under their coordinator) it is asked each time.
	farSwarmWatch = 20 * time.Second
)

// FarSwarms asks the other computers' Almas about their swarms.
type FarSwarms struct {
	alma *FarAlma
	// elsewhere is the address of a pane on another computer, "" for this
	// one's (a WSL distro's too).
	elsewhere func(paneID string) string
	// panes are the snapshot's.
	panes func() []any
	now   func() time.Time

	mu    sync.Mutex
	chats map[string]*farSwarmChat
}

// farSwarmChat is a chat last found in no swarm.
type farSwarmChat struct {
	none      bool
	kin       string // its relations then (farSwarmKin)
	changedAt time.Time
	askedAt   time.Time
}

// FarSwarms are the swarms of the computers rt's herdr-core is connected to.
func (rt *Runtime) FarSwarms() *FarSwarms {
	return &FarSwarms{
		alma: rt.farAlmas(),
		elsewhere: func(paneID string) string {
			if rt.Router == nil {
				return ""
			}
			return rt.Router.elsewhere(paneID)
		},
		panes: func() []any {
			if rt.Router == nil {
				return nil
			}
			return rt.Router.snapshotPanes()
		},
		now: time.Now,
	}
}

// Ask answers a swarm route for a chat or a swarm on another computer: far is
// false for this computer's, which its own service answers. args is a GET's
// query, a POST's body.
func (f *FarSwarms) Ask(method, path string, args *jsonx.Object) (status int, answer *jsonx.Object, far bool) {
	// An id is looked up alone, as the service does.
	key := "id"
	named, _ := args.Val("id").(string)
	if named == "" {
		key = "pane"
		named, _ = args.Val("pane").(string)
	}
	address := f.elsewhere(jsonx.TrimJS(named))
	if address == "" {
		return 0, nil, false
	}
	machine := MachineOf(address)
	own := address[len(machine)+1:]
	if key == "pane" {
		own = coreID(own)
	}
	sent := args.Clone()
	sent.Set(key, own)
	if key == "id" {
		if pane, ok := args.Val("pane").(string); ok {
			if a := f.elsewhere(pane); a != "" && MachineOf(a) == machine {
				sent.Set("pane", coreID(a[len(machine)+1:]))
			} else {
				sent.Delete("pane")
			}
		}
	}
	if method != http.MethodGet {
		out, e := f.fetch(machine, method, path, sent)
		if e != nil {
			return e.Status, e.Object(), true
		}
		return out.status, out.body, true
	}

	chat := named
	if key == "id" {
		chat = ""
	}
	// A computer that can't be asked is an error, never "no swarm": the
	// client keeps what it shows and asks again.
	if e := f.alma.held(machine); e != nil {
		return e.Status, e.Object(), true
	}
	if f.held(chat) {
		return http.StatusOK, obj("swarm", nil), true
	}
	out, e := f.fetch(machine, method, path, sent)
	if e != nil {
		return e.Status, e.Object(), true
	}
	f.note(chat, out)
	if out.status == http.StatusOK {
		out.body = farSwarmHere(out.body, machine)
	}
	return out.status, out.body, true
}

// held: the chat was just found in no swarm, and nothing about it changed.
func (f *FarSwarms) held(chat string) bool {
	if chat == "" {
		return false
	}
	kin := farSwarmKin(f.panes(), chat)
	now := f.now()
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.chats[chat]
	if c == nil {
		if f.chats == nil {
			f.chats = map[string]*farSwarmChat{}
		}
		for id, old := range f.chats { // no longer open anywhere
			if now.Sub(old.askedAt) > 10*farSwarmIdle {
				delete(f.chats, id)
			}
		}
		c = &farSwarmChat{kin: kin, changedAt: now}
		f.chats[chat] = c
	}
	if c.kin != kin {
		c.kin, c.changedAt = kin, now
	}
	if c.none && now.Sub(c.askedAt) < farSwarmIdle && now.Sub(c.changedAt) >= farSwarmWatch {
		return true
	}
	c.askedAt = now
	return false
}

func (f *FarSwarms) note(chat string, out farSwarmAnswer) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c := f.chats[chat]; c != nil && out.status == http.StatusOK {
		v, has := out.body.Get("swarm")
		c.none = has && v == nil
	}
}

// farSwarmKin is which chats the pane is related to: the one it works for
// and those that work for it.
func farSwarmKin(panes []any, paneID string) string {
	var kin []string
	for _, v := range panes {
		p := objOf(v)
		if p == nil {
			continue
		}
		id, up := jsStr(p.Val("pane_id")), jsStr(p.Val("parent_pane_id"))
		if up == "" {
			continue
		}
		if id == paneID {
			kin = append(kin, "^"+up)
		} else if up == paneID {
			kin = append(kin, id)
		}
	}
	sort.Strings(kin)
	return strings.Join(kin, " ")
}

type farSwarmAnswer struct {
	status int
	body   *jsonx.Object
}

func (f *FarSwarms) fetch(machine, method, path string, args *jsonx.Object) (farSwarmAnswer, *FarError) {
	q := FarRequest{Method: method, Path: path, Timeout: 25 * time.Second}
	if method == http.MethodGet {
		vals := url.Values{}
		for _, k := range args.Keys() {
			if v, ok := args.Val(k).(string); ok {
				vals.Set(k, v)
			}
		}
		q.Path, q.Timeout = path+"?"+vals.Encode(), 12*time.Second
	} else {
		q.Body = []byte(jsonx.MarshalString(args))
	}
	a, e := f.alma.Ask(context.Background(), machine, q)
	if e != nil {
		return farSwarmAnswer{}, e
	}
	out := farSwarmAnswer{status: a.Status, body: a.JSON()}
	if out.body == nil {
		return out, &FarError{Status: http.StatusBadGateway, Code: "bad_answer", Message: "Alma on " + machine + " gave no answer that can be read"}
	}
	return out, nil
}

// farSwarmHere gives a snapshot the ids its panes and its swarm have here. A
// member that isn't a terminal of that computer's own (one on a computer it
// is itself connected to) can't be opened from here: no pane. The tab and the
// workspace are that computer's layout, which this one has its own of.
func farSwarmHere(body *jsonx.Object, machine string) *jsonx.Object {
	prefix := farSleepPrefix(machine)
	if sw := objOf(body.Val("swarm")); sw != nil {
		sw.Set("id", prefix+jsStr(sw.Val("id")))
		sw.Delete("workspaceId")
	}
	members, _ := body.Val("members").([]any)
	for _, v := range members {
		m := objOf(v)
		if m == nil {
			continue
		}
		m.Delete("tab")
		pane := jsStr(m.Val("pane"))
		if isCoreID(pane) && MachineOf(fromCoreID(pane)) == "" {
			m.Set("pane", prefix+fromCoreID(pane))
		} else {
			m.Set("pane", "")
		}
	}
	return body
}
