package herdrtranscript

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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

// A page that would start between a local compaction's summary and its record
// reads on, or the page before it would show the summary as a reply.
func TestCodexCompactedAcrossPages(t *testing.T) {
	said := func(role, text string) string {
		return fmt.Sprintf(`{"type":"response_item","payload":{"type":"message","role":%q,"content":[{"type":"output_text","text":%q}]}}`, role, text)
	}
	lines := []string{
		said("user", "rename the helper"),
		said("assistant", "## Handoff summary\n\nRenamed."),
		`{"type":"event_msg","payload":{"type":"token_count","pad":"` + strings.Repeat("x", 100<<10) + `"}}`,
		`{"type":"compacted","payload":{"message":"Another language model started to solve this problem:\n## Handoff summary\n\nRenamed."}}`,
		said("assistant", "All done."),
	}
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tr := &Transcript{Path: path, Format: Codex}
	page, err := tr.ReadBefore(-1, 1)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range page.Items {
		got = append(got, it.Kind+":"+it.Text+":"+it.Summary)
	}
	want := []string{"user:rename the helper:", "notice:Context compacted:## Handoff summary\n\nRenamed.", "assistant:All done.:"}
	if !slices.Equal(got, want) {
		t.Errorf("items %q, want %q", got, want)
	}
}

func TestParseCodexRequestUserInputAsyncAndSync(t *testing.T) {
	line := func(typ string, p map[string]any) []byte {
		b, err := json.Marshal(map[string]any{"timestamp": "2026-12-26T17:11:03Z", "type": typ, "payload": p})
		if err != nil {
			t.Fatal(err)
		}
		return append(b, '\n')
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "rollout.jsonl")

	// 1. Multi-question request_user_input_async: Q1 choices + Q2 free-text,
	// immediately acknowledged with {"accepted":true}.
	q1 := "Which mode do you prefer?"
	q2 := "Enter a custom verification word."
	argsJSON, _ := json.Marshal(map[string]any{
		"questions": []map[string]any{
			{"title": q1, "options": []string{"Option A", "Option B"}},
			{"title": q2, "options": nil},
		},
	})
	first := append(
		line("response_item", map[string]any{"type": "function_call", "id": "fc_async", "name": "request_user_input_async", "call_id": "call_async_1", "arguments": string(argsJSON)}),
		line("response_item", map[string]any{"type": "function_call_output", "call_id": "call_async_1", "output": `{"accepted":true}`})...,
	)
	if err := os.WriteFile(file, first, 0o644); err != nil {
		t.Fatal(err)
	}

	tr := &Transcript{Path: file, Format: Codex}
	tools := map[string]*Item{}
	items, off, err := tr.ReadFrom(0, tools)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Tool == nil {
		t.Fatalf("got %d items (%+v), want 1 ask tool", len(items), items)
	}
	ask := items[0].Tool
	if ask.Name() != agyAsk {
		t.Fatalf("name = %q, want %q", ask.Name(), agyAsk)
	}
	if ask.Done() {
		t.Fatal("accepted async question was prematurely marked done")
	}
	if res, _ := ask.vals["result"].(string); res != "" {
		t.Fatalf("accepted async question leaked result %q", res)
	}
	qs := codexAskQuestions(ask.vals["input"])
	if len(qs) != 2 || qs[0] != q1 || qs[1] != q2 {
		t.Fatalf("questions = %q, want [%q, %q]", qs, q1, q2)
	}

	// 2. Partial reply: user answers Q1 only (index 0). Card should record Q1's
	// answer, remain done=false while Q2 is still unanswered, and suppress raw XML.
	reply1JSON, _ := json.Marshal([]map[string]any{{
		"questionItemId": `["request_user_input_async","call_async_1",0]`,
		"question":       q1,
		"answer":         "Option A",
	}})
	appendLine := func(b []byte) {
		f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(b); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	appendLine(line("response_item", map[string]any{
		"type": "message", "id": "u_r1", "role": "user",
		"content": []map[string]any{{"type": "input_text", "text": "<send_user_message_question_reply>\n" + string(reply1JSON) + "\n</send_user_message_question_reply>"}},
	}))
	items, off, err = tr.ReadFrom(off, tools)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Kind != "tool" || items[0].Tool.ID() != "call_async_1" {
		t.Fatalf("partial reply items = %+v, want updated ask tool only", items)
	}
	if items[0].Tool.Done() {
		t.Fatal("partially answered multi-question call should stay done=false")
	}
	wantPartial := `Your questions have been answered: "` + q1 + `"="Option A". You can now continue with these answers in mind.`
	if got, _ := items[0].Tool.vals["result"].(string); got != wantPartial {
		t.Fatalf("partial result = %q, want %q", got, wantPartial)
	}

	// 3. Second reply: user answers Q2 (index 1). Card merges both answers and marks done=true.
	reply2JSON, _ := json.Marshal([]map[string]any{{
		"questionItemId": `["request_user_input_async","call_async_1",1]`,
		"question":       q2,
		"answer":         "zebra-42",
	}})
	appendLine(line("response_item", map[string]any{
		"type": "message", "id": "u_r2", "role": "user",
		"content": []map[string]any{{"type": "input_text", "text": "<send_user_message_question_reply>\n" + string(reply2JSON) + "\n</send_user_message_question_reply>"}},
	}))
	items, off, err = tr.ReadFrom(off, tools)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || !items[0].Tool.Done() {
		t.Fatalf("full reply items = %+v, want done=true ask tool", items)
	}
	wantFull := `Your questions have been answered: "` + q1 + `"="Option A", "` + q2 + `"="zebra-42". You can now continue with these answers in mind.`
	if got, _ := items[0].Tool.vals["result"].(string); got != wantFull {
		t.Fatalf("full result = %q, want %q", got, wantFull)
	}

	// 4. Blocking request_user_input with id/header/options + JSON answers output.
	syncArgs, _ := json.Marshal(map[string]any{
		"questions": []map[string]any{{
			"id":       "env",
			"header":   "Environment",
			"question": "Which target environment?",
			"options": []map[string]any{
				{"label": "staging", "description": "Pre-prod"},
				{"label": "prod", "description": "Live"},
			},
		}},
	})
	appendLine(line("response_item", map[string]any{"type": "function_call", "id": "fc_sync", "name": "request_user_input", "call_id": "call_sync_1", "arguments": string(syncArgs)}))
	appendLine(line("response_item", map[string]any{"type": "function_call_output", "call_id": "call_sync_1", "output": `{"answers":{"env":{"answers":["prod"]}}}`}))

	page, err := tr.ReadBefore(-1, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 {
		t.Fatalf("whole read got %d items (%+v), want 2 ask tools", len(page.Items), page.Items)
	}
	if got, _ := page.Items[0].Tool.vals["result"].(string); got != wantFull || !page.Items[0].Tool.Done() {
		t.Fatalf("whole read async = %q done=%v", got, page.Items[0].Tool.Done())
	}
	wantSync := `Your questions have been answered: "Which target environment?"="prod". You can now continue with these answers in mind.`
	if got, _ := page.Items[1].Tool.vals["result"].(string); page.Items[1].Tool.Name() != agyAsk || !page.Items[1].Tool.Done() || got != wantSync {
		t.Fatalf("whole read sync = name=%q done=%v result=%q", page.Items[1].Tool.Name(), page.Items[1].Tool.Done(), got)
	}
}
