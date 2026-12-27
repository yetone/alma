package herdrtranscript

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func TestParseCodexStripsMemCitations(t *testing.T) {
	citation := "<oai-mem-citation>\n<citation_entries>\nMEMORY.md:128-128|note=[isolated Snellius source staging guidance]\n</citation_entries>\n<rollout_ids>\n01a22e7b-25a6-7b42-8aa5-47b5d6d4dcfb\n</rollout_ids>\n</oai-mem-citation>"

	type line struct {
		Timestamp string `json:"timestamp"`
		Type      string `json:"type"`
		Payload   any    `json:"payload"`
	}
	msg := func(id, text string) line {
		return line{
			Timestamp: "2026-12-16T03:49:00Z",
			Type:      "response_item",
			Payload: map[string]any{
				"type":    "message",
				"id":      id,
				"role":    "assistant",
				"content": []map[string]any{{"type": "output_text", "text": text}},
			},
		}
	}

	records := []line{
		{Timestamp: "2026-12-16T03:48:00Z", Type: "session_meta", Payload: map[string]any{"id": "abc"}},
		msg("a1", "Report written; ready.\n\n"+citation),
		msg("a2", "  "+citation+"\n"),
		msg("a3", "First part.\n"+citation+"\nSecond part.\n"+citation),
		msg("a4", "Codex uses `<oai-mem-citation>` for memory."),
	}

	dir := t.TempDir()
	file := filepath.Join(dir, "rollout.jsonl")
	var buf []byte
	for _, r := range records {
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		buf = append(buf, b...)
		buf = append(buf, '\n')
	}
	if err := os.WriteFile(file, buf, 0o644); err != nil {
		t.Fatal(err)
	}

	tr := &Transcript{Path: file, Format: Codex}
	page, err := tr.ReadBefore(-1, 50)
	if err != nil {
		t.Fatal(err)
	}

	want := [][2]string{
		{"a1", "Report written; ready."},
		{"a3", "First part.\n\nSecond part."},
		{"a4", "Codex uses `<oai-mem-citation>` for memory."},
	}
	if len(page.Items) != len(want) {
		t.Fatalf("got %d items (%+v), want %d", len(page.Items), page.Items, len(want))
	}
	for i, w := range want {
		got := page.Items[i]
		if got.Kind != "assistant" || got.ID != w[0] || got.Text != w[1] {
			t.Errorf("item[%d] = (%s, %s, %q), want (assistant, %s, %q)", i, got.Kind, got.ID, got.Text, w[0], w[1])
		}
	}
}

// Code mode (Discord: tangcuyu): view_image runs inside an exec cell and the
// picture comes back in the cell's output; one that also ran a command lost
// it.
func TestParseCodexCellImages(t *testing.T) {
	const pixel = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
	item := func(p map[string]any) map[string]any {
		return map[string]any{"timestamp": "2026-12-20T15:00:00Z", "type": "response_item", "payload": p}
	}
	out := func(callID string) map[string]any {
		return item(map[string]any{"type": "custom_tool_call_output", "call_id": callID, "output": []map[string]any{
			{"type": "input_text", "text": "Script completed\nWall time 0.3 seconds\nOutput:\n"},
			{"type": "input_image", "image_url": "data:image/png;base64," + pixel},
			{"type": "input_text", "text": `{"chunk_id":"e8","wall_time_seconds":0.1,"exit_code":0,"output":"ok"}`},
		}})
	}
	records := []map[string]any{
		{"timestamp": "2026-12-20T14:59:00Z", "type": "session_meta", "payload": map[string]any{"id": "abc"}},
		item(map[string]any{"type": "custom_tool_call", "id": "x1", "name": "exec", "call_id": "k1", "input": `image(await tools.view_image({path:"/u/a.png"}))`}),
		out("k1"),
		item(map[string]any{"type": "custom_tool_call", "id": "x2", "name": "exec", "call_id": "k2", "input": "image((await tools.view_image({path:\"/u/b.png\"})).image_url)\ntext(await tools.exec_command({cmd:`git status`}))"}),
		out("k2"),
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "rollout.jsonl")
	var buf []byte
	for _, r := range records {
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		buf = append(append(buf, b...), '\n')
	}
	if err := os.WriteFile(file, buf, 0o644); err != nil {
		t.Fatal(err)
	}
	tr := &Transcript{Path: file, Format: Codex, Images: NewImageStore(filepath.Join(dir, "images"))}
	page, err := tr.ReadBefore(-1, 50)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, it := range page.Items {
		if it.Tool == nil {
			continue
		}
		imgs, _ := it.Tool.vals["result_images"].([]Image)
		if it.Tool.Name() == "Bash" && len(imgs) > 0 {
			t.Fatalf("a command took the cell's pictures: %s", it.ID)
		}
		n += len(imgs)
	}
	if n != 2 {
		t.Fatalf("pictures shown = %d, want 2", n)
	}
}

// A cell that hands back early finishes in a `wait` on it: the pictures
// come back there (Discord: tangcuyu).
func TestParseCodexWaitImages(t *testing.T) {
	const pixel = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
	line := func(p map[string]any) []byte {
		b, err := json.Marshal(map[string]any{"timestamp": "2026-12-20T15:00:00Z", "type": "response_item", "payload": p})
		if err != nil {
			t.Fatal(err)
		}
		return append(b, '\n')
	}
	done := func(callID string) []byte {
		return line(map[string]any{"type": "function_call_output", "call_id": callID, "output": []map[string]any{
			{"type": "input_text", "text": "Script completed\nWall time 3.1 seconds\nOutput:\n"},
			{"type": "input_image", "image_url": "data:image/png;base64," + pixel},
			{"type": "input_text", "text": "saved"},
		}})
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "rollout.jsonl")
	first := append(line(map[string]any{"type": "custom_tool_call", "id": "x1", "name": "exec", "call_id": "k1", "input": `image(await tools.view_image({path:"/u/a.png"}))`}),
		line(map[string]any{"type": "custom_tool_call_output", "call_id": "k1", "output": "Script running with cell ID g17:1\nWall time 31.0 seconds\nOutput:\n"})...)
	if err := os.WriteFile(file, first, 0o644); err != nil {
		t.Fatal(err)
	}
	tr := &Transcript{Path: file, Format: Codex, Images: NewImageStore(filepath.Join(dir, "images"))}
	tools := map[string]*Item{}
	_, off, err := tr.ReadFrom(0, tools)
	if err != nil {
		t.Fatal(err)
	}
	var more []byte
	more = append(more, line(map[string]any{"type": "function_call", "name": "wait", "call_id": "w1", "arguments": `{"cell_id":"g17:1","yield_time_ms":120000}`})...)
	more = append(more, done("w1")...)
	more = append(more, line(map[string]any{"type": "custom_tool_call", "id": "x2", "name": "exec", "call_id": "k2", "input": "text(await tools.exec_command({cmd:`git status`}))\nimage(await tools.view_image({path:\"/u/b.png\"}))"})...)
	more = append(more, line(map[string]any{"type": "custom_tool_call_output", "call_id": "k2", "output": "Script running with cell ID g18:1\nWall time 30.0 seconds\nOutput:\n"})...)
	more = append(more, line(map[string]any{"type": "function_call", "name": "wait", "call_id": "w2", "arguments": `{"cell_id":"g18:1"}`})...)
	more = append(more, done("w2")...)
	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(more); err != nil {
		t.Fatal(err)
	}
	f.Close()
	next, _, err := tr.ReadFrom(off, tools)
	if err != nil {
		t.Fatal(err)
	}
	var x1, k2img *Item
	for _, it := range next {
		if it.ID == "x1" {
			x1 = it
		}
		if it.Tool != nil && it.Tool.ID() == "k2#img" {
			k2img = it
		}
		if strings.HasPrefix(it.ID, "cell:") || (it.Tool != nil && it.Tool.Name() == "codex-cell") {
			t.Fatalf("a mark was shown: %s", it.ID)
		}
	}
	if x1 == nil || !x1.Tool.Done() || x1.Tool.vals["result"] != "saved" {
		t.Fatalf("x1 = %+v", x1)
	}
	if imgs, _ := x1.Tool.vals["result_images"].([]Image); len(imgs) != 1 {
		t.Fatalf("x1 pictures = %d", len(imgs))
	}
	if k2img == nil {
		t.Fatal("the second cell's picture never showed")
	}
	if imgs, _ := k2img.Tool.vals["result_images"].([]Image); len(imgs) != 1 {
		t.Fatalf("k2 pictures = %d", len(imgs))
	}
	page, err := tr.ReadBefore(-1, 50)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, it := range page.Items {
		if it.Tool != nil {
			imgs, _ := it.Tool.vals["result_images"].([]Image)
			n += len(imgs)
		}
	}
	if n != 2 {
		t.Fatalf("whole read: pictures = %d, want 2", n)
	}
}

// Codex 0.180+ emits mid-turn user-facing updates via
// send_message_to_user_async; they must render as assistant replies (not
// collapsed tool calls) across whole-file reads, incremental ReadFrom, and
// ReadSince reconnects, while preserving explicit rejection/error notices and
// deterministic malformed-argument fallbacks (matching TypeScript 1:1).
func TestParseCodexSendMessageToUserAsync(t *testing.T) {
	citation := "<oai-mem-citation>\n<citation_entries>\nMEMORY.md:1-1|note=[test]\n</citation_entries>\n<rollout_ids>\n01a2\n</rollout_ids>\n</oai-mem-citation>"
	const ts = "2026-12-27T02:59:07Z"
	mkLine := func(typ string, payload map[string]any) []byte {
		b, err := json.Marshal(map[string]any{
			"timestamp": ts,
			"type":      typ,
			"payload":   payload,
		})
		if err != nil {
			t.Fatal(err)
		}
		return append(b, '\n')
	}
	mustJSON := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	shaID := func(rawLine []byte) string {
		s := sha1.Sum(rawLine[:len(rawLine)-1])
		return "codex-" + hex.EncodeToString(s[:])[:16]
	}

	msgArgs := mustJSON(map[string]any{
		"message": "Found the root cause: `image_generation = false` in config.toml.\n\n" + citation,
	})
	emptyArgs := mustJSON(map[string]any{"message": ""})
	wsArgs := mustJSON(map[string]any{"message": "  \n\t" + citation})
	guardianArgs := mustJSON(map[string]any{
		"message": `{"risk_level":"low","risk_score":1,"rationale":"ok","evidence":[{"message":"m","why":"w"}]}`,
	})
	fencedGuardianArgs := mustJSON(map[string]any{
		"message": "```json\n" + `{"risk_level":"low","risk_score":1,"rationale":"ok","evidence":[{"message":"m","why":"w"}]}` + "\n```",
	})

	dir := t.TempDir()
	file := filepath.Join(dir, "rollout.jsonl")

	// Chunk 1: Bash tool + valid string async message + valid raw-object async
	// message without an id (tests deterministic SHA-1 ID fallback) + an async
	// message whose output will reject in chunk 2.
	noIDLine := mkLine("response_item", map[string]any{
		"type":      "function_call",
		"name":      "send_message_to_user_async",
		"call_id":   "call_obj1",
		"arguments": map[string]any{"message": "Second mid-turn note (object args)."},
	})
	var chunk1 []byte
	chunk1 = append(chunk1, mkLine("session_meta", map[string]any{"id": "abc"})...)
	chunk1 = append(chunk1, mkLine("response_item", map[string]any{
		"type":      "function_call",
		"id":        "fc_bash1",
		"name":      "exec_command",
		"call_id":   "call_bash1",
		"arguments": `{"cmd":"codex features list"}`,
	})...)
	chunk1 = append(chunk1, mkLine("response_item", map[string]any{
		"type":    "function_call_output",
		"call_id": "call_bash1",
		"output":  "image_generation false",
	})...)
	chunk1 = append(chunk1, mkLine("response_item", map[string]any{
		"type":      "function_call",
		"id":        "fc_msg1",
		"name":      "send_message_to_user_async",
		"call_id":   "call_msg1",
		"arguments": msgArgs,
	})...)
	chunk1 = append(chunk1, noIDLine...)
	chunk1 = append(chunk1, mkLine("response_item", map[string]any{
		"type":      "function_call",
		"id":        "fc_rej",
		"name":      "send_message_to_user_async",
		"call_id":   "call_rej",
		"arguments": mustJSON(map[string]any{"message": "Please approve deployment."}),
	})...)
	if err := os.WriteFile(file, chunk1, 0o644); err != nil {
		t.Fatal(err)
	}

	tr := &Transcript{Path: file, Format: Codex}
	tools := map[string]*Item{}
	first, off, err := tr.ReadFrom(0, tools)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 4 {
		t.Fatalf("chunk1 items = %d (%+v), want 4", len(first), first)
	}
	if first[0].Kind != "tool" || first[0].ID != "fc_bash1" || first[0].Tool.Name() != "Bash" || !first[0].Tool.Done() || first[0].Time != ts {
		t.Fatalf("first[0] = %+v", first[0])
	}
	if first[1].Kind != "assistant" || first[1].ID != "fc_msg1" || first[1].Time != ts || first[1].Text != "Found the root cause: `image_generation = false` in config.toml." {
		t.Fatalf("first[1] = %+v", first[1])
	}
	if first[2].Kind != "assistant" || first[2].ID != shaID(noIDLine) || first[2].Time != ts || first[2].Text != "Second mid-turn note (object args)." {
		t.Fatalf("first[2] = %+v (want id %s)", first[2], shaID(noIDLine))
	}
	if first[3].Kind != "assistant" || first[3].ID != "fc_rej" || first[3].Time != ts || first[3].Text != "Please approve deployment." {
		t.Fatalf("first[3] = %+v", first[3])
	}

	// Chunk 2: paired AgentMessage + {"accepted":true} (silent, cleans tools map),
	// rejection {"accepted":false} + error output (notice emitted, cleans tools map),
	// suppressed blank/whitespace/guardian/fenced-guardian calls, and every
	// malformed/non-string argument shape (deterministic fallback tools).
	var chunk2 []byte
	chunk2 = append(chunk2, mkLine("event_msg", map[string]any{
		"type": "item_completed",
		"item": map[string]any{
			"type":    "AgentMessage",
			"id":      "call_msg1",
			"content": []map[string]any{{"type": "Text", "text": "Found the root cause: `image_generation = false` in config.toml."}},
			"phase":   "final_answer",
		},
	})...)
	chunk2 = append(chunk2, mkLine("response_item", map[string]any{
		"type":    "function_call_output",
		"call_id": "call_msg1",
		"output":  `{"accepted":true}`,
	})...)
	chunk2 = append(chunk2, mkLine("response_item", map[string]any{
		"type":    "function_call_output",
		"call_id": "call_obj1",
		"output":  `{"accepted":true}`,
	})...)
	chunk2 = append(chunk2, mkLine("response_item", map[string]any{
		"type":    "function_call_output",
		"id":      "fco_rej",
		"call_id": "call_rej",
		"output":  `{"accepted":false,"reason":"turn ended"}`,
	})...)
	// Same-chunk async message followed by an exit_code=1 error output.
	chunk2 = append(chunk2, mkLine("response_item", map[string]any{
		"type":      "function_call",
		"id":        "fc_err",
		"name":      "send_message_to_user_async",
		"call_id":   "call_err",
		"arguments": mustJSON(map[string]any{"message": "Attempting delivery."}),
	})...)
	chunk2 = append(chunk2, mkLine("response_item", map[string]any{
		"type":    "function_call_output",
		"id":      "fco_err",
		"call_id": "call_err",
		"output":  `{"output":"channel closed","metadata":{"exit_code":1}}`,
	})...)
	// Suppressed empty / whitespace / citation / guardian / fenced guardian.
	for i, args := range []string{emptyArgs, wsArgs, guardianArgs, fencedGuardianArgs} {
		cid := "call_sup_" + string(rune('a'+i))
		chunk2 = append(chunk2, mkLine("response_item", map[string]any{
			"type":      "function_call",
			"id":        "fc_sup_" + string(rune('a'+i)),
			"name":      "send_message_to_user_async",
			"call_id":   cid,
			"arguments": args,
		})...)
		chunk2 = append(chunk2, mkLine("response_item", map[string]any{
			"type":    "function_call_output",
			"call_id": cid,
			"output":  `{"accepted":true}`,
		})...)
	}
	// Malformed & non-string fallback cases (must NOT trigger ErrUnsure in strict mode).
	chunk2 = append(chunk2, mkLine("response_item", map[string]any{
		"type": "function_call", "id": "fc_bad_str", "name": "send_message_to_user_async", "call_id": "call_bad_str", "arguments": "{not-json",
	})...)
	chunk2 = append(chunk2, mkLine("response_item", map[string]any{
		"type": "function_call_output", "call_id": "call_bad_str", "output": "parse error",
	})...)
	chunk2 = append(chunk2, mkLine("response_item", map[string]any{
		"type": "function_call", "id": "fc_nonstr_str", "name": "send_message_to_user_async", "call_id": "call_nonstr_str", "arguments": `{"message":123}`,
	})...)
	chunk2 = append(chunk2, mkLine("response_item", map[string]any{
		"type": "function_call", "id": "fc_raw_obj", "name": "send_message_to_user_async", "call_id": "call_raw_obj", "arguments": map[string]any{"message": 123},
	})...)
	chunk2 = append(chunk2, mkLine("response_item", map[string]any{
		"type": "function_call", "id": "fc_raw_arr", "name": "send_message_to_user_async", "call_id": "call_raw_arr", "arguments": []any{1},
	})...)
	chunk2 = append(chunk2, mkLine("response_item", map[string]any{
		"type": "function_call", "id": "fc_raw_num", "name": "send_message_to_user_async", "call_id": "call_raw_num", "arguments": 42,
	})...)
	chunk2 = append(chunk2, mkLine("response_item", map[string]any{
		"type": "function_call", "id": "fc_raw_bool", "name": "send_message_to_user_async", "call_id": "call_raw_bool", "arguments": true,
	})...)
	chunk2 = append(chunk2, mkLine("response_item", map[string]any{
		"type": "function_call", "id": "fc_raw_null", "name": "send_message_to_user_async", "call_id": "call_raw_null", "arguments": nil,
	})...)
	chunk2 = append(chunk2, mkLine("response_item", map[string]any{
		"type": "function_call", "id": "fc_omitted", "name": "send_message_to_user_async", "call_id": "call_omitted",
	})...)

	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(chunk2); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	next, endOff, err := tr.ReadFrom(off, tools)
	if err != nil {
		t.Fatalf("ReadFrom chunk2 failed: %v", err)
	}
	for k := range tools {
		if strings.HasPrefix(k, "async-msg:") {
			t.Fatalf("completed async-msg marker leaked in tools map: %s", k)
		}
	}

	// Verify chunk2 items in exact order.
	wantChunk2 := []struct {
		id, kind, text, toolName, inputJSON, result string
		done                                        bool
	}{
		{"fco_rej", "notice", "Message rejected by Codex: turn ended", "", "", "", false},
		{"fc_err", "assistant", "Attempting delivery.", "", "", "", false},
		{"fco_err", "notice", "Message delivery failed: channel closed", "", "", "", false},
		{"fc_bad_str", "tool", "", "send_message_to_user_async", `{"arguments":"{not-json"}`, "parse error", true},
		{"fc_nonstr_str", "tool", "", "send_message_to_user_async", `{"message":123}`, "", false},
		{"fc_raw_obj", "tool", "", "send_message_to_user_async", `{"arguments":{"message":123}}`, "", false},
		{"fc_raw_arr", "tool", "", "send_message_to_user_async", `{"arguments":[1]}`, "", false},
		{"fc_raw_num", "tool", "", "send_message_to_user_async", `{"arguments":42}`, "", false},
		{"fc_raw_bool", "tool", "", "send_message_to_user_async", `{"arguments":true}`, "", false},
		{"fc_raw_null", "tool", "", "send_message_to_user_async", `{}`, "", false},
		{"fc_omitted", "tool", "", "send_message_to_user_async", `{}`, "", false},
	}
	if len(next) != len(wantChunk2) {
		t.Fatalf("chunk2 items = %d (%+v), want %d", len(next), next, len(wantChunk2))
	}
	for i, w := range wantChunk2 {
		got := next[i]
		if got.ID != w.id || got.Kind != w.kind || got.Time != ts {
			t.Fatalf("chunk2[%d] = (%s,%s,%s), want (%s,%s,%s)", i, got.ID, got.Kind, got.Time, w.id, w.kind, ts)
		}
		if w.kind == "tool" {
			if got.Tool == nil || got.Tool.Name() != w.toolName || got.Tool.Done() != w.done {
				t.Fatalf("chunk2[%d].Tool = %+v, want name=%s done=%v", i, got.Tool, w.toolName, w.done)
			}
			if gotIn := jsonx.MarshalString(got.Tool.vals["input"]); gotIn != w.inputJSON {
				t.Fatalf("chunk2[%d] input = %s, want %s", i, gotIn, w.inputJSON)
			}
			gotRes, _ := got.Tool.vals["result"].(string)
			if gotRes != w.result {
				t.Fatalf("chunk2[%d] result = %q, want %q", i, gotRes, w.result)
			}
		} else if got.Text != w.text {
			t.Fatalf("chunk2[%d] text = %q, want %q", i, got.Text, w.text)
		}
	}

	// Whole-file ReadBefore and ReadSince(0) match chunked ReadFrom byte-for-byte.
	combined := append(append([]*Item{}, first...), next...)
	page, err := tr.ReadBefore(-1, 50)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ItemsJS(page.Items), ItemsJS(combined)) {
		t.Fatalf("ReadBefore != chunked ReadFrom:\n got  %s\n want %s", jsonx.MarshalString(ItemsJS(page.Items)), jsonx.MarshalString(ItemsJS(combined)))
	}
	sincePage, err := tr.ReadSince(0, 50, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if sincePage.End != endOff || !reflect.DeepEqual(ItemsJS(sincePage.Items), ItemsJS(combined)) {
		t.Fatalf("ReadSince(0) diverged from ReadBefore (end %d vs %d)", sincePage.End, endOff)
	}
	// Nonzero-offset reconnect between chunk 1 (calls) and chunk 2 (outputs)
	// must reconstruct pending async-msg correlation, emitting the rejection
	// notice without duplicating the prior assistant reply.
	reconnectPage, err := tr.ReadSince(off, 50, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if reconnectPage == nil || reconnectPage.End != endOff || !reflect.DeepEqual(ItemsJS(reconnectPage.Items), ItemsJS(next)) {
		t.Fatalf("ReadSince(off=%d) diverged from ReadFrom chunk2:\n got  %v\n want %s", off, reconnectPage, jsonx.MarshalString(ItemsJS(next)))
	}

	// Lone UTF-16 surrogate inside JSON string arguments obeys ErrUnsure in strict mode.
	surrFile := filepath.Join(dir, "surr.jsonl")
	surrLine := `{"timestamp":"2026-12-27T02:59:07Z","type":"response_item","payload":{"type":"function_call","id":"fc_s","name":"send_message_to_user_async","call_id":"call_s","arguments":"{\"message\":\"\\ud800\"}"}}` + "\n"
	if err := os.WriteFile(surrFile, []byte(surrLine), 0o644); err != nil {
		t.Fatal(err)
	}
	prevLenient := Lenient()
	SetLenient(false)
	defer SetLenient(prevLenient)
	_, err = (&Transcript{Path: surrFile, Format: Codex}).ReadBefore(-1, 10)
	if !errors.Is(err, ErrUnsure) {
		t.Fatalf("strict lone surrogate in async message: got err=%v, want ErrUnsure", err)
	}
}
