//go:build e2e

package app

// The herdr sidebar with Herdr Core not installed: opening it lists what it
// takes, Herdr Core and Claude Code, and installs them once Install is
// pressed; it shows each step's progress, says in plain words what went
// wrong with a way to try again, copy the details and report it, and shows
// the agents once herdr answers, with the coding agent still installing
// above them.

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// hdsSetupFake is a host whose herdr is offline until the test says;
// setup is what /ws/herdr sends as its setup, onboard counts the requests.
type hdsSetupFake struct {
	mu      sync.Mutex
	online  bool
	setup   map[string]any
	onboard chan struct{}
	release chan struct{}
	conns   []func(any)
}

func (f *hdsSetupFake) message() []any {
	if f.online {
		m := map[string]any{"type": "herdr", "online": true}
		if f.setup != nil {
			m["setup"] = f.setup
		}
		return []any{m, map[string]any{"type": "snapshot", "snapshot": hdsFixture("idle")}}
	}
	return []any{map[string]any{"type": "herdr", "online": false, "reason": "No herdr socket", "setup": f.setup}}
}

func (f *hdsSetupFake) set(online bool, setup map[string]any) {
	f.mu.Lock()
	f.online, f.setup = online, setup
	msgs, conns := f.message(), append([]func(any){}, f.conns...)
	f.mu.Unlock()
	for _, send := range conns {
		for _, m := range msgs {
			send(m)
		}
	}
}

func (f *hdsSetupFake) serve(t *testing.T) string {
	t.Helper()
	js := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/herdr/", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/info"):
			f.mu.Lock()
			on := f.online
			f.mu.Unlock()
			js(w, map[string]any{"online": on})
		case strings.HasSuffix(r.URL.Path, "/setup/onboard"):
			f.onboard <- struct{}{}
			// Answered once the test has walked through the steps.
			select {
			case <-f.release:
			case <-r.Context().Done():
			}
			js(w, map[string]any{"online": false})
		case strings.HasSuffix(r.URL.Path, "/agents"):
			js(w, map[string]any{"installed": nil, "installable": []any{"claude", "codex", "opencode", "amp", "agy"}})
		case strings.HasSuffix(r.URL.Path, "/mutes"):
			js(w, map[string]any{"workspaces": []any{}, "tabs": []any{}})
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
		ctx := r.Context()
		var wmu sync.Mutex
		send := func(v any) {
			b, _ := json.Marshal(v)
			wmu.Lock()
			defer wmu.Unlock()
			_ = c.Write(ctx, websocket.MessageText, b)
		}
		f.mu.Lock()
		f.conns = append(f.conns, send)
		msgs := f.message()
		f.mu.Unlock()
		for _, m := range msgs {
			send(m)
		}
		for {
			if _, _, err := c.Read(ctx); err != nil {
				return
			}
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

func TestE2EHdsSetupLight(t *testing.T) { hdsSetupE2E(t, false) }
func TestE2EHdsSetupDark(t *testing.T)  { hdsSetupE2E(t, true) }

func hdsSetupE2E(t *testing.T, dark bool) {
	base := os.Getenv("ALMA_E2E_URL")
	if base == "" {
		t.Skip("ALMA_E2E_URL not set")
	}
	scheme := "light"
	if dark {
		scheme = "dark"
	}
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	if err := api.NewClient(base).UpdateSettings(context.Background(), map[string]any{
		"onboarding": map[string]any{"dismissed": true, "permissionsDismissed": true},
	}); err != nil {
		t.Fatal(err)
	}
	f := &hdsSetupFake{setup: map[string]any{"phase": "missing"}, onboard: make(chan struct{}, 4), release: make(chan struct{}, 4)}
	fake := f.serve(t)

	p := &pump{ch: make(chan func(), 4096)}
	a := New()
	a.post = p.post
	tt := ui.NewTester(a.View, 1280, 820)
	tt.SetScale(2)
	tt.SetDark(dark)
	a.hdsConnect(fake)
	a.Connect(base)
	t.Cleanup(a.Close)
	e := &artE2E{a: a, tt: tt, p: p, base: base}
	e.settle(t, "connect", func() bool { return a.connected && a.threadsReady && a.hds.reg != nil })
	e.wait(t, "setup state", func() bool { return a.hdsSelected().State.Setup.Phase == "missing" })
	if err := tt.Click("Herdr"); err != nil {
		t.Fatal(err)
	}
	away := func() { tt.Move(900, 780) }
	asked := func(what string) {
		t.Helper()
		select {
		case <-f.onboard:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s didn't ask the host to set up", what)
		}
	}
	// Opening the agents installs nothing; Install does.
	e.wait(t, "what gets installed", func() bool {
		tt.Frame()
		return tt.HasText("Herdr Core") && tt.HasText("Claude Code") && tt.HasText("Install")
	})
	away()
	e.idle(800 * time.Millisecond)
	shot(t, tt, scheme+"-setup-0-install")
	select {
	case <-f.onboard:
		t.Fatal("opening the agents started the setup")
	default:
	}
	if err := tt.Click("Install"); err != nil {
		t.Fatal(err)
	}
	asked("Install")
	claude := func(phase string, extra map[string]any) []any {
		m := map[string]any{"kind": "claude", "name": "Claude Code", "phase": phase}
		for k, v := range extra {
			m[k] = v
		}
		return []any{m}
	}
	f.set(false, map[string]any{"phase": "installing", "step": "download", "progress": 0.42, "agents": claude("installing", map[string]any{"step": "download"})})
	e.wait(t, "downloading", func() bool {
		tt.Frame()
		return tt.HasText("Setting things up…") && tt.HasText("Herdr Core") && tt.HasText("42%") && tt.HasText("Claude Code")
	})
	away()
	e.idle(400 * time.Millisecond)
	shot(t, tt, scheme+"-setup-1-downloading")

	// It fails: the reason in plain words, the installer's output folded.
	f.set(false, map[string]any{"phase": "missing", "error": "cannot reach releases.herdr.dev: ENOTFOUND", "code": "network",
		"log": "$ sh install.sh\nhc: download failed: https://releases.herdr.dev/core/hc.tar.gz"})
	f.release <- struct{}{}
	e.wait(t, "failure", func() bool {
		tt.Frame()
		return tt.HasText("Couldn't reach the download server") && tt.HasText("Try again") && tt.HasText("Copy details") && tt.HasText("Report")
	})
	if tt.HasText("hc: download failed: https://releases.herdr.dev/core/hc.tar.gz") {
		t.Fatal("the installer's output shows before Details is opened")
	}
	if err := tt.Click("Details"); err != nil {
		t.Fatal(err)
	}
	e.wait(t, "details", func() bool {
		tt.Frame()
		return tt.HasText("hc: download failed: https://releases.herdr.dev/core/hc.tar.gz")
	})
	away()
	e.idle(400 * time.Millisecond)
	shot(t, tt, scheme+"-setup-2-failed")
	report := hdsOnboardReport(a.hdsSelected(), hdsObRow{name: "Herdr Core", step: "download", code: "network", err: "cannot reach releases.herdr.dev: ENOTFOUND", log: "hc: download failed"})
	if !strings.Contains(report, "Error [network]: cannot reach releases.herdr.dev: ENOTFOUND") || !strings.Contains(report, "--- installer output ---") {
		t.Fatalf("report = %q", report)
	}

	// Try again: herdr comes up, Claude Code still installing above the agents.
	if err := tt.Click("Try again"); err != nil {
		t.Fatal(err)
	}
	asked("Try again")
	f.set(true, map[string]any{"phase": "stopped", "agents": claude("installing", map[string]any{"step": "install"})})
	e.wait(t, "agents with Claude Code installing", func() bool {
		tt.Frame()
		return tt.HasText("Refactor the hosts list") && tt.HasText("Installing coding agents…") && tt.HasText("Claude Code")
	})
	away()
	e.idle(400 * time.Millisecond)
	shot(t, tt, scheme+"-setup-3-agent-installing")

	f.set(true, map[string]any{"phase": "stopped", "agents": claude("installed", nil)})
	f.release <- struct{}{}
	e.wait(t, "done", func() bool { tt.Frame(); return !tt.HasText("Installing coding agents…") })
	away()
	e.idle(800 * time.Millisecond)
	shot(t, tt, scheme+"-setup-4-online")
}
