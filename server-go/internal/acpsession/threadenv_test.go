package acpsession

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"testing"
)

func TestThreadEnv(t *testing.T) {
	want := map[string]string{"ALMA_THREAD_ID": "t-1", TurnFileEnv: "/x/turn.json", "ALMA_API_URL": "http://localhost:23005"}
	if got := ThreadEnv("t-1", "/x/turn.json", "23005"); !reflect.DeepEqual(got, want) {
		t.Fatalf("%v", got)
	}
	if _, ok := ThreadEnv("t-1", "/x", "")["ALMA_API_URL"]; ok {
		t.Fatal("api url without port")
	}
}

func TestTurnFile(t *testing.T) {
	dir := t.TempDir()
	a := TurnFilePath("thread/../../etc:codex", dir)
	if filepath.Dir(a) != dir || !regexp.MustCompile(`^[0-9a-f]{32}\.json$`).MatchString(filepath.Base(a)) {
		t.Fatalf("path %s", a)
	}
	if a == TurnFilePath("other:codex", dir) || a != TurnFilePath("thread/../../etc:codex", dir) {
		t.Fatal("not one file per key")
	}
	file := TurnFilePath("t-1:codex", filepath.Join(dir, "nested"))
	read := func() map[string]any {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		return m
	}
	if !WriteTurnState(file, TurnState{ThreadID: "t-1", MessageID: "m-1"}) {
		t.Fatal("write")
	}
	if m := read(); !reflect.DeepEqual(m, map[string]any{"threadId": "t-1", "messageId": "m-1"}) {
		t.Fatalf("%v", m)
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(file); st.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v", st.Mode())
		}
	}
	WriteTurnState(file, TurnState{ThreadID: "t-1"})
	if m := read(); !reflect.DeepEqual(m, map[string]any{"threadId": "t-1"}) {
		t.Fatalf("%v", m)
	}
	RemoveTurnFile(file)
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("not removed")
	}
	RemoveTurnFile(file)
	RemoveTurnFile("")
	blocker := filepath.Join(dir, "blocker")
	_ = os.WriteFile(blocker, nil, 0o600)
	if WriteTurnState(filepath.Join(blocker, "no", "turn.json"), TurnState{ThreadID: "t"}) {
		t.Fatal("impossible write reported ok")
	}
}

func TestTurnStateFor(t *testing.T) {
	cases := []struct {
		tid, mid string
		want     TurnState
	}{
		{"t-1", "m-1", TurnState{ThreadID: "t-1", MessageID: "m-1"}},
		{"t-2", "m-2", TurnState{ThreadID: "t-1"}},
		{"", "", TurnState{ThreadID: "t-1"}},
		{"t-1", "", TurnState{ThreadID: "t-1"}},
		{"", "m-3", TurnState{ThreadID: "t-1", MessageID: "m-3"}},
	}
	for _, c := range cases {
		if got := TurnStateFor("t-1", c.tid, c.mid); got != c.want {
			t.Fatalf("%v: %v", c, got)
		}
	}
}

func TestProxyModel(t *testing.T) {
	m := &ModelMapping{DefaultModel: "group/claude-opus", OpusModel: "group/claude-opus", HaikuModel: "group/claude-haiku"}
	target := "group/claude-opus"
	known := MappedModelIDs(m)
	if !reflect.DeepEqual(known, []string{"group/claude-opus", "group/claude-haiku"}) {
		t.Fatalf("%v", known)
	}
	if len(MappedModelIDs(nil)) != 0 || len(MappedModelIDs(&ModelMapping{DefaultModel: "  "})) != 0 {
		t.Fatal("empty mapping")
	}
	cases := []struct {
		req    any
		target string
		known  []string
		want   string
	}{
		{"group/claude-haiku", target, known, "group/claude-haiku"},
		{"group/claude-opus", target, known, "group/claude-opus"},
		{"group/claude-opus[1m]", target, known, "group/claude-opus"},
		{"group/claude-sonnet", target, append(append([]string{}, known...), "group/claude-sonnet"), "group/claude-sonnet"},
		{"claude-sonnet-4-5-20250929", target, known, target},
		{"haiku", target, known, target},
		{"claude-x", "", known, "claude-x"},
		{nil, "", known, ""},
		{nil, target, known, target},
	}
	for _, c := range cases {
		if got := ResolveProxyModel(c.req, c.target, c.known); got != c.want {
			t.Fatalf("%v: %q", c.req, got)
		}
	}
}
