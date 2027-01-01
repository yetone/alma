//go:build e2e

package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/herdr"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// hdtFilesHost is a computer whose clipboard takes files and offers them.
type hdtFilesHost struct {
	mu    sync.Mutex
	got   []string          // keys and clipboard_files, as they came
	up    map[string][]byte // upload id → bytes
	parts int
	conn  *websocket.Conn
	serve map[string][]byte // offered id → bytes
	slow  time.Duration     // each part's
}

func (h *hdtFilesHost) sent() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.got)
}

func (h *hdtFilesHost) say(m map[string]any) {
	b, _ := json.Marshal(m)
	h.mu.Lock()
	c := h.conn
	h.mu.Unlock()
	_ = c.Write(context.Background(), websocket.MessageText, b)
}

func (h *hdtFilesHost) start(t *testing.T, f *hdtFixtures, takesFiles bool) *httptest.Server {
	h.up = map[string][]byte{}
	mux := http.NewServeMux()
	mux.HandleFunc("/ws/screen", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		if r.URL.Query().Get("files") != "1" {
			t.Errorf("the viewer didn't ask for files: %s", r.URL.RawQuery)
		}
		h.mu.Lock()
		h.conn = c
		h.mu.Unlock()
		h.say(map[string]any{"type": "status", "bound": true, "width": 320, "height": 208, "clipboardFiles": takesFiles})
		h.say(map[string]any{"type": "frame", "data": base64.StdEncoding.EncodeToString(f.desk)})
		for {
			_, data, err := c.Read(r.Context())
			if err != nil {
				return
			}
			var msg map[string]any
			if json.Unmarshal(data, &msg) != nil {
				continue
			}
			h.mu.Lock()
			switch msg["type"] {
			case "key":
				h.got = append(h.got, "key "+hdtFullStr(msg["key"]))
			case "clipboard_files":
				var paths []string
				for _, p := range msg["paths"].([]any) {
					paths = append(paths, hdtFullStr(p))
				}
				h.got = append(h.got, "files "+strings.Join(paths, "|")+" paste="+strconv.FormatBool(msg["paste"] == true))
			}
			h.mu.Unlock()
		}
	})
	mux.HandleFunc("POST /api/herdr/upload", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		body, _ := io.ReadAll(r.Body)
		time.Sleep(h.slow)
		h.mu.Lock()
		defer h.mu.Unlock()
		if off, _ := strconv.Atoi(q.Get("offset")); off != len(h.up[q.Get("upload")]) {
			w.WriteHeader(http.StatusConflict)
			return
		}
		h.up[q.Get("upload")] = append(h.up[q.Get("upload")], body...)
		h.parts++
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"path": "/there/" + q.Get("name"), "size": len(h.up[q.Get("upload")])})
	})
	mux.HandleFunc("GET /api/herdr/screen-file", func(w http.ResponseWriter, r *http.Request) {
		b := h.serve[r.URL.Query().Get("id")]
		off, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		time.Sleep(h.slow)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(b[min(off, len(b)):min(off+2<<20, len(b))])
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// TestE2EHdtRemoteFiles: files pasted or dropped on another computer's
// screen go there, and files copied there come to this clipboard
// (X: @Tomyu_2034).
func TestE2EHdtRemoteFiles(t *testing.T) {
	f := hdtLoadFixtures(t)
	host := &hdtFilesHost{serve: map[string][]byte{"id1": bytes.Repeat([]byte("0123456789"), 300_000), "id2": []byte("two"), "id3": []byte("big")}}
	srv := host.start(t, f, true)
	t.Setenv("TMPDIR", t.TempDir())
	pane := &hdtPane{HostID: "mini", HostName: "Studio Mac", ID: "p1", Remote: true, Backend: &herdr.Backend{HostID: "mini", Base: srv.URL}}
	a, p, tt := hdtE2E(t, 1014, 700, func(a *App, c *ui.Context, pal *theme.Palette) {
		ui.Column(c).Width(220).FillHeight().Background(pal.Muted)
		ui.Column(c).Grow(1).FillHeight().Children(func() { a.hdtRemoteScreen(c, pal, pane, func() {}) })
	})
	t.Cleanup(func() {
		if st := a.hdt().remotes[pane.HostID]; st != nil {
			st.live.Close()
		}
		hdtMu.Lock()
		delete(hdtStates, a)
		hdtMu.Unlock()
	})
	a.cv.page = herdr.ScreenRoute(pane.HostID)
	p.until(t, "the remote picture", 15*time.Second, tt, func() bool {
		st := a.hdt().remotes[pane.HostID]
		return st != nil && st.img != nil && st.live.State().Phase == herdr.ScreenLivePhase && st.live.State().ClipFiles
	})
	st := a.hdt().remotes[pane.HostID]
	st.focusReq = true
	hdtSettle(p, tt, 300*time.Millisecond)

	dir := t.TempDir()
	big := filepath.Join(dir, "报告 5 MB.bin") // three parts
	want := bytes.Repeat([]byte("abcde"), 1<<20)
	small := filepath.Join(dir, "note.txt")
	_ = os.WriteFile(big, want, 0o644)
	_ = os.WriteFile(small, []byte("hi"), 0o644)
	clip := func(paths ...string) {
		d, err := transfer.FileData(paths...)
		if err != nil {
			t.Fatal(err)
		}
		tt.SetClipboardData(d)
	}

	// Pasted: up in parts, then onto that clipboard and pasted there.
	host.slow = 300 * time.Millisecond
	clip(big)
	tt.Key(ui.Cmd, ui.KeyV)
	p.until(t, "the upload under way", 5*time.Second, tt, func() bool { return st.files.done > 0 })
	shot(t, tt, "hdt-remote-files-sending")
	p.until(t, "the pasted file there", 15*time.Second, tt, func() bool {
		return slices.Contains(host.sent(), "files /there/报告 5 MB.bin paste=true")
	})
	host.mu.Lock()
	for _, b := range host.up {
		if !bytes.Equal(b, want) {
			t.Errorf("the file came as %d bytes, want %d unchanged", len(b), len(want))
		}
	}
	parts := host.parts
	host.mu.Unlock()
	if parts != 3 {
		t.Errorf("sent in %d parts, want 3", parts)
	}

	// Pasted again: it is there already.
	tt.Key(ui.Cmd, ui.KeyV)
	p.until(t, "the second paste", 5*time.Second, tt, func() bool {
		n := 0
		for _, s := range host.sent() {
			if strings.HasPrefix(s, "files ") {
				n++
			}
		}
		return n == 2
	})
	if host.parts != parts {
		t.Errorf("the same file went up again")
	}

	// Dropped on the picture: on that clipboard, and said so.
	host.slow = 0
	r, _ := hdtFullSurface(tt)
	if !tt.DropFiles(r.X+r.W/2, r.Y+r.H/2, small, dir) {
		t.Fatal("the picture takes no dropped files")
	}
	p.until(t, "the dropped file there", 10*time.Second, tt, func() bool {
		return slices.Contains(host.sent(), "files /there/note.txt paste=false")
	})
	ready := i18n.T("herdr.remoteScreen.filesReady", "Ready to paste there: {{name}}", "name", "note.txt")
	p.until(t, "the note", 5*time.Second, tt, func() bool { return tt.HasText(ready) })
	shot(t, tt, "hdt-remote-files-ready")
	p.until(t, "the note going", 8*time.Second, tt, func() bool { return !tt.HasText(ready) })

	// Copied there: here by itself, both files, though their names match.
	host.say(map[string]any{"type": "clipboard_files", "files": []map[string]any{
		{"id": "id1", "name": "../same.txt", "size": 3_000_000}, {"id": "id2", "name": "same.txt", "size": 3}}})
	var here []string
	p.until(t, "the files here", 10*time.Second, tt, func() bool {
		d := tt.ClipboardData()
		here, _ = d.Files()
		return len(here) == 2 && here[0] != big
	})
	for i, id := range []string{"id1", "id2"} {
		if b, err := os.ReadFile(here[i]); err != nil || !bytes.Equal(b, host.serve[id]) || filepath.Base(here[i]) != "same.txt" {
			t.Errorf("%s came as %q (%d bytes, %v)", id, here[i], len(b), err)
		}
	}
	shot(t, tt, "hdt-remote-files-here")

	// Pasted back there, they need no trip: that clipboard has them.
	tt.Key(ui.Cmd, ui.KeyV)
	p.until(t, "a plain paste", 5*time.Second, tt, func() bool { return slices.Contains(host.sent(), "key cmd+v") })

	// Too much to bring unasked waits for a click.
	host.say(map[string]any{"type": "clipboard_files", "files": []map[string]any{{"id": "id3", "name": "film.mov", "size": int64(3) << 30}}})
	offer := i18n.T("herdr.remoteScreen.filesOffer", "Get {{name}} ({{size}})", "name", "film.mov", "size", aboutBytes(3<<30))
	p.until(t, "the offer", 5*time.Second, tt, func() bool { return tt.HasText(offer) })
	shot(t, tt, "hdt-remote-files-offer")

	// Only folders: said, nothing sent.
	n := len(host.sent())
	clip(dir)
	tt.Key(ui.Cmd, ui.KeyV)
	hdtSettle(p, tt, 200*time.Millisecond)
	if len(host.sent()) != n {
		t.Errorf("a folder sent %q", host.sent()[n:])
	}
	if st.files.note != hdtFoldersNote() {
		t.Errorf("a folder says %q", st.files.note)
	}
}

// TestE2EHdtRemoteFilesOldAlma: an Alma there that takes no files says to
// update it, and nothing goes up.
func TestE2EHdtRemoteFilesOldAlma(t *testing.T) {
	f := hdtLoadFixtures(t)
	host := &hdtFilesHost{}
	srv := host.start(t, f, false)
	pane := &hdtPane{HostID: "mini", HostName: "Studio Mac", ID: "p1", Remote: true, Backend: &herdr.Backend{HostID: "mini", Base: srv.URL}}
	a, p, tt := hdtE2E(t, 1014, 700, func(a *App, c *ui.Context, pal *theme.Palette) {
		ui.Column(c).Grow(1).FillHeight().Children(func() { a.hdtRemoteScreen(c, pal, pane, func() {}) })
	})
	t.Cleanup(func() {
		if st := a.hdt().remotes[pane.HostID]; st != nil {
			st.live.Close()
		}
		hdtMu.Lock()
		delete(hdtStates, a)
		hdtMu.Unlock()
	})
	a.cv.page = herdr.ScreenRoute(pane.HostID)
	p.until(t, "the remote picture", 15*time.Second, tt, func() bool {
		st := a.hdt().remotes[pane.HostID]
		return st != nil && st.img != nil && st.live.State().Phase == herdr.ScreenLivePhase
	})
	a.hdt().remotes[pane.HostID].focusReq = true
	hdtSettle(p, tt, 300*time.Millisecond)
	file := filepath.Join(t.TempDir(), "note.txt")
	_ = os.WriteFile(file, []byte("hi"), 0o644)
	d, err := transfer.FileData(file)
	if err != nil {
		t.Fatal(err)
	}
	tt.SetClipboardData(d)
	tt.Key(ui.Cmd, ui.KeyV)
	p.until(t, "the note", 5*time.Second, tt, func() bool {
		return tt.HasText(i18n.T("herdr.remoteScreen.filesUpdate", "Update Alma on that computer to copy files."))
	})
	shot(t, tt, "hdt-remote-files-update")
	if host.parts != 0 || len(host.sent()) != 0 {
		t.Errorf("sent %d parts and %q to an Alma that takes no files", host.parts, host.sent())
	}
}
