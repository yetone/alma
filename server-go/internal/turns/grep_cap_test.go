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

func TestGrepCut(t *testing.T) {
	for _, c := range []struct {
		in  string
		max int
		out string
		cut bool
	}{
		{"a\nb\nc\n", 0, "a\nb\nc\n", false},
		{"a\nb\nc\n", 2, "a\nb\n", true},
		{"a\nb\nc\n", 3, "a\nb\nc\n", false},
		{"a\nb\nc", 5, "a\nb\nc", false},
	} {
		got, cut := grepCut([]byte(c.in), c.max)
		if string(got) != c.out || cut != c.cut {
			t.Errorf("grepCut(%q, %d) = %q %v", c.in, c.max, got, cut)
		}
	}
	line := strings.Repeat("x", 1000) + "\n"
	big := strings.Repeat(line, 200)
	got, cut := grepCut([]byte(big), 0)
	if !cut || len(got) > grepMaxBytes || len(got)%len(line) != 0 {
		t.Errorf("byte cap: %d %v", len(got), cut)
	}
	long := strings.Repeat("é", grepMaxBytes)
	got, cut = grepCut([]byte(long), 0)
	if !cut || len(got) > grepMaxBytes || !strings.HasPrefix(long, string(got)) || len(got)%2 != 0 {
		t.Errorf("one long line: %d %v", len(got), cut)
	}
}

// head_limit caps the whole answer, not each file (Discord: tangcuyu: a
// whole-repo Grep answered 432 MB and took the server down).
func TestGrepHeadLimitIsGlobal(t *testing.T) {
	if _, err := exec.LookPath("rg"); err != nil {
		t.Skip("rg not installed")
	}
	root := t.TempDir()
	for i := 0; i < 20; i++ {
		os.WriteFile(filepath.Join(root, "f"+string(rune('a'+i))+".txt"), []byte("hit 1\nhit 2\nhit 3\n"), 0o644)
	}
	w := &nativeWorkspace{root: root}
	ctx := context.Background()
	out, err := w.grep(ctx, jsjson.Obj("pattern", "hit", "path", ".", "output_mode", "content", "head_limit", float64(5), "offset", float64(0)))
	if err != nil {
		t.Fatal(err)
	}
	o := out.(*jsjson.Object)
	if ms, _ := o.Get("matches"); len(ms.([]any)) != 5 {
		t.Errorf("content matches: %d, want 5", len(ms.([]any)))
	}
	if tr, _ := o.Get("truncated"); tr != true {
		t.Errorf("content not marked truncated: %s", jsjson.MarshalString(o))
	}
	out, _ = w.grep(ctx, jsjson.Obj("pattern", "hit", "path", ".", "output_mode", "content", "head_limit", float64(5), "offset", float64(3)))
	if ms, _ := out.(*jsjson.Object).Get("matches"); len(ms.([]any)) != 5 {
		t.Errorf("content offset 3 matches: %d, want 5", len(ms.([]any)))
	}
	out, _ = w.grep(ctx, jsjson.Obj("pattern", "hit", "path", ".", "output_mode", "files_with_matches", "head_limit", float64(4), "offset", float64(0)))
	if fs, _ := out.(*jsjson.Object).Get("files"); len(fs.([]any)) != 4 {
		t.Errorf("files: %d, want 4", len(fs.([]any)))
	}

	// No head_limit: the answer still stops at grepMaxBytes.
	line := strings.Repeat("y", 200) + " hit\n"
	os.WriteFile(filepath.Join(root, "big.txt"), []byte(strings.Repeat(line, 5000)), 0o644)
	out, err = w.grep(ctx, jsjson.Obj("pattern", "hit", "path", "big.txt", "output_mode", "content", "offset", float64(0)))
	if err != nil {
		t.Fatal(err)
	}
	o = out.(*jsjson.Object)
	raw, _ := o.Get("rawOutput")
	if len(raw.(string)) > grepMaxBytes {
		t.Errorf("rawOutput %d bytes", len(raw.(string)))
	}
	if tr, _ := o.Get("truncated"); tr != true {
		t.Errorf("big not marked truncated")
	}
}

func TestGrepLeadingDashPatternAndTarget(t *testing.T) {
	if _, err := exec.LookPath("rg"); err != nil {
		t.Skip("rg not installed")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "-flags.txt"), []byte("use --dry-run or --verbose here\nplain line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w := &nativeWorkspace{root: root}
	ctx := context.Background()

	out, err := w.grep(ctx, jsjson.Obj("pattern", "--dry-run|--verbose", "path", ".", "output_mode", "content", "offset", float64(0)))
	if err != nil {
		t.Fatalf("leading-dash pattern failed: %v", err)
	}
	ms, _ := out.(*jsjson.Object).Get("matches")
	if len(ms.([]any)) != 1 {
		t.Fatalf("matches = %d, want 1 (%s)", len(ms.([]any)), jsjson.MarshalString(out))
	}

	out, err = w.grep(ctx, jsjson.Obj("pattern", "--verbose", "path", "-flags.txt", "output_mode", "files_with_matches", "offset", float64(0)))
	if err != nil {
		t.Fatalf("leading-dash file target failed: %v", err)
	}
	fs, _ := out.(*jsjson.Object).Get("files")
	if len(fs.([]any)) != 1 {
		t.Fatalf("files = %d, want 1 (%s)", len(fs.([]any)), jsjson.MarshalString(out))
	}
}
