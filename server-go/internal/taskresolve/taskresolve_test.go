package taskresolve

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/routetest"
	"github.com/yetone/alma/server-go/internal/settings"
	"github.com/yetone/alma/server-go/internal/workspaces"
)

const schema = `
CREATE TABLE app_settings (id TEXT PRIMARY KEY, settings_data TEXT NOT NULL, created_at TEXT, updated_at TEXT);
CREATE TABLE providers (id TEXT PRIMARY KEY, name TEXT NOT NULL, type TEXT NOT NULL, models TEXT NOT NULL DEFAULT '[]',
 available_models TEXT NOT NULL DEFAULT '[]', api_key TEXT NOT NULL DEFAULT '', base_url TEXT, api_version TEXT, is_response_api INTEGER,
 use_max_completion_tokens INTEGER, custom_headers TEXT, image_generation_mode TEXT, api_format TEXT, acp_command TEXT, acp_args TEXT,
 acp_mcp_server_ids TEXT, acp_auth_method_id TEXT, acp_api_provider_id TEXT, acp_model_mapping TEXT, acp_env TEXT, copilot_account_id TEXT, icon TEXT, key_routes TEXT,
 enabled INTEGER NOT NULL DEFAULT 1, created_at TEXT NOT NULL DEFAULT 'c', updated_at TEXT NOT NULL DEFAULT 'u');
CREATE TABLE workspaces (id TEXT PRIMARY KEY, path TEXT, name TEXT, icon TEXT, remote_host_id TEXT, is_temporary INTEGER NOT NULL DEFAULT 0,
 show_in_list INTEGER NOT NULL DEFAULT 1, is_session INTEGER NOT NULL DEFAULT 0, is_worktree INTEGER NOT NULL DEFAULT 0, parent_workspace_id TEXT,
 worktree_branch TEXT, auto_worktree INTEGER NOT NULL DEFAULT 0, auto_worktree_base_branch TEXT, pr_number INTEGER, pr_url TEXT, pr_state TEXT,
 pr_base_branch TEXT, pinned_references TEXT, project_card TEXT, project_config TEXT, archived_at TEXT, additional_paths TEXT, created_at TEXT NOT NULL DEFAULT 'c', updated_at TEXT NOT NULL DEFAULT 'u');
CREATE TABLE chat_threads (id TEXT PRIMARY KEY NOT NULL, title TEXT NOT NULL, workspace_id TEXT, artifact_workspace_id TEXT, created_at TEXT NOT NULL DEFAULT 'c', updated_at TEXT NOT NULL DEFAULT 'u');
INSERT INTO providers (id, name, type, enabled) VALUES ('oa', 'OpenAI', 'openai', 1), ('off', 'Off', 'openai', 0), ('cp', 'Copilot', 'copilot', 1),
 ('az', 'Azure', 'azure', 1), ('az2', 'Azure 2', 'azure', 1), ('cu', 'Custom', 'custom', 1), ('cuh', 'Custom H', 'custom', 1), ('odd', 'Odd', 'mystery', 1),
 ('agy', 'Antigravity', 'acp', 1), ('agyoff', 'Off agent', 'acp', 0);
UPDATE providers SET base_url = 'https://r.openai.azure.com' WHERE id = 'az2';
UPDATE providers SET base_url = 'http://127.0.0.1:1/v1', available_models = '[{"id":"m"},{"id":"x","extraBody":"{}"}]' WHERE id = 'cu';
UPDATE providers SET custom_headers = '{"A":"b"}' WHERE id = 'cuh';
INSERT INTO workspaces (id, path, name, project_config) VALUES
 ('w1', '/p/alma', 'Alma', '{"restricted":{"agents":["designer"," researcher "]}}'),
 ('w2', '/p/free', '', '{"restricted":{"tools":["Read"]}}'),
 ('w3', '/p/tmp', 'Tmp', '{"restricted":{"agents":["designer"]}}');
UPDATE workspaces SET is_temporary = 1 WHERE id = 'w3';
INSERT INTO chat_threads (id, title, workspace_id) VALUES ('t1', 'T1', 'w1'), ('t2', 'T2', 'w2'), ('t3', 'T3', 'w3'), ('t4', 'T4', NULL);
`

func rig(t *testing.T, agents string) *Resolver {
	t.Helper()
	db := routetest.DB(t, schema)
	if agents != "" {
		if _, err := db.Exec(`INSERT INTO app_settings (id, settings_data) VALUES ('default', ?)`, `{"agents":`+agents+`}`); err != nil {
			t.Fatal(err)
		}
	}
	get := func() *sql.DB { return db }
	return &Resolver{
		Agents:   (&settings.Service{DB: get}).ManagedAgents,
		Boundary: (&workspaces.Service{DB: get}).AgentBoundary,
		DB:       get,
	}
}

const customAgents = `{"profiles":[{"id":"developer","name":"Dev","model":"  oa:pinned  ","reasoningEffort":"high"},{"id":"ghost","name":"Ghost","enabled":false},{"id":"explorer","name":"Explorer","executionMode":"Explore"}]}`

// research is on, implement is chosen but off.
const roleAgents = `{"roleModels":{"research":{"model":"oa:m","enabled":true,"provider":"d"},"implement":{"model":"oa:m","enabled":false,"provider":"d"},"advise":{"model":"oa:m","enabled":true,"provider":"d"}}}`

func TestResolve(t *testing.T) {
	for _, tc := range []struct {
		name, agents string
		in           Input
		errText      string
		node         bool
		want         Result
		agent        *Agent
	}{
		{name: "subagents off", agents: `{"subagents":false}`, in: Input{SubagentType: "Explore"},
			errText: "Sub-agents are turned off in Settings → Agents. Do the work directly in this conversation."},
		{name: "plain type", in: Input{SubagentType: "Explore"}, want: Result{SubagentType: "Explore"}},
		{name: "unknown agent", in: Input{AgentID: "nope"}, errText: `Managed agent "nope" is unavailable or disabled.`},
		{name: "disabled profile", agents: customAgents, in: Input{AgentID: "ghost"}, errText: `Managed agent "ghost" is unavailable or disabled.`},
		{name: "agents off", agents: `{"enabled":false}`, in: Input{AgentID: "developer"}, errText: `Managed agent "developer" is unavailable or disabled.`},
		{name: "agent with a role on", agents: roleAgents, in: Input{AgentID: "Researcher"}, node: true},
		{name: "advisor", agents: roleAgents, in: Input{AgentID: "independent-advisor"}, node: true},
		{name: "advisor without its role", in: Input{AgentID: "independent-advisor"}, errText: `Managed agent "independent-advisor" is unavailable or disabled.`},
		{name: "agent with its role off", agents: roleAgents, in: Input{AgentID: "developer"}, want: Result{SubagentType: "coder"},
			agent: &Agent{ID: "developer", Name: "Developer", ExecutionMode: "coder"}},
		{name: "type beside roles", agents: roleAgents, in: Input{SubagentType: "Explore"}, want: Result{SubagentType: "Explore"}},
		{name: "non-ASCII id", in: Input{AgentID: "Désigner"}, node: true},
		{name: "built-in type as agent_id", in: Input{AgentID: "alma-guide"}, want: Result{SubagentType: "alma-guide"}},
		{name: "built-in type as agent_id keeps type", in: Input{AgentID: "Explore", SubagentType: "Plan"}, want: Result{SubagentType: "Plan"}},
		{name: "built-in type with agents off", agents: `{"enabled":false}`, in: Input{AgentID: "alma-guide"}, want: Result{SubagentType: "alma-guide"}},
		{name: "profile named like a type wins", agents: `{"profiles":[{"id":"coder","name":"My Coder","executionMode":"Plan"}]}`, in: Input{AgentID: "coder"},
			want: Result{SubagentType: "Plan"}, agent: &Agent{ID: "coder", Name: "My Coder", ExecutionMode: "Plan"}},
		{name: "default agent", in: Input{AgentID: "Developer", SubagentType: "Plan"}, want: Result{SubagentType: "coder"},
			agent: &Agent{ID: "developer", Name: "Developer", ExecutionMode: "coder"}},
		{name: "mode wins over type", agents: customAgents, in: Input{AgentID: "explorer", SubagentType: "Plan"}, want: Result{SubagentType: "Explore"},
			agent: &Agent{ID: "explorer", Name: "Explorer", ExecutionMode: "Explore"}},
		{name: "boundary", in: Input{AgentID: "developer", ThreadID: "t1"},
			errText: `Project "Alma" only allows delegation to: designer, researcher. "developer" is outside the project boundary — ask the user to adjust the project settings if it is needed.`},
		{name: "boundary allows", in: Input{AgentID: "designer", ThreadID: "t1"}, want: Result{SubagentType: "general-purpose"},
			agent: &Agent{ID: "designer", Name: "Designer", ExecutionMode: "general-purpose"}},
		{name: "no agent list", in: Input{AgentID: "developer", ThreadID: "t2"}, want: Result{SubagentType: "coder"},
			agent: &Agent{ID: "developer", Name: "Developer", ExecutionMode: "coder"}},
		{name: "temporary workspace", in: Input{AgentID: "developer", ThreadID: "t3"}, want: Result{SubagentType: "coder"},
			agent: &Agent{ID: "developer", Name: "Developer", ExecutionMode: "coder"}},
		{name: "no workspace", in: Input{AgentID: "developer", ThreadID: "t4"}, want: Result{SubagentType: "coder"},
			agent: &Agent{ID: "developer", Name: "Developer", ExecutionMode: "coder"}},
		{name: "unknown thread", in: Input{AgentID: "developer", ThreadID: "zz"}, want: Result{SubagentType: "coder"},
			agent: &Agent{ID: "developer", Name: "Developer", ExecutionMode: "coder"}},
		{name: "pin ignores request", agents: customAgents, in: Input{AgentID: "developer", Model: "missing:model"},
			want: Result{SubagentType: "coder", Model: "oa:pinned"}, agent: &Agent{ID: "developer", Name: "Dev", ExecutionMode: "coder", ReasoningEffort: "high"}},
		{name: "pin unchecked", agents: customAgents, in: Input{AgentID: "developer"},
			want: Result{SubagentType: "coder", Model: "oa:pinned"}, agent: &Agent{ID: "developer", Name: "Dev", ExecutionMode: "coder", ReasoningEffort: "high"}},
		{name: "model ok", in: Input{SubagentType: "Explore", Model: "  oa:gpt-x "}, want: Result{SubagentType: "Explore", Model: "oa:gpt-x", FromCaller: true}},
		{name: "blank model", in: Input{SubagentType: "Explore", Model: "   "}, want: Result{SubagentType: "Explore"}},
		{name: "no provider", in: Input{Model: " nope:m"}, want: Result{}},
		{name: "no colon", in: Input{Model: "gpt-4o"}, want: Result{}},
		{name: "empty model id", in: Input{Model: "oa:"}, want: Result{}},
		{name: "disabled provider", in: Input{Model: "off:m"}, want: Result{}},
		{name: "short plugin id", in: Input{Model: "plugin:a:b"}, want: Result{}},
		{name: "plugin", in: Input{Model: "plugin:a:b:m"}, node: true},
		{name: "copilot", in: Input{Model: "cp:m"}, node: true},
		{name: "unknown type", in: Input{Model: "odd:m"}, node: true},
		// An ACP provider's agent takes the whole task (Discord: watsonldac).
		{name: "acp agent", in: Input{Model: "agy:gemini-helium"}, want: Result{Model: "agy:gemini-helium", FromCaller: true}},
		{name: "acp agent switched off", in: Input{Model: "agyoff:gemini-helium"}, want: Result{}},
		{name: "azure without base", in: Input{Model: "az:m"}, want: Result{}},
		{name: "azure", in: Input{Model: "az2:m"}, want: Result{Model: "az2:m", FromCaller: true}},
		{name: "custom", in: Input{Model: "cu:m"}, want: Result{Model: "cu:m", FromCaller: true}},
		{name: "custom model body", in: Input{Model: "cu:x"}, node: true},
		{name: "custom headers", in: Input{Model: "cuh:m"}, node: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, errText, err := rig(t, tc.agents).Resolve(context.Background(), tc.in)
			if tc.node {
				if err != ErrNode {
					t.Fatalf("want ErrNode, got %v %q %+v", err, errText, res)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if errText != tc.errText {
				t.Fatalf("error\n got %q\nwant %q", errText, tc.errText)
			}
			if tc.errText != "" {
				return
			}
			got := *res
			got.Agent = nil
			if got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
			if (res.Agent == nil) != (tc.agent == nil) || (res.Agent != nil && *res.Agent != *tc.agent) {
				t.Errorf("agent %+v, want %+v", res.Agent, tc.agent)
			}
		})
	}
}

func TestServeHTTP(t *testing.T) {
	r := rig(t, customAgents)
	for _, tc := range []struct{ body, want string }{
		{`{"agentId":"developer","model":"x"}`, `{"result":{"subagentType":"coder","model":"oa:pinned","fromCaller":false,"managedAgent":{"id":"developer","name":"Dev","executionMode":"coder","reasoningEffort":"high"}}}`},
		{`{"subagentType":"Explore"}`, `{"result":{"subagentType":"Explore","model":null,"fromCaller":false,"managedAgent":null}}`},
		{`{"agentId":"nope\"q"}`, `{"error":"Managed agent \"nope\"q\" is unavailable or disabled."}`},
		{`{"agentId":"\ud800x"}`, `{"fallback":"taskresolve: node"}`},
		{`{"model":7}`, `{"fallback":"taskresolve: node"}`},
	} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("POST", Path, strings.NewReader(tc.body)))
		if got := strings.TrimSpace(w.Body.String()); got != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.body, got, tc.want)
		}
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("POST", Path, strings.NewReader(`[]`)))
	if w.Code != 400 {
		t.Errorf("array body: %d", w.Code)
	}
}

// TestTaskModelFixtures checks taskModel against Node's resolveTaskModel
// (settings/testdata/taskagent_fixtures.json).
func TestTaskModelFixtures(t *testing.T) {
	raw, err := os.ReadFile("../settings/testdata/taskagent_fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var fx struct {
		Models []struct {
			Requested, Pinned, Model *string
			FromCaller               bool
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatal(err)
	}
	if len(fx.Models) < 8 {
		t.Fatalf("only %d fixtures", len(fx.Models))
	}
	s := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	for _, c := range fx.Models {
		m, fc := taskModel(s(c.Requested), s(c.Pinned))
		if m != s(c.Model) || fc != c.FromCaller {
			t.Errorf("%q %q: got %q %v, want %q %v", s(c.Requested), s(c.Pinned), m, fc, s(c.Model), c.FromCaller)
		}
	}
}

func TestChildEnv(t *testing.T) {
	env := ChildEnv([]string{"A=1", Env + "=old"}, "http://x")
	if strings.Join(env, " ") != "A=1 "+Env+"=http://x" {
		t.Errorf("env %v", env)
	}
	t.Setenv("ALMA_NODE_TASK_RESOLVE", "1")
	if env := ChildEnv([]string{Env + "=old"}, "http://x"); len(env) != 0 {
		t.Errorf("kill switch: %v", env)
	}
}

func TestResolveFileSubagentAndCaseInsensitiveBuiltin(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if err := os.MkdirAll(filepath.Join(home, ".claude", "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".claude", "agents", "auditor.md"),
		[]byte("---\nname: sec-auditor\ndescription: Audits auth\n---\nAudit tokens.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := rig(t, customAgents)

	res, errText, err := r.Resolve(context.Background(), Input{AgentID: "explore"})
	if err != nil || errText != "" || res.SubagentType != "Explore" || res.Agent != nil {
		t.Fatalf("case-insensitive builtin: res=%+v errText=%q err=%v", res, errText, err)
	}

	res, errText, err = r.Resolve(context.Background(), Input{AgentID: "sec-auditor"})
	if err != nil || errText != "" || res.SubagentType != "general-purpose" || res.Agent == nil || res.Agent.ID != "sec-auditor" {
		t.Fatalf("file subagent: res=%+v errText=%q err=%v", res, errText, err)
	}
}
