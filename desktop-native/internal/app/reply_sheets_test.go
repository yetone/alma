package app

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

func sheetJPEG(w, h int) []byte {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(m, m.Bounds(), &image.Uniform{color.RGBA{250, 250, 250, 255}}, image.Point{}, draw.Src)
	var b bytes.Buffer
	_ = jpeg.Encode(&b, m, nil)
	return b.Bytes()
}

// sheetRig draws the files of a reply, w wide, with a server that has a page
// for each path in faces and the text of each in notes.
func sheetRig(t *testing.T, w int, faces map[string][]byte, notes map[string]string, files func(a *App, c *ui.Context) []replyFile) (*App, *ui.Tester, func(what string, ok func() bool)) {
	t.Helper()
	prev := i18n.Language()
	i18n.SetLanguage("en")
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		p := r.URL.Query().Get("path")
		switch r.URL.Path {
		case "/api/files-abs-face", "/api/files-abs-binary":
			if b := faces[p]; b != nil {
				rw.Header().Set("Content-Type", "image/jpeg")
				_, _ = rw.Write(b)
				return
			}
		case "/api/files-abs":
			if s, ok := notes[p]; ok {
				_ = json.NewEncoder(rw).Encode(map[string]any{"content": s, "size": len(s)})
				return
			}
		}
		http.NotFound(rw, r)
	}))
	ch := make(chan func(), 1024)
	a := New()
	a.post = func(fn func()) { ch <- fn }
	a.client = api.NewClient(srv.URL)
	t.Cleanup(func() { a.Close(); srv.Close(); i18n.SetLanguage(prev) })
	p := paletteSoftDark
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Padding(20).Background(p.Background).Children(func() {
			a.replyFiles(c.Key("files"), p, files(a, c))
		})
	}, w, 700)
	wait := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(4 * time.Millisecond) {
			for len(ch) > 0 {
				(<-ch)()
			}
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
			if ok() {
				bgdSettle(tt)
				return
			}
		}
		t.Fatalf("%s: still waiting; texts %q", what, tt.Texts())
	}
	return a, tt, wait
}

func sheetTestFile(a *App, path, caption string, ran *[]string) replyFile {
	name := rcBase(path)
	f := replyFile{path: path, run: func() { *ran = append(*ran, name) },
		item: replyItem{title: name, label: "Open " + name, place: replyFilePlace(path, name, ""), caption: caption, mark: func() {}}}
	f.faceOf(func(u string) string { return u })
	return f
}

// Files with a page stand side by side over their names, bottom edges level,
// a slide as large as a page and not as tall; the one without is a line under
// them. A click opens the one it is on.
func TestReplySheetsShelf(t *testing.T) {
	faces := map[string][]byte{"/o/report.pdf": sheetJPEG(420, 594), "/o/deck.pdf": sheetJPEG(880, 495), "/o/quote.pdf": sheetJPEG(420, 594)}
	paths := []string{"/o/report.pdf", "/o/deck.pdf", "/o/all.zip", "/o/quote.pdf"}
	for _, w := range []int{820, 420} {
		var ran []string
		a, tt, wait := sheetRig(t, w, faces, nil, func(a *App, c *ui.Context) (out []replyFile) {
			for _, p := range paths {
				out = append(out, sheetTestFile(a, p, "", &ran))
			}
			return out
		})
		wait("the pages", func() bool {
			for u := range faces {
				if pic := a.gwThumbFit("/api/files-abs-face?path="+herdr.EncodeURIComponent(u), 3.2*sheetH, 2*sheetH); pic.src == nil {
					return false
				}
			}
			return true
		})
		r, _ := tt.Find("Open report.pdf")
		d, _ := tt.Find("Open deck.pdf")
		q, _ := tt.Find("Open quote.pdf")
		z, _ := tt.Find("Open all.zip")
		if r.Y != d.Y || r.Y != q.Y || d.X < r.X+r.W || q.X < d.X+d.W || q.X+q.W > float32(w)-20 {
			t.Errorf("%d wide: not side by side: %+v %+v %+v", w, r, d, q)
		}
		if gap, next := d.X-r.X-r.W, q.X-d.X-d.W; max(gap-next, next-gap) > .5 {
			t.Errorf("%d wide: gaps of %v and %v", w, gap, next)
		}
		if d.W <= r.W || z.Y < r.Y+r.H || z.X != 20-replyRowOut || z.H != replyRowH {
			t.Errorf("%d wide: slide %+v by page %+v, archive %+v", w, d, r, z)
		}
		n1, _ := tt.Find("report")
		n2, _ := tt.Find("deck")
		if n1.Y != n2.Y || n1.Y < r.Y+sheetMinH {
			t.Errorf("%d wide: the names aren't on one line under the sheets: %+v %+v", w, n1, n2)
		}
		if !tt.HasText("Archive") {
			t.Errorf("the archive's line says %q", tt.Texts())
		}
		tt.ClickAt(d.X+d.W/2, d.Y+sheetMinH-20)
		tt.Frame()
		tt.ClickAt(z.X+40, z.Y+z.H/2)
		tt.Frame()
		if strings.Join(ran, " ") != "deck.pdf all.zip" {
			t.Errorf("%d wide: clicks opened %q", w, ran)
		}
	}
}

// One file alone has its label under it too, and room for what was said of
// it; several that something was said of stand side by side all the same. The
// empty page next to a sheet opens nothing.
func TestReplySheetsSaid(t *testing.T) {
	const said = "Sales by region and month, with the two outliers explained and next quarter's forecast on the last page."
	faces := map[string][]byte{"/o/report.pdf": sheetJPEG(420, 594), "/o/deck.pdf": sheetJPEG(880, 495)}
	for _, tc := range []struct {
		n    int
		said string
	}{{1, ""}, {1, said}, {2, said}} {
		var ran []string
		a, tt, wait := sheetRig(t, 700, faces, nil, func(a *App, c *ui.Context) (out []replyFile) {
			out = append(out, sheetTestFile(a, "/o/report.pdf", tc.said, &ran))
			if tc.n == 2 {
				out = append(out, sheetTestFile(a, "/o/deck.pdf", "", &ran))
			}
			return out
		})
		wait("the page", func() bool {
			return a.gwThumbFit("/api/files-abs-face?path=%2Fo%2Freport.pdf", 3.2*sheetH, 2*sheetH).src != nil && !tt.HasText("Loading")
		})
		r, _ := tt.Find("Open report.pdf")
		name, _ := tt.Find("report")
		if name.X != r.X || name.Y < r.Y+sheetMinH {
			t.Errorf("%d: sheet %+v, its name %+v isn't under it", tc.n, r, name)
		}
		if tc.said != "" {
			words, ok := tt.Find(said)
			if !ok || words.X != name.X || words.Y < name.Y+name.H || words.W < 190 || words.W > sheetAloneW {
				t.Errorf("%d: name %+v, what was said %+v", tc.n, name, words)
			}
		}
		if tc.n == 1 {
			if r.H < sheetH {
				t.Errorf("a file alone is %+v", r)
			}
			tt.ClickAt(r.X+r.W+20, r.Y+40)
			tt.Frame()
			if len(ran) > 0 {
				t.Errorf("a click beside the sheet opened %q", ran)
			}
			continue
		}
		d, _ := tt.Find("Open deck.pdf")
		if dn, _ := tt.Find("deck"); d.Y != r.Y || d.X < r.X+r.W || dn.Y != name.Y {
			t.Errorf("the second is %+v next to %+v, names at %v and %v", d, r, name.Y, dn.Y)
		}
	}
}

// A file whose page the computer can't draw is a line, and the next of its
// kind is one from the start; a note's page is set from its first lines.
func TestReplySheetsWithoutAPage(t *testing.T) {
	notes := map[string]string{"/o/notes.md": "# Interviews\n\nEighteen people, forty minutes each.\n", "/o/empty.md": ""}
	var ran []string
	paths := []string{"/o/book.epub", "/o/notes.md", "/o/empty.md"}
	a, tt, wait := sheetRig(t, 700, nil, notes, func(a *App, c *ui.Context) (out []replyFile) {
		for _, p := range paths {
			out = append(out, sheetTestFile(a, p, "", &ran))
		}
		return out
	})
	wait("the lines", func() bool { return tt.HasText("Interviews") && tt.HasText("/o") && tt.HasText("Document") })
	b, _ := tt.Find("Open book.epub")
	n, _ := tt.Find("Open notes.md")
	if b.H != replyRowH || n.H < sheetMinH {
		t.Errorf("the book is %+v, the note %+v", b, n)
	}
	f := sheetTestFile(a, "/o/other.epub", "", &ran)
	if _, ok := a.sheetFaceOf(&f); ok {
		t.Error("another book starts as a blank sheet")
	}
}

// The pointer on a file's name in the text lifts that file's sheet: its own
// button comes up as with the pointer on the sheet itself.
func TestReplySheetFollowsItsName(t *testing.T) {
	faces := map[string][]byte{"/o/a.pdf": sheetJPEG(420, 594), "/o/b.pdf": sheetJPEG(420, 594)}
	var ran []string
	over := ""
	_, tt, wait := sheetRig(t, 700, faces, nil, func(a *App, c *ui.Context) (out []replyFile) {
		a.sheets().over = over
		for _, p := range []string{"/o/a.pdf", "/o/b.pdf"} {
			f := sheetTestFile(a, p, "", &ran)
			f.item.act = &replyAction{icon: luFolder, label: "Show " + rcBase(p), run: func() { ran = append(ran, "show") }}
			out = append(out, f)
		}
		return out
	})
	wait("both", func() bool { return tt.HasText("a") && tt.HasText("b") })
	at := func() image.Rectangle {
		b, _ := tt.Find("Open b.pdf")
		return image.Rect(int(b.X), int(b.Y)-8, int(b.X+b.W), int(b.Y)+20)
	}
	ink := func() (n int) {
		img, r := tt.Image(), at()
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				if v, _, _, _ := img.At(x, y).RGBA(); v > 0xf4f4 {
					n++
				}
			}
		}
		return n
	}
	was := ink()
	over = "/o/b.pdf"
	bgdSettle(tt)
	if now := ink(); now <= was {
		t.Errorf("the sheet didn't come up: %d bright points, %d before", now, was)
	}
}

// In an agent's reply a file it made is called by its name; a source file
// keeps its path.
func TestHdcFileLinkLabel(t *testing.T) {
	link := func(p string) string { return hdcFileScheme + herdr.EncodeURIComponent(p) }
	for _, tc := range []struct{ path, text, want string }{
		{"/out/Q3 报告（定稿）.pdf", "/out/Q3 报告（定稿）.pdf", "Q3 报告（定稿）.pdf"},
		{"/out/plan/README.md", "/out/plan/README.md", "plan/README.md"},
		{"/out/report.pdf", "the report", ""},
		{"/work/app/main.go", "/work/app/main.go", ""},
		{"/out/all.zip", "/out/all.zip", "all.zip"},
	} {
		if got := hdcFileLinkLabel(link(tc.path), tc.text); got != tc.want {
			t.Errorf("%q written %q shows %q, want %q", tc.path, tc.text, got, tc.want)
		}
	}
}

// A pane on another computer shows the files that computer says it has, and
// asks it for their pages, not this one.
func TestHdcFilesOfAnotherComputer(t *testing.T) {
	var mu sync.Mutex
	asked := map[string]int{}
	// The tunnel as it is (herdr.RemoteHosts.ParsePath): a chat's own backend
	// carries herdr's routes only, and the computer's files are behind the
	// other prefix.
	const whole, chat = herdr.ChatPrefix + "tok/far", herdr.RemotePrefix + "tok/far"
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		p := r.URL.Query().Get("path")
		route, ok := strings.CutPrefix(r.URL.Path, whole)
		mu.Lock()
		asked[strings.TrimPrefix(route, chat)+" "+p]++
		mu.Unlock()
		switch {
		case !ok:
		case strings.HasSuffix(p, "gone.pdf"):
		case route == "/api/files-abs":
			_ = json.NewEncoder(rw).Encode(map[string]any{"content": "", "size": 7})
			return
		case route == "/api/files-abs-face":
			_, _ = rw.Write(sheetJPEG(420, 594))
			return
		}
		http.NotFound(rw, r)
	}))
	defer srv.Close()
	dir := t.TempDir()
	here := filepath.Join(dir, "here.pdf")
	if err := os.WriteFile(here, []byte("%PDF-1.4"), 0o644); err != nil {
		t.Fatal(err)
	}
	ch := make(chan func(), 1024)
	a := New()
	defer a.Close()
	a.post = func(fn func()) { ch <- fn }
	base := bdRemoteBase
	bdRemoteBase = func(host string) string { return srv.URL + herdr.ChatPrefix + "tok/" + host }
	defer func() { bdRemoteBase = base }()
	b := herdr.NewChatBackend("far", srv.URL+chat)
	ps := &hdcPaneSt{key: "far:p1", sel: &hdcSel{HostID: "far", Remote: true, Backend: b, Pane: herdr.ChatPane{ID: "p1", Cwd: "/home/u/work"}}}
	text := "Both are done:\n\n- Report: `/home/u/out/Q3 报告（定稿）.pdf`\n- Old: `/home/u/out/gone.pdf`\n"
	p := paletteSoftDark
	a.hdcSt().panes = map[string]*hdcPaneSt{ps.key: ps}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Padding(20).Background(p.Background).Children(func() { a.hdcFileCards(c, p, ps, text) })
	}, 700, 400)
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && !tt.HasText("Q3 报告（定稿）"); time.Sleep(4 * time.Millisecond) {
		for len(ch) > 0 {
			(<-ch)()
		}
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	for range 60 {
		for len(ch) > 0 {
			(<-ch)()
		}
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
		time.Sleep(3 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if !tt.HasText("Q3 报告（定稿）") || tt.HasText("gone") || tt.HasText("gone.pdf") {
		t.Fatalf("shows %q; asked %v", tt.Texts(), asked)
	}
	if asked["/api/files-abs-face /home/u/out/Q3 报告（定稿）.pdf"] == 0 {
		t.Errorf("its page wasn't asked of its computer: %v", asked)
	}
}

// What a face is asked for is a route the server has: a fixture that answers
// a made-up one hides it.
func TestReplySheetRoutes(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "..", "server-go", "internal", "workspaces", "files_abs.go"))
	if err != nil {
		t.Skip("no server source beside the app")
	}
	for _, p := range []string{"/o/a.png", "/o/a.pdf", "/o/a.md"} {
		f := replyFile{path: p}
		f.faceOf(func(u string) string { return u })
		route, _, _ := strings.Cut(f.face+f.text, "?")
		if route == "" || !strings.Contains(string(src), `"`+route+`"`) {
			t.Errorf("%s: its face is asked at %q, which the server doesn't have", p, route)
		}
	}
}
