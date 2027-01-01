//go:build e2e

package app

// ga1: origin 72b45f7d on the herdr screen and file links — a picker that
// opens on a pane taller than the view shows from its top and the view
// follows the selection the arrow keys move (cfaa0def); a painted screen at
// a fractional scale has no stripes between rows (36779397); a link to a
// file under a hidden folder opens while the explorer hides them
// (c9091daf).

import (
	"encoding/json"
	"fmt"
	"image/color"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// ga1Picker is a Codex /resume picker 40 rows tall with session sel chosen
// (ScreenView.test.tsx's picker).
func ga1Picker(sel int) string {
	rows := []string{" Resume a previous session"}
	for i := 0; i < 30; i++ {
		mark := " "
		if i == sel {
			mark = "›"
		}
		rows = append(rows, fmt.Sprintf("%s session %d", mark, i))
	}
	for i := 0; i < 7; i++ {
		rows = append(rows, "")
	}
	rows = append(rows, fmt.Sprintf(" %d / 30 · 100%%", sel+1), " enter resume   esc start new")
	return strings.Join(rows, "\n")
}

// ga1Host is a fake herdr host whose screen moves on with each input.
type ga1Host struct {
	mu     sync.Mutex
	frames []string // the screen after the nth input
	inputs int
}

func (h *ga1Host) screen() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.frames[min(h.inputs, len(h.frames)-1)]
}

func ga1FakeHost(t *testing.T, h *ga1Host, rows int) *httptest.Server {
	js := func(w http.ResponseWriter, v any) {
		w.Header().Set("content-type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux := http.NewServeMux()
	// No /ws/herdr/screen: the screen is read by polling, woken by input.
	mux.HandleFunc("/api/herdr/rpc", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch body.Method {
		case "pane.layout":
			js(w, map[string]any{"result": map[string]any{"layout": map[string]any{"panes": []any{map[string]any{"pane_id": "p1", "rect": map[string]any{"width": 60, "height": rows}}}}}})
		case "pane.read":
			js(w, map[string]any{"result": map[string]any{"read": map[string]any{"text": h.screen()}}})
		case "pane.send_text", "pane.send_keys":
			h.mu.Lock()
			h.inputs++
			h.mu.Unlock()
			js(w, map[string]any{"result": map[string]any{}})
		default:
			js(w, map[string]any{"result": map[string]any{}})
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func ga1ScreenSetup(t *testing.T, h *ga1Host, rows, w, ht int) (*App, *pump, *ui.Tester, *hdtPane) {
	srv := ga1FakeHost(t, h, rows)
	sb := 0
	pane := &hdtPane{HostID: herdr.LocalHostID, HostName: "This Mac", ID: "p1", AgentStatus: "idle", Agent: "codex", Scrollback: &sb,
		Backend: &herdr.Backend{HostID: herdr.LocalHostID, Base: srv.URL}}
	a, p, tt := hdtE2E(t, w, ht, func(a *App, c *ui.Context, pal *theme.Palette) {
		ui.Column(c).Grow(1).FillHeight().Children(func() { a.hdtScreen(c, pal, pane) })
	})
	a.post = func(fn func()) { p.post(func() { fn(); tt.Frame() }) }
	return a, p, tt, pane
}

func TestE2EGa1ScreenFollow(t *testing.T) {
	h := &ga1Host{frames: []string{"$ "}}
	for i := 0; i <= 15; i++ {
		h.frames = append(h.frames, ga1Picker(i))
	}
	a, p, tt, pane := ga1ScreenSetup(t, h, 40, 900, 300)
	st := func() *hdtScreenState { return a.hdt().screens[pane.HostID+"|"+pane.ID] }
	p.until(t, "the prompt", 10*time.Second, tt, func() bool { return st() != nil && len(st().rows) == 1 })
	s := st()
	tt.ClickAt(100, 100)
	hdtSettle(p, tt, 300*time.Millisecond)
	if !s.focused {
		t.Fatal("a click did not focus the terminal")
	}
	// Enter opens the picker: shown from its top, not only its key hints.
	tt.Key(0, ui.KeyEnter)
	p.until(t, "the picker", 10*time.Second, tt, func() bool { return len(s.rows) == 40 })
	hdtSettle(p, tt, 200*time.Millisecond)
	if s.maxY <= 0 {
		t.Fatalf("the picker fits the view (content %v, view %v)", s.contentH, s.viewH)
	}
	if s.scrollY != 0 || s.pinned {
		t.Fatalf("picker opened at %v of %v (pinned %v), want its top", s.scrollY, s.maxY, s.pinned)
	}
	shot(t, tt, "ga1-picker-open")
	// The arrow keys move the selection; the view follows it.
	for i := 1; i <= 15; i++ {
		tt.Key(0, ui.KeyDown)
		want := fmt.Sprintf("› session %d", i)
		p.until(t, want, 10*time.Second, tt, func() bool {
			return len(s.rows) > i+1 && strings.HasPrefix(string(s.rows[i+1].text), "›")
		})
		hdtSettle(p, tt, 60*time.Millisecond)
	}
	lh := s.metrics.lh
	top := s.top + 16*lh // row 16 holds the selection (row 0 is the title)
	if top < s.scrollY || top+lh > s.scrollY+s.viewH {
		t.Fatalf("selection at %v..%v, view %v..%v", top, top+lh, s.scrollY, s.scrollY+s.viewH)
	}
	shot(t, tt, "ga1-picker-followed")
	// Later polls of the same screen leave the view where it is.
	y := s.scrollY
	hdtSettle(p, tt, 2500*time.Millisecond)
	if s.scrollY != y {
		t.Fatalf("an unanswered redraw moved the view %v → %v", y, s.scrollY)
	}
}

func TestE2EGa1PaintedRows(t *testing.T) {
	painted := strings.Repeat("\x1b[44m"+strings.Repeat(" ", 30)+"\x1b[0m\n", 6) + "plain"
	h := &ga1Host{frames: []string{painted}}
	a, p, tt, pane := ga1ScreenSetup(t, h, 7, 700, 300)
	for _, scale := range []float32{1.25, 1.5, 1.75} {
		tt.SetScale(scale)
		st := func() *hdtScreenState { return a.hdt().screens[pane.HostID+"|"+pane.ID] }
		p.until(t, "the painted screen", 10*time.Second, tt, func() bool { return st() != nil && len(st().rows) == 7 })
		hdtSettle(p, tt, 300*time.Millisecond)
		s := st()
		m := s.metrics
		if want := ga1RowPitch(m.size, scale, ga1LineHeight); m.lh != want {
			t.Fatalf("%vx: pitch %v, want %v", scale, m.lh, want)
		}
		img := tt.Image()
		// Down the middle of the painted run: one color, no seams between rows.
		x := int((hdtPadX + 10*hdtCell(a.n3bFace().family)*m.size) * scale)
		y0 := int((s.top - s.scrollY + 0.5*m.lh) * scale)
		y1 := int((s.top - s.scrollY + 5.5*m.lh) * scale)
		want := img.RGBAAt(x, y0)
		for y := y0; y <= y1; y++ {
			if c := img.RGBAAt(x, y); !ga1Same(c, want) {
				t.Fatalf("%vx: a seam at device row %d: %v, the run is %v", scale, y, c, want)
			}
		}
		shot(t, tt, fmt.Sprintf("ga1-painted-%v", scale))
	}
}

func ga1Same(a, b color.RGBA) bool {
	d := func(x, y uint8) int { return max(int(x)-int(y), int(y)-int(x)) }
	return d(a.R, b.R) <= 2 && d(a.G, b.G) <= 2 && d(a.B, b.B) <= 2
}

func TestE2EGa1HiddenFileLink(t *testing.T) {
	e := artE2ESetup(t, false)
	a := e.a
	s := a.artS()
	e.wait(t, "workspace bound", func() bool { return a.artReady() && s.files.loaded })
	if s.wsHidden {
		t.Fatal("the explorer shows hidden files already")
	}
	dir := filepath.Join(e.ws, ".scratch", "run")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "report.md"), []byte("# Report\n\nDone.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.idle(500 * time.Millisecond)
	a.tsOpenFileRef(".scratch/run/report.md")
	e.wait(t, "the hidden file open", func() bool {
		return s.open && s.files.view.path == ".scratch/run/report.md" && s.files.view.content != nil
	})
	if artFindNode(s.files.tree, ".scratch") != nil {
		t.Error("the explorer's tree took the hidden folders")
	}
	if e.tt.HasText(".scratch/run/report.md is not in this workspace") {
		t.Error("the not-found toast showed")
	}
	// A tree from the watcher (hidden folders left out) doesn't call it gone.
	a.artLoadTree(s)
	e.idle(1500 * time.Millisecond)
	if s.files.view.missing {
		t.Fatal("the opened hidden file shows as missing")
	}
	shot(t, e.tt, "ga1-hidden-link")
	// With hidden files shown, the fresh tree replaces the explorer's.
	if err := os.WriteFile(filepath.Join(dir, "next.md"), []byte("next\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.wsHidden = true
	a.tsOpenFileRef(".scratch/run/next.md")
	e.wait(t, "next.md open", func() bool { return s.files.view.path == ".scratch/run/next.md" })
	if artFindNode(s.files.tree, ".scratch/run/next.md") == nil {
		t.Error("with hidden files shown, the fresh tree did not replace the explorer's")
	}
}
