package server

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/legion"
)

// A pane keeps its meter between looks; another session or another start of
// the card's work gets a new one, and one nobody asked for in an hour goes.
func TestPaneMeters(t *testing.T) {
	dir := t.TempDir()
	write := func(name, id string) string {
		f := filepath.Join(dir, name)
		line := `{"type":"assistant","timestamp":"2026-12-31T01:00:00Z","message":{"id":"` + id + `","model":"m","usage":{"input_tokens":3}}}` + "\n"
		h, err := os.OpenFile(f, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		defer h.Close()
		if _, err := h.WriteString(line); err != nil {
			t.Fatal(err)
		}
		return f
	}
	price := func(string) *legion.Pricing { return &legion.Pricing{Input: 1_000_000} }
	var p paneMeters
	want := func(what, pane, file string, since int64, usd float64, ok bool) *paneMeter {
		t.Helper()
		if got, gotOK := p.read(pane, file, since, price); got != usd || gotOK != ok {
			t.Errorf("%s: %v %v, want %v %v", what, got, gotOK, usd, ok)
		}
		return p.m[pane]
	}
	a := write("a.jsonl", "m1")
	first := want("first look", "p1", a, 0, 3, true)
	write("a.jsonl", "m2")
	if want("it grew", "p1", a, 0, 6, true) != first {
		t.Error("the meter was made again")
	}
	if want("another session", "p1", write("b.jsonl", "m1"), 0, 3, true) == first {
		t.Error("the meter of the old session was kept")
	}
	want("work that began later", "p1", a, time.Date(2026, 12, 31, 2, 0, 0, 0, time.UTC).UnixMilli(), 0, false)
	want("no file", "p2", filepath.Join(dir, "none.jsonl"), 0, 0, false)
	p.m["p1"].used = time.Now().Add(-2 * time.Hour)
	want("a third pane", "p3", a, 0, 6, true)
	if p.m["p1"] != nil || p.m["p2"] == nil {
		t.Errorf("kept: %v", p.m)
	}
}
