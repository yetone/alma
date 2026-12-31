package turns

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/ai/jsjson"
)

func TestReadTextPage(t *testing.T) {
	cases := []struct {
		text          string
		offset, limit int
		want          string
	}{
		{"a\r\nb\nc", 1, 2000, "a\nb\nc"},
		{"a\nb\nc\r", 1, 2000, "a\nb\nc\r"},
		{"a\nb\nc", 2, 1, "b\n\n[Showing lines 2-2 of 3. Use offset=3 to continue.]"},
		{"a\nb", 9, 2000, ""},
		{"x\n", 1, 2000, "x\n"},
	}
	for _, c := range cases {
		if got := readTextPage(c.text, c.offset, c.limit); got != c.want {
			t.Errorf("readTextPage(%q,%d,%d) = %q, want %q", c.text, c.offset, c.limit, got, c.want)
		}
	}
	long := strings.Repeat("x", 50*1024+1)
	if got := readTextPage(long+"\nb", 1, 2000); !strings.HasPrefix(got, "[Line 1 exceeds 50KB.") {
		t.Errorf("long first line: %q", got[:40])
	}
	half := strings.Repeat("y", 30*1024)
	got := readTextPage(half+"\n"+half+"\nz", 1, 2000)
	if want := half + "\n\n[Showing lines 1-1 of 3. (stopped before byte limit; no partial line returned) Use offset=2 to continue.]"; got != want {
		t.Errorf("byte budget: tail %q", got[len(got)-90:])
	}
	many := strings.Repeat("l\n", 2500)
	if got := readTextPage(many, 1, 5000); !strings.HasSuffix(got, "[Showing lines 1-2000 of 2501. Use offset=2001 to continue.]") {
		t.Errorf("line cap: %q", got[len(got)-70:])
	}
}

func TestStrReplace(t *testing.T) {
	type c struct {
		name, orig, old, new string
		all                  bool
		updated, preview     string
		repl, start          int
		write                bool
	}
	cases := []c{
		{name: "exact", orig: "one\ntwo\nthree", old: "two", new: "2", updated: "one\n2\nthree", preview: "one\n2\nthree", repl: 1, start: 2, write: true},
		{name: "replace_all", orig: "a-a-a", old: "a", new: "b", all: true, updated: "b-b-b", preview: "b-b-b", repl: 3, start: 1, write: true},
		{name: "crlf normalized", orig: "x\r\ny\r\nz", old: "x\ny", new: "p\nq", updated: "p\r\nq\r\nz", preview: "p\r\nq\r\nz", repl: 1, start: 1, write: true},
		{name: "crlf new string", orig: "x\r\ny", old: "y", new: "1\n2", updated: "x\r\n1\r\n2", preview: "x\r\n1\r\n2", repl: 1, start: 2, write: true},
		{name: "fuzzy trailing space", orig: "a  \nb\nc", old: "a\nb", new: "A  \nB", updated: "A\nB\nc", preview: "A\nB\nc", repl: 1, start: 1, write: true},
		{name: "fuzzy escapes", orig: "say \"hi\"\nend", old: `say \"hi\"`, new: "x", updated: "x\nend", preview: "x\nend", repl: 1, start: 1, write: true},
		{name: "no match", orig: "abc", old: "zzz", new: "y", preview: "abc"},
		{name: "delete", orig: "keep\ndrop\n", old: "drop\n", new: "", updated: "keep\n", preview: "keep\n", repl: 1, start: 2, write: true},
	}
	for _, tc := range cases {
		r, err := strReplace(tc.orig, tc.old, tc.new, tc.all)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if r.updated != tc.updated || r.preview != tc.preview || r.replacements != tc.repl || r.startLine != tc.start || r.write != tc.write {
			t.Errorf("%s: got %+v", tc.name, r)
		}
	}
	// The preview window is counted in UTF-16 units, like String.slice.
	orig := strings.Repeat("😀", 300) + "MARK" + strings.Repeat("é", 300)
	r, _ := strReplace(orig, "MARK", "NEW", false)
	if want := strings.Repeat("😀", 100) + "NEW" + strings.Repeat("é", 197); r.preview != want {
		t.Errorf("utf16 preview: got %d runes", len([]rune(r.preview)))
	}
}

func TestJSHelpers(t *testing.T) {
	if !isJSSpace('\ufeff') || isJSSpace('\u0085') || !isJSSpace('\u3000') {
		t.Error("isJSSpace")
	}
	for in, want := range map[string]struct {
		v    float64
		kind int
	}{
		"12": {12, jsNumFinite}, " 7 ": {7, jsNumFinite}, "": {0, jsNumFinite}, "1e3": {1000, jsNumFinite}, ".5": {0.5, jsNumFinite},
		"abc": {0, jsNumNaN}, "5e": {0, jsNumNaN}, "0x1A": {0, jsNumOther}, "Infinity": {0, jsNumOther}, "1e400": {0, jsNumOther},
	} {
		if v, k := jsNumber(in); v != want.v || k != want.kind {
			t.Errorf("jsNumber(%q) = %v,%d", in, v, k)
		}
	}
	if nodeExtname("/a/.png") != "" || nodeExtname("/a/b.PNG") != ".PNG" || nodeExtname("/a/b") != "" {
		t.Error("nodeExtname")
	}
	if !nativeInputNeedsNode(jsjson.Obj("content", "x {{alma-secret:k}}")) || nativeInputNeedsNode(jsjson.Obj("content", "ok")) {
		t.Error("nativeInputNeedsNode")
	}
	if !readNeedsNode(jsjson.Obj("file_path", "x.HEIC")) || readNeedsNode(jsjson.Obj("file_path", "x.JPG")) || readNeedsNode(jsjson.Obj("file_path", "x.go")) {
		t.Error("readNeedsNode")
	}
}

func TestNativeWorkspaceFiles(t *testing.T) {
	root := t.TempDir()
	w := &nativeWorkspace{root: root}
	p, _ := w.resolve("sub/f.txt")
	out, err := w.write(jsjson.Obj("file_path", "sub/f.txt", "content", "héllo\nworld", "create_directories", true), p)
	if err != nil {
		t.Fatal(err)
	}
	o := out.(*jsjson.Object)
	if o.GetString("file_path") != filepath.Join("sub", "f.txt") || o.Keys()[1] != "bytes_written" {
		t.Errorf("write: %v", jsjson.MarshalString(o))
	}
	if n, _ := o.Get("bytes_written"); n != float64(12) {
		t.Errorf("bytes_written %v", n)
	}
	got, err := w.read(jsjson.Obj("file_path", p, "offset", float64(2)), nil)
	if err != nil || got.(*jsjson.Object).GetString("content") != "world" {
		t.Errorf("read: %v %v", got, err)
	}
	ed, err := w.edit(jsjson.Obj("file_path", "sub/f.txt", "old_string", "world", "new_string", "there", "replace_all", false), p)
	if err != nil {
		t.Fatal(err)
	}
	if s := jsjson.MarshalString(ed); s != osPaths(`{"file_path":"sub/f.txt","replacements":1,"changed":true,"preview":"héllo\nthere","start_line":2,"diff":"@@ -1,2 +1,2 @@\n héllo\n-world\n+there"}`, "sub/f.txt") {
		t.Errorf("edit: %s", s)
	}
	if _, err := w.edit(jsjson.Obj("file_path", "sub/f.txt", "old_string", "absent", "new_string", "x", "replace_all", false), p); err == nil || !strings.Contains(err.Error(), "old_string not found") {
		t.Errorf("missing old_string should fail loudly: %v", err)
	}
	// Multi-hunk diff keeps distant edits as separate hunks without marking unchanged middle lines.
	var multi []string
	for i := 0; i < 20; i++ {
		if i == 1 || i == 18 {
			multi = append(multi, "TARGET")
		} else {
			multi = append(multi, "line "+string(rune('a'+i)))
		}
	}
	before := strings.Join(multi, "\n") + "\n"
	after := strings.ReplaceAll(before, "TARGET", "UPDATED")
	diff := buildEditDiff(before, after)
	if strings.Count(diff, "@@ ") != 2 || !strings.Contains(diff, "-TARGET\n+UPDATED") || strings.Contains(diff, "-line k") {
		t.Errorf("multi-hunk diff: %q", diff)
	}
	// Minified huge lines are bounded by editDiffMaxLineChars and editDiffMaxTotalChars.
	hugeBefore := strings.Repeat("a", 50000) + "NEEDLE" + strings.Repeat("b", 50000) + "\n"
	hugeAfter := strings.Replace(hugeBefore, "NEEDLE", "REPLACED", 1)
	hugeDiff := buildEditDiff(hugeBefore, hugeAfter)
	if len(hugeDiff) >= 2000 || !strings.Contains(hugeDiff, "... (+") {
		t.Errorf("huge diff not capped: len=%d", len(hugeDiff))
	}
	if _, err := w.read(jsjson.Obj("file_path", "missing.txt"), nil); err == nil || err.Error() != "File does not exist." {
		t.Errorf("missing file: %v", err)
	}
	os.WriteFile(filepath.Join(root, "bin.txt"), []byte{0xff, 0xfe}, 0o644)
	if out, err := w.read(jsjson.Obj("file_path", "bin.txt"), nil); err != nil || out.(*jsjson.Object).GetString("content") != "\ufffd\ufffd" {
		t.Errorf("invalid utf-8, as Node's toString (G466): %v %v", out, err)
	}
}

func TestNativeGrep(t *testing.T) {
	if _, err := exec.LookPath("rg"); err != nil {
		t.Skip("rg not installed")
	}
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "d"), 0o755)
	os.WriteFile(filepath.Join(root, "d", "a.txt"), []byte("alpha\n  beta  \nalpha2\n"), 0o644)
	os.WriteFile(filepath.Join(root, "b.txt"), []byte("nothing\n"), 0o644)
	w := &nativeWorkspace{root: root}
	ctx := context.Background()

	out, err := w.grep(ctx, jsjson.Obj("pattern", "alpha", "path", ".", "output_mode", "files_with_matches", "offset", float64(0)))
	if err != nil {
		t.Fatal(err)
	}
	if s := jsjson.MarshalString(out); s != osPaths(`{"cwd":".","pattern":"alpha","mode":"files_with_matches","files":["d/a.txt"],"engine":"ripgrep"}`, "./d/a.txt", "d/a.txt") {
		t.Errorf("files: %s", s)
	}
	out, _ = w.grep(ctx, jsjson.Obj("pattern", "beta", "path", "d/a.txt", "output_mode", "content", "offset", float64(0)))
	if s := jsjson.MarshalString(out); s != `{"cwd":"d","pattern":"beta","mode":"content","matches":[],"rawOutput":"2:  beta  \n","engine":"ripgrep"}` {
		// One file: rg prints no file name, so "2:  beta  " has no second colon and yields no match (as in Node).
		t.Errorf("single file content: %s", s)
	}
	out, _ = w.grep(ctx, jsjson.Obj("pattern", "alpha", "path", ".", "output_mode", "content", "offset", float64(1)))
	if s := jsjson.MarshalString(out); s != osPaths(`{"cwd":".","pattern":"alpha","mode":"content","matches":[{"file":"d/a.txt","line":3,"preview":"alpha2"}],"rawOutput":"./d/a.txt:1:alpha\n./d/a.txt:3:alpha2\n","engine":"ripgrep"}`, "./d/a.txt", "d/a.txt") {
		t.Errorf("content offset: %s", s)
	}
	out, _ = w.grep(ctx, jsjson.Obj("pattern", "alpha", "path", ".", "output_mode", "count", "offset", float64(0)))
	if s := jsjson.MarshalString(out); s != osPaths(`{"cwd":".","pattern":"alpha","mode":"count","counts":[{"file":"d/a.txt","count":2}],"engine":"ripgrep"}`, "./d/a.txt", "d/a.txt") {
		t.Errorf("count: %s", s)
	}
	out, _ = w.grep(ctx, jsjson.Obj("pattern", "zzz", "path", ".", "output_mode", "files_with_matches", "offset", float64(0)))
	if s := jsjson.MarshalString(out); s != `{"cwd":".","pattern":"zzz","mode":"files_with_matches","files":[],"engine":"ripgrep"}` {
		t.Errorf("no match: %s", s)
	}
	if _, err := w.grep(ctx, jsjson.Obj("pattern", "(", "path", ".", "output_mode", "content", "offset", float64(0))); err == nil || nodeWhyOf(err) != "" || !strings.Contains(err.Error(), "regex parse error") {
		t.Errorf("bad regex: %v", err) // G443: rg's error, as grep.ts throws it
	}
}

func TestKeyedLocks(t *testing.T) {
	k := &keyedLocks{locks: map[string]*keyedLock{}}
	u := k.lock("a")
	done := make(chan struct{})
	go func() { k.lock("a")(); close(done) }()
	select {
	case <-done:
		t.Fatal("second lock did not wait")
	default:
	}
	u()
	u() // idempotent
	<-done
	if len(k.locks) != 0 {
		t.Errorf("locks leaked: %d", len(k.locks))
	}
}

// osPaths spells each of paths, inside the JSON text s, the way this OS's
// tools print it: on Windows Node and Go both give backslashes.
func osPaths(s string, paths ...string) string {
	for _, p := range paths {
		m := jsjson.MarshalString(filepath.FromSlash(p))
		s = strings.ReplaceAll(s, p, m[1:len(m)-1])
	}
	return s
}
