package remotehosts

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func TestList(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".ssh", "conf.d"), 0o755)
	os.WriteFile(filepath.Join(home, ".ssh", "config"), []byte(`# comment ünicode
Include conf.d/extra ~/.ssh/config conf.d/*.conf
Host web Web *.wild !neg
  User deploy
  HostName=10.0.0.1
  Port 22x
Host web
  HostName ignored
  Port 2200
Match host foo
  User nobody
Host _a b-1 b.1 a
	Port abc
`), 0o644)
	os.WriteFile(filepath.Join(home, ".ssh", "conf.d", "extra"), []byte("Host zed\r\n  Port 0\n  Port 7\n"), 0o644)
	hosts, ok := List(home)
	if !ok {
		t.Fatal("not ok")
	}
	arr := make([]any, len(hosts))
	for i, h := range hosts {
		arr[i] = h
	}
	got := jsonx.MarshalString(arr)
	want := `[{"alias":"_a"},{"alias":"a"},{"alias":"b-1"},{"alias":"b.1"},{"alias":"web","user":"deploy","hostname":"10.0.0.1","port":22},{"alias":"Web","user":"deploy","hostname":"10.0.0.1","port":22},{"alias":"zed","port":7}]`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestListIncludeGlobs(t *testing.T) {
	home := t.TempDir()
	for name, contents := range map[string]string{
		"config":             "Include missing/* ~/.ssh/config.d/* extra/?.conf\nHost local\n",
		"config.d/20-work":   "Host build\n  User ignored\n  Port 2222\n",
		"config.d/10-base":   "Host build\n  User first\nInclude config.d/*\n",
		"config.d/.disabled": "Host hidden\n",
		"extra/a.conf":       "Host other\n",
		"extra/ab.conf":      "Host unwanted\n",
	} {
		file := filepath.Join(home, ".ssh", name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	hosts, ok := List(home)
	if !ok || len(hosts) != 3 || hosts[0].Val("alias") != "build" || hosts[1].Val("alias") != "local" || hosts[2].Val("alias") != "other" {
		t.Fatalf("expected build, local and other from SSH config, got %v (ok=%v)", hosts, ok)
	}
	if got := jsonx.MarshalString(hosts[0]); got != `{"alias":"build","user":"first","port":2222}` {
		t.Fatalf("expected first value in lexical include order, got %s", got)
	}
}

func TestListDefers(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".ssh"), 0o755)
	os.WriteFile(filepath.Join(home, ".ssh", "config"), []byte("Host café\n"), 0o644)
	if _, ok := List(home); ok {
		t.Fatal("non-ASCII alias must defer")
	}
	os.WriteFile(filepath.Join(home, ".ssh", "config"), []byte("Host a+b\n"), 0o644)
	if _, ok := List(home); ok {
		t.Fatal("uncollated alias must defer")
	}
	os.Remove(filepath.Join(home, ".ssh", "config"))
	if h, ok := List(home); !ok || len(h) != 0 {
		t.Fatal("missing config is empty")
	}
}

func TestLocaleLess(t *testing.T) {
	for _, c := range [][2]string{{"a", "B"}, {"a", "A"}, {"_x", "-x"}, {"-x", ".x"}, {".x", "0"}, {"9", "a"}, {"a", "a-b"}, {"aB", "Ab"}} {
		if !localeLess(c[0], c[1]) || localeLess(c[1], c[0]) {
			t.Errorf("%q < %q", c[0], c[1])
		}
	}
}
