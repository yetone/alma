package turns

// A subagent's requests are cached and replayed as the chat's own turn is.
// Each of its steps resends everything so far, so without this a run of 40
// steps pays for its whole history 40 times (X: @Yuelan_Zhong; #1720).

import (
	"strings"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/ai/provider"
)

// subagentReplayKeys are the turn's Responses options a subagent on the same
// model takes over: nothing stored upstream, and the encrypted reasoning
// resent with each step instead of a reference to it.
var subagentReplayKeys = []string{"store", "include", "forceReasoning", "systemMessageMode", "reasoningSummary"}

// subagentReplayOptions is req's providerOptions with the turn's replay
// options, for a run on the turn's own custom provider and model. The other
// providers' are statelessResponsesOptions'. Nil: leave req as it is.
func (t *turn) subagentReplayOptions(req *jsjson.Object) *jsjson.Object {
	if t.p.Provider == nil || t.p.Provider.Type != "custom" || req.GetString("providerId") != t.p.ProviderID || req.GetString("modelId") != t.p.ModelID {
		return nil
	}
	turn := runnerProviderOptions(t.p)["openai"]
	if turn == nil || !turn.Has("store") {
		return nil
	}
	po := jsjson.NewObject()
	if v, _ := req.Get("providerOptions"); v != nil {
		if o, ok := v.(*jsjson.Object); ok {
			po = o.Clone()
		}
	}
	out := jsjson.NewObject()
	for _, k := range subagentReplayKeys {
		if v, ok := turn.Get(k); ok {
			out.Set(k, v)
		}
	}
	if v, _ := po.Get("openai"); v != nil {
		if own, ok := v.(*jsjson.Object); ok {
			for _, k := range own.Keys() {
				x, _ := own.Get(k)
				out.Set(k, x)
			}
		}
	}
	po.Set("openai", out)
	return po
}

// subagentProviderType names the provider for the cache markers; the setup
// template leaves effectiveProviderType out.
func subagentProviderType(in *SubagentRequest) string {
	if in.EffectiveProviderType != "" {
		return in.EffectiveProviderType
	}
	if in.Provider != nil {
		return in.Provider.Type
	}
	return ""
}

// withSubagentCacheKey is po with the run's prompt cache key, where a chat
// turn sends one. The key is the run's own: a gateway that keeps a key on one
// account would otherwise send a chat's concurrent subagents through it.
func withSubagentCacheKey(in *SubagentRequest, model provider.LanguageModel, po provider.ProviderOptions) provider.ProviderOptions {
	if in.RunID == "" || len(in.RunID) > 64 {
		return po
	}
	switch subagentProviderType(in) {
	case "openai", "copilot":
	case "custom", "opencode-go":
		if !strings.HasSuffix(model.Provider(), ".responses") {
			return po
		}
	default:
		return po
	}
	out := provider.ProviderOptions{}
	for k, v := range po {
		out[k] = v
	}
	o := jsjson.NewObject()
	if out["openai"] != nil {
		o = out["openai"].Clone()
	}
	if !o.Has("promptCacheKey") {
		o.Set("promptCacheKey", in.RunID)
	}
	out["openai"] = o
	return out
}

// subagentInstructions is the system prompt with the turn's cache markers.
func subagentInstructions(in *SubagentRequest, system string) *ai.Instructions {
	if msgs := buildSystemWithCacheControl(system, subagentProviderType(in)); len(msgs) > 0 {
		return ai.InstructionsMessages(msgs...)
	}
	return ai.InstructionsText(system)
}
