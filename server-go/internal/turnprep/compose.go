package turnprep

// G7 (d) step 1: the turn_run composed in Go. Compose fills a whole
// nodebridge.TurnPrepareResponse from Go's build of the send (q) alone,
// with no value read from Node's; CheckCompose shadows it key by key
// against the turn_run Node sent:
//
//	[GoCompose] mismatch <key>, thread …: <first difference>
//	[GoCompose] thread …: not composed <key> (<why>)
//	[GoCompose] thread …: <n> keys agree, <m> not composed, <k> mismatches
//
// Only once every key a turn carries is Go's may an idle Go run it without
// Node (later steps). ALMA_NODE_GEN_COMPOSE=1 (OWNER, REGISTRY) turns the
// shadow off.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yetone/alma/server-go/internal/acpsession"
	"github.com/yetone/alma/server-go/internal/agentprofile"
	"github.com/yetone/alma/server-go/internal/contextimages"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
	"github.com/yetone/alma/server-go/internal/turntools"
)

// ComposeEnabled reports whether Go composes (and shadows) the turn_run.
func ComposeEnabled() bool {
	return Enabled() && !genKilled("ALMA_NODE_GEN_COMPOSE")
}

// composeSkip are the keys never compared: clocks Go's runner stamps itself
// (stampGenerationRequested) and the prepare handshake with Node.
var composeSkip = map[string]bool{
	"generationRequestedAtMs": true,
	"goPrepare":               true,
}

// composeGated are keys Node sends only when its gate hands the part to Go
// (a kill switch keeps it Node's): absent from Node's turn_run, Go's is
// not compared.
var composeGated = map[string]bool{
	"maxOutputTokensInGo":   true,
	"providerOptionsInGo":   true,
	"historyInGo":           true,
	"systemTailInGo":        true,
	"attemptCompletionInGo": true,
	"presendInGo":           true,
	"turnContexts":          true,
	"mcpDirect":             true,
	"nativeTools":           true,
	"personalGate":          true,
	"finalizeWindow":        true,
	"compactOverhead":       true,
}

// Composed is Go's turn_run and, for each key it leaves out, why.
type Composed struct {
	P *nodebridge.TurnPrepareResponse
	// Owned are the JSON keys Go composed (a zero value omitted included).
	Owned map[string]bool
	// Not is why a key is not composed.
	Not map[string]string
	// late are the nativeTools blocks tied to Node's process (lateBlocks)
	// left out of a composed nativeTools: a call that needs one runs in Node.
	late []string
	// ToolShellWhy is why P.ToolShell is nil (toolshell.go).
	ToolShellWhy string
	// readTools is historyInGo's readTools; mcpTools its mcpTools (G35);
	// shotTools its shotTools (G269).
	readTools, mcpTools, shotTools []string
	// historyFiles (G247): the history Go's runner converts has file parts.
	historyFiles bool
}

func (c *Composed) own(keys ...string) {
	for _, k := range keys {
		c.Owned[k] = true
		delete(c.Not, k)
	}
}

// disown takes keys back from Go: why is now theirs.
func (c *Composed) disown(why string, keys ...string) {
	for _, k := range keys {
		delete(c.Owned, k)
		c.Not[k] = why
	}
}

func (c *Composed) not(why string, keys ...string) {
	for _, k := range keys {
		if !c.Owned[k] {
			c.Not[k] = why
		}
	}
}

// Compose builds the turn_run of q's send in Go.
func Compose(q *Request) *Composed {
	p := &nodebridge.TurnPrepareResponse{Kind: "go", GoPrepare: &nodebridge.TurnGoPrepare{}}
	c := &Composed{P: p, Owned: map[string]bool{"kind": true}, Not: map[string]string{}}
	if q == nil {
		return c
	}
	q.applyChosen()
	composeLifecycle(q, c)
	composeRetry(q, c)
	composeBeginStream(q, c)
	composeModelWire(q, c)
	composeSelections(q, c)
	composeStream(q, c)
	composeCompaction(q, c)
	composeVision(q, c)
	composeSummary(q, c)
	composeHead(q, c)
	composeGated2(q, c)
	composeTools(q, c)
	composePersonalGate(q, c)
	composeFlags(q, c)
	composeProviderOptions(q, c)
	composeHistory(q, c)
	composePresend(q, c)
	composePresendRewrite(q, c)
	composeThinkingLedger(q, c)
	composeOverhead(q, c)
	composeFinalizeWindow(q, c)
	composeToolShell(q, c)
	acpCfg := c.P.ACP
	if acpCfg == nil {
		acpCfg = q.ACP
	}
	if acpCfg != nil && (c.P.SystemPrompt != "" || (q.Head != nil && q.Head.SystemPrompt != "")) {
		profile := agentprofile.ForCommand(acpCfg.Config.Command, acpCfg.AcpCommand)
		if profile.ThinPrompt && !q.DshThinDisabled {
			// Go-only (Node-less) DSH turn: build minimal thin envelope directly
			// (template <=1024 runes, title <=160, goal <=600, never-truncated
			// safety boundaries), suppress generic system tail, auto/sticky tools,
			// auto memories and implicit user-side turn contexts.
			goal, boundary := q.ThinProjectGoal, q.ThinProjectBoundary
			if goal == "" && boundary == "" && q.ThinProjectContext != "" {
				var gLines, bLines []string
				for _, line := range strings.Split(q.ThinProjectContext, "\n") {
					t := strings.TrimSpace(line)
					if strings.HasPrefix(t, "PROJECT BOUNDARY") || strings.HasPrefix(t, "Boundary:") {
						bLines = append(bLines, line)
					} else if t != "" {
						gLines = append(gLines, line)
					}
				}
				goal, boundary = strings.Join(gLines, "\n"), strings.Join(bLines, "\n")
			}
			env := agentprofile.BuildThinEnvelope(agentprofile.ThinEnvelopeInput{
				Profile:            profile,
				ThreadTitle:        q.ThreadTitle,
				ProjectGoal:        goal,
				ProjectBoundary:    boundary,
				ReadOnlyConstraint: q.ReadOnly,
				IsolatedConstraint: q.Isolated,
			})
			c.P.SystemPrompt = env.SystemPrompt
			c.own("systemPrompt")
			c.P.SystemTailInGo = nil
			// Never inherit auto/sticky tool catalogs on DSH thin turns (keep explicit picks).
			c.P.StickyTools = false
			if q.Chosen == nil {
				c.P.EffectiveToolKeys = []string{}
			}
			// Never auto-inject memories or implicit dynamic/fileMemory/once contexts.
			c.P.UsedMemories = json.RawMessage(`[]`)
			if c.P.TurnContexts != nil {
				c.P.TurnContexts.Memory = ""
				c.P.TurnContexts.Dynamic = ""
				c.P.TurnContexts.FileMemory = ""
				c.P.TurnContexts.Once = nil
			}
		}
	}
	return c
}

func composeLifecycle(q *Request, c *Composed) {
	p := c.P
	keys := []string{"threadId", "turnId", "savedUserMessageId", "workspacePath", "workspaceHostId", "bgResume",
		"touchPush", "lazyContexts", "genFrames", "genDelete", "finishPush", "rowPush", "retryPush"}
	switch {
	case genKilled("ALMA_NODE_GEN_LIFECYCLE"):
		c.not("ALMA_NODE_GEN_LIFECYCLE", keys...)
		return
	case !q.RetryKnown:
		c.not("no history section", keys...)
		return
	}
	g, borrows := GoLifecycle(q, jsonx.NewObject())
	p.ThreadID, _ = g.Val("threadId").(string)
	p.TurnID, _ = g.Val("turnId").(string)
	p.SavedUserMessageID = optStr(g.Val("savedUserMessageId"))
	p.WorkspacePath = optStr(g.Val("workspacePath"))
	p.WorkspaceHostID = optStr(g.Val("workspaceHostId"))
	p.BgResume = g.Val("bgResume") == true
	p.TouchPush, p.LazyContexts, p.GenFrames, p.GenDelete = true, true, true, true
	p.FinishPush, p.RowPush, p.RetryPush = true, true, true
	c.own(keys...)
	for _, b := range borrows {
		for _, k := range strings.Split(b.field, ", ") {
			if c.Owned[k] {
				c.Owned[k] = false
			}
			c.Not[k] = b.why
		}
	}
	// Go's entry's clock when it stamped the turn, else Go's own: a clock,
	// compared as one (composeClock).
	if su := q.SavedUser; su != nil && su.TurnStartedAtMs != 0 {
		p.TurnStartedAtMs = float64(su.TurnStartedAtMs)
	} else {
		p.TurnStartedAtMs = float64(time.Now().UnixMilli())
	}
	c.own("turnStartedAtMs")
}

// composeRetry is turn_run's retry: the counts a retry attempt goes on
// from, which beginAttempt echoes from Go's retry call (Go's shell keeps
// them), progressed when the failed attempt's row had parts (Node's
// retryAttempt: its fold added them); none on a send's first attempt.
func composeRetry(q *Request, c *Composed) {
	if q.Entered == nil {
		c.not("not a send Go entered (Go's retry shell keeps the counts of the sends it entered)", "retry")
		return
	}
	if q.Retry != nil {
		st := *q.Retry
		c.P.Retry = &st
	}
	c.own("retry")
}

func composeBeginStream(q *Request, c *Composed) {
	p := c.P
	keys := []string{"uiMessageId", "messageStorageId", "traceByGo", "retryReplacementStorageId"}
	switch {
	case q.UIMessageID == "":
		c.not("no stream minted", keys...)
		return
	case !q.RetryKnown:
		c.not("no history section", keys...)
		return
	}
	p.UIMessageID = q.UIMessageID
	p.MessageStorageID = q.ThreadID + "--" + q.UIMessageID
	p.TraceByGo = q.TraceByGo
	if q.RetryOf != "" {
		s := p.MessageStorageID
		p.RetryReplacementStorageID = &s
	}
	c.own(keys...)
}

func composeModelWire(q *Request, c *Composed) {
	p := c.P
	keys := []string{"providerId", "modelId", "provider", "effectiveProviderType", "hasCalledOtherToolsInSession", "disableParallelToolCalls"}
	if genKilled("ALMA_NODE_GEN_MODEL_WIRE") {
		c.not("ALMA_NODE_GEN_MODEL_WIRE", keys...)
		return
	}
	in := q.ModelWire
	if in != nil {
		x := *in
		x.Tools, x.ToolsKnown = len(q.Tools), q.ToolsWhy == "" && q.Tools != nil
		in = &x
	}
	g, borrows, why := GoModelWire(in, jsonx.NewObject())
	if g == nil {
		c.not(why, keys...)
		return
	}
	p.ProviderID, _ = g.Val("providerId").(string)
	p.ModelID, _ = g.Val("modelId").(string)
	var tp nodebridge.TurnProvider
	if json.Unmarshal(jsonx.Marshal(g.Val("provider")), &tp) == nil {
		p.Provider = &tp
	}
	p.EffectiveProviderType, _ = g.Val("effectiveProviderType").(string)
	p.HasCalledOtherToolsInSession = g.Val("hasCalledOtherToolsInSession") == true
	p.DisableParallelToolCalls = g.Val("disableParallelToolCalls") == true
	c.own(keys...)
	for _, b := range borrows {
		c.Owned[b.field] = false
		c.Not[b.field] = b.why
	}
}

func composeSelections(q *Request, c *Composed) {
	p := c.P
	// Tools picked by hand: gateChosenTools after the keys (turn-tool-set.ts)
	// narrows the active list and the effective keys to its catalog.
	chosenWhy, gatedActive := q.chosenWhy, q.chosenActive
	var gated []string
	if q.chosenGated || q.leadGated { // G221: leadToolGate's cut too
		gated = q.Tools
	}
	switch {
	case q.KeysWhy != "" || q.Keys == nil:
		c.not(orWhy(q.KeysWhy, "no turn_tools"), "effectiveToolKeys")
	case q.ActiveToolsWhy != "":
		c.not(q.ActiveToolsWhy, "effectiveToolKeys")
	case chosenWhy != "":
		c.not(chosenWhy, "effectiveToolKeys")
	default:
		p.EffectiveToolKeys = []string{}
		for _, k := range q.Keys {
			if gated == nil || slices.Contains(gated, k) { // no initialActiveTools: no gate
				p.EffectiveToolKeys = append(p.EffectiveToolKeys, k)
			}
		}
		c.own("effectiveToolKeys")
	}
	// Auto tool selection: the runner reports the tools the turn ended with
	// active (turn.opts.toolKeys has __auto__, as the turn_tools frame
	// carries them).
	if q.KeysWhy != "" || q.Keys == nil {
		c.not(orWhy(q.KeysWhy, "no turn_tools"), "stickyTools")
	} else {
		p.StickyTools = q.Auto
		c.own("stickyTools")
	}
	switch {
	case q.KeysWhy != "" || q.Keys == nil:
		c.not(orWhy(q.KeysWhy, "no turn_tools"), "initialActiveTools")
	case q.ActiveToolsWhy != "":
		c.not(q.ActiveToolsWhy, "initialActiveTools")
	case chosenWhy != "":
		c.not(chosenWhy, "initialActiveTools")
	case q.ACP != nil:
		// turnToolKeys' ACP answer: no active set (the PM-011 guard skips ACP).
		p.InitialActiveTools = nil
		c.own("initialActiveTools")
	case q.ActiveTools == nil:
		c.not("the PM-011 guard is Node's", "initialActiveTools")
	case q.Attempt == nil:
		c.not("no attempt section", "initialActiveTools")
	case composeMayAddAttemptCompletion(q.Attempt) && !composeAttemptInRunner(q):
		c.not("a Gemini text model's AttemptCompletion is Node's", "initialActiveTools")
	default:
		l := append([]string{}, q.ActiveTools...)
		if q.Chosen != nil {
			l = gatedActive
		} else if q.leadGated {
			l = keptIn(l, q.Tools)
		}
		p.InitialActiveTools = &l
		c.own("initialActiveTools")
	}
	if q.SkillsWhy != "" || q.SkillIDs == nil {
		c.not(orWhy(q.SkillsWhy, "no skills section"), "effectiveSkillIds", "autoSkillPicks")
	} else {
		p.EffectiveSkillIDs = append([]string{}, q.SkillIDs...)
		if len(q.AutoSkillPicks) > 0 {
			p.AutoSkillPicks = append([]string{}, q.AutoSkillPicks...)
		}
		c.own("effectiveSkillIds")
		c.own("autoSkillPicks")
	}
	if q.MemoriesWhy != "" || q.Memories == nil {
		c.not(orWhy(q.MemoriesWhy, "memory retrieval not asked of Go"), "usedMemories")
	} else {
		p.UsedMemories = jsonx.Marshal(q.Memories)
		c.own("usedMemories")
	}
}

func composeStream(q *Request, c *Composed) {
	p := c.P
	keys := []string{"modelSupportsReasoning", "modelServiceTiers", "streamTimeoutMs", "toolTimeoutMs", "chattyTimeoutMs", "requestHeaders", "overflowDir"}
	if q.StreamWhy != "" || q.Stream == nil {
		c.not(orWhy(q.StreamWhy, "no history section"), keys...)
		return
	}
	p.ModelSupportsReasoning = q.Stream.Val("modelSupportsReasoning") == true
	if l, ok := stringList(q.Stream.Val("modelServiceTiers")); ok {
		p.ModelServiceTiers = l
	}
	p.StreamTimeoutMs = jsonx.ToNumber(q.Stream.Val("streamTimeoutMs"))
	p.ToolTimeoutMs = jsonx.ToNumber(q.Stream.Val("toolTimeoutMs"))
	if v, ok := q.Stream.Val("chattyTimeoutMs").(float64); ok {
		p.ChattyTimeoutMs = &v
	}
	if h, ok := jsonx.AsObject(q.Stream.Val("requestHeaders")); ok && h.Len() > 0 {
		p.RequestHeaders = map[string]string{}
		for _, k := range h.Keys() {
			s, _ := h.Val(k).(string)
			p.RequestHeaders[k] = s
		}
	}
	p.OverflowDir, _ = q.Stream.Val("overflowDir").(string)
	c.own(keys...)
	if q.MCPDirect != nil {
		m := *q.MCPDirect
		p.MCPDirect = &m
		c.own("mcpDirect")
	}
}

// composeVision is prepareTurnRequest's turnVisionInput: the model's
// merged vision capability, false for a model whose refusal Go's turns
// remembered (G282, read by the server's turnVisionInputs).
// composeSummary is hasSummaryModel (!!summaryAiModel) and
// compactSummaryInGo (go-turn-bridge.ts: the summary model is the turn's own
// database-provider model, and the turn is neither ACP nor a plugin's, which
// a database summary provider that is not "acp" already rules out).
func composeSummary(q *Request, c *Composed) {
	switch {
	case !q.SummaryRead:
		c.not("no history section", "hasSummaryModel", "compactSummaryInGo")
	case q.SummaryWhy != "":
		c.not(q.SummaryWhy, "hasSummaryModel", "compactSummaryInGo")
	default:
		c.P.HasSummaryModel = q.SummaryHas
		c.P.CompactSummaryInGo = q.SummaryHas && q.SummaryIsTurn
		c.own("hasSummaryModel", "compactSummaryInGo")
	}
}

func composeVision(q *Request, c *Composed) {
	switch {
	case !q.VisionRead:
		c.not("no history section", "turnVisionInput")
	case q.VisionWhy != "":
		c.not(q.VisionWhy, "turnVisionInput")
	default:
		if q.Vision != nil {
			v := *q.Vision
			c.P.TurnVisionInput = &v
		}
		c.own("turnVisionInput")
	}
}

func composeCompaction(q *Request, c *Composed) {
	p := c.P
	if q.Compact == nil {
		c.not("no history section", "autoCompactSettings", "contextWindow")
	} else {
		if q.Compact.SettingsWhy != "" {
			c.not(q.Compact.SettingsWhy, "autoCompactSettings")
		} else {
			settingsObj := q.Compact.Settings
			if q.ACP != nil && !agentprofile.ForCommand(q.ACP.Config.Command, q.ACP.AcpCommand).AutoCompact {
				cloned := jsonx.NewObject()
				if settingsObj != nil {
					for _, key := range settingsObj.Keys() {
						if val, ok := settingsObj.Get(key); ok {
							cloned.Set(key, val)
						}
					}
				}
				cloned.Set("enabled", false)
				settingsObj = cloned
			}
			p.AutoCompactSettings = jsonx.Marshal(settingsObj)
			c.own("autoCompactSettings")
		}
		if q.Compact.WindowWhy != "" {
			c.not(q.Compact.WindowWhy, "contextWindow")
		} else {
			if q.Compact.Window != nil {
				v := *q.Compact.Window
				p.ContextWindow = &v
			}
			c.own("contextWindow")
		}
	}
	if q.InsertWhy != "" || q.Insert == nil {
		c.not(orWhy(q.InsertWhy, "no thread read"), "insertOptions")
	} else {
		p.InsertOptions = jsonx.Marshal(q.Insert)
		c.own("insertOptions")
	}
}

func composeHead(q *Request, c *Composed) {
	p := c.P
	if q.HeadWhy != "" || q.Head == nil {
		c.not(orWhy(q.HeadWhy, "head not composed"), "systemPrompt")
		return
	}
	p.SystemPrompt = q.Head.SystemPrompt
	c.own("systemPrompt")
}

// composeGated2 is the parts Node hands Go by gate (composeGated).
func composeGated2(q *Request, c *Composed) {
	p := c.P
	if q.MaxOutWhy != "" || q.MaxOut == nil {
		c.not(orWhy(q.MaxOutWhy, "no history section"), "maxOutputTokensInGo")
	} else {
		p.MaxOutputTokensInGo = jsonx.Marshal(q.MaxOut)
		c.own("maxOutputTokensInGo")
	}
	if q.TailWhy != "" || q.Tail == nil {
		c.not(orWhy(q.TailWhy, "no history section"), "systemTailInGo")
	} else {
		t := *q.Tail
		p.SystemTailInGo = &t
		c.own("systemTailInGo")
	}
	if q.AttemptWhy != "" || q.Attempt == nil {
		c.not(orWhy(q.AttemptWhy, "no history section"), "attemptCompletionInGo")
	} else {
		p.AttemptCompletionInGo = jsonx.Marshal(q.Attempt)
		c.own("attemptCompletionInGo")
	}
	if w, why := buildContexts(q, p); w == nil {
		c.not(why, "turnContexts")
	} else {
		p.TurnContexts = w
		c.own("turnContexts")
	}
}

// composeTools is the tool list as Node's toolSchemas sends it for a turn
// whose tools are all catalog built-ins (each by its catalog key),
// run_script (its recorded wire entry) and MCP tools Go calls directly
// (G35, q.MCPDefs), with the native tags over Go's nativeTools config.
func composeTools(q *Request, c *Composed) {
	p := c.P
	switch {
	case q.ToolsWhy != "" || q.Tools == nil:
		c.not(orWhy(q.ToolsWhy, "no turn_tools"), "tools", "nativeTools")
		return
	case q.Native == nil && q.NativeWhy == "":
		c.not("no history section", "tools", "nativeTools")
		return
	}
	hashline := q.Native != nil && q.Native.Hashline
	tools := make([]nodebridge.TurnTool, 0, len(q.Tools))
	for i, n := range q.Tools {
		key := n
		if n == "Edit" && hashline {
			key = turntools.HashlineEditKey
		}
		if n == "run_script" {
			// injectPtcExecutor's tool, over the resolved catalog's tools
			// before it (its siblings), before any gate drops one.
			sib := q.Tools[:i]
			if j := slices.Index(q.Catalog, n); j >= 0 {
				sib = q.Catalog[:j]
			}
			d, ok := turntools.RunScriptDef(sib)
			if !ok {
				c.not("run_script is not as recorded", "tools", "nativeTools")
				return
			}
			tools = append(tools, nodebridge.TurnTool{Name: n, Type: d.Type, Description: *d.Description, InputSchema: d.InputSchema})
			continue
		}
		if def, isMCP := q.MCPDefs[n]; isMCP {
			// G35: an MCP tool Go calls itself (B7's mcpDirect), its entry
			// written from the connections Go holds.
			mode, ok := MCPSafety.Mode(n)
			switch {
			case q.Native == nil:
				c.not("MCP tool "+n+": Node calls it ("+orWhy(q.NativeWhy, "no native inputs")+")", "tools", "nativeTools")
				return
			case !q.Native.Allowed:
				c.not("MCP tool "+n+": Node calls it (mcpDirectAllowed)", "tools", "nativeTools")
				return
			case p.MCPDirect == nil:
				c.not("MCP tool "+n+": no mcpDirect", "tools", "nativeTools")
				return
			case !ok:
				c.not("MCP tool "+n+": no safety mode", "tools", "nativeTools")
				return
			}
			m := *def.MCP
			m.SafetyMode = mode
			def.MCP = &m
			tools = append(tools, def)
			continue
		}
		if _, ok := turntools.Builtin(key); !ok {
			reason := n + " is not a catalog built-in"
			if q.MCPDefsWhy != "" {
				reason += " (MCP: " + q.MCPDefsWhy + ")"
			}
			c.not(reason, "tools", "nativeTools")
			return
		}
		tools = append(tools, nodebridge.TurnTool{Name: n, Builtin: key})
	}
	if q.NativeWhy != "" {
		c.not(q.NativeWhy, "tools", "nativeTools")
		return
	}
	in := *q.Native
	in.Root, in.HostID = "", ""
	if p.WorkspacePath != nil {
		in.Root = *p.WorkspacePath
	}
	if p.WorkspaceHostID != nil {
		in.HostID = *p.WorkspaceHostID
	}
	if !c.Owned["workspacePath"] || !c.Owned["workspaceHostId"] {
		c.not("the workspace is Node's", "tools", "nativeTools")
		return
	}
	in.Catalog = append([]string{}, q.Tools...)
	cfg, _ := BuildNative(in, nil)
	// The blocks BuildNative takes from Node's config when Node has them:
	// those tied to Node's process are left out (lateBlocks), the others
	// keep the tools Node's.
	_, borrowed := BuildNative(in, nativeSentinel)
	var late, early []string
	for _, b := range borrowed {
		if lateBlocks[b] {
			late = append(late, b)
		} else {
			early = append(early, b)
		}
	}
	if len(early) > 0 {
		c.not("Node's "+strings.Join(early, ", "), "tools", "nativeTools")
		return
	}
	c.late = late
	tags := NativeTags(tools, cfg, in.Hashline, in.GOOS)
	for i := range tools {
		tools[i].Native = tags[i]
	}
	p.Tools, p.NativeTools = tools, cfg
	c.own("tools", "nativeTools")
}

// composePersonalGate (G178) is personalGate: Node sends it with the
// tools Go may run (no plugin tool hooks) when the personal agent is Go's.
func composePersonalGate(q *Request, c *Composed) {
	if !c.Owned["nativeTools"] {
		c.not(orWhy(c.Not["nativeTools"], "the tools are Node's"), "personalGate")
		return
	}
	if q.Native == nil {
		c.not("no native inputs", "personalGate")
		return
	}
	if pg := q.Native.PersonalGate; pg != nil {
		v := *pg
		c.P.PersonalGate = &v
	}
	c.own("personalGate")
}

// composeFlags is prepare's flags that follow from Node's gates (its env,
// which Go set), the provider and the model's image output, and the
// history Go read: preparedForWire's compactionArchive, isAcpProvider,
// promptCacheInGo/thoughtSignaturesInGo (and systemWithCache, [] while the
// markers are Go's), aiModelInGo (and useWireSafeBinaryCompactionEstimate,
// left true for the runner), maxOutputTokens (unset while Go works it
// out), compactOutputLimit and uiMessagesForCompaction.
func composeFlags(q *Request, c *Composed) {
	p := c.P
	if q.Compact != nil && q.Compact.WindowWhy == "" && q.Compact.OutputWhy == "" {
		if q.Compact.OutputLimit != nil {
			v := *q.Compact.OutputLimit
			p.CompactOutputLimit = &v
		}
		c.own("compactOutputLimit")
	} else if q.Compact != nil {
		c.not(orWhy(q.Compact.WindowWhy, q.Compact.OutputWhy), "compactOutputLimit")
	}
	if q.MessagesWhy == "" && q.Messages != nil {
		p.UIMessagesForCompaction = jsonx.Marshal(q.Messages)
		c.own("uiMessagesForCompaction")
	} else {
		c.not(orWhy(q.MessagesWhy, "no history section"), "uiMessagesForCompaction")
	}
	envKeys := []string{"compactionArchive", "isAcpProvider", "promptCacheInGo", "thoughtSignaturesInGo", "systemWithCache",
		"aiModelInGo", "useWireSafeBinaryCompactionEstimate", "maxOutputTokens"}
	if q.Native == nil || q.Native.Getenv == nil {
		c.not(orWhy(q.NativeWhy, "no history section"), envKeys...)
		return
	}
	env := q.Native.Getenv
	// os.homedir(): Windows has no HOME, and without the archive's root the
	// turn could not compact mid-turn there (Discord: SongRenShuo).
	homeKey := "HOME"
	if q.Native.GOOS == "windows" {
		homeKey = "USERPROFILE"
	}
	if home := env(homeKey); home != "" {
		p.CompactionArchive = &nodebridge.CompactionArchive{Root: ArchiveRoot(home), Enabled: env("ALMA_COMPACTION_ARCHIVE") != "0"}
		c.own("compactionArchive")
	}
	if env("ALMA_GO_TURN_MAX_OUTPUT_IN_RUNNER") == "1" && c.Owned["maxOutputTokensInGo"] {
		p.MaxOutputTokens = nil
		c.own("maxOutputTokens")
	}
	if !c.Owned["provider"] || p.Provider == nil {
		c.not(orWhy(c.Not["provider"], "no provider"), envKeys...)
		return
	}
	typ := p.Provider.Type
	p.IsAcpProvider = typ == "acp"
	c.own("isAcpProvider")
	if q.Attempt != nil && q.AttemptWhy == "" {
		img := q.Attempt.Val("imageOutput") == true
		geminiImage := typ == "google" && img
		p.ThoughtSignaturesInGo = env("ALMA_GO_TURN_THOUGHT_SIGNATURES") == "1" && geminiImage
		p.PromptCacheInGo = env("ALMA_GO_TURN_PROMPT_CACHE") == "1" && (!geminiImage || p.ThoughtSignaturesInGo)
		c.own("promptCacheInGo", "thoughtSignaturesInGo")
		if p.PromptCacheInGo {
			p.SystemWithCache = json.RawMessage(`[]`)
			c.own("systemWithCache")
		} else {
			c.not("the prompt cache is Node's", "systemWithCache")
		}
	} else {
		c.not(orWhy(q.AttemptWhy, "no image output"), "promptCacheInGo", "thoughtSignaturesInGo", "systemWithCache")
	}
	if typ == "acp" {
		// G279c: the Go server runs the agent; Node builds no model, and
		// the estimate keeps its wire-safe start.
		if q.ACP == nil || env("ALMA_GO_ACP_URL") == "" {
			c.not("an ACP agent Node prepares", "aiModelInGo", "useWireSafeBinaryCompactionEstimate", "acp")
			return
		}
		p.ACP = q.ACP
		p.AIModelInGo, p.UseWireSafeBinaryCompactionEstimate = false, true
		c.own("acp", "aiModelInGo", "useWireSafeBinaryCompactionEstimate")
		return
	}
	p.AIModelInGo = env("ALMA_GO_TURN_AI_MODEL") == "1" && GoTurnProviderType(typ, env) &&
		!(typ == "azure" && p.Provider.BaseURL == "")
	c.own("aiModelInGo")
	if p.AIModelInGo {
		p.UseWireSafeBinaryCompactionEstimate = true // the runner works it out
		c.own("useWireSafeBinaryCompactionEstimate")
	} else {
		c.not("Node's model (sendsNativeToolResultImages)", "useWireSafeBinaryCompactionEstimate")
	}
}

// GoTurnProviderType is APIServer.GO_TURN_PROVIDER_TYPES: the provider
// types whose getAIModel Go reproduces (claude-subscription and copilot only
// while Go owns their tokens, by Node's env).
func GoTurnProviderType(typ string, env func(string) string) bool {
	switch typ {
	case "custom", "openai", "anthropic", "google", "deepseek", "azure", "openrouter", "moonshot", "volcengine",
		"zai-coding-plan", "kimi-coding-plan", "ollama", "cloudflare-ai-gateway", "opencode-go", "aihubmix":
		return true
	case "claude-subscription":
		return env("ALMA_GO_CLAUDE_SUB_URL") != ""
	case "copilot":
		return env("ALMA_GO_COPILOT_URL") != ""
	}
	return false
}

// lateBlocks are the nativeTools blocks tied to Node's process: bash's
// cliDir wrappers live in Node's scratch dir under its pid, ptc is Node's
// run_script session, and task setup is Node's subagent template. A
// composed nativeTools leaves them out; a call that needs one finds its
// block missing and runs in Node (turns/native.go falls back: Bash without
// its block, run_script's Node session, run-setup), so the turn_run is
// whole without them. The compare leaves them out of Node's too
// (composeLate).
var lateBlocks = map[string]bool{"bash": true, "ptc": true, "task setup": true}

// nativeSentinel has every block BuildNative may borrow.
var nativeSentinel = &nodebridge.TurnNativeTools{
	Task:       &nodebridge.TurnNativeTask{Setup: json.RawMessage(`{}`)},
	RunScript:  &nodebridge.TurnNativeRunScript{PTC: &nodebridge.TurnNativePTC{}},
	Skills:     &nodebridge.TurnNativeSkills{},
	ToolSearch: &nodebridge.TurnNativeToolSearch{},
	Remote:     &nodebridge.TurnNativeRemote{},
	Bash:       &nodebridge.TurnNativeBash{},
}

func orWhy(why, d string) string {
	if why != "" {
		return why
	}
	return d
}

// composeKeys is v's top-level keys and their JSON.
func composeKeys(b []byte) (map[string][]byte, bool) {
	var m map[string]json.RawMessage
	if json.Unmarshal(b, &m) != nil {
		return nil, false
	}
	out := make(map[string][]byte, len(m))
	for k, v := range m {
		// Re-marshalled through jsonx so key order and number forms are Go's on both sides.
		x, err := jsonx.Parse(v)
		if err != nil {
			return nil, false
		}
		out[k] = jsonx.Marshal(x)
	}
	return out, true
}

// CompareCompose compares Go's composition with node (Node's turn_run as
// the struct carries it, marshalled before Check adopted anything) key by
// key. Each key Go owns or Node carries yields an Outcome.
func CompareCompose(c *Composed, node []byte) []Outcome {
	goKeys, ok1 := composeKeys(mustMarshal(c.P))
	nodeKeys, ok2 := composeKeys(node)
	if !ok1 || !ok2 {
		return []Outcome{{Part: "turn_run", Why: "not a JSON object"}}
	}
	all := map[string]bool{}
	for k := range goKeys {
		all[k] = true
	}
	for k := range nodeKeys {
		all[k] = true
	}
	for k := range c.Owned {
		all[k] = true
	}
	for k := range c.Not {
		all[k] = true
	}
	keys := make([]string, 0, len(all))
	for k := range all {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var outs []Outcome
	for _, k := range keys {
		if composeSkip[k] {
			continue
		}
		o := Outcome{Part: k}
		nv, nodeHas := nodeKeys[k]
		gv, goHas := goKeys[k]
		if c.Owned[k] {
			nv, gv = composeNorm(c, k, nv), composeNorm(c, k, gv)
		}
		switch {
		case !c.Owned[k]:
			if !nodeHas {
				continue
			}
			o.Why = c.Not[k]
			if o.Why == "" {
				o.Why = "no Go builder"
			}
		case composeGated[k] && !nodeHas:
			continue // Node keeps the part
		case !nodeHas && !goHas:
			o.Agrees = true
		case !nodeHas:
			o.Diff = fmt.Sprintf("go %s, node absent", clipJSON(gv))
		case !goHas:
			o.Diff = fmt.Sprintf("go absent, node %s", clipJSON(nv))
		case !bytes.Equal(gv, nv):
			o.Diff = firstDiff(gv, nv)
		default:
			o.Agrees = true
		}
		outs = append(outs, o)
	}
	return outs
}

// composeGaps are the keys Go did not compose that node leaves out too
// ("<key> (<why>)"): the idle driver, with no turn_run of Node's to go by,
// has to know these are absent in Node's (the dry driver lists them).
func composeGaps(c *Composed, node []byte) []string {
	nodeKeys, ok := composeKeys(node)
	if !ok {
		return nil
	}
	var gaps []string
	for k, why := range c.Not {
		if _, has := nodeKeys[k]; !has && !c.Owned[k] && !composeSkip[k] {
			gaps = append(gaps, k+" ("+why+")")
		}
	}
	sort.Strings(gaps)
	return gaps
}

// composeNorm is a key's JSON as the compare reads it: a clock is any
// number (composeClock), and the late blocks are left out (composeLate).
func composeNorm(c *Composed, k string, b []byte) []byte {
	if b == nil {
		return nil
	}
	return composeLate(c.late, k, composeClock(k, b))
}

// composeClock reads the clocks in a key as "<clock>": turnStartedAtMs and
// the finalize window's perfOffsetMs and generationRequestedAt are each
// side's own clock, so only that both are numbers is compared.
func composeClock(k string, b []byte) []byte {
	switch k {
	case "turnStartedAtMs":
		if v, err := jsonx.Parse(b); err == nil {
			if f, ok := v.(float64); ok && f > 0 {
				return []byte(`"<clock>"`)
			}
		}
	case "finalizeWindow":
		v, err := jsonx.Parse(b)
		o, ok := jsonx.AsObject(v)
		if err != nil || !ok {
			return b
		}
		o = o.Clone()
		for _, f := range []string{"perfOffsetMs", "generationRequestedAt"} {
			if _, ok := o.Val(f).(float64); ok {
				o.Set(f, "<clock>")
			}
		}
		return jsonx.Marshal(o)
	}
	return b
}

// composeLate leaves the late blocks out of nativeTools, and with bash
// late, the Bash kinds' native tags out of tools (Go's, without the block,
// has none; a call runs in Node).
func composeLate(late []string, k string, b []byte) []byte {
	if len(late) == 0 || k != "tools" && k != "nativeTools" {
		return b
	}
	v, err := jsonx.Parse(b)
	if err != nil {
		return b
	}
	is := func(name string) bool { return slices.Contains(late, name) }
	if k == "tools" {
		l, ok := v.([]any)
		if !ok || !is("bash") {
			return b
		}
		out := make([]any, len(l))
		for i, t := range l {
			out[i] = t
			o, ok := jsonx.AsObject(t)
			if !ok {
				continue
			}
			switch o.Val("name") {
			case "Bash", "BashOutput", "KillShell":
				o = o.Clone()
				o.Delete("native")
				out[i] = o
			}
		}
		return jsonx.Marshal(out)
	}
	o, ok := jsonx.AsObject(v)
	if !ok {
		return b
	}
	o = o.Clone()
	if is("bash") {
		o.Delete("bash")
	}
	sub := func(block, field string) {
		x, ok := jsonx.AsObject(o.Val(block))
		if !ok {
			return
		}
		x = x.Clone()
		x.Delete(field)
		o.Set(block, x)
	}
	if is("ptc") {
		sub("runScript", "ptc")
	}
	if is("task setup") {
		sub("task", "setup")
	}
	return jsonx.Marshal(o)
}

func clipJSON(b []byte) string {
	if len(b) > 60 {
		return string(b[:60]) + "…"
	}
	return string(b)
}

func mustMarshal(p *nodebridge.TurnPrepareResponse) []byte {
	b, _ := json.Marshal(p)
	return b
}

// CheckCompose composes q's turn_run and shadows it against node (Node's,
// marshalled before Check), logging each key.
func CheckCompose(q *Request, threadID string, node []byte) []Outcome {
	if q == nil {
		log.Printf("[GoCompose] thread %s: not composed turn_run (no build)", threadID)
		return nil
	}
	c := Compose(q)
	outs := CompareCompose(c, node)
	q.Drive.Gaps = composeGaps(c, node)
	if len(c.late) > 0 {
		log.Printf("[GoCompose] thread %s: nativeTools leaves Node's %s to the call that needs it", threadID, strings.Join(c.late, ", "))
	}
	agree, notc, mm := 0, 0, 0
	for _, o := range outs {
		switch {
		case o.Why != "":
			notc++
			log.Printf("[GoCompose] thread %s: not composed %s (%s)", threadID, o.Part, o.Why)
		case o.Agrees:
			agree++
		default:
			mm++
			log.Printf("[GoCompose] mismatch %s, thread %s: %s", o.Part, threadID, o.Diff)
		}
	}
	log.Printf("[GoCompose] thread %s: %d keys agree, %d not composed, %d mismatches", threadID, agree, notc, mm)
	return outs
}

// composeMayAddAttemptCompletion: usesAttemptCompletion (turns, a "gemini"
// model id) may add AttemptCompletion to Node's initialActiveTools; a
// non-ASCII model id is Node's to lower-case.
func composeMayAddAttemptCompletion(a *jsonx.Object) bool {
	id, _ := a.Val("modelId").(string)
	for i := 0; i < len(id); i++ {
		if id[i] >= 0x80 {
			return true
		}
	}
	return strings.Contains(strings.ToLower(id), "gemini")
}

// composeAttemptInRunner is prepareTurnRequest's attemptCompletionInGo
// gate (request build R6, G278): a Go-driven turn whose catalog has the
// tool already, with active tools set and a request that survives JSON,
// leaves the decision and the tool's push into initialActiveTools to Go's
// runner (applyAttemptCompletionInGo), so the list composed here is the
// one Node sends before that push. The flag is the Node child's
// (ALMA_NODE_TURN_ATTEMPT_COMPLETION=1 and ALMA_NODE_GEN_TOOL_CATALOG=1
// drop it).
func composeAttemptInRunner(q *Request) bool {
	if q.AttemptWhy != "" || q.Attempt == nil || q.ToolsWhy != "" || !slices.Contains(q.Tools, "AttemptCompletion") {
		return false
	}
	if q.Native == nil || q.Native.Getenv == nil || !composeFlag(q.Native.Getenv, "ALMA_GO_TURN_TOOL_CATALOG_IN_RUNNER") {
		return false
	}
	id, ok := q.Attempt.Val("modelId").(string)
	if !ok {
		return false
	}
	for i := 0; i < len(id); i++ {
		if id[i] >= 0x80 {
			return false
		}
	}
	if _, ok := q.Attempt.Val("imageOutput").(bool); !ok {
		return false
	}
	switch q.Attempt.Val("providerType").(type) {
	case nil, string:
		return true
	}
	return false
}

// composeProviderOptions is providerOptionsInGo: the request when Node's
// gate (ALMA_GO_TURN_PROVIDER_OPTIONS_IN_RUNNER, not acp or openrouter,
// turnProviderOptionsGoExact) hands the options to Go's runner.
func composeProviderOptions(q *Request, c *Composed) {
	switch {
	case q.ProvOptsWhy != "" || q.ProvOpts == nil:
		c.not(orWhy(q.ProvOptsWhy, "no history section"), "providerOptionsInGo")
		return
	case q.Native == nil || q.Native.Getenv == nil:
		c.not(orWhy(q.NativeWhy, "no Node env"), "providerOptionsInGo")
		return
	}
	block, _ := jsonx.AsObject(q.ProvOpts.Val("provider"))
	typ := ""
	if block != nil {
		typ, _ = block.Val("type").(string)
	}
	// G279c: an ACP turn Go prepares has its agent's level worked out here
	// (q.ACP.ReasoningEffort), so the runner may build its options too.
	if q.Native.Getenv("ALMA_GO_TURN_PROVIDER_OPTIONS_IN_RUNNER") != "1" || (typ == "acp" && q.ACP == nil) || typ == "openrouter" || !ProviderOptsGoExact(q.ProvOpts) {
		c.not("Node builds the provider options", "providerOptionsInGo")
		return
	}
	c.P.ProviderOptionsInGo = json.RawMessage(jsonx.Marshal(q.ProvOpts))
	c.own("providerOptionsInGo")
}

// ProviderOptsGoExact is turnProviderOptionsGoExact for a request Go built
// (its wireExact types hold by construction): an ASCII model id, no lone
// surrogate (invalid UTF-8 here), no user providerOptions, an opencode-go
// catalog without nulls, and no "__proto__" provider name.
func ProviderOptsGoExact(req *jsonx.Object) bool {
	id, _ := req.Val("modelId").(string)
	for i := 0; i < len(id); i++ {
		if id[i] >= 0x80 {
			return false
		}
	}
	if !utf8.Valid(jsonx.Marshal(req)) {
		return false
	}
	switch u := req.Val("userProviderOptions").(type) {
	case nil:
	case *jsonx.Object:
		if len(u.Keys()) > 0 {
			return false
		}
	default:
		return false
	}
	block, _ := jsonx.AsObject(req.Val("provider"))
	if block == nil {
		return true
	}
	if block.Val("type") == "opencode-go" {
		switch l := block.Val("availableModels").(type) {
		case nil:
		case []any:
			for _, m := range l {
				if m == nil {
					return false
				}
			}
		default:
			return false
		}
	}
	name, _ := block.Val("name").(string)
	return strings.TrimSpace(strings.SplitN(name, ".", 2)[0]) != "__proto__"
}

// composeFlag is `!!GO_BRIDGE_SECRET && process.env[k] === '1'` in Node's env.
func composeFlag(env func(string) string, k string) bool {
	return env("ALMA_GO_BRIDGE_SECRET") != "" && env(k) == "1"
}

// composeURL is Node's `GO_BRIDGE_SECRET && process.env[k]` being set.
func composeURL(env func(string) string, k string) bool {
	return env("ALMA_GO_BRIDGE_SECRET") != "" && env(k) != ""
}

// nodeTailInGo is prepare's systemTailInGo as Node decides it
// (promptCacheInGo && GO_TURN_SYSTEM_PROMPT_IN_RUNNER, a well-formed
// prompt): Go composes the tail whenever it knows it, Node hands it over
// only behind its gate, and the keys read with it follow Node's choice.
func nodeTailInGo(q *Request, c *Composed) bool {
	return c.Owned["systemTailInGo"] && c.P.SystemTailInGo != nil && c.Owned["promptCacheInGo"] && c.P.PromptCacheInGo &&
		q.Native != nil && q.Native.Getenv != nil && composeFlag(q.Native.Getenv, "ALMA_GO_TURN_SYSTEM_PROMPT_IN_RUNNER") &&
		c.Owned["systemPrompt"] && q.Head != nil && utf8.ValidString(q.Head.SystemPrompt)
}

// composeHistory is prepare's R4 handoff (server.ts historyInGo): a
// Go-driven attempt leaves the conversion to Go's runner when Node's gates
// are on (HISTORY_IN_RUNNER, PROVIDER_OPTIONS_IN_RUNNER, CONTEXTS,
// PROMPT_CACHE), the activity part is Go's (G212: the turn contexts Go
// composed carry it; Node's own prepare converts with the recorder on),
// turnHistoryWire takes the
// history and turnHistoryHasNoFilesOrImages holds; a later step that stays
// Node's (the provider options, the turn contexts, the cache markers, a
// Gemini image model's thought signatures: promptCacheInGo implies those)
// converts in Node after all (ensureTurnHistory). modelMessages is then
// [], and providerOptions {} while the options are Go's.
func composeHistory(q *Request, c *Composed) {
	p := c.P
	if c.Owned["providerOptionsInGo"] && q.Native != nil && q.Native.Getenv != nil && composeFlag(q.Native.Getenv, "ALMA_GO_TURN_PROVIDER_OPTIONS_IN_RUNNER") {
		p.ProviderOptions = json.RawMessage(`{}`)
		c.own("providerOptions")
	} else {
		c.not(orWhy(c.Not["providerOptionsInGo"], "Node builds the provider options"), "providerOptions")
	}
	keys := []string{"historyInGo", "modelMessages"}
	if q.Native == nil || q.Native.Getenv == nil {
		c.not(orWhy(q.NativeWhy, "no Node env"), keys...)
		return
	}
	env := q.Native.Getenv
	switch {
	case !composeFlag(env, "ALMA_GO_TURN_HISTORY_IN_RUNNER") || !composeFlag(env, "ALMA_GO_TURN_PROVIDER_OPTIONS_IN_RUNNER") ||
		!composeFlag(env, "ALMA_GO_TURN_CONTEXTS") || !composeFlag(env, "ALMA_GO_TURN_PROMPT_CACHE"):
		c.not("Node converts the history (its gates)", keys...)
		return
	case q.TailWhy != "" || q.Tail == nil:
		c.not(orWhy(q.TailWhy, "the activity recorder not read"), keys...)
		return
	case q.MessagesWhy != "" || q.Messages == nil:
		c.not(orWhy(q.MessagesWhy, "no history section"), keys...)
		return
	case !c.Owned["tools"]:
		// The tool list Go composed is the turn's selectedTools: built-ins,
		// run_script and MCP tools Go calls (whose toModelOutput Go has).
		c.not(orWhy(c.Not["tools"], "tools not composed"), keys...)
		return
	case !c.Owned["providerOptionsInGo"]:
		c.not("Node's provider options: Node converts the history", keys...)
		return
	case !c.Owned["turnContexts"]:
		c.not("Node places the turn contexts: Node converts the history", keys...)
		return
	case !c.Owned["promptCacheInGo"] || !p.PromptCacheInGo:
		c.not(orWhy(c.Not["promptCacheInGo"], "Node places the cache markers: Node converts the history"), keys...)
		return
	case !c.Owned["turnVisionInput"]:
		c.not(orWhy(c.Not["turnVisionInput"], "the vision input is Node's"), keys...)
		return
	case q.GalleryDir == "":
		c.not("no data dir (galleryCacheDir)", keys...)
		return
	}
	readTools, mcpTools, shotTools, why := historyReadTools(q.Messages, q.Tools, q.MCPDefs)
	if why != "" {
		c.not(why, keys...)
		return
	}
	msgs := contextimages.Without(q.Messages, q.ImageExclusions)
	vision := p.TurnVisionInput != nil && *p.TurnVisionInput
	// G247: file parts go only as turnHistoryForGo hands them over.
	filesOn := vision && composeFlag(env, "ALMA_GO_TURN_HISTORY_IMAGES") && composeFlag(env, "ALMA_GO_TURN_HISTORY_FILES") &&
		(p.WorkspaceHostID == nil || *p.WorkspaceHostID == "")
	files, why := historyFiles(msgs, filesOn)
	if why != "" {
		c.not(why, keys...)
		return
	}
	// R4b: images replayed for a model that sees them go with the old-image
	// offload's inputs (turnHistoryForGo); Go's runner offloads.
	// G269: a replayed ChromeRelay screenshot is an image for any model
	// (Node's offload, then its strip), so its history always has them;
	// G270: so is an MCP result's image (getMCPToolSet's toModelOutput does
	// not ask what the model sees).
	images := vision && (len(readTools) > 0 || files) || len(mcpTools) > 0 || len(shotTools) > 0
	if images && !composeFlag(env, "ALMA_GO_TURN_HISTORY_IMAGES") {
		if len(shotTools) > 0 {
			c.not("a replayed screenshot may carry an image: Node converts the history", keys...)
			return
		}
		if len(readTools) > 0 {
			c.not("a replayed Read result may carry an image: Node converts the history", keys...)
			return
		}
		images = false // G35: Go's runner hands an MCP image back to Node
	}
	if images && (q.ImageOffloadAt == nil || q.AttachmentsDir == "") {
		c.not("the old-image offload's inputs not read", keys...)
		return
	}
	w := jsonx.NewObject()
	w.Set("messages", msgs)
	w.Set("readTools", stringsAny(readTools))
	if len(mcpTools) > 0 {
		w.Set("mcpTools", stringsAny(mcpTools)) // G35: Node's wire has none (it converts)
	}
	if len(shotTools) > 0 {
		w.Set("shotTools", stringsAny(shotTools)) // G269: Go's own, as mcpTools
	}
	if p.TurnVisionInput != nil {
		w.Set("visionInput", *p.TurnVisionInput)
	} else {
		w.Set("visionInput", nil)
	}
	w.Set("galleryCacheDir", q.GalleryDir)
	if images {
		w.Set("imageOffloadAt", float64(*q.ImageOffloadAt))
		w.Set("attachmentsDir", q.AttachmentsDir)
	}
	if files {
		w.Set("files", true)
		w.Set("recordAttachments", turnHasFiles(q.Messages))
	}
	b := jsonx.Marshal(w)
	if !utf8.Valid(b) {
		c.not("a lone surrogate: Node converts the history", keys...)
		return
	}
	p.HistoryInGo = json.RawMessage(b)
	p.ModelMessages = json.RawMessage(`[]`)
	c.readTools, c.mcpTools, c.shotTools = readTools, mcpTools, shotTools
	c.historyFiles = files
	c.own(keys...)
}

// historyReadTools is turnHistoryWire's readTools over the turn's tools
// (selectedTools' names) (file parts: historyFiles), or why Go has no
// wire: the replayed tools in their first order whose
// toModelOutput is read.ts's (Read), the MCP tools Go calls (mcpTools) and
// the screenshot built-ins (shotTools, G269: BrowserScreenshot,
// ChromeRelayScreenshot); a tool that is not a catalog built-in keeps the
// conversion Node's.
func isHistoryShotBuiltin(name string) bool {
	return name == "BrowserScreenshot" || name == "ChromeRelayScreenshot" || name == "Screenshot"
}

func isMCPResourceTool(name string, def nodebridge.TurnTool, hasMCP bool) bool {
	return (hasMCP && def.MCP != nil && def.MCP.Resource != "") || name == "mcp_read_resource" || name == "mcp_list_resources"
}

func historyReadTools(msgs []any, tools []string, mcp map[string]nodebridge.TurnTool) (readTools, mcpTools, shotTools []string, why string) {
	if tools == nil {
		return nil, nil, nil, "no turn_tools"
	}
	readTools = []string{}
	seen := map[string]bool{}
	seenMCP := map[string]bool{}
	for _, m := range msgs {
		mo, ok := jsonx.AsObject(m)
		if !ok {
			return nil, nil, nil, "a message that is not an object"
		}
		parts, ok := mo.Val("parts").([]any)
		if !ok {
			continue
		}
		for _, part := range parts {
			po, ok := jsonx.AsObject(part)
			if !ok {
				return nil, nil, nil, "a part that is not an object"
			}
			typ, _ := po.Val("type").(string)
			var name any
			switch {
			case typ == "file" || typ == "reasoning-file":
				continue // historyFiles (G247)
			case strings.HasPrefix(typ, "tool-"):
				name = strings.TrimPrefix(typ, "tool-")
			case typ == "dynamic-tool":
				name = po.Val("toolName")
			default:
				continue
			}
			n, ok := name.(string)
			if !ok {
				return nil, nil, nil, "a dynamic tool without a name"
			}
			selected := slices.Contains(tools, n)
			def, hasMCP := mcp[n]
			isMCP := selected && hasMCP && def.MCP != nil && def.MCP.Resource == ""
			hasBin := mcpOutputHasBinary(po.Val("output"))
			if isMCP && !historyMCPBinaryInGo() && hasBin {
				// getMCPToolSet's toModelOutput makes it a file part (G270:
				// Go's runner offloads and strips it as Node does).
				return nil, nil, nil, "a replayed " + n + " result with an image, audio or blob: Node converts the history"
			}
			isBuiltinImage := !hasMCP && (n == "Read" || isHistoryShotBuiltin(n))
			// An unselected historical MCP tool carrying binary content (e.g.
			// Lead mode, __auto__ omission, or disconnected server) must still
			// convert via mcpModelOutput instead of JSON-stringifying base64
			// into the prompt. Checked before seen[n] so a later binary call of
			// an already-seen tool is never missed.
			if !selected && !isBuiltinImage && !isMCPResourceTool(n, def, hasMCP) && hasBin {
				if !historyMCPBinaryInGo() {
					return nil, nil, nil, "a replayed " + n + " result with an image, audio or blob: Node converts the history"
				}
				if !seenMCP[n] {
					seenMCP[n] = true
					mcpTools = append(mcpTools, n)
				}
				continue
			}
			if seen[n] {
				continue
			}
			seen[n] = true
			if !selected {
				// Replayed built-in image tools still convert via their own
				// toModelOutput even when omitted from this turn's selected
				// tools (e.g. Lead mode strips Read; __auto__ omits unused
				// tools), preventing rehydrated image_base64 from leaking as
				// raw JSON text.
				if !hasMCP {
					switch n {
					case "Read":
						readTools = append(readTools, n)
					case "BrowserScreenshot", "ChromeRelayScreenshot", "Screenshot":
						if !historyShotsInGo() {
							return nil, nil, nil, "a replayed " + n + " result: its toModelOutput is Node's"
						}
						shotTools = append(shotTools, n)
					}
				}
				continue
			}
			switch n {
			case "Read":
				if !hasMCP {
					readTools = append(readTools, n)
					continue
				}
			case "BrowserScreenshot", "ChromeRelayScreenshot":
				if hasMCP || !historyShotsInGo() {
					return nil, nil, nil, "a replayed " + n + " result: its toModelOutput is Node's"
				}
				if _, ok := turntools.Builtin(n); !ok {
					return nil, nil, nil, "a replayed " + n + " result: not a catalog built-in"
				}
				shotTools = append(shotTools, n)
				continue
			case "Screenshot":
				if hasMCP || !historyShotsInGo() {
					return nil, nil, nil, "a replayed " + n + " result: its toModelOutput is Node's"
				}
				shotTools = append(shotTools, n)
				continue
			}
			if isMCP {
				if !seenMCP[n] {
					seenMCP[n] = true
					mcpTools = append(mcpTools, n)
				}
				continue
			}
			if hasMCP && def.MCP != nil && def.MCP.Resource != "" {
				continue // the resource tools have no toModelOutput
			}
			if _, ok := turntools.Builtin(n); !ok && n != "run_script" {
				return nil, nil, nil, "a replayed " + n + " result: not a catalog built-in"
			}
		}
	}
	return readTools, mcpTools, shotTools, ""
}

// historyShotsInGo is G269's kill switch (ALMA_NODE_HISTORY_SHOTS=1).
func historyShotsInGo() bool { return os.Getenv("ALMA_NODE_HISTORY_SHOTS") != "1" }

// historyMCPBinaryInGo is G270's kill switch (ALMA_NODE_HISTORY_MCP_BINARY=1):
// a replayed MCP result with an image, audio or blob is converted in Go.
func historyMCPBinaryInGo() bool { return os.Getenv("ALMA_NODE_HISTORY_MCP_BINARY") != "1" }

// mcpOutputHasBinary reports an MCP result whose content has an image or
// audio item, or a resource with a blob.
func mcpOutputHasBinary(output any) bool {
	o, ok := jsonx.AsObject(output)
	if !ok {
		return false
	}
	content, _ := o.Val("content").([]any)
	for _, item := range content {
		c, ok := jsonx.AsObject(item)
		if !ok {
			continue
		}
		switch c.Val("type") {
		case "image", "audio":
			return true
		case "resource":
			if r, ok := jsonx.AsObject(c.Val("resource")); ok && r.Has("blob") {
				return true
			}
		}
	}
	return false
}

// composePresend is prepare's R7a handoff (presendInGo): the pre-send
// compaction's wire, when auto compaction runs for the turn, the history
// is Go's with no Read to replay, Node's gates and goPresendSpec's hold,
// and the model is not ephemeral (a send Go entered never is). With auto
// compaction off (or no window) prepare has none: composed absent.
func composePresend(q *Request, c *Composed) {
	p := c.P
	k := "presendInGo"
	switch {
	case q.Compact == nil || q.Compact.SettingsWhy != "" || q.Compact.WindowWhy != "":
		c.not("auto compact settings or window not built", k)
		return
	case q.ACP != nil && !agentprofile.ForCommand(q.ACP.Config.Command, q.ACP.AcpCommand).AutoCompact:
		c.own(k) // agent owns its own compaction: no Alma pre-send compaction
		return
	case q.Compact.Settings == nil || !jsonx.Truthy(q.Compact.Settings.Val("enabled")) || q.Compact.Window == nil || !(*q.Compact.Window > 0):
		c.own(k) // no pre-send compaction
		return
	case !c.Owned["historyInGo"]:
		c.not(orWhy(c.Not["historyInGo"], "the history is Node's"), k)
		return
	case c.historyFiles && !presendFilesInGo(q):
		// G247: server.ts left a history with files its own pre-send; G333
		// hands it to Go's runner as any other (ALMA_NODE_PRESEND_FILES=1).
		c.not("a history with files: Node's pre-send compaction", k)
		return
	case len(c.readTools)+len(c.mcpTools)+len(c.shotTools) > 0 && (q.Native == nil || q.Native.Getenv == nil || !composeFlag(q.Native.Getenv, "ALMA_GO_TURN_PRESEND_READ")):
		// G215/G216/G269: the decision, the compaction and the conversion
		// after it read replayed Read, MCP and screenshot results as Node's do.
		switch {
		case len(c.readTools) > 0:
			c.not("a Read result to replay: Node compacts before it converts", k)
		case len(c.shotTools) > 0:
			c.not("a screenshot result to replay: Node compacts before it converts", k)
		default:
			c.not("an MCP result to replay: Node compacts before it converts", k)
		}
		return
	case !c.Owned["initialActiveTools"]:
		// toolDefinitionTokens prices the active tools only.
		c.not(orWhy(c.Not["initialActiveTools"], "the active tools are Node's"), k)
		return
	case q.Entered == nil:
		c.not("not a send Go entered (the ephemeral model is Node's to know)", k)
		return
	}
	env := q.Native.Getenv
	if !composeFlag(env, "ALMA_GO_TURN_PRESEND_COMPACT_IN_RUNNER") || !composeFlag(env, "ALMA_GO_TURN_SYSTEM_PROMPT_IN_RUNNER") ||
		env("ALMA_GO_TURNS") != "1" || env("ALMA_NODE_COMPACT_TURNSTART") == "1" || env("ALMA_NODE_COMPACT") == "1" ||
		!composeURL(env, "ALMA_GO_TURN_COMPACT_DECIDE_URL") || !composeURL(env, "ALMA_GO_COMPACT_PERSIST_URL") {
		c.not("Node runs the pre-send compaction (its gates)", k)
		return
	}
	if q.Presend != nil && q.Presend.Summary == nil {
		c.not(orWhy(q.Presend.SummaryWhy, "no summary model"), k)
		return
	}
	node := jsonx.NewObject()
	node.Set("decide", jsonx.NewObject())
	w, borrows, why := buildPresend(q, p, node)
	switch {
	case w == nil:
		c.not(why, k)
		return
	case len(borrows) > 0:
		c.not("Node's "+borrows[0].field+" ("+borrows[0].why+")", k)
		return
	}
	b := jsonx.Marshal(w)
	if !utf8.Valid(b) {
		c.not("a lone surrogate: Node compacts", k)
		return
	}
	p.PresendInGo = json.RawMessage(b)
	c.own(k)
}

// presendFilesInGo: G333 is on — Go's runner runs the pre-send compaction
// of a history with files (the decision and the compaction were Go's
// already; Node only ran them before its conversion, as Go's runner runs
// them before its own).
func presendFilesInGo(q *Request) bool {
	return q.Native == nil || q.Native.Getenv == nil || q.Native.Getenv("ALMA_NODE_PRESEND_FILES") != "1"
}

// PresendDecide is turns.DecideTurnStartCompaction's shouldCompact (set by
// package turns, which imports this one); nil: Go cannot decide.
var PresendDecide func(in *jsonx.Object) (bool, error)

// presendHistoryKeys are prepare's keys that carry the history after its
// pre-send compaction (presendRefresh: uiMessagesForCompaction, the
// conversion and historyInGo are redone over the compacted messages, and
// presendInto gives turnContextsInGo the compacted history's userIds — a
// truncation notice's id among them since 1f2767b87 keeps recent turns).
var presendHistoryKeys = []string{"uiMessagesForCompaction", "historyInGo", "modelMessages", "turnContexts"}

// composePresendRewrite: with the pre-send compaction Node's (presendInGo
// not composed while auto compaction runs), prepare compacts before it
// saves uiMessagesForCompaction and converts the history, so a turn that
// compacts carries the compacted messages (a summary or truncation notice
// and what was kept), not the history Go read. Go decides as Node does
// (decideTurnStartCompaction over Go's wire and history); a turn that
// compacts, or one Go cannot decide, leaves those keys Node's. With
// presendInGo Go's (or no pre-send compaction) prepare keeps the history.
func composePresendRewrite(q *Request, c *Composed) {
	if c.Owned["presendInGo"] {
		return
	}
	var keys []string
	for _, k := range presendHistoryKeys {
		if c.Owned[k] {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return
	}
	if why := presendRewrites(q, c); why != "" {
		c.disown(why, keys...)
	}
}

// presendRewrites is why Node's pre-send compaction may rewrite the
// history ("" when Go's decision says it does not compact).
func presendRewrites(q *Request, c *Composed) string {
	const may = "Node's pre-send compaction may rewrite the history"
	if PresendDecide == nil {
		return may + " (no decide in Go)"
	}
	node := jsonx.NewObject()
	node.Set("decide", jsonx.NewObject())
	w, borrows, why := buildPresend(q, c.P, node)
	if w == nil {
		return may + " (" + why + ")"
	}
	for _, b := range borrows {
		if strings.HasPrefix(b.field, "decide.") {
			return may + " (Node's " + b.field + ": " + b.why + ")"
		}
	}
	d, ok := jsonx.AsObject(w.Val("decide"))
	if !ok {
		return may + " (no decide block)"
	}
	d = d.Clone()
	d.Set("messages", contextimages.Without(q.Messages, q.ImageExclusions))
	should, err := PresendDecide(d)
	switch {
	case err != nil:
		return may + " (Go cannot decide)"
	case should:
		return "Node's pre-send compaction compacts the history"
	}
	return ""
}

// composeThinkingLedger is prepare's thinkingLedger (R5, the system tail
// Go's): thinkingBindingLedger.entries of the history's signatures. With
// none it is empty whatever Node's ledger holds; else it is Node's memory.
func composeThinkingLedger(q *Request, c *Composed) {
	k := "thinkingLedger"
	switch {
	case !nodeTailInGo(q, c):
		c.not("the system tail is Node's (staleThinkingSignatures)", k)
		return
	case !c.Owned["historyInGo"]:
		c.not("Node converts the history: the signatures are its model messages'", k)
		return
	case !c.Owned["uiMessagesForCompaction"]:
		c.not(orWhy(c.Not["uiMessagesForCompaction"], "uiMessagesForCompaction not composed"), k)
		return
	case len(UIThinkingSignatures(q.Messages)) > 0 && !idleThinkingInGo(q):
		c.not("Node's in-memory ledger", k)
		return
	}
	// No signatures, or no Node to hold any: a woken Node answers a Go
	// turn with its own entries only (it pulls Go's for its own turns), and
	// a new process has none. Go's runner checks goThinkingLedger as well.
	c.P.ThinkingLedger = &nodebridge.ThinkingLedgerEntries{Invalid: []string{}, Recorded: map[string]string{}}
	c.own(k)
}

// idleThinkingInGo: G334 — with no Node process the ledger Node would
// answer is empty (ALMA_NODE_IDLE_THINKING=1 leaves it to a woken Node).
func idleThinkingInGo(q *Request) bool {
	return q.NodeLedgerGone && (q.Native == nil || q.Native.Getenv == nil || q.Native.Getenv("ALMA_NODE_IDLE_THINKING") != "1")
}

// UIThinkingSignatures is thinkingBinding.ts's signaturesInUIMessages.
func UIThinkingSignatures(msgs []any) []string {
	out := []string{}
	for _, m := range msgs {
		o, ok := jsonx.AsObject(m)
		if !ok {
			continue
		}
		parts, _ := o.Val("parts").([]any)
		for _, part := range parts {
			if s := ThinkingSignatureOf(part); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

// ThinkingSignatureOf is thinkingBinding.ts's thinkingSignatureOf.
func ThinkingSignatureOf(part any) string {
	p, ok := jsonx.AsObject(part)
	if !ok || p.Val("type") != "reasoning" {
		return ""
	}
	for _, key := range []string{"providerOptions", "providerMetadata"} {
		po, _ := jsonx.AsObject(p.Val(key))
		if po == nil {
			continue
		}
		a, _ := jsonx.AsObject(po.Val("anthropic"))
		if a == nil {
			continue
		}
		if s, ok := a.Val("signature").(string); ok && s != "" {
			return s
		}
		if s, ok := a.Val("redactedData").(string); ok && s != "" {
			return s
		}
	}
	return ""
}

// composeOverhead is compactOverheadForWire: the head's estimate, the
// overhead prepare remembers (that plus the active tools' definitions) and
// each tool priced, over the tools Go composed. The system tail must be
// Go's: else Node's prompt carries it.
func composeOverhead(q *Request, c *Composed) {
	p := c.P
	k := "compactOverhead"
	switch {
	case !c.Owned["tools"]:
		c.not(orWhy(c.Not["tools"], "tools not composed"), k)
		return
	case !c.Owned["systemPrompt"] || q.Head == nil:
		c.not(orWhy(c.Not["systemPrompt"], "head not composed"), k)
		return
	case !nodeTailInGo(q, c):
		c.not("the system tail is Node's", k)
		return
	case !c.Owned["initialActiveTools"]:
		c.not(orWhy(c.Not["initialActiveTools"], "initialActiveTools not composed"), k)
		return
	}
	tdt, why := goToolDefinitionTokens(q, p)
	if why != "" {
		c.not(why, k)
		return
	}
	if goACPNoTools(p) { // G419: no selectedTools, tools null
		sys := float64(acpsession.EstimateTokens(q.Head.SystemPrompt))
		rem := sys + tdt
		p.CompactOverhead = &nodebridge.CompactOverhead{SystemPromptTokens: sys, Remembered: &rem}
		c.own(k)
		return
	}
	entries, why := PriceTools(mcpKnown(q, p.Tools))
	if entries == nil {
		c.not(why, k)
		return
	}
	tools := make([][]any, len(entries))
	for i, e := range entries {
		tools[i] = []any{e.Name, float64(e.Units), float64(e.CJK)}
	}
	sys := float64(acpsession.EstimateTokens(q.Head.SystemPrompt))
	rem := sys + tdt
	p.CompactOverhead = &nodebridge.CompactOverhead{SystemPromptTokens: sys, Remembered: &rem, Tools: &tools}
	c.own(k)
}

// composeFinalizeWindow is the begin's finalizeWindow (beginIngredients),
// sent while Node's stop gate is Go's (ALMA_GO_TURN_STOP_GATE_URL): Go's
// clocks (perfOffsetMs 0: Go's clock is the epoch's, which its runner
// restamps where the stream starts) and postGenSelections over the
// composed keys, skills and memories.
func composeFinalizeWindow(q *Request, c *Composed) {
	k := "finalizeWindow"
	switch {
	case q.Native == nil || q.Native.Getenv == nil:
		c.not(orWhy(q.NativeWhy, "no Node env"), k)
		return
	case !composeURL(q.Native.Getenv, "ALMA_GO_TURN_STOP_GATE_URL"):
		c.not("Node's stop gate (finalize is Node's)", k)
		return
	}
	for _, x := range []string{"effectiveToolKeys", "effectiveSkillIds", "autoSkillPicks", "usedMemories"} {
		if !c.Owned[x] {
			c.not(orWhy(c.Not[x], x+" not composed"), k)
			return
		}
	}
	name := q.SkillName
	if name == nil {
		if len(c.P.EffectiveSkillIDs) > 0 {
			c.not("skill names are Node's", k)
			return
		}
		name = func(string) string { return "" }
	}
	auto := q.Auto && c.P.EffectiveToolKeys != nil
	sel := BuildSelections(c.P.EffectiveToolKeys, auto, c.P.EffectiveSkillIDs, c.P.AutoSkillPicks, name, q.Memories)
	perf, gen := 0.0, float64(time.Now().UnixMicro())/1000
	c.P.FinalizeWindow = &nodebridge.TurnFinalizeResponse{PerfOffsetMs: &perf, GenerationRequestedAt: &gen, Selections: json.RawMessage(jsonx.Marshal(sel))}
	c.own(k)
}
