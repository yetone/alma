package app

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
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

type hdtLayoutHost struct {
	mu           sync.Mutex
	cols, rows   int
	seq          int
	asked        [][2]int
	deaf         bool
	opensChat    bool
	cwd          string
	cursorHidden bool
}

func hdtLayoutTUI(cols, rows int) string {
	line := func(s string) string {
		w := herdr.TextWidth(s)
		if w+4 <= cols {
			return s + strings.Repeat(" ", cols-w-4) + "END|"
		}
		return s
	}
	out := make([]string, rows)
	out[0] = "TOP|" + strings.Repeat("-", max(0, cols-8)) + "|END"
	for i := 1; i < rows-3; i++ {
		out[i] = line(fmt.Sprintf("L%02d %dx%d", i, cols, rows))
	}
	out[rows-3] = "╭" + strings.Repeat("─", max(0, cols-2)) + "╮"
	out[rows-2] = line("│ > INPUT")
	out[rows-1] = line(fmt.Sprintf("  STATUS %dx%d", cols, rows))
	return strings.Join(out, "\r\n")
}

func (h *hdtLayoutHost) screen() []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seq++
	b, _ := json.Marshal(map[string]any{
		"type":   "screen",
		"seq":    h.seq,
		"cols":   h.cols,
		"rows":   h.rows,
		"read":   map[string]any{"text": hdtLayoutTUI(h.cols, h.rows)},
		"cursor": map[string]any{"row": h.rows - 2, "col": 10, "visible": !h.cursorHidden},
	})
	return b
}

func hdtLayoutFakeServer(t *testing.T, h *hdtLayoutHost) string {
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
				js(w, map[string]any{"result": map[string]any{"read": map[string]any{"text": hdtLayoutTUI(cols, rows)}}})
			case "pane.layout":
				js(w, map[string]any{"result": map[string]any{"layout": map[string]any{"panes": []any{
					map[string]any{"pane_id": id, "rect": map[string]any{"width": cols, "height": rows}}}}}})
			default:
				js(w, map[string]any{"result": map[string]any{}})
			}
		case strings.HasSuffix(r.URL.Path, "/chat"):
			js(w, map[string]any{"page": map[string]any{"start": 0, "end": 1, "items": []any{map[string]any{
				"id": "a1", "kind": "assistant", "text": "Herdr chat", "images": []any{}, "queued": false,
				"time": time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)}}}})
		default:
			js(w, map[string]any{})
		}
	})
	mux.HandleFunc("/ws/herdr", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		agent := ""
		sess := map[string]any{"agent": "", "kind": "", "value": ""}
		if h.opensChat {
			agent = "claude"
			sess = map[string]any{"agent": "claude", "kind": "id", "value": "sess-1"}
		}
		snap := map[string]any{
			"workspaces": []any{map[string]any{"workspace_id": "ws1", "label": "proj", "cwd": h.cwd}},
			"tabs":       []any{map[string]any{"tab_id": "t1", "workspace_id": "ws1", "number": 1, "label": "Tab 1"}},
			"panes": []any{map[string]any{
				"pane_id":                 "hc:p1",
				"workspace_id":            "ws1",
				"tab_id":                  "t1",
				"cwd":                     h.cwd,
				"agent":                   agent,
				"terminal_title_stripped": "TUI Pane",
				"agent_status":            "idle",
				"agent_session":           sess,
			}},
		}
		for _, m := range []map[string]any{{"type": "herdr", "online": true}, {"type": "snapshot", "snapshot": snap}} {
			b, _ := json.Marshal(m)
			_ = c.Write(r.Context(), websocket.MessageText, b)
		}
		for {
			if _, _, err := c.Read(r.Context()); err != nil {
				return
			}
		}
	})
	mux.HandleFunc("/ws/herdr/chat", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		for {
			if _, _, err := c.Read(r.Context()); err != nil {
				return
			}
		}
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

type hdtLayoutHarness struct {
	a  *App
	h  *hdtLayoutHost
	tt *ui.Tester
	mu sync.Mutex
	q  []func()
}

func newHdtLayoutHarness(t *testing.T, winW int, h *hdtLayoutHost, sbShown bool, sbW float32) *hdtLayoutHarness {
	t.Helper()
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	fake := hdtLayoutFakeServer(t, h)
	env := &hdtLayoutHarness{a: New(), h: h}
	env.a.post = func(fn func()) {
		env.mu.Lock()
		env.q = append(env.q, fn)
		env.mu.Unlock()
	}
	env.a.sidebarShown = sbShown
	env.a.sbInit()
	env.a.sb.width = sbW
	env.a.hdsConnect(fake)
	env.tt = ui.NewTester(env.a.View, winW, 820)
	env.tt.SetScale(2)
	t.Cleanup(env.a.Close)

	env.waitFor(t, "herdr snapshot", func() bool {
		sel := env.a.hdsSelected()
		return sel.Store != nil && sel.State.Live && len(sel.State.Snapshot.Panes) == 1
	})
	return env
}

// step runs only real queued UI updates and advances virtual time (so animations
// and scheduled invalidations execute, without forcing extra artificial frames).
func (e *hdtLayoutHarness) step(dt time.Duration) {
	e.mu.Lock()
	q := e.q
	e.q = nil
	e.mu.Unlock()
	if len(q) > 0 {
		for _, fn := range q {
			fn()
		}
		e.tt.Frame()
	}
	e.tt.Advance(dt)
}

func (e *hdtLayoutHarness) waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		e.step(50 * time.Millisecond)
		if cond() {
			return
		}
		if !e.tt.FramePending() {
			time.Sleep(5 * time.Millisecond)
		}
	}
	r, rOK := e.tt.Find("Terminal input")
	cl, clOK := e.tt.Find("Close")
	e.h.mu.Lock()
	cols, rows, asked := e.h.cols, e.h.rows, append([][2]int(nil), e.h.asked...)
	e.h.mu.Unlock()
	t.Fatalf("timed out waiting for %s (sbShown=%v sbAnim=%v dockOpen=%v dockVis=%v dockAnim=%v owner=%q termOK=%v termR=%+v closeOK=%v closeR=%+v pane=%dx%d asked=%v)",
		what, e.a.sidebarShown, e.a.sbAnimating(), e.a.artS().open, e.a.artS().contentVisible, e.a.artDockAnimating(),
		e.a.artOwner(), rOK, r, clOK, cl, cols, rows, asked)
}

func (e *hdtLayoutHarness) expectedGrid(termW, termH float32) (int, int) {
	face := e.a.n3bFace()
	fontSize := e.a.n3bSize(e.a.hdt())
	cell := hdtCell(face.family)
	viewport := termW - hdtViewInset - z6cbGutterW()
	return hdtGrid(viewport, termH, fontSize, cell, 2, face.lineHeight, e.a.hdt().mode == "fit")
}

// TestHerdrTUISidebarOpenInitialAndToggle verifies that on initial mount with
// the left sidebar already open, and across live sidebar collapse/re-open
// animations, Herdr's terminal sizes to the exact available pane width without
// clipping columns or emitting a SIGWINCH storm during the 320ms slide.
func TestHerdrTUISidebarOpenInitialAndToggle(t *testing.T) {
	oldSettle := herdr.ScreenSizeSettle
	herdr.ScreenSizeSettle = 25 * time.Millisecond
	defer func() { herdr.ScreenSizeSettle = oldSettle }()

	h := &hdtLayoutHost{cols: 200, rows: 120, cursorHidden: true, cwd: "/tmp/proj"}
	env := newHdtLayoutHarness(t, 1280, h, true, 256)
	env.a.hdsOpenPane(herdr.LocalHostID, "hc:p1")
	env.tt.Frame()

	// Wait for initial mount to settle with sidebar ALREADY open (width 256+10 = 266 -> main 1014).
	wantOpenCols, wantOpenRows := 0, 0
	env.waitFor(t, "initial open-sidebar grid", func() bool {
		r, ok := env.tt.Find("Terminal input")
		if !ok || math.Abs(float64(r.W-1014)) > 1 {
			return false
		}
		wantOpenCols, wantOpenRows = env.expectedGrid(r.W, r.H)
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.cols == wantOpenCols && h.rows == wantOpenRows
	})
	st := env.a.hdt().screens[herdr.LocalHostID+"|hc:p1"]
	rOpen, _ := env.tt.Find("Terminal input")
	if math.Abs(float64(rOpen.X-266)) > 0.5 || math.Abs(float64(rOpen.W-1014)) > 0.5 {
		t.Fatalf("open sidebar term rect = %+v, want X=266 W=1014", rOpen)
	}
	if math.Abs(float64(st.viewW-rOpen.W)) > 0.5 {
		t.Fatalf("open sidebar st.viewW = %.1f, want %.1f", st.viewW, rOpen.W)
	}
	if viewport := rOpen.W - hdtViewInset - z6cbGutterW(); st.contentW > viewport+0.5 {
		t.Fatalf("open sidebar contentW %.1f exceeds viewport %.1f", st.contentW, viewport)
	}
	if st.maxY != 0 {
		t.Fatalf("open sidebar maxY = %.1f, want 0", st.maxY)
	}

	// Reset recorded resize requests, then collapse the sidebar with real 320ms animation.
	h.mu.Lock()
	h.asked = nil
	h.mu.Unlock()

	env.a.sidebarShown = false
	env.tt.Frame()
	wantClosedCols, wantClosedRows := 0, 0
	env.waitFor(t, "collapsed-sidebar grid", func() bool {
		r, ok := env.tt.Find("Terminal input")
		if !ok || math.Abs(float64(r.W-1280)) > 1 {
			return false
		}
		wantClosedCols, wantClosedRows = env.expectedGrid(r.W, r.H)
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.cols == wantClosedCols && h.rows == wantClosedRows
	})
	h.mu.Lock()
	closeAsked := append([][2]int(nil), h.asked...)
	h.asked = nil
	h.mu.Unlock()
	if len(closeAsked) != 1 || closeAsked[0] != [2]int{wantClosedCols, wantClosedRows} {
		t.Fatalf("sidebar collapse sent resizes %v, want single settled [%d %d]", closeAsked, wantClosedCols, wantClosedRows)
	}
	if wantClosedCols <= wantOpenCols {
		t.Fatalf("collapsed cols %d should exceed open-sidebar cols %d", wantClosedCols, wantOpenCols)
	}

	// Re-open the sidebar: must defer during animation and send one exact narrowed resize.
	env.a.sidebarShown = true
	env.tt.Frame()
	env.waitFor(t, "reopened-sidebar grid", func() bool {
		r, ok := env.tt.Find("Terminal input")
		if !ok || math.Abs(float64(r.W-1014)) > 1 {
			return false
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.cols == wantOpenCols && h.rows == wantOpenRows
	})
	h.mu.Lock()
	reopenAsked := append([][2]int(nil), h.asked...)
	h.mu.Unlock()
	if len(reopenAsked) != 1 || reopenAsked[0] != [2]int{wantOpenCols, wantOpenRows} {
		t.Fatalf("sidebar reopen sent resizes %v, want single settled [%d %d]", reopenAsked, wantOpenCols, wantOpenRows)
	}
	rReopen, _ := env.tt.Find("Terminal input")
	if math.Abs(float64(st.viewW-rReopen.W)) > 0.5 {
		t.Fatalf("reopened sidebar st.viewW = %.1f, want %.1f", st.viewW, rReopen.W)
	}
	if viewport := rReopen.W - hdtViewInset - z6cbGutterW(); st.contentW > viewport+0.5 {
		t.Fatalf("reopened sidebar contentW %.1f exceeds viewport %.1f", st.contentW, viewport)
	}
}

// TestHerdrTUIInstantSidebarWindowAndDragResize verifies that non-animated
// layout changes (ReduceMotion sidebar toggle, sidebar drag resize, window
// resize, and pane remount) never leave stale bounds or clipped right columns.
func TestHerdrTUIInstantSidebarWindowAndDragResize(t *testing.T) {
	oldSettle := herdr.ScreenSizeSettle
	herdr.ScreenSizeSettle = 15 * time.Millisecond
	defer func() { herdr.ScreenSizeSettle = oldSettle }()

	h := &hdtLayoutHost{cols: 200, rows: 120, cursorHidden: true, cwd: "/tmp/proj"}
	env := newHdtLayoutHarness(t, 1280, h, false, 256)
	env.tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	env.a.hdsOpenPane(herdr.LocalHostID, "hc:p1")
	env.tt.Frame()

	env.waitFor(t, "initial closed-sidebar grid", func() bool {
		r, ok := env.tt.Find("Terminal input")
		if !ok || r.W < 1279 {
			return false
		}
		c, rw := env.expectedGrid(r.W, r.H)
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.cols == c && h.rows == rw
	})

	// 1. ReduceMotion 1-frame sidebar open (1280 -> 1014).
	env.a.sidebarShown = true
	env.tt.Frame()
	env.waitFor(t, "ReduceMotion sidebar open", func() bool {
		r, ok := env.tt.Find("Terminal input")
		if !ok || math.Abs(float64(r.W-1014)) > 1 {
			return false
		}
		c, rw := env.expectedGrid(r.W, r.H)
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.cols == c && h.rows == rw
	})

	// 2. Sidebar drag resize wider (256 -> 420 -> main width 850).
	env.a.sb.resizing = true
	env.a.sb.width = 420
	env.tt.Frame()
	env.a.sb.resizing = false
	env.tt.Frame()
	env.waitFor(t, "sidebar drag resize", func() bool {
		r, ok := env.tt.Find("Terminal input")
		if !ok || math.Abs(float64(r.W-850)) > 1 {
			return false
		}
		c, rw := env.expectedGrid(r.W, r.H)
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.cols == c && h.rows == rw
	})

	// 3. Window narrow resize with sidebar open (1280 -> 960 -> main width 530).
	env.tt.SetSize(960, 820)
	env.waitFor(t, "window resize with sidebar open", func() bool {
		r, ok := env.tt.Find("Terminal input")
		if !ok || math.Abs(float64(r.W-530)) > 1 {
			return false
		}
		c, rw := env.expectedGrid(r.W, r.H)
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.cols == c && h.rows == rw
	})
	st := env.a.hdt().screens[herdr.LocalHostID+"|hc:p1"]
	rNow, _ := env.tt.Find("Terminal input")
	if math.Abs(float64(st.viewW-rNow.W)) > 0.5 {
		t.Fatalf("after window resize st.viewW = %.1f, want %.1f", st.viewW, rNow.W)
	}
	if viewport := rNow.W - hdtViewInset - z6cbGutterW(); st.contentW > viewport+0.5 {
		t.Fatalf("after window resize contentW %.1f exceeds viewport %.1f", st.contentW, viewport)
	}

	// 4. Remount cached screen after pane drifted externally to 200x120.
	env.a.navigate("/")
	env.tt.Frame()
	h.mu.Lock()
	h.cols, h.rows = 200, 120
	h.asked = nil
	h.mu.Unlock()
	env.a.hdsOpenPane(herdr.LocalHostID, "hc:p1")
	env.tt.Frame()
	env.waitFor(t, "remounted screen reclaims size", func() bool {
		r, ok := env.tt.Find("Terminal input")
		if !ok || math.Abs(float64(r.W-530)) > 1 {
			return false
		}
		c, rw := env.expectedGrid(r.W, r.H)
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.cols == c && h.rows == rw
	})
}

// TestHerdrDockNarrowAndFilledWithSidebar verifies that:
//   - Opening the Herdr right dock in a narrow window collapses the left
//     sidebar via sbCramped (just as Alma chat does).
//   - Manually keeping the left sidebar open in a cramped window still clamps
//     the dock within the window instead of clipping the terminal off-screen.
//   - Filled dock mode (bpFocusActive) updates terminal columns cleanly when
//     the left sidebar toggles and reserves space for an open Lead panel.
func TestHerdrDockNarrowAndFilledWithSidebar(t *testing.T) {
	oldSettle := herdr.ScreenSizeSettle
	herdr.ScreenSizeSettle = 15 * time.Millisecond
	defer func() { herdr.ScreenSizeSettle = oldSettle }()

	t.Run("narrow-herdr-dock-collapses-sidebar", func(t *testing.T) {
		h := &hdtLayoutHost{cols: 200, rows: 120, opensChat: true, cursorHidden: true, cwd: "/tmp/proj"}
		env := newHdtLayoutHarness(t, 820, h, true, 256)
		env.a.hdsOpenPane(herdr.LocalHostID, "hc:p1")
		env.a.artSetTab(artTabTerminal)
		env.a.artSetOpen(true)
		env.a.artS().term.active = artTermAgentID
		env.tt.Frame()
		env.waitFor(t, "sidebar auto-collapsed and dock settled", func() bool {
			r, ok := env.tt.Find("Terminal input")
			cl, clOK := env.tt.Find("Close")
			return !env.a.sidebarShown && ok && clOK && !env.a.sbAnimating() && !env.a.artDockAnimating() &&
				r.X+r.W <= 820.5 && cl.X+cl.W <= 820.5
		})
	})

	t.Run("forced-sidebar-in-cramped-window-never-clips-dock", func(t *testing.T) {
		h := &hdtLayoutHost{cols: 200, rows: 120, opensChat: true, cursorHidden: true, cwd: "/tmp/proj"}
		env := newHdtLayoutHarness(t, 650, h, true, 380)
		env.a.hdsOpenPane(herdr.LocalHostID, "hc:p1")
		env.a.artSetTab(artTabTerminal)
		env.a.artSetOpen(true)
		env.a.artS().term.active = artTermAgentID
		env.tt.Frame()
		// Let auto-collapse happen first, then force the sidebar back open manually.
		env.waitFor(t, "initial cramped settle", func() bool { return !env.a.sidebarShown })
		env.a.sidebarShown = true
		env.tt.Frame()
		env.waitFor(t, "forced sidebar dock stays within 650px", func() bool {
			r, ok := env.tt.Find("Terminal input")
			if !ok || env.a.sbAnimating() || env.a.artDockAnimating() {
				return false
			}
			c, rw := env.expectedGrid(r.W, r.H)
			h.mu.Lock()
			defer h.mu.Unlock()
			return r.X+r.W <= 650.5 && h.cols == c && h.rows == rw
		})
	})

	t.Run("filled-dock-sidebar-toggle-and-lead-panel", func(t *testing.T) {
		h := &hdtLayoutHost{cols: 200, rows: 120, opensChat: true, cursorHidden: true, cwd: "/tmp/proj"}
		env := newHdtLayoutHarness(t, 1280, h, true, 256)
		env.a.hdsOpenPane(herdr.LocalHostID, "hc:p1")
		env.a.artSetTab(artTabTerminal)
		env.a.artSetOpen(true)
		env.a.artS().term.active = artTermAgentID
		env.a.artSetFill(true)
		env.tt.Frame()

		env.waitFor(t, "filled dock with sidebar open", func() bool {
			r, ok := env.tt.Find("Terminal input")
			if !ok || math.Abs(float64(r.W-1013)) > 1 {
				return false
			}
			c, rw := env.expectedGrid(r.W, r.H)
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.cols == c && h.rows == rw
		})

		// Lead panel target width must be subtracted from bpFocusDockWidth.
		env.a.leadHub().panelTargetW = leadPanelW
		if got, ok := env.a.bpFocusDockWidth(1280); !ok || math.Abs(float64(got-float32(1280-266-leadPanelW))) > 0.5 {
			t.Fatalf("bpFocusDockWidth with lead panel = %v (ok=%v), want %.1f", got, ok, float32(1280-266-leadPanelW))
		}
		env.a.leadHub().panelTargetW = 0

		// Collapse sidebar -> filled dock grows to 1280 (content 1279).
		env.a.sidebarShown = false
		env.tt.Frame()
		env.waitFor(t, "filled dock with sidebar closed", func() bool {
			r, ok := env.tt.Find("Terminal input")
			if !ok || math.Abs(float64(r.W-1279)) > 1 {
				return false
			}
			c, rw := env.expectedGrid(r.W, r.H)
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.cols == c && h.rows == rw
		})
	})
}

// TestHdtGridColsMatchesHdtGrid verifies that hdtGridCols and hdtGrid agree at
// floating-point boundary widths within hdtGridSlack so hdtScreen never
// disagrees with the grid it requested from the host by one column.
func TestHdtGridColsMatchesHdtGrid(t *testing.T) {
	const (
		fontSize = 13
		cell     = 0.6
	)
	// Just below 125 columns, inside hdtGridSlack (1e-3).
	viewport := float32(125-0.0005) * fontSize * cell
	cols, rows := hdtGrid(viewport, 700, fontSize, cell, 2, ga1LineHeight, false)
	if cols != 125 || rows <= 0 {
		t.Fatalf("hdtGrid = %dx%d, want 125x(>0)", cols, rows)
	}
	if wc := hdtGridCols(viewport, fontSize, cell); wc != cols {
		t.Fatalf("hdtGridCols = %d, hdtGrid cols = %d", wc, cols)
	}
}

// TestArtTermGridResyncsOnResize verifies that the dock shell terminal grid
// re-syncs its VT dimensions after a window resize without needing extra
// unrelated frames.
func TestArtTermGridResyncsOnResize(t *testing.T) {
	a := New()
	s := a.artS()
	s.open = true
	ss := &artTermSession{id: "s1", name: "zsh", vt: newVT(80, 24)}
	s.term.sessions = []*artTermSession{ss}
	s.term.active = "s1"

	view := func(c *ui.Context) {
		p := a.palette(c)
		ui.Column(c).Fill().Children(func() {
			a.artTermGrid(c.Key("grid-s1"), p, s, ss)
		})
	}
	tt := ui.NewTester(view, 900, 600)
	tt.Frame()
	if ss.fitCols <= 0 || ss.fitRows <= 0 {
		t.Fatalf("initial artTermGrid did not fit: %dx%d", ss.fitCols, ss.fitRows)
	}
	wideCols := ss.fitCols

	tt.SetSize(500, 600)
	if ss.fitCols >= wideCols {
		t.Fatalf("after resize 900->500 artTermGrid fitCols = %d, still >= %d", ss.fitCols, wideCols)
	}
	m := &s.term.metrics
	wantCols := max(int((500-artTermScrollbarW)/m.cw), 2)
	if ss.fitCols != wantCols {
		t.Fatalf("after resize 900->500 artTermGrid fitCols = %d, want %d", ss.fitCols, wantCols)
	}
}
