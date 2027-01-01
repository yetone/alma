package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

func TestHdcAttachFolderDrop(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/herdr/upload" {
			_ = json.NewEncoder(w).Encode(map[string]string{"path": "/uploaded/note.txt"})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	baseDir := t.TempDir()
	plainDir := filepath.Join(baseDir, "repo")
	spaceDir := filepath.Join(baseDir, "my project")
	if err := os.Mkdir(plainDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(spaceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	noteFile := filepath.Join(baseDir, "note.txt")
	if err := os.WriteFile(noteFile, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	emptyFile := filepath.Join(baseDir, "empty.txt")
	if err := os.WriteFile(emptyFile, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	backend := herdr.NewChatBackend(herdr.LocalHostID, srv.URL)
	newApp := func() (*App, chan func()) {
		posted := make(chan func(), 64)
		a := New()
		a.post = func(fn func()) { posted <- fn }
		return a, posted
	}

	t.Run("local pane writes quoted folder paths and focuses", func(t *testing.T) {
		a, _ := newApp()
		defer a.Close()
		ps := &hdcPaneSt{key: "local:p1", sel: &hdcSel{HostID: herdr.LocalHostID, Backend: backend, Pane: herdr.ChatPane{ID: "p1"}}}
		d := &hdcDraft{text: "check", caret: -1}

		a.hdcAttachPaths(ps, d, []string{plainDir, spaceDir})

		want := `check ` + plainDir + ` "` + spaceDir + `" `
		if d.text != want {
			t.Fatalf("draft text = %q, want %q", d.text, want)
		}
		if d.err != "" {
			t.Fatalf("unexpected error: %q", d.err)
		}
		if len(d.atts) != 0 {
			t.Fatalf("atts = %d, want 0", len(d.atts))
		}
		if d.caret != utf8.RuneCountInString(want) || !d.focus {
			t.Fatalf("caret=%d focus=%v, want caret=%d focus=true", d.caret, d.focus, utf8.RuneCountInString(want))
		}
	})

	t.Run("folder drop is not blocked when attachment slots are full", func(t *testing.T) {
		a, _ := newApp()
		defer a.Close()
		ps := &hdcPaneSt{key: "local:p1", sel: &hdcSel{HostID: herdr.LocalHostID, Backend: backend, Pane: herdr.ChatPane{ID: "p1"}}}
		d := &hdcDraft{caret: -1}
		for i := 0; i < hdcMaxAtts; i++ {
			d.atts = append(d.atts, &hdcAtt{id: "existing"})
		}

		a.hdcAttachPaths(ps, d, []string{noteFile, plainDir})

		want := plainDir + " "
		if d.text != want {
			t.Fatalf("draft text = %q, want %q", d.text, want)
		}
		if len(d.atts) != hdcMaxAtts {
			t.Fatalf("atts = %d, want %d", len(d.atts), hdcMaxAtts)
		}
		if d.err != "" {
			t.Fatalf("unexpected error: %q", d.err)
		}
	})

	t.Run("mixed folder and file drop handles both", func(t *testing.T) {
		a, posted := newApp()
		defer a.Close()
		ps := &hdcPaneSt{key: "local:p1", sel: &hdcSel{HostID: herdr.LocalHostID, Backend: backend, Pane: herdr.ChatPane{ID: "p1"}}}
		d := &hdcDraft{caret: -1}

		a.hdcAttachPaths(ps, d, []string{plainDir, noteFile})

		if d.text != plainDir+" " {
			t.Fatalf("draft text = %q, want %q", d.text, plainDir+" ")
		}
		if d.err != "" {
			t.Fatalf("unexpected error: %q", d.err)
		}
		if len(d.atts) != 1 || d.atts[0].name != "note.txt" {
			t.Fatalf("atts = %+v, want 1 note.txt attachment", d.atts)
		}
		// Wait for the async upload callback so it completes before Close.
		select {
		case fn := <-posted:
			fn()
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for attachment upload")
		}
		if d.atts[0].path != "/uploaded/note.txt" {
			t.Fatalf("uploaded path = %q, want /uploaded/note.txt", d.atts[0].path)
		}
	})

	t.Run("zero-byte regular file still reports empty", func(t *testing.T) {
		a, _ := newApp()
		defer a.Close()
		ps := &hdcPaneSt{key: "local:p1", sel: &hdcSel{HostID: herdr.LocalHostID, Backend: backend, Pane: herdr.ChatPane{ID: "p1"}}}
		d := &hdcDraft{caret: -1}

		a.hdcAttachPaths(ps, d, []string{emptyFile})

		if d.err == "" {
			t.Fatal("expected empty-file error for 0-byte regular file")
		}
		if d.text != "" {
			t.Fatalf("draft text = %q, want empty", d.text)
		}
	})

	t.Run("remote host, hc machine, rcRemote, and webFileUI skip local folder without empty error", func(t *testing.T) {
		cases := []struct {
			name  string
			setup func(a *App) *hdcPaneSt
			web   bool
		}{
			{
				name: "remote host",
				setup: func(a *App) *hdcPaneSt {
					return &hdcPaneSt{key: "mini:p1", sel: &hdcSel{HostID: "mini", Remote: true, Backend: backend, Pane: herdr.ChatPane{ID: "p1"}}}
				},
			},
			{
				name: "hc machine",
				setup: func(a *App) *hdcPaneSt {
					return &hdcPaneSt{key: "local:p1", sel: &hdcSel{HostID: herdr.LocalHostID, Machine: "gpu-box", Backend: backend, Pane: herdr.ChatPane{ID: "p1"}}}
				},
			},
			{
				name: "rcRemote app",
				setup: func(a *App) *hdcPaneSt {
					a.rc.parent = &App{}
					return &hdcPaneSt{key: "local:p1", sel: &hdcSel{HostID: herdr.LocalHostID, Backend: backend, Pane: herdr.ChatPane{ID: "p1"}}}
				},
			},
			{
				name: "webFileUI",
				web:  true,
				setup: func(a *App) *hdcPaneSt {
					return &hdcPaneSt{key: "local:p1", sel: &hdcSel{HostID: herdr.LocalHostID, Backend: backend, Pane: herdr.ChatPane{ID: "p1"}}}
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				prevWeb := webFileUI
				webFileUI = tc.web
				defer func() { webFileUI = prevWeb }()

				a, _ := newApp()
				defer a.Close()
				ps := tc.setup(a)
				d := &hdcDraft{caret: -1}

				a.hdcAttachPaths(ps, d, []string{plainDir})

				if d.text != "" {
					t.Fatalf("draft text = %q, want empty", d.text)
				}
				if d.err != "" {
					t.Fatalf("unexpected error %q for dropped folder on %s", d.err, tc.name)
				}
				if len(d.atts) != 0 {
					t.Fatalf("atts = %d, want 0", len(d.atts))
				}
			})
		}
	})
}

func TestHdcChatPaneDropForwardsToComposer(t *testing.T) {
	theme.RegisterFonts()
	posted := make(chan func(), 256)
	a := New()
	a.post = func(fn func()) {
		select {
		case posted <- fn:
		default:
		}
	}
	defer a.Close()

	dir := filepath.Join(t.TempDir(), "my repo")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	b := herdr.NewChatBackend(herdr.LocalHostID, "http://127.0.0.1:1")
	sel := &hdcSel{
		HostID:  herdr.LocalHostID,
		Backend: b,
		Pane:    herdr.ChatPane{ID: "p1", Agent: "claude", AgentStatus: "done"},
	}
	s := a.hdcSt()
	ps := s.pane(sel)
	s.store = herdr.NewChatStore(b, "p1")
	defer s.store.Stop()

	tt := ui.NewTester(func(c *ui.Context) {
		p := theme.Light()
		ui.Column(c).Fill().Background(p.Background).Children(func() {
			a.hdcChatView(c, p, s, ps, nil)
		})
	}, 900, 700)

	drain := func() {
		for {
			select {
			case fn := <-posted:
				fn()
			default:
				return
			}
		}
	}
	frames := func(n int) {
		for i := 0; i < n; i++ {
			drain()
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
		drain()
	}
	frames(2)

	// Drag and drop over the upper message area, well above the bottom composer.
	tt.DragFiles(450, 200)
	frames(1)
	if !ps.paneDrop {
		t.Fatal("dragging files over the Herdr chat message area was not accepted")
	}
	if !tt.DropFiles(450, 200, dir) {
		t.Fatal("Herdr chat message area refused the dropped folder")
	}
	frames(1)

	d := s.draft(ps.key)
	want := `"` + dir + `" `
	if d.text != want {
		t.Fatalf("draft text = %q, want %q", d.text, want)
	}
	if d.err != "" {
		t.Fatalf("unexpected draft error: %q", d.err)
	}
	if ps.paneDrop {
		t.Fatal("paneDrop remained true after drop completed")
	}
	// Cancel effect loops started by hdcChatView before closing.
	for _, ef := range ps.effects {
		if ef != nil && ef.cancel != nil {
			ef.cancel()
		}
	}
}

func TestN3bSendFilesFolderDrop(t *testing.T) {
	var (
		mu      sync.Mutex
		sent    []string
		uploads int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/herdr/rpc":
			var req struct {
				Method string         `json:"method"`
				Params map[string]any `json:"params"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err == nil && req.Method == "pane.send_text" {
				if text, _ := req.Params["text"].(string); text != "" {
					mu.Lock()
					sent = append(sent, text)
					mu.Unlock()
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{}})
		case "/api/herdr/upload":
			mu.Lock()
			uploads++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]string{"path": "/tmp/uploaded/file.txt"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	baseDir := t.TempDir()
	plainDir := filepath.Join(baseDir, "src")
	spaceDir := filepath.Join(baseDir, "my folder")
	if err := os.Mkdir(plainDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(spaceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	regularFile := filepath.Join(baseDir, "file.txt")
	if err := os.WriteFile(regularFile, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}

	waitSent := func(t *testing.T, posted chan func(), wantCount int) string {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if posted != nil {
				for {
					select {
					case fn := <-posted:
						fn()
					default:
						goto check
					}
				}
			}
		check:
			mu.Lock()
			n := len(sent)
			var last string
			if n >= wantCount {
				last = sent[wantCount-1]
			}
			mu.Unlock()
			if n >= wantCount {
				return last
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %d terminal send_text call(s)", wantCount)
		return ""
	}

	t.Run("local terminal pastes folder paths directly with bracketed paste", func(t *testing.T) {
		mu.Lock()
		sent, uploads = nil, 0
		mu.Unlock()

		posted := make(chan func(), 16)
		a := New()
		a.post = func(fn func()) { posted <- fn }
		defer a.Close()

		b := &herdr.Backend{HostID: herdr.LocalHostID, Base: srv.URL, HTTP: srv.Client()}
		st := &hdtScreenState{
			backend: b,
			paneID:  "p1",
			feed:    herdr.NewScreenFeed(b, "p1", func() bool { return false }, func() {}),
		}
		defer st.feed.Close()

		a.n3bSendFiles(st, []n3bFile{
			{path: plainDir, name: filepath.Base(plainDir)},
			{path: spaceDir, name: filepath.Base(spaceDir)},
		})

		got := waitSent(t, posted, 1)
		want := "\x1b[200~" + plainDir + ` "` + spaceDir + `" ` + "\x1b[201~"
		if got != want {
			t.Fatalf("sent text = %q, want %q", got, want)
		}
		mu.Lock()
		gotUploads := uploads
		mu.Unlock()
		if gotUploads != 0 {
			t.Fatalf("uploads = %d, want 0 for folder-only drop", gotUploads)
		}
	})

	t.Run("local terminal preserves order for mixed folder and file drop", func(t *testing.T) {
		mu.Lock()
		sent, uploads = nil, 0
		mu.Unlock()

		posted := make(chan func(), 16)
		a := New()
		a.post = func(fn func()) { posted <- fn }
		defer a.Close()

		b := &herdr.Backend{HostID: herdr.LocalHostID, Base: srv.URL, HTTP: srv.Client()}
		st := &hdtScreenState{
			backend: b,
			paneID:  "p1",
			feed:    herdr.NewScreenFeed(b, "p1", func() bool { return false }, func() {}),
		}
		defer st.feed.Close()

		a.n3bSendFiles(st, []n3bFile{
			{path: spaceDir, name: filepath.Base(spaceDir)},
			{path: regularFile, name: filepath.Base(regularFile)},
		})

		got := waitSent(t, posted, 1)
		want := "\x1b[200~" + `"` + spaceDir + `" /tmp/uploaded/file.txt ` + "\x1b[201~"
		if got != want {
			t.Fatalf("sent text = %q, want %q", got, want)
		}
		mu.Lock()
		gotUploads := uploads
		mu.Unlock()
		if gotUploads != 1 {
			t.Fatalf("uploads = %d, want 1", gotUploads)
		}
	})

	t.Run("remote, hc machine, rcRemote, and webFileUI terminals do not paste local folders", func(t *testing.T) {
		cases := []struct {
			name string
			pane *hdtPane
			rc   bool
			web  bool
		}{
			{
				name: "remote host",
				pane: &hdtPane{HostID: "mini", ID: "p1", Remote: true, Backend: &herdr.Backend{HostID: "mini", Base: srv.URL, HTTP: srv.Client()}},
			},
			{
				name: "hc machine",
				pane: &hdtPane{HostID: herdr.LocalHostID, ID: "p1", Machine: "gpu-box", Backend: &herdr.Backend{HostID: herdr.LocalHostID, Base: srv.URL, HTTP: srv.Client()}},
			},
			{
				name: "rcRemote app",
				rc:   true,
				pane: &hdtPane{HostID: herdr.LocalHostID, ID: "p1", Backend: &herdr.Backend{HostID: herdr.LocalHostID, Base: srv.URL, HTTP: srv.Client()}},
			},
			{
				name: "webFileUI",
				web:  true,
				pane: &hdtPane{HostID: herdr.LocalHostID, ID: "p1", Backend: &herdr.Backend{HostID: herdr.LocalHostID, Base: srv.URL, HTTP: srv.Client()}},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				mu.Lock()
				sent, uploads = nil, 0
				mu.Unlock()

				prevWeb := webFileUI
				webFileUI = tc.web
				defer func() { webFileUI = prevWeb }()

				posted := make(chan func(), 16)
				a := New()
				a.post = func(fn func()) { posted <- fn }
				defer a.Close()
				if tc.rc {
					a.rc.parent = &App{}
				}

				st := a.hdtScreenFor(tc.pane)
				defer st.close()

				a.n3bSendFiles(st, []n3bFile{{path: plainDir, name: filepath.Base(plainDir)}})
				time.Sleep(50 * time.Millisecond)

				mu.Lock()
				gotSent, gotUploads := len(sent), uploads
				mu.Unlock()
				if gotSent != 0 || gotUploads != 0 {
					t.Fatalf("got %d sends and %d uploads on %s, want 0", gotSent, gotUploads, tc.name)
				}
			})
		}
	})
}
