package turns

// G3c step 3 (go-bridge(task-setup)): Go builds a Task run's
// SubagentRequest itself, in place of go-task-run.ts's run-setup call.
//
// Node's prepare sends run-setup's per-turn half (nativeTools.task.setup,
// goTaskSetupTemplate): the parent model's provider, flags, session,
// provider options, headers and vision, the native tools config, the
// compaction trigger, the built-in tools' catalog keys and native tags,
// run_script's definition but its description, the tool objects' token
// estimate per subagent type, the skills split and goFinish's model.
// From it and the task record Go makes run-setup's answer for an
// inherited-model run: the toolset (SUBAGENT_TOOL_SETS, getToolsForSubagent
// with injectPtcExecutor's run_script), the system prompt (subagentprompt),
// the compaction gate, the progress ids. Node keeps the run's state (its
// handlers and contexts): a pushed `setup` event makes it as run-setup does
// and checks Node's request against this one ("[GoTaskRun] setup mismatch").
//
// Anything else asks run-setup: a Task or agent profile model (preferred),
// a coder whose coding agent is not the plain built-in one, a type the
// table lacks, a prompt subagentprompt leaves to Node, no event push.
// ALMA_NODE_TASK_SETUP=1 (or the task-runtime kill switch) sends no setup.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/settings"
	"github.com/yetone/alma/server-go/internal/subagentprompt"
	"github.com/yetone/alma/server-go/internal/turntools"
)

// taskSetupMaxSteps is the step budget when the template carries none
// (managedAgents.ts's DEFAULT_SUBAGENT_MAX_STEPS).
const taskSetupMaxSteps = settings.DefaultSubagentMaxSteps

// taskSetupSteps is resolveSubagentMaxSteps: the record's maxSteps (a Task
// call's max_steps), else the template's (Settings → Agents).
func taskSetupSteps(rec, tpl *jsjson.Object) int {
	for _, o := range []*jsjson.Object{rec, tpl} {
		if o == nil {
			continue
		}
		v, ok := o.Get("maxSteps")
		if !ok {
			continue
		}
		if f, isNum := setupNumber(v); isNum {
			v = f
		}
		if n, ok := settings.NormalizeSubagentMaxSteps(v); ok {
			return n
		}
	}
	return taskSetupMaxSteps
}

// ptcToolDenylist is ptcExecutorTool.ts's PTC_TOOL_DENYLIST.
var ptcToolDenylist = map[string]bool{
	"run_script": true, "ToolSearch": true, "widgetReadme": true, "widgetRenderer": true,
	"pieChart": true, "barChart": true, "Task": true, "AttemptCompletion": true,
}

// ptcDescription is ptcExecutorTool.ts's buildDescription.
func ptcDescription(toolNames []string) string {
	var names []string
	for _, n := range toolNames {
		if !ptcToolDenylist[n] {
			names = append(names, n)
		}
	}
	shown := names
	if len(shown) > 60 {
		shown = shown[:60]
	}
	more := ""
	if len(names) > 60 {
		more = fmt.Sprintf(", …(+%d more — use await listTools())", len(names)-60)
	}
	return strings.Join([]string{
		"Run a short JS/TS program in a sandbox that can call your other tools as functions. Use this instead of calling tools one-by-one when you need to: loop over many items, filter/aggregate large tool results, chain dependent calls, or stop early — it is far cheaper and faster because intermediate tool results stay in the sandbox and never enter your context.",
		"Do NOT use this to make a single tool call: wrapping one almaTool(...) saves no tokens and hides the call from the UI — call that tool directly. Task and AttemptCompletion are not available here on purpose; call them directly.",
		"",
		"Inside the program you have:",
		"  • await almaTool(name, argsObject) → call any available tool, returns its result",
		"  • await listTools() → array of { name, description, inputSchema } for the tools you can call",
		"  • sh(cmd) → run a shell command, returns stdout",
		"  • alma(subcmd) → run the `alma` CLI, e.g. alma(\"browser tabs\")",
		"",
		"CRITICAL: console.log ONLY the final answer/data you actually need. Everything you print is returned to you; everything else is discarded. Do the filtering/aggregation in code.",
		"stdout returned to you is capped (~16k chars); anything longer is truncated and the FULL text saved to a file whose path appears in the truncation marker (read it with Read/grep). For genuinely large results, write them to a file yourself and print the path instead of dumping the content.",
		"Always pass a short `description` (≤8 words, user's language) of what the script does — it is shown as the tool-call header in the UI.",
		"",
		"Callable tools: " + strings.Join(shown, ", ") + more,
		"",
		"Example:",
		"  const ids = [\"a\",\"b\",\"c\"];",
		"  const out = [];",
		"  for (const id of ids) {",
		"    const r = await almaTool(\"Read\", { file_path: `/tmp/${id}.json` });",
		"    if (r.includes(\"ERROR\")) out.push(id);",
		"  }",
		"  console.log(JSON.stringify(out));",
	}, "\n")
}

func taskSetupInGo() bool { return os.Getenv("ALMA_NODE_TASK_SETUP") != "1" }

// setupNumber reads a decoded JSON number.
func setupNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

// recDefined is a record field that is not undefined.
func recDefined(rec *jsjson.Object, k string) (any, bool) {
	v, has := rec.Get(k)
	if !has || jsjson.IsUndefined(v) {
		return nil, false
	}
	return v, true
}

// skipTaskSetup leaves a run with a setup template to run-setup, saying
// where under bridge tracing; why is its fixed phrase (G450).
func (t *turn) skipTaskSetup(at int) (*nodebridge.TurnTaskResponse, *jsjson.Object, string) {
	if os.Getenv("ALMA_GO_BRIDGE_TRACE") == "1" {
		log.Printf("[turns] task setup left to run-setup (%d)", at)
	}
	return nil, nil, taskSetupSkipWhy[at]
}

// taskSetupSkipWhy names skipTaskSetup's places.
var taskSetupSkipWhy = map[int]string{
	0:  "no push or prompt",
	1:  "template lacks parts",
	2:  "no thread",
	3:  "model or effort of its own",
	4:  "coding agent",
	5:  "unknown subagent type",
	6:  "tool not in catalog",
	7:  "provider tool",
	8:  "encode",
	9:  "system prompt",
	10: "encode",
	11: "encode",
	12: "tool Go does not run",
	13: "run_script on Node",
}

// localTaskSetup is localTaskSetupWhy without its why.
func (t *turn) localTaskSetup(ctx context.Context, rec *jsjson.Object, taskID, toolCallID string, fields []nodebridge.TurnTaskField) (*nodebridge.TurnTaskResponse, *jsjson.Object) {
	setup, ev, _ := t.localTaskSetupWhy(ctx, rec, taskID, toolCallID, fields)
	return setup, ev
}

// localTaskSetupWhy is run-setup's answer built in Go, with the `setup`
// event Node makes the run's state from; nil asks run-setup, saying why
// in a fixed phrase.
func (t *turn) localTaskSetupWhy(ctx context.Context, rec *jsjson.Object, taskID, toolCallID string, fields []nodebridge.TurnTaskField) (*nodebridge.TurnTaskResponse, *jsjson.Object, string) {
	if !taskSetupInGo() || rec == nil {
		return nil, nil, "setup off"
	}
	setupTpl := t.taskSetupTemplate(ctx)
	if setupTpl == nil {
		return nil, nil, "no template"
	}
	if t.taskEventPusher(true) == nil || t.r.SubagentPrompt == nil || !subagentprompt.Enabled() {
		return t.skipTaskSetup(0)
	}
	nodeLess := t.nodeLess()
	v, err := jsjson.Decode(setupTpl)
	tpl, ok := v.(*jsjson.Object)
	if err != nil || !ok {
		return nil, nil, "bad template"
	}
	obj := func(o *jsjson.Object, k string) *jsjson.Object {
		x, _ := o.Get(k)
		r, _ := x.(*jsjson.Object)
		return r
	}
	base, tools, tokens, finish := obj(tpl, "base"), obj(tpl, "tools"), obj(tpl, "tokens"), obj(tpl, "goFinish")
	if base == nil || tools == nil || tokens == nil || finish == nil {
		return t.skipTaskSetup(1)
	}
	threadID := base.GetString("threadId")
	if threadID == "" {
		return t.skipTaskSetup(2)
	}

	// resolvePreferredBuiltinModel: a Task model is Go's when it is the
	// parent's own (the template's preferred lane) with no reasoning effort.
	preferred := false
	// A Task call's own reasoning_effort (on any model) is go-task-run.ts's.
	if e, has := recDefined(rec, "reasoningEffortFromCaller"); has && e == true {
		return t.skipTaskSetup(3)
	}
	if m, has := recDefined(rec, "model"); has && m != nil {
		s, isStr := m.(string)
		if !isStr {
			return t.skipTaskSetup(3)
		}
		if s = strings.TrimSpace(s); s != "" {
			pref := obj(tpl, "preferred")
			if pref == nil || pref.GetString("model") != s {
				return t.skipTaskSetup(3)
			}
			if e, has := recDefined(rec, "reasoningEffort"); has && e != nil && e != "" {
				return t.skipTaskSetup(3)
			}
			base, finish = obj(pref, "base"), obj(pref, "goFinish")
			tpl = tpl.Clone()
			tpl.Delete("compact")
			if c, has := pref.Get("compact"); has {
				tpl.Set("compact", c)
			}
			if base == nil || finish == nil {
				return t.skipTaskSetup(3)
			}
			preferred = true
		}
	}
	subagentType, _ := rec.Get("subagentType")
	typ, _ := subagentType.(string)
	// The coder without a model runs its coding agent: here only the built-in one with no warning.
	if typ == "coder" && !preferred {
		if c, _ := tpl.Get("coder"); c != true {
			return t.skipTaskSetup(4)
		}
	}
	keys, ok := subagentprompt.ToolSet(typ)
	tokenVal, hasTokens := tokens.Get(typ)
	toolTokens, isNum := setupNumber(tokenVal)
	if !ok || !hasTokens || !isNum {
		return t.skipTaskSetup(5)
	}

	// getToolsForSubagent: the set's built-ins, then run_script over them.
	var list []any
	var names []string
	for _, k := range keys {
		spec := obj(tools, k)
		if spec == nil {
			continue // not in builtInTools
		}
		// toolSchemas' entry: the catalog's definition (builtinToolKey checked Node's matches it).
		d, found := turntools.Builtin(spec.GetString("builtin"))
		if !found {
			return t.skipTaskSetup(6)
		}
		e := jsjson.Obj("name", k, "type", d.Type)
		if d.Description != nil {
			e.Set("description", *d.Description)
		}
		e.Set("inputSchema", d.InputSchema)
		if d.Type == "provider" {
			return t.skipTaskSetup(7)
		}
		if d.Strict != nil {
			e.Set("strict", *d.Strict)
		}
		if len(d.ProviderOptions) > 0 {
			e.Set("providerOptions", d.ProviderOptions)
		}
		if n, has := spec.Get("native"); has {
			e.Set("native", n)
		} else if nodeLess {
			// G32e: a tool Go does not run would need Node's tool call.
			return t.skipTaskSetup(12)
		}
		list = append(list, e)
		names = append(names, k)
	}
	var subRunScript *nodebridge.TurnNativeRunScript
	if rs := obj(tpl, "runScript"); rs != nil && len(names) > 0 {
		var native *nodebridge.TurnNativeTool
		if nodeLess {
			// G33d: the run's run_script is Go's when the turn's is.
			if native, subRunScript = t.nodeLessSubRunScript(); native == nil {
				return t.skipTaskSetup(13) // run_script is Node's PTC session
			}
		}
		e := jsjson.NewObject()
		for _, k := range rs.Keys() {
			x, _ := rs.Get(k)
			e.Set(k, x)
			if k == "type" {
				e.Set("description", ptcDescription(names))
			}
		}
		if !e.Has("description") {
			e.Set("description", ptcDescription(names))
		}
		if native != nil {
			e.Set("native", jsjson.Obj("kind", native.Kind, "safetyMode", native.SafetyMode))
		}
		list = append(list, e)
	}
	if list == nil {
		list = []any{}
	}

	// The system prompt: subagentprompt's build, as run-setup sends systemPromptInput.
	in := jsjson.Obj("subagentType", typ)
	if a, has := recDefined(rec, "agentProfileId"); has {
		in.Set("agentProfileId", a)
	}
	if w, has := recDefined(rec, "workspacePath"); has {
		in.Set("workspacePath", w)
	}
	skills, _ := tpl.Get("skills")
	in.Set("skills", skills)
	inRaw, err := jsjson.Marshal(in)
	if err != nil {
		return t.skipTaskSetup(8)
	}
	systemPrompt, err := t.r.SubagentPrompt(ctx, inRaw)
	if err != nil {
		return t.skipTaskSetup(9)
	}

	// createSubagentContext's message id.
	messageID := fmt.Sprintf("subagent-%s-%d", taskID, time.Now().UnixMilli())
	req := base.Clone()
	req.Set("runId", taskID)
	req.Set("headers", subagentSessionHeaders(t.subagentFastHeaders(ctx, req, rec), subagentSessionID(threadID, taskID)))
	if po := t.subagentReplayOptions(req); po != nil {
		req.Set("providerOptions", po)
	}
	req.Set("systemPrompt", systemPrompt)
	if p, has := recDefined(rec, "prompt"); has {
		req.Set("prompt", p)
	}
	req.Set("tools", list)
	if nt := obj(req, "nativeTools"); nt != nil && subRunScript != nil {
		rsRaw, err := json.Marshal(subRunScript)
		if err != nil {
			return t.skipTaskSetup(10)
		}
		nt = nt.Clone()
		nt.Set("runScript", json.RawMessage(rsRaw))
		req.Set("nativeTools", nt)
	}
	if req.Has("nativeTools") {
		req.Set("bashContext", jsjson.Obj("threadId", threadID, "messageId", messageID))
	}
	req.Set("maxSteps", taskSetupSteps(rec, tpl))
	compact := obj(tpl, "compact")
	req.Set("compaction", compact != nil)
	if compact != nil {
		gate := compact.Clone()
		gate.Set("overhead", float64(estimateTextTokens(systemPrompt))+toolTokens)
		if k, ok := gate.Get("keepRecent"); ok {
			// run-setup's key order: keepRecent after overhead.
			gate.Delete("keepRecent")
			gate.Set("keepRecent", k)
		}
		req.Set("compactGate", gate)
	}
	req.Set("progress", true)
	req.Set("deltaThreadId", threadID)
	req.Set("deltaMessageId", messageID)
	raw, err := jsjson.Marshal(req)
	if err != nil {
		return t.skipTaskSetup(10)
	}

	// goFinish: the usage row's thread is the task's parent thread, else this one.
	gf := &nodebridge.TurnTaskGoFinish{UsageModel: finish.GetString("usageModel")}
	if m, ok := finish.Get("model"); ok {
		if s, isStr := m.(string); isStr {
			gf.Model = &s
		}
	}
	if p, ok := finish.Get("providerId"); ok {
		if s, isStr := p.(string); isStr {
			gf.ProviderID = &s
		}
	}
	usageThread := threadID
	if p, has := recDefined(rec, "parentThreadId"); has && p != nil {
		s, isStr := p.(string)
		if !isStr {
			return t.skipTaskSetup(11)
		}
		usageThread = s
	}
	gf.UsageThreadID = &usageThread
	finishObj := jsjson.Obj("model", gf.Model, "providerId", gf.ProviderID, "usageModel", gf.UsageModel, "usageThreadId", usageThread)

	ev := jsjson.Obj("type", "setup", "toolCallId", toolCallID, "fields", taskSetupFields(fields), "subagentMessageId", messageID, "request", json.RawMessage(raw), "goFinish", finishObj)
	return &nodebridge.TurnTaskResponse{Request: raw, EventPush: true, BashStreamPush: true, RecordPush: true, GoFinish: gf}, ev, ""
}

// taskSetupFields is the setup event's fields: the record's keys for
// taskManager's map.
func taskSetupFields(fields []nodebridge.TurnTaskField) []any {
	out := make([]any, 0, len(fields))
	for _, f := range fields {
		o := jsjson.Obj("k", f.K)
		if len(f.V) > 0 {
			o.Set("v", json.RawMessage(f.V))
		}
		out = append(out, o)
	}
	return out
}

// subagentFastHeaders is req's headers with this run's own Fast: the template
// is the turn's, made before the run's agent profile (and its pin) was known
// and before a Fast switch during the turn. A run on another model than the
// turn's keeps the template's.
func (t *turn) subagentFastHeaders(ctx context.Context, req, rec *jsjson.Object) *jsjson.Object {
	v, _ := req.Get("headers")
	h, _ := v.(*jsjson.Object)
	if t.r.TaskTemplateEnv == nil || req.GetString("providerId") != t.p.ProviderID || req.GetString("modelId") != t.p.ModelID {
		return h
	}
	env, err := t.r.TaskTemplateEnv(ctx)
	if err != nil || env == nil {
		return h
	}
	profile, _ := recDefined(rec, "agentProfileId")
	id, _ := profile.(string)
	if h == nil {
		h = jsjson.NewObject()
	} else {
		h = h.Clone()
	}
	if tier := t.subagentTier(env, id); tier != "" {
		h.Set(serviceTierHeaderKey, tier)
	} else {
		h.Delete(serviceTierHeaderKey)
	}
	return h
}

// taskSetupTemplate is run-setup's per-turn half: Node's (checked against
// Go's build, G32b), or, in a Node-less turn, Go's build itself (G32e);
// nil when there is none.
func (t *turn) taskSetupTemplate(ctx context.Context) json.RawMessage {
	nt := t.p.NativeTools
	if nt == nil || nt.Task == nil {
		return nil
	}
	if len(nt.Task.Setup) > 0 {
		t.compareTaskTemplate(ctx, nt.Task.Setup)
		return nt.Task.Setup
	}
	if !t.nodeLess() {
		return nil
	}
	tpl, why := t.goTaskTemplate(ctx)
	if tpl == nil {
		log.Printf("[turns] Node-less Task: no setup template (%s)", why)
		return nil
	}
	raw, err := json.Marshal(tpl)
	if err != nil {
		return nil
	}
	return raw
}

// nodeLessSubRunScript is a Node-less run's run_script (G33d): the turn's
// own native entry and config when Go runs the turn's run_script (its
// sandbox setup and session host are Go's), else nil. Node's subagent gets
// the same executor as the main conversation (injectPtcExecutor), so the
// run's sandbox is the turn's: its workspace, its API base, its source.
func (t *turn) nodeLessSubRunScript() (*nodebridge.TurnNativeTool, *nodebridge.TurnNativeRunScript) {
	nt := t.p.NativeTools
	if !nodeLessRunScriptInGo() || !nodeLessSubRunScriptInGo() || nt == nil || nt.RunScript == nil || nt.RunScript.PTC == nil ||
		t.r.PTC == nil || !t.runScriptReady() {
		return nil, nil
	}
	for _, d := range t.p.Tools {
		if d.Name == "run_script" && d.Native != nil && d.Native.Kind == "run_script" {
			n := *d.Native
			rs := *nt.RunScript
			return &n, &rs
		}
	}
	return nil, nil
}

// nodeLessSubRunScriptInGo: G33d's switch.
func nodeLessSubRunScriptInGo() bool { return os.Getenv("ALMA_NODE_NODELESS_SUB_RUN_SCRIPT") != "1" }
