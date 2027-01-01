package app

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

func withWebFileUI(t *testing.T) *[]struct{ url, name string } {
	t.Helper()
	prevUI := webFileUI
	prevHook := webDownloadURLHook
	var got []struct{ url, name string }
	webFileUI = true
	webDownloadURLHook = func(u, name string) {
		got = append(got, struct{ url, name string }{url: u, name: name})
	}
	t.Cleanup(func() {
		webFileUI = prevUI
		webDownloadURLHook = prevHook
	})
	return &got
}

func TestWebWorkspaceDownloadURL(t *testing.T) {
	cl := api.NewClient("http://host:39761")

	// Workspace-relative path uses workspace files-binary route with ?download=1.
	href, name := webWorkspaceDownloadURL(cl, "ws-1", "/srv/proj", "docs/报告.md")
	if href != "http://host:39761/api/workspaces/ws-1/files-binary/docs/%E6%8A%A5%E5%91%8A.md?download=1" || name != "报告.md" {
		t.Fatalf("rel: got (%q, %q)", href, name)
	}

	// Absolute path inside workspace maps to workspace files-binary route (works for SSH remote workspaces too).
	href, name = webWorkspaceDownloadURL(cl, "ws-1", "/srv/proj", "/srv/proj/out/chart.png")
	if href != "http://host:39761/api/workspaces/ws-1/files-binary/out/chart.png?download=1" || name != "chart.png" {
		t.Fatalf("abs-in-ws: got (%q, %q)", href, name)
	}

	// Absolute path outside workspace falls back to files-abs-binary with &download=1.
	href, name = webWorkspaceDownloadURL(cl, "ws-1", "/srv/proj", "/tmp/report.md")
	if href != "http://host:39761/api/files-abs-binary?path=%2Ftmp%2Freport.md&download=1" || name != "report.md" {
		t.Fatalf("abs-out-ws: got (%q, %q)", href, name)
	}

	// Relative path with no workspace returns empty.
	if href, _ := webWorkspaceDownloadURL(cl, "", "", "relative.md"); href != "" {
		t.Fatalf("rel without ws = %q, want empty", href)
	}
}

func TestWebFileCardContextMenuHasDownloadNotDesktopActions(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage("en") })

	dls := withWebFileUI(t)
	a := New()
	a.client = api.NewClient("http://srv:39761")
	s := a.artS()
	s.wsID, s.wsPath = "ws-1", "/srv/proj"

	res := msgResource{typ: "file", path: "/srv/proj/notes.md", title: "notes.md"}
	tt := ui.NewTester(func(c *ui.Context) {
		p := a.palette(c)
		ui.Column(c).Fill().Padding(8).Children(func() {
			a.replyFiles(c, p, []replyFile{a.w5ReplyFile(c, p, res, "/srv/proj")})
		})
	}, 420, 120)
	tt.Frame()

	// Right-click the file resource card.
	tt.RightClick("Open notes.md")
	tt.Frame()
	items := tt.Menu()
	has := func(want string) bool {
		for _, it := range items {
			if it == want {
				return true
			}
		}
		return false
	}
	if !has("Preview in sidebar") {
		t.Fatalf("web file card menu missing Preview in sidebar: %v", items)
	}
	if !has("Download file") {
		t.Fatalf("web file card menu missing Download file: %v", items)
	}
	if !has("Copy path") {
		t.Fatalf("web file card menu missing Copy path: %v", items)
	}
	if has("Open in default app") || has("Show in Finder") || has("Show in File Explorer") {
		t.Fatalf("web file card menu must not expose desktop-only items: %v", items)
	}

	if err := tt.ChooseMenuItem("Download file"); err != nil {
		t.Fatalf("ChooseMenuItem(Download file): %v", err)
	}
	tt.Frame()
	if len(*dls) != 1 || (*dls)[0].name != "notes.md" || (*dls)[0].url != "http://srv:39761/api/workspaces/ws-1/files-binary/notes.md?download=1" {
		t.Fatalf("downloads = %+v", *dls)
	}
}

func TestWebFileRefAndPreviewAndExplorerDownload(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage("en") })

	dls := withWebFileUI(t)
	a := New()
	a.client = api.NewClient("http://srv:39761")
	s := a.artS()
	s.wsID, s.wsPath = "ws-1", "/srv/proj"
	s.files.tree = []*api.ArtFileNode{
		{Name: "README.md", Path: "README.md", Type: "file"},
		{Name: "src", Path: "src", Type: "directory"},
	}

	// 1. Inline file ref menu in Alma chat.
	items, ok := a.tsFileRefMenu(tsFileRefScheme + "README.md")
	if !ok {
		t.Fatalf("tsFileRefMenu returned ok=false")
	}
	var labels []string
	var dlRun func()
	for _, it := range items {
		labels = append(labels, it.Label)
		if it.Label == "Download file" {
			dlRun = it.Run
		}
	}
	if dlRun == nil {
		t.Fatalf("tsFileRefMenu missing Download file: %v", labels)
	}
	for _, bad := range []string{"Open in default app", "Show in Finder", "Show in File Explorer", "Show in Folder"} {
		for _, l := range labels {
			if l == bad {
				t.Fatalf("tsFileRefMenu contains desktop-only %q: %v", bad, labels)
			}
		}
	}
	dlRun()
	if len(*dls) != 1 || (*dls)[0].url != "http://srv:39761/api/workspaces/ws-1/files-binary/README.md?download=1" {
		t.Fatalf("tsFileRefMenu download = %+v", *dls)
	}

	// 2. Herdr file link menu.
	hItems := a.hdcFileMenuItems("/tmp/out.md", 0, 0)
	var hLabels []string
	var hDl func()
	for _, it := range hItems {
		hLabels = append(hLabels, it.Label)
		if it.Label == "Download file" {
			hDl = it.Run
		}
	}
	if hDl == nil {
		t.Fatalf("hdcFileMenuItems missing Download file: %v", hLabels)
	}
	for _, bad := range []string{"Open in default app", "Show in Finder", "Show in File Explorer", "Show in Folder"} {
		for _, l := range hLabels {
			if l == bad {
				t.Fatalf("hdcFileMenuItems contains desktop-only %q: %v", bad, hLabels)
			}
		}
	}
	hDl()
	if len(*dls) != 2 || (*dls)[1].url != "http://srv:39761/api/files-abs-binary?path=%2Ftmp%2Fout.md&download=1" {
		t.Fatalf("hdcFileMenuItems download = %+v", *dls)
	}

	// 3. Preview header replaces Reveal with Download file.
	if a.artCanReveal(s) {
		t.Fatalf("artCanReveal must be false in webFileUI")
	}
	s.files.view = artFileView{
		path:    "README.md",
		kind:    artKindText,
		content: &api.ArtFileContent{Content: "# hi", Language: "markdown", Path: "README.md"},
	}
	tt := ui.NewTester(func(c *ui.Context) {
		p := a.palette(c)
		ui.Column(c).Fill().Children(func() { a.artPreviewHeader(c, p, s) })
	}, 600, 60)
	tt.Frame()
	if _, ok := tt.Find(artRevealLabel()); ok {
		t.Fatalf("preview header must hide %q in webFileUI", artRevealLabel())
	}
	if _, ok := tt.Find("Download file"); !ok {
		t.Fatalf("preview header must show Download file in webFileUI")
	}
	tt.Click("Download file")
	tt.Frame()
	if len(*dls) != 3 || (*dls)[2].name != "README.md" {
		t.Fatalf("preview header download = %+v", *dls)
	}
}

func TestWebCmpAddPathUploadsNonImageFile(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	withWebFileUI(t)

	var uploaded atomic.Int32
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/attachments/file" {
			b, _ := io.ReadAll(r.Body)
			gotBody = string(b)
			uploaded.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"filePath":"/srv/attachments/spec.md","filename":"spec.md","size":11}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	tmp := filepath.Join(t.TempDir(), "spec.md")
	if err := os.WriteFile(tmp, []byte("# web file\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	a := New()
	a.client = api.NewClient(srv.URL)
	a.cmpAddPath("t1", tmp)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		atts := a.cmp.atts["t1"]
		if len(atts) == 1 && !atts[0].uploading && atts[0].filePath == "/srv/attachments/spec.md" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	atts := a.cmp.atts["t1"]
	if uploaded.Load() != 1 || len(atts) != 1 || atts[0].filePath != "/srv/attachments/spec.md" || gotBody != "# web file\n" {
		t.Fatalf("web cmpAddPath upload failed: count=%d body=%q atts=%+v", uploaded.Load(), gotBody, atts)
	}
	if strings.HasPrefix(atts[0].filePath, "/mygo-drop/") {
		t.Fatalf("web attachment leaked virtual path: %q", atts[0].filePath)
	}
}
