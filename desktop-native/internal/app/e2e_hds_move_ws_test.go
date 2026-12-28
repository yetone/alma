//go:build e2e

package app

// A chat moved to another workspace from the sidebar: dragged onto its card
// or chip, or picked in the row's menu.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

type moveE2E struct {
	*artE2E
	mu    sync.Mutex
	moves []map[string]any
	fail  bool
	old   bool // the host's Alma can't move tabs
	at    map[string]string
	conns []*websocket.Conn
	route string // the chat on screen, which a move leaves there
}

// snapshot is hdsFixture as Herdr Core's, the tabs where they were moved.
func (e *moveE2E) snapshot() map[string]any {
	b, _ := json.Marshal(hdsFixture("done"))
	var s map[string]any
	_ = json.Unmarshal(b, &s)
	for _, k := range []string{"workspaces", "tabs", "panes"} {
		for _, v := range s[k].([]any) {
			m := v.(map[string]any)
			for _, id := range []string{"workspace_id", "tab_id", "pane_id"} {
				if x, ok := m[id].(string); ok {
					m[id] = "hc:" + x
				}
			}
			if ws := e.at[jsStr(m["tab_id"])]; ws != "" {
				m["workspace_id"] = ws
			}
		}
	}
	return s
}

func jsStr(v any) string { s, _ := v.(string); return s }

func moveSetup(t *testing.T, style string, dark, old bool) *moveE2E {
	t.Helper()
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	e := &moveE2E{at: map[string]string{}, old: old}
	js := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	send := func(c *websocket.Conn, v any) {
		b, _ := json.Marshal(v)
		_ = c.Write(context.Background(), websocket.MessageText, b)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/herdr/", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/info"):
			js(w, map[string]any{"online": true, "moves_tabs": !e.old})
		case strings.HasSuffix(r.URL.Path, "/mutes"):
			js(w, map[string]any{"workspaces": []any{}, "tabs": []any{}})
		case strings.HasSuffix(r.URL.Path, "/rpc"):
			var body struct {
				Method string         `json:"method"`
				Params map[string]any `json:"params"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Method != "tab.move" {
				js(w, map[string]any{"result": map[string]any{}})
				return
			}
			e.mu.Lock()
			defer e.mu.Unlock()
			e.moves = append(e.moves, body.Params)
			if e.fail {
				js(w, map[string]any{"error": map[string]any{"code": "x", "message": "hc is gone"}})
				return
			}
			e.at[jsStr(body.Params["tab_id"])] = jsStr(body.Params["workspace_id"])
			js(w, map[string]any{"result": map[string]any{"ok": true}})
			for _, c := range e.conns {
				send(c, map[string]any{"type": "snapshot", "snapshot": e.snapshot()})
			}
		case strings.HasSuffix(r.URL.Path, "/chat"):
			id := r.URL.Query().Get("pane")
			js(w, map[string]any{"page": map[string]any{"start": 0, "end": 1, "items": []any{map[string]any{
				"id": "m1", "type": "assistant", "text": "Chat of " + id + "."}}}})
		default:
			w.WriteHeader(http.StatusNotFound)
			js(w, map[string]any{"error": map[string]any{"message": "no route"}})
		}
	})
	mux.HandleFunc("/ws/herdr", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		e.mu.Lock()
		e.conns = append(e.conns, c)
		send(c, map[string]any{"type": "status", "online": true, "host": "This Mac"})
		send(c, map[string]any{"type": "snapshot", "snapshot": e.snapshot()})
		e.mu.Unlock()
		for {
			if _, _, err := c.Read(r.Context()); err != nil {
				return
			}
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	p := &pump{ch: make(chan func(), 4096)}
	a := New()
	a.post = p.post
	a.sbInit()
	a.hds.wsStyle = style
	a.hdsConnect(srv.URL)
	tt := ui.NewTester(func(c *ui.Context) {
		pl := a.palette(c)
		a.w3Begin(pl, nil)
		cgDocRoot(ui.Box(c).Fill().Background(pl.Background)).Children(func() {
			a.hdE2EPage(c, pl, "move-main")
			a.hdsSidebar(c, pl, 1)
			a.sbChrome(c, pl)
			a.toastCards(c, pl)
			a.hdsSplitGhost(c)
		})
	}, 1280, 820)
	tt.SetScale(2)
	tt.SetDark(dark)
	t.Cleanup(a.Close)
	e.artE2E = &artE2E{a: a, tt: tt, p: p}
	e.wait(t, "herdr live", func() bool {
		sel := a.hdsSelected()
		return sel.Store != nil && sel.State.Live && len(sel.State.Snapshot.Panes) == 5
	})
	a.hdcSplitSet(nil)
	a.hdsOpenPane(herdr.LocalHostID, "hc:p3")
	e.idle(500 * time.Millisecond)
	e.route = a.cvRoute()
	return e
}

// in is the workspace the app shows tab in.
func (e *moveE2E) in(tab string) string {
	for _, t := range e.a.hdsSelected().State.Snapshot.Tabs {
		if t.ID == tab {
			return t.WorkspaceID
		}
	}
	return ""
}

func (e *moveE2E) asked() int { e.mu.Lock(); defer e.mu.Unlock(); return len(e.moves) }

// card is where the workspace's card or chip is; row a chat's row.
func (e *moveE2E) at2(t *testing.T, name string) (x, y float32) {
	t.Helper()
	var r ui.Rect
	for _, f := range e.tt.FindAll(name) {
		if f.X < 266 && (r.W == 0 || f.Y < r.Y) {
			r = f
		}
	}
	if r.W == 0 {
		t.Fatalf("no %q in the sidebar: %v", name, e.tt.Texts())
	}
	return r.X + min(r.W/2, 40), r.Y + r.H/2
}

func (e *moveE2E) drag(t *testing.T, row, card string) {
	t.Helper()
	x0, y0 := e.at2(t, row)
	tx, ty := e.at2(t, card)
	e.tt.Move(x0, y0)
	e.tt.Press(x0, y0)
	for i := 1; i <= 16; i++ {
		f := float32(i) / 16
		e.tt.Move(x0+(tx-x0)*f, y0+(ty-y0)*f)
		e.idle(16 * time.Millisecond)
	}
	e.idle(300 * time.Millisecond)
}

func (e *moveE2E) drop(t *testing.T, card string) {
	x, y := e.at2(t, card)
	e.tt.Release(x, y)
	e.idle(500 * time.Millisecond)
}

func (e *moveE2E) stays(t *testing.T, project string) {
	t.Helper()
	if r := e.a.cvRoute(); r != e.route {
		t.Fatalf("the route moved to %q", r)
	}
	if id := e.a.hdsProject(herdr.LocalHostID); id != project {
		t.Fatalf("the sidebar is on %q, want %q", id, project)
	}
	if e.a.hds.split != nil || e.a.hds.drag != nil {
		t.Fatal("still dragging")
	}
}

func testMoveDrag(t *testing.T, style, name string, dark bool) {
	e := moveSetup(t, style, dark, false)
	for _, project := range []string{"", "hc:w1"} {
		// From All, then from the workspace's own list, whose rows reorder.
		row, tab := "Refactor the hosts list", "hc:t3"
		if project != "" {
			row, tab = "Port the store to Go", "hc:t2"
			e.a.hdsPickProject(e.a.hdsSelected(), project)
			e.idle(500 * time.Millisecond)
			e.route = e.a.cvRoute() // the one it opens there
		}
		n := e.asked()
		e.drag(t, row, "herdr")
		if d := e.a.hds.split; !d.free() || d.over == nil || d.over.ID != "hc:w2" {
			t.Fatalf("herdr doesn't take it: %+v", d)
		}
		shot(t, e.tt, "hds-move-"+name+"-"+strings.TrimPrefix(project, "hc:"))
		e.drop(t, "herdr")
		if got := e.in(tab); got != "hc:w2" || e.asked() != n+1 {
			t.Fatalf("%s is in %q after %d asks", tab, got, e.asked()-n)
		}
		e.stays(t, project)
	}
	if m := e.moves[0]; m["tab_id"] != "hc:t3" || m["workspace_id"] != "hc:w2" {
		t.Fatalf("asked for %v", m)
	}
	// Over its own workspace, or All, nothing takes it.
	n := e.asked()
	for _, card := range []string{"alma", "All"} {
		e.drag(t, "Fix the sidebar toggle", card)
		if d := e.a.hds.split; d.over != nil && d.over.ID != "hc:w2" {
			t.Fatalf("%s takes it", card)
		}
		e.drop(t, card)
	}
	if e.asked() != n || e.in("hc:t1") != "hc:w1" {
		t.Fatal("moved to where it was")
	}
	e.stays(t, "hc:w1")
}

func TestE2EHdsMoveDragCards(t *testing.T)     { testMoveDrag(t, hdsWsCards, "cards", false) }
func TestE2EHdsMoveDragCardsDark(t *testing.T) { testMoveDrag(t, hdsWsCards, "cards-dark", true) }
func TestE2EHdsMoveDragChips(t *testing.T)     { testMoveDrag(t, hdsWsChips, "chips", false) }

func (e *moveE2E) menu(t *testing.T, row string) {
	t.Helper()
	x, y := e.at2(t, row)
	e.tt.RightClickAt(x, y)
	e.idle(400 * time.Millisecond)
}

func testMoveMenu(t *testing.T, name string, dark bool) {
	e := moveSetup(t, hdsWsCards, dark, false)
	e.menu(t, "Refactor the hosts list")
	r, ok := e.tt.Find("Move to")
	if !ok {
		t.Fatalf("no Move to: %v", e.tt.Texts())
	}
	e.tt.Move(r.X+r.W/2, r.Y+r.H/2)
	e.idle(500 * time.Millisecond)
	shot(t, e.tt, "hds-move-menu-"+name)
	var to ui.Rect
	for _, f := range e.tt.FindAll("herdr") {
		if f.X > r.X+r.W/2 {
			to = f
		}
	}
	if to.W == 0 {
		t.Fatalf("herdr isn't offered: %v", e.tt.Texts())
	}
	e.tt.ClickAt(to.X+to.W/2, to.Y+to.H/2)
	e.idle(500 * time.Millisecond)
	if got := e.in("hc:t3"); got != "hc:w2" {
		t.Fatalf("in %q", got)
	}
	e.stays(t, "")
}

func TestE2EHdsMoveMenu(t *testing.T)     { testMoveMenu(t, "light", false) }
func TestE2EHdsMoveMenuDark(t *testing.T) { testMoveMenu(t, "dark", true) }

// A move the computer refuses is put back, and says so.
func TestE2EHdsMoveFails(t *testing.T) {
	e := moveSetup(t, hdsWsCards, false, false)
	e.fail = true
	e.drag(t, "Refactor the hosts list", "herdr")
	e.drop(t, "herdr")
	e.wait(t, "the reason", func() bool { return e.tt.HasText("Couldn't move it: hc is gone") })
	if got := e.in("hc:t3"); got != "hc:w1" {
		t.Fatalf("in %q", got)
	}
}

// Another computer with an older Alma would only reorder the tab: neither
// the menu nor the cards offer it.
func TestE2EHdsMoveOlderAlma(t *testing.T) {
	e := moveSetup(t, hdsWsCards, false, true)
	e.menu(t, "Refactor the hosts list")
	if e.tt.HasText("Move to") {
		t.Fatal("the menu offers it")
	}
	e.tt.Key(0, ui.KeyEscape)
	e.idle(400 * time.Millisecond)
	e.drag(t, "Refactor the hosts list", "herdr")
	if e.a.hds.split.over != nil {
		t.Fatal("the card takes it")
	}
	e.drop(t, "herdr")
	if e.asked() != 0 {
		t.Fatal("asked to move it")
	}
}
