//go:build contract

package contract

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/mockllm"
)

// TestCtHashlineTools: with Settings → Tools → hashline edit on, Read tags
// every line LINE#HASH and Edit is the hashline tool. The model gets the same
// results and the files end the same whichever runs them — Node (node mode)
// or the Go turn (go mode, native_hashline.go). A tag Node rejects with a
// throw goes back to Node in go mode, so it reads the same too.
func TestCtHashlineTools(t *testing.T) {
	c := newClient(t)
	ctPatchSettingsUndo(t, c, map[string]any{"tools": map[string]any{"hashlineEdit": true}})
	// Putting back an absent "tools" (null) leaves Node's mode as it was: turn it off first.
	t.Cleanup(func() { c.put("/api/settings", map[string]any{"tools": map[string]any{"hashlineEdit": false}}) })
	dir := t.TempDir()
	src := "export function sum(a, b) {\n    return a + b;\n}\n\nexport const x = 1;\n"
	files := map[string]string{
		"r.ts":  src,
		"a.ts":  src,
		"b.ts":  src,
		"c.ts":  src,
		"d.ts":  src,
		"w.txt": "one\r\ntwo\r\nthree\r\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	wsp := ctWorkspace(t, c, dir)
	llm := ctLLM(t)
	_, model := ctProvider(t, c, llm, "custom")
	tid := str(ctThread(t, c, map[string]any{"model": model, "workspaceId": str(wsp["id"])})["id"])
	ws := wsDial(t, "/ws/threads")

	calls := []mockllm.ToolCall{
		{ID: "call_hl_read", Name: "Read", Args: `{"file_path":"r.ts"}`},
		{ID: "call_hl_read_page", Name: "Read", Args: `{"file_path":"r.ts","offset":2,"limit":2}`},
		{ID: "call_hl_replace", Name: "Edit", Args: `{"path":"a.ts","edits":[{"op":"replace","pos":"2#ZR","lines":["    return a - b;"]},` +
			`{"op":"prepend","lines":["// head"]},{"op":"replace","pos":"4#SW","end":"5#PT","lines":null}]}`},
		{ID: "call_hl_stale", Name: "Edit", Args: `{"path":"b.ts","edits":[{"op":"replace","pos":"2#ZZ","lines":["x"]}]}`},
		{ID: "call_hl_noop", Name: "Edit", Args: `{"path":"c.ts","edits":[{"op":"replace","pos":"1#YB","lines":["export function sum(a, b) {"]}]}`},
		{ID: "call_hl_badtag", Name: "Edit", Args: `{"path":"d.ts","edits":[{"op":"replace","pos":"line 2","lines":["x"]}]}`},
		{ID: "call_hl_crlf", Name: "Edit", Args: `{"path":"w.txt","edits":[{"op":"append","lines":["\\tfour"]},{"op":"replace","pos":"2#BT","lines":["TWO"]}]}`},
	}
	last := calls[len(calls)-1].ID
	var load []mockllm.ToolCall
	for _, n := range []string{"Read", "Edit"} {
		load = append(load, mockllm.ToolCall{ID: "call_hl_load_" + n, Name: n, Args: `{}`})
	}
	loaded := load[len(load)-1].ID
	llm.On(func(r *mockllm.Request) bool { return r.Stream && r.HasToolResult(last) }, mockllm.Reply{Text: "hashline tools done"})
	llm.Once(func(r *mockllm.Request) bool {
		return r.Stream && r.HasToolResult(loaded) && !r.HasToolResult(last)
	}, mockllm.Reply{ToolCalls: calls})
	llm.Once(func(r *mockllm.Request) bool {
		return r.Stream && strings.Contains(r.LastUserText(), "ct-hashline-tools") && !r.HasToolResult(loaded)
	}, mockllm.Reply{ToolCalls: load})
	evs := turnEvents(t, ws, generate(t, ws, tid, model, "ct-hashline-tools go"), tid)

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
		"call_hl_read":      "1#YB:export function sum(a, b) {\n2#ZR:    return a + b;\n3#XN:}\n4#SW:\n5#PT:export const x = 1;\n6#NR:",
		"call_hl_read_page": "2#ZR:    return a + b;\n3#XN:}\n\n[Showing lines 2-3 of 6. Use offset=4 to continue.]",
		"call_hl_replace": "{\"result\":\"Applied 3 edit(s) to a.ts (net -1 lines)\\nThe change, with the file's current LINE#ID tags:\\n" +
			"+1#VV:// head\\n 2#YB:export function sum(a, b) {\\n-2:    return a + b;\\n+3#HY:    return a - b;\\n 4#WH:}\\n-4:\\n-5:export const x = 1;\",\"changed\":true,\"firstChangedLine\":1}",
		"call_hl_stale": "{\"result\":\"1 line has changed since last read. Use the updated LINE#ID references shown below (>>> marks changed lines).\\n\\n" +
			"    1#YB:export function sum(a, b) {\\n>>> 2#ZR:    return a + b;\\n    3#XN:}\\n    4#SW:\",\"changed\":false}",
		"call_hl_noop":   "{\"result\":\"No changes made to c.ts.\\nEdit 0: identical content at 1#YB\\nRe-read the file to see current state.\",\"changed\":false}",
		"call_hl_badtag": "Error: Invalid line reference \"line 2\". Expected format \"LINE#ID\" (e.g. \"5#ZP\").",
		"call_hl_crlf": "{\"result\":\"Applied 2 edit(s) to w.txt (net +1 lines)\\nWarnings: Auto-corrected escaped tab indentation: " +
			"converted leading \\\\t to real tab characters\\nThe change, with the file's current LINE#ID tags:\\n" +
			" 1#HN:one\\n-2:two\\n+2#BK:TWO\\n 3#MV:three\\n+4#SW:\\n+5#QS:\\tfour\\n[The file no longer ends in a newline.]\",\"changed\":true,\"firstChangedLine\":2}",
	}
	for _, call := range calls {
		got, ok := results[call.ID]
		if !ok {
			t.Errorf("%s: no tool result in the follow-up request", call.ID)
			continue
		}
		t.Logf("%s => %q", call.ID, got)
		if w := want[call.ID]; !ctWildMatch(w, got) {
			t.Errorf("%s:\n got %q\nwant %q", call.ID, got, w)
		}
	}
	after := map[string]string{
		"a.ts":  "// head\nexport function sum(a, b) {\n    return a - b;\n}\n",
		"w.txt": "one\r\nTWO\r\nthree\r\n\r\n\tfour",
	}
	for name, body := range files {
		if a, ok := after[name]; ok {
			body = a
		}
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(b) != body {
			t.Errorf("%s on disk: %q %v, want %q", name, b, err, body)
		}
	}
}
