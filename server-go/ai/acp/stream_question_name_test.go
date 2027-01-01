package acp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/ai/provider"
)

// The question card is drawn for a tool named AskUserQuestion, whatever title
// Claude's adapter gives the call. Other tools keep their title.
func TestQuestionKeepsItsToolName(t *testing.T) {
	names := func(tool string, updates ...*jsjson.Object) string {
		var st streamState
		st.reset()
		em := &sliceEmitter{}
		for _, u := range updates {
			u.Set("toolCallId", "c1")
			u.Set("_meta", jsjson.Obj("claudeCode", jsjson.Obj("toolName", tool)))
			if err := st.handle(em, jsjson.Obj("sessionId", "s1", "update", u)); err != nil {
				t.Fatalf("handle: %v", err)
			}
		}
		var out []string
		for _, p := range em.parts {
			switch p.Type {
			case provider.StreamToolInputStart:
				out = append(out, p.ToolName)
			case provider.StreamToolCall:
				var in struct{ ToolName string }
				if err := json.Unmarshal([]byte(p.Input), &in); err != nil {
					t.Fatal(err)
				}
				out = append(out, in.ToolName)
			}
		}
		return strings.Join(out, ",")
	}
	steps := func(first, then string) []*jsjson.Object {
		return []*jsjson.Object{
			jsjson.Obj("sessionUpdate", "tool_call", "title", first, "status", "pending"),
			jsjson.Obj("sessionUpdate", "tool_call_update", "title", then, "rawInput", jsjson.Obj("questions", []any{})),
		}
	}
	if got := names("AskUserQuestion", steps("Asking for your input", "Which one?")...); got != "AskUserQuestion,AskUserQuestion" {
		t.Errorf("question named %q", got)
	}
	if got := names("Bash", steps("Terminal", "ls -la")...); got != "Terminal,ls -la" {
		t.Errorf("other tool named %q", got)
	}
}
