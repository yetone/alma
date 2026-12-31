package settings

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// The managed-agent blocks of a Task subagent's system prompt
// (electron/tools/managedAgents.ts getManagedAgentSystemPrompt and
// getManagedAgentCatalogPrompt over shared/lib/managedAgents.ts
// buildManagedAgentSystemPrompt / buildManagedAgentCatalog).

// ErrAgentPromptNode marks a value the TS code would print in a way this
// port does not reproduce (a non-string executionMode, a non-ASCII id that
// needs formatManagedAgentName): the caller keeps Node's text.
var ErrAgentPromptNode = errors.New("settings: managed agent prompt left to Node")

// ManagedAgents is getManagedAgentsSettings(): the stored agents section,
// or the defaults, through normalizeManagedAgentsSettings.
func (s *Service) ManagedAgents(ctx context.Context) (*jsonx.Object, error) {
	stored, err := s.Stored(ctx)
	if err != nil {
		return nil, err
	}
	var input any = jsonx.NewObject()
	if stored != nil && jsonx.Truthy(stored.Val("agents")) {
		input = stored.Val("agents")
	}
	return normalizeManagedAgents(input)
}

type agentProfile struct {
	id, name, summary, prompt, mode string
	enabled                         bool
	focus, delegatesTo              []string
}

func strList(v any) ([]string, bool) {
	l, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(l))
	for _, e := range l {
		s, ok := e.(string)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

func readProfiles(n *jsonx.Object) ([]agentProfile, error) {
	list, ok := n.Val("profiles").([]any)
	if !ok {
		return nil, ErrAgentPromptNode
	}
	out := make([]agentProfile, 0, len(list))
	for _, v := range list {
		o, ok := jsonx.AsObject(v)
		if !ok {
			return nil, ErrAgentPromptNode
		}
		var p agentProfile
		var ok1, ok2, ok3, ok4, ok5, ok6, ok7, ok8 bool
		p.id, ok1 = o.Val("id").(string)
		p.name, ok2 = o.Val("name").(string)
		p.summary, ok3 = o.Val("summary").(string)
		p.prompt, ok4 = o.Val("prompt").(string)
		p.mode, ok5 = o.Val("executionMode").(string) // `${profile.executionMode}`
		p.enabled, ok6 = o.Val("enabled").(bool)
		p.focus, ok7 = strList(o.Val("focus"))
		p.delegatesTo, ok8 = strList(o.Val("delegatesTo"))
		if !(ok1 && ok2 && ok3 && ok4 && ok5 && ok6 && ok7 && ok8) {
			return nil, ErrAgentPromptNode
		}
		out = append(out, p)
	}
	return out, nil
}

// agentByID is getManagedAgentById (exact id, then the canonical spelling).
func agentByID(profiles []agentProfile, id string) *agentProfile {
	for i := range profiles {
		if profiles[i].id == id {
			return &profiles[i]
		}
	}
	if canonical := normalizeAgentId(id, ""); canonical != "" && canonical != id {
		for i := range profiles {
			if profiles[i].id == canonical {
				return &profiles[i]
			}
		}
	}
	return nil
}

func agentTargetName(profiles []agentProfile, id string) (string, error) {
	if t := agentByID(profiles, id); t != nil && t.name != "" {
		return t.name, nil
	}
	if !isASCIIString(id) {
		return "", ErrAgentPromptNode // charAt(0).toUpperCase() on a UTF-16 unit
	}
	return formatManagedAgentName(id), nil
}

func isASCIIString(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// ManagedAgentInfo describes one enabled managed specialist agent exposed to
// bot configuration UIs and turn execution.
type ManagedAgentInfo struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Category        string   `json:"category,omitempty"`
	ExecutionMode   string   `json:"executionMode,omitempty"`
	Summary         string   `json:"summary,omitempty"`
	Prompt          string   `json:"-"`
	Model           string   `json:"model,omitempty"`
	ReasoningEffort string   `json:"reasoningEffort,omitempty"`
	BuiltIn         bool     `json:"builtIn"`
	Enabled         bool     `json:"enabled"`
	Focus           []string `json:"focus,omitempty"`
	DelegatesTo     []string `json:"-"`
}

func readManagedAgentInfos(n *jsonx.Object) []ManagedAgentInfo {
	if n == nil {
		return nil
	}
	list, ok := n.Val("profiles").([]any)
	if !ok {
		return nil
	}
	out := make([]ManagedAgentInfo, 0, len(list))
	for _, raw := range list {
		obj, ok := jsonx.AsObject(raw)
		if !ok || obj == nil {
			continue
		}
		id, _ := obj.Val("id").(string)
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		name, _ := obj.Val("name").(string)
		name = strings.TrimSpace(name)
		if name == "" {
			name = formatManagedAgentName(id)
		}
		category, _ := obj.Val("category").(string)
		mode, _ := obj.Val("executionMode").(string)
		summary, _ := obj.Val("summary").(string)
		promptText, _ := obj.Val("prompt").(string)
		model, _ := obj.Val("model").(string)
		effort, _ := obj.Val("reasoningEffort").(string)
		builtIn, _ := obj.Val("builtIn").(bool)
		enabled := true
		if v, ok := obj.Val("enabled").(bool); ok {
			enabled = v
		}
		focus, _ := strList(obj.Val("focus"))
		delegatesTo, _ := strList(obj.Val("delegatesTo"))
		out = append(out, ManagedAgentInfo{
			ID:              id,
			Name:            name,
			Category:        strings.TrimSpace(category),
			ExecutionMode:   strings.TrimSpace(mode),
			Summary:         strings.TrimSpace(summary),
			Prompt:          strings.TrimSpace(promptText),
			Model:           strings.TrimSpace(model),
			ReasoningEffort: strings.TrimSpace(effort),
			BuiltIn:         builtIn,
			Enabled:         enabled,
			Focus:           slices.Clone(focus),
			DelegatesTo:     slices.Clone(delegatesTo),
		})
	}
	return out
}

// ListEnabledManagedAgents returns enabled managed agent profiles from
// normalized settings.agents. Returns an empty slice when top-level enabled is false.
func ListEnabledManagedAgents(n *jsonx.Object) []ManagedAgentInfo {
	if n == nil {
		return []ManagedAgentInfo{}
	}
	if en, ok := n.Val("enabled").(bool); ok && !en {
		return []ManagedAgentInfo{}
	}
	all := readManagedAgentInfos(n)
	out := make([]ManagedAgentInfo, 0, len(all))
	for _, item := range all {
		if item.Enabled {
			out = append(out, item)
		}
	}
	return out
}

// ManagedAgentBotProfile resolves agentID from normalized settings.agents and
// builds its specialist instruction block alongside its metadata.
func ManagedAgentBotProfile(n *jsonx.Object, agentID string) (prompt string, info *ManagedAgentInfo, ok bool) {
	target := strings.TrimSpace(agentID)
	if target == "" || n == nil {
		return "", nil, false
	}
	if en, has := n.Val("enabled").(bool); has && !en {
		return "", nil, false
	}
	infos := readManagedAgentInfos(n)
	if len(infos) == 0 {
		return "", nil, false
	}
	profiles := make([]agentProfile, 0, len(infos))
	for _, item := range infos {
		profiles = append(profiles, agentProfile{
			id:          item.ID,
			name:        item.Name,
			summary:     item.Summary,
			prompt:      item.Prompt,
			mode:        item.ExecutionMode,
			enabled:     item.Enabled,
			focus:       item.Focus,
			delegatesTo: item.DelegatesTo,
		})
	}
	matched := agentByID(profiles, target)
	if matched == nil || !matched.enabled {
		return "", nil, false
	}
	var matchedInfo *ManagedAgentInfo
	for idx := range infos {
		if infos[idx].ID == matched.id {
			cp := infos[idx]
			matchedInfo = &cp
			break
		}
	}
	if matchedInfo == nil {
		return "", nil, false
	}
	built, err := managedAgentSystemPrompt(profiles, matched)
	if err != nil {
		lines := []string{
			`You are operating as Alma's managed specialist agent "` + matched.name + `" (id: ` + matched.id + `).`,
		}
		if matched.summary != "" {
			lines = append(lines, "Stay accountable for this role's lane: "+matched.summary)
		}
		if len(matched.focus) > 0 {
			lines = append(lines, "", "Primary focus areas:")
			for _, area := range matched.focus {
				lines = append(lines, "- "+area)
			}
		}
		if matched.prompt != "" {
			lines = append(lines, "", "Role brief:", matched.prompt)
		}
		built = strings.Join(lines, "\n")
	}
	return built, matchedInfo, true
}

// SubagentManagedPrompts returns getManagedAgentSystemPrompt(agentID) and
// getManagedAgentCatalogPrompt(agentID) for normalized agents settings n
// ("" for a block Node leaves out).
func SubagentManagedPrompts(n *jsonx.Object, agentID string) (profilePrompt, catalog string, err error) {
	enabled, ok1 := n.Val("enabled").(bool)
	delegation, ok2 := n.Val("allowSubagentDelegation").(bool)
	if !ok1 || !ok2 {
		return "", "", ErrAgentPromptNode
	}
	profiles, err := readProfiles(n)
	if err != nil {
		return "", "", err
	}
	if agentID != "" && enabled {
		if p := agentByID(profiles, agentID); p != nil && p.enabled {
			profilePrompt, err = managedAgentSystemPrompt(profiles, p)
			if err != nil {
				return "", "", err
			}
		}
	}
	if enabled && delegation {
		catalog, err = managedAgentCatalog(profiles, agentID)
		if err != nil {
			return "", "", err
		}
	}
	return profilePrompt, catalog, nil
}

// managedAgentSystemPrompt is buildManagedAgentSystemPrompt.
func managedAgentSystemPrompt(profiles []agentProfile, p *agentProfile) (string, error) {
	focusLines := "- Keep the task inside your specialist lane."
	if len(p.focus) > 0 {
		l := make([]string, len(p.focus))
		for i, f := range p.focus {
			l[i] = "- " + f
		}
		focusLines = strings.Join(l, "\n")
	}
	delegationLines := "- No specialist handoff targets configured."
	if len(p.delegatesTo) > 0 {
		l := make([]string, len(p.delegatesTo))
		for i, t := range p.delegatesTo {
			name, err := agentTargetName(profiles, t)
			if err != nil {
				return "", err
			}
			l[i] = "- " + t + ": " + name
		}
		delegationLines = strings.Join(l, "\n")
	}
	return strings.Join([]string{
		`You are operating as Alma's managed specialist agent "` + p.name + `" (id: ` + p.id + `).`,
		"Stay accountable for this role's lane: " + p.summary,
		"",
		"Primary focus areas:",
		focusLines,
		"",
		"Role brief:",
		p.prompt,
		"",
		"Specialist handoff targets:",
		delegationLines,
		"",
		"If the work crosses into another specialty, delegate deliberately instead of trying to do every discipline yourself.",
	}, "\n"), nil
}

// managedAgentCatalog is buildManagedAgentCatalog (settings.enabled known
// true).
func managedAgentCatalog(profiles []agentProfile, current string) (string, error) {
	var lines []string
	for i := range profiles {
		p := &profiles[i]
		if !p.enabled {
			continue
		}
		focus := "general problem solving"
		if len(p.focus) > 0 {
			focus = strings.Join(p.focus, ", ")
		}
		targets := "none"
		if len(p.delegatesTo) > 0 {
			names := make([]string, len(p.delegatesTo))
			for j, t := range p.delegatesTo {
				name, err := agentTargetName(profiles, t)
				if err != nil {
					return "", err
				}
				names[j] = name
			}
			targets = strings.Join(names, ", ")
		}
		suffix := ""
		if current != "" && p.id == current {
			suffix = " (this is you)"
		}
		lines = append(lines, strings.Join([]string{
			"- " + p.id + ": " + p.name + suffix,
			"  mode: " + p.mode,
			"  mission: " + p.summary,
			"  focus: " + focus,
			"  delegates to: " + targets,
		}, "\n"))
	}
	if len(lines) == 0 {
		return "", nil
	}
	out := []string{"Managed specialist agents available in Alma:"}
	out = append(out, lines...)
	out = append(out, "When using the Task tool, prefer agent_id for these specialists instead of falling back to a generic subagent_type.")
	return strings.Join(out, "\n"), nil
}

// CrewCatalog is the prompt body's crewCatalog (prepareTurnRequestInSession):
// subagentsEnabled() ? getManagedAgentCatalogPrompt(undefined,
// {requireDelegationEnabled: false}) : null, for normalized agents
// settings n: nil while sub-agents are off, "" while agents are off.
func CrewCatalog(n *jsonx.Object) (any, error) {
	on, err := SubagentsEnabled(n)
	if err != nil {
		return nil, err
	}
	if !on {
		return nil, nil
	}
	enabled, ok := n.Val("enabled").(bool)
	if !ok {
		return nil, ErrAgentPromptNode
	}
	if !enabled {
		return "", nil
	}
	profiles, err := readProfiles(n)
	if err != nil {
		return nil, err
	}
	return managedAgentCatalog(profiles, "")
}
