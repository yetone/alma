package settings

import (
	_ "embed"
	"errors"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// Port of shared/lib/managedAgents.ts normalizeManagedAgentsSettings, applied
// by PUT /api/settings to `agents`. agent_defaults.json is generated from
// DEFAULT_MANAGED_AGENT_PROFILES by scripts/gen-agent-defaults.sh.

//go:embed agent_defaults.json
var agentDefaultsJSON []byte

var defaultProfiles = func() []*jsonx.Object {
	v, err := jsonx.Parse(agentDefaultsJSON)
	if err != nil {
		panic("settings: agent_defaults.json: " + err.Error())
	}
	var out []*jsonx.Object
	for _, p := range v.([]any) {
		out = append(out, p.(*jsonx.Object))
	}
	return out
}()

var reasoningEfforts = []string{"off", "low", "medium", "high", "xhigh", "max", "ultra", "persistent"}

// errAgentsThrow stands for a TypeError the TS code would throw (the caller
// then saves `agents` as it is, like the try/catch in updateSettings).
var errAgentsThrow = errors.New("normalizeManagedAgentsSettings threw")

func cloneProfile(p *jsonx.Object) *jsonx.Object {
	c := p.Clone()
	c.Set("focus", jsonx.DeepClone(p.Val("focus")))
	c.Set("delegatesTo", jsonx.DeepClone(p.Val("delegatesTo")))
	return c
}

func normalizeString(v any, fallback string) string {
	if s, ok := v.(string); ok {
		if t := jsonx.TrimJS(s); t != "" {
			return t
		}
	}
	return fallback
}

func normalizeOptionalString(v any) (string, bool) {
	if s, ok := v.(string); ok {
		if t := jsonx.TrimJS(s); t != "" {
			return t, true
		}
	}
	return "", false
}

func normalizeStringArray(v any) []any {
	a, ok := v.([]any)
	next := []any{}
	if !ok {
		return next
	}
	seen := map[string]bool{}
	for _, item := range a {
		s, ok := item.(string)
		if !ok {
			continue
		}
		t := jsonx.TrimJS(s)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		next = append(next, t)
	}
	return next
}

// jsLower is String.prototype.toLowerCase where it can produce ASCII
// letters: Go maps U+0130 to "i", JS to "i̇".
func jsLower(s string) string {
	if strings.ContainsRune(s, 0x130) {
		s = strings.ReplaceAll(s, "İ", "i̇")
	}
	return strings.ToLower(s)
}

// stableIdHash is the djb2 over UTF-16 code units, base 36.
func stableIdHash(s string) string {
	var h uint32 = 5381
	for _, cu := range utf16.Encode([]rune(s)) {
		h = h*33 + uint32(cu)
	}
	return strconv.FormatUint(uint64(h), 36)
}

// normalizeAgentId is THE canonical agent-id rule (normalizeAgentId).
func normalizeAgentId(input, fallback string) string {
	trimmed := jsonx.TrimJS(input)
	lower := jsLower(trimmed)
	var b strings.Builder
	dash := false
	for i := 0; i < len(lower); i++ {
		c := lower[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			b.WriteByte(c)
			dash = false
		} else if !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	normalized := strings.Trim(b.String(), "-")
	if normalized != "" {
		return normalized
	}
	if trimmed != "" {
		return "agent-" + stableIdHash(trimmed)
	}
	return fallback
}

func formatManagedAgentName(id string) string {
	var parts []string
	for _, p := range strings.FieldsFunc(id, func(r rune) bool { return r == '-' || r == '_' }) {
		// charAt(0).toUpperCase(): the first UTF-16 unit; ids are ASCII here.
		r := []rune(p)
		parts = append(parts, strings.ToUpper(string(r[0]))+string(r[1:]))
	}
	if len(parts) == 0 {
		return "Agent"
	}
	return strings.Join(parts, " ")
}

// prop is `profile[key]` for a value that may not be an object.
func prop(v any, key string) any {
	if o, ok := jsonx.AsObject(v); ok {
		return o.Val(key)
	}
	return nil
}

func defaultsByID() map[string]*jsonx.Object {
	m := map[string]*jsonx.Object{}
	for _, p := range defaultProfiles {
		m[p.Val("id").(string)] = p
	}
	return m
}

func normalizeProfile(profile any, index int, defaults map[string]*jsonx.Object) (*jsonx.Object, error) {
	if profile == nil {
		return nil, errAgentsThrow // profile.id on null
	}
	requestedID, _ := prop(profile, "id").(string)
	var matched *jsonx.Object
	if requestedID != "" {
		matched = defaults[requestedID]
	}
	fallbackID := "custom-agent-" + strconv.Itoa(index+1)
	if matched != nil {
		fallbackID = matched.Val("id").(string)
	}
	// normalizeAgentId(requestedId || profile.name || fallbackId, fallbackId)
	var idInput string
	switch {
	case requestedID != "":
		idInput = requestedID
	case jsonx.Truthy(prop(profile, "name")):
		s, ok := prop(profile, "name").(string)
		if !ok {
			return nil, errAgentsThrow // input.trim is not a function
		}
		idInput = s
	default:
		idInput = fallbackID
	}
	id := normalizeAgentId(idInput, fallbackID)
	def := matched
	if def == nil {
		def = defaults[id]
	}
	dstr := func(key, fallback string) string {
		if def != nil {
			if s, ok := def.Val(key).(string); ok && s != "" {
				return s
			}
		}
		return fallback
	}
	focus := normalizeStringArray(prop(profile, "focus"))
	var delegates []any
	for _, t := range normalizeStringArray(prop(profile, "delegatesTo")) {
		if t != id {
			delegates = append(delegates, t)
		}
	}
	if delegates == nil {
		delegates = []any{}
	}

	out := jsonx.NewObject()
	out.Set("id", id)
	out.Set("name", normalizeString(prop(profile, "name"), dstr("name", formatManagedAgentName(id))))
	orDefault := func(key, fallback string) any {
		if v := prop(profile, key); jsonx.Truthy(v) {
			return v
		}
		if def != nil && jsonx.Truthy(def.Val(key)) {
			return def.Val(key)
		}
		return fallback
	}
	out.Set("category", orDefault("category", "custom"))
	out.Set("executionMode", orDefault("executionMode", "general-purpose"))
	if b, ok := prop(profile, "enabled").(bool); ok {
		out.Set("enabled", b)
	} else if def != nil && def.Val("enabled") != nil {
		out.Set("enabled", def.Val("enabled"))
	} else {
		out.Set("enabled", true)
	}
	if def != nil && def.Val("builtIn") != nil {
		out.Set("builtIn", def.Val("builtIn"))
	} else {
		out.Set("builtIn", jsonx.Truthy(prop(profile, "builtIn")))
	}
	out.Set("color", normalizeString(prop(profile, "color"), dstr("color", "#6c7a89")))
	out.Set("summary", normalizeString(prop(profile, "summary"), dstr("summary", "Specialist agent managed by Alma.")))
	if len(focus) > 0 {
		out.Set("focus", focus)
	} else if def != nil {
		out.Set("focus", jsonx.DeepClone(orEmpty(def.Val("focus"))))
	} else {
		out.Set("focus", []any{})
	}
	if len(delegates) > 0 {
		out.Set("delegatesTo", delegates)
	} else if def != nil {
		out.Set("delegatesTo", jsonx.DeepClone(orEmpty(def.Val("delegatesTo"))))
	} else {
		out.Set("delegatesTo", []any{})
	}
	out.Set("prompt", normalizeString(prop(profile, "prompt"),
		dstr("prompt", "Act as a focused specialist and collaborate with the rest of the crew when the task spans multiple disciplines.")))
	// Optional fields: `undefined` is left out by JSON.stringify.
	if m, ok := normalizeOptionalString(prop(profile, "model")); ok {
		out.Set("model", m)
	} else if def != nil && def.Has("model") && def.Val("model") != nil {
		out.Set("model", def.Val("model"))
	}
	if re, ok := prop(profile, "reasoningEffort").(string); ok && contains(reasoningEfforts, re) {
		out.Set("reasoningEffort", re)
	} else if def != nil && def.Has("reasoningEffort") && def.Val("reasoningEffort") != nil {
		out.Set("reasoningEffort", def.Val("reasoningEffort"))
	}
	if fm, ok := prop(profile, "fastMode").(string); ok && (fm == "on" || fm == "off") {
		out.Set("fastMode", fm)
	}
	return out, nil
}

func orEmpty(v any) any {
	if v == nil {
		return []any{}
	}
	return v
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

var nameCollator = collate.New(language.Und)

func sortProfiles(profiles []*jsonx.Object) {
	rank := map[string]int{}
	for i, p := range defaultProfiles {
		rank[p.Val("id").(string)] = i
	}
	sort.SliceStable(profiles, func(i, j int) bool {
		li, lok := rank[profiles[i].Val("id").(string)]
		ri, rok := rank[profiles[j].Val("id").(string)]
		switch {
		case lok && rok:
			return li < ri
		case lok:
			return true
		case rok:
			return false
		}
		return nameCollator.CompareString(profiles[i].Val("name").(string), profiles[j].Val("name").(string)) < 0
	})
}

// normalizeManagedAgents is normalizeManagedAgentsSettings(input).
func normalizeManagedAgents(input any) (*jsonx.Object, error) {
	defaults := defaultsByID()
	var raw []any
	if a, ok := prop(input, "profiles").([]any); ok && len(a) > 0 {
		raw = a
	} else {
		for _, p := range defaultProfiles {
			raw = append(raw, p)
		}
	}
	var profiles []*jsonx.Object
	for i, p := range raw {
		np, err := normalizeProfile(p, i, defaults)
		if err != nil {
			return nil, err
		}
		profiles = append(profiles, np)
	}
	used := map[string]bool{}
	for _, p := range profiles {
		id := p.Val("id").(string)
		if !used[id] {
			used[id] = true
			continue
		}
		suffix := 2
		for used[id+"-"+strconv.Itoa(suffix)] {
			suffix++
		}
		id = id + "-" + strconv.Itoa(suffix)
		p.Set("id", id)
		used[id] = true
	}
	existing := map[string]bool{}
	for _, p := range profiles {
		existing[p.Val("id").(string)] = true
	}
	for _, d := range defaultProfiles {
		if !existing[d.Val("id").(string)] {
			profiles = append(profiles, cloneProfile(d))
		}
	}
	sortProfiles(profiles)

	out := jsonx.NewObject()
	if b, ok := prop(input, "enabled").(bool); ok {
		out.Set("enabled", b)
	} else {
		out.Set("enabled", true)
	}
	if b, ok := prop(input, "allowSubagentDelegation").(bool); ok {
		out.Set("allowSubagentDelegation", b)
	} else {
		out.Set("allowSubagentDelegation", true)
	}
	if m, ok := prop(input, "subagentFastMode").(string); ok && (m == "on" || m == "off") {
		out.Set("subagentFastMode", m)
	} else {
		out.Set("subagentFastMode", "inherit")
	}
	if n, ok := NormalizeSubagentMaxSteps(prop(input, "subagentMaxSteps")); ok {
		out.Set("subagentMaxSteps", float64(n))
	} else {
		out.Set("subagentMaxSteps", float64(DefaultSubagentMaxSteps))
	}
	if b, ok := prop(input, "subagents").(bool); ok {
		out.Set("subagents", b)
	} else {
		out.Set("subagents", true)
	}
	list := make([]any, len(profiles))
	for i, p := range profiles {
		list[i] = p
	}
	out.Set("profiles", list)
	if rm := normalizeRoleModels(prop(input, "roleModels")); rm != nil {
		out.Set("roleModels", rm)
	}
	return out, nil
}

// roleAgents is MANAGED_AGENT_ROLE_AGENTS, in its key order.
var roleAgents = []struct{ role, agentID string }{
	{"advise", advisorAgentID},
	{"research", "researcher"},
	{"implement", "developer"},
	{"analyze", "planner"},
	{"review", "evaluator"},
}

const advisorAgentID = "independent-advisor"

// normalizeRoleModels is managedAgents.ts's: nil when no role has a model.
func normalizeRoleModels(input any) *jsonx.Object {
	out := jsonx.NewObject()
	for _, r := range roleAgents {
		raw := prop(input, r.role)
		model, _ := prop(raw, "model").(string)
		if model = jsonx.TrimJS(model); model == "" {
			continue
		}
		on, _ := prop(raw, "enabled").(bool)
		provider, _ := prop(raw, "provider").(string)
		o := jsonx.NewObject()
		o.Set("model", model)
		o.Set("enabled", on)
		o.Set("provider", provider)
		out.Set(r.role, o)
	}
	if len(out.Keys()) == 0 {
		return nil
	}
	return out
}

func roleOn(n *jsonx.Object, role string) bool {
	on, _ := prop(prop(n.Val("roleModels"), role), "enabled").(bool)
	return on
}

// RoleOwnsAgent is whether a role with its own model is on for agentID
// (activeRoleForAgent): Node runs that Task, since only Node checks the
// role's model (electron/tools/roleModels.ts).
func RoleOwnsAgent(n *jsonx.Object, agentID string) bool {
	if agentID == "" || n.Val("roleModels") == nil {
		return false
	}
	id := normalizeAgentId(agentID, "")
	for _, r := range roleAgents {
		if (r.agentID == agentID || r.agentID == id) && roleOn(n, r.role) {
			return true
		}
	}
	return false
}

// The sub-agent step budget: managedAgents.ts's DEFAULT/MIN/MAX_SUBAGENT_MAX_STEPS.
const (
	DefaultSubagentMaxSteps = 100
	MinSubagentMaxSteps     = 10
	MaxSubagentMaxSteps     = 500
)

// NormalizeSubagentMaxSteps is managedAgents.ts's normalizeSubagentMaxSteps:
// a number, or a string of digits, rounded and clamped to [Min, Max]; false
// for anything else.
func NormalizeSubagentMaxSteps(v any) (int, bool) {
	var n float64
	switch x := v.(type) {
	case float64:
		n = x
	case int:
		n = float64(x)
	case string:
		t := strings.TrimSpace(x)
		if t == "" {
			return 0, false
		}
		for _, r := range t {
			if r < '0' || r > '9' {
				return 0, false
			}
		}
		f, err := strconv.ParseFloat(t, 64)
		if err != nil {
			return 0, false
		}
		n = f
	default:
		return 0, false
	}
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return 0, false
	}
	r := math.Floor(n + 0.5)
	if r < MinSubagentMaxSteps {
		r = MinSubagentMaxSteps
	}
	if r > MaxSubagentMaxSteps {
		r = MaxSubagentMaxSteps
	}
	return int(r), true
}
