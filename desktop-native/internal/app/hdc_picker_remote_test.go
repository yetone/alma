package app

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// A running chat on a remote SSH machine must forward machine/pane to
// /api/herdr/models and keep its cache separate from the host's local
// launchCache (yetone/alma#465).
func TestHdcFetchModelsRemoteIsolation(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	var mu sync.Mutex
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		queries = append(queries, r.URL.RawQuery)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":[{"id":"opus","label":"Opus"},{"id":"sonnet","label":"Sonnet"}],"efforts":["low","medium","high","xhigh","max"],"launch":{"model":["--model","{model}"],"effort":["--effort","{effort}"]}}`))
	}))
	defer srv.Close()

	a := New()
	defer a.Close()
	updates := make(chan func(), 16)
	a.post = func(fn func()) { updates <- fn }
	drain := func() {
		for {
			select {
			case fn := <-updates:
				fn()
			default:
				return
			}
		}
	}

	// Seed the local host cache with Magpie gateway models.
	hostMagpie := herdr.AgentLaunch{Models: []herdr.AgentModelOption{{ID: "magpie/host-claude", Label: "Host via magpie"}}}
	a.hdsLaunchPut("local", "claude", "/mac/proj", "", hostMagpie)

	for _, tc := range []struct {
		name    string
		machine string
		paneID  string
		wantQ   string
	}{
		{"workspace machine set", "remote-box", "hc:remote-box/t7", "agent=claude&cwd=%2Fhome%2Fu%2Fapp&machine=remote-box&pane=hc%3Aremote-box%2Ft7&fast=1"},
		{"machine inferred from hc pane id", "", "hc:other-box/t8", "agent=claude&cwd=%2Fhome%2Fu%2Fapp&pane=hc%3Aother-box%2Ft8&fast=1"},
		{"machine inferred from herdr-prefixed hc pane id", "", "herdr:hc:herdr-box/t9", "agent=claude&cwd=%2Fhome%2Fu%2Fapp&pane=herdr%3Ahc%3Aherdr-box%2Ft9&fast=1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mu.Lock()
			queries = nil
			mu.Unlock()
			ps := &hdcPaneSt{
				key: "local:" + tc.paneID,
				sel: &hdcSel{
					HostID:  "local",
					Machine: tc.machine,
					Backend: herdr.NewChatBackend("local", srv.URL),
					Pane:    herdr.ChatPane{ID: tc.paneID, Agent: "claude", Cwd: "/home/u/app"},
				},
			}
			d := &hdcDraft{}
			a.hdcFetchModels(ps, d, "claude", "/home/u/app")
			if len(d.picker.opts.Models) != 0 {
				t.Fatalf("remote pane inherited local cached models: %+v", d.picker.opts.Models)
			}
			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				drain()
				if len(d.picker.opts.Models) > 0 {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			mu.Lock()
			gotQueries := append([]string(nil), queries...)
			mu.Unlock()
			if len(gotQueries) != 1 || gotQueries[0] != tc.wantQ {
				t.Fatalf("queries = %v, want [%s]", gotQueries, tc.wantQ)
			}
			if got := d.picker.opts.Model("magpie/host-claude"); got != nil {
				t.Fatalf("remote pane got host model: %+v", d.picker.opts.Models)
			}
			if got := d.picker.opts.Model("opus"); got == nil {
				t.Fatalf("remote pane missing clean built-in model: %+v", d.picker.opts.Models)
			}
			localCached, ok := a.hdsLaunchCached("local", "claude", "", "")
			if !ok || localCached.Model("magpie/host-claude") == nil {
				t.Fatalf("remote fetch clobbered local host launchCache: ok=%v %+v", ok, localCached)
			}
		})
	}
}
