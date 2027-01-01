package herdr

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

func TestZCodeCatalogModels(t *testing.T) {
	providerCfg := []byte(`{
		"schemaVersion": 1,
		"config": {
			"providerConfigRules": {
				"providerRules": [
					{
						"providerId": "magpie",
						"providerName": "Magpie Gateway",
						"enabled": true,
						"config": {
							"access": {"type": "api-key", "apiKey": "secret-should-not-leak"},
							"personalModelIds": ["auto/deepseek-v4.1-flash-1214", "bailian/qwen4-max", "DeepSeek"]
						}
					},
					{
						"providerId": "off",
						"providerName": "Disabled",
						"enabled": false,
						"config": {
							"personalModelIds": ["nope/model"]
						}
					}
				]
			},
			"modelConfigRules": {
				"providerModelRules": [
					{
						"providerId": "magpie",
						"modelId": "bailian/qwen4-max",
						"config": {"optionSpecs": {"reasoningLevel": {"values": ["xhigh", "low", "disabled", "high"]}}}
					}
				],
				"manualProviderModelRules": [
					{
						"providerId": "magpie",
						"modelId": "DeepSeek",
						"config": {"optionSpecs": {"reasoningLevel": {"values": ["max", "low", "high"]}}}
					}
				]
			}
		}
	}`)
	legacyCfg := []byte(`{
		"model": "magpie/bailian/qwen4-max",
		"provider": {
			"magpie": {
				"enabled": true,
				"name": "magpie",
				"options": {"apiKey": "legacy-secret"},
				"models": {
					"auto/deepseek-v4.1-flash-1214": {
						"name": "DeepSeek V4.1 Flash",
						"reasoning": {"enabled": true, "levels": ["high", "low", "max"], "defaultLevel": "high"}
					},
					"bailian/qwen4-max": {
						"name": "Qwen4 Max",
						"reasoning": {"enabled": true, "levels": ["low", "high"], "defaultLevel": "high"}
					},
					"group/deepseek-all": {
						"name": "Old Stale Model",
						"reasoning": {"enabled": true, "levels": ["low", "high"], "defaultLevel": "high"}
					}
				}
			}
		}
	}`)

	got := ZCodeCatalogModels(providerCfg, legacyCfg)
	want := []AgentModel{
		{
			ID:            "magpie/auto/deepseek-v4.1-flash-1214",
			Label:         "DeepSeek V4.1 Flash",
			Group:         "Magpie Gateway",
			Efforts:       []string{"low", "high", "max"},
			HasEfforts:    true,
			DefaultEffort: "high",
		},
		{
			ID:            "magpie/bailian/qwen4-max",
			Label:         "Qwen4 Max",
			Group:         "Magpie Gateway",
			Efforts:       []string{"disabled", "low", "high", "xhigh"},
			HasEfforts:    true,
			DefaultEffort: "high",
		},
		{
			ID:         "magpie/DeepSeek",
			Label:      "DeepSeek",
			Group:      "Magpie Gateway",
			Efforts:    []string{"low", "high", "max"},
			HasEfforts: true,
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ZCodeCatalogModels =\n%#v\nwant\n%#v", got, want)
	}

	// Fallback when only legacy config.json exists.
	fallback := ZCodeCatalogModels(nil, legacyCfg)
	if len(fallback) != 3 || fallback[2].ID != "magpie/group/deepseek-all" {
		t.Fatalf("fallback ZCodeCatalogModels = %#v", fallback)
	}

	// Route test: serves models without a CLI launch flag spec and without secrets.
	home := t.TempDir()
	v2 := filepath.Join(home, ".zcode", "v2")
	if err := os.MkdirAll(v2, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v2, "provider_config.json"), providerCfg, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v2, "config.json"), legacyCfg, 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Service{DataDir: t.TempDir()}
	none := ""
	s.models.roots = func(cwd string) AgentConfigRoots {
		return AgentConfigRoots{Env: map[string]string{}, Home: home, Cwd: cwd, Managed: &none}
	}
	w := httptest.NewRecorder()
	if err := s.agentModelsRoute(w, httptest.NewRequest("GET", "/api/herdr/models?agent=zcode", nil), nil, false); err != nil {
		t.Fatal(err)
	}
	body := w.Body.String()
	for _, wantSub := range []string{
		`"id":"magpie/bailian/qwen4-max"`,
		`"label":"Qwen4 Max"`,
		`"current":{"model":"magpie/bailian/qwen4-max","effort":"high"}`,
		`"launch":{"model":["--model","{model}"],"effort":["--effort","{effort}"]}`,
	} {
		if !strings.Contains(body, wantSub) {
			t.Fatalf("response missing %s: %s", wantSub, body)
		}
	}
	for _, forbid := range []string{`secret-should-not-leak`, `legacy-secret`, `group/deepseek-all`, `nope/model`} {
		if strings.Contains(body, forbid) {
			t.Fatalf("response must not contain %s: %s", forbid, body)
		}
	}
}

func TestZCodeCallRouterStartAndApply(t *testing.T) {
	var mu sync.Mutex
	var events []string
	var startArgs []any
	reads := 0
	r := &CallRouter{
		Dirs:      NewWorkspaceDirs(filepath.Join(t.TempDir(), "dirs.json")),
		Sleep:     func(int) {},
		ZCodeWait: 2 * time.Second,
		Old: func(method string, params any, _ time.Duration) (any, error) {
			o := objOf(params)
			mu.Lock()
			defer mu.Unlock()
			switch method {
			case "agent.start":
				startArgs, _ = o.Val("args").([]any)
				events = append(events, "start")
				return obj("ok", true), nil
			case "pane.read":
				reads++
				if reads == 1 {
					return obj("read", obj("text", "Starting ZCode... Ctrl+C to exit")), nil
				}
				return obj("read", obj("text", "╭─ Build ──────────────────╮\n│ Type a prompt            │\n╰──────────────────────────╯")), nil
			case "pane.send_text":
				events = append(events, "text:"+strOf(o.Val("text")))
				return obj("ok", true), nil
			case "pane.send_keys":
				events = append(events, "key:enter")
				return obj("ok", true), nil
			case "agent.prompt":
				events = append(events, "prompt:"+strOf(o.Val("text")))
				return obj("ok", true), nil
			}
			return obj("ok", true), nil
		},
	}

	_, err := r.CallDirect("agent.start", obj(
		"pane_id", "p1",
		"name", "zcode-1",
		"kind", "zcode",
		"args", strs([]string{"--mode", "yolo", "--model", "magpie/auto/deepseek-v4.1-flash-1214", "--effort", "high"}),
	), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	wantStart := []any{"--mode", "yolo"}
	if !reflect.DeepEqual(startArgs, wantStart) {
		t.Fatalf("agent.start args = %#v, want %#v", startArgs, wantStart)
	}

	if _, err := r.CallDirect("agent.prompt", obj("target", "zcode-1", "text", "hello"), time.Second); err != nil {
		t.Fatal(err)
	}
	wantEvents := []string{
		"start",
		"text:/model magpie/auto/deepseek-v4.1-flash-1214",
		"key:enter",
		"text:/effort high",
		"key:enter",
		"prompt:hello",
	}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(events, wantEvents) {
		t.Fatalf("events = %#v, want %#v", events, wantEvents)
	}
}

func TestZCodeResumeAndRestartFlags(t *testing.T) {
	p := obj(
		"kind", "zcode",
		"args", strs([]string{"--resume", "sess_abc", "--model", "magpie/DeepSeek", "--effort", "max", "--mode", "yolo"}),
	)
	got, model, effort, changed := zcodeStart(p)
	if !changed || model != "" || effort != "" {
		t.Fatalf("resume zcodeStart = (%v, %q, %q, %v)", got, model, effort, changed)
	}
	if want := []string{"--resume", "sess_abc", "--mode", "yolo"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("resume stripped args = %v, want %v", got, want)
	}

	if !isResumable("zcode") || !canRestart("zcode") {
		t.Fatal("zcode must be resumable and restartable")
	}
	kept := keptFlags("zcode", []string{"node", "D:\\zcode\\zcode.cjs", "--mode", "yolo", "--model", "x", "--prompt", "hi"})
	if want := []string{"--mode", "yolo"}; !reflect.DeepEqual(kept, want) {
		t.Fatalf("keptFlags(zcode) = %v, want %v", kept, want)
	}
	resumed := resumeArgs("zcode", kept, "sess_abc")
	if want := []string{"--mode", "yolo", "--resume", "sess_abc"}; !reflect.DeepEqual(resumed, want) {
		t.Fatalf("resumeArgs(zcode) = %v, want %v", resumed, want)
	}
	// Ensure jsonx import stays used even if refactored later.
	_ = jsonx.NewObject
}

func TestZCodeTitlesAndSessionFallback(t *testing.T) {
	if !agentOnlyTitle.MatchString("zcode-cli") || !unnamedTitle.MatchString("zcode-cli") {
		t.Fatal("zcode-cli must be treated as a generic agent title")
	}
	// When no turn_title exists yet, SessionTitle fills terminal_title_stripped.
	var gotSessionForTitle any
	x := &PaneExtras{
		Asleep:       NewHerdrSleep(filepath.Join(t.TempDir(), "sleep.json"), nil),
		ZCodeResolve: func(id string, agent any, cwd string) string { return "sess_abc" },
		SessionTitle: func(id string, p *jsonx.Object, session any) string {
			gotSessionForTitle = session
			return "项目中 MQTT 的使用位置"
		},
		TurnTitle: func(id string, session any) string { return "" },
	}
	pane := obj("pane_id", "p1", "agent", "zcode", "cwd", `D:\proj`, "terminal_title_stripped", "zcode-cli")
	out := x.Extras("p1", pane)
	if gotSessionForTitle != "sess_abc" {
		t.Fatalf("SessionTitle got session %v, want sess_abc", gotSessionForTitle)
	}
	if out.Val("terminal_title_stripped") != "项目中 MQTT 的使用位置" {
		t.Fatalf("expected session title fallback, got %v", out.Val("terminal_title_stripped"))
	}

	// Once a turn_title exists, keep it preferred over session.title (matches pi).
	x.TurnTitle = func(id string, session any) string { return "最新发送的指令" }
	out2 := x.Extras("p1", pane)
	if out2.Val("turn_title") != "最新发送的指令" || out2.Has("terminal_title_stripped") {
		t.Fatalf("expected turn_title without session.title override, got %s", jsonx.MarshalString(out2))
	}
}
