//go:build e2e

package app

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Several agent chats are ticked from a row's menu, then stopped, archived
// or deleted together (X: @s4588054013171).
func TestE2EHdsSelect(t *testing.T) {
	for _, dark := range []bool{false, true} {
		hdsSelectCase(t, dark)
	}
}

func hdsSelectCase(t *testing.T, dark bool) {
	mode := map[bool]string{false: "light", true: "dark"}[dark]
	var mu sync.Mutex
	var keyed, archived, deleted []string
	got := func(l *[]string) []string {
		mu.Lock()
		defer mu.Unlock()
		out := slices.Clone(*l)
		slices.Sort(out)
		return out
	}
	hdcE2ESnapshot = func(s string) string {
		s = hdsWsStyleSnapshot(s)
		for i, l := range []string{"herdr", "magpie", "mygo", "website", "relay", "tokenspeed", "atlas"} {
			s = strings.Replace(s, `"label":"claude","number":1,"tab_id":"t`+strconv.Itoa(i+10)+`"`, `"label":"Work on `+l+`","number":1,"tab_id":"t`+strconv.Itoa(i+10)+`"`, 1)
		}
		return s
	}
	hdcE2ERPC = func(method string, params map[string]any) {
		if method == "pane.send_keys" {
			mu.Lock()
			keyed = append(keyed, params["pane_id"].(string))
			mu.Unlock()
		}
	}
	hdcE2EMux = func(mux *http.ServeMux) {
		body := func(r *http.Request) map[string]any {
			var m map[string]any
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &m)
			return m
		}
		mux.HandleFunc("/api/herdr/delete", func(w http.ResponseWriter, r *http.Request) {
			m := body(r)
			mu.Lock()
			deleted = append(deleted, m["pane"].(string))
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true}`))
		})
		mux.HandleFunc("/api/herdr/archive", func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				m := body(r)
				p, _ := m["pane"].(string)
				if p == "" {
					p, _ = m["pane_id"].(string)
				}
				mu.Lock()
				archived = append(archived, p)
				mu.Unlock()
				_, _ = w.Write([]byte(`{"ok":true}`))
				return
			}
			_, _ = w.Write([]byte(`{"settings":{"enabled":true},"chats":[]}`))
		})
	}
	hdcFakeArchive = `{"settings":{"enabled":true},"chats":[]}`
	t.Cleanup(func() { hdcE2ESnapshot, hdcE2EMux, hdcE2ERPC, hdcFakeArchive = nil, nil, nil, "" })
	e := hdcE2ESetup(t, dark)
	tt, a := e.tt, e.a
	tt.Frame()
	e.until(t, "chat rows", func() bool { return tt.HasText("Work on atlas") })
	e.idle(400 * time.Millisecond)

	enter := func(row string) {
		t.Helper()
		if err := tt.RightClick(row); err != nil {
			t.Fatal(err)
		}
		e.idle(300 * time.Millisecond)
		e.menu(t, "Select Mode")
	}
	wait := func(what string, l *[]string, want ...string) {
		t.Helper()
		for end := time.Now().Add(8 * time.Second); ; e.idle(50 * time.Millisecond) {
			if g := got(l); slices.Equal(g, want) {
				return
			} else if time.Now().After(end) {
				shot(t, tt, "hds-select-stuck-"+mode)
				t.Fatalf("%s: %v, want %v; texts: %v", what, g, want, tt.Texts())
			}
		}
	}

	// press clicks the bar's button, not the open chat's own of that name.
	press := func(label string) {
		t.Helper()
		var at ui.Rect
		e.until(t, "the bar's "+label, func() bool {
			at = ui.Rect{X: 1e6}
			for _, r := range tt.FindAll(label) {
				if r.X < at.X {
					at = r
				}
			}
			return at.X < 1e6
		})
		tt.ClickAt(at.X+at.W/2, at.Y+at.H/2)
		e.idle(100 * time.Millisecond)
	}

	// The row the menu was on is the first tick; a click ticks the next one
	// and doesn't open it.
	route := a.cvRoute()
	enter("Work on herdr")
	e.click(t, "Work on magpie")
	e.click(t, "Work on mygo")
	e.find(t, "3 selected")
	if r := a.cvRoute(); r != route {
		t.Fatalf("a tick opened %q", r)
	}
	e.rest()
	shot(t, tt, "hds-select-"+mode)

	// Stop reaches the two at work; the one at rest gets no Esc, and the
	// ticks stay for what comes next.
	press("Stop")
	wait("stopped", &keyed, "p10", "p11")
	e.idle(500 * time.Millisecond)
	e.find(t, "3 selected")
	shot(t, tt, "hds-select-stopped-"+mode)

	// Delete asks once, then deletes each.
	press("Delete")
	e.find(t, "Delete 3 chats?")
	shot(t, tt, "hds-select-delete-"+mode)
	e.menu(t, "Cancel") // the dialog's; the bar's × has that name too
	e.idle(600 * time.Millisecond) // the dialog names the chats too
	if g := got(&deleted); len(g) > 0 {
		t.Fatalf("Cancel deleted %v", g)
	}
	e.find(t, "3 selected")
	e.click(t, "Work on mygo") // unticked
	e.find(t, "2 selected")
	press("Delete")
	e.find(t, "Delete 2 chats?")
	e.menu(t, "Delete")
	wait("deleted", &deleted, "p10", "p11")
	if a.hds.pick.on {
		t.Fatal("still selecting after Delete")
	}

	// Archive takes the ticked ones and leaves.
	enter("Work on relay")
	e.click(t, "Work on tokenspeed")
	press("Archive")
	wait("archived", &archived, "p14", "p15")
	if a.hds.pick.on {
		t.Fatal("still selecting after Archive")
	}

	// The cross leaves with nothing done.
	enter("Work on atlas")
	a.update(a.hdsPickLeave)
	e.idle(400 * time.Millisecond)
	if tt.HasText("1 selected") {
		t.Fatal("the bar stayed")
	}
}
