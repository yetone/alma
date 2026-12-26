package app

// m2 beautiful-mermaid: the inline mermaid block draws what Electron's
// does, by running the same renderer. m2_bm.js.gz is beautiful-mermaid
// 1.1.3 (with elkjs, its layout) and Alma's mermaidRender.ts wrappers
// (normalizeStyleColorFunctions, ensureReadableStyleText,
// normalizeSubgraphIds, BEAUTIFUL_OPTIONS, renderStreamingMermaid), bundled
// by bun as one IIFE that defines m2BmRender(code, streaming) → SVG. It
// runs in goja, in a goroutine of its own: one layout takes ~100ms warm,
// the engine ~300ms to load. m2_svg.go paints the SVG.
//
// Native merParse lays out every diagram family it supports in Go in well
// under a millisecond and is returned immediately; the goja worker is only
// a fallback for source native merParse cannot read, or an asynchronous
// upgrade when m2BmHighFidelity is on (e2e parity shots). No frame ever
// waits on the JS engine.
//
// Rebuild the bundle (on mac1, alma-server's node_modules linked in):
//
//	bun build m2_bm_entry.ts --target=browser --format=iife --minify \
//	  --banner="var __require=null;" --outfile=bm2.js && gzip -9 bm2.js

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/base64"
	"io"
	"sync"
	"time"

	"github.com/dop251/goja"
)

//go:embed m2_bm.js.gz
var m2BmBundle []byte

// m2BmHighFidelity upgrades natively laid out diagrams to beautiful-mermaid's
// SVG asynchronously. Off by default: native merParse is sub-millisecond and
// needs no JS. e2e pixel-parity tests enable it.
var m2BmHighFidelity = false

// m2BmEntry is the render of one source.
type m2BmEntry struct {
	code      string
	block     string // streaming block identity, for superseded-render skipping
	seq       uint64
	streaming bool
	done      chan struct{}
	doc       *m2SvgDoc // nil when beautiful-mermaid could not render it
	ds        map[merColors]*merDiagram
	wakes     []func()
}

var m2Bm struct {
	mu      sync.Mutex
	cache   map[string]*m2BmEntry
	order   []string
	jobs    chan *m2BmEntry
	pending int
	seq     uint64
	latest  map[string]uint64 // block -> newest queued streaming seq
}

const m2BmCacheMax = 96

// m2BmLatestMax bounds the block->seq map: forgetting a block only
// means an older snapshot may render instead of being skipped.
const m2BmLatestMax = 4 * m2BmCacheMax

func m2BmRememberLatest(latest map[string]uint64, block string, seq uint64) {
	if _, ok := latest[block]; !ok && len(latest) >= m2BmLatestMax {
		for b := range latest {
			delete(latest, b)
			break
		}
	}
	latest[block] = seq
}

// m2BmForgetLatest drops every block whose newest snapshot was e.
func m2BmForgetLatest(latest map[string]uint64, e *m2BmEntry) {
	if e == nil || !e.streaming || e.block == "" {
		return
	}
	for b, seq := range latest {
		if seq == e.seq {
			delete(latest, b)
		}
	}
}

// m2BmErr is the last error of the engine, for tests.
var m2BmErr error

// Native merParse cache: diagrams keyed by source and palette, bounded O(1).
type merCacheKey struct {
	code string
	col  merColors
}

type merCacheVal struct {
	d  *merDiagram
	ok bool
}

var merNativeCache = struct {
	mu sync.Mutex
	c  *sourceLRU[merCacheKey, merCacheVal]
}{c: newSourceLRU[merCacheKey, merCacheVal](128, nil)}

// merParseCached is merParse behind a bounded cache: repeated frames of
// the same diagram (and its palette) do no layout work at all.
func merParseCached(code string, col merColors) (*merDiagram, bool) {
	k := merCacheKey{code: code, col: col}
	merNativeCache.mu.Lock()
	if v, ok := merNativeCache.c.get(k); ok {
		merNativeCache.mu.Unlock()
		return v.d, v.ok
	}
	merNativeCache.mu.Unlock()
	d, ok := merParse(code, col)
	merNativeCache.mu.Lock()
	merNativeCache.c.put(k, merCacheVal{d: d, ok: ok})
	merNativeCache.mu.Unlock()
	return d, ok
}

func m2BmKey(code string, streaming bool) string {
	if streaming {
		return "s\x00" + code
	}
	return "c\x00" + code
}

// m2BmPending is the number of beautiful-mermaid layouts still running.
func m2BmPending() int {
	m2Bm.mu.Lock()
	defer m2Bm.mu.Unlock()
	return m2Bm.pending
}

// m2BmRequest returns the entry of code, starting its render; wake runs
// when a render it started finishes.
func m2BmRequest(code string, streaming bool, wake func()) *m2BmEntry {
	return m2BmRequestFor("", code, streaming, wake)
}

// m2BmRequestFor is m2BmRequest for a named streaming block; when a newer
// snapshot of the same block is queued, the older one is skipped by the
// worker instead of building a FIFO backlog.
func m2BmRequestFor(block, code string, streaming bool, wake func()) *m2BmEntry {
	m2Bm.mu.Lock()
	defer m2Bm.mu.Unlock()
	k := m2BmKey(code, streaming)
	if e := m2Bm.cache[k]; e != nil {
		if streaming && block != "" {
			if m2Bm.latest == nil {
				m2Bm.latest = map[string]uint64{}
			}
			if e.seq > m2Bm.latest[block] {
				m2BmRememberLatest(m2Bm.latest, block, e.seq)
			}
		}
		select {
		case <-e.done:
		default:
			if wake != nil && len(e.wakes) < 4 {
				e.wakes = append(e.wakes, wake)
			}
		}
		return e
	}
	if m2Bm.cache == nil {
		m2Bm.cache = map[string]*m2BmEntry{}
		m2Bm.jobs = make(chan *m2BmEntry, 1024)
		go m2BmWorker(m2Bm.jobs)
	}
	m2Bm.seq++
	e := &m2BmEntry{code: code, block: block, seq: m2Bm.seq, streaming: streaming, done: make(chan struct{}), ds: map[merColors]*merDiagram{}}
	if streaming && block != "" {
		if m2Bm.latest == nil {
			m2Bm.latest = map[string]uint64{}
		}
		m2BmRememberLatest(m2Bm.latest, block, e.seq)
	}
	if wake != nil {
		e.wakes = append(e.wakes, wake)
	}
	m2Bm.cache[k] = e
	m2Bm.order = append(m2Bm.order, k)
	for len(m2Bm.order) > m2BmCacheMax {
		old := m2Bm.order[0]
		m2Bm.order = m2Bm.order[1:]
		if o := m2Bm.cache[old]; o != nil {
			select {
			case <-o.done:
				delete(m2Bm.cache, old)
				m2BmForgetLatest(m2Bm.latest, o)
			default:
				m2Bm.order = append(m2Bm.order, old) // still running: keep it
			}
		}
		if len(m2Bm.order) > 4*m2BmCacheMax {
			break
		}
	}
	m2Bm.pending++
	select {
	case m2Bm.jobs <- e:
	default:
		// The queue is full: give up on this one.
		m2Bm.pending--
		close(e.done)
	}
	return e
}

// m2BmFinish publishes an entry's result and wakes its waiters.
func m2BmFinish(e *m2BmEntry, doc *m2SvgDoc) {
	m2Bm.mu.Lock()
	e.doc = doc
	wakes := e.wakes
	e.wakes = nil
	m2Bm.pending--
	close(e.done)
	m2Bm.mu.Unlock()
	for _, w := range wakes {
		w()
	}
}

// m2BmWorker renders the queued sources in one goja runtime. A stream's
// superseded renders are skipped.
func m2BmWorker(jobs chan *m2BmEntry) {
	var fn goja.Callable
	var vm *goja.Runtime
	load := func() {
		zr, err := gzip.NewReader(bytes.NewReader(m2BmBundle))
		if err != nil {
			return
		}
		src, err := io.ReadAll(zr)
		if err != nil {
			return
		}
		vm = goja.New()
		_, _ = vm.RunString("var console={log(){},warn(){},error(){},info(){},debug(){}};var global=globalThis;")
		_ = vm.Set("setTimeout", func(f goja.Callable, _ ...goja.Value) int { _, _ = f(nil); return 0 })
		_ = vm.Set("clearTimeout", func(goja.Value) {})
		_ = vm.Set("atob", func(s string) string { // entities' decode tables
			b, _ := base64.StdEncoding.DecodeString(s)
			r := make([]rune, len(b))
			for i, c := range b {
				r[i] = rune(c)
			}
			return string(r)
		})
		if _, err := vm.RunString(string(src)); err != nil {
			m2BmErr = err
			vm = nil
			return
		}
		fn, _ = goja.AssertFunction(vm.Get("m2BmRender"))
	}
	for e := range jobs {
		// Latest-only streaming: if a newer snapshot of the same block is
		// already queued, this stale one finishes without a layout.
		if e.streaming && e.block != "" {
			m2Bm.mu.Lock()
			stale := e.seq < m2Bm.latest[e.block]
			m2Bm.mu.Unlock()
			if stale {
				m2BmFinish(e, nil)
				continue
			}
		}
		svg := ""
		if fn == nil && vm == nil {
			load()
		}
		if fn != nil {
			func() {
				defer func() {
					if recover() != nil {
						vm, fn = nil, nil // reload the runtime next time
					}
				}()
				t := time.AfterFunc(5*time.Second, func() { vm.Interrupt("m2: mermaid layout timed out") })
				v, err := fn(nil, vm.ToValue(e.code), vm.ToValue(e.streaming))
				t.Stop()
				vm.ClearInterrupt()
				if err == nil {
					svg = v.String()
				} else {
					m2BmErr = err
				}
			}()
		}
		var doc *m2SvgDoc
		if svg != "" {
			doc, _ = m2SvgParse(svg)
		}
		m2BmFinish(e, doc)
	}
}

// diagram is the entry's diagram in col, or nil.
func (e *m2BmEntry) diagram(col merColors) *merDiagram {
	m2Bm.mu.Lock()
	defer m2Bm.mu.Unlock()
	if e.doc == nil {
		return nil
	}
	d := e.ds[col]
	if d == nil {
		d = m2SvgDiagram(e.doc, col)
		e.ds[col] = d
		w5MerRegister(d, e.doc, col) // w5_mermaid_morph.go
	}
	return d
}

func (a *App) m2BmWake() func() {
	return func() {
		go a.update(func() {})
		time.AfterFunc(300*time.Millisecond, func() { a.update(func() {}) })
	}
}

// m2MerParse is merParse with the beautiful-mermaid fallback: native
// merParse immediately for the families it reads, the goja worker only
// when native cannot read the source (or as an async upgrade when
// m2BmHighFidelity is on). It never blocks the UI thread.
func (a *App) m2MerParse(code string, col merColors, open bool) (*merDiagram, bool) {
	return a.m2MerParseBlock("", code, col, open)
}

// m2MerParseBlock is m2MerParse with a stable streaming block identity, so
// superseded snapshots of the same block are skipped by the worker.
func (a *App) m2MerParseBlock(block, code string, col merColors, open bool) (*merDiagram, bool) {
	if m2BmHighFidelity {
		e := m2BmRequestFor(block, code, open, a.m2BmWake())
		select {
		case <-e.done:
			if d := e.diagram(col); d != nil {
				return d, true
			}
		default:
		}
		if d, ok := merParseCached(code, col); ok {
			return d, true
		}
		return nil, false
	}
	if d, ok := merParseCached(code, col); ok {
		return d, true
	}
	e := m2BmRequestFor(block, code, open, a.m2BmWake())
	select {
	case <-e.done:
		if d := e.diagram(col); d != nil {
			return d, true
		}
	default:
	}
	return nil, false
}

// m2BmStale reports that the block showing d for code should lay out
// again: the render of code has come and d is not it.
func m2BmStale(d *merDiagram, code string, open bool) bool {
	m2Bm.mu.Lock()
	defer m2Bm.mu.Unlock()
	e := m2Bm.cache[m2BmKey(code, open)]
	if e == nil || e.doc == nil {
		return false
	}
	select {
	case <-e.done:
	default:
		return false
	}
	for _, x := range e.ds {
		if x == d {
			return false
		}
	}
	return true
}
