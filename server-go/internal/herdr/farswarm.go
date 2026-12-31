package herdr

// The swarms of the other computers hc is connected to. A swarm is kept by
// the Alma of the computer its chats run on, in that Alma's own files, and
// this one knows none of them: a chat of a swarm on another computer opened
// here with no swarm over its composer (yetone). That computer's Alma is
// asked through hc instead, with curl on its own loopback, as `alma swarm`
// there asks it. Its answer is given with the ids the panes have here
// (hc:<machine>/t1), and the swarm's own id is given a machine the same
// way, so what a client sends back about the swarm (a post, a kill, its
// end) finds its computer with nothing new in the client.

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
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
	// A computer whose Alma didn't answer is asked again after
	// farSwarmRetry, then twice that, up to farSwarmIdle.
	farSwarmRetry = 5 * time.Second
	// farSwarmMax is the longest answer taken.
	farSwarmMax = 64 << 20
)

// farSwarmScript asks this computer's Alma and prints "A " and the gzipped
// answer, the HTTP status on its last line. Where that Alma listens is found
// as bin/alma finds it (ALMA_API_URL, else port 23001), then in the pid files
// the app keeps, for an app that found its port taken. Its exits: 4 no Alma
// answers, 5 no curl, 6 the Alma was reached and the answer lost.
// %PATH% is the quoted path and query, %SEND% curl's further arguments,
// %BODY% what they send, %MAX% curl's time in seconds.
const farSwarmScript = `command -v curl >/dev/null 2>&1 || exit 5
body=%BODY%
ports=
for d in "$ALMA_DATA_DIR" "$HOME/Library/Application Support/alma" "${XDG_CONFIG_HOME:-$HOME/.config}/alma" "${XDG_DATA_HOME:-$HOME/.local/share}/alma"; do
  for f in "$d"/native-server-*.pid; do
    p=${f##*/native-server-}; p=${p%.pid}
    case $p in *[!0-9]*|'') ;; *) ports="$ports http://127.0.0.1:$p" ;; esac
  done
done
for b in ${ALMA_API_URL:+"${ALMA_API_URL%/}"} "http://127.0.0.1:${ALMA_PORT:-23001}" $ports; do
  out=$(printf %s "$body" | curl -q -s -m %MAX% --noproxy '*' -w '\n%{http_code}' %SEND% "$b"%PATH%)
  rc=$?
  [ $rc = 7 ] && continue
  [ $rc = 0 ] || exit 6
  case $out in '{'*) printf 'A '; printf %s "$out" | gzip -c; exit ;; esac
done
exit 4`

// FarSwarms asks the other computers' Almas about their swarms.
type FarSwarms struct {
	// call is a herdr-core call; nil while it isn't running.
	call func() coreCallFn
	// elsewhere is the address of a pane on another computer, "" for this
	// one's (a WSL distro's too).
	elsewhere func(paneID string) string
	// panes are the snapshot's.
	panes func() []any
	now   func() time.Time

	mu    sync.Mutex
	chats map[string]*farSwarmChat
	away  map[string]*farSwarmAway
}

// farSwarmChat is a chat last found in no swarm.
type farSwarmChat struct {
	none      bool
	kin       string // its relations then (farSwarmKin)
	changedAt time.Time
	askedAt   time.Time
}

// farSwarmAway is a computer whose Alma didn't answer.
type farSwarmAway struct {
	fails int
	until time.Time
	err   farSwarmError
}

type farSwarmError struct {
	status        int
	code, message string
}

func (e farSwarmError) answer() (int, *jsonx.Object) {
	o := jsonx.NewObject()
	o.Set("code", e.code)
	o.Set("message", e.message)
	out := jsonx.NewObject()
	out.Set("error", o)
	return e.status, out
}

// FarSwarms are the swarms of the computers rt's herdr-core is connected to.
func (rt *Runtime) FarSwarms() *FarSwarms {
	return &FarSwarms{
		call: func() coreCallFn {
			if rt.CoreSource == nil || rt.CoreSource.client == nil {
				return nil
			}
			return rt.CoreSource.client.Call
		},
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
			status, answer = e.answer()
			return status, answer, true
		}
		f.answered(machine)
		return out.status, out.body, true
	}

	chat := named
	if key == "id" {
		chat = ""
	}
	if e, none := f.held(machine, chat); e != nil {
		status, answer = e.answer()
		return status, answer, true
	} else if none {
		return http.StatusOK, noFarSwarm(), true
	}
	out, e := f.fetch(machine, method, path, sent)
	f.note(machine, chat, out, e)
	if e != nil {
		status, answer = e.answer()
		return status, answer, true
	}
	if out.status == http.StatusOK {
		out.body = farSwarmHere(out.body, machine)
	}
	return out.status, out.body, true
}

// answered: the computer's Alma can be asked again.
func (f *FarSwarms) answered(machine string) {
	f.mu.Lock()
	delete(f.away, machine)
	f.mu.Unlock()
}

func noFarSwarm() *jsonx.Object {
	o := jsonx.NewObject()
	o.Set("swarm", nil)
	return o
}

// held is what is answered without asking: that the computer's Alma didn't
// answer a moment ago, or that the chat is in no swarm. A computer that
// can't be asked is an error, never "no swarm": the client keeps what it
// shows and asks again.
func (f *FarSwarms) held(machine, chat string) (e *farSwarmError, none bool) {
	kin := ""
	if chat != "" {
		kin = farSwarmKin(f.panes(), chat)
	}
	now := f.now()
	f.mu.Lock()
	defer f.mu.Unlock()
	if a := f.away[machine]; a != nil && now.Before(a.until) {
		return &a.err, false
	}
	if chat == "" {
		return nil, false
	}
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
		return nil, true
	}
	c.askedAt = now
	return nil, false
}

func (f *FarSwarms) note(machine, chat string, out farSwarmAnswer, e *farSwarmError) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e != nil {
		a := f.away[machine]
		if a == nil {
			if f.away == nil {
				f.away = map[string]*farSwarmAway{}
			}
			a = &farSwarmAway{}
			f.away[machine] = a
		}
		a.err = *e
		a.until = f.now().Add(min(farSwarmIdle, farSwarmRetry<<min(a.fails, 8)))
		a.fails++
		return
	}
	delete(f.away, machine)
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

func (f *FarSwarms) fetch(machine, method, path string, args *jsonx.Object) (farSwarmAnswer, *farSwarmError) {
	call := f.call()
	if call == nil {
		return farSwarmAnswer{}, &farSwarmError{http.StatusServiceUnavailable, "unavailable", "herdr-core is not running"}
	}
	timeoutS, send := 15, ""
	var input []byte
	if method == http.MethodGet {
		q := url.Values{}
		for _, k := range args.Keys() {
			if v, ok := args.Val(k).(string); ok {
				q.Set(k, v)
			}
		}
		path += "?" + q.Encode()
	} else {
		// curl may be run more than once, so the script keeps the body.
		input, timeoutS = []byte(jsonx.MarshalString(args)), 28
		send = "-X " + method + " -H 'Content-Type: application/json' --data-binary @-"
	}
	body := `''`
	if input != nil {
		body = `$(cat)`
	}
	line := strings.NewReplacer("%BODY%", body, "%MAX%", strconv.Itoa(timeoutS-3), "%SEND%", send, "%PATH%", machineShq(path)).Replace(farSwarmScript)
	res, err := runMachineExecInput(call, machine, line, input, timeoutS)
	bad := func(code, msg string) (farSwarmAnswer, *farSwarmError) {
		return farSwarmAnswer{}, &farSwarmError{http.StatusBadGateway, code, msg}
	}
	switch {
	case err != nil:
		return bad("unavailable", err.Error())
	case res.Code == 4:
		return bad("no_alma", "Alma isn't running on "+machine)
	case res.Code == 5:
		return bad("no_curl", machine+" has no curl")
	case res.Code != 0:
		return bad("unavailable", "Alma on "+machine+" didn't answer")
	}
	out, ok := parseFarSwarm(res.Stdout)
	if !ok {
		return bad("bad_answer", "Alma on "+machine+" gave no answer that can be read")
	}
	return out, nil
}

func parseFarSwarm(stdout []byte) (out farSwarmAnswer, ok bool) {
	// A shell may have said something first.
	at := bytes.Index(stdout, []byte("A \x1f\x8b"))
	if at < 0 {
		return out, false
	}
	z, err := gzip.NewReader(bytes.NewReader(stdout[at+2:]))
	if err != nil {
		return out, false
	}
	b, err := io.ReadAll(io.LimitReader(z, farSwarmMax))
	if err != nil {
		return out, false
	}
	end := bytes.LastIndexByte(b, '\n')
	if end < 0 {
		return out, false
	}
	if out.status, err = strconv.Atoi(string(b[end+1:])); err != nil || out.status < 200 || out.status > 599 {
		return out, false
	}
	v, err := jsonx.Parse(b[:end])
	if err != nil {
		return out, false
	}
	out.body = objOf(v)
	return out, out.body != nil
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
