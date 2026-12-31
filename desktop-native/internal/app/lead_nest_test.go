package app

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// A lead's threads sit under the lead's row, indented so their titles
// line up with the lead's past its chevron; the chevron folds them, the
// open one staying (Discord: Han_tiv).
func TestLeadNestSidebar(t *testing.T) {
	i18n.SetLanguage("en")
	a := New()
	a.threadsReady = true
	now := time.Now().UTC()
	at := func(d time.Duration) string { return now.Add(-d).Format(time.RFC3339) }
	a.threads = []api.Thread{
		{ID: "k2", Title: "Kid two", UpdatedAt: at(0)},
		{ID: "o1", Title: "Other chat", UpdatedAt: at(time.Minute)},
		{ID: "l1", Title: "The lead", UpdatedAt: at(2 * time.Minute)},
		{ID: "k1", Title: "Kid one", UpdatedAt: at(3 * time.Minute)},
		{ID: "x1", Title: "Last chat", UpdatedAt: at(4 * time.Minute)},
	}
	h := a.leadHub()
	h.allAt = time.Now()
	h.all = map[string]api.LeadSummary{"alma:l1": {Ref: "alma:l1", Active: true, Counts: api.LeadCounts{Total: 2}, Children: []string{"alma:k1", "alma:k2", "herdr:w1:p2", "alma:gone"}}}
	h.allVer++

	tt := ui.NewTester(a.View, 1200, 800)
	frames := func(n int) {
		for i := 0; i < n; i++ {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
	}
	// side is a title's text in the sidebar: the rightmost match there
	// (the row's own label spans the row).
	side := func(s string) (ui.Rect, bool) {
		var best ui.Rect
		ok := false
		for _, r := range tt.FindAll(s) {
			if r.X < a.sb.width && (!ok || r.X > best.X) {
				best, ok = r, true
			}
		}
		return best, ok
	}
	frames(4)
	var ys []float32
	rs := map[string]ui.Rect{}
	for _, s := range []string{"Other chat", "The lead", "Kid two", "Kid one", "Last chat"} {
		r, ok := side(s)
		if !ok {
			t.Fatalf("%q not in the sidebar: %q", s, tt.Texts())
		}
		rs[s] = r
		ys = append(ys, r.Y)
	}
	for i := 1; i < len(ys); i++ {
		if ys[i] <= ys[i-1] {
			t.Fatalf("rows out of order (want Other, lead, its threads newest first, Last): %v", ys)
		}
	}
	lx, ox := rs["The lead"].X, rs["Other chat"].X
	for _, k := range []string{"Kid two", "Kid one"} {
		if d := rs[k].X - lx; d < 12 || d > 20 {
			t.Errorf("%s's title at x %.1f, the lead's at %.1f: want one step in", k, rs[k].X, lx)
		}
	}
	if d := lx - ox; d < -1 || d > 1 {
		t.Errorf("the lead's title starts at x %.1f, other chats' at %.1f", lx, ox)
	}
	if d := rs["Last chat"].X - ox; d < -1 || d > 1 {
		t.Errorf("a chat outside the lead moved: x %.1f vs %.1f", rs["Last chat"].X, ox)
	}
	if dir := os.Getenv("ALMA_E2E_SHOTS"); dir != "" {
		leadNestShot(tt, filepath.Join(dir, "lead-nest-open.png"))
	}

	fold, ok := tt.Find("Hide its threads")
	if !ok {
		t.Fatalf("no fold on the lead's row: %q", tt.Texts())
	}
	tt.ClickAt(fold.X+fold.W/2, fold.Y+fold.H/2)
	tt.Move(600, 600)
	frames(45) // the fold is over
	if a.current != "" {
		t.Fatalf("the fold opened %q", a.current)
	}
	for _, k := range []string{"Kid two", "Kid one"} {
		if _, ok := side(k); ok {
			t.Errorf("%s still shown with its lead folded", k)
		}
	}
	if _, ok := tt.Find("Show its threads"); !ok {
		t.Fatal("the folded lead has no unfold")
	}
	if dir := os.Getenv("ALMA_E2E_SHOTS"); dir != "" {
		leadNestShot(tt, filepath.Join(dir, "lead-nest-folded.png"))
	}

	// The open thread stays under its folded lead.
	a.current = "k1"
	frames(45)
	if _, ok := side("Kid one"); !ok {
		t.Error("the open thread vanished under its folded lead")
	}
	if _, ok := side("Kid two"); ok {
		t.Error("Kid two shown with its lead folded")
	}

	// Without the lead in the list, its threads stay where they were.
	a.current = ""
	h.nest.folded = nil
	a.threads = append(a.threads[:2], a.threads[3:]...) // no l1
	a.sbTouch()
	frames(45)
	k2, _ := side("Kid two")
	o1, _ := side("Other chat")
	if k2.Y >= o1.Y || k2.X-o1.X > 1 || o1.X-k2.X > 1 {
		t.Errorf("an orphan thread moved: %v vs %v", k2, o1)
	}
}

func TestLeadNestParentsNoLoop(t *testing.T) {
	a := New()
	h := a.leadHub()
	h.all = map[string]api.LeadSummary{
		"alma:a": {Ref: "alma:a", Children: []string{"alma:b"}},
		"alma:b": {Ref: "alma:b", Children: []string{"alma:a", "alma:b"}},
	}
	h.allVer++
	p := a.leadNestParents(h)
	if (p["a"] == "b") == (p["b"] == "a") {
		t.Fatalf("a loop or nothing: %v", p)
	}
	if _, self := p["b"]; self && p["b"] == "b" {
		t.Fatal("a lead under itself")
	}
	// Archiving a child in the Lead panel keeps it nested under its lead
	// rather than detaching it to the top of the sidebar (Discord: bastijr).
	h.all = map[string]api.LeadSummary{
		"alma:l1": {Ref: "alma:l1", Children: []string{"alma:c1"}},
	}
	h.refs["alma:l1"] = &leadRef{
		ref: "alma:l1",
		links: &api.LeadLinks{
			Lead: &api.LeadInfo{Ref: "alma:l1"},
			Children: []api.LeadChild{
				{Ref: "alma:c1", Archived: true},
				{Ref: "alma:c2", Archived: true},
			},
		},
	}
	h.allVer++
	p = a.leadNestParents(h)
	if p["c1"] != "l1" || p["c2"] != "l1" {
		t.Fatalf("archived children detached from lead: %v", p)
	}
}

func leadNestShot(tt *ui.Tester, path string) {
	var buf bytes.Buffer
	_ = png.Encode(&buf, tt.Image())
	_ = os.WriteFile(path, buf.Bytes(), 0o644)
}

// "Fold child chats under their main chat" (ui.foldLeadThreads): a lead's threads
// start folded, the open one staying; the chevron still opens them, and
// that choice outlasts the setting (Discord: Miracle-).
func TestLeadNestFoldByDefault(t *testing.T) {
	a := New()
	a.threads = []api.Thread{{ID: "l1"}, {ID: "k1"}, {ID: "k2"}, {ID: "o1"}}
	h := a.leadHub()
	h.all = map[string]api.LeadSummary{"alma:l1": {Ref: "alma:l1", Children: []string{"alma:k1", "alma:k2"}}}
	h.allVer++
	ids := func() []string {
		var out []string
		for _, ri := range a.leadNestRows([]int{0, 1, 2, 3}) {
			out = append(out, a.threads[ri].ID)
		}
		return out
	}
	if got := ids(); len(got) != 4 {
		t.Fatalf("setting off: %v, want every row", got)
	}
	a.settingsTree = map[string]any{"ui": map[string]any{"foldLeadThreads": true}}
	if got := ids(); len(got) != 2 || got[0] != "l1" || got[1] != "o1" {
		t.Fatalf("setting on: %v, want the lead and the other chat", got)
	}
	if !a.leadFolded("l1") || h.nest.kids["l1"] != 2 {
		t.Fatalf("folded %v, kids %d", a.leadFolded("l1"), h.nest.kids["l1"])
	}
	a.current = "k2"
	if got := ids(); len(got) != 3 || got[1] != "k2" {
		t.Fatalf("the open thread: %v, want it kept under the lead", got)
	}
	a.current = ""
	h.nest.folded = map[string]bool{"l1": false} // the chevron opened it
	if got := ids(); len(got) != 4 {
		t.Fatalf("opened by hand: %v, want every row", got)
	}
}
