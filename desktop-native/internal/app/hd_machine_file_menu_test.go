package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// A file of a chat on another machine has the menu its rows lacked
// (#1764): mentioned in the chat by the path the agent there reads, or
// copied.
func TestHdMachineFileMenu(t *testing.T) {
	a := artConvApp(t)
	a.current, a.cv.page = "", "/agents"
	sel := &hdcSel{HostID: "local", Pane: herdr.ChatPane{ID: "p1", Cwd: "/srv/app"}, Machine: "mac2"}
	hdcTestSelect = func(*App) *hdcSel { return sel }
	t.Cleanup(func() { hdcTestSelect = nil })
	m := &hdMachSt{owner: artHdOwnerOf(sel), machine: "mac2", root: "/srv/app", open: map[string]bool{"/srv/app/src": true},
		dirs: map[string]*hdMachDir{
			"/srv/app":     {entries: []api.HerdrMachineEntry{{Name: "src", Dir: true}, {Name: "README.md"}}},
			"/srv/app/src": {entries: []api.HerdrMachineEntry{{Name: "main.go"}}},
		}}
	s := &artState{hdMach: m}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() { a.hdMachExplorer(c, a.palette(c), s) })
	}, 320, 400)
	mdSettle(tt)
	pick := func(row, item string) {
		t.Helper()
		if err := tt.RightClick(row); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.ChooseMenuItem(item); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	d := a.hdcSt().draft("local:p1")
	d.text = "look at"
	pick("main.go", i18n.T("references.actions.referenceFile", "Mention in chat"))
	if d.text != "look at @src/main.go " || !d.focus {
		t.Fatalf("draft %q, focus %v", d.text, d.focus)
	}
	d.text = ""
	pick("src", i18n.T("references.actions.referenceFile", "Mention in chat"))
	if d.text != "@src/ " {
		t.Fatalf("draft %q", d.text)
	}
	pick("main.go", i18n.T("fileExplorer.contextMenu.copyRelativePath", "Copy Relative Path"))
	if got := tt.Clipboard(); got != "src/main.go" {
		t.Fatalf("copied %q", got)
	}
	pick("main.go", i18n.T("fileExplorer.contextMenu.copyAbsolutePath", "Copy Absolute Path"))
	if got := tt.Clipboard(); got != "/srv/app/src/main.go" {
		t.Fatalf("copied %q", got)
	}
}

// Filtering the machine tree should reveal a match in a closed directory
// without listing an unopened sibling or changing the unfiltered tree.
func TestHdMachineFileFilter(t *testing.T) {
	a := artConvApp(t)
	m := &hdMachSt{machine: "mac2", root: "/srv/app", open: map[string]bool{"/srv/app/docs": true},
		dirs: map[string]*hdMachDir{
			"/srv/app":      {entries: []api.HerdrMachineEntry{{Name: "docs", Dir: true}, {Name: "src", Dir: true}, {Name: "vendor", Dir: true}}},
			"/srv/app/docs": {entries: []api.HerdrMachineEntry{{Name: "main.md"}}},
			"/srv/app/src":  {entries: []api.HerdrMachineEntry{{Name: "main.go"}, {Name: "other.go"}}},
		}}
	s := &artState{hdMach: m, tab: artTabFiles}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() { a.hdMachFiles(c, a.palette(c), s) })
	}, 600, 360)
	check := func(label string, want bool) {
		t.Helper()
		if _, ok := tt.Find(label); ok != want {
			t.Fatalf("%q visible = %v, want %v (query %q)", label, ok, want, s.files.query)
		}
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		mdSettle(tt)
	}
	mdSettle(tt)
	check("main.md", true)
	check("main.go", false)
	click(i18n.T("fileExplorer.filter", "Filter files"))
	tt.Type("SRC\\main .go")
	mdSettle(tt)
	check("src", true)
	check("main.go", true)
	check("other.go", false)
	check("docs", false)
	if m.dirs["/srv/app/vendor"] != nil {
		t.Fatal("filtering listed an unopened folder")
	}
	tt.Key(0, ui.KeyEscape)
	mdSettle(tt)
	check("main.md", true)
	tt.Type("srv/app")
	mdSettle(tt)
	check(i18n.T("fileExplorer.noMatches", "No files match"), true)
	tt.Key(0, ui.KeyEscape)
	mdSettle(tt)
	tt.Type("main.go")
	mdSettle(tt)
	check("main.go", true)
	click("src")
	check("main.go", false)
	click("src")
	check("main.go", true)
	click(i18n.T("fileExplorer.clearFilter", "Clear filter"))
	check("main.go", false)
	check("main.md", true)
	check("vendor", true)
}
