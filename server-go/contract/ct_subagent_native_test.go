//go:build contract

package contract

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/mockllm"
)

// TestCtSubagentNativeTools: a Task subagent's Read, Write, Edit, Grep, Glob
// Bash and Skill in a local workspace give its model the same results and leave the
// same files whichever runs them — Node's tools (node mode, or a Go subagent
// run with ALMA_NODE_SUBAGENT_NATIVE=1) or the Go run's native ones.
func TestCtSubagentNativeTools(t *testing.T) {
	c := newClient(t)
	dir := t.TempDir()
	files := map[string]string{
		"notes.txt":     "first line\r\nsecond line\r\nthird",
		"edit.txt":      "keep\n  value = 1  \nend\n",
		"src/alpha.txt": "alpha one\nbeta\nalpha two\n",
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	wsp := ctWorkspace(t, c, dir)
	ctSkillsCleanup(t, c)
	skill := uniq("ct-subnat-skill")
	skillDir := ctWriteSkill(t, ctPersonalSkillsPath(t, c), skill, ctSkillMD(skill, "Subagent skill", "", "\n# Body\nRun the notes CLI.\n"))
	c.post("/api/skills/refresh", map[string]any{}).Want(200)
	llm := ctLLM(t)
	_, model := ctProvider(t, c, llm, "custom")
	tag := uniq("ct-subnat")
	subPrompt := "SUBTASK " + tag
	taskArgs := `{"description":"contract subtask","prompt":"` + subPrompt + `","subagent_type":"general-purpose","model":"` + model + `"}`
	parentCall := "call_parent_subnat"
	calls := []mockllm.ToolCall{
		{ID: "call_sn_read", Name: "Read", Args: `{"file_path":"notes.txt","offset":2}`},
		{ID: "call_sn_write", Name: "Write", Args: `{"file_path":"out/new.txt","content":"héllo\nworld"}`},
		{ID: "call_sn_edit", Name: "Edit", Args: `{"file_path":"edit.txt","old_string":"value = 1\nend","new_string":"value = 2\nend"}`},
		{ID: "call_sn_grep", Name: "Grep", Args: `{"pattern":"alpha","path":"src","output_mode":"content"}`},
		{ID: "call_sn_glob", Name: "Glob", Args: `{"pattern":"src/**","includeStats":false}`},
		{ID: "call_sn_bash", Name: "Bash", Args: `{"command":"echo \"t=${ALMA_THREAD_ID:+set} m=${ALMA_MESSAGE_ID:+set} c=$ALMA_TOOL_CALL_ID\"","description":"env"}`},
		{ID: "call_sn_skill", Name: "Skill", Args: `{"skill":" ` + strings.ToUpper(skill) + ` "}`},
		{ID: "call_sn_skill_missing", Name: "Skill", Args: `{"skill":"` + skill + `-nope"}`},
		{ID: "call_sn_read_missing", Name: "Read", Args: `{"file_path":"missing.txt"}`},
	}
	last := calls[len(calls)-1].ID
	subFinal := "SUBRESULT " + tag
	llm.On(func(r *mockllm.Request) bool {
		return r.Stream && r.HasToolResult(last) && bytes.Contains(r.Body, []byte(subPrompt))
	}, mockllm.Reply{Text: subFinal})
	llm.Once(func(r *mockllm.Request) bool { return r.Stream && strings.Contains(r.LastUserText(), subPrompt) }, mockllm.Reply{ToolCalls: calls})
	llm.On(func(r *mockllm.Request) bool { return r.Stream && r.HasToolResult(parentCall) }, mockllm.Reply{Text: "parent done " + tag})
	llm.Once(func(r *mockllm.Request) bool { return r.Stream && strings.Contains(r.LastUserText(), tag+"-go") }, mockllm.Reply{
		ToolCalls: []mockllm.ToolCall{{ID: parentCall, Name: "Task", Args: taskArgs}},
	})

	tid := str(ctThread(t, c, map[string]any{"model": model, "workspaceId": str(wsp["id"])})["id"])
	ws := wsDial(t, "/ws/threads")
	evs := turnEvents(t, ws, generate(t, ws, tid, model, tag+"-go"), tid)
	if indexOf(evs, 0, isType("generation_completed")) < 0 {
		t.Fatalf("turn did not complete; types %v", evTypes(evs))
	}
	var follow *mockllm.Request
	for _, r := range llm.RequestsOf(mockllm.KindChat) {
		if r.Stream && r.HasToolResult(last) && bytes.Contains(r.Body, []byte(subPrompt)) {
			r := r
			follow = &r
		}
	}
	if follow == nil {
		t.Fatalf("no subagent follow-up with the tool results; types %v", evTypes(evs))
	}
	var body any
	if err := json.Unmarshal(follow.Body, &body); err != nil {
		t.Fatal(err)
	}
	results := map[string]string{}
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
		"call_sn_read":          "second line\nthird",
		"call_sn_write":         `{"file_path":"out/new.txt","bytes_written":12,"updatedAt":"*"}`,
		"call_sn_edit":          `{"file_path":"edit.txt","replacements":1,"changed":true,"diff":" 1:keep\n-2:  value = 1  \n+2:value = 2\n 3:end","start_line":2}`,
		"call_sn_grep":          ctRgWant(`{"cwd":"src","pattern":"alpha","mode":"content","matches":[{"file":"src/alpha.txt","line":1,"preview":"alpha one"},{"file":"src/alpha.txt","line":3,"preview":"alpha two"}],"rawOutput":"./alpha.txt:1:alpha one\n./alpha.txt:3:alpha two\n","engine":"ripgrep"}`),
		"call_sn_glob":          `{"cwd":".","pattern":"src/**","matches":[{"path":"src/alpha.txt","type":"file"}]}`,
		"call_sn_bash":          `{"stdout":"t=set m=set c=call_sn_bash\n","stderr":"","stdoutComplete":true,"stderrComplete":true,"exitCode":0,"durationMs":*,"timedOut":false,"cwd":"*","background":false}`,
		"call_sn_read_missing":  "Error: File does not exist.",
		"call_sn_skill":         "# Skill: " + skill + "\n\n**Skill Directory:** `" + skillDir + "`*\n# Body\nRun the notes CLI.*",
		"call_sn_skill_missing": `Skill "` + skill + `-nope" not found. Available skills: *`,
	}
	for _, call := range calls {
		got, ok := results[call.ID]
		if !ok {
			t.Errorf("%s: no tool result in the subagent's follow-up", call.ID)
			continue
		}
		t.Logf("%s => %s", call.ID, got)
		if w := want[call.ID]; !ctWildMatch(w, got) {
			t.Errorf("%s:\n got %s\nwant %s", call.ID, got, w)
		}
	}
	for name, b := range map[string]string{"out/new.txt": "héllo\nworld", "edit.txt": "keep\nvalue = 2\nend\n"} {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(got) != b {
			t.Errorf("%s on disk: %q %v", name, got, err)
		}
	}
}
