package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

func outFarOf(files []outFile) (out []string) {
	for _, f := range files {
		out = append(out, f.far)
	}
	return out
}

func TestOutFarLinks(t *testing.T) {
	for _, tc := range []struct {
		name, text, cwd string
		want            []string
	}{
		{"a link in the folder", "See [notes](docs/notes.md) and [it](./a.md:12).", "/Users/me/app",
			[]string{"/Users/me/app/docs/notes.md", "/Users/me/app/a.md"}},
		{"a link elsewhere", "See [it](/Users/me/out/../r.pdf) and [home](~/b.md).", "/Users/me/app",
			[]string{"/Users/me/r.pdf", "/Users/me/b.md"}},
		{"in order, once", "`docs/b.md`, [a](docs/a.md), `docs/b.md`", "/Users/me/app",
			[]string{"/Users/me/app/docs/b.md", "/Users/me/app/docs/a.md"}},
		{"a line of its own", "Saved:\n\n/Users/me/out/Q3 report.pdf\n", "/Users/me/app", []string{"/Users/me/out/Q3 report.pdf"}},
		{"a block of its own", "```\n/Users/me/out/r.pdf\n```\n", "/Users/me/app", []string{"/Users/me/out/r.pdf"}},
		{"code", "```\ncat /Users/me/out/r.pdf\n[a](b.md)\n```\n", "/Users/me/app", nil},
		{"Windows", "See `C:\\Users\\me\\out\\r.pdf` and [n](docs/n.md).", `C:\Users\me\app`,
			[]string{"C:/Users/me/out/r.pdf", "C:/Users/me/app/docs/n.md"}},
		{"a site", "See [it](https://example.com/a.md).", "/Users/me/app", nil},
	} {
		got := outFarLinks(tc.text, tc.cwd)
		for i := range got {
			got[i] = strings.ReplaceAll(got[i], `\`, "/")
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// outThereRig is another computer's files: what it was asked about, and
// what it says.
type outThereRig struct {
	*httptest.Server
	mu    sync.Mutex
	asked []string
	say   func(path string) int
}

func newOutThereRig(t *testing.T, say func(path string) int) *outThereRig {
	r := &outThereRig{say: say}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		path := q.URL.Query().Get("path")
		r.mu.Lock()
		if q.URL.Path == "/api/files-abs" {
			r.asked = append(r.asked, path)
		}
		status := r.say(path)
		r.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"content":"","size":7}`)
	}))
	t.Cleanup(r.Close)
	return r
}

func (r *outThereRig) says(say func(path string) int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.say, r.asked = say, nil
}

func (r *outThereRig) was() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.asked)
}

// outThereApp is an App whose updates run when pumped.
func outThereApp(t *testing.T) (*App, func()) {
	t.Helper()
	a := New()
	t.Cleanup(a.Close)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	a.ctx = ctx
	return a, remotePreviewPump(t, a)
}

func outThereShort(t *testing.T, d time.Duration) {
	old := outThereAgain
	outThereAgain = d
	t.Cleanup(func() { outThereAgain = old })
}

// outThereLater moves the clock on.
func outThereLater(t *testing.T, d time.Duration) {
	old := outThereNow
	outThereNow = func() time.Time { return old().Add(d) }
	t.Cleanup(func() { outThereNow = old })
}

// A computer that doesn't answer says nothing about its files: they are
// asked about again in a while, and a file found before stays.
func TestOutThereRetry(t *testing.T) {
	outThereShort(t, 300*time.Millisecond)
	r := newOutThereRig(t, func(string) int { return http.StatusBadGateway })
	a, pump := outThereApp(t)
	there := a.outThereOn(api.NewClient(r.URL))
	if there("/a.pdf") {
		t.Fatal("there before it was asked")
	}
	artConvWait(t, "the failure", func() bool { pump(); return a.outThere.isDown(r.URL) })
	if there("/a.pdf") || there("/b.pdf") || len(r.was()) != 1 {
		t.Fatalf("asked again at once: %v", r.was())
	}
	how := outHow(there)
	r.says(func(string) int { return 200 })
	artConvWait(t, "the lists made again", func() bool { pump(); return outHow(there) != how })
	artConvWait(t, "both found", func() bool { pump(); return there("/a.pdf") && there("/b.pdf") })

	// Found, it is there until the computer says it isn't.
	r.says(func(string) int { return http.StatusBadGateway })
	e := a.outThere.of(api.NewClient(r.URL), "/a.pdf")
	outThereLater(t, time.Hour)
	if !there("/a.pdf") {
		t.Fatal("gone while it is asked again")
	}
	artConvWait(t, "no answer", func() bool { pump(); return !e.busy })
	if !there("/a.pdf") {
		t.Fatal("gone without a word of it")
	}
	r.says(func(string) int { return http.StatusNotFound })
	artConvWait(t, "gone", func() bool { pump(); return !there("/a.pdf") })
}

// Few are asked about at once, each of them once, and a list with no files
// says so only when all have been answered.
func TestOutThereAsksFewAtOnce(t *testing.T) {
	var mu sync.Mutex
	now, most := 0, 0
	gate := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		mu.Lock()
		now++
		most = max(most, now)
		mu.Unlock()
		<-gate
		mu.Lock()
		now--
		mu.Unlock()
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	a, pump := outThereApp(t)
	cl := api.NewClient(srv.URL)
	there := a.outThereOn(cl)
	var ops outOps
	ops.pics(a, cl, "")
	for range 3 {
		for i := range 20 {
			there(fmt.Sprintf("/f%d.pdf", i))
		}
	}
	if len(a.outThere.queue) != 20-outThereAtOnce || !ops.asking() {
		t.Fatalf("%d wait, asking %v", len(a.outThere.queue), ops.asking())
	}
	close(gate)
	artConvWait(t, "all answered", func() bool { pump(); return a.outThere.asking == 0 && len(a.outThere.queue) == 0 })
	if most > outThereAtOnce || ops.asking() {
		t.Fatalf("%d at once, asking %v", most, ops.asking())
	}
	// Asked about again, the list does not go blank for it.
	e := a.outThere.of(cl, "/f0.pdf")
	outThereLater(t, time.Hour)
	there("/f0.pdf")
	if !e.busy || ops.asking() {
		t.Fatalf("again: busy %v, asking %v", e.busy, ops.asking())
	}
	artConvWait(t, "answered again", func() bool { pump(); return !e.busy })
	// Nor does that answer stand for one that is still to come.
	a.outThere.asking = outThereAtOnce // the line is busy
	there("/new.pdf")
	if a.outThere.done(e) || !ops.asking() {
		t.Fatal("taken for the first answer about another file")
	}
	// A computer that doesn't answer has nothing waiting.
	down := api.NewClient(srv.URL + "/down")
	a.outThere.down = map[string]time.Time{down.Base: outThereNow()}
	var none outOps
	none.pics(a, down, "")
	if a.outThereOn(down)("/a.pdf") || none.asking() {
		t.Fatal("waiting for one that doesn't answer")
	}
}

// A picture of another computer is its row's own icon.
func TestOutFarThumb(t *testing.T) {
	m := image.NewRGBA(image.Rect(0, 0, 64, 64))
	draw.Draw(m, m.Bounds(), image.NewUniform(color.RGBA{200, 20, 20, 255}), image.Point{}, draw.Src)
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	src, _, _, err := gwShrink(b.Bytes(), 192, 192)
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	t.Cleanup(a.Close)
	files := []outFile{{path: "out/shot.png", key: "/srv/out/shot.png", far: "/srv/out/shot.png", rel: "out/shot.png", at: time.Now()}}
	red := func(picture func(f outFile) ui.ImageSource) int {
		tt, _ := outTestPanel(a, &outPanelSt{}, &files, outOps{picture: picture})
		im, n := tt.Image(), 0
		for y := range im.Rect.Dy() {
			for x := range im.Rect.Dx() {
				if p := im.RGBAAt(x, y); p.R > 180 && p.G < 60 && p.B < 60 {
					n++
				}
			}
		}
		return n
	}
	if n := red(nil); n != 0 {
		t.Fatalf("%d red dots without it", n)
	}
	if n := red(func(f outFile) ui.ImageSource { return src }); n < 400 {
		t.Errorf("not drawn: %d red dots", n)
	}
}

// The chat of a paired computer, in a window that has no Alma of its own
// here: everything is asked of that computer.
func TestOutFarPaired(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		path, ok := strings.CutPrefix(q.URL.Path, "/paired/mini")
		if !ok {
			t.Errorf("asked %s", q.URL.Path)
		}
		hdFarAlma(t, w, path, q.URL.RawQuery)
	}))
	t.Cleanup(srv.Close)
	old := bdRemoteBase
	bdRemoteBase = func(host string) string { return srv.URL + "/paired/" + host }
	t.Cleanup(func() { bdRemoteBase = old })
	sel := &hdcSel{HostID: "mini", Remote: true, Pane: herdr.ChatPane{ID: "p1", Cwd: hdFarTestDir}}
	a, s, pump := hdFarApp(t, srv.URL, sel)
	t.Cleanup(a.Close)
	a.client = nil
	ps := &hdcPaneSt{key: "mini:p1", sel: sel}
	a.hdcSt().panes = map[string]*hdcPaneSt{ps.key: ps}
	items := []herdr.ChatItem{{ID: "a1", Kind: herdr.KindAssistant, Time: time.Now(), Text: "`/Users/me/out/gone.pdf`, then [it](docs/shot.jpg).\n"}}
	var files []outFile
	artConvWait(t, "the file", func() bool {
		pump()
		files, _ = a.hdcOutputs(ps, items, true)
		return slices.Equal(outFarOf(files), []string{hdFarTestDir + "/docs/shot.jpg"})
	})
	artConvWait(t, "its picture", func() bool {
		pump()
		var ops outOps
		a.outHdFar(s, sel, &ops)
		return ops.picture != nil && ops.picture(files[0]) != nil
	})
}

// The Outputs panel of a chat on another computer lists what its replies
// link and what was sent, as it does on that computer, and not what is gone.
func TestOutFarLinked(t *testing.T) {
	i18n.SetLanguage("en")
	at := time.Now().Truncate(time.Second)
	later := func(s int) time.Time { return at.Add(time.Duration(s) * time.Second) }
	items := []herdr.ChatItem{
		{ID: "a1", Kind: herdr.KindAssistant, Time: at, Text: "Read [notes](docs/notes.md), [the code](main.go) and `/Users/me/out/gone.pdf`.\n"},
		outToolItem(t, "1", "Write", later(1), map[string]any{"file_path": "docs/made.md", "content": "# Made"}),
		outToolItem(t, "2", "Bash", later(2), map[string]any{"command": "alma send file /Users/me/out/sent.pdf"}),
		outToolItem(t, "3", "Bash", later(3), map[string]any{"command": "alma send file /Users/me/out/old-gone.pdf"}),
		{ID: "a2", Kind: herdr.KindAssistant, Time: later(4), Text: "And `/Users/me/out/shot.jpg`.\n"},
		// Gone, with what it was in the chat.
		outToolItem(t, "4", "Write", later(5), map[string]any{"file_path": "docs/made-gone.pdf", "content": "%PDF"}),
	}
	all := []string{hdFarTestDir + "/docs/made-gone.pdf", "/Users/me/out/shot.jpg", "/Users/me/out/sent.pdf", hdFarTestDir + "/docs/made.md", hdFarTestDir + "/docs/notes.md"}
	rig := newHdFarRig(t)
	sel := &hdcSel{HostID: "local", Machine: "mac2", Pane: herdr.ChatPane{ID: "p1", Cwd: hdFarTestDir}, Backend: herdr.NewChatBackend("local", rig.URL)}
	open := func() (*App, *artState, *hdcPaneSt, func()) {
		a, s, pump := hdFarApp(t, rig.URL, sel)
		t.Cleanup(a.Close)
		ps := &hdcPaneSt{key: "local:p1", sel: sel}
		a.hdcSt().panes = map[string]*hdcPaneSt{ps.key: ps}
		return a, s, ps, pump
	}

	t.Run("listed", func(t *testing.T) {
		a, s, ps, pump := open()
		// The Subagents tab takes only the tasks: nothing is asked for it.
		artConvWait(t, "its Alma", func() bool { pump(); return a.hdcOwner(sel) != nil })
		if a.hdcOutputs(ps, items, false); len(a.outThere.m) != 0 {
			t.Fatal("asked for files nobody sees")
		}
		var files []outFile
		defer func() {
			if t.Failed() {
				t.Logf("lists %q", outFarOf(files))
			}
		}()
		artConvWait(t, "the files", func() bool {
			pump()
			files, _ = a.hdcOutputs(ps, items, true)
			return slices.Equal(outFarOf(files), all)
		})
		// The other tab's look at it does not undo it.
		a.hdcOutputs(ps, items, false)
		if files, _ = a.hdcOutputs(ps, items, true); !slices.Equal(outFarOf(files), all) {
			t.Fatalf("then %q", outFarOf(files))
		}
		// A picture shows itself.
		var ops outOps
		a.outHdFar(s, sel, &ops)
		if ops.picture == nil {
			t.Fatal("no pictures")
		}
		artConvWait(t, "the picture", func() bool { pump(); return ops.picture(files[1]) != nil })
		if rig.got("mac2 /api/files-abs-binary") != 1 || rig.got("/api/files-abs-binary /Users/me/out/shot.jpg") != 0 {
			t.Fatalf("asked %v", rig.asked)
		}
		// As many as are kept, or they would be read over and over.
		for range outPicsMost {
			ops.picture(files[1])
		}
		if ops.picture(files[1]) != nil {
			t.Fatal("more pictures than are kept")
		}
		a.outHdFar(s, sel, &ops)
		st := &outPanelSt{}
		tt, _ := outTestPanel(a, st, &files, ops)
		if !tt.HasText("shot.jpg") || !tt.HasText("sent.pdf") || !tt.HasText("made-gone.pdf") || tt.HasText("old-gone.pdf") {
			t.Fatalf("shows %q", tt.Texts())
		}
	})

	// A file that comes later is listed later, with nothing new in the chat.
	t.Run("made later", func(t *testing.T) {
		a, _, ps, pump := open()
		late := []herdr.ChatItem{{ID: "a1", Kind: herdr.KindAssistant, Time: at, Text: "It will be `/Users/me/out/late-gone.pdf`.\n"}}
		looks := func() int {
			n := rig.got("mac2 /api/files-abs")
			for range 30 {
				a.hdcOutputs(ps, late, true)
				pump()
				time.Sleep(time.Millisecond)
			}
			return rig.got("mac2 /api/files-abs") - n
		}
		artConvWait(t, "the first look", func() bool { return looks() > 0 })
		if n := looks(); n != 0 {
			t.Fatalf("asked %d times more", n)
		}
		outThereLater(t, time.Minute)
		if n := looks(); n != 1 {
			t.Fatalf("asked %d times a minute later", n)
		}
	})

	t.Run("no Alma there", func(t *testing.T) {
		rig.setNone(true)
		defer rig.setNone(false)
		a, _, ps, pump := open()
		want := []string{hdFarTestDir + "/docs/made-gone.pdf", "/Users/me/out/old-gone.pdf", "/Users/me/out/sent.pdf", hdFarTestDir + "/docs/made.md"}
		for range 50 {
			pump()
			if files, _ := a.hdcOutputs(ps, items, true); !slices.Equal(outFarOf(files), want) {
				t.Fatalf("%q, want %q", outFarOf(files), want)
			}
			time.Sleep(time.Millisecond)
		}
	})
}

// An Alma chat of another computer lists them too.
func TestOutFarLinkedAlma(t *testing.T) {
	r := newOutThereRig(t, func(path string) int {
		if strings.HasSuffix(path, "gone.pdf") {
			return http.StatusNotFound
		}
		return 200
	})
	a, pump := outThereApp(t)
	a.rc.parent, a.rc.host = &App{}, "mini"
	a.client = api.NewClient(r.URL)
	part, err := json.Marshal(map[string]any{"type": "text", "text": "See [notes](docs/notes.md) and `/Users/me/out/gone.pdf`."})
	if err != nil {
		t.Fatal(err)
	}
	var pt api.Part
	if err := json.Unmarshal(part, &pt); err != nil {
		t.Fatal(err)
	}
	msgs := []api.Message{{ID: "m1", ThreadID: "t1", Message: api.UIMessage{ID: "m1", Role: "assistant", Parts: []api.Part{pt}}}}
	s := a.artSFor(false)
	s.threadID, s.wsPath = "t1", hdFarTestDir
	if files, _ := a.artOutputs(s, "t1", msgs, false); len(files) != 0 || len(a.outThere.m) != 0 {
		t.Fatalf("not shown: %q, asked for %d", outFarOf(files), len(a.outThere.m))
	}
	want := []string{hdFarTestDir + "/docs/notes.md"}
	artConvWait(t, "the file", func() bool {
		pump()
		files, _ := a.artOutputs(s, "t1", msgs, true)
		return slices.Equal(outFarOf(files), want)
	})
}
