package turns

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/ai/jsjson"
)

func historyJSON(t *testing.T, req *TurnHistoryRequest) string {
	t.Helper()
	msgs, err := ConvertHistory(req)
	if err != nil {
		t.Fatalf("ConvertHistory: %v", err)
	}
	b, err := json.Marshal(msgs)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func rawMsgs(t *testing.T, s string) []json.RawMessage {
	t.Helper()
	var out []json.RawMessage
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestConvertHistoryNormalizes(t *testing.T) {
	got := historyJSON(t, &TurnHistoryRequest{Messages: rawMsgs(t, `[
		{"id":"u","role":"user","parts":[{"type":"text","text":"hi"}]},
		{"id":"x","role":"assistant"},
		{"id":"a","role":"assistant","parts":[
			{"type":"text","text":"  "},
			{"type":"tool-Bash","toolCallId":"c1","state":"output-available","input":{"command":"ls"},"output":"ok"},
			{"type":"tool-Bash","toolCallId":"c1","state":"output-available","input":[1],"output":"dup"},
			{"type":"tool-Bash","toolCallId":"c2","state":"input-available","input":{"command":"sleep"}}
		]},
		{"id":"h","role":"assistant","parts":[{"type":"step-start"}]}
	]`)})
	for _, want := range []string{`"toolCallId":"c1_dup_1"`, `"input":{}`, `"toolCallId":"c2"`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
	if strings.Contains(got, `"text":"  "`) {
		t.Errorf("blank text kept: %s", got)
	}
}

func TestConvertHistoryReadImage(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.png"), []byte("png!"), 0o644); err != nil {
		t.Fatal(err)
	}
	msgs := rawMsgs(t, `[
		{"id":"u","role":"user","parts":[{"type":"text","text":"hi"}]},
		{"id":"a","role":"assistant","parts":[
			{"type":"tool-Read","toolCallId":"r1","state":"output-available","input":{},"output":{"content":"img","is_image":true,"mime_type":"image/png","image_cache_file":"a.png"}},
			{"type":"tool-Read","toolCallId":"r2","state":"output-available","input":{},"output":{"content":"bad","is_image":true,"mime_type":"image/png","image_base64":"a b"}}
		]}
	]`)
	yes, no := true, false
	got := historyJSON(t, &TurnHistoryRequest{Messages: msgs, ReadTools: []string{"Read"}, VisionInput: &yes, GalleryCacheDir: dir})
	if !strings.Contains(got, `"data":"cG5nIQ=="`) || !strings.Contains(got, "stored data is corrupted") {
		t.Errorf("vision: %s", got)
	}
	got = historyJSON(t, &TurnHistoryRequest{Messages: msgs, ReadTools: []string{"Read"}, VisionInput: &no, GalleryCacheDir: dir})
	if strings.Contains(got, "cG5nIQ==") || !strings.Contains(got, toolImageNoticeUnsupported) {
		t.Errorf("no vision: %s", got)
	}

	// Tools without a registered ToModelOutput must never have image_cache_file
	// rehydrated into raw image_base64 JSON text.
	unknown := rawMsgs(t, `[
		{"id":"u","role":"user","parts":[{"type":"text","text":"hi"}]},
		{"id":"a","role":"assistant","parts":[
			{"type":"tool-UnknownImgTool","toolCallId":"u1","state":"output-available","input":{},"output":{"content":"img","image_cache_file":"a.png"}}
		]}
	]`)
	got = historyJSON(t, &TurnHistoryRequest{Messages: unknown, ReadTools: []string{}, VisionInput: &yes, GalleryCacheDir: dir})
	if strings.Contains(got, "image_base64") || strings.Contains(got, "cG5nIQ==") {
		t.Errorf("unknown tool leaked rehydrated base64: %s", got)
	}
	if !strings.Contains(got, `"image_cache_file":"a.png"`) {
		t.Errorf("unknown tool lost image_cache_file metadata: %s", got)
	}
}

func TestConvertHistoryFallbacks(t *testing.T) {
	for name, s := range map[string]string{
		"output_text":   `[{"id":"a","role":"assistant","parts":[{"type":"output_text","text":"x"}]}]`,
		"string input":  `[{"id":"a","role":"assistant","parts":[{"type":"tool-Bash","toolCallId":"c","state":"output-available","input":"{}","output":"o"}]}]`,
		"odd role":      `[{"id":"a","role":5,"parts":[]}]`,
		"read odd type": `[{"id":"a","role":"assistant","parts":[{"type":"tool-Read","toolCallId":"c","state":"output-available","input":{},"output":7}]}]`,
	} {
		_, err := ConvertHistory(&TurnHistoryRequest{Messages: rawMsgs(t, s), ReadTools: []string{"Read"}})
		if _, ok := err.(errHistoryFallback); !ok {
			t.Errorf("%s: err %v, want a fallback", name, err)
		}
	}
}

func TestHistoryChildEnv(t *testing.T) {
	if env := HistoryChildEnv(nil, "http://x"); len(env) != 1 || env[0] != HistoryEnv+"=http://x" {
		t.Fatalf("env %v", env)
	}
	t.Setenv("ALMA_NODE_TURN_HISTORY", "1")
	if env := HistoryChildEnv(nil, "http://x"); len(env) != 0 {
		t.Fatalf("kill switch env %v", env)
	}
}

func TestProviderToolName(t *testing.T) {
	for in, want := range map[string]string{
		"git status && git diff --stat": "git_status_git_diff_--stat",
		"读取文件":                          "tool",
		"Read /x/y.ts":                  "Read_x_y_ts",
		"mcp__srv__tool-1":              "mcp__srv__tool-1",
	} {
		if got := providerToolName(in); got != want {
			t.Errorf("providerToolName(%q) = %q, want %q", in, got, want)
		}
	}
	if got := providerToolName(strings.Repeat("a", 80)); len(got) != 64 {
		t.Errorf("len = %d", len(got))
	}
	msgs := sanitizeModelMessages([]ai.ModelMessage{
		{Role: "assistant", Parts: []ai.ModelPart{{Type: "tool-call", ToolCallID: "c1", ToolName: "git status && ls", Input: jsjson.NewObject()}}},
		{Role: "tool", Parts: []ai.ModelPart{{Type: "tool-result", ToolCallID: "c1", ToolName: "git status && ls"}}},
	})
	if msgs[0].Parts[0].ToolName != "git_status_ls" || msgs[1].Parts[0].ToolName != "git_status_ls" {
		t.Errorf("got %q / %q", msgs[0].Parts[0].ToolName, msgs[1].Parts[0].ToolName)
	}
}

func TestSanitizeToolCallIDs(t *testing.T) {
	const guardianID = "guardian_assessment:123e4567-e89b-12d3-a456-426614174000"
	const wantGuardian = "guardian_assessment_123e4567-e89b-12d3-a456-426614174000"
	const agyID = "agy-subagent-550e8400~1"
	const wantAgy = "agy-subagent-550e8400_1"

	// End-to-end ConvertHistory with Codex ACP Guardian Review + Antigravity ACP IDs.
	raw := `[{"id":"a1","role":"assistant","parts":[` +
		`{"type":"tool-Guardian Review","toolCallId":"` + guardianID + `","state":"output-available","input":{"command":"ls"},"output":"allow"},` +
		`{"type":"tool-Task","toolCallId":"` + agyID + `","state":"output-available","input":{},"output":"done"}` +
		`]}]`
	converted, err := ConvertHistory(&TurnHistoryRequest{Messages: rawMsgs(t, raw)})
	if err != nil {
		t.Fatalf("ConvertHistory: %v", err)
	}
	if len(converted) != 2 || len(converted[0].Parts) != 2 || len(converted[1].Parts) != 2 {
		t.Fatalf("unexpected converted shape: %+v", converted)
	}
	if got := converted[0].Parts[0].ToolCallID; got != wantGuardian {
		t.Errorf("assistant guardian toolCallId = %q, want %q", got, wantGuardian)
	}
	if got := converted[1].Parts[0].ToolCallID; got != wantGuardian {
		t.Errorf("tool guardian toolCallId = %q, want %q", got, wantGuardian)
	}
	if got := converted[0].Parts[1].ToolCallID; got != wantAgy {
		t.Errorf("assistant agy toolCallId = %q, want %q", got, wantAgy)
	}
	if got := converted[1].Parts[1].ToolCallID; got != wantAgy {
		t.Errorf("tool agy toolCallId = %q, want %q", got, wantAgy)
	}
	if got := converted[0].Parts[0].ToolName; got != "Guardian_Review" {
		t.Errorf("guardian toolName = %q, want Guardian_Review", got)
	}

	// Collisions with distinct invalid IDs, existing valid IDs, empty/non-ASCII IDs, and tool-approval-request.
	msgs := sanitizeModelMessages([]ai.ModelMessage{
		{Role: "assistant", Parts: []ai.ModelPart{
			{Type: "tool-call", ToolCallID: "call:1", ToolName: "Bash", Input: jsjson.NewObject()},
			{Type: "tool-approval-request", ApprovalID: "appr-1", ToolCallID: "call:1"},
			{Type: "tool-call", ToolCallID: "call/1", ToolName: "Bash", Input: jsjson.NewObject()},
			{Type: "tool-call", ToolCallID: ":::", ToolName: "Bash", Input: jsjson.NewObject()},
			{Type: "tool-call", ToolCallID: "工具", ToolName: "Bash", Input: jsjson.NewObject()},
			{Type: "tool-call", ToolCallID: "", ToolName: "Bash", Input: jsjson.NewObject()},
			{Type: "tool-call", ToolCallID: "call_1", ToolName: "Bash", Input: jsjson.NewObject()},
		}},
		{Role: "tool", Parts: []ai.ModelPart{
			{Type: "tool-result", ToolCallID: "call:1", ToolName: "Bash"},
			{Type: "tool-result", ToolCallID: "call/1", ToolName: "Bash"},
			{Type: "tool-result", ToolCallID: ":::", ToolName: "Bash"},
			{Type: "tool-result", ToolCallID: "工具", ToolName: "Bash"},
			{Type: "tool-result", ToolCallID: "", ToolName: "Bash"},
			{Type: "tool-result", ToolCallID: "call_1", ToolName: "Bash"},
		}},
	})
	wantAssistant := []string{"call_1_2", "call_1_2", "call_1_3", "call", "call_2", "call_3", "call_1"}
	for i, want := range wantAssistant {
		if got := msgs[0].Parts[i].ToolCallID; got != want {
			t.Errorf("assistant part %d ToolCallID = %q, want %q", i, got, want)
		}
	}
	wantTool := []string{"call_1_2", "call_1_3", "call", "call_2", "call_3", "call_1"}
	for i, want := range wantTool {
		if got := msgs[1].Parts[i].ToolCallID; got != want {
			t.Errorf("tool part %d ToolCallID = %q, want %q", i, got, want)
		}
	}

	// Long already-valid IDs pass through unchanged.
	longValid := "call_" + strings.Repeat("a", 70)
	clean := sanitizeModelMessages([]ai.ModelMessage{
		{Role: "assistant", Parts: []ai.ModelPart{{Type: "tool-call", ToolCallID: longValid, ToolName: "Bash", Input: jsjson.NewObject()}}},
		{Role: "tool", Parts: []ai.ModelPart{{Type: "tool-result", ToolCallID: longValid, ToolName: "Bash"}}},
	})
	if clean[0].Parts[0].ToolCallID != longValid || clean[1].Parts[0].ToolCallID != longValid {
		t.Errorf("valid long ID was altered: %q / %q", clean[0].Parts[0].ToolCallID, clean[1].Parts[0].ToolCallID)
	}
}
