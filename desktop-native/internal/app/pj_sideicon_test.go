package app

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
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
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// pjSideRig is the sidebar by project over a server that keeps each icon it
// is sent, with everything posted to the UI run by pump.
type pjSideRig struct {
	t     *testing.T
	a     *App
	tt    *ui.Tester
	calls chan func()
	icons chan any          // the "icon" of each workspace PUT
	found map[string]string // the server's own finds, by workspace
	asked chan string       // whose icon was asked for
}

func newPjSideRig(t *testing.T, wss []api.Workspace, found map[string]string) *pjSideRig {
	t.Helper()
	lang := i18n.Language()
	i18n.SetLanguage("en")
	t.Cleanup(func() { i18n.SetLanguage(lang) })
	r := &pjSideRig{t: t, calls: make(chan func(), 256), icons: make(chan any, 8), asked: make(chan string, 256), found: found}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		rest, ok := strings.CutPrefix(q.URL.Path, "/api/workspaces/")
		if id, fav := strings.CutSuffix(rest, "/favicon"); ok && fav {
			r.asked <- id
			json.NewEncoder(w).Encode(map[string]string{"dataUrl": found[id]})
			return
		}
		if ok && q.Method == http.MethodPut {
			b, _ := io.ReadAll(q.Body)
			var m map[string]any
			json.Unmarshal(b, &m)
			r.icons <- m["icon"]
			w.Write([]byte(`{}`))
			return
		}
		http.NotFound(w, q)
	}))
	t.Cleanup(srv.Close)
	a, _ := liveApp()
	a.post = func(fn func()) { r.calls <- fn }
	a.client = api.NewClient(srv.URL)
	a.settingsTree = map[string]any{}
	a.sidebarMode = "project"
	a.sb.workspaces = wss
	now := time.Now().UTC().Format(time.RFC3339)
	a.threads = nil
	for i := range wss {
		wss[i].CreatedAt = now
		a.threads = append(a.threads, api.Thread{ID: "t" + itoa(i+1), Title: "Chat in " + wss[i].Name, WorkspaceID: &wss[i].ID, UpdatedAt: now})
	}
	a.state("t1").data = &api.ThreadWithMessages{Thread: a.threads[0]}
	for _, w := range wss {
		delete(ux55Fav, w.ID+"\x00"+w.Path)
		delete(ux55FavAt, w.ID+"\x00"+w.Path)
	}
	r.a, r.tt = a, ui.NewTester(a.View, 1280, 860)
	if os.Getenv("PJ_SIDE_SHOTS") != "" {
		r.tt.SetScale(2)
	}
	r.pump(10)
	return r
}

// pump draws n frames, running what was posted to the UI between them.
func (r *pjSideRig) pump(n int) {
	for range n {
		for more := true; more; {
			select {
			case fn := <-r.calls:
				fn()
			default:
				more = false
			}
		}
		r.tt.Advance(40 * time.Millisecond)
		r.tt.Frame()
	}
}

func (r *pjSideRig) until(what string, ok func() bool) {
	r.t.Helper()
	for end := time.Now().Add(time.Minute); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			r.t.Fatalf("no %s; shown: %q", what, r.tt.Texts())
		}
		r.pump(1)
	}
	r.pump(8)
}

func (r *pjSideRig) click(s string) {
	r.t.Helper()
	if err := r.tt.Click(s); err != nil {
		r.t.Fatalf("%v; shown: %q", err, r.tt.Texts())
	}
	r.pump(8)
}

// menu right-clicks the header reading name.
func (r *pjSideRig) menu(name string) {
	r.t.Helper()
	if err := r.tt.RightClick(name); err != nil {
		r.t.Fatal(err)
	}
	r.pump(8)
}

func (r *pjSideRig) saved() any {
	r.t.Helper()
	select {
	case v := <-r.icons:
		r.pump(4)
		return v
	case <-time.After(10 * time.Second):
		r.t.Fatal("the icon was never saved")
		return nil
	}
}

// shot writes the window to $PJ_SIDE_SHOTS.
func (r *pjSideRig) shot(name string) {
	dir := os.Getenv("PJ_SIDE_SHOTS")
	if dir == "" {
		return
	}
	for _, dark := range []bool{false, true} {
		r.tt.SetDark(dark)
		r.pump(12)
		n := name
		if dark {
			n += "-dark"
		}
		f, err := os.Create(filepath.Join(dir, n+".png"))
		if err != nil {
			r.t.Fatal(err)
		}
		png.Encode(f, r.tt.Image())
		f.Close()
	}
	r.tt.SetDark(false)
	r.pump(12)
}

func pjSidePNG(w, h int, col color.NRGBA) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = col.R, col.G, col.B, col.A
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}

// A project's icon is changed where it is seen: its menu in the sidebar
// opens the icon popover under it, a picture from disk becomes the icon, and
// Reset icon brings back the one found in the project.
func TestPjSideIconPicked(t *testing.T) {
	file := filepath.Join(t.TempDir(), "Logo.png")
	if err := os.WriteFile(file, pjSidePNG(400, 200, color.NRGBA{255, 0, 0, 255}), 0o644); err != nil {
		t.Fatal(err)
	}
	pjIconPickHook = func() string { return file }
	t.Cleanup(func() { pjIconPickHook = nil })
	own := "data:image/png;base64," + base64.StdEncoding.EncodeToString(ux55TestPNG(32, color.NRGBA{0, 0, 255, 255}))
	r := newPjSideRig(t, []api.Workspace{
		{ID: "side1", Name: "aurora", Path: "/src/aurora", ShowInList: true},
		{ID: "side2", Name: "mango-shop", Path: "/src/mango", ShowInList: true},
	}, map[string]string{"side1": own})
	a := r.a
	r.until("found icon", func() bool { return a.ux55Image(a.sbWorkspace("side1")) != nil })
	found := a.ux55Image(a.sbWorkspace("side1"))

	r.menu("aurora")
	if !r.tt.HasText("Change icon…") || r.tt.HasText("Reset icon") {
		t.Fatalf("menu of a project with no icon of its own set: %q", r.tt.Texts())
	}
	r.shot("menu")
	r.click("Change icon…")
	r.until("popover", func() bool { return r.tt.HasText("Choose a picture") })
	if r.tt.HasText("Reset icon") {
		t.Fatal("nothing to reset yet")
	}
	head, _ := r.tt.Find("aurora")
	if at, _ := r.tt.Find("Choose a picture"); at.Y < head.Y+head.H {
		t.Fatalf("popover at %+v covers its header %+v", at, head)
	}
	r.shot("popover")

	r.click("Choose a picture")
	v, _ := r.saved().(string)
	b64, ok := strings.CutPrefix(v, "data:image/png;base64,")
	raw, err := base64.StdEncoding.DecodeString(b64)
	if !ok || err != nil {
		t.Fatalf("saved %.60q", v)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if s := img.Bounds().Size(); s != (image.Point{X: pjIconPx, Y: pjIconPx}) {
		t.Fatalf("saved %v", s)
	}
	if _, _, _, al := img.At(48, 4).RGBA(); al != 0 {
		t.Fatal("a wide picture was cut or stretched")
	}
	if red, _, _, al := img.At(48, 48).RGBA(); red != 0xffff || al != 0xffff {
		t.Fatal("the picture isn't in the icon")
	}
	r.until("picked icon", func() bool { got := a.ux55Image(a.sbWorkspace("side1")); return got != nil && got != found })
	if r.tt.HasText("Choose a picture") {
		t.Fatal("the popover stayed open")
	}
	r.shot("picked")

	r.menu("aurora")
	r.click("Reset icon")
	if v := r.saved(); v != nil {
		t.Fatalf("reset sent %v", v)
	}
	if a.ux55Image(a.sbWorkspace("side1")) != found {
		t.Fatal("the project's own icon isn't back")
	}
}

// The open popover closes on a press on its header without folding the
// project, and a project's card doesn't draw the sidebar's.
func TestPjSideIconCloses(t *testing.T) {
	r := newPjSideRig(t, []api.Workspace{{ID: "side1", Name: "aurora", Path: "/src/aurora", ShowInList: true}}, nil)
	a := r.a
	r.menu("aurora")
	r.click("Change icon…")
	r.until("popover", func() bool { return r.tt.HasText("Choose a picture") })
	r.click("aurora")
	if a.pj().card.ident.pop || r.tt.HasText("Choose a picture") {
		t.Fatal("still open")
	}
	if a.sb.projCollapsed["side1"] {
		t.Fatal("the press folded the project too")
	}
	a.pjSideIconOpen("side1")
	a.pjOpenProjectCard("side1")
	if st := &a.pj().card.ident; st.pop || st.side != "" {
		t.Fatalf("the card opened with the sidebar's popover: %+v", st.side)
	}
}

// The plain chats' folder is no project: what an agent left there is not
// their icon, and nobody looks for one. One picked for them shows.
func TestPjSideIconChats(t *testing.T) {
	own := "data:image/png;base64," + base64.StdEncoding.EncodeToString(ux55TestPNG(32, color.NRGBA{0, 0, 255, 255}))
	r := newPjSideRig(t, []api.Workspace{
		{ID: "side1", Name: "aurora", Path: "/src/aurora", ShowInList: true},
		{ID: "sideD", Name: "Default", Path: "/home/alma", IsDefault: true, ShowInList: true},
	}, map[string]string{"side1": own, "sideD": own})
	a := r.a
	r.until("found icon", func() bool { return a.ux55Image(a.sbWorkspace("side1")) != nil })
	if a.ux55Image(a.sbWorkspace("sideD")) != nil {
		t.Fatal("the chats took a picture out of their folder")
	}
	for len(r.asked) > 0 {
		if id := <-r.asked; id != "side1" {
			t.Fatalf("looked for %s's icon", id)
		}
	}
	a.sbWorkspace("sideD").Icon = &own
	if a.ux55Image(a.sbWorkspace("sideD")) == nil {
		t.Fatal("the icon picked for the chats isn't shown")
	}
}

// The same answer again, every two minutes, redraws nothing.
func TestPjSideIconSameAnswer(t *testing.T) {
	own := "data:image/png;base64," + base64.StdEncoding.EncodeToString(ux55TestPNG(32, color.NRGBA{0, 0, 255, 255}))
	r := newPjSideRig(t, []api.Workspace{{ID: "side1", Name: "aurora", Path: "/src/aurora", ShowInList: true}}, map[string]string{"side1": own})
	a := r.a
	ws := a.sbWorkspace("side1")
	r.until("found icon", func() bool { return a.ux55Image(ws) != nil })
	quiet, drawn := make(chan func(), 8), 0
	a.postQuiet = func(fn func()) { quiet <- fn }
	a.post = func(fn func()) { drawn++; fn() }
	ux55FavAt["side1\x00/src/aurora"] = time.Now().Add(-time.Hour)
	a.ux55Image(ws)
	select {
	case fn := <-quiet:
		fn()
	case <-time.After(10 * time.Second):
		t.Fatal("not asked again")
	}
	if drawn != 0 {
		t.Fatalf("redrew %d times", drawn)
	}
	if a.ux55Image(ws) == nil {
		t.Fatal("the icon went away")
	}
}

func TestPjIconURL(t *testing.T) {
	svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><rect width="8" height="8" fill="#f00"/></svg>`
	if u, err := pjIconURL([]byte(svg), true); err != nil || !strings.HasPrefix(u, "data:image/svg+xml;base64,") {
		t.Fatalf("svg: %.40q %v", u, err)
	}
	ico := ux55TestICO([]int{16, 32}, []int{32, 32}, [][]byte{ux55TestPNG(16, color.NRGBA{A: 255}), ux55TestPNG(32, color.NRGBA{A: 255})})
	u, err := pjIconURL(ico, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := pjDataImage(u); !ok || !strings.HasPrefix(u, "data:image/png;base64,") {
		t.Fatalf("ico: %.40q", u)
	}
	for _, bad := range []bool{true, false} {
		if u, err := pjIconURL([]byte("not a picture"), bad); err == nil {
			t.Fatalf("garbage taken: %.40q", u)
		}
	}
}
