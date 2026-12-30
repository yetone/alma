package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// rcSaver stands in for the native Save dialog: it records the suggested
// path and answers the chosen one.
type rcSaver struct {
	dest  string
	asked chan string
}

func (s *rcSaver) install(t *testing.T) {
	t.Helper()
	prev := rcSaveAsk
	rcSaveAsk = func(a *App, def string) (string, error) {
		s.asked <- def
		return s.dest, nil
	}
	t.Cleanup(func() { rcSaveAsk = prev })
}

// rcPump runs posted UI updates until cond holds.
func rcPump(t *testing.T, uiCh <-chan func(), cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for the remote download")
		}
		select {
		case fn := <-uiCh:
			fn()
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// rcAsked waits for the Save dialog to be asked for its default path.
func rcAsked(t *testing.T, s *rcSaver) string {
	t.Helper()
	select {
	case v := <-s.asked:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for rcSaveAsk")
		return ""
	}
}

func rcFileIs(path, want string) bool {
	b, err := os.ReadFile(path)
	return err == nil && string(b) == want
}

func rcHasToast(a *App, title, desc string) bool {
	for _, it := range a.toasts {
		if it.title == title && it.desc == desc {
			return true
		}
	}
	return false
}

func rcHasItem(items []string, want string) bool {
	for _, it := range items {
		if it == want {
			return true
		}
	}
	return false
}

func rcMenuItem(items []ui.LinkMenuItem, label string) func() {
	for _, it := range items {
		if it.Label == label {
			return it.Run
		}
	}
	return nil
}

// rcTestFiles serves alma-server's workspace files-binary route and its
// external absolute file route from a map keyed "ws:<id>:<rel>" or
// "abs:<path>".
func rcTestFiles(t *testing.T, files map[string]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var key string
		switch {
		case r.URL.Path == "/api/files-abs-binary":
			key = "abs:" + r.URL.Query().Get("path")
		case strings.HasPrefix(r.URL.Path, "/api/workspaces/"):
			ws, rel, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/workspaces/"), "/files-binary/")
			if !ok {
				http.NotFound(w, r)
				return
			}
			key = "ws:" + ws + ":" + rel
		default:
			http.NotFound(w, r)
			return
		}
		body, ok := files[key]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// rcWriteMsg is an assistant message whose Write tool call produced path.
func rcWriteMsg(path, content string) api.Message {
	in, _ := json.Marshal(map[string]string{"file_path": path, "content": content})
	return api.Message{
		ID:        "m1",
		ThreadID:  "t1",
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Message: api.UIMessage{
			ID:   "m1",
			Role: "assistant",
			Parts: []api.Part{{
				Type: "tool-Write", ToolCallID: "call-w1", State: "output-available", Input: in,
			}},
		},
	}
}

func TestRcSanitizeSaveNameAndDefaultPath(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"a:b*c?.bat", "a_b_c_.bat"},
		{`a<b>c"d|e\f/g`, "a_b_c_d_e_f_g"},
		{"trail.  ", "trail"},
		{"  spaced.txt ", "spaced.txt"},
		{"bad\x01name", "bad_name"},
		{"", "file"},
		{".", "file"},
		{"..", "file"},
	} {
		if got := rcSanitizeSaveName(c.in); got != c.want {
			t.Errorf("rcSanitizeSaveName(%q) = %q, want %q", c.in, got, c.want)
		}
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	if got := rcDefaultSavePath("/remote/reports/q3 final: draft.pdf"); got != "q3 final_ draft.pdf" {
		t.Fatalf("default path without Downloads = %q", got)
	}
	dl := filepath.Join(home, "Downloads")
	if err := os.MkdirAll(dl, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := rcDefaultSavePath("/remote/reports/q3 final: draft.pdf"); got != filepath.Join(dl, "q3 final_ draft.pdf") {
		t.Fatalf("default path in Downloads = %q", got)
	}
	if got := rcDefaultSavePath("/remote/dir/"); got != filepath.Join(dl, "file") {
		t.Fatalf("default path for empty name = %q", got)
	}

	// A failed fetch leaves no partial file beside the destination.
	dir := t.TempDir()
	dest := filepath.Join(dir, "sub", "out.bin")
	if err := rcStreamToPath(func(tmp string) error {
		if err := os.WriteFile(tmp, []byte("partial"), 0o600); err != nil {
			return err
		}
		return os.ErrInvalid
	}, dest); err == nil {
		t.Fatal("rcStreamToPath succeeded on a failing fetch")
	}
	if entries, _ := os.ReadDir(filepath.Join(dir, "sub")); len(entries) != 0 {
		t.Fatalf("failed download left files behind: %v", entries)
	}
}

func TestRemoteDesktopDownloadAcrossCardsExplorerPreviewAndOutputs(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	t.Setenv("TMPDIR", t.TempDir())
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage("en") })

	// The "remote" computer's workspace happens to mirror a local temp dir
	// so its outputs resolve to a real absolute path in this test.
	wsDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(wsDir, "out"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "out", "report.md"), []byte("# remote report"), 0o644); err != nil {
		t.Fatal(err)
	}

	srv := rcTestFiles(t, map[string]string{
		"ws:ws-1:notes.md":        "remote notes bytes",
		"ws:ws-1:README.md":       "# remote readme",
		"ws:ws-1:out/report.md":   "# remote report",
		"ws:ws-ssh:out/report.md": "# remote report",
		"abs:/remote/loose.txt":   "loose remote bytes",
	})

	a := New()
	t.Cleanup(a.Close)
	testDockAgentsCleanup(t, a)
	a.rc.parent = New()
	a.client = api.NewClient(srv.URL)
	uiCh := make(chan func(), 16)
	a.post = func(fn func()) { uiCh <- fn }
	saver := &rcSaver{asked: make(chan string, 8)}
	saver.install(t)

	s := a.artS()
	s.wsID, s.wsPath = "ws-1", "/srv/proj"
	if !a.rcCanDownload() || !a.artCanRemoteDownload(s) {
		t.Fatalf("remote desktop must allow downloads: rc=%v art=%v", a.rcCanDownload(), a.artCanRemoteDownload(s))
	}

	// 1. End-of-turn file card: Download file sits beside the desktop
	// actions and streams the remote bytes into the chosen path.
	res := msgResource{typ: "file", path: "/srv/proj/notes.md", title: "notes.md"}
	tt := ui.NewTester(func(c *ui.Context) {
		p := a.palette(c)
		ui.Column(c).Fill().Padding(8).Children(func() { a.w5FileCard(c, p, res, "/srv/proj") })
	}, 420, 120)
	tt.Frame()
	tt.RightClick("Open notes.md")
	tt.Frame()
	items := tt.Menu()
	if !rcHasItem(items, "Download file") || !rcHasItem(items, "Open in default app") {
		t.Fatalf("remote desktop card menu = %v, want Open in default app and Download file", items)
	}
	dest := filepath.Join(t.TempDir(), "notes.md")
	saver.dest = dest
	if err := tt.ChooseMenuItem("Download file"); err != nil {
		t.Fatal(err)
	}
	if def := rcAsked(t, saver); def != rcDefaultSavePath("notes.md") {
		t.Errorf("card default save path = %q, want %q", def, rcDefaultSavePath("notes.md"))
	}
	rcPump(t, uiCh, func() bool { return rcFileIs(dest, "remote notes bytes") })
	rcPump(t, uiCh, func() bool { return rcHasToast(a, "Downloaded", "notes.md") })

	// 2. Cancel: nothing is written, no error, no .part left behind.
	toasts := len(a.toasts)
	saver.dest = ""
	tt.RightClick("Open notes.md")
	tt.Frame()
	if err := tt.ChooseMenuItem("Download file"); err != nil {
		t.Fatal(err)
	}
	_ = rcAsked(t, saver)
	time.Sleep(50 * time.Millisecond)
	for range 5 {
		select {
		case fn := <-uiCh:
			fn()
		default:
		}
	}
	if len(a.toasts) != toasts {
		t.Fatalf("canceled download changed toasts: %d -> %d", toasts, len(a.toasts))
	}
	if parts, _ := filepath.Glob(filepath.Join(filepath.Dir(dest), ".alma-dl-*.part")); len(parts) != 0 {
		t.Fatalf("canceled download left partial files: %v", parts)
	}

	// 3. Inline file reference menu in the chat.
	refItems, ok := a.tsFileRefMenu(tsFileRefScheme + "notes.md")
	if !ok {
		t.Fatal("tsFileRefMenu: not a file reference")
	}
	refDl := rcMenuItem(refItems, "Download file")
	if refDl == nil {
		t.Fatalf("tsFileRefMenu missing Download file: %+v", refItems)
	}
	dest2 := filepath.Join(t.TempDir(), "ref-notes.md")
	saver.dest = dest2
	refDl()
	rcPump(t, uiCh, func() bool { return rcFileIs(dest2, "remote notes bytes") })
	if def := rcAsked(t, saver); def != rcDefaultSavePath("notes.md") {
		t.Errorf("file ref default save path = %q", def)
	}

	// 4. File preview header: Download file button next to Reveal.
	s.files.view = artFileView{
		path:    "README.md",
		kind:    artKindText,
		content: &api.ArtFileContent{Content: "# remote readme", Language: "markdown", Path: "README.md"},
	}
	ptt := ui.NewTester(func(c *ui.Context) {
		p := a.palette(c)
		ui.Column(c).Fill().Children(func() { a.artPreviewHeader(c, p, s) })
	}, 600, 60)
	ptt.Frame()
	if _, ok := ptt.Find("Download file"); !ok {
		t.Fatalf("preview header missing Download file: %v", ptt.Texts())
	}
	dest3 := filepath.Join(t.TempDir(), "README.md")
	saver.dest = dest3
	ptt.Click("Download file")
	ptt.Frame()
	if def := rcAsked(t, saver); def != rcDefaultSavePath("README.md") {
		t.Errorf("preview default save path = %q", def)
	}
	rcPump(t, uiCh, func() bool { return rcFileIs(dest3, "# remote readme") })

	// 5. Workspace Files tree row menu.
	s.files.tree = []*api.ArtFileNode{{Name: "notes.md", Path: "notes.md", Type: "file"}}
	s.files.loaded = true
	ett := ui.NewTester(func(c *ui.Context) {
		p := a.palette(c)
		ui.Column(c).Width(260).Height(300).Children(func() { a.artTree(c, p, s) })
	}, 260, 300)
	ett.Frame()
	ett.RightClick("notes.md")
	ett.Frame()
	if menu := ett.Menu(); !rcHasItem(menu, "Download file") {
		t.Fatalf("explorer row menu missing Download file: %v", menu)
	}
	dest4 := filepath.Join(t.TempDir(), "tree-notes.md")
	saver.dest = dest4
	if err := ett.ChooseMenuItem("Download file"); err != nil {
		t.Fatal(err)
	}
	if def := rcAsked(t, saver); def != rcDefaultSavePath("notes.md") {
		t.Errorf("explorer default save path = %q", def)
	}
	rcPump(t, uiCh, func() bool { return rcFileIs(dest4, "remote notes bytes") })

	// 6. Outputs panel on a remote chat: the selected row's quick action
	// downloads the file.
	a.current = "t1"
	a.threads = []api.Thread{{ID: "t1", Title: "Remote chat"}}
	ts := a.state("t1")
	ts.data = &api.ThreadWithMessages{Thread: a.threads[0], Messages: []api.Message{rcWriteMsg("out/report.md", "# remote report")}}
	s.threadID, s.wsID, s.wsPath = "t1", "ws-1", wsDir
	ott := ui.NewTester(func(c *ui.Context) {
		p := a.palette(c)
		ui.Column(c).Width(340).Height(480).Children(func() { a.artOutputsTab(c, p, s) })
	}, 340, 480)
	ott.Frame()
	if !ott.HasText("report.md") {
		t.Fatalf("Outputs panel missing report.md: %v", ott.Texts())
	}
	if _, ok := ott.Find("Download file"); !ok {
		t.Fatalf("Outputs selected row missing Download file: %v", ott.Texts())
	}
	dest5 := filepath.Join(t.TempDir(), "report.md")
	saver.dest = dest5
	ott.Click("Download file")
	ott.Frame()
	if def := rcAsked(t, saver); def != rcDefaultSavePath("report.md") {
		t.Errorf("outputs default save path = %q", def)
	}
	rcPump(t, uiCh, func() bool { return rcFileIs(dest5, "# remote report") })
	rcPump(t, uiCh, func() bool { return rcHasToast(a, "Downloaded", "report.md") })

	// 7. SSH remote workspace on a local chat: the workspace files-binary
	// route downloads through the local server.
	sa := New()
	t.Cleanup(sa.Close)
	testDockAgentsCleanup(t, sa)
	sa.client = api.NewClient(srv.URL)
	uiCh2 := make(chan func(), 16)
	sa.post = func(fn func()) { uiCh2 <- fn }
	sa.current = "t1"
	sa.threads = []api.Thread{{ID: "t1", Title: "SSH chat"}}
	sts := sa.state("t1")
	sts.data = &api.ThreadWithMessages{Thread: sa.threads[0], Messages: []api.Message{rcWriteMsg("out/report.md", "# remote report")}}
	ss := sa.artS()
	ss.threadID, ss.wsID, ss.wsPath, ss.wsRemoteHostID = "t1", "ws-ssh", wsDir, "ssh-1"
	if sa.rcCanDownload() || !sa.artCanRemoteDownload(ss) {
		t.Fatalf("SSH workspace: rc=%v art=%v, want rc=false art=true", sa.rcCanDownload(), sa.artCanRemoteDownload(ss))
	}
	sott := ui.NewTester(func(c *ui.Context) {
		p := sa.palette(c)
		ui.Column(c).Width(340).Height(480).Children(func() { sa.artOutputsTab(c, p, ss) })
	}, 340, 480)
	sott.Frame()
	if _, ok := sott.Find("Download file"); !ok {
		t.Fatalf("SSH workspace Outputs missing Download file: %v", sott.Texts())
	}
	dest6 := filepath.Join(t.TempDir(), "ssh-report.md")
	saver.dest = dest6
	sott.Click("Download file")
	sott.Frame()
	if def := rcAsked(t, saver); def != rcDefaultSavePath("report.md") {
		t.Errorf("SSH outputs default save path = %q", def)
	}
	rcPump(t, uiCh2, func() bool { return rcFileIs(dest6, "# remote report") })

	// 8. Local chat negative control: no remote download surfaces at all.
	localDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(localDir, "report.md"), []byte("# local report"), 0o644); err != nil {
		t.Fatal(err)
	}
	la := New()
	t.Cleanup(la.Close)
	testDockAgentsCleanup(t, la)
	la.client = api.NewClient(srv.URL)
	la.current = "t1"
	la.threads = []api.Thread{{ID: "t1", Title: "Local chat"}}
	lts := la.state("t1")
	lts.data = &api.ThreadWithMessages{Thread: la.threads[0], Messages: []api.Message{rcWriteMsg("report.md", "# local report")}}
	ls := la.artS()
	ls.threadID, ls.wsID, ls.wsPath = "t1", "ws-local", localDir
	if la.rcCanDownload() || la.artCanRemoteDownload(ls) {
		t.Fatalf("local chat must not allow remote downloads")
	}
	lres := msgResource{typ: "file", path: filepath.Join(localDir, "report.md"), title: "report.md"}
	ltt := ui.NewTester(func(c *ui.Context) {
		p := la.palette(c)
		ui.Column(c).Fill().Padding(8).Children(func() { la.w5FileCard(c, p, lres, localDir) })
	}, 420, 120)
	ltt.Frame()
	ltt.RightClick("Open report.md")
	ltt.Frame()
	if menu := ltt.Menu(); rcHasItem(menu, "Download file") {
		t.Fatalf("local card menu must not offer Download file: %v", menu)
	}
	lref, ok := la.tsFileRefMenu(tsFileRefScheme + "report.md")
	if !ok {
		t.Fatal("local tsFileRefMenu: not a file reference")
	}
	if rcMenuItem(lref, "Download file") != nil {
		t.Fatalf("local file ref menu must not offer Download file: %+v", lref)
	}
	ls.files.view = artFileView{
		path:    "report.md",
		kind:    artKindText,
		content: &api.ArtFileContent{Content: "# local report", Language: "markdown", Path: "report.md"},
	}
	lptt := ui.NewTester(func(c *ui.Context) {
		p := la.palette(c)
		ui.Column(c).Fill().Children(func() { la.artPreviewHeader(c, p, ls) })
	}, 600, 60)
	lptt.Frame()
	if _, ok := lptt.Find("Download file"); ok {
		t.Fatalf("local preview header must not offer Download file")
	}
	lott := ui.NewTester(func(c *ui.Context) {
		p := la.palette(c)
		ui.Column(c).Width(340).Height(480).Children(func() { la.artOutputsTab(c, p, ls) })
	}, 340, 480)
	lott.Frame()
	if _, ok := lott.Find("Download file"); ok {
		t.Fatalf("local Outputs panel must not offer Download file: %v", lott.Texts())
	}
}

func TestRemoteDesktopDownloadHerdrCardsAndLinks(t *testing.T) {
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "ui-prefs.json"))
	t.Setenv("TMPDIR", t.TempDir())
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage("en") })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/herdr/sent", "/api/herdr/machine/read":
			_, _ = io.WriteString(w, "herdr bytes")
		case "/api/files-abs-binary":
			_, _ = io.WriteString(w, "side bytes")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	a := New()
	t.Cleanup(a.Close)
	testDockAgentsCleanup(t, a)
	a.client = api.NewClient(srv.URL)
	uiCh := make(chan func(), 16)
	a.post = func(fn func()) { uiCh <- fn }
	saver := &rcSaver{asked: make(chan string, 8)}
	saver.install(t)

	cb := herdr.NewChatBackend("hq", srv.URL)
	sel := &hdcSel{HostID: "hq", HostName: "hq", Remote: true, Backend: cb, Pane: herdr.ChatPane{ID: "p1"}}
	oldSel := hdcTestSelect
	hdcTestSelect = func(*App) *hdcSel { return sel }
	t.Cleanup(func() { hdcTestSelect = oldSel })

	// Herdr `alma send file` card on a remote pane.
	tt := ui.NewTester(func(c *ui.Context) {
		p := a.palette(c)
		ui.Column(c).Fill().Padding(8).Children(func() { a.hdcFileCardFor(c, p, sel, "/remote/out.md") })
	}, 420, 120)
	tt.Frame()
	tt.RightClick("Open out.md")
	tt.Frame()
	if menu := tt.Menu(); !rcHasItem(menu, "Download file") {
		t.Fatalf("herdr file card menu missing Download file: %v", menu)
	}
	dest := filepath.Join(t.TempDir(), "out.md")
	saver.dest = dest
	if err := tt.ChooseMenuItem("Download file"); err != nil {
		t.Fatal(err)
	}
	if def := rcAsked(t, saver); def != rcDefaultSavePath("/remote/out.md") {
		t.Errorf("herdr card default save path = %q", def)
	}
	rcPump(t, uiCh, func() bool { return rcFileIs(dest, "herdr bytes") })
	rcPump(t, uiCh, func() bool { return rcHasToast(a, "Downloaded", "out.md") })

	// Herdr chat file link menu on a remote pane (no hc machine).
	items := a.hdcFileMenuItems("/remote/out.md", 0, 0)
	dl := rcMenuItem(items, "Download file")
	if dl == nil {
		t.Fatalf("herdr link menu missing Download file: %+v", items)
	}
	dest2 := filepath.Join(t.TempDir(), "side-out.md")
	saver.dest = dest2
	dl()
	rcPump(t, uiCh, func() bool { return rcFileIs(dest2, "side bytes") })
	if def := rcAsked(t, saver); def != rcDefaultSavePath("/remote/out.md") {
		t.Errorf("herdr link default save path = %q", def)
	}

	// Herdr chat file link menu on an hc machine pane: the sent-file route.
	msel := &hdcSel{HostID: "hq", HostName: "hq", Remote: true, Machine: "box1", Backend: cb, Pane: herdr.ChatPane{ID: "p1"}}
	hdcTestSelect = func(*App) *hdcSel { return msel }
	mitems := a.hdcFileMenuItems("/remote/out.md", 0, 0)
	mdl := rcMenuItem(mitems, "Download file")
	if mdl == nil {
		t.Fatalf("herdr machine link menu missing Download file: %+v", mitems)
	}
	dest3 := filepath.Join(t.TempDir(), "machine-out.md")
	saver.dest = dest3
	mdl()
	rcPump(t, uiCh, func() bool { return rcFileIs(dest3, "herdr bytes") })
	if def := rcAsked(t, saver); def != rcDefaultSavePath("/remote/out.md") {
		t.Errorf("herdr machine default save path = %q", def)
	}
}
