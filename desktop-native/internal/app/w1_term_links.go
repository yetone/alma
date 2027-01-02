package app

// w1_term_links.go: WebLinksAddon's hover. A URL under the pointer is
// underlined and takes the pointer cursor; the click that opens it is
// artA3TermLinkClick (artifacts_a3.go).

import (
	"sync"

	"github.com/egoist/mygo/ui"
)

// w1TermLink is the hovered link: absolute line, cells c0..c1.
type w1TermLink struct {
	line, c0, c1 int
	url          string
}

var (
	w1TermLinksMu sync.Mutex
	w1TermLinks   = map[*artTermSession]w1TermLink{}
)

func w1TermLinkOf(ss *artTermSession) (w1TermLink, bool) {
	w1TermLinksMu.Lock()
	defer w1TermLinksMu.Unlock()
	l, ok := w1TermLinks[ss]
	return l, ok
}

func w1TermSetLink(ss *artTermSession, l w1TermLink, ok bool) {
	w1TermLinksMu.Lock()
	defer w1TermLinksMu.Unlock()
	if ok {
		w1TermLinks[ss] = l
	} else {
		delete(w1TermLinks, ss)
	}
}

// w1TermLinkRange is artA3TermURLAt with the URL's cells.
func w1TermLinkRange(l *vtLine, col int) (int, int, string) {
	return artA3TermURLRange(l, col)
}

// w1TermHover tracks the link under the pointer (no button held, the
// program not tracking the mouse). It reports whether there is one or was
// one, so the grid draws again.
func w1TermHover(ss *artTermSession, line, col int, over bool) bool {
	_, had := w1TermLinkOf(ss)
	vt := ss.vt
	if vt == nil || !over || vt.mouse != 0 || ss.sel.dragging {
		w1TermSetLink(ss, w1TermLink{}, false)
		return had
	}
	c0, c1, u := w1TermLinkRange(vt.AbsLine(line), col)
	if u == "" {
		w1TermSetLink(ss, w1TermLink{}, false)
		return had
	}
	lk := w1TermLink{line: line, c0: c0, c1: c1, url: u}
	w1TermSetLink(ss, lk, true)
	return true
}

// w1TermLinkCursor gives the grid the pointer cursor over a link, and
// forgets the link once the pointer left the grid.
func w1TermLinkCursor(g ui.Element, ss *artTermSession) {
	if !g.Hovered() {
		w1TermSetLink(ss, w1TermLink{}, false)
		return
	}
	if _, ok := w1TermLinkOf(ss); ok {
		g.Cursor(ui.CursorPointer)
	}
}

// w1TermDrawLink underlines the hovered link in its cells' colors.
func w1TermDrawLink(p *ui.Painter, r ui.Rect, m *artTermMetrics, th *artTermTheme, ss *artTermSession) {
	lk, ok := w1TermLinkOf(ss)
	vt := ss.vt
	if !ok || vt == nil {
		return
	}
	y := lk.line - vt.ViewTop()
	if y < 0 || y >= vt.rows {
		return
	}
	l := vt.AbsLine(lk.line)
	if l == nil {
		return
	}
	base := r.Y + float32(y)*m.ch + m.baseline
	for x := lk.c0; x < lk.c1 && x < len(l.Cells); x++ {
		fg, _, _ := th.cellColors(&l.Cells[x])
		p.Fill(ui.Rect{X: r.X + float32(x)*m.cw, Y: base + 1, W: m.cw, H: 1}, fg, 0)
	}
}
