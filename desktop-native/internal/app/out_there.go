package app

// The Outputs panel of a chat on another computer: which of the files its
// replies link are there. That computer's own Alma is asked, a few at a
// time, and a list is made again as the answers come.

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
)

const (
	outThereAtOnce = 4                // asked of all computers at the same time
	outThereGood   = time.Minute      // a file found there is taken for there
	outThereMost   = 10 * time.Minute // both grow to this while the answer stays the same
	outThereKeep   = 2048             // answers kept, and as many from before them
)

// outThereAgain is how long a file that is not there is not asked about, and
// a computer that didn't answer not asked at all (tests shorten it).
var outThereAgain = 8 * time.Second

var outThereNow = time.Now // tests move it

// outThereFinds counts the answers that change a list (outHow).
var outThereFinds atomic.Uint64

// outThereSt is what the other computers said; the UI thread's alone.
type outThereSt struct {
	m, old map[string]*outThereE // by address
	queue  []*outThereE
	asking int
	first  map[string]int       // per computer, the files being asked about for the first time
	down   map[string]time.Time // the computers that didn't answer, and when
}

type outThereE struct {
	cl          *api.Client
	path        string
	there       bool
	known, busy bool
	asked       bool // before this time
	at          time.Time
	wait        time.Duration // how long the answer holds
}

// outThereOn is whether a file is there on cl's computer, as far as is
// known: false until it has answered. nil when there is no asking it.
func (a *App) outThereOn(cl *api.Client) func(path string) bool {
	if cl == nil || a.ctx == nil {
		return nil
	}
	return func(path string) bool { return path != "" && a.outThere.has(a, cl, path) }
}

// hdcOutThere is outThereOn for the other computer sel's chat runs on.
func (a *App) hdcOutThere(sel *hdcSel) func(path string) bool {
	return a.outThereOn(a.hdcOwner(sel)) // hd_far.go
}

// artOutThere is outThereOn for an Alma chat of another computer.
func (a *App) artOutThere() func(path string) bool {
	if !a.rcRemote() || webFileUI {
		return nil
	}
	return a.outThereOn(a.client)
}

// outHow tells a list made with there from one made without it, before the
// last answer, or so long ago that a file may have come or gone. Both parts
// only grow, so no two such lists have the same.
func outHow(there func(path string) bool) uint64 {
	if there == nil {
		return 0
	}
	return 1 + outThereFinds.Load() + uint64(outThereNow().Unix()/30)
}

func (o *outThereSt) of(cl *api.Client, path string) *outThereE {
	k := cl.Base + "\n" + path
	if e := o.m[k]; e != nil {
		return e
	}
	e := o.old[k]
	if e == nil {
		e = &outThereE{path: path}
	}
	if o.m == nil || len(o.m) >= outThereKeep {
		o.old, o.m = o.m, map[string]*outThereE{}
	}
	o.m[k] = e
	return e
}

func (o *outThereSt) isDown(base string) bool { return outThereNow().Sub(o.down[base]) < outThereAgain }

func (o *outThereSt) has(a *App, cl *api.Client, path string) bool {
	e := o.of(cl, path)
	if !e.busy && (!e.known || outThereNow().Sub(e.at) >= e.wait) && !o.isDown(cl.Base) {
		e.cl, e.busy = cl, true
		if !e.asked {
			if o.first == nil {
				o.first = map[string]int{}
			}
			o.first[cl.Base]++
		}
		o.queue = append(o.queue, e)
		o.next(a)
	}
	return e.there
}

// next asks about the files waiting, in the order they came.
func (o *outThereSt) next(a *App) {
	for o.asking < outThereAtOnce && len(o.queue) > 0 {
		e := o.queue[0]
		o.queue = o.queue[1:]
		if o.isDown(e.cl.Base) { // found out since; asked again with the rest
			o.done(e)
			continue
		}
		o.asking++
		cl, path := e.cl, e.path
		go func() {
			ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
			_, err := cl.ArtFetchBytes(ctx, cl.Base+"/api/files-abs?maxBytes=1&path="+herdr.EncodeURIComponent(path), 1<<20)
			cancel()
			a.updateIf(func() bool { return o.answer(a, e, err) })
		}()
	}
}

// done is true when e was the last of its computer's files never asked about
// before.
func (o *outThereSt) done(e *outThereE) bool {
	e.busy = false
	if e.asked {
		return false
	}
	e.asked = true
	if o.first[e.cl.Base]--; o.first[e.cl.Base] > 0 {
		return false
	}
	delete(o.first, e.cl.Base)
	return true
}

// answer takes in one answer; true when something shown may change by it.
func (o *outThereSt) answer(a *App, e *outThereE, err error) bool {
	base := e.cl.Base
	o.asking--
	last := o.done(e)
	defer o.next(a)
	var he *api.Error
	if err != nil && !(errors.As(err, &he) && he.Status >= 400 && he.Status < 500) {
		// It said nothing about the file. What is known stands, and the
		// lists ask again in a while.
		if !o.isDown(base) {
			if o.down == nil {
				o.down = map[string]time.Time{}
			}
			o.down[base] = outThereNow()
			go func() {
				if hdcSleep(a.ctx, outThereAgain) {
					a.update(func() { outThereFinds.Add(1) })
				}
			}()
		}
		return last
	}
	there := err == nil
	changed := there != e.there
	switch {
	case e.known && !changed:
		e.wait = min(2*e.wait, outThereMost)
	case there:
		e.wait = outThereGood
	default:
		e.wait = outThereAgain
	}
	e.known, e.there, e.at = true, there, outThereNow()
	if changed {
		outThereFinds.Add(1)
	}
	return changed || last
}
