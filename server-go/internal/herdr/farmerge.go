package herdr

// The answers that hold every chat's part at once (goals and loops, pull
// requests, what is merged, a search, the archive) with the other
// computers' chats in them.
//
// Each computer's own Alma is asked for its own part, and what it said is
// kept: clients poll these every few seconds, and an answer about this
// computer's chats must not wait for another one that is slow or gone.

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

const (
	// farPartIdle is how long a part nobody asks about is kept.
	farPartIdle = 10 * time.Minute
	// farNamesGood is how long the list of computers is.
	farNamesGood = 5 * time.Second
	// farPartFirst is how long an answer waits for a computer's first part;
	// the next one has it otherwise.
	farPartFirst = 1500 * time.Millisecond

	farOngoingGood = 10 * time.Second
	farLandedGood  = 30 * time.Second
	farPRsGood     = 30 * time.Second

	// farArchiveWait: the list is opened by hand, just after something was
	// put on it as likely as not, so it waits for what is there now.
	farArchiveGood = 2 * time.Second
	farArchiveWait = 5 * time.Second
	// farCountGood is how long a count of the others' archives is, which is
	// shown with the list closed: an Alma whose chats are listed here says
	// when its archive changed (farstate.go), the others are asked now and
	// then, and sooner one that has never answered.
	farCountGood  = 10 * time.Minute
	farCountAgain = time.Minute
	farSearchGood = 10 * time.Second
	farSearchWait = 6 * time.Second

	farArchivePath = "/api/herdr/archive"

	// farAsker marks a question from another computer's Alma, which is
	// answered for this one's own chats alone: two computers that have each
	// other added would ask in circles.
	farAsker = "Alma-Far"
)

// farSaid is one computer's part.
type farSaid struct {
	machine string
	answer  *jsonx.Object
}

type farKept struct {
	v     any // *jsonx.Object, or []string for the computers; nil: none yet
	tried time.Time
	used  time.Time
	done  chan struct{} // while it is being read
	stale bool
}

// farMerges keeps the parts.
type farMerges struct {
	ask   func(ctx context.Context, machine string, q FarRequest) (*FarAnswer, *FarError)
	names func() ([]string, bool)
	now   func() time.Time
	// counted hears that the others' archives grew or shrank.
	counted func()
	// sessions are the past chats on a computer without an Alma (farpast.go).
	sessions func(machine string) (any, bool)
	alone    map[string]bool // the computers that said they have no Alma

	mu   sync.Mutex
	kept map[string]*farKept
}

// look is the kept value of key, being read again when it is older than
// good.
func (m *farMerges) look(key string, good time.Duration, read func() (any, bool)) *farKept {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	for k, e := range m.kept {
		// The archives' stay, and the computers they are of: they are counted
		// (archived).
		if e.done == nil && now.Sub(e.used) > farPartIdle && k != "" && !strings.HasSuffix(k, " "+farArchivePath) && !strings.HasSuffix(k, farPastKey) {
			delete(m.kept, k)
		}
	}
	k := m.kept[key]
	if k == nil {
		k = &farKept{}
		m.kept[key] = k
	}
	k.used = now
	if k.done == nil && (k.tried.IsZero() || k.stale || now.Sub(k.tried) >= good) {
		done := make(chan struct{})
		k.done, k.stale = done, false
		go func() {
			for reading := true; reading; {
				v, ok := read()
				m.mu.Lock()
				before := m.archivedLocked() + m.pastLocked()
				if ok {
					k.v = v
				}
				changed := m.archivedLocked()+m.pastLocked() != before
				// Asked for anew meanwhile: what was read may be from
				// before, and whoever waits is after the new one.
				reading, k.stale = k.stale, false
				if !reading {
					k.tried, k.done = m.now(), nil
				}
				m.mu.Unlock()
				if !reading {
					close(done)
				}
				if changed && m.counted != nil {
					m.counted()
				}
			}
		}()
	}
	return k
}

// wait is k's value: at once when there is one, unless fresh asks for the
// one being read.
func (m *farMerges) wait(ctx context.Context, k *farKept, fresh bool) any {
	m.mu.Lock()
	v, done, first := k.v, k.done, k.tried.IsZero()
	m.mu.Unlock()
	if done == nil || !fresh && !first {
		return v
	}
	select {
	case <-done:
	case <-ctx.Done():
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return k.v
}

// machines are the connected computers that have an Alma of their own.
func (m *farMerges) machines(ctx context.Context) []string {
	l, _ := m.wait(ctx, m.see(), false).([]string)
	return l
}

// see looks which computers are connected, and how much is in the archive of
// each.
func (m *farMerges) see() *farKept {
	return m.look("", farNamesGood, func() (any, bool) {
		l, ok := m.names()
		if ok && m.counted != nil {
			for _, name := range l {
				m.count(name)
			}
		}
		return l, ok
	})
}

// count reads machine's archive when its count is due.
func (m *farMerges) count(machine string) {
	good := farCountAgain
	m.mu.Lock()
	if k := m.kept[machine+" "+farArchivePath]; k != nil && k.v != nil {
		good = farCountGood
	}
	m.mu.Unlock()
	m.archive(machine, good)
	m.past(machine, max(good, farPastGood))
}

func (m *farMerges) archive(machine string, good time.Duration) *farKept {
	return m.look(machine+" "+farArchivePath, good, func() (any, bool) { return m.get(machine, farArchivePath) })
}

// parts is what each computer answers to GET path, waiting at most wait.
func (m *farMerges) parts(ctx context.Context, path string, good, wait time.Duration, fresh bool) []farSaid {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	names := m.machines(ctx)
	kept := make([]*farKept, len(names))
	for i, name := range names {
		kept[i] = m.look(name+" "+path, good, func() (any, bool) { return m.get(name, path) })
	}
	var out []farSaid
	for i, k := range kept {
		if o, _ := m.wait(ctx, k, fresh).(*jsonx.Object); o != nil {
			out = append(out, farSaid{names[i], o})
		}
	}
	return out
}

func (m *farMerges) get(machine, path string) (any, bool) {
	a, e := m.ask(context.Background(), machine, FarRequest{Method: http.MethodGet, Path: path, Polled: true})
	if path == farArchivePath && (e == nil || farAlone(e)) {
		m.mu.Lock()
		if m.alone == nil {
			m.alone = map[string]bool{}
		}
		m.alone[machine] = e != nil
		m.mu.Unlock()
	}
	if e != nil {
		return nil, false
	}
	o := a.JSON()
	if a.Status != http.StatusOK || o == nil || jsonx.Truthy(o.Val("error")) {
		return nil, false
	}
	return o, true
}

// again reads the archives anew, or machine's alone: a chat went on one, or
// came off it.
func (m *farMerges) again(machine ...string) {
	m.mu.Lock()
	var names []string
	for key, k := range m.kept {
		if name, ok := strings.CutSuffix(key, " "+farArchivePath); ok && (len(machine) == 0 || slices.Contains(machine, name)) {
			k.stale = true
			names = append(names, name)
		}
	}
	m.mu.Unlock()
	for _, name := range names {
		m.archive(name, farArchiveGood)
	}
}

// archived counts what is known to be in the archives of the others that are
// connected, which are the ones the list has (farArchives).
func (m *farMerges) archived() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.archivedLocked()
}

// pastLocked counts the past chats known on the computers without an Alma.
func (m *farMerges) pastLocked() int {
	n := 0
	for key, k := range m.kept {
		if l, ok := k.v.([]farPastChat); ok && strings.HasSuffix(key, farPastKey) {
			n += len(l)
		}
	}
	return n
}

func (m *farMerges) archivedLocked() int {
	all := m.kept[""]
	if all == nil {
		return 0
	}
	n := 0
	names, _ := all.v.([]string)
	for _, name := range names {
		k := m.kept[name+" "+farArchivePath]
		if k == nil {
			continue
		}
		o, _ := k.v.(*jsonx.Object)
		if o == nil {
			continue
		}
		for _, c := range objsIn(o.Val("chats")) {
			if !jsonx.Truthy(c.Val("machine")) { // as farArchives lists them
				n++
			}
		}
	}
	return n
}

// farMerges is the one there is.
func (rt *Runtime) farMerges() *farMerges {
	rt.farMergeOnce.Do(func() {
		rt.farMerge = &farMerges{
			ask:      rt.farAlmas().Ask,
			names:    rt.farNames,
			now:      time.Now,
			counted:  rt.archivesCounted,
			sessions: rt.farPastRead,
			kept:     map[string]*farKept{},
		}
	})
	return rt.farMerge
}

// farNames are hc's machines that are connected, WSL distros left out.
func (rt *Runtime) farNames() ([]string, bool) {
	if rt.CoreSource == nil || rt.CoreSource.client == nil || rt.Router == nil {
		return nil, true
	}
	res, err := rt.CoreSource.client.Call("machine.list", obj(), 5*time.Second)
	if err != nil {
		return nil, false
	}
	var out []string
	for _, m := range objsIn(val(objOf(res), "machines")) {
		name, _ := strAt(m, "name")
		if name != "" && val(m, "state") == "connected" && !strings.HasPrefix(targetOf(m), "wsl.exe -d ") {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out, true
}

// farParts is parts for a client's request; none for another Alma's.
func (rt *Runtime) farParts(r *http.Request, path string, good, wait time.Duration, fresh bool) []farSaid {
	if r.Header.Get(farAsker) != "" {
		return nil
	}
	return rt.farMerges().parts(r.Context(), path, good, wait, fresh)
}

// farAddKeyed adds the others' entries of an object by chat to out.
func (rt *Runtime) farAddKeyed(r *http.Request, out *jsonx.Object, path, field string, good time.Duration) {
	for _, p := range rt.farParts(r, path, good, farPartFirst, false) {
		by := farKeyed(p.machine, objOf(p.answer.Val(field)))
		for _, id := range by.Keys() {
			out.Set(id, by.Val(id))
		}
	}
}

// farHits are the others' chats a search found.
func (rt *Runtime) farHits(r *http.Request, query string) []any {
	var out []any
	path := "/api/herdr/search?" + url.Values{"q": {query}}.Encode()
	for _, p := range rt.farParts(r, path, farSearchGood, farSearchWait, true) {
		for _, h := range objsIn(p.answer.Val("hits")) {
			if id, _ := h.Val("pane").(string); isCoreID(id) && MachineOf(fromCoreID(id)) == "" {
				out = append(out, saidObj("pane", farSleepPrefix(p.machine)+fromCoreID(id), h.Val("snippet"), jsonx.Truthy(h.Val("apart"))))
			}
		}
	}
	return out
}

// farArchives are the others' archived chats, each in this computer's
// workspace of the same folder, or name, on that computer.
func (rt *Runtime) farArchives(r *http.Request) []any {
	var out []any
	for _, p := range rt.farParts(r, farArchivePath, farArchiveGood, farArchiveWait, true) {
		spaces := map[string]string{}
		for _, w := range objsIn(ccGet(rt.snapshot(), "workspaces")) {
			if w.Val("machine") != p.machine {
				continue
			}
			id, _ := w.Val("workspace_id").(string)
			for _, k := range []string{"folder", "label"} {
				if v, _ := w.Val(k).(string); v != "" && spaces[k+v] == "" {
					spaces[k+v] = id
				}
			}
		}
		for _, had := range objsIn(p.answer.Val("chats")) {
			if jsonx.Truthy(had.Val("machine")) {
				continue
			}
			c := had.Clone()
			farArchived(p.machine, c)
			folder, _ := c.Val("folder").(string)
			label, _ := c.Val("workspace").(string)
			if id := firstOf(spaces["folder"+folder], spaces["label"+label]); id != "" {
				c.Set("workspace_id", id)
			}
			out = append(out, c)
		}
	}
	return out
}

// farArchiveSearch asks the others for the chats in ids that are theirs,
// all of them when none are given.
func (rt *Runtime) farArchiveSearch(ctx context.Context, query string, ids []any, given bool) (hits []any, cut bool) {
	m := rt.farMerges()
	mine := map[string][]any{}
	for _, v := range ids {
		id, _ := v.(string)
		if address := rt.Router.elsewhere(id); address != "" {
			name := MachineOf(address)
			mine[name] = append(mine[name], strings.TrimPrefix(address, name+"/"))
		}
	}
	names := m.machines(ctx)
	found, short := make([][]any, len(names)), make([]bool, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		if given && len(mine[name]) == 0 {
			continue
		}
		wg.Go(func() {
			body := obj("q", query)
			if given {
				body.Set("ids", mine[name])
			}
			a, e := m.ask(ctx, name, FarRequest{
				Method: http.MethodPost, Path: "/api/herdr/archive/search",
				Body: []byte(jsonx.MarshalString(body)), Timeout: 2 * archiveSearchTime,
			})
			if e != nil {
				short[i] = true
				return
			}
			o := a.JSON()
			if a.Status != http.StatusOK || o == nil {
				short[i] = true
				return
			}
			short[i] = jsonx.Truthy(o.Val("cut"))
			for _, h := range objsIn(o.Val("hits")) {
				if id, _ := h.Val("id").(string); id != "" {
					found[i] = append(found[i], saidObj("id", farSleepPrefix(name)+id, h.Val("snippet"), jsonx.Truthy(h.Val("apart"))))
				}
			}
		})
	}
	wg.Wait()
	for i := range names {
		hits, cut = append(hits, found[i]...), cut || short[i]
	}
	return hits, cut
}
