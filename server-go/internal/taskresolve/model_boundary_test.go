package taskresolve

import (
	"context"
	"testing"
)

// These fixtures exercise resolution and the existing workspace boundary reader;
// providers are inert rows in the rig's synthetic database, never live clients.
func TestResolveModelBoundary(t *testing.T) {
	const denied = `Project "Alma" only allows these models: oa:allowed. Requested: oa:other. Change the project's run configuration to use another model.`
	const agentDenied = `Project "Alma" only allows delegation to: designer. "developer" is outside the project boundary — ask the user to adjust the project settings if it is needed.`
	for _, tc := range []struct {
		name, agents, config string
		in                   Input
		model                string
		fromCaller           bool
		errText              string
		node                 bool
	}{
		{name: "allowed ordinary caller", in: Input{SubagentType: "Explore", Model: "  oa:allowed  "}, model: "oa:allowed", fromCaller: true},
		{name: "denied ordinary caller", in: Input{SubagentType: "Explore", Model: "oa:other"}, errText: denied},
		{name: "selected pin denied", agents: customAgents, in: Input{AgentID: "developer", Model: "oa:allowed"}, errText: `Project "Alma" only allows these models: oa:allowed. Requested: oa:pinned. Change the project's run configuration to use another model.`},
		{name: "selected pin wins", config: `{"restricted":{"models":["oa:pinned"]}}`, agents: customAgents, in: Input{AgentID: "developer", Model: "oa:other"}, model: "oa:pinned"},
		{name: "allowed named caller", in: Input{AgentID: "developer", Model: "oa:allowed"}, model: "oa:allowed", fromCaller: true},
		{name: "unavailable caller inherits", in: Input{Model: "missing:model"}},
		{name: "disabled caller inherits", in: Input{Model: "off:model"}},
		{name: "malformed caller inherits", in: Input{Model: "invented"}},
		{name: "blank model inherits", in: Input{Model: "  "}},
		{name: "unrestricted caller", config: `{"restricted":{"models":[]}}`, in: Input{Model: "oa:other"}, model: "oa:other", fromCaller: true},
		{name: "unrestricted unchecked pin", config: `{"restricted":{"models":[]}}`, agents: `{"profiles":[{"id":"developer","name":"Dev","model":" missing:pinned ","reasoningEffort":"high"}]}`, in: Input{AgentID: "developer"}, model: "missing:pinned"},
		{name: "allowed unchecked pin", config: `{"restricted":{"models":["missing:pinned"]}}`, agents: `{"profiles":[{"id":"developer","name":"Dev","model":"missing:pinned","reasoningEffort":"high"}]}`, in: Input{AgentID: "developer"}, model: "missing:pinned"},
		{name: "agent boundary preserved", config: `{"restricted":{"agents":["designer"],"models":["oa:allowed"]}}`, in: Input{AgentID: "developer", Model: "oa:other"}, errText: agentDenied},
		{name: "allowed agent model denied", config: `{"restricted":{"agents":["developer"],"models":["oa:allowed"]}}`, in: Input{AgentID: "developer", Model: "oa:other"}, errText: denied},
		{name: "boundary reader falls back", config: `{"restricted":{"models":["\ud800"]}}`, in: Input{Model: "oa:allowed"}, node: true},
		{name: "unavailable caller skips unreadable boundary", config: `{"restricted":{"models":["\ud800"]}}`, in: Input{Model: "missing:model"}},
		{name: "empty selection skips unreadable boundary", config: `{"restricted":{"models":["\ud800"]}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := rig(t, tc.agents)
			config := tc.config
			if config == "" {
				config = `{"restricted":{"models":[" oa:allowed "]}}`
			}
			if _, err := r.DB().Exec(`UPDATE workspaces SET project_config = ? WHERE id = 'w1'`, config); err != nil {
				t.Fatal(err)
			}
			in := tc.in
			in.ThreadID = "t1"
			res, text, err := r.Resolve(context.Background(), in)
			if tc.node {
				if err != ErrNode || text != "" || res != nil {
					t.Fatalf("want Node fallback, got result=%+v text=%q err=%v", res, text, err)
				}
				return
			}
			if err != nil || text != tc.errText {
				t.Fatalf("got text=%q err=%v; want text=%q", text, err, tc.errText)
			}
			if tc.errText != "" {
				if res != nil {
					t.Fatalf("refusal returned a result: %+v", res)
				}
				return
			}
			if res == nil || res.Model != tc.model || res.FromCaller != tc.fromCaller {
				t.Fatalf("got %+v; want model=%q fromCaller=%v", res, tc.model, tc.fromCaller)
			}
			if in.AgentID != "" && (res.Agent == nil || res.Agent.ID != in.AgentID || res.SubagentType != "coder") {
				t.Fatalf("selected role changed: %+v", res)
			}
			if in.AgentID == "" && (res.Agent != nil || res.SubagentType != in.SubagentType) {
				t.Fatalf("ordinary Task type changed: %+v", res)
			}
		})
	}
}

func TestResolveModelBoundaryThread(t *testing.T) {
	for _, tc := range []struct {
		name, threadID, setup string
		denied                bool
	}{
		{name: "restricted boundary thread", threadID: "t1", denied: true},
		{name: "other thread remains unrestricted", threadID: "t2"},
		{name: "no thread"},
		{name: "unknown thread", threadID: "unknown"},
		{name: "temporary workspace", threadID: "t3", setup: `UPDATE workspaces SET project_config = '{"restricted":{"models":["oa:allowed"]}}' WHERE id = 'w3'`},
		{name: "restricted artifact does not replace free workspace", threadID: "t2", setup: `UPDATE chat_threads SET artifact_workspace_id = 'w1' WHERE id = 't2'`},
		{name: "free artifact does not replace restricted workspace", threadID: "t1", setup: `UPDATE chat_threads SET artifact_workspace_id = 'w2' WHERE id = 't1'`, denied: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := rig(t, "")
			if _, err := r.DB().Exec(`UPDATE workspaces SET project_config = '{"restricted":{"models":["oa:allowed"]}}' WHERE id = 'w1'`); err != nil {
				t.Fatal(err)
			}
			if tc.setup != "" {
				if _, err := r.DB().Exec(tc.setup); err != nil {
					t.Fatal(err)
				}
			}
			res, text, err := r.Resolve(context.Background(), Input{ThreadID: tc.threadID, Model: "oa:other"})
			if err != nil {
				t.Fatal(err)
			}
			if tc.denied {
				const want = `Project "Alma" only allows these models: oa:allowed. Requested: oa:other. Change the project's run configuration to use another model.`
				if res != nil || text != want {
					t.Fatalf("want refusal %q; got %+v %q", want, res, text)
				}
			} else if text != "" || res == nil || res.Model != "oa:other" || !res.FromCaller {
				t.Fatalf("unrestricted thread: result=%+v text=%q", res, text)
			}
		})
	}
}

func TestResolveModelBoundaryMissing(t *testing.T) {
	base := rig(t, "")
	// Deliberately omit model policy; a missing service cannot assert permission.
	r := &Resolver{Agents: base.Agents, Boundary: base.Boundary, DB: base.DB}
	res, text, err := r.Resolve(context.Background(), Input{ThreadID: "t1", Model: "oa:allowed"})
	if err != ErrNode || res != nil || text != "" {
		t.Fatalf("want Node fallback, got result=%+v text=%q err=%v", res, text, err)
	}
}
