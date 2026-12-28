package app

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestDefaultAppFileLinks(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	ws := t.TempDir()
	note := leadLinksWrite(t, filepath.Join(ws, "a note.md"))
	pdf := leadLinksWrite(t, filepath.Join(ws, "manual.pdf"))
	img := leadLinksWrite(t, filepath.Join(ws, "photo.PNG"))
	page := leadLinksWrite(t, filepath.Join(ws, "index.html"))
	a := New()
	s := a.artS()
	s.wsPath, s.wsID, s.threadID = ws, "ws", "thread"
	var opened []string
	prev := fileOpenPath
	t.Cleanup(func() { fileOpenPath = prev })
	fileOpenPath = func(path string) error {
		opened = append(opened, filepath.Clean(path))
		return nil
	}
	var msg msgUIState
	a.mxMdOptions(nil, &msg)
	click := msg.prose.OnLinkClick
	click("manual.pdf", 0)
	if s.files.selected != "manual.pdf" || len(opened) != 0 {
		t.Fatalf("default selected %q, opened %v", s.files.selected, opened)
	}
	s.files.selected = ""
	a.settingsTree = map[string]any{"chat": map[string]any{"openFileLinksInDefaultApp": true}}
	click((&url.URL{Scheme: "file", Path: filepath.ToSlash(note), Fragment: "L2"}).String(), 0)
	click("manual.pdf", 0)
	a.tsClickFileRef("photo.PNG:3")
	var user markdown.Options
	a.w4UserLinkOptions(&theme.Palette{}, &user)
	user.OnLinkClick(w4PathScheme+url.PathEscape(page), 0)
	if !slices.Equal(opened, []string{note, pdf, img, page}) || s.files.selected != "" {
		t.Fatalf("opened %v, selected %q", opened, s.files.selected)
	}
	menu, ok := a.tsFileRefMenu("manual.pdf")
	if !ok {
		t.Fatal("missing file menu")
	}
	menu[0].Run()
	if s.files.selected != "manual.pdf" || len(opened) != 4 {
		t.Fatalf("explicit preview selected %q, opened %v", s.files.selected, opened)
	}
	s.wsRemoteHostID = "other"
	click(pdf, 0)
	s.wsRemoteHostID = ""
	withWebFileUI(t)
	click(pdf, 0)
	if len(opened) != 4 {
		t.Fatalf("remote or web opened a local file: %v", opened)
	}
}

func TestDefaultAppHerdrLinks(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	dir := t.TempDir()
	note := leadLinksWrite(t, filepath.Join(dir, "README.md"))
	src := leadLinksWrite(t, filepath.Join(dir, "main.go"))
	exe := leadLinksWrite(t, filepath.Join(dir, "setup.exe"))
	a := New()
	a.settingsTree = map[string]any{"chat": map[string]any{"openFileLinksInDefaultApp": true}}
	prev, rev, edit, selection := fileOpenPath, fileReveal, edOpenAt, hdcTestSelect
	t.Cleanup(func() { fileOpenPath, fileReveal, edOpenAt, hdcTestSelect = prev, rev, edit, selection })
	sel := &hdcSel{HostID: "local", Pane: herdr.ChatPane{ID: "p1", Cwd: dir}}
	hdcTestSelect = func(*App) *hdcSel { return sel }
	var opened, revealed []string
	var line int
	edOpenAt = func(id, path string, l, col int) error { line = l; return nil }
	fileOpenPath = func(p string) error { opened = append(opened, p); return nil }
	fileReveal = func(p string) { revealed = append(revealed, p) }
	a.hdcOpenFileLink("README.md", 0)
	a.hdcOpenFileLink("main.go#L7", 0)
	a.hdcOpenFileLink("main.go#L9", ui.Ctrl)
	a.hdcOpenFileLink("setup.exe", 0)
	sel.Remote = true
	a.hdcOpenFileLink(note, 0)
	if !slices.Equal(opened, []string{note, src}) || !slices.Equal(revealed, []string{exe}) || line != 9 {
		t.Fatalf("opened %v, revealed %v, editor line %d", opened, revealed, line)
	}
}

func TestDefaultAppSkipsPrograms(t *testing.T) {
	a := New()
	prev := fileOpenPath
	t.Cleanup(func() { fileOpenPath = prev })
	fileOpenPath = func(p string) error { t.Fatalf("unexpected OS open of %s", p); return nil }
	dir := t.TempDir()
	for _, name := range []string{"run.rb", "run.sh", "shortcut.desktop", "run.exe", "link.lnk", "script.js", "run.cmd", "run.AppImage"} {
		a.openLocalLinkInApp(leadLinksWrite(t, filepath.Join(dir, name)))
	}
	if runtime.GOOS != "windows" {
		run := leadLinksWrite(t, filepath.Join(dir, "program.pdf"))
		if err := os.Chmod(run, 0o755); err != nil {
			t.Fatal(err)
		}
		a.openLocalLinkInApp(run)
		alias := filepath.Join(dir, "note.md")
		if err := os.Symlink(run, alias); err != nil {
			t.Fatal(err)
		}
		a.openLocalLinkInApp(alias)
	}
}

func TestDefaultAppAfterFileTreeRefresh(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	ws := t.TempDir()
	want := leadLinksWrite(t, filepath.Join(ws, "docs", "new.md"))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"files":[{"type":"file","name":"new.md","path":"docs/new.md"}]}`))
	}))
	defer server.Close()
	a := New()
	s := a.artS()
	s.wsPath, s.wsID = ws, "ws"
	a.client = api.NewClient(server.URL)
	a.settingsTree = map[string]any{"chat": map[string]any{"openFileLinksInDefaultApp": true}}
	posted := make(chan func(), 1)
	a.post = func(fn func()) { posted <- fn }
	prev := fileOpenPath
	t.Cleanup(func() { fileOpenPath = prev })
	var opened string
	fileOpenPath = func(path string) error { opened = path; return nil }
	a.tsClickFileRef("new.md")
	select {
	case fn := <-posted:
		fn()
	case <-time.After(3 * time.Second):
		t.Fatal("no tree refresh")
	}
	if filepath.Clean(opened) != want || s.files.selected != "" {
		t.Fatalf("opened %q, selected %q", opened, s.files.selected)
	}
}
