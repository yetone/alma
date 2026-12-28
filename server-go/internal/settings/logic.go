package settings

import (
	"math"
	"strings"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// The pure parts of electron/server.ts updateSettings / getSettings and the
// helpers they call, line for line. Every function says which TS it ports.

const pluginProviderModelsPrefix = "plugin-provider-models:"

// isMergeable is `v && typeof v === 'object' && !Array.isArray(v)`.
func isMergeable(v any) (*jsonx.Object, bool) { return jsonx.AsObject(v) }

// deepMerge ports updateSettings' deepMerge: a shallow copy of target, then
// each source key either merged (both sides plain objects) or assigned.
func deepMerge(target, source *jsonx.Object) *jsonx.Object {
	result := target.Clone()
	for _, key := range source.Keys() {
		sv := source.Val(key)
		so, sok := isMergeable(sv)
		to, tok := isMergeable(target.Val(key))
		if sok && tok {
			result.Set(key, deepMerge(to, so))
		} else {
			result.Set(key, sv)
		}
	}
	return result
}

// keepServerOwnedRemoteLaunch ports electron/remoteLaunch.ts.
func keepServerOwnedRemoteLaunch(incoming, stored *jsonx.Object) {
	out, ok := isMergeable(incoming.Val("remoteLaunch"))
	if !ok {
		return
	}
	// prev: `stored.remoteLaunch && typeof stored.remoteLaunch === 'object'`
	// (an array qualifies; it has neither key).
	var prev *jsonx.Object
	if p, ok := jsonx.AsObject(stored.Val("remoteLaunch")); ok {
		prev = p
	}
	for _, key := range []string{"lastHostId", "lastWindow"} {
		if prev != nil && prev.Has(key) {
			out.Set(key, prev.Val(key))
		} else {
			out.Delete(key)
		}
	}
}

func clamp(v, lo, hi float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return lo
	}
	return math.Min(hi, math.Max(lo, v))
}

func finite(n float64) bool { return !math.IsNaN(n) && !math.IsInf(n, 0) }

// normalizeStoredNetworkTimeouts ports electron/network.ts.
func normalizeStoredNetworkTimeouts(network *jsonx.Object) {
	if network.Has("timeout") {
		n := jsonx.ToNumber(network.Val("timeout"))
		if !finite(n) || n <= 0 {
			network.Set("timeout", 30000.0)
		} else {
			network.Set("timeout", clamp(n, 5000, 120000))
		}
	}
	llm := func(key string, fallback float64) {
		if !network.Has(key) {
			return
		}
		n := jsonx.ToNumber(network.Val(key))
		switch {
		case !finite(n):
			network.Set(key, fallback)
		case n <= 0:
			network.Set(key, 0.0)
		default:
			network.Set(key, clamp(n, 10000, 3600000))
		}
	}
	llm("llmTimeout", 300000)
	llm("streamIdleTimeout", 0)
	llm("toolModelTimeout", 0)
}

// isImageOnlyModelName ports electron/image-model-name.ts (the lookarounds
// of /(?<![a-z])imagen(?![a-z])/i spelled out: Go's regexp has none).
func isImageOnlyModelName(modelID string) bool {
	id := jsLower(modelID)
	for _, p := range []string{"nano-banana", "image-generation", "dall-e", "stable-diffusion", "seedream"} {
		if strings.Contains(id, p) {
			return true
		}
	}
	isLetter := func(c byte) bool { return c >= 'a' && c <= 'z' }
	for i := 0; ; {
		j := strings.Index(id[i:], "imagen")
		if j < 0 {
			return false
		}
		at := i + j
		end := at + len("imagen")
		if (at == 0 || !isLetter(id[at-1])) && (end == len(id) || !isLetter(id[end])) {
			return true
		}
		i = at + 1
	}
}

// extractModelId ports electron/model-utils.ts for a string argument.
func extractModelId(s string) string {
	if s == "" {
		return s
	}
	if strings.HasPrefix(s, "plugin:") {
		parts := strings.Split(s, ":")
		if len(parts) >= 4 {
			return strings.Join(parts[3:], ":")
		}
		return s
	}
	i := strings.IndexByte(s, ':')
	if i < 0 {
		return s
	}
	if rest := s[i+1:]; rest != "" {
		return rest
	}
	return s
}

// embeddingModelID is `model ? extractModelId(model) : ""`; ok=false when
// the TS would throw (a truthy non-string has no startsWith).
func embeddingModelID(settings any) (string, bool) {
	m := prop(prop(settings, "memory"), "embeddingModel")
	if !jsonx.Truthy(m) {
		return "", true
	}
	s, ok := m.(string)
	if !ok {
		return "", false
	}
	return extractModelId(s), true
}

// imageOnlyViolation ports updateSettings' defaultModel validation: the
// error message, or "".
func imageOnlyViolation(body *jsonx.Object) string {
	for _, p := range [][2]string{{"chat", "chat.defaultModel"}, {"telegram", "telegram.defaultModel"}} {
		if s, ok := prop(body.Val(p[0]), "defaultModel").(string); ok && isImageOnlyModelName(s) {
			return "Cannot set " + p[1] + " to an image generation model. Use the image-gen skill instead."
		}
	}
	return ""
}

// mergeForUpdate ports the middle of updateSettings: everything between
// reading the stored settings and JSON.stringify(mergedSettings). It
// mutates incoming the way the TS mutates req.body.
func mergeForUpdate(existing, incoming *jsonx.Object) *jsonx.Object {
	pluginKeys := jsonx.NewObject()
	for _, k := range existing.Keys() {
		if strings.HasPrefix(k, pluginProviderModelsPrefix) {
			pluginKeys.Set(k, existing.Val(k))
		}
	}
	for _, k := range incoming.Keys() {
		if strings.HasPrefix(k, pluginProviderModelsPrefix) {
			incoming.Delete(k)
		}
	}
	keepServerOwnedRemoteLaunch(incoming, existing)

	base := existing.Clone()
	for _, k := range pluginKeys.Keys() {
		base.Set(k, pluginKeys.Val(k))
	}
	merged := deepMerge(base, incoming)

	if a := merged.Val("agents"); jsonx.Truthy(a) && jsonx.IsJSObject(a) {
		if n, err := normalizeManagedAgents(a); err == nil {
			merged.Set("agents", n)
		}
	}
	if n, ok := isMergeable(merged.Val("network")); ok {
		normalizeStoredNetworkTimeouts(n)
	}
	return merged
}

// IsImageOnlyModelName is isImageOnlyModelName (G7 6c(b): the skills
// body's forceNoTools).
func IsImageOnlyModelName(modelID string) bool { return isImageOnlyModelName(modelID) }

// Validate the merged section, since a client can update the main token
// independently of the account list. Never put a token in an error.
func telegramAccountViolation(tg any) string {
	raw := prop(tg, "accounts")
	if raw == nil {
		return ""
	}
	accounts, ok := raw.([]any)
	if !ok {
		return "telegram.accounts must be a list"
	}
	ids, tokens := map[string]bool{}, map[string]bool{}
	main, _ := prop(tg, "botToken").(string)
	tokens[strings.TrimSpace(main)] = true
	for _, a := range accounts {
		id, _ := prop(a, "botId").(string)
		if id == "" || strings.TrimSpace(id) != id || ids[id] {
			return "Each Telegram account needs a distinct bot ID"
		}
		ids[id] = true
		token, _ := prop(a, "botToken").(string)
		token = strings.TrimSpace(token)
		if token != "" && tokens[token] {
			return "Each Telegram account needs a different BotFather token"
		}
		tokens[token] = true
		account, _ := jsonx.AsObject(a) // valid id above
		if v, present := account.Get("allowedUserIds"); present {
			list, ok := v.([]any)
			if !ok {
				return "Telegram allowedUserIds must be a list"
			}
			for _, user := range list {
				if id, ok := user.(string); !ok || strings.TrimSpace(id) == "" {
					return "Telegram user IDs must be nonempty strings"
				}
			}
		}
		if model, ok := prop(a, "defaultModel").(string); ok && isImageOnlyModelName(model) {
			return "Cannot set a Telegram account to an image generation model"
		}
		if effort := prop(a, "reasoningEffort"); effort != nil && effort != "" {
			if v, ok := effort.(string); !ok || !contains(reasoningEfforts, v) {
				return "Invalid Telegram reasoning effort"
			}
		}
	}
	return ""
}
