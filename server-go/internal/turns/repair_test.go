package turns

import (
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/ai/provider"
)

// Schemas as zod-to-JSON-schema renders the Node tools' input schemas.
const (
	grepSchema     = `{"type":"object","properties":{"pattern":{"type":"string"},"path":{"type":"string"},"head_limit":{"type":"number"},"offset":{"type":"number"},"output_mode":{"type":"string","enum":["content","files_with_matches","count"]}},"required":["pattern"]}`
	globSchema     = `{"type":"object","properties":{"pattern":{"type":"string"},"path":{"type":"string"},"limit":{"type":"number"}},"required":["pattern"]}`
	readSchema     = `{"type":"object","properties":{"file_path":{"type":"string"},"offset":{"type":"integer"},"limit":{"type":"integer"}},"required":["file_path"]}`
	webFetchSchema = `{"type":"object","properties":{"url":{"type":"string"},"prompt":{"type":"string"}},"required":["url","prompt"]}`
	flagSchema     = `{"type":"object","properties":{"flag":{"type":"boolean"},"mode":{"type":"string","enum":["content","count"]}}}`
)

func schemaOf(t *testing.T, s string) any {
	t.Helper()
	v, err := jsjson.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func healed(t *testing.T, schema, toolName, raw string) (string, bool, []string) {
	t.Helper()
	in, changed, notes, err := healToolInput(schemaOf(t, schema), raw, toolName)
	if err != nil {
		t.Fatal(err)
	}
	return jsjson.MarshalString(in), changed, notes
}

// The cases of electron/tools/toolCallRepair.test.ts.
func TestHealToolInput(t *testing.T) {
	cases := []struct {
		name, schema, tool, raw, want string
		changed                       bool
	}{
		{"grep numbers", grepSchema, "Grep", `{"pattern":"foo","head_limit":"50","offset":"10"}`, `{"pattern":"foo","head_limit":50,"offset":10}`, true},
		{"glob renames", globSchema, "Glob", `{"glob_pattern":"**/*.ts","target_directory":"src","limit":"5"}`, `{"limit":5,"pattern":"**/*.ts","path":"src"}`, true},
		{"read path", readSchema, "Read", `{"path":"/tmp/a.ts","offset":"5","limit":"100"}`, `{"offset":5,"limit":100,"file_path":"/tmp/a.ts"}`, true},
		{"valid key kept", grepSchema, "Grep", `{"pattern":"foo","path":"src"}`, `{"pattern":"foo","path":"src"}`, false},
		{"no overwrite", readSchema, "Read", `{"file_path":"/real.ts","path":"/wrong.ts"}`, `{"file_path":"/real.ts","path":"/wrong.ts"}`, false},
		{"camelCase", readSchema, "Read", `{"filePath":"/tmp/a.ts"}`, `{"file_path":"/tmp/a.ts"}`, true},
		{"bool and enum", flagSchema, "", `{"flag":"true","mode":"Content"}`, `{"flag":true,"mode":"content"}`, true},
		{"non-numeric", grepSchema, "Grep", `{"pattern":"foo","head_limit":"lots"}`, `{"pattern":"foo","head_limit":"lots"}`, false},
		{"empty", grepSchema, "Grep", ``, `{}`, true},
		{"nothing to heal", readSchema, "Read", `{"file_path":"/tmp/a.ts","offset":1}`, `{"file_path":"/tmp/a.ts","offset":1}`, false},
	}
	for _, c := range cases {
		got, changed, _ := healed(t, c.schema, c.tool, c.raw)
		if changed != c.changed || !sameObject(t, got, c.want) {
			t.Errorf("%s: got %s changed=%v, want %s changed=%v", c.name, got, changed, c.want, c.changed)
		}
	}
	got, changed, notes := healed(t, webFetchSchema, "WebFetch", `{"url":"https://example.com"}`)
	in, _ := jsjson.DecodeString(got)
	p, _ := in.(*jsjson.Object).Get("prompt")
	if s, _ := p.(string); !changed || s == "" || !strings.Contains(strings.Join(notes, ";"), "prompt") {
		t.Errorf("webfetch fallback: %s %v %v", got, changed, notes)
	}
}

// sameObject compares key sets and values, ignoring order.
func sameObject(t *testing.T, a, b string) bool {
	t.Helper()
	va, _ := jsjson.DecodeString(a)
	vb, _ := jsjson.DecodeString(b)
	oa, _ := va.(*jsjson.Object)
	ob, _ := vb.(*jsjson.Object)
	if oa == nil || ob == nil || len(oa.Keys()) != len(ob.Keys()) {
		return false
	}
	for _, k := range oa.Keys() {
		x, _ := oa.Get(k)
		y, ok := ob.Get(k)
		if !ok || jsjson.MarshalString(x) != jsjson.MarshalString(y) {
			return false
		}
	}
	return true
}

func TestResolveToolName(t *testing.T) {
	available := []string{"Read", "Write", "Grep", "Glob", "WebFetch", "Bash"}
	for req, want := range map[string]string{
		"grep": "Grep", "web_fetch": "WebFetch", "webfetch": "WebFetch",
		"default_api:Read": "Read", "functions.web_fetch": "WebFetch", "default_api:Nope": "",
		"read_file": "Read", "fetch": "WebFetch", "shell": "Bash", "LaunchMissiles": "",
	} {
		got, err := resolveToolName(req, available)
		if err != nil || got != want {
			t.Errorf("resolveToolName(%q) = %q, %v; want %q", req, got, err, want)
		}
	}
	// Node's alias table is a plain object: "constructor" finds
	// Object.prototype.constructor and the repair throws (-> null).
	if _, err := resolveToolName("constructor", available); err == nil {
		t.Error("constructor: want the alias-lookup error")
	}
}

func TestRepairToolCall(t *testing.T) {
	schemas := map[string]string{"Read": readSchema, "Grep": grepSchema}
	opts := func(name, input string, err error) ai.RepairToolCallOptions {
		return ai.RepairToolCallOptions{
			ToolCall:    provider.StreamPart{Type: "tool-call", ToolCallID: "call_1", ToolName: name, Input: input},
			InputSchema: func(n string) any { return schemaOf(t, schemas[n]) },
			Error:       err,
		}
	}
	invalid := &ai.InvalidToolInputError{ToolName: "Read"}
	got, err := repairToolCall(opts("Read", `{"path":"/tmp/a.ts","offset":"5"}`, invalid))
	if err != nil || got == nil || !sameObject(t, got.Input, `{"file_path":"/tmp/a.ts","offset":5}`) || got.ToolCallID != "call_1" {
		t.Fatalf("repair = %+v, %v", got, err)
	}
	if got, err := repairToolCall(opts("Grep", `{"head_limit":"lots"}`, invalid)); got != nil || err != nil {
		t.Fatalf("unrepairable = %+v, %v", got, err)
	}
}

func TestHealToolInputDeepSeekQwenCases(t *testing.T) {
	const (
		editSchema = `{"type":"object","properties":{"file_path":{"type":"string"},"old_string":{"type":"string"},"new_string":{"type":"string"},"replace_all":{"type":"boolean"}},"required":["file_path","old_string"]}`
		bashSchema = `{"type":"object","properties":{"command":{"type":"string"},"description":{"type":"string"},"timeout_ms":{"type":"integer"},"run_in_background":{"type":"boolean"}},"required":["command","description"]}`
		taskSchema = `{"type":"object","properties":{"description":{"type":"string","minLength":3,"maxLength":80},"prompt":{"type":"string"}},"required":["description","prompt"]}`
	)
	cases := []struct {
		name, schema, tool, raw, want string
		changed                       bool
	}{
		{"edit relaxed+aliases", editSchema, "Edit", "{path: '/tmp/a.ts', old_str: 'foo', new_str: 'bar', all: 'true',}", `{"file_path":"/tmp/a.ts","old_string":"foo","new_string":"bar","replace_all":true}`, true},
		{"bash extra brace+desc fallback", bashSchema, "Bash", `{"cmd":"git status"}}`, `{"command":"git status","description":"git status"}`, true},
		{"bash old timeout", bashSchema, "Bash", `{"command":"npm test","description":"d","timeout":"60"}`, `{"command":"npm test","description":"d","timeout_ms":60000}`, true},
		{"bash timeoutSeconds", bashSchema, "Bash", `{"command":"npm test","description":"d","timeoutSeconds":90}`, `{"command":"npm test","description":"d","timeout_ms":90000}`, true},
		{"bash blank desc+null timeout", bashSchema, "Bash", `{"command":"npm test","description":"  ","timeout":null}`, `{"command":"npm test","description":"npm test"}`, true},
		{"bash empty no fake desc", bashSchema, "Bash", `{}`, `{}`, false},
		{"missing closing brace", readSchema, "Read", `{"file_path":"/tmp/a.ts","offset":2`, `{"file_path":"/tmp/a.ts","offset":2}`, true},
		{"markdown fence", readSchema, "Read", "```json\n{\"file_path\":\"/tmp/a.ts\"}\n```", `{"file_path":"/tmp/a.ts"}`, true},
		{"double encoded json", readSchema, "Read", `"{\"file_path\":\"/tmp/a.ts\",\"limit\":null}"`, `{"file_path":"/tmp/a.ts"}`, true},
		{"literal newline in string", editSchema, "Edit", "{\"file_path\":\"/tmp/a.ts\",\"old_string\":\"a\nb\",\"new_string\":\"a\nc\"}", `{"file_path":"/tmp/a.ts","old_string":"a\nb","new_string":"a\nc"}`, true},
		{"proto key rejected", readSchema, "Read", "{file_path: '/tmp/a.ts', '__proto__': {x: 1}}", `{}`, false},
		{"task missing desc", taskSchema, "Task", `{"prompt":"Investigate flaky test\nline 2"}`, `{"prompt":"Investigate flaky test\nline 2","description":"Investigate flaky test"}`, true},
		{"task long desc clamped", taskSchema, "Task", `{"description":"` + strings.Repeat("x", 95) + `","prompt":"do work"}`, `{"description":"` + strings.Repeat("x", 77) + `...","prompt":"do work"}`, true},
		{"regex backslash preserved", `{"type":"object","properties":{"pattern":{"type":"string"}},"required":["pattern"]}`, "Grep", `{"pattern":"\d+\s+"}`, `{"pattern":"\\d+\\s+"}`, true},
		{"regex parens preserved", `{"type":"object","properties":{"pattern":{"type":"string"}},"required":["pattern"]}`, "Grep", `{"pattern":"foo\(bar\)"}`, `{"pattern":"foo\\(bar\\)"}`, true},
		{"windows path preserved", readSchema, "Read", `{"file_path":"C:\Users\alice\app.ts"}`, `{"file_path":"C:\\Users\\alice\\app.ts"}`, true},
		{"task id not mapped to agent_id", `{"type":"object","properties":{"description":{"type":"string"},"prompt":{"type":"string"},"agent_id":{"type":"string"}},"required":["description","prompt"]}`, "Task", `{"description":"run","prompt":"go","id":"123"}`, `{"description":"run","prompt":"go","id":"123"}`, false},
	}
	for _, c := range cases {
		got, changed, _ := healed(t, c.schema, c.tool, c.raw)
		if changed != c.changed || !sameObject(t, got, c.want) {
			t.Errorf("%s: got %s changed=%v, want %s changed=%v", c.name, got, changed, c.want, c.changed)
		}
	}
	for req, want := range map[string]string{
		"str_replace": "Edit", "view_file": "Read", "execute_command": "Bash", "use_skill": "Skill",
	} {
		got, err := resolveToolName(req, []string{"Read", "Edit", "Bash", "Skill"})
		if err != nil || got != want {
			t.Errorf("resolveToolName(%q) = %q, %v; want %q", req, got, err, want)
		}
	}
}

func TestHealToolInputUnwrapEnvelope(t *testing.T) {
	const (
		bashSchema          = `{"type":"object","properties":{"command":{"type":"string"},"description":{"type":"string"},"timeout_ms":{"type":"integer"},"run_in_background":{"type":"boolean"}},"required":["command","description"]}`
		toolWithArgsSchema  = `{"type":"object","properties":{"arguments":{"type":"string"},"command":{"type":"string"}},"required":["arguments"]}`
		toolWithInputSchema = `{"type":"object","properties":{"input":{"type":"string"}},"required":["input"]}`
	)
	cases := []struct {
		name, schema, tool, raw, want string
		changed                       bool
	}{
		{
			"arguments string with bash fallback",
			bashSchema, "Bash",
			`{"arguments":"{\"command\":\"git status\"}"}`,
			`{"command":"git status","description":"git status"}`,
			true,
		},
		{
			"arguments object with alias and timeout",
			bashSchema, "Bash",
			`{"arguments":{"cmd":"npm test","timeout":"60"}}`,
			`{"command":"npm test","description":"npm test","timeout_ms":60000}`,
			true,
		},
		{
			"parameters fenced relaxed json",
			readSchema, "Read",
			`{"parameters":"` + "```json\\n{\\\"path\\\":\\\"/tmp/a.ts\\\",\\\"limit\\\":\\\"20\\\"}\\n```" + `"}`,
			`{"file_path":"/tmp/a.ts","limit":20}`,
			true,
		},
		{
			"params double encoded inner string",
			bashSchema, "Bash",
			`{"params":"\"{\\\"command\\\":\\\"ls\\\",\\\"description\\\":\\\"list\\\"}\""}`,
			`{"command":"ls","description":"list"}`,
			true,
		},
		{
			"nested double wrap",
			bashSchema, "Bash",
			`{"parameters":{"arguments":"{\"command\":\"pwd\",\"description\":\"cwd\"}"}}`,
			`{"command":"pwd","description":"cwd"}`,
			true,
		},
		{
			"input envelope",
			readSchema, "Read",
			`{"input":"{\"filePath\":\"/tmp/b.ts\"}"}`,
			`{"file_path":"/tmp/b.ts"}`,
			true,
		},
		{
			"legit arguments property not unwrapped",
			toolWithArgsSchema, "CustomExec",
			`{"arguments":"{\"command\":\"ls\"}"}`,
			`{"arguments":"{\"command\":\"ls\"}"}`,
			false,
		},
		{
			"peels outer arguments and stops at real input property",
			toolWithInputSchema, "CustomTool",
			`{"arguments":"{\"input\":\"hello\"}"}`,
			`{"input":"hello"}`,
			true,
		},
		{
			"multi-key object not unwrapped",
			bashSchema, "Bash",
			`{"arguments":"{\"command\":\"ls\"}","extra":1}`,
			`{"arguments":"{\"command\":\"ls\"}","extra":1}`,
			false,
		},
		{
			"unrelated inner keys not unwrapped",
			bashSchema, "Bash",
			`{"arguments":"{\"unrelated\":1}"}`,
			`{"arguments":"{\"unrelated\":1}"}`,
			false,
		},
		{
			"prototype property name not treated as schema match",
			bashSchema, "Bash",
			`{"arguments":"{\"toString\":\"x\"}"}`,
			`{"arguments":"{\"toString\":\"x\"}"}`,
			false,
		},
		{
			"empty inner object not unwrapped",
			bashSchema, "Bash",
			`{"arguments":"{}"}`,
			`{"arguments":"{}"}`,
			false,
		},
		{
			"proto key in wrapped string rejected",
			bashSchema, "Bash",
			`{"arguments":"{\"command\":\"ls\",\"__proto__\":{\"polluted\":true}}"}`,
			`{"arguments":"{\"command\":\"ls\",\"__proto__\":{\"polluted\":true}}"}`,
			false,
		},
		{
			"proto key in wrapped object rejected",
			bashSchema, "Bash",
			`{"arguments":{"command":"ls","nested":{"constructor":{}}}}`,
			`{"arguments":{"command":"ls","nested":{"constructor":{}}}}`,
			false,
		},
		{
			"enveloped bash timeoutSeconds only",
			bashSchema, "Bash",
			`{"arguments":{"timeoutSeconds":90}}`,
			`{"timeout_ms":90000}`,
			true,
		},
		{
			"enveloped bash command with timeout_seconds",
			bashSchema, "Bash",
			`{"arguments":"{\"command\":\"npm test\",\"timeout_seconds\":45}"}`,
			`{"command":"npm test","description":"npm test","timeout_ms":45000}`,
			true,
		},
	}
	for _, c := range cases {
		got, changed, _ := healed(t, c.schema, c.tool, c.raw)
		if changed != c.changed || !sameObject(t, got, c.want) {
			t.Errorf("%s: got %s changed=%v, want %s changed=%v", c.name, got, changed, c.want, c.changed)
		}
	}

	// End-to-end repairToolCall with #802 Bash payload.
	got, err := repairToolCall(ai.RepairToolCallOptions{
		ToolCall:    provider.StreamPart{Type: "tool-call", ToolCallID: "call_802", ToolName: "Bash", Input: `{"arguments":"{\"command\":\"echo hi\"}"}`},
		InputSchema: func(string) any { return schemaOf(t, bashSchema) },
		Error:       &ai.InvalidToolInputError{ToolName: "Bash"},
	})
	if err != nil || got == nil || !sameObject(t, got.Input, `{"command":"echo hi","description":"echo hi"}`) {
		t.Fatalf("repairToolCall #802 = %+v, %v", got, err)
	}
}
