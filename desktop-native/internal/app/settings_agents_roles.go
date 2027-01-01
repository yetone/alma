package app

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// Role models: a model of its own for five kinds of work, each with its own
// switch. While one is on the server runs that agent on exactly this model or
// refuses the task (electron/tools/roleModels.ts); this card says beforehand
// which of the two it will be.

// agRoleModel is ManagedAgentRoleModel (shared/lib/managedAgents.ts).
type agRoleModel struct {
	model, provider string // provider: agProviderDigest when it was confirmed
	on              bool
}

const agAdvisorID = "independent-advisor"

// agRoleDefs is MANAGED_AGENT_ROLE_AGENTS with what the card says.
var agRoleDefs = []struct{ id, agent, title, desc string }{
	{"advise", agAdvisorID, "Independent advisor", "A second opinion with no tools. It sees only the question and the context sent with it."},
	{"research", "researcher", "Research", "Finding facts and comparing options. Used by Researcher."},
	{"implement", "developer", "Implementation", "Writing and changing code. Used by Developer."},
	{"analyze", "planner", "Analysis", "Breaking work down and planning it. Used by Planner."},
	{"review", "evaluator", "Review", "Checking finished work. Used by Evaluator."},
}

// agProviderDigest is roleProviderDigest (electron/tools/roleModels.ts):
// where a provider sends requests, without saving its address.
func agProviderDigest(pr api.CHProvider) string {
	base := strings.TrimRight(strings.TrimSpace(pr.BaseURL), "/")
	sum := sha256.Sum256([]byte(pr.Type + "\n" + base + "\n" + pr.APIFormat))
	return hex.EncodeToString(sum[:])
}

func agNormalizeRoles(v any) map[string]agRoleModel {
	in, _ := v.(map[string]any)
	out := map[string]agRoleModel{}
	for _, d := range agRoleDefs {
		m, _ := in[d.id].(map[string]any)
		r := agRoleModel{model: agStr(m["model"], ""), on: agBool(m["enabled"], false)}
		r.provider, _ = m["provider"].(string)
		if r.model != "" {
			out[d.id] = r
		}
	}
	return out
}

// agSetRole writes one role and nothing else of settings.agents (agPatch sends
// only that). A cleared one is null, since the server merges.
func (a *App) agSetRole(id string, r agRoleModel) {
	var v any
	if r.model != "" {
		v = map[string]any{"model": r.model, "enabled": r.on, "provider": r.provider}
	}
	a.sw.set("agents.roleModels."+id, v)
}

// A list belongs to one request. Re-entering Agents or changing providers
// drops the list and its open pickers together. Neither a late response nor
// a key sent to an old picker may confirm a model on the new list.
type agRoleList struct {
	client *api.Client
	state  agRoleLoad
	models []chModelOpt
	picks  map[string]*chModelPick
}

type agRoleLoad int

const (
	agRolesLoading agRoleLoad = iota
	agRolesFailed
	agRolesReady // a successful response, possibly with no eligible models
)

func (a *App) agLoadRoleModels(st *agState) {
	client, ctx := a.client, a.ctx
	if st.roleList != nil && st.roleList.client == client {
		return
	}
	list := &agRoleList{client: client}
	st.roleList = list
	if client == nil {
		list.state = agRolesFailed
		return
	}
	go func() {
		provs, err := client.CHProviders(ctx)
		var opts []chModelOpt
		if err == nil {
			opts = agRoleOptions(provs)
		}
		a.update(func() {
			if st.roleList != list || a.client != client {
				return
			}
			if err != nil {
				list.state = agRolesFailed
				return
			}
			list.models, list.state = opts, agRolesReady
		})
	}()
}

// agRoleOptions lists only enabled models (the server refuses any other),
// and none of an ACP agent's, which brings its own tools and may run another
// model than the one picked.
func agRoleOptions(provs []api.CHProvider) []chModelOpt {
	var opts []chModelOpt
	for _, pr := range provs {
		if pr.Type == "acp" || !pr.Ready() {
			continue
		}
		digest := agProviderDigest(pr)
		for _, m := range pr.CHEnabledModels() {
			opts = append(opts, chModelOpt{value: pr.ID + ":" + m.ID, label: agOr(m.Name, m.ID), modelID: m.ID, providerID: pr.ID, providerName: pr.Name,
				reasoning: m.Capabilities.Reasoning, levels: m.Capabilities.ReasoningLevels, digest: digest})
		}
	}
	return opts
}

func (list *agRoleList) find(value string) *chModelOpt {
	for i := range list.models {
		if list.models[i].value == value {
			return &list.models[i]
		}
	}
	return nil
}

type agRoleState int

const (
	agRoleOff       agRoleState = iota // off, or no model yet
	agRoleUnchecked                    // on, but the model list has not been read successfully
	agRoleActive
	agRoleBlocked // on, and the server will refuse its tasks: see why
	agRoleChanged // the same, until the model is confirmed again
)

// agRoleStatus is what a Task to the role's agent meets now, and why when it
// would be refused.
func (o agSettings) agRoleStatus(id, agent string, picked *chModelOpt, ready bool) (agRoleState, string) {
	T := i18n.T
	r := o.roles[id]
	if r.model == "" || !r.on {
		return agRoleOff, ""
	}
	pr := o.byID(agent)
	switch {
	case !o.enabled || !o.subagents:
		return agRoleBlocked, T("settings.agents.roles.agentsOff", "Enable managed agents and sub-agents first.")
	case id == "advise" && pr != nil:
		return agRoleBlocked, T("settings.agents.roles.idTaken", "A custom agent already uses the id independent-advisor.")
	case id != "advise" && (pr == nil || !pr.enabled):
		return agRoleBlocked, T("settings.agents.roles.agentPaused", "Enable this agent in the crew roster first.")
	case !ready:
		return agRoleUnchecked, ""
	case picked == nil:
		return agRoleBlocked, T("settings.agents.roles.missing", "This model is unavailable. Choose another model or turn off this role.")
	case picked.digest != r.provider:
		return agRoleChanged, T("settings.agents.roles.changed", "Provider settings changed. Check and confirm the model again.")
	}
	return agRoleActive, ""
}

// Keep room for a row's text beside its switch, and for the model picker
// below it.
const agRowTextW = 160

// agRoles is the group: a row per role with its reset and switch, its model
// below (beside them a 600-wide window squeezes the text).
func (a *App) agRoles(c *ui.Context, p *theme.Palette, st *agState, o agSettings) {
	T := i18n.T
	a.agLoadRoleModels(st)
	a2Mark(c, p, "settings-agents-roles", sGroup(c, p, T("settings.agents.roles.title", "Role models"), func() {
		sBlock(c.Key("about"), p, func() {
			sDesc(c, p, T("settings.agents.roles.desc", "Each enabled role uses only the model you choose. Calls may incur charges. ACP agents are not supported."), 0).TextAlign(ui.Start)
			switch list := st.roleList; list.state {
			case agRolesLoading:
				sLabel(c, p, T("common.loading", "Loading…"))
			case agRolesFailed:
				ui.Row(c.Key("load-error")).Wrap().Gap(sgInlineX).AlignItems(ui.Center).Children(func() {
					sLabel(c, p, T("settings.agents.roles.loadFailed", "Could not load the model list.")).
						TextColor(p.Destructive).Shrink(1).MinWidth(0)
					if sButton(c.Key("retry"), p, btnOutlineSm, T("common.retry", "Retry"), a.client == nil).Shrink(0).Clicked() {
						st.roleList = nil
						a.agLoadRoleModels(st)
					}
				})
			case agRolesReady:
				if len(list.models) == 0 {
					sLabel(c, p, T("settings.agents.roles.empty", "No models available. Enable a model in Providers."))
				}
			}
		})
		for _, d := range agRoleDefs {
			a.agRoleRow(c.Key(d.id), p, st, o, d.id, d.agent,
				T("settings.agents.roles."+d.id+".title", d.title), T("settings.agents.roles."+d.id+".desc", d.desc))
		}
	}))
}

func (a *App) agRoleRow(c *ui.Context, p *theme.Palette, st *agState, o agSettings, id, agent, title, desc string) {
	T := i18n.T
	list := st.roleList
	ready := list.state == agRolesReady
	r := o.roles[id]
	picked := list.find(r.model)
	state, why := o.agRoleStatus(id, agent, picked, ready)
	display := T("settings.agents.roles.choose", "Choose a model")
	if picked != nil {
		display = picked.label + " · " + picked.providerName
	} else if r.model != "" {
		display = r.model
	}
	choose := func(v string) {
		if !ready || st.roleList != list || a.client != list.client || a.sw.pages["agents"] != st {
			return
		}
		if m := list.find(v); m != nil {
			a.agSetRole(id, agRoleModel{model: v, provider: m.digest, on: r.on})
		}
	}
	spec := sRowSpec{textW: agRowTextW, title: title, desc: desc, alert: why, control: func() {
		canToggle := ready && (r.on || picked != nil)
		ui.Box(c).Disabled(!canToggle).Children(func() {
			if sSwitch(c, p, title, r.on) && canToggle {
				r.on = !r.on
				a.agSetRole(id, r)
			}
		})
	}, below: func() {
		ui.Row(c).Wrap().Gap(sgIconX).AlignItems(ui.Center).Children(func() {
			canPick := ready && len(list.models) > 0
			if list.picks == nil {
				list.picks = map[string]*chModelPick{}
			}
			pk := list.picks[id]
			if pk == nil {
				pk = &chModelPick{}
				list.picks[id] = pk
			}
			trig := mgPick(c, p, "model-trigger", pickOpt{label: display, open: canPick && pk.open, empty: r.model == "", disabled: !canPick}).
				Label(title + ": " + display).Grow(1).Shrink(1).Basis(agRowTextW).MinWidth(0).MaxWidth(320)
			if !canPick {
				return
			}
			if trig.Clicked() {
				pk.open = !pk.open
				if pk.open {
					pk.search, pk.hi, pk.focused = "", 0, false
				}
			}
			a.modelTip(c, p, trig, "agent-role-"+id, picked, pk.open) // model_tip.go
			a.chModelPopover(c, p, pk, trig, list.models, r.model, T("settings.agents.searchModels", "Search models…"), T("settings.agents.noModels", "No models found"), choose)
			if state == agRoleChanged && sButton(c.Key("confirm"), p, btnOutlineSm, T("settings.agents.roles.confirm", "Confirm model"), false).Shrink(0).Clicked() {
				choose(r.model)
			}
		})
	}}
	if ready && r.model != "" {
		spec.reset = func() { a.agSetRole(id, agRoleModel{}) }
	}
	switch state {
	case agRoleActive:
		spec.badge = func() { mgBadge(c, p, T("settings.agents.roles.active", "In use"), true) }
	case agRoleBlocked, agRoleChanged:
		spec.badge = func() {
			mgBadgeOf(c, p, mgB{label: T("settings.agents.roles.blocked", "Unavailable"), bad: true})
		}
	}
	sRowOf(c, p, spec)
}
