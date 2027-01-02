package turns

// go-bridge(turnpromptcache): a Go-driven turn's prompt-cache markers are
// placed here instead of in prepareTurnRequest — applyCaching on the
// prepared modelMessages and buildSystemWithCacheControl on the system
// prompt (electron/server.ts). With ALMA_GO_TURN_PROMPT_CACHE=1 in Node's
// env (unless ALMA_NODE_TURN_PROMPT_CACHE=1) a goDriven prepare leaves both
// out and sends promptCacheInGo; a prepare Node ends up running itself
// applies them at streamTurn's start (applyDeferredPromptCache).

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/turnprep"
)

const PromptCacheEnv = "ALMA_GO_TURN_PROMPT_CACHE"

// PromptCacheChildEnv tells the Node child Go places the markers;
// ALMA_NODE_TURN_PROMPT_CACHE=1 keeps them in Node.
func PromptCacheChildEnv(env []string) []string {
	out := env[:0:0]
	for _, kv := range env {
		if !strings.HasPrefix(kv, PromptCacheEnv+"=") {
			out = append(out, kv)
		}
	}
	if os.Getenv("ALMA_NODE_TURN_PROMPT_CACHE") != "1" {
		out = append(out, PromptCacheEnv+"=1")
	}
	return out
}

// G7 step 4.2c: turnprep compares Node's systemWithCache with this one, as
// JSON.stringify writes it: PROMPT_CACHE_PROVIDER_OPTIONS in its own key
// order (ProviderOptions marshals sorted).
func init() {
	turnprep.SystemCache = func(systemPrompt, providerType string) []byte {
		out := []any{}
		for _, m := range buildSystemWithCacheControl(systemPrompt, providerType) {
			po := jsjson.NewObject()
			for _, e := range promptCacheProviderOptions() {
				po.Set(e.provider, e.opts())
			}
			out = append(out, jsjson.Obj("role", m.Role, "content", m.Content, "providerOptions", po))
		}
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(out); err != nil {
			return nil
		}
		return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
	}
}

// cacheMessageLevel is MESSAGE_LEVEL_CACHE_PROVIDERS / MULTI_SYSTEM_PROVIDERS
// (`providerType === p || providerType.includes(p)`).
func cacheMessageLevel(providerType string) bool {
	return strings.Contains(providerType, "anthropic") || strings.Contains(providerType, "bedrock")
}

// applyCaching marks the first two system messages and the last two others
// (in place, as Node's does): message level for anthropic/bedrock or a
// message without content parts, else on the last part.
func applyCaching(msgs []ai.ModelMessage, providerType string) []ai.ModelMessage {
	return applyCachingBeforeTail(msgs, providerType, 0)
}

// tail counts non-system messages retained beyond a summary cut.
func applyCachingBeforeTail(msgs []ai.ModelMessage, providerType string, tail int) []ai.ModelMessage {
	var marked []int
	var nonSystem []int
	systems := 0
	for i, m := range msgs {
		if m.Role == "system" {
			if systems < 2 {
				marked = append(marked, i)
			}
			systems++
		} else {
			nonSystem = append(nonSystem, i)
		}
	}
	if markers := max(0, 2-tail); len(nonSystem) > markers {
		nonSystem = nonSystem[len(nonSystem)-markers:]
	}
	marked = append(marked, nonSystem...)
	messageLevel := cacheMessageLevel(providerType)
	for _, i := range marked {
		m := &msgs[i]
		if !messageLevel && len(m.Parts) > 0 {
			last := &m.Parts[len(m.Parts)-1]
			last.ProviderOptions = mergeCacheProviderOptions(last.ProviderOptions)
			continue
		}
		m.ProviderOptions = mergeCacheProviderOptions(m.ProviderOptions)
	}
	return msgs
}

// buildSystemWithCacheControl is server.ts's: one marked system message, or
// for anthropic/bedrock two split after the SYSTEM INFO line (blank parts
// dropped).
func buildSystemWithCacheControl(systemPrompt, providerType string) []ai.ModelMessage {
	msg := func(content string) ai.ModelMessage {
		return ai.ModelMessage{Role: "system", Content: content, ProviderOptions: mergeCacheProviderOptions(nil)}
	}
	if !cacheMessageLevel(providerType) {
		return []ai.ModelMessage{msg(systemPrompt)}
	}
	lines := strings.Split(systemPrompt, "\n")
	split := -1
	for i, l := range lines {
		if strings.HasPrefix(l, "SYSTEM INFO") {
			split = i + 1
			break
		}
	}
	parts := []string{systemPrompt}
	if split > 0 && split < len(lines) {
		parts = []string{strings.Join(lines[:split], "\n"), strings.Join(lines[split:], "\n")}
	}
	out := []ai.ModelMessage{}
	for _, p := range parts {
		if jsonx.TrimJS(p) != "" {
			out = append(out, msg(p))
		}
	}
	return out
}
