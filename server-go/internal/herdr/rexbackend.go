package herdr

// Rex beside the old herdr, as one backend: the hub, the call router and
// everything that reads "a pane that isn't Herdr Core's" see Rex's
// sessions with herdr's workspaces. Herdr itself is untouched, and with no
// Rex on this computer everything goes to it as before.

import (
	"context"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

type herdrCaller interface {
	Call(method string, params any, timeout time.Duration) (any, error)
}

// RexBackend is the old herdr's backend with Rex's sessions in it.
type RexBackend struct {
	Backend // the old herdr's
	rex     *rexSource
	// presentIn is whether a socket is there.
	presentIn func(string) bool
	now       func() time.Time

	mu           sync.Mutex
	onEvent      func(string, *jsonx.Object)
	onClose      func(error)
	unsubOld     func()
	oldUp, rexUp bool
	last         *jsonx.Object // Rex's last snapshot
	lastAt       time.Time
}

// WithRex is old with Rex beside it, or old itself where Rex can't be.
func WithRex(old Backend, env func(string) string, home, goos string) Backend {
	sockets := rexSocketCandidates(env, home, goos)
	if len(sockets) == 0 {
		return old
	}
	present := func(s string) bool { _, err := os.Stat(s); return err == nil }
	b := &RexBackend{Backend: old, presentIn: present, now: time.Now}
	b.rex = newRexSource(&rexClient{sockets: sockets, present: present, onEvent: b.event}, home)
	return b
}

func (b *RexBackend) event(name, _, block string, payload *jsonx.Object) {
	if !b.rex.noteEvent(name, block, payload) {
		return
	}
	b.mu.Lock()
	tell := b.onEvent
	b.mu.Unlock()
	if tell != nil {
		tell("rex."+name, nil)
	}
}

func (b *RexBackend) rexThere() bool {
	for _, s := range b.rex.client.sockets {
		if b.presentIn(s) {
			return true
		}
	}
	return false
}

// Sockets is the old herdr's, and Rex's where one is: with herdr's gone
// the hub still has something to read.
func (b *RexBackend) Sockets() []string {
	out := append([]string(nil), b.Backend.Sockets()...)
	for _, s := range b.rex.client.sockets {
		if b.presentIn(s) {
			out = append(out, s)
		}
	}
	return out
}

func (b *RexBackend) isRexSocket(s string) bool {
	for _, x := range b.rex.client.sockets {
		if x == s {
			return true
		}
	}
	return false
}

// SetSocket moves the old herdr's client; Rex finds its own.
func (b *RexBackend) SetSocket(s string) {
	if !b.isRexSocket(s) {
		b.Backend.SetSocket(s)
	}
}

// Snapshot is both's. Herdr failing while it is there is an error, as
// without Rex, so that the hub keeps its panes for the moment it takes.
func (b *RexBackend) Snapshot(ctx context.Context) (*jsonx.Object, error) {
	var rex *jsonx.Object
	var rexErr error = errRexAway
	done := make(chan struct{})
	go func() {
		defer close(done)
		if b.rexThere() {
			rex, rexErr = b.rex.Snapshot(5 * time.Second)
		}
	}()
	old, oldErr := b.herdr(ctx)
	<-done

	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	if rexErr == nil {
		b.last, b.lastAt = rex, now
	} else if b.last != nil && b.rexThere() && now.Sub(b.lastAt) < hubOfflineGrace {
		rex = b.last // a read that failed for a moment
	} else {
		b.last = nil
	}
	b.rexUp = rex != nil
	if oldErr != nil {
		if rex == nil || !b.gone(oldErr) {
			return nil, oldErr
		}
	}
	wasUp := b.oldUp
	b.oldUp = oldErr == nil
	if b.oldUp && !wasUp && b.onClose != nil && b.unsubOld == nil {
		// Herdr is up since: the hub subscribes again, to both.
		go b.onClose(errRexAway)
	}
	if rex == nil {
		return old, nil
	}
	if !b.oldUp {
		return rex, nil
	}
	return MergeSnapshots(old, rex), nil
}

// gone is whether err says nothing listens on herdr's socket.
func (b *RexBackend) gone(err error) bool {
	return !b.presentIn(b.Backend.Socket()) || refusedErr.MatchString(err.Error()) || strings.Contains(err.Error(), "connection refused")
}

// herdr is the old herdr's snapshot, on the first of its sockets where
// something listens: the hub only tries the next one when none of this
// answers.
func (b *RexBackend) herdr(ctx context.Context) (*jsonx.Object, error) {
	was := b.Backend.Socket()
	snap, err := b.Backend.Snapshot(ctx)
	if err == nil || !b.gone(err) {
		return snap, err
	}
	for _, s := range b.Backend.Sockets() {
		if s == was || !b.presentIn(s) {
			continue
		}
		b.Backend.SetSocket(s)
		if snap, e := b.Backend.Snapshot(ctx); e == nil {
			return snap, nil
		}
	}
	b.Backend.SetSocket(was)
	return nil, err
}

// Subscribe is both's events; it ends when the old herdr's stream does.
func (b *RexBackend) Subscribe(onEvent func(string, *jsonx.Object), onClose func(error)) func() {
	b.mu.Lock()
	b.onEvent, b.onClose, b.unsubOld = onEvent, onClose, nil
	up := b.oldUp
	b.mu.Unlock()
	if up {
		unsub := b.Backend.Subscribe(onEvent, onClose)
		b.mu.Lock()
		b.unsubOld = unsub
		b.mu.Unlock()
	}
	return func() {
		b.mu.Lock()
		unsub := b.unsubOld
		b.onEvent, b.onClose, b.unsubOld = nil, nil, nil
		b.mu.Unlock()
		if unsub != nil {
			unsub()
		}
	}
}

// Answers is whether the multiplexer a pane is in was there last: a pane
// missing from the snapshot is closed only then.
func (b *RexBackend) Answers(paneID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if isRexID(paneID) {
		return b.rexUp
	}
	return b.oldUp
}

// Running is which of the two answered last, for the clients to name them.
func (b *RexBackend) Running() (herdr, rex bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.oldUp, b.rexUp
}

// Call goes to the one the call is about; a new workspace to the one asked
// for (backend), and to whichever runs when only one does.
func (b *RexBackend) Call(method string, params any, timeout time.Duration) (any, error) {
	p := objOf(params)
	b.mu.Lock()
	onlyRex := b.rexUp && !b.oldUp
	b.mu.Unlock()
	toRex := false
	for _, k := range []string{"pane_id", "tab_id", "workspace_id"} {
		if id, ok := strAt(p, k); ok && isRexID(id) {
			toRex = true
		}
	}
	if t, ok := strAt(p, "target"); ok && !toRex {
		_, toRex = b.rex.blockOf(t)
	}
	switch method {
	case "workspace.create":
		toRex = strVal(p, "backend") == "rex" || onlyRex
	case "ping":
		toRex = onlyRex
	}
	if toRex {
		return b.rex.Call(method, p, timeout)
	}
	if c, ok := b.Backend.(herdrCaller); ok {
		return c.Call(method, params, timeout)
	}
	return nil, unavailable("herdr is not running")
}

// Close ends Rex's connection.
func (b *RexBackend) Close() { b.rex.client.Close() }

// toRex is whether a new workspace opens in Rex, whatever else runs: asked
// for there, or, with nothing asked, by the setting.
func (r *CallRouter) toRex(method string, backend any) bool {
	if method != "workspace.create" {
		return false
	}
	return backend == "rex" || (backend == nil && r.RexFirst != nil && r.RexFirst())
}

// rexFirst is Settings → General → "New workspaces open in" on Rex, while
// it runs.
func (r *Runtime) rexFirst() bool {
	return r.o.NewWorkspacesOnRex != nil && r.rex.Answers(RexPrefix) && r.o.NewWorkspacesOnRex()
}

// NewWorkspacesOnRex is that setting, general.herdrNewWorkspacesOnRex: off
// unless it is true.
func NewWorkspacesOnRex(settings *jsonx.Object) bool {
	g, ok := jsonx.AsObject(val(settings, "general"))
	return ok && g.Val("herdrNewWorkspacesOnRex") == true
}
