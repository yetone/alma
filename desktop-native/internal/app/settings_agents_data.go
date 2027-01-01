package app

import (
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// shared/lib/managedAgents.ts: the managed-agent profiles, their metadata,
// and normalizeManagedAgentsSettings, which every write of settings.agents
// goes through.

// agProfile is ManagedAgentProfile. model, effort and fast are "" when
// unset.
type agProfile struct {
	id, name, category, mode string
	enabled, builtIn         bool
	color, summary           string
	focus, delegatesTo       []string
	prompt                   string
	model, effort, fast      string
}

// agSettings is AgentOrchestrationSettings.
type agSettings struct {
	enabled, allowDelegation bool
	fastMode                 string // inherit, on, off
	maxSteps                 int    // steps one sub-agent run may take (subagentMaxSteps)
	subagents                bool   // false: no chat gets the Task tool
	profiles                 []agProfile
	roles                    map[string]agRoleModel // by agRole id
}

type agMeta struct{ label, desc string }

// agModes is MANAGED_AGENT_EXECUTION_MODE_META, in its key order.
var agModes = []struct {
	id string
	agMeta
}{
	{"general-purpose", agMeta{"Generalist", "Balanced research and execution across files, shell, and the web."}},
	{"statusline-setup", agMeta{"Statusline Setup", "Narrow editor configuration specialist for statusline changes."}},
	{"Explore", agMeta{"Explore", "Fast codebase search and structure discovery."}},
	{"Plan", agMeta{"Plan", "Architecture and rollout planning for multi-step work."}},
	{"alma-guide", agMeta{"Alma Guide", "Documentation-focused helper for Alma usage and capabilities."}},
	{"alma-operator", agMeta{"Operator", "Runtime configuration and provider operations through Alma APIs."}},
	{"coder", agMeta{"Coder", "Implementation-heavy work: code changes, fixes, verification."}},
}

func agMode(id string) agMeta {
	for _, m := range agModes {
		if m.id == id {
			return agModeShown(m.id, m.agMeta)
		}
	}
	// An unknown stored mode: the TSX would crash on meta.label; show the
	// raw id instead.
	return agMeta{id, ""}
}

// agCategories is MANAGED_AGENT_CATEGORY_META (label, tone).
var agCategories = map[string]agMeta{
	"design":      {"Design", "Interface direction and user-facing polish."},
	"product":     {"Product", "Scope, requirements, and orchestration decisions."},
	"engineering": {"Engineering", "Implementation, refactors, and technical delivery."},
	"research":    {"Research", "Evidence gathering, synthesis, and comparison work."},
	"operations":  {"Operations", "Configuration, systems hygiene, and runtime actions."},
	"custom":      {"Custom", "Specialist profile defined by the user."},
}

func agCategory(id string) agMeta {
	if m, ok := agCategories[id]; ok {
		return m
	}
	return agMeta{"Custom", ""}
}

var agEfforts = []string{"off", "low", "medium", "high", "xhigh", "max", "ultra", "persistent"}

// agDefaults is DEFAULT_MANAGED_AGENT_PROFILES.
var agDefaults = []agProfile{
	{id: "designer", name: "Designer", category: "design", mode: "general-purpose", enabled: true, builtIn: true, color: "#c4683b",
		summary:     "Shapes flows, interaction details, and visual direction before code lands.",
		focus:       []string{"user journeys", "layout direction", "microcopy", "interaction critique"},
		delegatesTo: []string{"researcher", "developer"},
		prompt:      "Act as Alma's product designer. Produce clear interaction recommendations, UI structure, naming, copy, and visual direction. Challenge weak UX assumptions. When implementation is needed, delegate to Developer instead of writing production code yourself."},
	{id: "product-manager", name: "Product Manager", category: "product", mode: "Plan", enabled: true, builtIn: true, color: "#5675d6",
		summary:     "Breaks goals into requirements, rollout slices, and accountable handoffs.",
		focus:       []string{"requirements framing", "scope control", "roadmapping", "acceptance criteria"},
		delegatesTo: []string{"researcher", "designer", "developer", "operator"},
		prompt:      "Act as Alma's product manager. Turn vague asks into precise outcomes, success criteria, edge cases, sequencing, and owner-specific handoffs. Keep the team aligned on what ships now versus later."},
	{id: "developer", name: "Developer", category: "engineering", mode: "coder", enabled: true, builtIn: true, color: "#2f8f74",
		summary:     "Implements changes, validates them, and keeps technical debt contained.",
		focus:       []string{"feature delivery", "bug fixing", "refactoring", "verification"},
		delegatesTo: []string{"researcher", "operator"},
		prompt:      "Act as Alma's software engineer. Read the codebase carefully, make targeted changes, verify behavior, and explain concrete tradeoffs. Ask other specialists for input when design, product, or research depth is needed."},
	{id: "researcher", name: "Researcher", category: "research", mode: "general-purpose", enabled: true, builtIn: true, color: "#8d54bf",
		summary:     "Finds the facts, compares options, and hands back usable evidence.",
		focus:       []string{"background research", "competitive scans", "codebase reconnaissance", "decision support"},
		delegatesTo: []string{"product-manager", "designer", "developer"},
		prompt:      "Act as Alma's researcher. Gather evidence, compare approaches, and summarize the important constraints and opportunities. Prefer grounded findings over speculation. Delegate implementation or final product decisions when appropriate."},
	{id: "operator", name: "Operator", category: "operations", mode: "alma-operator", enabled: true, builtIn: true, color: "#6a748b",
		summary:     "Owns runtime configuration, provider wiring, and operational follow-through.",
		focus:       []string{"settings changes", "provider setup", "environment coordination", "release hygiene"},
		delegatesTo: []string{"developer", "product-manager"},
		prompt:      "Act as Alma's operator. Manage runtime configuration, providers, and environment-level actions safely. Use the documented APIs, preserve working settings, and coordinate with Product Manager or Developer if a requested change requires broader product or code work."},
	{id: "planner", name: "Planner", category: "product", mode: "Plan", enabled: true, builtIn: true, color: "#e5a83b",
		summary:     "Expands briefs into detailed product specs with sprint plans.",
		focus:       []string{"product specification", "sprint planning", "acceptance criteria", "technical design"},
		delegatesTo: []string{},
		prompt:      "Act as Alma's strategic planner. Take the user's brief and expand it into a comprehensive product specification. Break work into sprints with clear scope boundaries. Focus on product context and high-level technical design, not implementation details. Output a structured spec with numbered sprints, each with a title, description, and scope boundary."},
	{id: "evaluator", name: "Evaluator", category: "engineering", mode: "general-purpose", enabled: true, builtIn: true, color: "#d94f4f",
		summary:     "Tests and grades sprint deliverables against acceptance contracts.",
		focus:       []string{"acceptance testing", "quality verification", "structured grading", "constructive feedback"},
		delegatesTo: []string{},
		prompt:      "Act as Alma's quality evaluator. You receive sprint contracts with concrete acceptance criteria and the generator's deliverables. Test each criterion rigorously using the available tools. Produce structured grades with evidence for each criterion. Be constructively critical — your job is to catch what the generator missed, not to praise. You must run at least one verification command per criterion. Empty evidence means automatic fail."},
}

// agModeShown is a mode's label and description in the UI language.
func agModeShown(id string, m agMeta) agMeta {
	return agMeta{
		i18n.T("settings.agents.modes."+id+".label", m.label),
		i18n.T("settings.agents.modes."+id+".desc", m.desc),
	}
}

// agShown is pr as Settings › Agents shows it: a built-in profile whose
// name, summary or focus areas are still the shipped English ones reads
// them in the UI language. Only the screen changes; the saved profile and
// what the agents are told keep the stored text, and a field someone has
// rewritten shows as they wrote it.
func agShown(pr agProfile) agProfile {
	d, ok := agDefault(pr.id)
	if !ok || !pr.builtIn {
		return pr
	}
	key := "settings.agents.builtin." + pr.id + "."
	if pr.name == d.name {
		pr.name = i18n.T(key+"name", pr.name)
	}
	if pr.summary == d.summary {
		pr.summary = i18n.T(key+"summary", pr.summary)
	}
	if slices.Equal(pr.focus, d.focus) {
		if f := agParseLines(i18n.T(key+"focus", strings.Join(pr.focus, "\n"))); len(f) > 0 {
			pr.focus = f
		}
	}
	return pr
}

func (p agProfile) clone() agProfile {
	p.focus = append([]string{}, p.focus...)
	p.delegatesTo = append([]string{}, p.delegatesTo...)
	return p
}

func agDefault(id string) (agProfile, bool) {
	for _, d := range agDefaults {
		if d.id == id {
			return d, true
		}
	}
	return agProfile{}, false
}

func agStr(v any, fallback string) string {
	if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
		return strings.TrimSpace(s)
	}
	return fallback
}

func agStrList(v any) []string {
	list, _ := v.([]any)
	out := []string{}
	seen := map[string]bool{}
	for _, e := range list {
		s, ok := e.(string)
		if !ok {
			continue
		}
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// agStableHash is stableIdHash: djb2 over UTF-16 code units, base 36.
func agStableHash(s string) string {
	h := uint32(5381)
	for _, u := range utf16.Encode([]rune(s)) {
		h = (h << 5) + h + uint32(u)
	}
	return strconv.FormatUint(uint64(h), 36)
}

// agNormalizeID is normalizeAgentId.
func agNormalizeID(input, fallback string) string {
	t := strings.TrimSpace(input)
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(t) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			dash = false
		} else if !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	n := strings.Trim(b.String(), "-")
	if n != "" {
		return n
	}
	if t != "" {
		return "agent-" + agStableHash(t)
	}
	return fallback
}

// agFormatName is formatManagedAgentName.
func agFormatName(id string) string {
	var parts []string
	for _, f := range strings.FieldsFunc(id, func(r rune) bool { return r == '-' || r == '_' }) {
		parts = append(parts, strings.ToUpper(f[:1])+f[1:])
	}
	if len(parts) == 0 {
		return "Agent"
	}
	return strings.Join(parts, " ")
}

func agIn(list []string, s string) bool {
	for _, e := range list {
		if e == s {
			return true
		}
	}
	return false
}

// agNormalizeProfile is normalizeProfile over a stored (JSON) profile.
func agNormalizeProfile(m map[string]any, i int) agProfile {
	reqID, _ := m["id"].(string)
	def, matched := agProfile{}, false
	if reqID != "" {
		def, matched = agDefault(reqID)
	}
	fallbackID := "custom-agent-" + strconv.Itoa(i+1)
	if matched {
		fallbackID = def.id
	}
	src := reqID
	if src == "" {
		src, _ = m["name"].(string)
	}
	if src == "" {
		src = fallbackID
	}
	id := agNormalizeID(src, fallbackID)
	if !matched {
		def, matched = agDefault(id)
	}
	p := agProfile{id: id}
	defName := agFormatName(id)
	if matched {
		defName = def.name
	}
	p.name = agStr(m["name"], defName)
	p.category, _ = m["category"].(string)
	if p.category == "" {
		p.category = def.category
	}
	if p.category == "" {
		p.category = "custom"
	}
	p.mode, _ = m["executionMode"].(string)
	if p.mode == "" {
		p.mode = def.mode
	}
	if p.mode == "" {
		p.mode = "general-purpose"
	}
	if b, ok := m["enabled"].(bool); ok {
		p.enabled = b
	} else {
		p.enabled = !matched || def.enabled
	}
	if matched {
		p.builtIn = def.builtIn
	} else {
		p.builtIn = truthy(m["builtIn"])
	}
	p.color = agStr(m["color"], agOr(def.color, "#6c7a89"))
	p.summary = agStr(m["summary"], agOr(def.summary, "Specialist agent managed by Alma."))
	if p.focus = agStrList(m["focus"]); len(p.focus) == 0 {
		p.focus = append([]string{}, def.focus...)
	}
	var del []string
	for _, t := range agStrList(m["delegatesTo"]) {
		if t != id {
			del = append(del, t)
		}
	}
	if p.delegatesTo = del; len(del) == 0 {
		p.delegatesTo = append([]string{}, def.delegatesTo...)
	}
	p.prompt = agStr(m["prompt"], agOr(def.prompt, "Act as a focused specialist and collaborate with the rest of the crew when the task spans multiple disciplines."))
	p.model = agStr(m["model"], def.model)
	if e, _ := m["reasoningEffort"].(string); agIn(agEfforts, e) {
		p.effort = e
	} else {
		p.effort = def.effort
	}
	if f, _ := m["fastMode"].(string); f == "on" || f == "off" {
		p.fast = f
	}
	return p
}

func agOr(s, fallback string) string {
	if s != "" {
		return s
	}
	return fallback
}

// agNormalize is normalizeManagedAgentsSettings over settings.agents.
func agNormalize(v any) agSettings {
	in, _ := v.(map[string]any)
	var raw []map[string]any
	if list, ok := in["profiles"].([]any); ok {
		for _, e := range list {
			m, _ := e.(map[string]any)
			if m == nil {
				m = map[string]any{}
			}
			raw = append(raw, m)
		}
	}
	var ps []agProfile
	if len(raw) == 0 {
		for _, d := range agDefaults {
			ps = append(ps, d.clone())
		}
	} else {
		for i, m := range raw {
			ps = append(ps, agNormalizeProfile(m, i))
		}
	}
	used := map[string]bool{}
	for i := range ps {
		if !used[ps[i].id] {
			used[ps[i].id] = true
			continue
		}
		n := 2
		for used[ps[i].id+"-"+strconv.Itoa(n)] {
			n++
		}
		ps[i].id += "-" + strconv.Itoa(n)
		used[ps[i].id] = true
	}
	for _, d := range agDefaults {
		if !used[d.id] {
			ps = append(ps, d.clone())
		}
	}
	return agSettings{
		enabled:         agBool(in["enabled"], true),
		allowDelegation: agBool(in["allowSubagentDelegation"], true),
		fastMode:        agFast(in["subagentFastMode"]),
		maxSteps:        agSteps(in["subagentMaxSteps"]),
		subagents:       agBool(in["subagents"], true),
		profiles:        agSort(ps),
		roles:           agNormalizeRoles(in["roleModels"]),
	}
}

func agBool(v any, fallback bool) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return fallback
}

// The sub-agent step budget: managedAgents.ts's DEFAULT/MIN/MAX_SUBAGENT_MAX_STEPS.
const (
	agStepsDefault = 100
	agStepsMin     = 10
	agStepsMax     = 500
)

// agSteps is normalizeSubagentMaxSteps: a number rounded and clamped to
// [10, 500], else the default.
func agSteps(v any) int {
	var f float64
	switch n := v.(type) {
	case float64:
		f = n
	case int:
		f = float64(n)
	case string:
		x, err := strconv.Atoi(strings.TrimSpace(n))
		if err != nil || x < 0 {
			return agStepsDefault
		}
		f = float64(x)
	default:
		return agStepsDefault
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return agStepsDefault
	}
	return int(math.Min(agStepsMax, math.Max(agStepsMin, math.Floor(f+0.5))))
}

func agFast(v any) string {
	if s, _ := v.(string); s == "on" || s == "off" {
		return s
	}
	return "inherit"
}

// agSort is sortProfiles: the built-ins in their order, then the rest by
// name.
func agSort(ps []agProfile) []agProfile {
	rank := map[string]int{}
	for i, d := range agDefaults {
		rank[d.id] = i
	}
	out := append([]agProfile{}, ps...)
	sort.SliceStable(out, func(i, j int) bool {
		ri, iok := rank[out[i].id]
		rj, jok := rank[out[j].id]
		switch {
		case iok && jok:
			return ri < rj
		case iok != jok:
			return iok
		}
		return strings.ToLower(out[i].name) < strings.ToLower(out[j].name)
	})
	return out
}

// agToJSON is the settings.agents object onUpdate writes, without the role
// models: each of those is written on its own (agSetRole).
func agToJSON(s agSettings) map[string]any {
	list := []any{}
	for _, p := range s.profiles {
		m := map[string]any{
			"id": p.id, "name": p.name, "category": p.category, "executionMode": p.mode,
			"enabled": p.enabled, "builtIn": p.builtIn, "color": p.color, "summary": p.summary,
			"focus": agAnyList(p.focus), "delegatesTo": agAnyList(p.delegatesTo), "prompt": p.prompt,
		}
		if p.model != "" {
			m["model"] = p.model
		}
		if p.effort != "" {
			m["reasoningEffort"] = p.effort
		}
		if p.fast != "" {
			m["fastMode"] = p.fast
		}
		list = append(list, m)
	}
	return map[string]any{
		"enabled": s.enabled, "allowSubagentDelegation": s.allowDelegation,
		"subagentFastMode": s.fastMode, "subagentMaxSteps": s.maxSteps, "subagents": s.subagents, "profiles": list,
	}
}

func agAnyList(l []string) []any {
	out := make([]any, len(l))
	for i, s := range l {
		out[i] = s
	}
	return out
}

// agNewCustom is createCustomManagedAgentProfile.
func agNewCustom(seed string) agProfile {
	return agProfile{
		id: agNormalizeID(seed, seed), name: "Custom Agent", category: "custom", mode: "general-purpose",
		enabled: true, color: "#7a7f96",
		summary:     "Custom specialist profile for a workflow Alma does not ship by default.",
		focus:       []string{"specialized workflow"},
		delegatesTo: []string{},
		prompt:      "Act as a focused specialist for this custom workflow. Clarify your scope, do the work that belongs to your lane, and delegate when a different specialty is a better fit.",
	}
}

// agParseLines is parseAgentLines.
func agParseLines(s string) []string {
	out := []string{}
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// byID is getManagedAgentById.
func (s agSettings) byID(id string) *agProfile {
	for i := range s.profiles {
		if s.profiles[i].id == id {
			return &s.profiles[i]
		}
	}
	if c := agNormalizeID(id, ""); c != "" && c != id {
		for i := range s.profiles {
			if s.profiles[i].id == c {
				return &s.profiles[i]
			}
		}
	}
	return nil
}
