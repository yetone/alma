package app

import (
	"slices"
	"testing"
	"time"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// A machine's screen is a page of its own, on the computer it is listed with.
func TestHdFarScreenRoute(t *testing.T) {
	for _, tc := range []struct{ route, of, host, machine string }{
		{herdr.ScreenRoute("pc"), "pc", "pc", ""},
		{herdr.ScreenRoute("local/box"), "local/box", "local", "box"},
		{herdr.ScreenRoute("pc/a b"), "pc/a b", "pc", "a b"},
		{herdr.PaneRoute("pc", "hc:box/t1"), "", "pc", ""},
		{"/agents", "", "", ""},
	} {
		host, _, screen := hdsRouteOf(tc.route)
		of := hdsScreenOf(tc.route)
		if _, machine := hdFarSplit(of); of != tc.of || host != tc.host || machine != tc.machine || screen != (tc.of != "") {
			t.Errorf("%s: screen of %q, host %q, machine %q, screen %v", tc.route, of, host, machine, screen)
		}
	}
	if h, _, screen := hdsRouteOf(herdr.PaneRoute("pc", "p1")); h != "pc" || screen {
		t.Errorf("a pane's route is taken for %q's screen", h)
	}
	for route, want := range map[string]string{herdr.ScreenRoute("local/box"): "", herdr.ScreenRoute("pc/box"): "pc"} {
		a := New()
		a.navigate(route)
		if got := a.lgHost(); got != want {
			t.Errorf("%s: the squads of %q, want %q", route, got, want)
		}
		a.Close()
	}
}

func (r *ux34AgentRig) heard(path string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Contains(r.paths, path)
}

// run draws frames, whichever page is shown, until ok holds.
func (r *ux34AgentRig) run(what string, ok func() bool) {
	r.t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		for more := true; more; {
			select {
			case fn := <-r.ch:
				fn()
			default:
				more = false
			}
		}
		if r.tt.Advance(16 * time.Millisecond); ok() {
			return
		}
	}
	r.t.Fatalf("timed out: %s; at %q; on screen: %q", what, r.a.cvRoute(), r.tt.Texts())
}

// A chat on a machine has the buttons a chat on a paired computer has: its
// screen, its simulators, and its browser for a link, each its own Alma's.
func TestHdFarScreen(t *testing.T) {
	i18n.SetLanguage("en")
	hdsNoOtherComputer(t)
	r := newUx34MachineRig(t, false)
	a, far := r.a, r.far
	const see = "See and control box's screen"
	r.run("the machine's screen button", func() bool { return r.tt.HasText(see) })
	route := herdr.ScreenRoute("local/box")

	label, open, ok := a.hdtRemoteLinkItem("http://localhost:5173/")
	if !ok || label != "Open on box" {
		t.Fatalf("a link there: %q %v", label, ok)
	}

	dev := a.hdtDevicePaneOf(a.hdcSelection())
	if dev.HostID != "local/box" || !dev.Remote || dev.HostName != "box" || dev.Backend.Base != a.client.Base+hdFarPath+"box" {
		t.Fatalf("its devices: %+v at %+v", dev, dev.Backend)
	}
	const sim = "Open a simulator or Android emulator on this computer"
	at, still := r.tt.FindAll(sim), 0
	r.run("the header at rest", func() bool { // its dock is there, and its buttons don't move any more
		was := at
		if at = r.tt.FindAll(sim); len(at) == 1 && slices.Equal(at, was) && a.hdFarHas(a.artS(), a.hdcSelection()) {
			still++
		} else {
			still = 0
		}
		return still > 10
	})
	if err := r.tt.Click(sim); err != nil {
		t.Fatal(err)
	}
	r.run("its simulators", func() bool { return r.tt.HasText("iPhone 17") })
	if !far.heard("/api/simulators") || r.heard("/api/simulators") {
		t.Error("this computer was asked for the simulators there")
	}
	a.hdt().pickOpen = false

	r.run("the button again", func() bool { _, on := r.tt.Find(see); return on && !r.tt.HasText("iPhone 17") })
	if err := r.tt.Click(see); err != nil {
		t.Fatal(err)
	}
	r.run("its screen asked", func() bool { return a.cvRoute() == route && far.heard("/ws/screen") })
	if r.heard("/ws/screen") {
		t.Error("this computer's own screen was asked for")
	}
	st := a.hdt().remotes["local/box"]
	if st == nil {
		t.Fatalf("no live view of it: %v", a.hdt().remotes)
	}
	for range 5 {
		r.run("more frames", func() bool { return true })
	}
	if a.hdt().remotes["local/box"] != st {
		t.Error("the live view starts anew with every frame")
	}
	if ids := a.hdFarScreens(herdr.LocalHostID); !slices.Equal(ids, []string{"local/box"}) || len(a.hdFarScreens("pc")) != 0 {
		t.Errorf("Remote Desktop lists %q", ids)
	}
	if !a.hdsHasOtherComputer() {
		t.Error("no Remote Desktop with a machine whose screen shows")
	}
	if a.hdsScreenPath() != route {
		t.Errorf("Remote Desktop opens at %q", a.hdsScreenPath())
	}
	// Disconnected, it stays off until asked for, under its own id.
	a.hdsScreenPane(a.hdsSelected(), "box").Disconnect()
	if a.hds.screenOff != "local/box" || a.hdt().remotes["local/box"] != nil {
		t.Errorf("after a disconnect: off %q, live %v", a.hds.screenOff, a.hdt().remotes)
	}

	a.hdsOpenPane(herdr.LocalHostID, "p1")
	r.run("the chat again", func() bool { return r.tt.HasText("Writes are batched every 300 ms") })
	open()
	r.run("the link opened there", func() bool { return a.hdt().remoteWin["local/box"] == 7 })
	if a.cvRoute() != route || !far.heard("/api/herdr/open-url") || r.heard("/api/herdr/open-url") {
		t.Errorf("at %q; there %v, here %v", a.cvRoute(), far.heard("/api/herdr/open-url"), r.heard("/api/herdr/open-url"))
	}
}

// A machine that has no desktop, or no Alma to show it, has no such buttons:
// the one for simulators must not bring this computer's forward either.
func TestHdFarScreenNone(t *testing.T) {
	i18n.SetLanguage("en")
	for name, noAlma := range map[string]bool{"no desktop": false, "no Alma": true} {
		t.Run(name, func(t *testing.T) {
			hdsNoOtherComputer(t)
			r := newUx34MachineRig(t, noAlma)
			a, sel := r.a, r.a.hdcSelection()
			s := a.artSFor(true)
			r.far.mu.Lock()
			r.far.noDisplay = true
			r.far.mu.Unlock()
			delete(s.hdAlmas, "local/box")
			r.run("its Alma asked", func() bool { k := s.hdFarOf(sel); return !k.at.IsZero() && !k.asking })
			if a.hdFarOn(sel) == noAlma {
				t.Fatalf("its Alma is known as %+v", s.hdFarOf(sel))
			}
			for range 3 {
				r.run("frames", func() bool { return true })
			}
			for _, tip := range []string{"See and control box's screen", "Open Simulator"} {
				if _, on := r.tt.Find(tip); on {
					t.Errorf("%q is offered", tip)
				}
			}
			if _, on := r.tt.Find("Open a simulator or Android emulator on this computer"); on == noAlma {
				t.Errorf("its simulators offered: %v", on)
			}
			if _, _, ok := a.hdtRemoteLinkItem("http://localhost:5173/"); ok {
				t.Error("a link opens on it")
			}
		})
	}
}
