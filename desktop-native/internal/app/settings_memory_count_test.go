package app

import (
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// The list and its source breakdown are separate requests. A sleep cycle
// can change the number of live memories between them (GitHub #1173).
func TestMemoryListCounts(t *testing.T) {
	var live, stats atomic.Int32
	live.Store(105)
	stats.Store(105)
	a, ch := newUnloadedSettingsApp(t, "memory", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/providers":
			io.WriteString(w, "[]")
		case "/api/settings":
			io.WriteString(w, `{"memory":{"enabled":true,"source":"builtin"}}`)
		case "/api/memories/stats":
			n := stats.Load()
			manual := min(n, 2)
			fmt.Fprintf(w, `{"total":%d,"bySource":{"auto":%d,"manual":%d}}`, n, n-manual, manual)
		case "/api/memories":
			n := int(live.Load())
			offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
			fmt.Fprintf(w, `{"total":%d,"items":[`, n)
			for i := offset; i < min(n, offset+memPageSize); i++ {
				if i > offset {
					io.WriteString(w, ",")
				}
				fmt.Fprintf(w, `{"id":"m%d","content":"memory %d","metadata":{"source":"auto"}}`, i, i)
			}
			io.WriteString(w, "]}")
		case "/api/memories/archive/m1/restore", "/api/memories/sleep/run":
			io.WriteString(w, `{"success":true}`)
		default:
			io.WriteString(w, "{}")
		}
	})
	tt := ui.NewTester(a.SettingsView, 980, 3600)
	tt.SetRendering(false)
	wait := func(done func() bool) {
		t.Helper()
		pumpSettingsFrames(t, tt, ch, 5*time.Second, done)
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	wait(func() bool { return tt.HasText("105 total · 103 auto · 2 manual") && tt.HasText("1–20 of 105") })
	st := pageState[memState](&a.sw, "memory")

	// Page two has the current count. The old breakdown no longer applies.
	first := st.stats
	live.Store(51)
	click("→")
	wait(func() bool { return tt.HasText("21–40 of 51") })
	if !tt.HasText("51 total") || tt.HasText("105 total · 103 auto · 2 manual") {
		t.Errorf("page two says 21–40 of 51, heading says %q", memStatsNote(st))
	}

	// Refresh brings the breakdown back without leaving page two.
	wait(func() bool { return st.stats != first })
	stats.Store(51)
	click("Refresh")
	wait(func() bool { return tt.HasText("51 total · 49 auto · 2 manual") && tt.HasText("21–40 of 51") })

	// The page we were reading disappears. Show the last remaining page.
	click("→")
	wait(func() bool { return tt.HasText("41–51 of 51") })
	live.Store(40)
	stats.Store(40)
	a.memEvent(st, api.Event{Type: "memory-sleep-completed"})
	wait(func() bool { return tt.HasText("21–40 of 40") && tt.HasText("40 total · 38 auto · 2 manual") })

	live.Store(41)
	stats.Store(41)
	a.memSleepRestore(st, "m1")
	wait(func() bool { return tt.HasText("21–40 of 41") && tt.HasText("41 total · 39 auto · 2 manual") })

	// Manual sleep can finish without a socket event, even on an empty page.
	live.Store(0)
	stats.Store(0)
	a.memSleepRunNow(st)
	wait(func() bool { return tt.HasText("0 total · 0 auto · 0 manual") && st.page == 0 })
}

// A slow stats response must not replace a newer breakdown.
func TestMemoryStatsOutOfOrder(t *testing.T) {
	var live atomic.Int32
	a, ch := newUnloadedSettingsApp(t, "memory", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"total":%d}`, live.Load())
	})
	st := &memState{}
	fetch := func(n int32) func() {
		t.Helper()
		live.Store(n)
		a.memFetchStats(st)
		select {
		case apply := <-ch:
			return apply
		case <-time.After(5 * time.Second):
			t.Fatal("no stats response")
			return nil
		}
	}
	older := fetch(105)
	newer := fetch(51)
	newer()
	older()
	if st.stats == nil || st.stats.Total != 51 {
		t.Fatalf("expected the latest stats, got %+v", st.stats)
	}
}
