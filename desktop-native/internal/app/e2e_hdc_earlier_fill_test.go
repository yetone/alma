//go:build e2e

package app

// A long turn's last page folds into a line or two at the top of an empty
// pane: the pages before it come by themselves until the chat fills the
// window, and "Load earlier messages" is never there to press.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func TestE2EHdcEarlierFill(t *testing.T) {
	base := time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC)
	var items []any
	say := func(kind, id, text string) {
		items = append(items, map[string]any{"id": id, "kind": kind, "text": text, "time": base.Add(time.Duration(len(items)) * time.Second)})
	}
	for i := range 6 {
		say("user", fmt.Sprintf("q%d", i), fmt.Sprintf("Port part %d of the message area", i+1))
		for j := range 40 {
			id := fmt.Sprintf("q%d-s%d", i, j)
			items = append(items, map[string]any{"id": id, "kind": "tool", "time": base.Add(time.Duration(len(items)) * time.Second),
				"tool": map[string]any{"id": id, "name": "Read", "summary": fmt.Sprintf("/Users/me/alma/src/part%d_%d.go", i, j), "done": true}})
		}
		say("assistant", fmt.Sprintf("a%d", i), fmt.Sprintf("Part %d is in. The grid, the highlight table and the scroll regions each have their own test, and all of them pass.\n\n- The grid keeps one line per row.\n- A scroll moves rows without drawing them again.", i+1))
	}
	say("user", "last", "Now the command line, in every mode")
	for j := range 150 {
		id := fmt.Sprintf("last-s%d", j)
		items = append(items, map[string]any{"id": id, "kind": "tool", "time": base.Add(time.Duration(len(items)) * time.Second),
			"tool": map[string]any{"id": id, "name": "Bash", "summary": fmt.Sprintf("go test ./cmdline -run Case%d", j), "input": map[string]any{"command": "go test ./cmdline"}, "result": "ok", "done": true}})
	}
	pageOf := func(end int) map[string]any {
		start := max(0, end-60)
		return map[string]any{"start": start, "end": end, "items": items[start:end]}
	}
	hdcE2EFixture = func(fx *hdcFixture) {
		var chat map[string]any
		json.Unmarshal(fx.Chats["p2"], &chat)
		chat["page"] = pageOf(len(items))
		fx.Chats["p2"], _ = json.Marshal(chat)
	}
	var asked atomic.Int32
	hdcE2EChatPage = func(r *http.Request) any {
		b := r.URL.Query().Get("before")
		if r.URL.Query().Get("pane") != "p2" || b == "" {
			return nil
		}
		asked.Add(1)
		end, _ := strconv.Atoi(b)
		return map[string]any{"page": pageOf(end)}
	}
	t.Cleanup(func() { hdcE2EFixture, hdcE2EChatPage = nil, nil })
	e := hdcE2ESetup(t, true)
	e.cur = "p2"
	e.tt.Frame()
	e.until(t, "the last page", func() bool {
		ps := e.a.hdcSt().panes["local:p2"]
		return ps != nil && ps.firstID != ""
	})
	e.idle(3 * time.Second)
	time.Sleep(200 * time.Millisecond)
	e.idle(time.Second)
	shot(t, e.tt, "hdc-earlier-fill")
	ps := e.a.hdcSt().panes["local:p2"]
	if !e.tt.HasText("Now the command line, in every mode") || ps.scroll.MaxY < 200 {
		t.Fatalf("the pane is not filled: %d pages asked for, MaxY=%v", asked.Load(), ps.scroll.MaxY)
	}
	if ps.scroll.Y != ps.scroll.MaxY {
		t.Fatalf("not at the end: Y=%v MaxY=%v", ps.scroll.Y, ps.scroll.MaxY)
	}
	if n := asked.Load(); n > 6 {
		t.Fatalf("asked for %d pages with the pane full", n)
	}
}
