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
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() { a.hdMachExplorer(c, a.palette(c), m) })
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
