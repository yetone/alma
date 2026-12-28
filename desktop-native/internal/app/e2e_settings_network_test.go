//go:build e2e

package app

import "time"

// The Network section's states, as g6bref/ref.mjs shoots them: the proxy
// form, the system proxy, a proxy test, and the section scrolled.
func init() {
	g6Extras["network"] = func(x *g6Ctx) {
		tt := x.tt
		rs := tt.FindAll("Enable proxy") // the row's title, then its switch
		if len(rs) < 2 {
			x.t.Errorf("network: no proxy switch: %q", tt.Texts())
			return
		}
		sw := rs[len(rs)-1]
		tt.ClickAt(sw.X+sw.W/2, sw.Y+sw.H/2)
		tt.Move(1, 1)
		x.settle(800 * time.Millisecond)
		x.shot("net-proxy")

		if err := tt.Click("HTTP"); err != nil {
			x.t.Errorf("network: proxy type: %v", err)
			return
		}
		x.settle(100 * time.Millisecond)
		if err := tt.ChooseMenuItem("Follow system proxy"); err != nil {
			x.t.Errorf("network: menu %v: %v", tt.Menu(), err)
			return
		}
		tt.Move(1, 1)
		x.settle(500 * time.Millisecond)
		x.shot("net-proxy-system")

		if err := tt.Click("Test"); err == nil {
			tt.Move(1, 1)
			x.settle(6 * time.Second)
			x.shot("net-proxy-test")
		}

		if err := tt.Click("Follow system proxy"); err == nil {
			x.settle(100 * time.Millisecond)
			_ = tt.ChooseMenuItem("HTTP")
		}
		tt.Move(1, 1)
		x.settle(400 * time.Millisecond)
		tt.Scroll(600, 400, 0, 400)
		x.settle(500 * time.Millisecond)
		x.shot("net-s1")
		tt.Scroll(600, 400, 0, 2000)
		x.settle(500 * time.Millisecond)
		x.shot("net-s2")
	}
}
