package app

import (
	"cmp"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// The foot puts the route icon (Local network / Via relay) before a remote
// computer's name; this one is an icon alone, its name the button's label.
func TestHdsFootRouteIcon(t *testing.T) {
	a, _ := liveApp()
	a.hds.reg = herdr.NewRegistry("http://127.0.0.1:1", hdmRemote(), hdsPrefs{})
	names := func(h *herdr.Host) []ui.Rect { // the button's label, then the name drawn in it
		tt := ui.NewTester(func(c *ui.Context) {
			p := theme.Light()
			ui.Column(c).Width(280).Children(func() {
				hdsTestFoot(a, c, p, hdsSel{Reg: a.hds.reg, Host: h})
			})
		}, 280, 60)
		tt.Frame()
		rs := tt.FindAll(hdsHostName(h))
		slices.SortFunc(rs, func(a, b ui.Rect) int { return cmp.Compare(b.W, a.W) })
		return rs
	}
	if rs := names(&herdr.Host{ID: herdr.LocalHostID}); len(rs) != 1 {
		t.Fatalf("this computer's name is drawn beside its icon: %v", rs)
	}
	for _, route := range []herdr.Route{"direct", "relay"} {
		rs := names(&herdr.Host{ID: "hq", Label: "hq", Remote: true, Status: &herdr.TunnelStatus{State: herdr.TunnelReady, Route: route}})
		if len(rs) < 2 {
			t.Fatalf("%s: no name in the foot: %v", route, rs)
		}
		// The 12pt icon and its 4pt gap, past the button's own padding.
		if d := rs[len(rs)-1].X - rs[0].X; d < 16 || d > 30 {
			t.Fatalf("%s: the name starts %.1f into the button, no room for the route icon", route, d)
		}
	}
}

// A direct road to a computer's Tailscale address says so; it isn't the
// local network.
func TestHdsRouteLookTailnet(t *testing.T) {
	look := func(st herdr.TunnelStatus) *hdsRouteLook {
		return hdsLookOf(&herdr.Host{ID: "hq", Label: "hq", Remote: true, Status: &st})
	}
	if l := look(herdr.TunnelStatus{State: herdr.TunnelReady, Route: "direct"}); l.icon != hdsRWifi || l.text != "Local network" {
		t.Fatalf("LAN: %+v", l)
	}
	if l := look(herdr.TunnelStatus{State: herdr.TunnelReady, Route: "direct", Tailnet: true}); l.icon != hdsRNetwork || l.text != "Direct over Tailscale" {
		t.Fatalf("tailnet: %+v", l)
	}
	if l := look(herdr.TunnelStatus{State: herdr.TunnelReady, Route: "direct", Tailnet: true, VPN: true}); l.icon != hdsRNetwork || l.text != "Direct over VPN" {
		t.Fatalf("vpn: %+v", l)
	}
	if l := look(herdr.TunnelStatus{State: herdr.TunnelReady, Route: "relay", Tailnet: true}); l.icon != hdsRCloud {
		t.Fatalf("relay: %+v", l)
	}
}
