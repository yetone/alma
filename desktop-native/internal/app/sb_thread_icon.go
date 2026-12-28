package app

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

// sbThreadIconsPath toggles opt-in model/agent icons before sidebar thread
// titles across Simple, Project, and GTD views (off by default).
const (
	sbThreadIconsPath    = "ui.sidebarThreadIcons"
	sbThreadIconsDefault = false
)

func (a *App) sbThreadIconsOn() bool {
	r := a.rcRoot()
	v := r.settingAt(sbThreadIconsPath)
	if v == nil {
		v = sbThreadIconsDefault
	}
	return truthy(v)
}

func (a *App) sbProviderMeta(providerID string) (ptype, picon string) {
	if providerID == "" {
		return "", ""
	}
	for i := range a.cmp.models {
		m := &a.cmp.models[i]
		if m.ProviderID == providerID {
			if m.ProviderIcon != nil {
				picon = *m.ProviderIcon
			}
			return m.ProviderType, picon
		}
	}
	for i := range a.models {
		m := &a.models[i]
		if m.ProviderID == providerID {
			return m.ProviderType, m.ProviderIcon
		}
	}
	return "", ""
}

func sbSplitModel(model string) (providerID, modelID string) {
	model = strings.TrimSpace(model)
	if model == "" {
		return "", ""
	}
	if p, m, ok := strings.Cut(model, ":"); ok {
		return strings.TrimSpace(p), strings.TrimSpace(m)
	}
	return "", model
}

func sbAgentTokenMatches(s, token string) bool {
	return s == token ||
		strings.HasPrefix(s, token+"-") ||
		strings.HasPrefix(s, token+"_") ||
		strings.HasPrefix(s, token+"/") ||
		strings.HasSuffix(s, "-"+token) ||
		strings.HasSuffix(s, "_"+token)
}

func sbResolveKnownAgent(name string) (*ui.SVG, string) {
	s := strings.ToLower(strings.TrimSpace(name))
	if s == "" {
		return nil, ""
	}
	switch {
	case strings.Contains(s, "antigravity") || sbAgentTokenMatches(s, "agy"):
		return hdsAgyMutedSVG, "Antigravity"
	case strings.Contains(s, "claude"):
		return hdsClaudeMutedSVG, "Claude"
	case strings.Contains(s, "codex"):
		return provBrand("OpenAI"), "Codex"
	case strings.Contains(s, "opencode"):
		return hdsOpenCodeSVG, "OpenCode"
	case strings.Contains(s, "grok"):
		return hdsGrokSVG, "Grok"
	case strings.Contains(s, "hermes"):
		return hdsHermesSVG, "Hermes"
	case strings.Contains(s, "devin"):
		return hdsDevinMutedSVG, "Devin"
	case sbAgentTokenMatches(s, "amp"):
		return hdsAmpMutedSVG, "Amp"
	case sbAgentTokenMatches(s, "pi") || sbAgentTokenMatches(s, "omp"):
		return hdsPiMutedSVG, "Pi"
	}
	return nil, ""
}

func sbInferBrandFromName(name string) (*ui.SVG, string) {
	s := strings.ToLower(strings.TrimSpace(name))
	if s == "" {
		return nil, ""
	}
	if svg, tip := sbResolveKnownAgent(s); svg != nil {
		return svg, tip
	}
	brandChecks := []struct {
		match func(string) bool
		brand string
		label string
	}{
		{func(x string) bool { return strings.Contains(x, "anthropic") }, "Anthropic", "Anthropic"},
		{func(x string) bool {
			return strings.Contains(x, "openai") ||
				strings.HasPrefix(x, "gpt-") ||
				sbAgentTokenMatches(x, "o1") ||
				sbAgentTokenMatches(x, "o3") ||
				sbAgentTokenMatches(x, "o4")
		}, "OpenAI", "OpenAI"},
		{func(x string) bool { return strings.Contains(x, "gemini") }, "Gemini", "Gemini"},
		{func(x string) bool { return strings.Contains(x, "google") }, "Google", "Google"},
		{func(x string) bool { return strings.Contains(x, "deepseek") }, "DeepSeek", "DeepSeek"},
		{func(x string) bool { return strings.Contains(x, "ollama") }, "Ollama", "Ollama"},
		{func(x string) bool { return strings.Contains(x, "openrouter") }, "OpenRouter", "OpenRouter"},
		{func(x string) bool { return strings.Contains(x, "copilot") }, "GithubCopilot", "Copilot"},
		{func(x string) bool { return strings.Contains(x, "kimi") || strings.Contains(x, "moonshot") }, "Moonshot", "Kimi"},
		{func(x string) bool { return strings.Contains(x, "qwen") }, "Qwen", "Qwen"},
		{func(x string) bool { return strings.Contains(x, "volcengine") || strings.Contains(x, "doubao") }, "Volcengine", "Volcengine"},
		{func(x string) bool { return strings.Contains(x, "zhipu") || strings.Contains(x, "glm") || sbAgentTokenMatches(x, "zai") }, "ZAI", "ZAI"},
		{func(x string) bool { return strings.Contains(x, "minimax") }, "Minimax", "MiniMax"},
		{func(x string) bool { return strings.Contains(x, "mistral") }, "Mistral", "Mistral"},
		{func(x string) bool { return strings.Contains(x, "nvidia") }, "Nvidia", "Nvidia"},
		{func(x string) bool { return strings.Contains(x, "perplexity") }, "Perplexity", "Perplexity"},
		{func(x string) bool { return strings.Contains(x, "cohere") }, "Cohere", "Cohere"},
		{func(x string) bool { return strings.Contains(x, "azure") }, "AzureAI", "Azure"},
		{func(x string) bool { return strings.Contains(x, "aihubmix") }, "AiHubMix", "AiHubMix"},
		{func(x string) bool { return strings.Contains(x, "cursor") }, "Cursor", "Cursor"},
		{func(x string) bool { return strings.Contains(x, "cline") }, "Cline", "Cline"},
		{func(x string) bool { return strings.Contains(x, "windsurf") }, "Windsurf", "Windsurf"},
	}
	for _, bc := range brandChecks {
		if bc.match(s) {
			if svg := provBrand(bc.brand); svg != nil {
				return svg, bc.label
			}
		}
	}
	return nil, ""
}

// sbResolveThreadIcon resolves a monochrome brand/agent SVG and tooltip for
// a sidebar thread row. Priority: explicit provider icon -> ACP agent or
// model -> provider type -> provider/model prefix -> metadata.importedFrom.
func sbResolveThreadIcon(model, importedFrom, ptype, picon string) (*ui.SVG, string) {
	providerID, modelID := sbSplitModel(model)
	pidLower := strings.ToLower(providerID)
	ptLower := strings.ToLower(strings.TrimSpace(ptype))

	if providerID != "" || modelID != "" {
		if picon == provMagpieIconID && provMagpieIcon != nil {
			return provMagpieIcon, providerID
		}
		if picon != "" {
			if b := provBrand(picon); b != nil {
				return b, picon
			}
		}
		if ptLower == "acp" || strings.HasSuffix(pidLower, "-acp") {
			if svg, tip := sbResolveKnownAgent(pidLower); svg != nil {
				return svg, tip
			}
			if svg, tip := sbInferBrandFromName(modelID); svg != nil {
				return svg, tip
			}
			return siProvTerminal, providerID
		}
		switch ptLower {
		case "zai-coding-plan":
			return provZAIIcon, "ZAI"
		case "kimi-coding-plan":
			return provKimiIcon, "Kimi"
		case "opencode-go":
			return provOpenCodeIcon, "OpenCode"
		default:
			if id, ok := provTypeBrand[ptLower]; ok {
				if svg := provBrand(id); svg != nil {
					return svg, id
				}
			}
		}
		if svg, tip := sbInferBrandFromName(providerID); svg != nil {
			return svg, tip
		}
		if svg, tip := sbInferBrandFromName(modelID); svg != nil {
			return svg, tip
		}
	}

	if importedFrom != "" {
		if svg, tip := sbInferBrandFromName(importedFrom); svg != nil {
			return svg, tip
		}
	}
	return nil, ""
}

func (a *App) sbThreadIconFor(t *api.Thread) (*ui.SVG, string) {
	if t == nil {
		return nil, ""
	}
	providerID, _ := sbSplitModel(t.Model)
	ptype, picon := a.sbProviderMeta(providerID)
	meta := sbThreadMeta(t)
	return sbResolveThreadIcon(t.Model, meta.ImportedFrom, ptype, picon)
}

func (a *App) sbThreadIconMark(c *ui.Context, p *theme.Palette, t *api.Thread, size float32) sbInk {
	if !a.sbThreadIconsOn() || t == nil {
		return sbInk{}
	}
	svg, tip := a.sbThreadIconFor(t)
	if svg == nil {
		return sbInk{}
	}
	ink := p.MutedForeground
	el := ui.Icon(c, svg).Size(size, size).TextColor(ink).Shrink(0).Label(tip).Tooltip(tip)
	return sbInk{el, ink}
}
