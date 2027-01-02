package turns

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// TestRemoteRel: path.posix.relative(root, p) || '.'.
func TestRemoteRel(t *testing.T) {
	w := &nativeWorkspace{root: "/srv/proj", remote: &remoteWorkspace{}}
	for p, want := range map[string]string{
		"/srv/proj":          ".",
		"/srv/proj/a/b.txt":  "a/b.txt",
		"/srv/other/x":       "../other/x",
		"/":                  "../..",
		"/srv/project":       "../project",
		"/srv/proj/./a/../b": "b",
	} {
		if got := w.remoteRel(p); got != want {
			t.Errorf("rel(%q) = %q, want %q", p, got, want)
		}
	}
}

// TestRemoteResolve: resolveWorkspacePath's remote rules; what Go cannot
// match (the host's ~, a trailing slash posix.normalize keeps) goes to Node.
func TestRemoteResolve(t *testing.T) {
	w := &nativeWorkspace{root: "/srv/proj", remote: &remoteWorkspace{}}
	for in, want := range map[string]string{
		"a.txt":         "/srv/proj/a.txt",
		"./x/../y":      "/srv/proj/y",
		"/etc//hosts":   "/etc/hosts",
		"../up":         "/srv/up",
		"/":             "/",
		"~":             "",
		"~/a":           "",
		"/tmp/dir/":     "",
		"":              "",
		"  ":            "",
		"a\x00b":        "",
		"dir\\with\\bs": "/srv/proj/dir\\with\\bs",
	} {
		got, err := w.remoteResolve(in)
		if want == "" {
			if err != errNativeFallback {
				t.Errorf("resolve(%q) = %q, %v; want fallback", in, got, err)
			}
			continue
		}
		if err != nil || got != want {
			t.Errorf("resolve(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

type fakeRemoteFS struct {
	script string
	code   int
}

func (f *fakeRemoteFS) Call(context.Context, string, string, map[string]any, time.Duration) (json.RawMessage, error) {
	return nil, errNativeFallback
}

func (f *fakeRemoteFS) Exec(_ string, script string, _ time.Duration) ([]byte, []byte, int, error) {
	f.script = script
	return []byte("out"), nil, f.code, nil
}

// TestRemoteRgScript: grep.ts's script, with buildPosixGrepFallback.
func TestRemoteRgScript(t *testing.T) {
	fs := &fakeRemoteFS{}
	w := &nativeWorkspace{root: "/r", remote: &remoteWorkspace{fs: fs, hostID: "h"}}
	o := remoteGrepOpts{ignoreCase: true, context: []string{"-A", "2", "-C", "1"}, glob: "*.go", headLimit: 5, mode: "content", pattern: "it's", searchTarget: "."}
	if _, ok := w.remoteRg("/r/a b", []string{"-n", "-e", "it's", "--", "."}, o); !ok {
		t.Fatal("exit 0 handed back")
	}
	want := `cd '/r/a b' || exit 96; if command -v rg >/dev/null 2>&1; then rg '-n' '-e' 'it'\''s' '--' '.'; else grep '-r' '-E' '--exclude-dir=.git' '-i' '-n' '-A' '2' '-C' '1' '--include=*.go' '-m' '5' '-e' 'it'\''s' '--' '.'; fi`
	if fs.script != want {
		t.Errorf("script\n got %s\nwant %s", fs.script, want)
	}
	o = remoteGrepOpts{mode: "count", pattern: "--flag", searchTarget: "-file.txt", lineNumbers: false, hasLineNumbers: true}
	w.remoteRg("/r", []string{"-c", "-e", "--flag", "--", "-file.txt"}, o)
	if want := `cd '/r' || exit 96; if command -v rg >/dev/null 2>&1; then rg '-c' '-e' '--flag' '--' '-file.txt'; else grep '-r' '-E' '--exclude-dir=.git' '-c' '-e' '--flag' '--' '-file.txt'; fi`; fs.script != want {
		t.Errorf("count script\n got %s\nwant %s", fs.script, want)
	}
	w.remoteRg("/r", []string{"-U", "x"}, remoteGrepOpts{rgOnly: true})
	if want := `cd '/r' || exit 96; if command -v rg >/dev/null 2>&1; then rg '-U' 'x'; else echo rg-required >&2; exit 94; fi`; fs.script != want {
		t.Errorf("rg-only script\n got %s\nwant %s", fs.script, want)
	}
	for _, code := range []int{2, 94, 96} {
		fs.code = code
		if _, ok := w.remoteRg("/r", nil, remoteGrepOpts{}); ok {
			t.Errorf("exit %d not handed back", code)
		}
	}
}
