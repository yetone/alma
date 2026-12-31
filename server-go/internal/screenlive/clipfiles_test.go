package screenlive

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// Files copied on the computer are offered to a viewer that takes them, by
// an id that dies with the next copy and with its socket; files it brings
// go on the clipboard and are pasted, and are not offered back.
func TestClipboardFiles(t *testing.T) {
	r := newRig(t, twoDisplays)
	dir := t.TempDir()
	file := func(n, body string) string {
		p := filepath.Join(dir, n)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	one, two := file("a b.pdf", "12345"), file("c.txt", "")
	folder := filepath.Join(dir, "folder")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	board, files := "before.pdf", []string{one}
	var wrote [][]string
	r.hub.d.ReadClipboard = func(context.Context) (string, bool) { mu.Lock(); defer mu.Unlock(); return board, true }
	r.hub.d.LookClipboard = func(_ context.Context, last *string) (string, []string, bool, bool) {
		mu.Lock()
		defer mu.Unlock()
		if last != nil && *last == board { // a Mac looks for files only when the text changed
			return board, nil, false, true
		}
		return board, files, true, true
	}
	r.hub.d.WriteClipboardFiles = func(_ context.Context, paths []string) error {
		mu.Lock()
		defer mu.Unlock()
		wrote = append(wrote, paths)
		board, files = filepath.Base(paths[0]), paths
		return nil
	}
	set := func(v string, f ...string) { mu.Lock(); board, files = v, f; mu.Unlock() }
	s := r.hub.Open(r.conn, Options{Files: true})
	t.Cleanup(s.Close)
	idle := func() bool { s.mu.Lock(); defer s.mu.Unlock(); return !s.clipReading }
	poll := func() {
		t.Helper()
		r.clock.advance(clipboardEvery())
		settle(t, "poll", idle)
	}
	settle(t, "baseline", idle)
	poll()
	if c := r.conn.sent("clipboard_files"); len(c) != 0 {
		t.Fatal("what was there before the socket was offered")
	}

	set("a b.pdf\rc.txt\rfolder", one, two, folder)
	r.clock.advance(clipboardEvery())
	settle(t, "copied", func() bool { return len(r.conn.sent("clipboard_files")) == 1 })
	offer := r.conn.sent("clipboard_files")[0]
	list, _ := offer.Val("files").([]any)
	if len(list) != 2 || jsonx.MarshalString(offer.Val("folders")) != "1" {
		t.Fatal(jsonx.MarshalString(offer))
	}
	first := list[0].(*jsonx.Object)
	if first.Val("name") != "a b.pdf" || jsonx.MarshalString(first.Val("size")) != "5" {
		t.Fatal(jsonx.MarshalString(first))
	}
	id, _ := first.Val("id").(string)
	if p, ok := r.hub.ClipFile(id); !ok || p != one {
		t.Fatalf("the id gives %q", p)
	}
	for _, no := range []string{"", one, id[:8]} {
		if _, ok := r.hub.ClipFile(no); ok {
			t.Fatalf("%q gave a file", no)
		}
	}
	// Their names, the text beside them, stay here.
	if c := r.conn.sent("clipboard"); len(c) != 0 {
		t.Fatal(jsonx.MarshalString(c[0]))
	}

	// Text again, then the next files: the first id is dead.
	set("just text")
	r.clock.advance(clipboardEvery())
	settle(t, "text", func() bool { return len(r.conn.sent("clipboard")) == 1 })
	set("c.txt", two)
	r.clock.advance(clipboardEvery())
	settle(t, "copied again", func() bool { return len(r.conn.sent("clipboard_files")) == 2 })
	if _, ok := r.hub.ClipFile(id); ok {
		t.Fatal("a file no longer copied can still be fetched")
	}

	// Files from the viewer: on the clipboard, pasted, not offered back.
	s.Message([]byte(jsonx.MarshalString(obj("type", "clipboard_files", "paths", []any{one, "relative.txt", "/x\ny"}, "paste", true))))
	settle(t, "pasted", func() bool { return len(r.helper.of("remote_input")) == 1 })
	mu.Lock()
	if len(wrote) != 1 || len(wrote[0]) != 1 || wrote[0][0] != one {
		t.Fatalf("wrote %v", wrote)
	}
	mu.Unlock()
	r.clock.advance(clipboardQuiet)
	poll()
	poll()
	if n := len(r.conn.sent("clipboard_files")); n != 2 {
		t.Fatalf("offered back: %d", n)
	}

	last, _ := r.conn.sent("clipboard_files")[1].Val("files").([]any)
	id, _ = last[0].(*jsonx.Object).Val("id").(string)
	s.Close()
	if _, ok := r.hub.ClipFile(id); ok {
		t.Fatal("a file outlived its socket")
	}
}

// A viewer that didn't ask for files (a phone, an older Alma) gets the text
// alone, as before.
func TestClipboardFilesOnlyWhenAsked(t *testing.T) {
	r := newRig(t, twoDisplays)
	var mu sync.Mutex
	board := "before"
	r.hub.d.ReadClipboard = func(context.Context) (string, bool) { mu.Lock(); defer mu.Unlock(); return board, true }
	r.hub.d.LookClipboard = func(context.Context, *string) (string, []string, bool, bool) {
		t.Error("looked for files")
		return "", nil, false, false
	}
	s := r.hub.Open(r.conn, Options{})
	t.Cleanup(s.Close)
	settle(t, "baseline", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return !s.clipReading })
	mu.Lock()
	board = "a.pdf"
	mu.Unlock()
	r.clock.advance(clipboardEvery())
	settle(t, "text", func() bool { return len(r.conn.sent("clipboard")) == 1 })
	if len(r.conn.sent("clipboard_files")) != 0 {
		t.Fatal("offered files nobody asked for")
	}
}
