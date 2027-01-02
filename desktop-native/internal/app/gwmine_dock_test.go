package app

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

// The Windows report (0.4.501, 1280/1362/2560 wide): with the dock open,
// its tab bar ran under the window's min/max/close cluster at the top
// right, hiding minimize and maximize. ArtifactSidebar.tsx pads the tab
// bar by windowChromeRightPadding (6.5rem) off macOS; so does the dock.
func TestDockTabBarClearsWindowControls(t *testing.T) {
	defer func(g string) { gwmGOOS = g }(gwmGOOS)
	for _, goos := range []string{"windows", "linux", "darwin"} {
		for _, w := range []int{1280, 1362, 2560} {
			for _, sidebar := range []bool{true, false} {
				name := fmt.Sprintf("%s-%d-sidebar=%v", goos, w, sidebar)
				t.Run(name, func(t *testing.T) {
					gwmGOOS = goos
					a, tt := narrowApp(t, w, true)
					a.sidebarShown = sidebar
					for i := 0; i < 4; i++ {
						tt.Advance(500e6)
						tt.Frame()
					}
					dockShot(t, tt, name)
					fill := narrowFind(t, tt, a.artFillLabel(false))
					closes := tt.FindAll("Close")
					if goos == "darwin" {
						// No controls there: the bar keeps its 9.75 px-3 end.
						if _, ok := tt.Find("Minimize"); ok {
							t.Fatal("window controls drawn on macOS")
						}
						if r := closes[len(closes)-1]; float32(w)-(r.X+r.W) > 12 {
							t.Errorf("dock Close %+v moved off the window's right edge on macOS", r)
						}
						return
					}
					min := narrowFind(t, tt, "Minimize")
					// The dock's own Close precedes the window's in the tree.
					if len(closes) < 2 {
						t.Fatalf("want the dock's and the window's Close, got %+v", closes)
					}
					dockClose := closes[0]
					for _, r := range []ui.Rect{fill, dockClose} {
						if r.X+r.W > min.X {
							t.Errorf("dock header button %+v runs under the window controls from x=%.1f", r, min.X)
						}
					}
					for _, tab := range []string{"Files", "Changes", "Terminal"} {
						if r, ok := tt.Find(tab); ok && r.X+r.W > min.X {
							t.Errorf("tab %q %+v runs under the window controls from x=%.1f", tab, r, min.X)
						}
					}
				})
			}
		}
	}
}

// dockShot writes the top-right corner to $ALMA_DOCK_SHOTS when set.
func dockShot(t *testing.T, tt *ui.Tester, name string) {
	dir := os.Getenv("ALMA_DOCK_SHOTS")
	if dir == "" {
		return
	}
	img := tt.Image()
	b := img.Bounds()
	r := image.Rect(max(b.Min.X, b.Max.X-520), b.Min.Y, b.Max.X, b.Min.Y+80)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img.SubImage(r)); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, name+".png"), buf.Bytes(), 0o644)
}
