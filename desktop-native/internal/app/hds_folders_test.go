package app

import (
	"bytes"
	"context"
	"image/png"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func hdsFoldersFrames(tt *ui.Tester, n int) {
	for i := 0; i < n; i++ {
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
	}
}

func hdsFoldersShot(t *testing.T, tt *ui.Tester, name string) {
	dir := os.Getenv("HDS_SHOTS")
	if dir == "" {
		return
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, tt.Image())
	if err := os.WriteFile(dir+"/"+name+".png", buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The workspace's Folders dialog lists its folders; Enter adds the one
// typed, the trash button takes one away.
func TestHdsFoldersDialog(t *testing.T) {
	a := &App{ctx: context.Background()}
	sel := hdsSel{Store: &herdr.Store{}}
	a.hdsOpenFolders("", herdr.Workspace{ID: "w1", Label: "alma", ExtraDirs: []string{"/work/api"}})
	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).FillWidth().FillHeight().Background(p.Background)
		a.hdsFoldersDialog(c, p, sel)
	}, 640, 420)
	hdsFoldersFrames(tt, 30)
	if !tt.HasText("/work/api") {
		t.Fatalf("folder not listed: %v", tt.Texts())
	}
	tt.Type("/work/docs")
	tt.Key(0, ui.KeyEnter)
	hdsFoldersFrames(tt, 5)
	if got := a.hds.folders.dirs; !slices.Equal(got, []string{"/work/api", "/work/docs"}) {
		t.Fatalf("after Enter: %v", got)
	}
	if a.hds.folders.in != "" {
		t.Fatalf("field kept %q", a.hds.folders.in)
	}
	hdsFoldersShot(t, tt, "herdr-folders")
	if err := tt.Click("Remove"); err != nil {
		t.Fatal(err)
	}
	hdsFoldersFrames(tt, 5)
	if got := a.hds.folders.dirs; !slices.Equal(got, []string{"/work/docs"}) {
		t.Fatalf("after Remove: %v", got)
	}
	if got := hdsDirsWithTyped([]string{"/a"}, " /b "); !slices.Equal(got, []string{"/a", "/b"}) {
		t.Fatalf("typed: %v", got)
	}
}

// The new-workspace dialog keeps more folders behind a quiet button.
func TestHdsNewWorkspaceMoreFolders(t *testing.T) {
	a := &App{ctx: context.Background()}
	sel := hdsSel{Store: &herdr.Store{}}
	a.hdsOpenNewWorkspace(sel)
	p := theme.Light()
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).FillWidth().FillHeight().Background(p.Background)
		a.hdsNewWorkspaceDialog(c, p, sel)
	}, 640, 640)
	hdsFoldersFrames(tt, 30)
	hdsFoldersShot(t, tt, "herdr-newws-closed")
	if err := tt.Click("More folders"); err != nil {
		t.Fatal(err)
	}
	hdsFoldersFrames(tt, 5)
	if !a.hds.newWsDirsOpen {
		t.Fatal("More folders did not open")
	}
	a.hds.newWsDirs = []string{"/Users/me/projects/api"}
	hdsFoldersFrames(tt, 5)
	if !tt.HasText("/Users/me/projects/api") {
		t.Fatalf("folder not listed: %v", tt.Texts())
	}
	hdsFoldersShot(t, tt, "herdr-newws-open")
}

// The project card's More folders lists the project's other folders.
func TestPjFoldersSection(t *testing.T) {
	a := &App{ctx: context.Background()}
	paths := `["/work/api","/work/docs"]`
	ws := &api.Workspace{ID: "w1", Path: "/work/app", AdditionalPaths: &paths}
	if got := ws.Folders(); !slices.Equal(got, []string{"/work/api", "/work/docs"}) {
		t.Fatalf("Folders: %v", got)
	}
	for _, dark := range []bool{false, true} {
		p, name := theme.Light(), "light"
		if dark {
			p, name = theme.Dark(), "dark"
		}
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).FillWidth().FillHeight().Padding(26).Background(p.Background).Children(func() {
				a.pjFoldersSection(c, p, ws)
			})
		}, 480, 200)
		hdsFoldersFrames(tt, 30)
		for _, s := range []string{"/work/api", "/work/docs", "Add folder"} {
			if !tt.HasText(s) {
				t.Fatalf("%q missing: %v", s, tt.Texts())
			}
		}
		hdsFoldersShot(t, tt, "project-folders-"+name)
	}
}
