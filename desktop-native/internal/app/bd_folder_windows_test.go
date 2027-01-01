package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/sidecar"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// A server reached on localhost can be in WSL. Only that server knows
// which distro it is in, and the folder must come from its own listing.
func TestBdChooseServerFolder(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/herdr/machine/dirs" && r.URL.Query().Get("machine") == "other":
			_, _ = w.Write([]byte(`{"path":"/other/home","dirs":["foreign"]}`))
		case r.URL.Path == "/api/herdr/dirs" && r.Method == http.MethodPost:
			var folder struct{ Path, Name string }
			if json.NewDecoder(r.Body).Decode(&folder) != nil || folder.Path != "/home/me" || folder.Name != ".scratch" {
				http.Error(w, "unexpected folder", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"path":"/home/me/.scratch"}`))
		case r.URL.Path != "/api/herdr/dirs" || r.Method != "GET":
			http.NotFound(w, r)
		case r.URL.Query().Get("path") == "", r.URL.Query().Get("path") == "/home/me":
			// The server omits hidden directories even after creating one.
			_, _ = w.Write([]byte(`{"path":"/home/me","home":"/home/me","dirs":["app","private"]}`))
		case r.URL.Query().Get("path") == "/home/me/.scratch":
			_, _ = w.Write([]byte(`{"path":"/home/me/.scratch","dirs":[]}`))
		case r.URL.Query().Get("path") == "/odd":
			_, _ = w.Write([]byte(`{"path":"/odd","dirs":["app\ncopy","app\ufeff"]}`))
		case r.URL.Query().Get("path") == "/odd/app\ncopy":
			_, _ = w.Write([]byte(`{"path":"/odd/app\ncopy","dirs":[]}`))
		case r.URL.Query().Get("path") == "/odd/app\ufeff":
			// resolveFolder trims trailing U+FEFF as JavaScript does.
			_, _ = w.Write([]byte(`{"path":"/odd/app","dirs":[]}`))
		case r.URL.Query().Get("path") == "/odd/app\ufeff/":
			// resolveFolder removes the slash after trimming the input.
			_, _ = w.Write([]byte(`{"path":"/odd/app\ufeff","dirs":[]}`))
		case r.URL.Query().Get("path") == "/odd/app\ufeff/src":
			_, _ = w.Write([]byte(`{"path":"/odd/app\ufeff/src","dirs":[]}`))
		case r.URL.Query().Get("path") == "/home/me/app":
			_, _ = w.Write([]byte(`{"path":"/home/me/app","dirs":[]}`))
		case r.URL.Query().Get("path") == "/work/site":
			_, _ = w.Write([]byte(`{"path":"/work/site","dirs":["src"]}`))
		case r.URL.Query().Get("path") == "/work/site/src":
			_, _ = w.Write([]byte(`{"path":"/work/site/src","dirs":[]}`))
		default:
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"access denied"}`))
		}
	}))
	defer srv.Close()
	posted := make(chan func(), 8)
	a := &App{ctx: t.Context(), post: func(fn func()) { posted <- fn }}
	a.hds.reg = herdr.NewRegistry(srv.URL, nil, nil)
	defer a.hds.reg.Close()
	var server atomic.Pointer[sidecar.Server]
	server.Store(&sidecar.Server{BaseURL: srv.URL})
	a.SetSidecarHolder(&server)
	defer daemonAppStates.Delete(a)
	old := d1HdsPickHook
	defer func() { d1HdsPickHook = old }()
	d1HdsPickHook = func() string { return `\\wsl.localhost\Other\home\me\app` }

	st := a.bdSt()
	space := bdSpacePlace("site", "/work/site")
	control := func(f *bdForm) *ui.Tester {
		var pres presence
		tt := ui.NewTester(func(c *ui.Context) {
			p := theme.Light()
			place := func() { a.bdPlaceControl(c, p, "place", f, f != &st.form, 260) }
			if f == &st.addForm {
				place()
			} else {
				bdDialog(c, p, "settings", &pres, true, func() { t.Error("picker dismissed the form") }, 480, place)
			}
		}, 800, 640)
		tt.SetRendering(false)
		tt.Frame()
		tt.Advance(400 * time.Millisecond)
		return tt
	}
	click := func(t *testing.T, tt *ui.Tester, label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Advance(400 * time.Millisecond)
	}
	nextListing := func(t *testing.T) func() {
		t.Helper()
		select {
		case fn := <-posted:
			return fn
		case <-time.After(3 * time.Second):
			t.Fatal("no folder listing from the server")
			return nil
		}
	}
	open := func(t *testing.T, tt *ui.Tester, f *bdForm) {
		t.Helper()
		click(t, tt, "site")
		click(t, tt, "Choose folder…")
		if f.place != space {
			t.Fatalf("client dialog changed the place before a server choice: %q", f.place)
		}
		nextListing(t)()
		tt.Frame()
		tt.Advance(400 * time.Millisecond)
	}
	choose := func(t *testing.T, tt *ui.Tester) {
		t.Helper()
		click(t, tt, "Choose")
		if a.hds.browse.loading {
			nextListing(t)()
			tt.Frame()
			tt.Advance(400 * time.Millisecond)
		}
	}
	for _, tc := range []struct {
		name string
		form *bdForm
		body func() map[string]any
	}{
		{"board", &st.form, func() map[string]any { return bdBoardBody(&st.form, "test", false, false) }},
		{"new card", &st.addForm, func() map[string]any {
			body := map[string]any{}
			bdPutPlace(body, st.addForm.place)
			return body
		}},
		{"card details", &st.detForm, func() map[string]any {
			return st.cardEdits(&bdCard{Workspace: "site", SpaceDir: "/work/site"})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.form
			f.place = space
			tt := control(f)
			open(t, tt, f)
			click(t, tt, "app")
			if f == &st.detForm {
				tt.Key(0, ui.KeyEscape)
				tt.Advance(400 * time.Millisecond)
			} else {
				click(t, tt, "Back")
			}
			if f.place != space {
				t.Fatalf("cancel changed the place to %q", f.place)
			}
			open(t, tt, f)
			click(t, tt, "app")
			choose(t, tt)
			body := tc.body()
			if body["cwd"] != "/home/me/app" || body["workspaceFolder"] != nil || (body["workspace"] != nil && body["workspace"] != "") {
				t.Fatalf("picked folder sent as %#v", body)
			}
		})
	}
	t.Run("another browser while away", func(t *testing.T) {
		f := &bdForm{place: space}
		tt := control(f)
		open(t, tt, f)
		tt.Type("/work/site")
		tt.Key(0, ui.KeyEnter)
		late := nextListing(t)
		// Leave the board, browse another machine in New workspace, then
		// return to the still-open board form.
		a.hds.newWsMachine = "other"
		a.hdsOpenBrowse(a.hds.reg.Store(st.host))
		nextListing(t)()
		late()
		if a.hds.browse.path != "/other/home" {
			t.Fatalf("late board listing changed New workspace to %q", a.hds.browse.path)
		}
		a.hds.browse.open = false
		tt.Frame()
		tt.Advance(400 * time.Millisecond)
		if tt.HasText("foreign") || tt.HasText("Choose a folder") || f.place != space {
			t.Fatalf("board reused another computer's listing: %v", tt.Texts())
		}
		open(t, tt, f)
		if !tt.HasText("app") || tt.HasText("foreign") {
			t.Fatal("reopening the board picker did not return to its own server")
		}
		click(t, tt, "Back")
	})
	t.Run("choose a typed path", func(t *testing.T) {
		f := &bdForm{place: space}
		tt := control(f)
		open(t, tt, f)
		click(t, tt, "app")
		tt.Type("/work/site")
		tt.Frame()
		click(t, tt, "Choose")
		if f.place != space {
			t.Fatalf("typed path chose the previous folder: %q", f.place)
		}
		nextListing(t)()
		tt.Frame()
		if !tt.HasText("src") {
			t.Fatal("typed path was not opened on the server")
		}
		click(t, tt, "Choose")
		if f.place != "/work/site" {
			t.Fatalf("chose %q", f.place)
		}
	})
	t.Run("choose after denied navigation", func(t *testing.T) {
		f := &bdForm{place: space}
		tt := control(f)
		open(t, tt, f)
		for range 2 {
			if err := tt.Click("private"); err != nil {
				t.Fatal(err)
			}
		}
		nextListing(t)()
		tt.Frame()
		if !tt.HasText("access denied") {
			t.Fatalf("missing browse error: %v", tt.Texts())
		}
		click(t, tt, "private")
		choose(t, tt)
		if f.place != space {
			t.Fatalf("denied navigation changed the place: %q", f.place)
		}
		click(t, tt, "app")
		choose(t, tt)
		if f.place != "/home/me/app" {
			t.Fatalf("reselecting a folder left %q", f.place)
		}
	})
	for _, path := range []string{"/home/me/private", "/home/me/private/", "~/private"} {
		t.Run("reselect after denied "+path, func(t *testing.T) {
			f := &bdForm{place: space}
			tt := control(f)
			open(t, tt, f)
			tt.Type(path)
			tt.Frame()
			choose(t, tt)
			if !tt.HasText("access denied") {
				t.Fatalf("expected a denied listing for %q", path)
			}
			click(t, tt, "private")
			choose(t, tt)
			if f.place != space {
				t.Fatalf("selected the denied folder as %q", f.place)
			}
			click(t, tt, "app")
			choose(t, tt)
			if f.place != "/home/me/app" {
				t.Fatalf("failed typed path overrode the new selection: %q", f.place)
			}
		})
	}
	for _, pending := range []string{"home", "selection"} {
		t.Run("type while waiting for "+pending, func(t *testing.T) {
			f := &bdForm{place: space}
			tt := control(f)
			if pending == "home" {
				click(t, tt, "site")
				click(t, tt, "Choose folder…")
			} else {
				open(t, tt, f)
				click(t, tt, "app")
				click(t, tt, "Choose")
			}
			if f.place != space {
				t.Fatalf("accepted %q before the server listed it", f.place)
			}
			reply := nextListing(t)
			tt.Type("/work/site")
			tt.Frame()
			t.Logf("before %s reply: input=%q", pending, a.hds.browse.filter)
			reply()
			tt.Frame()
			t.Logf("after %s reply: input=%q place=%q", pending, a.hds.browse.filter, f.place)
			choose(t, tt)
			if f.place != space || !tt.HasText("src") {
				t.Fatalf("late reply displaced the typed path: place=%q listing=%q", f.place, a.hds.browse.path)
			}
			click(t, tt, "Choose")
			if f.place != "/work/site" {
				t.Fatalf("chose %q", f.place)
			}
			t.Logf("confirmed %q", f.place)
		})
	}
	t.Run("extend typed path during navigation", func(t *testing.T) {
		f := &bdForm{place: space}
		tt := control(f)
		open(t, tt, f)
		tt.Type("/work/site")
		tt.Key(0, ui.KeyEnter)
		reply := nextListing(t)
		tt.Type("/src")
		tt.Frame()
		t.Logf("before navigation reply: input=%q", a.hds.browse.filter)
		reply()
		tt.Frame()
		t.Logf("after navigation reply: input=%q", a.hds.browse.filter)
		choose(t, tt)
		if f.place != space || a.hds.browse.path != "/work/site/src" {
			t.Fatalf("late reply displaced the edit: place=%q listing=%q", f.place, a.hds.browse.path)
		}
		click(t, tt, "Choose")
		if f.place != "/work/site/src" {
			t.Fatalf("chose %q", f.place)
		}
	})
	for _, action := range []string{"Back", "private"} {
		t.Run("supersede selection with "+action, func(t *testing.T) {
			f := &bdForm{place: space}
			tt := control(f)
			open(t, tt, f)
			click(t, tt, "app")
			click(t, tt, "Choose")
			if f.place != space {
				t.Fatalf("accepted %q before the server listed it", f.place)
			}
			reply := nextListing(t)
			click(t, tt, action)
			reply()
			tt.Frame()
			if f.place != space {
				t.Fatalf("late reply changed the place to %q after %s", f.place, action)
			}
			if action == "private" {
				choose(t, tt)
				if f.place != space || !tt.HasText("access denied") {
					t.Fatalf("did not check the new selection: place=%q", f.place)
				}
			}
		})
	}
	t.Run("reselect highlighted row during typed navigation", func(t *testing.T) {
		f := &bdForm{place: space}
		tt := control(f)
		open(t, tt, f)
		click(t, tt, "app")
		tt.Type("/work/site")
		click(t, tt, "Choose")
		reply := nextListing(t)
		click(t, tt, "app")
		reply()
		tt.Frame()
		choose(t, tt)
		if f.place != "/home/me/app" {
			t.Fatalf("typed navigation overrode the reselected row: %q", f.place)
		}
	})
	// A window batches input until the display refreshes. Deliver the
	// response after the event but before its frame builds the controls.
	for _, action := range []string{"Escape", "Back", "private", "type"} {
		t.Run("selection reply in same frame as "+action, func(t *testing.T) {
			f := &bdForm{place: space}
			tt := control(f)
			open(t, tt, f)
			click(t, tt, "app")
			click(t, tt, "Choose")
			reply := nextListing(t)
			tt.SetPaced(true)
			switch action {
			case "Escape":
				tt.Key(0, ui.KeyEscape)
			case "type":
				tt.Type("/work/site")
			default:
				if err := tt.Click(action); err != nil {
					t.Fatal(err)
				}
			}
			reply()
			tt.Advance(400 * time.Millisecond)
			tt.SetPaced(false)
			b := &a.hds.browse
			t.Logf("queued %s, then reply, then refresh: place=%q input=%q selected=%q", action, f.place, b.filter, b.sel)
			if f.place != space {
				t.Fatalf("accepted a stale choice on %s", action)
			}
			switch action {
			case "Escape", "Back":
				if tt.HasText("Choose a folder") {
					t.Fatal("cancel did not close the browser")
				}
			case "type":
				choose(t, tt)
				if !tt.HasText("src") || f.place != space {
					t.Fatal("did not follow the new input")
				}
			case "private":
				choose(t, tt)
				if !tt.HasText("access denied") || f.place != space {
					t.Fatal("did not check the new selection")
				}
			}
		})
	}
	t.Run("extend path and press Enter in one frame", func(t *testing.T) {
		f := &bdForm{place: space}
		tt := control(f)
		open(t, tt, f)
		tt.Type("/work/site")
		tt.SetPaced(true)
		tt.Type("/src")
		tt.Key(0, ui.KeyEnter)
		tt.Advance(50 * time.Millisecond)
		tt.SetPaced(false)
		nextListing(t)()
		tt.Frame()
		click(t, tt, "Choose")
		if f.place != "/work/site/src" {
			t.Fatalf("Enter did not use the complete path: %q", f.place)
		}
	})
	t.Run("filter out the selection and press Enter in one frame", func(t *testing.T) {
		f := &bdForm{place: space}
		tt := control(f)
		open(t, tt, f)
		click(t, tt, "app")
		tt.Type("a")
		tt.SetPaced(true)
		tt.Type("t") // "at" matches only private
		tt.Key(0, ui.KeyEnter)
		tt.Advance(50 * time.Millisecond)
		tt.SetPaced(false)
		if a.hds.browse.loading {
			nextListing(t)()
			tt.Frame()
		}
		if f.place != space || tt.HasText("app") || !tt.HasText("private") {
			t.Fatalf("filter accepted a different place: %q, %v", f.place, tt.Texts())
		}
		tt.Key(0, ui.KeyDown)
		choose(t, tt)
		if f.place != space || !tt.HasText("access denied") {
			t.Fatal("could not select the remaining match")
		}
	})
	for _, label := range []string{"app", "Back"} {
		t.Run("release "+label+" and press Enter in one frame", func(t *testing.T) {
			f := &bdForm{place: space}
			tt := control(f)
			open(t, tt, f)
			box, ok := tt.Find(label)
			if !ok {
				t.Fatal(label)
			}
			x, y := box.X+box.W/2, box.Y+box.H/2
			tt.Press(x, y)
			tt.Frame()
			tt.SetPaced(true)
			tt.Release(x, y)
			tt.Key(0, ui.KeyEnter)
			tt.Advance(50 * time.Millisecond)
			if a.hds.browse.loading {
				nextListing(t)()
				tt.Frame()
			}
			want := space
			if label == "app" {
				want = "/home/me/app"
			}
			if f.place != want {
				t.Fatalf("release %s then Enter chose %q, want %q", label, f.place, want)
			}
		})
	}
	for _, target := range []string{".scratch", "app"} {
		t.Run("create a hidden folder then choose "+target, func(t *testing.T) {
			f := &bdForm{place: space}
			tt := control(f)
			open(t, tt, f)
			click(t, tt, "New Folder")
			tt.Type(".scratch")
			tt.Key(0, ui.KeyEnter)
			created := nextListing(t)
			if target == "app" {
				tt.Key(0, ui.KeyEscape)
				click(t, tt, target)
			}
			created()
			tt.Frame()
			if a.hds.browse.loading {
				nextListing(t)()
				tt.Frame()
			}
			choose(t, tt)
			if f.place != "/home/me/"+target {
				t.Fatalf("chose %q instead of %q after creating .scratch", f.place, target)
			}
		})
	}
	for _, name := range []string{"app\ncopy", "app\ufeff"} {
		t.Run("reject a changed path "+name, func(t *testing.T) {
			f := &bdForm{place: space}
			tt := control(f)
			open(t, tt, f)
			tt.Type("/odd")
			choose(t, tt)
			click(t, tt, name)
			choose(t, tt)
			if f.place != space || a.hds.browse.err == "" {
				t.Fatalf("ambiguous folder accepted: %v", bdBoardBody(f, "test", false, false))
			}
		})
	}
	for _, tc := range []struct{ name, path, want string }{
		{"trimmed on browse", "/odd/app\ufeff", space},
		{"trimmed on save", "/odd/app\ufeff/", space},
		{"unchanged inside path", "/odd/app\ufeff/src", "/odd/app\ufeff/src"},
	} {
		t.Run("typed folder "+tc.name, func(t *testing.T) {
			st.form = bdForm{place: space}
			f := &st.form
			tt := control(f)
			open(t, tt, f)
			tt.Type(tc.path)
			tt.Key(0, ui.KeyEnter)
			nextListing(t)()
			tt.Frame()
			if a.hds.browse.err == "" {
				click(t, tt, "Choose")
			}
			if f.place != tc.want || (a.hds.browse.err != "") != (tc.want == space) {
				t.Fatalf("typed %q, place=%q, error=%q", tc.path, f.place, a.hds.browse.err)
			}
		})
	}
	for _, leave := range []string{"Back", "switch pages"} {
		t.Run("cancel new workspace after "+leave, func(t *testing.T) {
			f := &bdForm{place: space}
			tt := control(f)
			open(t, tt, f)
			click(t, tt, "New Folder")
			if leave == "Back" {
				click(t, tt, leave)
			}
			sel := hdsSel{Store: &herdr.Store{}}
			a.hdsOpenNewWorkspace(sel)
			ws := ui.NewTester(func(c *ui.Context) { a.hdsNewWorkspaceDialog(c, theme.Light(), sel) }, 800, 640)
			ws.SetRendering(false)
			ws.Advance(400 * time.Millisecond)
			ws.Key(0, ui.KeyEscape)
			if a.hds.newWs || f.place != space {
				t.Fatal("board folder naming intercepted Escape in New workspace")
			}
		})
	}
	t.Run("Windows sidecar", func(t *testing.T) {
		t.Setenv("ALMA_SERVER_CMD", "")
		server.Store(&sidecar.Server{BaseURL: srv.URL, Owned: true})
		st.form = bdForm{place: space}
		tt := control(&st.form)
		click(t, tt, "site")
		click(t, tt, "Choose folder…")
		if body := bdBoardBody(&st.form, "test", true, false); body["cwd"] != d1HdsPickHook() || body["workspace"] != nil {
			t.Fatalf("local picker lost the Windows path: %#v", body)
		}
	})
	t.Run("remembered computer", func(t *testing.T) {
		a.bd.cur = &bdState{host: "other"}
		f := &bdForm{place: space}
		tt := control(f)
		click(t, tt, "site")
		if !f.placeSel.open || tt.HasText("Choose folder…") {
			t.Fatal("unexpected place menu for a remembered computer")
		}
	})
}
