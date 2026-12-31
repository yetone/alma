//go:build contract

package contract

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/mockllm"
)

// TestCtNativeTools: Read, Write, Edit, Grep and Glob in a local workspace
// give the model the same results and leave the same files whichever runs
// them — Node's tools (node mode) or the Go turn's native ones (go mode).
// ctRgWant is a Grep call's want: Grep runs ripgrep from PATH, and without
// it (ubuntu-wsl's WSL has none) Node and Go both answer with grep.ts's
// error.
func ctRgWant(w string) string {
	if _, err := exec.LookPath("rg"); err != nil {
		return "Error: ripgrep (rg) is not installed or not available in PATH."
	}
	return w
}

func TestCtNativeTools(t *testing.T) {
	c := newClient(t)
	dir := t.TempDir()
	files := map[string]string{
		"notes.txt":     "first line\r\nsecond line\r\nthird",
		"edit.txt":      "keep\n  value = 1  \nend\n",
		"src/alpha.txt": "alpha one\nbeta\nalpha two\n",
		"src/deep/b.go": "package b\n",
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	wsp := ctWorkspace(t, c, dir)
	llm := ctLLM(t)
	_, model := ctProvider(t, c, llm, "custom")
	tid := str(ctThread(t, c, map[string]any{"model": model, "workspaceId": str(wsp["id"])})["id"])
	ws := wsDial(t, "/ws/threads")

	calls := []mockllm.ToolCall{
		{ID: "call_nt_read", Name: "Read", Args: `{"file_path":"notes.txt","offset":2}`},
		{ID: "call_nt_write", Name: "Write", Args: `{"file_path":"out/new.txt","content":"héllo\nworld"}`},
		{ID: "call_nt_edit", Name: "Edit", Args: `{"file_path":"edit.txt","old_string":"value = 1\nend","new_string":"value = 2\nend"}`},
		{ID: "call_nt_grep", Name: "Grep", Args: `{"pattern":"alpha","path":"src","output_mode":"content"}`},
		{ID: "call_nt_grep_files", Name: "Grep", Args: `{"pattern":"a","path":"."}`},
		{ID: "call_nt_glob", Name: "Glob", Args: `{"pattern":"src/**","includeStats":false}`},
		{ID: "call_nt_glob_brace", Name: "Glob", Args: `{"pattern":"{src,lib}/*.{txt,go}","includeStats":false}`},
		{ID: "call_nt_read_missing", Name: "Read", Args: `{"file_path":"missing.txt"}`},
		{ID: "call_nt_edit_nomatch", Name: "Edit", Args: `{"file_path":"edit.txt","old_string":"zzz","new_string":"y"}`},
	}
	last := calls[len(calls)-1].ID
	// The first round only loads the deferred tools ("not loaded yet; it is
	// loaded now"); the second runs them.
	var load []mockllm.ToolCall
	for _, n := range []string{"Read", "Write", "Edit", "Grep", "Glob"} {
		load = append(load, mockllm.ToolCall{ID: "call_nt_load_" + n, Name: n, Args: `{}`})
	}
	loaded := load[len(load)-1].ID
	llm.On(func(r *mockllm.Request) bool { return r.Stream && r.HasToolResult(last) }, mockllm.Reply{Text: "native tools done"})
	llm.Once(func(r *mockllm.Request) bool {
		return r.Stream && r.HasToolResult(loaded) && !r.HasToolResult(last)
	}, mockllm.Reply{ToolCalls: calls})
	llm.Once(func(r *mockllm.Request) bool {
		return r.Stream && strings.Contains(r.LastUserText(), "ct-native-tools") && !r.HasToolResult(loaded)
	}, mockllm.Reply{ToolCalls: load})
	evs := turnEvents(t, ws, generate(t, ws, tid, model, "ct-native-tools go"), tid)

	var follow *mockllm.Request
	for _, r := range llm.RequestsOf(mockllm.KindChat) {
		if r.Stream && r.HasToolResult(last) {
			r := r
			follow = &r
		}
	}
	if follow == nil {
		t.Fatalf("no follow-up request with the tool results; types %v", evTypes(evs))
	}
	results := map[string]string{}
	var body any
	if err := json.Unmarshal(follow.Body, &body); err != nil {
		t.Fatal(err)
	}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			if id, ok := x["tool_call_id"].(string); ok {
				switch cv := x["content"].(type) {
				case string:
					results[id] = cv
				default:
					b, _ := json.Marshal(cv)
					results[id] = string(b)
				}
			}
			for _, e := range x {
				walk(e)
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		}
	}
	walk(body)

	want := map[string]string{
		"call_nt_read":         "second line\nthird",
		"call_nt_write":        `{"file_path":"out/new.txt","bytes_written":12,"updatedAt":"*"}`,
		"call_nt_edit":         `{"file_path":"edit.txt","replacements":1,"changed":true,"preview":"keep\nvalue = 2\nend\n","start_line":2,"diff":"@@ -1,4 +1,4 @@\n keep\n-  value = 1  \n+value = 2\n end\n "}`,
		"call_nt_grep":         ctRgWant(`{"cwd":"src","pattern":"alpha","mode":"content","matches":[{"file":"src/alpha.txt","line":1,"preview":"alpha one"},{"file":"src/alpha.txt","line":3,"preview":"alpha two"}],"rawOutput":"./alpha.txt:1:alpha one\n./alpha.txt:3:alpha two\n","engine":"ripgrep"}`),
		"call_nt_grep_files":   ctRgWant(`{"cwd":".","pattern":"a","mode":"files_with_matches","files":["*"],"engine":"ripgrep"}`),
		"call_nt_glob":         `{"cwd":".","pattern":"src/**","matches":[{"path":"src/alpha.txt","type":"file"},{"path":"src/deep","type":"directory"},{"path":"src/deep/b.go","type":"file"}]}`,
		"call_nt_glob_brace":   `{"cwd":".","pattern":"{src,lib}/*.{txt,go}","matches":[{"path":"src/alpha.txt","type":"file"}]}`,
		"call_nt_read_missing": "Error: File does not exist.",
		"call_nt_edit_nomatch": "Error: old_string not found in edit.txt.*",
	}
	for _, call := range calls {
		got, ok := results[call.ID]
		if !ok {
			t.Errorf("%s: no tool result in the follow-up request", call.ID)
			continue
		}
		t.Logf("%s => %s", call.ID, got)
		if w := want[call.ID]; !ctWildMatch(w, got) {
			t.Errorf("%s:\n got %s\nwant %s", call.ID, got, w)
		}
	}
	for name, body := range map[string]string{"out/new.txt": "héllo\nworld", "edit.txt": "keep\nvalue = 2\nend\n", "notes.txt": files["notes.txt"]} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(b) != body {
			t.Errorf("%s on disk: %q %v", name, b, err)
		}
	}
}

// ctWildMatch: want with "*" standing for any run of characters.
func ctWildMatch(want, got string) bool {
	parts := strings.Split(want, "*")
	if len(parts) == 1 {
		return want == got
	}
	if !strings.HasPrefix(got, parts[0]) {
		return false
	}
	got = got[len(parts[0]):]
	for i, p := range parts[1:] {
		if i == len(parts)-2 {
			return strings.HasSuffix(got, p)
		}
		j := strings.Index(got, p)
		if j < 0 {
			return false
		}
		got = got[j+len(p):]
	}
	return true
}
