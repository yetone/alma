package app

// Per-frame fence parses, cached by source. An immediate-mode view
// rebuilds every visible block on every frame, so an unchanged chart, DOT
// graph, TikZ picture, mesh file or diff must parse once, not once a frame.

import (
	"sync"

	"github.com/yetone/alma/desktop-native/internal/mdchart"
	"github.com/yetone/alma/desktop-native/internal/mdmesh"
	"github.com/yetone/alma/desktop-native/internal/mdtikz"
)

// sourceCache is a bounded, goroutine-safe cache from a fence's source
// (or (lang, source) pair) to its parsed result. It wraps sourceLRU.
type sourceCache[K comparable, V any] struct {
	mu sync.Mutex
	c  *sourceLRU[K, V]
}

func newFigureSourceCache[K comparable, V any](capacity int) *sourceCache[K, V] {
	return &sourceCache[K, V]{c: newSourceLRU[K, V](capacity, nil)}
}

// cached returns key's value, calling parse once on a miss. Failed parses
// are cached too: the same source stays invalid without re-parsing. parse
// runs outside the lock so a slow parse never blocks other blocks' hits.
func (s *sourceCache[K, V]) cached(key K, parse func() V) V {
	s.mu.Lock()
	v, ok := s.c.get(key)
	s.mu.Unlock()
	if ok {
		return v
	}
	v = parse()
	s.mu.Lock()
	s.c.put(key, v)
	s.mu.Unlock()
	return v
}

func (s *sourceCache[K, V]) size() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.c.len()
}

type chartCacheVal struct {
	spec *mdchart.Spec
	ok   bool
}

var chartCache = newFigureSourceCache[string, chartCacheVal](64)

func parseChartCached(src string) (*mdchart.Spec, bool) {
	v := chartCache.cached(src, func() chartCacheVal {
		spec, ok := mdchart.Parse(src)
		return chartCacheVal{spec, ok}
	})
	return v.spec, v.ok
}

type meshKey struct{ lang, src string }

type meshCacheVal struct {
	m  *mdmesh.Mesh
	ok bool
}

var meshCache = newFigureSourceCache[meshKey, meshCacheVal](16)

func parseMeshCached(lang, src string) (*mdmesh.Mesh, bool) {
	v := meshCache.cached(meshKey{lang, src}, func() meshCacheVal {
		m, ok := mdmesh.Parse(lang, src)
		return meshCacheVal{m, ok}
	})
	return v.m, v.ok
}

type dotCacheVal struct {
	mer string
	ok  bool
}

var dotCache = newFigureSourceCache[string, dotCacheVal](32)

func dotMermaidCached(source string) (string, bool) {
	v := dotCache.cached(source, func() dotCacheVal {
		mer, ok := dotToMermaid(source)
		return dotCacheVal{mer, ok}
	})
	return v.mer, v.ok
}

type tikzCacheVal struct {
	svg string
	ok  bool
}

var tikzCache = newFigureSourceCache[string, tikzCacheVal](32)

// tikzRenderCached caches the SVG markup mdtikz.Render builds; the
// parsed *ui.SVG is cached separately by cachedSVG.
func tikzRenderCached(src string) (string, bool) {
	v := tikzCache.cached(src, func() tikzCacheVal {
		svg, ok := mdtikz.Render(src)
		return tikzCacheVal{svg, ok}
	})
	return v.svg, v.ok
}

type diffKey struct{ info, text string }

type diffCacheVal struct{ files []diffFile }

var diffCache = newFigureSourceCache[diffKey, diffCacheVal](16)

// parseDiffCached returns a shared, read-only []diffFile: callers
// must not modify it.
func parseDiffCached(info, text string) []diffFile {
	return diffCache.cached(diffKey{info, text}, func() diffCacheVal {
		return diffCacheVal{parseDiff(info, text)}
	}).files
}
