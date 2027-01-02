package app

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// The message count of the title row is hidden in a row too narrow for it.
// Its width is worked out then, and that came out a pixel short: in a row
// within that pixel the count came back, did not fit, hid again, several
// times a frame, and the row flickered till the window was resized (#1419).
// At every width the row settles.
func TestTitleCountSettles(t *testing.T) {
	prev := i18n.Language()
	i18n.SetLanguage("zh")
	defer i18n.SetLanguage(prev)
	defer func(g string) { gwmGOOS = g }(gwmGOOS)
	gwmGOOS = "darwin"
	a, ts := liveApp()
	ws := "w1"
	a.threads[0].Title, a.threads[0].WorkspaceID = "构建镜像失败的原因", &ws
	ts.data.Thread = a.threads[0]
	a.sb.workspaces = []api.Workspace{{ID: ws, Name: "sonic", Path: "/home/u/sonic"}}
	a.sb.wsAsked = true
	a.cv.ws = map[string]*cvWorkspace{ws: {loaded: true, w: &api.CVWorkspace{ID: ws, Name: "sonic", Path: "/home/u/sonic"}}}
	ts.data.Messages = nil
	for i := 0; i < 8; i++ {
		ts.data.Messages = append(ts.data.Messages, mustMsg(fmt.Sprint("m", i), []string{"user", "assistant"}[i%2], "第几条", i))
	}
	a.sidebarShown = true
	// A frame is built again as long as something in it asks for that, so
	// what shows at its end can be the same while it never settles: the
	// level is looked at after every build.
	var levels []int
	tt := ui.NewTester(func(c *ui.Context) {
		a.View(c)
		levels = append(levels, a.cv.stripMeta.level)
	}, 1100, 800)
	a.apOpenArtifact(apArtifact{id: "art-1", typ: "code", title: "D", lang: "mermaid", content: "graph TD;A-->B"})
	at := func(w float32, frames int) int {
		a.apS().width = w
		for i := 0; i < frames; i++ {
			tt.Advance(16e6)
			tt.Frame()
		}
		return a.cv.stripMeta.level
	}
	at(300, 60) // the panel slides in
	edge := float32(0)
	for w := float32(300); w <= 760; w += 8 { // where the count goes
		if at(w, 20) != tbMetaFull {
			edge = w
			break
		}
	}
	if edge <= 300 {
		t.Fatalf("no panel width hides the count (edge %v): %+v", edge, a.cv.stripMeta)
	}
	at(edge-10, 40)
	for _, step := range []float32{.25, -.25} { // dragged wider over it, then back
		for w := edge - 10*step/.25; (w-edge)*step <= 2*.25; w += step {
			at(w, 20)
			levels = levels[:0]
			level := at(w, 3)
			for _, l := range levels {
				if l != level {
					t.Fatalf("a panel %v wide: the count comes and goes (levels %v)", w, levels)
				}
			}
		}
	}
}
