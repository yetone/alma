package turns

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/store"
	"github.com/yetone/alma/server-go/internal/subagentprompt"
)

func TestStatelessResponsesOptions(t *testing.T) {
	yes := true
	const openaiStateless = `{"openai":{"include":["reasoning.encrypted_content"],"reasoningSummary":"auto","store":false}}`
	cases := []struct {
		name  string
		p     *nodebridge.TurnProvider
		model string
		avail string
		want  string
	}{
		{"openai", &nodebridge.TurnProvider{Type: "openai"}, "gpt-4o", "", openaiStateless},
		{"copilot non-gpt5", &nodebridge.TurnProvider{Type: "copilot"}, "claude-x", "", `{"copilot":{"store":false}}`},
		{"copilot gpt5", &nodebridge.TurnProvider{Type: "copilot"}, "gpt-5", "", `{"copilot":{"include":["reasoning.encrypted_content"],"reasoningSummary":"auto","store":false}}`},
		{"copilot gpt5.1", &nodebridge.TurnProvider{Type: "copilot"}, "gpt-5.1", "", `{"copilot":{"include":["reasoning.encrypted_content"],"reasoningSummary":"auto","store":false,"textVerbosity":"low"}}`},
		{"copilot gpt5-mini", &nodebridge.TurnProvider{Type: "copilot"}, "gpt-5-mini", "", `{"copilot":{"include":["reasoning.encrypted_content"],"reasoningSummary":"auto","store":false}}`},
		{"custom responses apiFormat", &nodebridge.TurnProvider{Type: "custom", APIFormat: "openai-responses"}, "gpt-5.4", "", openaiStateless},
		{"custom legacy isResponseAPI", &nodebridge.TurnProvider{Type: "custom", IsResponseAPI: &yes}, "o3", "", openaiStateless},
		{"custom gateway model raised to responses", &nodebridge.TurnProvider{Type: "custom", APIFormat: "openai-chat"}, "openai/gpt-5.4", `[{"id":"openai/gpt-5.4","apiFormat":"openai-responses"},{"id":"deepseek/v3","apiFormat":"openai-chat"}]`, openaiStateless},
		{"custom gateway chat model", &nodebridge.TurnProvider{Type: "custom", APIFormat: "openai-chat"}, "deepseek/v3", `[{"id":"openai/gpt-5.4","apiFormat":"openai-responses"},{"id":"deepseek/v3","apiFormat":"openai-chat"}]`, `null`},
		{"custom chat default", &nodebridge.TurnProvider{Type: "custom"}, "gpt-5", "", `null`},
		{"custom anthropic", &nodebridge.TurnProvider{Type: "custom", APIFormat: "anthropic"}, "claude-sonnet-4-6", "", `null`},
		{"anthropic", &nodebridge.TurnProvider{Type: "anthropic"}, "claude", "", `null`},
	}
	for _, c := range cases {
		b, _ := json.Marshal(statelessResponsesOptions(c.p, c.model, c.avail))
		if string(b) != c.want {
			t.Errorf("%s (%s): %s, want %s", c.name, c.model, b, c.want)
		}
	}
}

func TestGoTaskTemplateCustomResponsesProviderOptions(t *testing.T) {
	env := &TaskTemplateEnv{MaxSteps: 10}
	const want = `{"openai":{"include":["reasoning.encrypted_content"],"reasoningSummary":"auto","store":false}}`

	// Direct custom openai-responses provider.
	tr := templateTurn(env)
	tr.p.Provider = &nodebridge.TurnProvider{ID: "p-custom", Name: "Custom", Type: "custom", APIFormat: "openai-responses"}
	tpl, why := tr.goTaskTemplate(context.Background())
	if why != "" {
		t.Fatalf("custom openai-responses not built: %s", why)
	}
	got, _ := json.Marshal(tpl["base"].(map[string]any)["providerOptions"])
	if string(got) != want {
		t.Fatalf("custom openai-responses providerOptions = %s, want %s", got, want)
	}

	// Custom openai-chat gateway (Magpie) with per-model openai-responses in DB.
	db, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`create table "providers" ("id" text primary key, "available_models" text)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`insert into "providers" ("id","available_models") values (?,?)`, "p-gw", `[{"id":"m1","apiFormat":"openai-responses"}]`); err != nil {
		t.Fatal(err)
	}
	trGW := templateTurn(env)
	trGW.p.ProviderID = "p-gw"
	trGW.p.Provider = &nodebridge.TurnProvider{ID: "p-gw", Name: "Magpie", Type: "custom", APIFormat: "openai-chat"}
	trGW.r.DB = func() *sqlDB { return db }
	tplGW, why := trGW.goTaskTemplate(context.Background())
	if why != "" {
		t.Fatalf("gateway model not built: %s", why)
	}
	gotGW, _ := json.Marshal(tplGW["base"].(map[string]any)["providerOptions"])
	if string(gotGW) != want {
		t.Fatalf("gateway model providerOptions = %s, want %s", gotGW, want)
	}
}

func templateTurn(env *TaskTemplateEnv) *turn {
	vis := true
	cw := 200000.0
	p := &nodebridge.TurnPrepareResponse{
		ThreadID: "th1", ProviderID: "p1", ModelID: "m1",
		Provider:            &nodebridge.TurnProvider{ID: "p1", Name: "P", Type: "openai"},
		AutoCompactSettings: json.RawMessage(`{"enabled":true,"threshold":80,"keepRecentMessages":4}`),
		ContextWindow:       &cw,
		TurnVisionInput:     &vis,
		OverflowDir:         "/tmp/of",
		NativeTools: &nodebridge.TurnNativeTools{
			Root: "/w",
			Skills: &nodebridge.TurnNativeSkills{
				List: []nodebridge.TurnNativeSkill{
					{ID: "a", Name: "alpha", Enabled: true},
					{ID: "h", Name: "herdr", Enabled: true},
					{ID: "z", Name: "zed", Enabled: false},
				},
				Allow: &[]string{"a"},
			},
		},
	}
	r := &Runner{}
	if env != nil {
		r.TaskTemplateEnv = func(context.Context) (*TaskTemplateEnv, error) { return env, nil }
	}
	tr := &turn{r: r, p: p}
	tr.builtModelID, tr.builtModelProvider = "m1", "openai.responses"
	return tr
}

// herdr is offered to the chat but not to a Task subagent: it was handed its
// task already (skillsManager.subagentSplit; Discord: Okamitimo233).
func TestGoTaskTemplateLeavesHandoffSkillsOut(t *testing.T) {
	env := &TaskTemplateEnv{MaxSteps: 1, Offered: func(string) (bool, bool) { return true, true }}
	tpl, why := templateTurn(env).goTaskTemplate(context.Background())
	if why != "" {
		t.Fatalf("not built: %s", why)
	}
	sk := tpl["skills"].(map[string]any)
	if !reflect.DeepEqual(sk["enabled"], []string{"a"}) || !reflect.DeepEqual(sk["unoffered"], []string{"h"}) {
		t.Errorf("skills %v", sk)
	}
}

func TestGoTaskTemplate(t *testing.T) {
	env := &TaskTemplateEnv{PTC: false, MaxSteps: 42, Offered: func(name string) (bool, bool) {
		if name == "herdr" {
			return false, true
		}
		return true, false
	}}
	tpl, why := templateTurn(env).goTaskTemplate(context.Background())
	if why != "" {
		t.Fatalf("not built: %s", why)
	}
	if tpl["maxSteps"] != 42 {
		t.Errorf("maxSteps %v", tpl["maxSteps"])
	}
	if _, ok := tpl["runScript"]; ok {
		t.Errorf("runScript with PTC off")
	}
	sk := tpl["skills"].(map[string]any)
	if !reflect.DeepEqual(sk["enabled"], []string{"a"}) || !reflect.DeepEqual(sk["unoffered"], []string{"h"}) {
		t.Errorf("skills %v", sk)
	}
	gf := tpl["goFinish"].(map[string]any)
	if gf["model"] != "m1" || gf["providerId"] != "openai.responses" || gf["usageModel"] != "p1:m1" {
		t.Errorf("goFinish %v", gf)
	}
	c := tpl["compact"].(map[string]any)
	if c["contextWindow"] != 200000.0 || c["threshold"] != 80.0 || c["keepRecent"] != 4.0 {
		t.Errorf("compact %v", c)
	}
	base := tpl["base"].(map[string]any)
	sub := base["nativeTools"].(*nodebridge.TurnNativeTools)
	if sub.Skills == nil || sub.Skills.Allow != nil || sub.Root != "/w" {
		t.Errorf("sub native config %+v", sub)
	}
	if base["providerOptions"] == nil || base["visionInput"] != true || base["overflowDir"] != "/tmp/of" {
		t.Errorf("base %v", base)
	}
	tools := tpl["tools"].(map[string]any)
	tokens := tpl["tokens"].(map[string]any)
	for _, typ := range subagentprompt.ToolSetTypes() {
		if _, ok := tokens[typ]; !ok {
			t.Errorf("no tokens for %s", typ)
		}
	}
	if r, ok := tools["Read"].(map[string]any); ok {
		n, _ := r["native"].(map[string]any)
		if n["kind"] != "Read" {
			t.Errorf("Read native %v", r)
		}
	}
	if b, ok := tools["Bash"].(map[string]any); ok {
		if _, native := b["native"]; native {
			t.Errorf("Bash native without a bash config: %v", b)
		}
	}

	// PTC on: run_script and higher token counts.
	env.PTC = true
	tpl2, why := templateTurn(env).goTaskTemplate(context.Background())
	if why != "" {
		t.Fatalf("not built (PTC): %s", why)
	}
	rs, _ := tpl2["runScript"].(map[string]any)
	if rs["name"] != "run_script" || rs["type"] != "function" || rs["description"] != nil {
		t.Errorf("runScript %v", rs)
	}
	for typ, n := range tpl2["tokens"].(map[string]any) {
		if before, _ := tokens[typ].(float64); before > 1 && n.(float64) <= before {
			t.Errorf("%s: tokens %v with run_script, %v without", typ, n, before)
		}
	}
}

func TestGoTaskTemplateSkips(t *testing.T) {
	env := &TaskTemplateEnv{MaxSteps: 100}
	for name, mod := range map[string]func(*turn){
		"no env":       func(tr *turn) { tr.r.TaskTemplateEnv = nil },
		"remote":       func(tr *turn) { tr.p.NativeTools.Remote = &nodebridge.TurnNativeRemote{} },
		"aihubmix":     func(tr *turn) { tr.p.Provider.Type = "aihubmix" },
		"no model":     func(tr *turn) { tr.builtModelID = "" },
		"other model":  func(tr *turn) { tr.builtModelID = "m2" },
		"no window":    func(tr *turn) { tr.p.ContextWindow = nil },
		"no skills":    func(tr *turn) { tr.p.NativeTools.Skills = nil },
		"no workspace": func(tr *turn) { tr.p.NativeTools.Root = "" },
	} {
		tr := templateTurn(env)
		mod(tr)
		if _, why := tr.goTaskTemplate(context.Background()); why == "" {
			t.Errorf("%s: built", name)
		}
	}
	// Compaction off: a different model is fine (no compact block).
	tr := templateTurn(env)
	tr.p.AutoCompactSettings = json.RawMessage(`{"enabled":false}`)
	tr.builtModelID = "m2"
	tpl, why := tr.goTaskTemplate(context.Background())
	if why != "" {
		t.Fatalf("compaction off: %s", why)
	}
	if _, ok := tpl["compact"]; ok {
		t.Errorf("compact with compaction off")
	}
}

func TestTemplateCompare(t *testing.T) {
	var node, goV any
	json.Unmarshal([]byte(`{"base":{"provider":{"id":"p","baseURL":"","x":null},"h":{}},"tools":{"Read":{"builtin":"Read"}},"n":1}`), &node)
	json.Unmarshal([]byte(`{"base":{"provider":{"id":"p"},"h":{}},"tools":{"Read":{"builtin":"Read"}},"n":1}`), &goV)
	if d := templateDiff(templateCanonical(node, ""), templateCanonical(goV, ""), ""); d != "" {
		t.Errorf("differs: %s", d)
	}
	json.Unmarshal([]byte(`{"base":{"provider":{"id":"p"},"h":{}},"tools":{"Read":{"builtin":"Read2"}},"n":1}`), &goV)
	d := templateDiff(templateCanonical(node, ""), templateCanonical(goV, ""), "")
	if !strings.HasPrefix(d, ".tools.Read.builtin:") {
		t.Errorf("diff %q", d)
	}
}
