//go:build e2e

package app

// A full-screen TUI in a herdr terminal view, at Retina scale: the pane
// takes the view's grid, so the TUI's last row (Claude Code's status line,
// under its input box) is on screen. herdr-core starts a terminal no one
// has sized at 200×120; the view only ever watched it, so the input box and
// the status line sat below the view.

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// hdtGridHost is a herdr host whose p3 runs a full-screen TUI that redraws
// at whatever grid its pane has.
type hdtGridHost struct {
	mu         sync.Mutex
	cols, rows int
	seq        int
	asked      [][2]int
	deaf       bool // the host before the fix: sizes are not taken
}

func hdtGridTUI(cols, rows int) string {
	line := func(s string) string {
		if n := len([]rune(s)); n < cols {
			return s + strings.Repeat(" ", cols-n)
		}
		return string([]rune(s)[:cols])
	}
	out := make([]string, rows)
	out[0] = line("TUI-TOP Claude Code v2")
	for i := 1; i < rows-3; i++ {
		out[i] = line("")
	}
	out[1] = line(fmt.Sprintf(" grid %dx%d", cols, rows))
	out[rows-3] = "╭" + strings.Repeat("─", cols-2) + "╮"
	out[rows-2] = line("│ > INPUT-BOX")
	out[rows-1] = line(fmt.Sprintf("  STATUS-LINE %dx%d", cols, rows))
	return strings.Join(out, "\r\n")
}

func (h *hdtGridHost) screen() []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seq++
	b, _ := json.Marshal(map[string]any{"type": "screen", "seq": h.seq, "cols": h.cols, "rows": h.rows,
		"read":   map[string]any{"text": hdtGridTUI(h.cols, h.rows)},
		"cursor": map[string]any{"row": h.rows - 2, "col": 14, "visible": true}})
	return b
}

func hdtGridFake(t *testing.T, h *hdtGridHost) string {
	t.Helper()
	js := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/herdr/", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/info"):
			js(w, map[string]any{"online": true})
		case strings.HasSuffix(r.URL.Path, "/mutes"):
			js(w, map[string]any{"workspaces": []any{}, "tabs": []any{}})
		case strings.HasSuffix(r.URL.Path, "/commands"):
			js(w, map[string]any{"commands": []any{}})
		case strings.HasSuffix(r.URL.Path, "/rpc"):
			var body struct {
				Method string         `json:"method"`
				Params map[string]any `json:"params"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			id, _ := body.Params["pane_id"].(string)
			h.mu.Lock()
			cols, rows := h.cols, h.rows
			h.mu.Unlock()
			switch body.Method {
			case "pane.read":
				js(w, map[string]any{"result": map[string]any{"read": map[string]any{"text": hdtGridTUI(cols, rows)}}})
			case "pane.layout":
				js(w, map[string]any{"result": map[string]any{"layout": map[string]any{"panes": []any{
					map[string]any{"pane_id": id, "rect": map[string]any{"width": cols, "height": rows}}}}}})
			default:
				js(w, map[string]any{"result": map[string]any{}})
			}
		case strings.HasSuffix(r.URL.Path, "/chat"):
			js(w, map[string]any{"page": map[string]any{"start": 0, "end": 1, "items": []any{map[string]any{
				"id": "a1", "kind": "assistant", "text": "Chat of p3.", "images": []any{}, "queued": false,
				"time": time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)}}}})
		default:
			js(w, map[string]any{})
		}
	})
	idle := func(c *websocket.Conn, r *http.Request) {
		for {
			if _, _, err := c.Read(r.Context()); err != nil {
				return
			}
		}
	}
	mux.HandleFunc("/ws/herdr", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		s := hdsFixture("done")
		for _, p := range s["panes"].([]any) {
			p.(map[string]any)["agent_session"].(map[string]any)["kind"] = "id"
		}
		for _, m := range []map[string]any{{"type": "herdr", "online": true}, {"type": "snapshot", "snapshot": s}} {
			b, _ := json.Marshal(m)
			_ = c.Write(r.Context(), websocket.MessageText, b)
		}
		idle(c, r)
	})
	mux.HandleFunc("/ws/herdr/chat", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		idle(c, r)
	})
	mux.HandleFunc("/ws/herdr/screen", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		_ = c.Write(r.Context(), websocket.MessageText, h.screen())
		for {
			_, b, err := c.Read(r.Context())
			if err != nil {
				return
			}
			var m struct {
				Type       string
				Cols, Rows int
			}
			if json.Unmarshal(b, &m) != nil || m.Type != "size" {
				continue
			}
			h.mu.Lock()
			h.asked = append(h.asked, [2]int{m.Cols, m.Rows})
			if !h.deaf {
				h.cols, h.rows = m.Cols, m.Rows
			}
			h.mu.Unlock()
			// The TUI's SIGWINCH redraw.
			_ = c.Write(context.Background(), websocket.MessageText, h.screen())
		}
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return "http://" + ln.Addr().String()
}

func TestE2EHdtGridFitsTheView(t *testing.T) {
	for _, mode := range []string{"fit", "reflow"} {
		t.Run(mode, func(t *testing.T) { hdtGridRun(t, mode, false) })
	}
	// What the view showed before: the pane kept herdr-core's 200×120.
	t.Run("host at 200x120", func(t *testing.T) { hdtGridRun(t, "fit", true) })
	// The old herdr: its own window sizes the pane, here shorter than the
	// view. The rows sit at the bottom, the status line where the view
	// ends, not 25 rows of blank under it.
	t.Run("host at 113x20", func(t *testing.T) { hdtGridRunAt(t, "fit", 113, 20) })
}

func hdtGridRun(t *testing.T, mode string, deaf bool) {
	hdtGridRunAt(t, mode, map[bool]int{true: 200, false: 200}[deaf], map[bool]int{true: 120, false: 120}[deaf], deaf)
}

func hdtGridRunAt(t *testing.T, mode string, cols0, rows0 int, deafs ...bool) {
	deaf := len(deafs) == 0 || deafs[0]
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	h := &hdtGridHost{cols: cols0, rows: rows0, deaf: deaf}
	fake := hdtGridFake(t, h)
	p := &pump{ch: make(chan func(), 4096)}
	a := New()
	a.post = p.post
	view := func(c *ui.Context) {
		pl := a.palette(c)
		a.w3Begin(pl, nil)
		cgDocRoot(ui.Box(c).Fill().Background(pl.Background)).Children(func() {
			a.hdE2EPage(c, pl, "hdtg-main")
			a.hdsSidebar(c, pl, 1)
		})
	}
	a.sbInit()
	a.hdsConnect(fake)
	const winW, winH = 1280, 820
	tt := ui.NewTester(view, winW, winH)
	tt.SetScale(2)
	t.Cleanup(a.Close)
	e := &artE2E{a: a, tt: tt, p: p}
	e.wait(t, "herdr live", func() bool {
		sel := a.hdsSelected()
		return sel.Store != nil && sel.State.Live && len(sel.State.Snapshot.Panes) == 5
	})
	a.hdt().mode = mode
	a.hdsOpenPane(herdr.LocalHostID, "p3")
	e.wait(t, "p3's chat", func() bool { return tt.HasText("Chat of p3.") })
	a.update(func() {
		s := a.hdcSt()
		s.panes[s.key].mode = "screen"
	})
	e.idle(time.Second)
	e.wait(t, "p3's terminal", func() bool {
		st := a.hdt().screens[herdr.LocalHostID+"|p3"]
		return st != nil && st.focused
	})
	// The size goes after a settle; the TUI redraws at it.
	e.idle(time.Second)
	if !deaf {
		e.wait(t, "the TUI at the view's grid", func() bool {
			h.mu.Lock()
			cols, rows := h.cols, h.rows
			h.mu.Unlock()
			st := a.hdt().screens[herdr.LocalHostID+"|p3"]
			return cols != 200 && hdtGridRow(st, fmt.Sprintf("STATUS-LINE %dx%d", cols, rows)) >= 0
		})
	}
	e.idle(500 * time.Millisecond)
	shot(t, tt, "hdtg-"+strings.NewReplacer("/", "-", " ", "-").Replace(t.Name()))

	st := a.hdt().screens[herdr.LocalHostID+"|p3"]
	h.mu.Lock()
	cols, rows, asked := h.cols, h.rows, append([][2]int(nil), h.asked...)
	h.mu.Unlock()
	lh := st.metrics.lh
	// Where row i is in the view, top and bottom.
	at := func(i int) (float32, float32) {
		y := st.top + float32(i)*lh - st.scrollY
		return y, y + lh
	}
	top, status := hdtGridRow(st, "TUI-TOP"), hdtGridRow(st, fmt.Sprintf("STATUS-LINE %dx%d", cols, rows))
	st0, st1 := at(status)
	viewport := st.viewW - hdtViewInset - z6cbGutterW()
	widest := float32(0)
	for _, r := range st.rows {
		widest = max(widest, r.w)
	}
	t.Logf("%s: asked %v; pane %dx%d; %d rows drawn at %.1fpt, lh %.2f; view %.0fx%.0f (viewport %.0f) content %.2f maxY %.2f scrollY %.2f; first row %d, status row %d at %.1f..%.1f; widest row %.1f",
		mode, asked, cols, rows, len(st.rows), st.metrics.size, lh, st.viewW, st.viewH, viewport, st.contentH, st.maxY, st.scrollY, top, status, st0, st1, widest)
	if len(asked) == 0 {
		t.Fatalf("the view never sent its grid")
	}
	if deaf && rows0 < 120 {
		if st.maxY != 0 || st.scrollY != 0 {
			t.Errorf("%d rows scroll: maxY %.2f scrollY %.2f", rows, st.maxY, st.scrollY)
		}
		if want := st.viewH - hdtPadBottom; st1 < want-0.5 || st1 > want+0.5 {
			t.Errorf("the status line ends at %.1f, want the view's bottom %.1f", st1, want)
		}
		if t0, _ := at(top); t0 <= hdtPadTop {
			t.Errorf("the first row is at %.1f, the top: the room is under the rows", t0)
		}
		// A click lands on the row drawn there.
		if pos := st.pos(hdtPadX+2, (st0+st1)/2); pos[0] != status {
			t.Errorf("a click on the status line is row %d, want %d", pos[0], status)
		}
		return
	}
	if deaf {
		// The bug: 120 rows do not fit, so the status line is below the view.
		if st.maxY <= 0 {
			t.Errorf("200x120 fit the view; the case shows nothing")
		}
		return
	}
	if want := fmt.Sprint(hdtGrid(viewport, st.viewH, st.metrics.size, 0.6, 2, ga1LineHeight, mode == "fit")); fmt.Sprint(cols, rows) != want && mode == "fit" {
		t.Logf("grid %dx%d, hdtGrid now says %s", cols, rows, want)
	}
	if len(st.rows) != rows {
		t.Errorf("%d rows drawn, the pane has %d", len(st.rows), rows)
	}
	if st.maxY != 0 || st.scrollY != 0 {
		t.Errorf("the pane's %d rows overflow the view: maxY %.2f scrollY %.2f", rows, st.maxY, st.scrollY)
	}
	if top != 0 {
		t.Errorf("the TUI's first row is row %d, want 0", top)
	}
	if status != rows-1 || st0 < 0 || st1 > st.viewH {
		t.Errorf("the status line (row %d of %d) is at %.1f..%.1f, out of the view's 0..%.1f", status, rows, st0, st1, st.viewH)
	}
	if widest > viewport+0.5 {
		t.Errorf("the widest row is %.1f wide, the viewport %.1f", widest, viewport)
	}
}

// hdtGridRow is the index of the first screen row holding s, or -1.
func hdtGridRow(st *hdtScreenState, s string) int {
	if st == nil {
		return -1
	}
	for i, r := range st.rows {
		if strings.Contains(string(r.text), s) {
			return i
		}
	}
	return -1
}
