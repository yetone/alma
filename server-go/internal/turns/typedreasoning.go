package turns

import (
	"strings"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/internal/providers"
)

var (
	upToHigh = []string{"low", "medium", "high"}
	// Ultra and persistent are a client's presets, not values an API takes.
	upToMax = []string{"low", "medium", "high", "xhigh", "max"}
)

// keyedOptions is one provider-options key and its fields.
type keyedOptions struct {
	key    string
	fields *jsjson.Object
}

// typedProviderReasoning is reasoning-provider-options.ts
// typedProviderReasoning: the reasoning options of the provider types that
// used to send none, so that the level picked in the composer did nothing:
// Moonshot, Z.ai, Volcengine, Ollama, Azure, AiHubMix, a Claude subscription
// and Cloudflare's gateway (GitHub: #1477). One place for the chat turn and
// the tool model.
//
// effort is a level or "off"; the answer is keyed by what each type's SDK
// reads, nil when there is nothing to send. The level is fitted to what the
// vendor documents: these APIs refuse a request over one they don't take.
func typedProviderReasoning(ptype, baseURL string, isResponseAPI bool, modelID, effort string) []keyedOptions {
	on := openAIReasoningEffort(effort)
	if on == "" && effort != "off" {
		return nil
	}
	at := func(levels []string) *jsjson.Object {
		return jsjson.Obj("reasoningEffort", snapReasoningLevel(on, levels))
	}
	under := func(key string, fields *jsjson.Object) []keyedOptions {
		if fields == nil {
			return nil
		}
		return []keyedOptions{{key, fields}}
	}
	responses := func() *jsjson.Object {
		if on == "" {
			return thinkingOffResponses(modelID)
		}
		o := at(upToMax)
		f := forcedResponsesReasoningOptions(modelID)
		for _, k := range f.Keys() {
			v, _ := f.Get(k)
			o.Set(k, v)
		}
		return o
	}

	switch ptype {
	case "moonshot", "zai-coding-plan":
		if on == "" {
			return under(ptype, thinkingOffFields(modelID))
		}
		// Only Kimi K3 and GLM-5.2 and later take a level.
		if levels := providers.VendorReasoningLevels(modelID); levels != nil {
			return under(ptype, at(levels))
		}
	case "volcengine":
		if on == "" {
			return under(ptype, thinkingOffFields(modelID))
		}
		return under(ptype, at(upToHigh))
	case "ollama":
		if on == "" {
			return under(ptype, jsjson.Obj("reasoningEffort", "none"))
		}
		return under(ptype, at(upToHigh))
	case "azure":
		var fields *jsjson.Object
		if isResponseAPI {
			fields = responses()
		} else if on != "" {
			fields = at(upToMax)
		}
		if fields != nil {
			return []keyedOptions{{"openai", fields}, {"azure", fields.Clone()}}
		}
	case "aihubmix":
		// Chat or Responses is chosen per model, further down.
		chat := thinkingOffFields(modelID)
		if on != "" {
			chat = at(upToMax)
		}
		return append(under("openai", responses()), under("aihubmix", chat)...)
	case "claude-subscription":
		if on != "" {
			return under("anthropic", anthropicThinkingOptions(modelID, on))
		}
	case "cloudflare-ai-gateway":
		url := strings.ToLower(baseURL)
		switch {
		case strings.Contains(url, "/anthropic"):
			if on != "" {
				return under("anthropic", anthropicThinkingOptions(modelID, on))
			}
		case strings.Contains(url, "/google"):
			if on != "" {
				return under("google", jsjson.Obj("thinkingConfig", googleThinkingConfig(modelID, on)))
			}
		default:
			return under("openai", responses())
		}
	}
	return nil
}

// TypedProviderReasoning is typedProviderReasoning for the tool-model calls.
func TypedProviderReasoning(ptype, baseURL string, isResponseAPI bool, modelID, effort string) map[string]*jsjson.Object {
	out := map[string]*jsjson.Object{}
	for _, o := range typedProviderReasoning(ptype, baseURL, isResponseAPI, modelID, effort) {
		out[o.key] = o.fields
	}
	return out
}
