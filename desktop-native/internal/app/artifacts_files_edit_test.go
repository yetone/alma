package app

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
)

func TestArtEditEligibility(t *testing.T) {
	a := New()
	defer a.Close()
	s := &artState{wsID: "w", client: api.NewClient("http://example.invalid")}
	v := &s.files.view
	*v = artFileView{kind: artKindText, path: "main.py"}
	for _, f := range []*api.ArtFileContent{
		nil, {TooLarge: true}, {Truncated: true}, {Content: "a", Size: 4},
		{Content: "a\x00", Size: 2}, {Content: "\ufffd", Size: 3}, {Content: "a\r\nb\n", Size: 5},
	} {
		v.content = f
		if a.artCanEdit(s) {
			t.Errorf("unsafe preview editable: %+v", f)
		}
	}
	v.content = &api.ArtFileContent{Content: "\ufffd", Size: 3, ValidUTF8: true}
	if !a.artCanEdit(s) {
		t.Fatal("literal replacement character blocked")
	}
	s.wsRemoteHostID = "ssh"
	if a.artCanEdit(s) {
		t.Fatal("remote workspace cannot enforce conditional writes")
	}
	s.wsRemoteHostID = ""
	v.content = &api.ArtFileContent{}
	for _, v.path = range []string{"../other", "/outside.py", "D:/outside.py", "a%20b.py"} {
		if a.artCanEdit(s) {
			t.Errorf("unsafe path editable: %s", v.path)
		}
	}
	for _, v.path = range []string{"empty.py", "README.md", "table.csv", "table.tsv", "plain.txt"} {
		if !a.artCanEdit(s) {
			t.Errorf("empty file not editable: %s", v.path)
		}
		a.artBeginEdit(s)
		if (s.files.edit.code == nil) != (artIsMarkdown(v.path) || artIsDelimited(v.path)) {
			t.Errorf("wrong editor for %s", v.path)
		}
	}
	v.path = "src/main.py"
	a.artBeginEdit(s)
	s.files.edit.code.Buffer.Set("draft\n")
	if !s.artHasDraft(a, "src") || !s.artHasDraft(a, v.path) || s.artHasDraft(a, "sr") {
		t.Fatal("draft path protection")
	}
	s.files.parkEdit()
	if !s.artHasDraft(a, "src") {
		t.Fatal("parked draft unprotected")
	}
	s.wsID = "other"
	if s.artHasDraft(a, "src") {
		t.Fatal("draft protection leaked across workspaces")
	}
	s.wsID = "w"
	s.files.edit = s.files.drafts[s.editTarget(a, v.path)]
	a.c1Art().stream.files = []c1ArtStreamFile{{path: v.path, streaming: true}}
	a.c1ArtStreamView(s)
	if a.artCanEdit(s) || s.files.edit == nil || !s.files.edit.conflict || s.files.edit.forDisk(s.files.edit.value()) != "draft\n" {
		t.Fatal("stream replaced the draft or allowed saving")
	}
}

func TestArtEditPython(t *testing.T) {
	fxWithLang(t, "en")
	t.Setenv("ALMA_NATIVE_PREFS", filepath.Join(t.TempDir(), "prefs.json"))
	const original = "\ufeffprint(1)\r\n"
	var disk atomic.Value
	disk.Store(original)
	var writes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/workspaces/w/files/main.py" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if r.Method == http.MethodPut {
			var in struct{ EditedContent, ExpectedSha256 string }
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.ExpectedSha256 != fmt.Sprintf("%x", sha256.Sum256([]byte(disk.Load().(string)))) {
				t.Errorf("save precondition: %+v, %v", in, err)
			}
			disk.Store(in.EditedContent)
			writes.Add(1)
			fmt.Fprint(w, `{"success":true}`)
			return
		}
		text := disk.Load().(string)
		json.NewEncoder(w).Encode(api.ArtFileContent{Path: "main.py", Content: text, Size: int64(len(text))})
	}))
	defer srv.Close()
	a, _ := liveApp()
	defer a.Close()
	a.defaultModel = "p:m"
	a.draft[a.current] = "chat draft"
	tt, s, frames := fileTreeFixture(t, a)
	s.client = api.NewClient(srv.URL)
	s.pollAt = time.Now().Add(time.Hour)
	s.wsID, s.wsPath, s.explorerCollapsed = "w", t.TempDir(), true
	st := &s.files
	posted := make(chan func(), 8)
	a.post = func(fn func()) { posted <- fn }
	// The live composer also posts UI work. Wait for the requested file
	// transition, not just the first callback in the queue.
	until := func(done func() bool) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for !done() {
			select {
			case fn := <-posted:
				fn()
			case <-deadline:
				t.Fatalf("no file response for %s: edit=%+v", st.view.path, st.edit)
			}
		}
	}
	edit := func(text string) {
		t.Helper()
		frames()
		if st.edit == nil || st.edit.code == nil || st.edit.code.Buffer.Language() == nil || st.edit.code.Buffer.Language().Name != "Python" {
			t.Fatal("Python should open directly in the code editor")
		}
		for _, r := range tt.FindAll("main.py") {
			if r.H > 50 { // the editor, not the filename in its header
				tt.ClickAt(r.X+r.W/2, r.Y+8)
			}
		}
		frames()
		if !st.edit.code.Focused() {
			t.Fatalf("editor click did not focus: %v", tt.FindAll("main.py"))
		}
		tt.Key(ui.Cmd, ui.KeyA)
		tt.Type(text)
		tt.Frame()
		if st.edit == nil || st.edit.value() != text {
			t.Fatalf("edit did not take input: %+v", st.edit)
		}
	}
	a.artSelectFile(s, "main.py")
	until(func() bool { return !st.view.loading })
	edit("print(2)\n")
	first := st.edit
	tt.Key(ui.Cmd, ui.KeyA)
	tt.SetClipboard("粘贴")
	tt.Key(ui.Cmd, ui.KeyV)
	frames()
	if first.value() != "粘贴" || a.draft[a.current] != "chat draft" {
		t.Fatalf("paste routed incorrectly: %q / %q", first.value(), a.draft[a.current])
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	frames()
	if first.value() == "粘贴" || a.draft[a.current] != "chat draft" {
		t.Fatal("undo routed incorrectly")
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Compose("ni", 2)
	tt.Frame()
	tt.Type("你")
	tt.Frame()
	if first.value() != "你" || a.draft[a.current] != "chat draft" {
		t.Fatal("composition leaked into the file or composer")
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("def answer")
	tt.Type("(")
	tt.Frame()
	if first.value() != "def answer()" || first.code.Cursor() != len("def answer(") {
		t.Fatalf("pair: %q, cursor %d", first.value(), first.code.Cursor())
	}
	tt.Type(")")
	tt.Type(":")
	tt.Key(0, ui.KeyEnter)
	tt.Type("return 42")
	tt.Frame()
	if first.value() != "def answer():\n    return 42" {
		t.Fatalf("Python indentation: %q", first.value())
	}
	edit("print(2)\n")
	a.artSelectFile(s, "app.exe")
	frames()
	a.artSelectFile(s, "main.py")
	if st.edit != first {
		t.Fatal("switch lost draft")
	}
	frames()
	tt.Key(ui.Cmd, ui.KeyS)
	frames()
	if !first.saving || a.draft[a.current] != "chat draft" || len(a.stash.entries) != 0 {
		t.Fatal("Ctrl+S should save the file and leave the composer alone")
	}
	st.leave(a, s)
	s.wsID = "other"
	st.view = artFileView{path: "main.py", kind: artKindText, content: &api.ArtFileContent{}}
	a.artBeginEdit(s)
	other := st.edit
	until(func() bool { return !first.saving })
	if st.edit != other || disk.Load() != "\ufeffprint(2)\r\n" || len(st.drafts) != 0 {
		t.Fatalf("late save: %q, wrong editor or stale draft", disk.Load())
	}
	st.leave(a, s)
	s.wsID = "w"
	st.loaded = true
	a.artSelectFile(s, "main.py")
	until(func() bool { return !st.view.loading })
	edit("print(3)")
	if err := tt.Click(cmpFieldName(false)); err != nil {
		t.Fatal(err)
	}
	frames()
	tt.Key(ui.Cmd, ui.KeyS)
	frames()
	if a.draft[a.current] != "" || len(a.stash.entries) != 1 || a.stash.entries[0].Text != "chat draft" || st.edit.saving {
		t.Fatal("Ctrl+S in the composer should still stash its draft")
	}
	disk.Store("elsewhere")
	if err := tt.Click("Save"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	until(func() bool { return st.edit == nil || !st.edit.saving })
	if st.edit == nil || st.edit.value() != "print(3)" || st.edit.err == "" || writes.Load() != 1 {
		t.Fatal("external change overwritten or unsaved edits lost")
	}
	frames()
	save, ok := tt.Find("Save")
	if !ok {
		t.Fatal("missing save button")
	}
	tt.ClickAt(save.X, save.Y+150)
	tt.Key(0, ui.KeyEscape)
	frames()
	if st.edit == nil || st.edit.value() != "print(3)" || !st.edit.conflict {
		t.Fatal("Escape discarded the conflicted draft")
	}
	if err := tt.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	until(func() bool { return st.view.content != nil && st.view.content.Content == "elsewhere" })
	if st.edit != nil || st.view.content.Content != "elsewhere" || writes.Load() != 1 {
		t.Fatal("cancel did not return to the latest preview")
	}
	frames()
	if err := tt.Click("Preview"); err != nil {
		t.Fatal(err)
	}
	frames()
	previous := st.view.content
	previousCode := st.edit.code
	if !previousCode.ReadOnly || st.edit.source != previous || previousCode.Buffer.Language().Name != "Python" {
		t.Fatal("preview did not highlight the disk copy")
	}
	if err := tt.Click("Edit"); err != nil {
		t.Fatal(err)
	}
	edit("print(4)")
	tt.Key(ui.Cmd, ui.KeyS)
	frames()
	until(func() bool { return st.edit == nil || !st.edit.saving })
	frames()
	if st.edit == nil || st.edit.active() || st.edit.code.Buffer.Modified() ||
		st.view.content == previous || st.edit.source != st.view.content || st.view.content.Content != "print(4)" ||
		st.edit.value() != "print(4)" || st.edit.code.Buffer.Language().Name != "Python" {
		t.Fatal("save did not refresh the highlighted source")
	}
	if err := tt.Click("Preview"); err != nil {
		t.Fatal(err)
	}
	frames()
	if st.edit.code != previousCode || !previousCode.ReadOnly || st.edit.source != st.view.content || st.edit.value() != "print(4)" {
		t.Fatal("the original highlighted preview is stale after saving")
	}
	if err := tt.Click("Edit"); err != nil {
		t.Fatal(err)
	}
	frames()
	// A Write input can be complete before the tool has written the file.
	// Even an empty input must not become an editable disk snapshot.
	stream := &a.c1Art().stream
	stream.files = []c1ArtStreamFile{{path: "main.py"}}
	frames()
	if st.edit != nil || a.artCanEdit(s) {
		t.Fatal("opened an editor on the agent's pending write")
	}
	disk.Store("agent")
	stream.files = nil
	frames()
	until(func() bool { return !st.view.loading })
	frames()
	if st.edit == nil || st.edit.value() != "agent" {
		t.Fatal("clean editor did not follow agent write")
	}
	edit("local")
	disk.Store("changed outside")
	st.fileChanged(a, s, "main.py", "change")
	until(func() bool { return st.edit != nil && st.edit.conflict })
	a.artSaveDraft(s)
	if st.edit.value() != "local" || st.edit.err == "" || st.edit.saving || writes.Load() != 2 {
		t.Fatal("watcher conflict must keep the draft and block saves")
	}
}
