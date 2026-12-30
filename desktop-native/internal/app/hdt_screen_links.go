package app

// hdt_screen_links.go: links in herdr's terminal screen. A URL printed on
// the screen (http:// or https://) is underlined under the pointer, which
// takes the pointer cursor, and a plain click on it opens it in the
// browser, as in Alma's own terminal (artifacts_a3.go, w1_term_links.go).
// A drag still selects text. herdr's screen read writes colors as SGR and
// drops every other sequence, OSC 8 hyperlinks among them, so a hyperlink
// is found by the URL it shows; one whose label is not its URL can't be
// told from plain text.

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// hdtLinkSeg is a link's cells on one row: runes c0..c1.
type hdtLinkSeg struct {
	row, c0, c1 int
}

// hdtLink is a URL on the screen and the cells it shows on, one segment a
// row when the terminal wrapped it.
type hdtLink struct {
	url  string
	segs []hdtLinkSeg
}

func (l hdtLink) on() bool { return l.url != "" }

func (l hdtLink) same(o hdtLink) bool {
	if l.url != o.url || len(l.segs) != len(o.segs) {
		return false
	}
	for i := range l.segs {
		if l.segs[i] != o.segs[i] {
			return false
		}
	}
	return true
}

// hdtLinkStop is a character no URL printed as text runs through, as
// xterm's web-links has it: a space, a quote, a bracket of <…>.
func hdtLinkStop(r rune) bool {
	return r == 0 || unicode.IsSpace(r) || strings.ContainsRune("\"'<>`"+herdr.CursorBlank, r)
}

// hdtLinkChar is a character a URL wrapped onto the next row goes on
// with: printable ASCII, which every URL is made of (others percent-encoded).
func hdtLinkChar(r rune) bool {
	return r > 0x20 && r < 0x7f && !hdtLinkStop(r)
}

func hdtRowCells(rw *hdtRow) int {
	n := 0
	for _, r := range rw.text {
		n += herdr.CellWidth(string(r))
	}
	return n
}

// hdtRowFull says whether row r filled the terminal's width, so the row
// after it may go on with its line: it ends in the last column, or one
// before it when a wide character did not fit there.
func (st *hdtScreenState) hdtRowFull(r int) bool {
	if st.linkCols <= 0 || r < 0 || r+1 >= len(st.rows) {
		return false
	}
	w := hdtRowCells(st.rows[r])
	return w >= st.linkCols-1 && w <= st.linkCols
}

// hdtLinkText is rows joined from (r0, c0) for n runes at most, with
// where each rune is.
type hdtLinkText struct {
	text []rune
	at   []hdtLinkSeg // at[i]: the row and rune of text[i]
}

// hdtLinkAt is the link under rune col of row, if there is one.
func (st *hdtScreenState) hdtLinkAt(row, col int) hdtLink {
	rows := st.rows
	if row < 0 || row >= len(rows) || col < 0 || col >= len(rows[row].text) || hdtLinkStop(rows[row].text[col]) {
		return hdtLink{}
	}
	// Back to the row the line starts on.
	first := row
	for first > 0 && st.hdtRowFull(first-1) && hdtLinkChar(rows[first].text[0]) && len(rows[first-1].text) > 0 &&
		hdtLinkChar(rows[first-1].text[len(rows[first-1].text)-1]) {
		first--
	}
	var lt hdtLinkText
	for r := first; r < len(rows); r++ {
		t := rows[r].text
		for c, ch := range t {
			lt.text = append(lt.text, ch)
			lt.at = append(lt.at, hdtLinkSeg{r, c, c + 1})
		}
		if !st.hdtRowFull(r) || len(t) == 0 || !hdtLinkChar(t[len(t)-1]) || r+1 >= len(rows) || len(rows[r+1].text) == 0 ||
			!hdtLinkChar(rows[r+1].text[0]) {
			break
		}
	}
	// The run of the line around the cell.
	idx := -1
	for i, a := range lt.at {
		if a.row == row && a.c0 == col {
			idx = i
			break
		}
	}
	if idx < 0 {
		return hdtLink{}
	}
	s, e := idx, idx+1
	for s > 0 && !hdtLinkStop(lt.text[s-1]) {
		s--
	}
	for e < len(lt.text) && !hdtLinkStop(lt.text[e]) {
		e++
	}
	// The last http(s):// in the run at or before the cell.
	start := -1
	for i := s; i <= idx; i++ {
		if hdtSchemeAt(lt.text[s:e], i-s) {
			start = i
		}
	}
	if start < 0 {
		return hdtLink{}
	}
	u := string(lt.text[start:e])
	u = u[:hdtTrimURL(u)]
	end := start + utf8.RuneCountInString(u)
	if idx >= end || strings.HasSuffix(u, "://") {
		return hdtLink{}
	}
	if !webURL(u) {
		return hdtLink{}
	}
	lk := hdtLink{url: u}
	for i := start; i < end; i++ {
		a := lt.at[i]
		if n := len(lk.segs); n > 0 && lk.segs[n-1].row == a.row {
			lk.segs[n-1].c1 = a.c1
		} else {
			lk.segs = append(lk.segs, a)
		}
	}
	return lk
}

// hdtSchemeAt says whether t[i:] starts with http:// or https://.
func hdtSchemeAt(t []rune, i int) bool {
	rest := strings.ToLower(string(t[i:min(len(t), i+8)]))
	return strings.HasPrefix(rest, "http://") || strings.HasPrefix(rest, "https://")
}

// hdtTrimURL is the length of u less the punctuation a sentence puts
// after it: "see https://a.b/c." A closing bracket stays when the URL
// opened it, as in https://en.wikipedia.org/wiki/Go_(language).
func hdtTrimURL(u string) int {
	for len(u) > 0 {
		r, n := utf8.DecodeLastRuneInString(u)
		switch r {
		case '.', ',', ';', ':', '!', '?', '\'', '"':
		case ')', ']', '}':
			open := map[rune]rune{')': '(', ']': '[', '}': '{'}[r]
			if strings.Count(u, string(r)) <= strings.Count(u, string(open)) {
				return len(u)
			}
		default:
			return len(u)
		}
		u = u[:len(u)-n]
	}
	return 0
}

// hdtLinkUnder is the link under a point of the element, if any.
func (st *hdtScreenState) hdtLinkUnder(x, y float32) hdtLink {
	if len(st.rows) == 0 || st.metrics.lh <= 0 {
		return hdtLink{}
	}
	cy := y + st.scrollY - st.top
	if cy < 0 {
		return hdtLink{}
	}
	r := int(cy / st.metrics.lh)
	if r >= len(st.rows) {
		return hdtLink{}
	}
	return st.hdtLinkAt(r, st.rows[r].under(x+st.scrollX-hdtPadX))
}

// hdtLinkHover tracks the link under the pointer, with no button held and
// the program not taking the mouse. It reports whether it changed.
func (st *hdtScreenState) hdtLinkHover(ev ui.InputEvent) bool {
	was := st.linkHover
	if ev.Button >= 0 || st.sel.dragging || st.appMouse != nil && st.takesMouse(ev.Mods) {
		st.linkHover = hdtLink{}
	} else {
		st.linkHover = st.hdtLinkUnder(ev.X, ev.Y)
	}
	return !was.same(st.linkHover)
}

// hdtLinkClicked is the URL a release opens: the press and the release
// were both on it and nothing was selected (a drag selects text).
func (st *hdtScreenState) hdtLinkClicked(ev ui.InputEvent) string {
	if !st.linkPress.on() || !st.sel.empty() || ev.Button != 0 {
		return ""
	}
	if l := st.hdtLinkUnder(ev.X, ev.Y); l.same(st.linkPress) {
		return l.url
	}
	return ""
}

// hdtDrawLinkHover underlines the link under the pointer.
func hdtDrawLinkHover(pt *ui.Painter, p *theme.Palette, st *hdtScreenState, x, y float32) {
	l := st.linkHover
	if !l.on() || !st.sel.empty() {
		return
	}
	m := st.metrics
	th := max(1, m.size/12)
	for _, sg := range l.segs {
		if sg.row >= len(st.rows) {
			continue
		}
		rw := st.rows[sg.row]
		if sg.c1 > len(rw.text) {
			continue // the screen changed under the pointer
		}
		base := y + float32(sg.row)*m.lh + m.half + m.asc
		pt.Fill(ui.Rect{X: x + rw.xs[sg.c0], Y: base + m.desc*0.45, W: rw.xs[sg.c1] - rw.xs[sg.c0], H: th}, p.Foreground, 0)
	}
}

// hdtOpenLink opens a clicked link in the browser: web pages only, as
// openExternalWeb.
var hdtOpenLink = func(u string) { openExternalWeb(u) }
