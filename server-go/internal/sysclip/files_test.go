package sysclip

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// The files of each platform's tools, and when they are asked for.
func TestLookFindsCopiedFiles(t *testing.T) {
	type call struct {
		argv []string
		in   string
	}
	run := func(calls *[]call, answers map[string]string) Runner {
		return func(_ context.Context, argv, _ []string, in *string) (string, error) {
			c := call{argv: argv}
			if in != nil {
				c.in = *in
			}
			*calls = append(*calls, c)
			for k, v := range answers {
				if strings.Contains(strings.Join(argv, " "), k) {
					return v, nil
				}
			}
			return "", errors.New("exited with 1")
		}
	}
	none := func(string) string { return "" }

	var calls []call
	mac := &Clipboard{GOOS: "darwin", Getenv: none, Run: run(&calls, map[string]string{
		"pbpaste": "a b.pdf", "osascript": `["/Users/me/a b.pdf","/Users/me/é.txt"]` + "\n"})}
	got, ok := mac.Look(context.Background(), nil)
	if want := (Look{Text: "a b.pdf", Files: []string{"/Users/me/a b.pdf", "/Users/me/é.txt"}, Checked: true}); !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("mac: %+v", got)
	}
	// The same text again: the slower process stays off.
	calls = nil
	same := "a b.pdf"
	if got, ok = mac.Look(context.Background(), &same); !ok || got.Checked || len(calls) != 1 {
		t.Fatalf("mac again: %+v after %d processes", got, len(calls))
	}

	win := &Clipboard{GOOS: "windows", Getenv: none, Run: run(&calls, map[string]string{
		"FileDropList": "\x00C:\\Users\\me\\a.pdf\nD:\\b c.txt\n"})}
	if got, ok = win.Look(context.Background(), &same); !ok || got.Text != "" || !reflect.DeepEqual(got.Files, []string{`C:\Users\me\a.pdf`, `D:\b c.txt`}) {
		t.Fatalf("windows: %+v", got)
	}
	// Text with files: none. The NUL parts them.
	win.Run = run(&calls, map[string]string{"FileDropList": "two\nlines\x00"})
	if got, _ = win.Look(context.Background(), nil); got.Text != "two\nlines" || got.Files != nil || !got.Checked {
		t.Fatalf("windows text: %+v", got)
	}

	if runtime.GOOS != "windows" { // filepath.IsAbs is the server's own OS
		linux := &Clipboard{GOOS: "linux", Getenv: none, Run: run(&calls, map[string]string{
			"text/uri-list": "# copied\r\nfile:///home/me/a%20b.pdf\r\nhttps://example.com/x\r\nfile://localhost/tmp/c\r\n"})}
		if got, ok = linux.Look(context.Background(), nil); !ok || !reflect.DeepEqual(got.Files, []string{"/home/me/a b.pdf", "/tmp/c"}) {
			t.Fatalf("linux: %+v", got)
		}
		calls = nil
		if err := linux.WriteFiles(context.Background(), []string{"/home/me/a b.pdf"}); err == nil {
			// The fake answers uri-list calls: the write goes through it too.
			if last := calls[len(calls)-1]; last.in != "file:///home/me/a%20b.pdf\r\n" {
				t.Fatalf("linux write: %q", last.in)
			}
		} else {
			t.Fatal(err)
		}
	}
	if err := mac.WriteFiles(context.Background(), nil); err == nil {
		t.Fatal("no files were written")
	}
}

// The Mac's own pasteboard code, on a pasteboard of the test's own.
func TestMacFilesRoundTrip(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS")
	}
	old := macBoard
	macBoard = "$.NSPasteboard.pasteboardWithName('now.alma.test.sysclip')"
	defer func() { macBoard = old }()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, n := range []string{"a b.pdf", "-é 'x'.txt"} {
		p := filepath.Join(dir, n)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	c := &Clipboard{}
	if err := c.WriteFiles(context.Background(), paths); err != nil {
		t.Fatal(err)
	}
	out, err := c.run(context.Background(), []string{"osascript", "-l", "JavaScript", "-e", macScript(macReadFiles)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// macOS answers é in its own form (e + accent): the files are the same.
	var back []string
	if err := json.Unmarshal([]byte(out), &back); err != nil || len(back) != len(paths) {
		t.Fatalf("read %s", out)
	}
	for i, p := range back {
		a, err := os.Stat(p)
		b, err2 := os.Stat(paths[i])
		if err != nil || err2 != nil || !os.SameFile(a, b) {
			t.Fatalf("read %s", out)
		}
	}
}
