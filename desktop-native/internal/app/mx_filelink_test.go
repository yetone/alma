package app

import (
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// A Markdown link naming a file opens it (T3Code #37064); other links
// don't pass for files.
func TestMxFileLinkPath(t *testing.T) {
	for in, want := range map[string]string{
		"file:///Users/me/report.pdf":       "/Users/me/report.pdf",
		"file:///Users/me/My%20Report.pdf":  "/Users/me/My Report.pdf",
		"file:///tmp/A%20B c.md#L10-L20":    "/tmp/A B c.md",
		"file://localhost/tmp/a.txt":        "/tmp/a.txt",
		"file:///Users/me/lab/README.md#L7": "/Users/me/lab/README.md",
		"file:///Users/me/a.go#L10-L20":     "/Users/me/a.go",
		"file:///Users/me/a.go?plain=1#L3":  "/Users/me/a.go",
		"file:///Users/me/C%23%20notes.md":  "/Users/me/C# notes.md",
		"file:///C:/work/a.go":              "C:/work/a.go",
		"src/app.ts":                        "src/app.ts",
		"./notes.md:12":                     "./notes.md:12",
		"src/app.ts#L40":                    "src/app.ts",
		"/tmp/out/report.pdf":               "/tmp/out/report.pdf",
		"https://example.com/a.pdf":         "",
		"javascript:alert(1)":               "",
		"tel:12345":                         "",
		"README":                            "",
		"#heading":                          "",
		"vscode://file/x.ts":                "",
	} {
		if got := mxFileLinkPath(in); got != want {
			t.Errorf("mxFileLinkPath(%q) = %q, want %q", in, got, want)
		}
	}
}

// A link to a folder on this computer opens the folder; before, a click
// did nothing and Open Link handed the bare path to the system, which
// macOS refused with error -50 (Discord: Lifesign).
func TestMxDirLink(t *testing.T) {
	home, _ := os.UserHomeDir()
	for in, want := range map[string]string{
		"/Users/me/sessions":              "/Users/me/sessions",
		"file:///Users/me/My%20Sessions/": "/Users/me/My Sessions/",
		"file:///tmp/A%20B c（资料）/":        "/tmp/A B c（资料）/",
		"file:///tmp/A%2520 B%23C#L3":     "/tmp/A%20 B#C",
		"file://localhost/tmp/x":          "/tmp/x",
		"file:///C:/work":                 "C:/work",
		"~/sessions":                      filepath.Join(home, "sessions"),
		"sessions/today":                  "",
		"https://example.com/a":           "",
		"vscode://file/x":                 "",
		"":                                "",
	} {
		if got := mxDirLinkCandidate(in); got != want {
			t.Errorf("mxDirLinkCandidate(%q) = %q, want %q", in, got, want)
		}
	}

	a := &App{}
	dir := t.TempDir()
	file := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := a.mxLocalDirLink(dir); got != dir {
		t.Errorf("mxLocalDirLink(dir) = %q, want %q", got, dir)
	}
	if got := a.mxLocalDirLink("file://" + dir + "/"); got != dir+"/" {
		t.Errorf("mxLocalDirLink(file URL) = %q, want %q", got, dir+"/")
	}
	if got := a.mxLocalDirLink(file); got != "" {
		t.Errorf("a file is no folder link: %q", got)
	}
	if got := a.mxLocalDirLink(filepath.Join(dir, "missing")); got != "" {
		t.Errorf("a missing folder is no folder link: %q", got)
	}

	var opened string
	mxOpenDirHook = func(p string) { opened = p }
	defer func() { mxOpenDirHook = nil }()
	items := mxDirLinkMenu(dir)
	if len(items) != 2 {
		t.Fatalf("menu = %d items, want 2", len(items))
	}
	items[0].Run()
	if opened != dir {
		t.Errorf("menu opened %q, want %q", opened, dir)
	}
}

// Click and copy the targets delivered by the reply's Markdown view.
func TestMxReplyFileLinkSpaces(t *testing.T) {
	for _, mode := range []string{"desktop", "web"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
			prevLang := i18n.Language()
			i18n.SetLanguage("en")
			t.Cleanup(func() { i18n.SetLanguage(prevLang) })
			a := New()
			t.Cleanup(a.Close)
			s := a.artS()
			const dir = "My Files（资料）"
			const file = dir + "/季度 报告 (2).md"
			s.wsID, s.wsPath = "ws", filepath.ToSlash(t.TempDir())
			s.files.loaded = true
			s.files.tree = []*api.ArtFileNode{
				{Path: dir, Type: "directory", Children: []*api.ArtFileNode{{Path: file, Type: "file"}}},
			}
			if mode == "web" {
				withWebFileUI(t) // The browser only knows the server's tree.
			} else {
				leadLinksWrite(t, filepath.Join(s.wsPath, file))
			}
			_, copied := brLinkHooks(t)
			var opened string
			prevApp, prevOpen := menusApp, mxOpenDirHook
			menusApp, mxOpenDirHook = a, func(p string) { opened = p }
			t.Cleanup(func() { menusApp, mxOpenDirHook = prevApp, prevOpen })
			base := "file:///" + strings.TrimPrefix(s.wsPath, "/") + "/My Files（资料）"
			src := "[Folder](" + base + ")\n\n[Report](" + base + "/季度%20报告 (2).md#L10-L20)"
			tt := ui.NewTester(func(c *ui.Context) {
				md := a.msgMarkdown(a.palette(c))
				markdown.View(c, src, &md.prose)
			}, 600, 400)
			tt.Frame()
			for _, tc := range []struct{ label, path string }{{"Report", file}, {"Folder", dir}} {
				r, ok := tt.Find(tc.label)
				if !ok {
					t.Fatalf("no %q, rendered %q", tc.label, tt.Texts())
				}
				// Find returns the whole paragraph. The link starts at its left edge.
				x, y := r.X+5, r.Y+r.H/2
				tt.ClickAt(x, y)
				tt.Frame()
				a.artOpenPending(s)
				abs := s.wsPath + "/" + tc.path
				switch {
				case tc.path == file && s.files.selected != file:
					t.Errorf("selected %q, want %q", s.files.selected, file)
				case tc.path == dir && mode == "desktop" && opened != abs:
					t.Errorf("opened %q, want %q", opened, abs)
				case tc.path == dir && mode == "web" && (s.files.selected != dir || !s.files.expanded[dir]):
					t.Errorf("folder not revealed: selected %q, expanded %v", s.files.selected, s.files.expanded)
				}
				tt.RightClickAt(x, y)
				tt.Frame()
				if mode == "web" && slices.Contains(tt.Menu(), "Download file") != (tc.path == file) {
					t.Errorf("%s menu = %v", tc.label, tt.Menu())
				}
				if err := tt.ChooseMenuItem("Copy path"); err != nil {
					t.Fatalf("%v: %v", err, tt.Menu())
				}
				if len(*copied) == 0 || filepath.ToSlash((*copied)[len(*copied)-1]) != abs {
					t.Errorf("copied %q, want %q", *copied, abs)
				}
				tt.Frame()
			}
		})
	}
}

func TestMxWebFileLinkRootAndExternal(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	withWebFileUI(t)
	a := New()
	t.Cleanup(a.Close)
	s := a.artS()
	s.wsID, s.wsPath = "ws", "/srv/My Project"
	s.files.loaded, s.explorerCollapsed = true, true
	md := a.msgState()
	a.mxMdOptions(nil, md)
	md.prose.OnLinkClick("file:///srv/My Project/", 0)
	if !s.open || s.tab != artTabFiles || s.explorerCollapsed || s.files.pending != "" {
		t.Fatal("workspace link should show the file tree")
	}
	md.prose.OnLinkClick("file:///srv/Other%20Files/报告 (2).md#L10-L20", 0)
	a.artOpenPending(s)
	if got, want := s.files.selected, "/srv/Other Files/报告 (2).md"; got != want {
		t.Fatalf("external target = %q, want %q", got, want)
	}
}

func TestMxReplyImageSpaces(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(dir, "prefs.json"))
	jpg := makeTestJPEG(t, 96, 64, color.RGBA{B: 255, A: 255})
	if err := os.WriteFile(filepath.Join(dir, "图 1 (2).jpg"), jpg, 0o600); err != nil {
		t.Fatal(err)
	}
	dest := "file:///" + strings.TrimPrefix(filepath.ToSlash(dir), "/") + "/图%201 (2).jpg#L10-L20"
	src := "![图](" + dest + ")"
	in := parser.Parse(src).Inlines(1)
	if !msgImagesOnly(in) {
		t.Fatalf("expected an image: %+v", in)
	}
	b, err := msgFetchImage(t.Context(), nil, in[0].Dest, "")
	if err != nil {
		t.Fatal(err)
	}
	img, err := ui.DecodeImage(b)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	t.Cleanup(a.Close)
	a.msgState().media.pics = map[string]*cvTeamPic{dest: {src: img, data: b}}
	prev := msgOpenLightboxWindow
	t.Cleanup(func() { msgOpenLightboxWindow = prev })
	var opened []string
	msgOpenLightboxWindow = func(_ *App, imgs []api.GwImage, index int, _ bool) bool {
		opened = append(opened, imgs[index].URL)
		return true
	}
	tt := ui.NewTester(func(c *ui.Context) {
		markdown.View(c, src, &a.msgMarkdown(a.palette(c)).prose)
	}, 600, 400)
	tt.Frame()
	if err := tt.Click("Image"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.RightClick("Image"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem(i18n.T("chat.imageMenu.openImage", "Open Image")); err != nil {
		t.Fatalf("%v: %v", err, tt.Menu())
	}
	tt.Frame()
	if !slices.Equal(opened, []string{dest, dest}) {
		t.Fatalf("image click and menu opened %q", opened)
	}
}
