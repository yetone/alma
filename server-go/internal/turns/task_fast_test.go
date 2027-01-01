package turns

import (
	"context"
	"testing"

	"github.com/yetone/alma/server-go/ai/provider"
)

// The template of a turn carries the tier its sub-agents start at.
func TestTaskTemplateFastTier(t *testing.T) {
	for _, c := range []struct {
		name  string
		tiers []string
		pin   string
		want  any
	}{
		{"pinned on", []string{"default", "priority"}, "on", "priority"},
		{"pinned off", []string{"default", "priority"}, "off", "default"},
		{"no choice anywhere", []string{"default", "priority"}, "inherit", nil},
		{"a model without the priority tier", nil, "on", nil},
	} {
		tr := templateTurn(&TaskTemplateEnv{FastPin: c.pin})
		tr.p.ModelServiceTiers = c.tiers
		tpl, why := tr.goTaskTemplate(context.Background())
		if tpl == nil {
			t.Fatalf("%s: no template: %v", c.name, why)
		}
		h, ok := tpl["base"].(map[string]any)["headers"].(map[string]any)
		if !ok {
			t.Fatalf("%s: no headers object", c.name)
		}
		if got := h[serviceTierHeaderKey]; got != c.want {
			t.Errorf("%s: tier %v, want %v", c.name, got, c.want)
		}
	}
}

// A sub-agent's calls go out at the chat's tier, unless Settings or its own
// profile pins another (X: @zyh6036: the main chat ran Fast, its sub-agents
// did not).
func TestTaskRunFastTier(t *testing.T) {
	if !localBridgeInGo() {
		t.Skip("Node-less turns are off here")
	}
	for _, c := range []struct {
		name    string
		chat    any // chat_threads.fast_mode
		pin     string
		profile string // the profile "worker"'s own pin
		tiers   []string
		want    string
	}{
		{"follows a Fast chat", 1, "inherit", "", []string{"default", "priority"}, "priority"},
		{"follows a chat with Fast off", 0, "inherit", "", []string{"default", "priority"}, "default"},
		{"a chat without a choice", nil, "inherit", "", []string{"default", "priority"}, ""},
		{"Settings pin over the chat", 0, "on", "", []string{"default", "priority"}, "priority"},
		{"the profile's pin over Settings", 1, "on", "off", []string{"default", "priority"}, "default"},
		{"the profile's pin alone", 0, "inherit", "on", []string{"default", "priority"}, "priority"},
		{"a model without the priority tier", 1, "on", "on", nil, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			env := &TaskTemplateEnv{MaxSteps: 10, FastPin: c.pin}
			if c.profile != "" {
				env.ProfileFast = map[string]string{"worker": c.profile}
			}
			tr, db := nodeLessTaskTurn(t, env, sse(chunk(`{"role":"assistant","content":"all done"}`, ""), chunk(`{}`, "stop"), usageChunk))
			for _, q := range []string{
				`ALTER TABLE chat_threads ADD COLUMN fast_mode INTEGER`,
				`INSERT OR IGNORE INTO chat_threads (id) VALUES ('th')`,
			} {
				if _, err := db.Exec(q); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := db.Exec(`UPDATE chat_threads SET fast_mode = ? WHERE id = 'th'`, c.chat); err != nil {
				t.Fatal(err)
			}
			tr.p.ModelServiceTiers = c.tiers
			tr.r.TaskResolve = func(_ context.Context, in TaskResolveInput) (*TaskResolveResult, string, error) {
				return &TaskResolveResult{SubagentType: in.SubagentType, Agent: &TaskResolveAgent{ID: "worker", Name: "Worker"}}, "", nil
			}
			var headers []map[string]string
			model := tr.r.SubagentModel
			tr.r.SubagentModel = func(req *SubagentRequest) (provider.LanguageModel, error) {
				headers = append(headers, req.Headers)
				return model(req)
			}
			if _, err := tr.nativeTask(context.Background(), localTaskBridge{tr}, tr.r.Tasks, nodeLessTaskInput("statusline-setup"), "call1"); err != nil {
				t.Fatalf("task: %v", err)
			}
			if len(headers) == 0 {
				t.Fatal("the run asked for no model")
			}
			if got := headers[0][serviceTierHeaderKey]; got != c.want {
				t.Errorf("tier %q, want %q (headers %v)", got, c.want, headers[0])
			}
			if headers[0]["x-session-id"] == "" {
				t.Error("the session header is gone")
			}
		})
	}
}

// Fast switched on after the template was made: a run started then has it.
func TestTaskRunFastFollowsASwitchDuringTheTurn(t *testing.T) {
	if !localBridgeInGo() {
		t.Skip("Node-less turns are off here")
	}
	env := &TaskTemplateEnv{MaxSteps: 10, FastPin: "off"}
	tr, _ := nodeLessTaskTurn(t, env, sse(chunk(`{"role":"assistant","content":"one"}`, ""), chunk(`{}`, "stop"), usageChunk),
		sse(chunk(`{"role":"assistant","content":"two"}`, ""), chunk(`{}`, "stop"), usageChunk))
	tr.p.ModelServiceTiers = []string{"default", "priority"}
	var tiers []string
	model := tr.r.SubagentModel
	tr.r.SubagentModel = func(req *SubagentRequest) (provider.LanguageModel, error) {
		tiers = append(tiers, req.Headers[serviceTierHeaderKey])
		return model(req)
	}
	for i, c := range []struct{ pin, want string }{{"off", "default"}, {"on", "priority"}} {
		env.FastPin, tiers = c.pin, nil
		if _, err := tr.nativeTask(context.Background(), localTaskBridge{tr}, tr.r.Tasks, nodeLessTaskInput("statusline-setup"), "call"+string(rune('1'+i))); err != nil {
			t.Fatalf("task %d: %v", i, err)
		}
		if len(tiers) == 0 {
			t.Fatalf("task %d asked for no model", i)
		}
		for _, got := range tiers {
			if got != c.want {
				t.Errorf("Fast %s: tiers %q, want %q", c.pin, tiers, c.want)
				break
			}
		}
	}
}
