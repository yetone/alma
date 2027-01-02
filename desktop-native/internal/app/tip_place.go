package app

import "github.com/egoist/mygo/ui"

// tipAnchorProxy is a window-space box where the anchor sat last frame.
// AttachTo through a scroller misplaces or drops tooltips; the proxy does not.
func tipAnchorProxy(c *ui.Context, anchor ui.Element) ui.Element {
	r := anchor.Bounds()
	if r.W <= 0 || r.H <= 0 {
		return anchor
	}
	return ui.Box(c).Absolute().Left(r.X).Top(r.Y).Size(r.W, r.H).PassThrough()
}