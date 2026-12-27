package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// hdtLinkRows is a screen of lines, each rune one 8px cell.
func hdtLinkRows(lines ...string) []*hdtRow {
	var rows []*hdtRow
	for _, l := range lines {
		rw := &hdtRow{text: []rune(l)}
		for i := range rw.text {
			rw.xs = append(rw.xs, float32(i)*8)
		}
		rw.xs = append(rw.xs, float32(len(rw.text))*8)
		rw.w = rw.xs[len(rw.text)]
		rows = append(rows, rw)
	}
	return rows
}

func hdtLinkState(cols int, lines ...string) *hdtScreenState {
	st := &hdtScreenState{rows: hdtLinkRows(lines...), top: hdtPadTop, linkCols: cols, keepFromBottom: -1}
	st.metrics.lh = 16
	return st
}

func TestHdtLinkAt(t *testing.T) {
	for _, c := range []struct {
		line string
		col  int
		want string
	}{
		{"see https://example.com/a?b=1 now", 4, "https://example.com/a?b=1"},
		{"see https://example.com/a?b=1 now", 28, "https://example.com/a?b=1"},
		{"see https://example.com/a?b=1 now", 29, ""}, // the space after it
		{"see https://example.com/a?b=1 now", 1, ""},  // before it
		{"end https://example.com/a.", 10, "https://example.com/a"},
		{"end https://example.com/a.", 25, ""}, // the full stop
		{"(see https://example.com/a), ok", 25, "https://example.com/a"},
		{"wiki https://en.wikipedia.org/wiki/Go_(language) ok", 20, "https://en.wikipedia.org/wiki/Go_(language)"},
		{"wiki https://en.wikipedia.org/wiki/Go_(language).", 47, "https://en.wikipedia.org/wiki/Go_(language)"},
		{"<https://example.com/x>", 5, "https://example.com/x"},
		{`"https://example.com/x",`, 3, "https://example.com/x"},
		{"HTTP://Example.com/Up", 2, "HTTP://Example.com/Up"},
		{"http://localhost:3000/api", 0, "http://localhost:3000/api"},
		{"javascript:alert(1) file:///etc/passwd ftp://a.b/c", 2, ""},
		{"https:// alone", 0, ""},
		{"no link here", 4, ""},
		{"中文 https://example.com/路径 ok", 3, "https://example.com/路径"},
	} {
		st := hdtLinkState(200, c.line)
		if got := st.hdtLinkAt(0, c.col).url; got != c.want {
			t.Errorf("%q col %d: %q, want %q", c.line, c.col, got, c.want)
		}
	}
}

func TestHdtLinkSegments(t *testing.T) {
	st := hdtLinkState(200, "see https://example.com/a. ok")
	l := st.hdtLinkAt(0, 8)
	if len(l.segs) != 1 || l.segs[0] != (hdtLinkSeg{0, 4, 25}) {
		t.Fatalf("segments %+v", l.segs)
	}
}

// A URL the terminal wrapped goes on to the next row, which is full too
// when it wraps again.
func TestHdtLinkWrapped(t *testing.T) {
	st := hdtLinkState(40,
		"see https://example.com/a/very/long/path",
		"/that/keeps/going/and/going/0123456789/a",
		"bcdefghij/klmnopqrst/uvwxyz?x=1&y=2 end",
		"next line https://other.example/",
	)
	want := "https://example.com/a/very/long/path/that/keeps/going/and/going/0123456789/abcdefghij/klmnopqrst/uvwxyz?x=1&y=2"
	for _, at := range [][2]int{{0, 10}, {1, 0}, {1, 39}, {2, 5}, {2, 34}} {
		l := st.hdtLinkAt(at[0], at[1])
		if l.url != want {
			t.Errorf("%v: %q, want %q", at, l.url, want)
		}
	}
	l := st.hdtLinkAt(1, 3)
	if len(l.segs) != 3 || l.segs[0] != (hdtLinkSeg{0, 4, 40}) || l.segs[1] != (hdtLinkSeg{1, 0, 40}) || l.segs[2] != (hdtLinkSeg{2, 0, 35}) {
		t.Errorf("segments %+v", l.segs)
	}
	if got := st.hdtLinkAt(2, 36).url; got != "" {
		t.Errorf("after the wrapped URL: %q", got)
	}
	if got := st.hdtLinkAt(3, 12).url; got != "https://other.example/" {
		t.Errorf("next line: %q", got)
	}
	// Rows that are not full are separate lines: no joining.
	st = hdtLinkState(40, "see https://example.com/a", "/not/a/continuation")
	if got := st.hdtLinkAt(0, 10).url; got != "https://example.com/a" {
		t.Errorf("short row: %q", got)
	}
	if got := st.hdtLinkAt(1, 3).url; got != "" {
		t.Errorf("line after a short row: %q", got)
	}
}

// hdtLinkPoint is a point on rune col of row.
func hdtLinkPoint(st *hdtScreenState, row, col int) (float32, float32) {
	rw := st.rows[row]
	return hdtPadX + (rw.xs[col]+rw.xs[col+1])/2, st.top + float32(row)*st.metrics.lh + st.metrics.lh/2
}

func TestHdtLinkClick(t *testing.T) {
	var opened []string
	old := hdtOpenLink
	hdtOpenLink = func(u string) { opened = append(opened, u) }
	defer func() { hdtOpenLink = old }()

	a := New()
	pane := &hdtPane{ID: "p1"}
	fresh := func() *hdtScreenState {
		return hdtLinkState(200, "see https://example.com/a?b=1 and text", "plain line")
	}
	press := func(st *hdtScreenState, row, col, clicks int) {
		x, y := hdtLinkPoint(st, row, col)
		a.hdtScreenInput(st, pane, ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, X: x, Y: y, Clicks: clicks})
	}
	release := func(st *hdtScreenState, row, col int) {
		x, y := hdtLinkPoint(st, row, col)
		a.hdtScreenInput(st, pane, ui.InputEvent{Kind: ui.InputPointerUp, Button: 0, X: x, Y: y})
	}

	// A click on the link opens it.
	st := fresh()
	press(st, 0, 10, 1)
	release(st, 0, 10)
	if len(opened) != 1 || opened[0] != "https://example.com/a?b=1" {
		t.Fatalf("click on link opened %v", opened)
	}

	// A drag from the link selects text and opens nothing.
	opened = nil
	st = fresh()
	press(st, 0, 10, 1)
	x, y := hdtLinkPoint(st, 0, 20)
	a.hdtScreenInput(st, pane, ui.InputEvent{Kind: ui.InputPointerMove, Button: 0, X: x, Y: y})
	release(st, 0, 20)
	if len(opened) != 0 || st.sel.empty() {
		t.Fatalf("drag opened %v, selection %+v", opened, st.sel)
	}

	// A click on text that is no link opens nothing.
	st = fresh()
	press(st, 0, 1, 1)
	release(st, 0, 1)
	press(st, 1, 2, 1)
	release(st, 1, 2)
	if len(opened) != 0 {
		t.Fatalf("click off links opened %v", opened)
	}

	// A double click selects a word, and opens nothing.
	st = fresh()
	press(st, 0, 10, 2)
	release(st, 0, 10)
	if len(opened) != 0 {
		t.Fatalf("double click opened %v", opened)
	}

	// Pressing on the link and letting go elsewhere opens nothing.
	st = fresh()
	press(st, 0, 10, 1)
	release(st, 0, 33)
	if len(opened) != 0 {
		t.Fatalf("release off the link opened %v", opened)
	}
}

func TestHdtLinkHover(t *testing.T) {
	st := hdtLinkState(200, "see https://example.com/a and text")
	x, y := hdtLinkPoint(st, 0, 10)
	st.hdtLinkHover(ui.InputEvent{Kind: ui.InputPointerMove, Button: -1, X: x, Y: y})
	if st.linkHover.url != "https://example.com/a" {
		t.Fatalf("hover on link: %+v", st.linkHover)
	}
	x, y = hdtLinkPoint(st, 0, 1)
	if !st.hdtLinkHover(ui.InputEvent{Kind: ui.InputPointerMove, Button: -1, X: x, Y: y}) || st.linkHover.on() {
		t.Fatalf("hover off link: %+v", st.linkHover)
	}
	// A program that takes the mouse keeps the pointer; Shift selects, so
	// the link shows again.
	x, y = hdtLinkPoint(st, 0, 10)
	st.appMouse = &herdr.TerminalMouse{Tracking: "any", SGR: true}
	st.hdtLinkHover(ui.InputEvent{Kind: ui.InputPointerMove, Button: -1, X: x, Y: y})
	if st.linkHover.on() {
		t.Fatalf("hover while the program takes the mouse: %+v", st.linkHover)
	}
	st.hdtLinkHover(ui.InputEvent{Kind: ui.InputPointerMove, Button: -1, X: x, Y: y, Mods: ui.Shift})
	if !st.linkHover.on() {
		t.Fatal("hover with Shift while the program takes the mouse")
	}
}
