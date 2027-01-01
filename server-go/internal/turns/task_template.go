package turns

// G32b (PLAN.md "G32"): the Task setup template (go-task-run.ts
// goTaskSetupTemplate) built in Go from the turn's prepare, checked against
// the one Node's prepare sent (nativeTools.task.setup) at a bridged turn's
// first Task call. A Node-less turn has no Node to send it; G32e runs its
// Tasks on this build.
//
// Go builds every field but `preferred` and `coder`, which the compare
// leaves out of Node's too. It builds none (and says why) where Node reads
// something Go does not: a workspace that is not local, an aihubmix or
// opencode-go model (their model catalogs are Node's lookups), an ACP turn.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"runtime"
	"sort"
	"strings"

	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/providers"
	"github.com/yetone/alma/server-go/internal/subagentprompt"
	"github.com/yetone/alma/server-go/internal/turnprep"
	"github.com/yetone/alma/server-go/internal/turntools"
)

// TaskTemplateEnv is what the template reads from the server's state.
type TaskTemplateEnv struct {
	// PTC is isPtcEnabled() (advanced.programmaticToolCalling !== false).
	PTC bool
	// MaxSteps is getManagedAgentsSettings().subagentMaxSteps.
	MaxSteps int
	// Offered is skillsManager's offer gate for a skill named name: gated
	// false for a skill with no gate (always offered).
	Offered func(name string) (offered, gated bool)
	// FastPin is getManagedAgentsSettings().subagentFastMode ("inherit", "on"
	// or "off"); ProfileFast is the profiles' own fastMode pins by id.
	FastPin     string
	ProfileFast map[string]string
}

// serviceTierHeaderKey is the hint the LLM fetch turns into service_tier.
const serviceTierHeaderKey = "x-alma-service-tier"

// subagentTier is agentExecutor.ts resolveSubagentServiceTierHeader for a run
// on the turn's own model: the agent profile's pin, then the Settings →
// Agents pin, otherwise the chat's choice as it stands now. "" for a model
// without the priority tier and for no choice.
func (t *turn) subagentTier(env *TaskTemplateEnv, profileID string) string {
	var fast any
	pin := env.ProfileFast[profileID]
	if pin == "" {
		pin = env.FastPin
	}
	switch pin {
	case "on":
		fast = true
	case "off":
		fast = false
	default:
		if v, set := t.threadFastNow(); set {
			fast = v
		}
	}
	tier, _ := turnprep.ServiceTierHeader(t.p.ModelServiceTiers, fast).Val(serviceTierHeaderKey).(string)
	return tier
}

// statelessResponsesOptions is ai-model.ts getStatelessResponsesProviderOptions
// for a database provider (a plugin's and opencode-go's are not built here).
func statelessResponsesOptions(p *nodebridge.TurnProvider, modelID, availableModels string) map[string]any {
	if p == nil {
		return nil
	}
	switch {
	case p.Type == "openai":
		return map[string]any{"openai": map[string]any{"store": false, "include": []any{"reasoning.encrypted_content"}, "reasoningSummary": "auto"}}
	case p.Type == "custom" && providers.CustomAPIFormat(p.APIFormat, p.IsResponseAPI != nil && *p.IsResponseAPI, availableModels, modelID) == "openai-responses":
		return map[string]any{"openai": map[string]any{"store": false, "include": []any{"reasoning.encrypted_content"}, "reasoningSummary": "auto"}}
	case p.Type == "deepseek" && supportsDeepSeekResponsesAPI(modelID):
		return map[string]any{"openai": map[string]any{"store": false}}
	case p.Type == "copilot":
		c := map[string]any{"store": false}
		if strings.HasPrefix(modelID, "gpt-5") {
			c["include"] = []any{"reasoning.encrypted_content"}
			c["reasoningSummary"] = "auto"
			if len(modelID) > 6 && modelID[5] == '.' && modelID[6] >= '0' && modelID[6] <= '9' {
				c["textVerbosity"] = "low"
			}
		}
		return map[string]any{"copilot": c}
	}
	return nil
}

// subagentNativeAllowed is useGoSubagentNativeTools' allowed(kind).
func subagentNativeAllowed(kind string, cfg *nodebridge.TurnNativeTools, hashline bool, goos string) bool {
	if !turnprep.NativeKindOnPlatform(kind, goos) {
		return false
	}
	switch kind {
	case "Skill":
		return cfg.Skills != nil
	case "WebFetch", "WebSearch":
		return cfg.Web != nil
	case "Bash", "BashOutput", "KillShell":
		return cfg.Root != "" && cfg.Bash != nil
	case "Read", "Write", "Edit", "Grep", "Glob":
		return cfg.Root != "" && (kind != "Read" || !hashline)
	}
	return false
}

// templateHashline is isHashlineEnabled() as the turn shows it: the catalog
// key its Edit carries, else the hashline block prepare sent.
func templateHashline(p *nodebridge.TurnPrepareResponse) bool {
	for _, t := range p.Tools {
		if t.Name == "Edit" && t.Builtin != "" {
			return t.Builtin == turntools.HashlineEditKey
		}
	}
	return p.NativeTools != nil && p.NativeTools.Hashline != nil
}

// goTaskTemplate builds the template; why != "" when it is not built.
func (t *turn) goTaskTemplate(ctx context.Context) (map[string]any, string) {
	p := t.p
	nt := p.NativeTools
	switch {
	case t.r.TaskTemplateEnv == nil:
		return nil, "no server state"
	case nt == nil || nt.Root == "" || nt.Remote != nil:
		return nil, "no local workspace"
	case nt.Skills == nil:
		return nil, "no skills config"
	case p.Provider == nil || p.ProviderID == "" || p.ModelID == "":
		return nil, "no provider"
	case p.Provider.Type == "aihubmix" || p.Provider.Type == "opencode-go":
		return nil, p.Provider.Type + "'s model catalog"
	}
	t.mu.Lock()
	modelID, modelProvider := t.builtModelID, t.builtModelProvider
	t.mu.Unlock()
	if modelID == "" {
		return nil, "no model built in Go"
	}
	env, err := t.r.TaskTemplateEnv(ctx)
	if err != nil || env == nil {
		return nil, fmt.Sprintf("server state: %v", err)
	}
	hashline := templateHashline(p)

	// useGoSubagentNativeTools' config: the turn's local one less what only a
	// main turn has; Skill loads any enabled skill (no turn allow-list).
	sub := &nodebridge.TurnNativeTools{Root: nt.Root, TurnMCPDirect: nt.TurnMCPDirect, Bash: nt.Bash, BashGate: nt.BashGate, Web: nt.Web}
	skills := *nt.Skills
	skills.Allow = nil
	sub.Skills = &skills

	tools := map[string]any{}
	tokens := map[string]any{}
	var runScript map[string]any
	for _, typ := range subagentprompt.ToolSetTypes() {
		keys, _ := subagentprompt.ToolSet(typ)
		var set []nodebridge.TurnTool
		var names []string
		for _, name := range keys {
			key := name
			if name == "Edit" && hashline {
				key = turntools.HashlineEditKey
			}
			d, ok := turntools.Builtin(key)
			if !ok {
				continue // not in builtInTools
			}
			if d.Type == "provider" {
				return nil, "provider tool " + name
			}
			set = append(set, nodebridge.TurnTool{Name: name, Builtin: key})
			names = append(names, name)
			if _, seen := tools[name]; seen {
				continue
			}
			e := map[string]any{"builtin": key}
			if kind := turnprep.NativeKind(name, hashline); kind != "" && subagentNativeAllowed(kind, sub, hashline, runtime.GOOS) {
				mode, ok := turnprep.MCPSafety.Mode(name)
				if !ok {
					mode = turnprep.DefaultSafetyMode(name)
				}
				e["native"] = map[string]any{"kind": kind, "safetyMode": mode}
			}
			tools[name] = e
		}
		// injectPtcExecutor: run_script over a non-empty set.
		if env.PTC && len(set) > 0 {
			d, ok := turntools.RunScriptDef(names)
			if !ok || d.Description == nil {
				return nil, "run_script not as recorded"
			}
			if runScript == nil {
				runScript = map[string]any{"name": "run_script", "type": d.Type, "inputSchema": json.RawMessage(d.InputSchema)}
			}
			set = append(set, nodebridge.TurnTool{Name: "run_script", Type: d.Type, Description: *d.Description, InputSchema: d.InputSchema})
		}
		if len(set) == 0 {
			tokens[typ] = 1 // estimateTokensFromText("{}")
			continue
		}
		n, why := turnprep.ToolDefinitionTokens(set, nil)
		if why != "" {
			return nil, "tool tokens: " + why
		}
		tokens[typ] = n
	}

	// skillsManager.subagentSplit(): the enabled skills, offered or gated
	// off; the ones that hand work to other agents go with the gated off.
	enabled, unoffered := []string{}, []string{}
	for _, s := range nt.Skills.List {
		if !s.Enabled {
			continue
		}
		offered := !handoffSkills[strings.ToLower(strings.TrimSpace(s.Name))]
		if offered && env.Offered != nil {
			offered, _ = env.Offered(s.Name)
		}
		if offered {
			enabled = append(enabled, s.ID)
		} else {
			unoffered = append(unoffered, s.ID)
		}
	}

	headers := map[string]any{}
	if tier := t.subagentTier(env, ""); tier != "" {
		headers[serviceTierHeaderKey] = tier
	}
	base := map[string]any{
		"threadId":        p.ThreadID,
		"providerId":      p.ProviderID,
		"modelId":         p.ModelID,
		"provider":        p.Provider,
		"sessionThreadId": p.ThreadID,
		"nativeTools":     sub,
		"headers":         headers,
	}
	if p.OverflowDir != "" {
		base["overflowDir"] = p.OverflowDir
	}
	var availableModels string
	if p.Provider.Type == "custom" &&
		(p.Provider.APIFormat == "" || p.Provider.APIFormat == "openai-chat") &&
		(p.Provider.IsResponseAPI == nil || !*p.Provider.IsResponseAPI) &&
		t.r != nil && t.r.DB != nil {
		if db := t.r.DB(); db != nil {
			var avail sql.NullString
			_ = db.QueryRowContext(ctx, `select "available_models" from "providers" where "id"=?`, p.ProviderID).Scan(&avail)
			availableModels = avail.String
		}
	}
	if po := statelessResponsesOptions(p.Provider, p.ModelID, availableModels); po != nil {
		base["providerOptions"] = po
	}
	if p.TurnVisionInput != nil {
		base["visionInput"] = *p.TurnVisionInput
	}
	tpl := map[string]any{
		"base":     base,
		"tools":    tools,
		"tokens":   tokens,
		"skills":   map[string]any{"enabled": enabled, "unoffered": unoffered},
		"goFinish": map[string]any{"model": modelID, "providerId": modelProvider, "usageModel": p.ProviderID + ":" + p.ModelID},
		"maxSteps": env.MaxSteps,
	}
	if runScript != nil {
		tpl["runScript"] = runScript
	}

	// The compaction trigger: prepare's context window and output limit,
	// resolved for the same model.
	var ac struct {
		Enabled            bool `json:"enabled"`
		Threshold          any  `json:"threshold"`
		KeepRecentMessages any  `json:"keepRecentMessages"`
	}
	if len(p.AutoCompactSettings) > 0 {
		if err := json.Unmarshal(p.AutoCompactSettings, &ac); err != nil {
			return nil, "auto-compact settings"
		}
	}
	if ac.Enabled {
		if modelID != p.ModelID {
			return nil, "the model's id differs from prepare's"
		}
		if p.ContextWindow == nil {
			return nil, "no context window"
		}
		c := map[string]any{"contextWindow": *p.ContextWindow, "threshold": ac.Threshold}
		if p.CompactOutputLimit != nil {
			c["outputLimit"] = *p.CompactOutputLimit
		}
		if _, isNum := ac.KeepRecentMessages.(float64); isNum {
			c["keepRecent"] = ac.KeepRecentMessages
		}
		tpl["compact"] = c
	}
	return tpl, ""
}

// templateCanonical is JSON's view of v with null fields left out and, in
// the provider config, empty strings too (Go's TurnProvider omits them).
func templateCanonical(v any, path string) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, e := range x {
			if e == nil {
				continue
			}
			if s, isStr := e.(string); isStr && s == "" && path == ".base.provider" {
				continue
			}
			out[k] = templateCanonical(e, path+"."+k)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = templateCanonical(e, fmt.Sprintf("%s[%d]", path, i))
		}
		return out
	}
	return v
}

// templateDiff is the first path where node and go differ ("" none).
func templateDiff(node, goV any, path string) string {
	nm, nIsMap := node.(map[string]any)
	gm, gIsMap := goV.(map[string]any)
	if nIsMap && gIsMap {
		keys := map[string]bool{}
		for k := range nm {
			keys[k] = true
		}
		for k := range gm {
			keys[k] = true
		}
		sorted := make([]string, 0, len(keys))
		for k := range keys {
			sorted = append(sorted, k)
		}
		sort.Strings(sorted)
		for _, k := range sorted {
			if d := templateDiff(nm[k], gm[k], path+"."+k); d != "" {
				return d
			}
		}
		return ""
	}
	nb, _ := json.Marshal(node)
	gb, _ := json.Marshal(goV)
	if string(nb) == string(gb) {
		return ""
	}
	clip := func(b []byte) string {
		if len(b) > 160 {
			return string(b[:160]) + "…"
		}
		return string(b)
	}
	return fmt.Sprintf("%s: node %s, go %s", path, clip(nb), clip(gb))
}

// compareTaskTemplate builds Go's template and compares it with Node's
// (less preferred and coder), once per turn.
func (t *turn) compareTaskTemplate(ctx context.Context, nodeRaw json.RawMessage) {
	t.tplShadow.Do(func() {
		tid := t.p.ThreadID
		goTpl, why := t.goTaskTemplate(ctx)
		if why != "" {
			log.Printf("[GoTaskSetup] thread %s: template not built in Go (%s)", tid, why)
			return
		}
		var node map[string]any
		if err := json.Unmarshal(nodeRaw, &node); err != nil {
			log.Printf("[GoTaskSetup] thread %s: Node's template is not an object", tid)
			return
		}
		delete(node, "preferred")
		delete(node, "coder")
		gb, err := json.Marshal(goTpl)
		var goV map[string]any
		if err == nil {
			err = json.Unmarshal(gb, &goV)
		}
		if err != nil {
			log.Printf("[GoTaskSetup] thread %s: Go's template: %v", tid, err)
			return
		}
		if d := templateDiff(templateCanonical(node, ""), templateCanonical(goV, ""), ""); d != "" {
			log.Printf("[GoTaskSetup] thread %s: template differs at %s", tid, d)
			return
		}
		log.Printf("[GoTaskSetup] thread %s: template agrees with Node's", tid)
	})
}

// handoffSkills is skillsManager.ts HANDOFF_SKILLS: a Task subagent was
// handed its task already, and offered herdr it hands the task off again
// (Discord: Okamitimo233).
var handoffSkills = map[string]bool{"herdr": true, "lead": true, "legion": true, "board": true}
