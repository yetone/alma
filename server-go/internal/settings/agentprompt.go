package settings

import (
	"context"
	"errors"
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
		catalog, err = managedAgentCatalog(profiles, agentID, roleOn(n, "advise"))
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

// advisorCatalogEntry is INDEPENDENT_ADVISOR_CATALOG_ENTRY.
const advisorCatalogEntry = "- " + advisorAgentID + ": Independent Advisor\n" +
	"  mode: advisor\n" +
	"  mission: Gives a second opinion from a separate model. It has no tools and sees only this prompt and handoff: include everything it needs.\n" +
	"  focus: independent judgement\n" +
	"  delegates to: none"

// managedAgentCatalog is buildManagedAgentCatalog (settings.enabled known
// true). advise is whether that role is on, which offers the independent
// advisor unless one of the person's own agents has its id.
func managedAgentCatalog(profiles []agentProfile, current string, advise bool) (string, error) {
	var lines []string
	for i := range profiles {
		p := &profiles[i]
		if p.id == advisorAgentID {
			advise = false
		}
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
	if advise {
		lines = append(lines, advisorCatalogEntry)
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
	return managedAgentCatalog(profiles, "", roleOn(n, "advise"))
}
