//go:build z3real

package app

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestZ3RealWidgetFollowsContentZoom(t *testing.T) {
	const key = "card"
	a := &App{ctx: t.Context()}
	p := theme.Light()
	in := &bpgInput{html: `<div style="height:375px">Card content</div>`, seamless: true}
	zoom := float32(1.75)
	mygo.RunOnMain(func() {
		a.win = mygo.NewWindow(mygo.WindowOptions{
			Title: "Widget zoom", Width: 800, Height: 800,
			Content: ui.View(func(c *ui.Context) {
				c.SetZoom(zoom)
				a.bpWidget(c, p, key, in, false)
			}),
		})
		a.win.Invalidate()
	})
	t.Cleanup(func() {
		mygo.RunOnMain(func() {
			if w := a.bpg().widgets[key]; w != nil {
				w.destroy()
			}
			a.win.Close()
		})
	})

	check := func(stage string, wantZoom float64, height float32) *mygo.WebView {
		t.Helper()
		var viewport any
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			var view *mygo.WebView
			mygo.RunOnMain(func() {
				st := a.bpg()
				if w := st.widgets[key]; w != nil && w.loaded && w.height == height && st.heights[key] == height {
					view = w.view
				}
			})
			if view == nil || view.Page().ZoomFactor() != wantZoom {
				continue
			}
			// Windows ARM64 implements MyGo's page zoom with root CSS zoom.
			viewport, _ = view.Page().Eval(`return innerHeight / (parseFloat(getComputedStyle(document.documentElement).zoom) || 1)`)
			if h, ok := viewport.(float64); ok && math.Abs(h-float64(height)) <= 2 {
				return view
			}
		}
		t.Fatalf("%s: page did not reach zoom %g with viewport and cached height %g CSS px (last viewport %v)", stage, wantZoom, height, viewport)
		return nil
	}

	view := check("opened at 175%", 1.75, 383) // 375 CSS px plus the widget's 8px allowance
	a.win.Update(func() { zoom = 1 })
	if check("reset to 100%", 1, 383) != view {
		t.Fatal("zoom reset replaced the open web view")
	}
	a.win.Update(func() { zoom = 1.75 })
	if check("zoomed the open page", 1.75, 383) != view {
		t.Fatal("zooming replaced the open web view")
	}
	a.win.Update(func() { in.html = `<div style="height:400px">Reloaded card</div>` })
	if check("reloaded at 175%", 1.75, 408) != view {
		t.Fatal("reloading replaced the open web view")
	}
	a.win.Update(func() {
		st := a.bpg()
		st.widgets[key].destroy()
		delete(st.widgets, key)
	})
	if check("reopened after release", 1.75, 408) == view {
		t.Fatal("reopening reused the released web view")
	}
}
