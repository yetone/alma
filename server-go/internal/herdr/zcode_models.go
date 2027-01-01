package herdr

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// ZCode's configured models live under ~/.zcode/v2/:
//   - provider_config.json holds the authoritative v2 personal provider and
//     model rules (providerConfigRules / modelConfigRules).
//   - config.json holds the legacy CLI config, which also carries friendly
//     model display names and reasoning.defaultLevel.
//
// Only identifiers, labels, groups, and reasoning levels are read; API keys,
// URLs, and headers are ignored.

type zcodeLegacyMeta struct {
	providerName    string
	providerEnabled bool
	models          map[string]zcodeLegacyModel
}

type zcodeLegacyModel struct {
	name             string
	hasReasoning     bool
	reasoningEnabled bool
	levels           []string
	defaultLevel     string
}

type zcodeLegacyConfig struct {
	Model    string `json:"model"`
	Provider map[string]struct {
		Enabled *bool  `json:"enabled"`
		Name    string `json:"name"`
		Models  map[string]struct {
			Enabled   *bool  `json:"enabled"`
			Name      string `json:"name"`
			Reasoning *struct {
				Enabled      *bool    `json:"enabled"`
				Levels       []string `json:"levels"`
				DefaultLevel string   `json:"defaultLevel"`
			} `json:"reasoning"`
		} `json:"models"`
	} `json:"provider"`
}

type zcodeProviderConfigFile struct {
	Config struct {
		ProviderConfigRules struct {
			ProviderRules []struct {
				ProviderID   string `json:"providerId"`
				ProviderName string `json:"providerName"`
				Enabled      *bool  `json:"enabled"`
				Config       struct {
					PersonalModelIDs []string `json:"personalModelIds"`
					ModelOrder       []string `json:"modelOrder"`
				} `json:"config"`
			} `json:"providerRules"`
		} `json:"providerConfigRules"`
		ModelConfigRules struct {
			ProviderModelRules       []zcodeModelRule `json:"providerModelRules"`
			ManualProviderModelRules []zcodeModelRule `json:"manualProviderModelRules"`
		} `json:"modelConfigRules"`
	} `json:"config"`
}

type zcodeModelRule struct {
	ProviderID string `json:"providerId"`
	ModelID    string `json:"modelId"`
	Config     struct {
		OptionSpecs struct {
			ReasoningLevel *struct {
				Values []string `json:"values"`
			} `json:"reasoningLevel"`
		} `json:"optionSpecs"`
	} `json:"config"`
}

func zcodeConfigDir(r AgentConfigRoots) string {
	return filepath.Join(rootsHome(r), ".zcode", "v2")
}

func parseZCodeLegacyMeta(data []byte) (string, map[string]zcodeLegacyMeta, []string) {
	if len(data) == 0 {
		return "", nil, nil
	}
	var cfg zcodeLegacyConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return "", nil, nil
	}
	out := make(map[string]zcodeLegacyMeta, len(cfg.Provider))
	order := make([]string, 0, len(cfg.Provider))
	for pid, p := range cfg.Provider {
		pid = strings.TrimSpace(pid)
		if pid == "" {
			continue
		}
		enabled := p.Enabled == nil || *p.Enabled
		meta := zcodeLegacyMeta{
			providerName:    strings.TrimSpace(p.Name),
			providerEnabled: enabled,
			models:          make(map[string]zcodeLegacyModel, len(p.Models)),
		}
		for mid, m := range p.Models {
			mid = strings.TrimSpace(mid)
			if mid == "" || (m.Enabled != nil && !*m.Enabled) {
				continue
			}
			lm := zcodeLegacyModel{name: strings.TrimSpace(m.Name)}
			if m.Reasoning != nil {
				lm.hasReasoning = true
				lm.reasoningEnabled = m.Reasoning.Enabled == nil || *m.Reasoning.Enabled
				for _, lv := range m.Reasoning.Levels {
					if lv = strings.TrimSpace(lv); lv != "" && !slices.Contains(lm.levels, lv) {
						lm.levels = append(lm.levels, lv)
					}
				}
				lm.defaultLevel = strings.TrimSpace(m.Reasoning.DefaultLevel)
			}
			meta.models[mid] = lm
		}
		out[pid] = meta
		order = append(order, pid)
	}
	slices.Sort(order)
	return strings.TrimSpace(cfg.Model), out, order
}

func cleanZCodeLevels(levels []string) []string {
	out := make([]string, 0, len(levels))
	for _, lv := range levels {
		if lv = strings.TrimSpace(lv); lv != "" && !slices.Contains(out, lv) {
			out = append(out, lv)
		}
	}
	return OrderEfforts(out)
}

// ZCodeCatalogModels parses ZCode CLI's v2 provider_config.json and legacy
// config.json into Alma's model list. Model IDs use "providerId/modelId" to
// match ZCode's `/model <providerId/modelId>` command exactly.
func ZCodeCatalogModels(providerConfigJSON, legacyConfigJSON []byte) []AgentModel {
	_, legacy, legacyOrder := parseZCodeLegacyMeta(legacyConfigJSON)

	if len(providerConfigJSON) > 0 {
		var pc zcodeProviderConfigFile
		if err := json.Unmarshal(providerConfigJSON, &pc); err == nil {
			ruleLevels := map[string][]string{}
			addRules := func(rules []zcodeModelRule) {
				for _, r := range rules {
					pid := strings.TrimSpace(r.ProviderID)
					mid := strings.TrimSpace(r.ModelID)
					if pid == "" || mid == "" || r.Config.OptionSpecs.ReasoningLevel == nil {
						continue
					}
					ruleLevels[pid+"/"+mid] = cleanZCodeLevels(r.Config.OptionSpecs.ReasoningLevel.Values)
				}
			}
			addRules(pc.Config.ModelConfigRules.ProviderModelRules)
			addRules(pc.Config.ModelConfigRules.ManualProviderModelRules)

			var models []AgentModel
			seen := map[string]bool{}
			for _, p := range pc.Config.ProviderConfigRules.ProviderRules {
				if p.Enabled != nil && !*p.Enabled {
					continue
				}
				pid := strings.TrimSpace(p.ProviderID)
				if pid == "" {
					continue
				}
				lm := legacy[pid]
				group := strings.TrimSpace(p.ProviderName)
				if group == "" {
					group = lm.providerName
				}
				if group == "" {
					group = pid
				}
				ids := make([]string, 0, len(p.Config.ModelOrder)+len(p.Config.PersonalModelIDs))
				for _, mid := range p.Config.ModelOrder {
					if mid = strings.TrimSpace(mid); mid != "" && !slices.Contains(ids, mid) {
						ids = append(ids, mid)
					}
				}
				for _, mid := range p.Config.PersonalModelIDs {
					if mid = strings.TrimSpace(mid); mid != "" && !slices.Contains(ids, mid) {
						ids = append(ids, mid)
					}
				}
				for _, mid := range ids {
					id := pid + "/" + mid
					if seen[id] {
						continue
					}
					seen[id] = true
					m := AgentModel{ID: id, Label: mid, Group: group}
					lmod, hasLegacy := lm.models[mid]
					if hasLegacy && lmod.name != "" {
						m.Label = lmod.name
					}
					if lv, ok := ruleLevels[id]; ok {
						m.HasEfforts = true
						m.Efforts = lv
					} else if hasLegacy && lmod.hasReasoning {
						m.HasEfforts = true
						if lmod.reasoningEnabled {
							m.Efforts = cleanZCodeLevels(lmod.levels)
						} else {
							m.Efforts = []string{}
						}
					}
					if hasLegacy && lmod.defaultLevel != "" {
						if !m.HasEfforts || slices.Contains(m.Efforts, lmod.defaultLevel) {
							m.DefaultEffort = lmod.defaultLevel
						}
					}
					models = append(models, m)
				}
			}
			if len(models) > 0 {
				return models
			}
		}
	}

	// Fallback for legacy setups that only have ~/.zcode/v2/config.json.
	var models []AgentModel
	for _, pid := range legacyOrder {
		lm := legacy[pid]
		if !lm.providerEnabled {
			continue
		}
		group := lm.providerName
		if group == "" {
			group = pid
		}
		mids := make([]string, 0, len(lm.models))
		for mid := range lm.models {
			mids = append(mids, mid)
		}
		slices.Sort(mids)
		for _, mid := range mids {
			lmod := lm.models[mid]
			m := AgentModel{ID: pid + "/" + mid, Label: mid, Group: group}
			if lmod.name != "" {
				m.Label = lmod.name
			}
			if lmod.hasReasoning {
				m.HasEfforts = true
				if lmod.reasoningEnabled {
					m.Efforts = cleanZCodeLevels(lmod.levels)
				} else {
					m.Efforts = []string{}
				}
				if lmod.defaultLevel != "" && slices.Contains(m.Efforts, lmod.defaultLevel) {
					m.DefaultEffort = lmod.defaultLevel
				}
			}
			models = append(models, m)
		}
	}
	if models == nil {
		return []AgentModel{}
	}
	return models
}

func zcodeReadModels(r AgentConfigRoots) []AgentModel {
	dir := zcodeConfigDir(r)
	pc, _ := os.ReadFile(filepath.Join(dir, "provider_config.json"))
	cfg, _ := os.ReadFile(filepath.Join(dir, "config.json"))
	return ZCodeCatalogModels(pc, cfg)
}

// ZCodeCurrent returns ZCode's configured default model if legacy config.json
// declares one.
func ZCodeCurrent(r AgentConfigRoots, models []AgentModel) AgentCurrent {
	cfg, err := os.ReadFile(filepath.Join(zcodeConfigDir(r), "config.json"))
	if err != nil {
		return AgentCurrent{}
	}
	model, _, _ := parseZCodeLegacyMeta(cfg)
	if model == "" {
		return AgentCurrent{}
	}
	var effort string
	if m := findAgentModel(models, model); m != nil {
		model = m.ID
		effort = m.DefaultEffort
	}
	return AgentCurrent{Model: model, Effort: effort}
}

// stripZCodeArgs removes --model/-m and --effort from ZCode CLI arguments
// because ZCode CLI 0.18 has no launch flags for them (strict parseArgs).
// When not resuming a persisted session, the stripped values are returned.
func stripZCodeArgs(in []string) (out []string, model, effort string, changed bool) {
	if len(in) == 0 {
		return nil, "", "", false
	}
	out = make([]string, 0, len(in))
	resuming := false
	for i := 0; i < len(in); i++ {
		a := in[i]
		switch {
		case a == "--resume" || a == "-c" || a == "--continue" || strings.HasPrefix(a, "--resume="):
			resuming = true
			out = append(out, a)
		case (a == "--model" || a == "-m") && i+1 < len(in):
			model = strings.TrimSpace(in[i+1])
			i++
			changed = true
		case strings.HasPrefix(a, "--model="):
			model = strings.TrimSpace(strings.TrimPrefix(a, "--model="))
			changed = true
		case strings.HasPrefix(a, "-m="):
			model = strings.TrimSpace(strings.TrimPrefix(a, "-m="))
			changed = true
		case a == "--effort" && i+1 < len(in):
			effort = strings.TrimSpace(in[i+1])
			i++
			changed = true
		case strings.HasPrefix(a, "--effort="):
			effort = strings.TrimSpace(strings.TrimPrefix(a, "--effort="))
			changed = true
		default:
			out = append(out, a)
		}
	}
	if !changed {
		return nil, "", "", false
	}
	if resuming {
		return out, "", "", true
	}
	return out, model, effort, true
}

// zcodeStart strips --model/-m and --effort from a ZCode agent.start request.
func zcodeStart(p *jsonx.Object) (args []string, model, effort string, changed bool) {
	if p == nil || p.Val("kind") != "zcode" {
		return nil, "", "", false
	}
	raw, _ := p.Val("args").([]any)
	if len(raw) == 0 {
		return nil, "", "", false
	}
	in := make([]string, len(raw))
	for i, a := range raw {
		in[i] = jsonx.ToString(a)
	}
	return stripZCodeArgs(in)
}

func (h *hubSession) applyZCodeLaunch(paneID, model, effort string) {
	if paneID == "" || (model == "" && effort == "") {
		return
	}
	const poll = 200
	ready := false
	for waited := 0; waited < 20_000; waited += poll {
		res, _, err := h.call("pane.read", paneRead(paneID), 5_000)
		if err == nil {
			if text, ok := paneReadText(res); ok {
				state := ZCodeScreen(text)
				if state == "idle" {
					ready = true
					break
				}
				if state == "blocked" || state == "ask" {
					return
				}
			}
		}
		h.s.pause(poll)
	}
	if !ready {
		return
	}
	send := func(cmd string, wait int) bool {
		if _, _, err := h.call("pane.send_text", paneParams(paneID, "text", cmd), 5_000); err != nil {
			return false
		}
		if _, _, err := h.call("pane.send_keys", paneParams(paneID, "keys", keysOf("enter")), 5_000); err != nil {
			return false
		}
		if wait > 0 {
			h.s.pause(wait)
		}
		return true
	}
	if model != "" {
		if !send("/model "+model, 600) {
			return
		}
	}
	if effort != "" {
		send("/effort "+effort, 400)
	}
}

func (r *CallRouter) zcodeSleep(d time.Duration) {
	if r.Sleep != nil {
		r.Sleep(int(d / time.Millisecond))
		return
	}
	time.Sleep(d)
}

func (r *CallRouter) zcodeWait() time.Duration {
	if r.ZCodeWait > 0 {
		return r.ZCodeWait
	}
	return 20 * time.Second
}

func (r *CallRouter) startZCodeApply(paneID, agentName, model, effort string) {
	if paneID == "" || (model == "" && effort == "") {
		return
	}
	done := make(chan struct{})
	r.zcodeMu.Lock()
	if r.zcodePending == nil {
		r.zcodePending = map[string]chan struct{}{}
	}
	r.zcodePending[paneID] = done
	if agentName != "" {
		r.zcodePending[agentName] = done
	}
	r.zcodeMu.Unlock()

	go func() {
		defer func() {
			r.zcodeMu.Lock()
			if r.zcodePending[paneID] == done {
				delete(r.zcodePending, paneID)
			}
			if agentName != "" && r.zcodePending[agentName] == done {
				delete(r.zcodePending, agentName)
			}
			r.zcodeMu.Unlock()
			close(done)
		}()
		r.applyZCodeLaunchChoices(paneID, model, effort)
	}()
}

func (r *CallRouter) waitZCodePending(p *jsonx.Object) {
	if p == nil {
		return
	}
	key, _ := strAt(p, "target")
	if key == "" {
		key, _ = strAt(p, "pane_id")
	}
	if key == "" {
		return
	}
	r.zcodeMu.Lock()
	done := r.zcodePending[key]
	if done == nil {
		if pane, _ := strAt(p, "pane_id"); pane != "" {
			done = r.zcodePending[pane]
		}
	}
	r.zcodeMu.Unlock()
	if done == nil {
		return
	}
	timer := time.NewTimer(r.zcodeWait())
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
}

func (r *CallRouter) applyZCodeLaunchChoices(paneID, model, effort string) {
	const poll = 200 * time.Millisecond
	deadline := r.zcodeWait()
	ready := false
	for waited := time.Duration(0); waited < deadline; waited += poll {
		res, err := r.toBackend("pane.read", obj("pane_id", paneID, "source", "visible", "format", "text"), 5*time.Second)
		if err == nil {
			if text, ok := paneReadText(res); ok {
				state := ZCodeScreen(text)
				if state == "idle" {
					ready = true
					break
				}
				if state == "blocked" || state == "ask" {
					// Do not type slash commands into an approval/question dialog.
					return
				}
			}
		}
		r.zcodeSleep(poll)
	}
	if !ready {
		return
	}
	send := func(cmd string, wait time.Duration) bool {
		if _, err := r.toBackend("pane.send_text", obj("pane_id", paneID, "text", cmd), 5*time.Second); err != nil {
			r.logf("[herdr] zcode launch %s failed: %v", cmd, err)
			return false
		}
		if _, err := r.toBackend("pane.send_keys", obj("pane_id", paneID, "keys", keysOf("enter")), 5*time.Second); err != nil {
			r.logf("[herdr] zcode launch enter failed: %v", err)
			return false
		}
		if wait > 0 {
			r.zcodeSleep(wait)
		}
		return true
	}
	if model != "" {
		if !send("/model "+model, 600*time.Millisecond) {
			return
		}
	}
	if effort != "" {
		send("/effort "+effort, 400*time.Millisecond)
	}
}
