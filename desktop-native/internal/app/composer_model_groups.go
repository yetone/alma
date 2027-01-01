package app

// The model picker's grouping (X: @Xezn_w — 希望增加模型供应商下级子菜单…
// magpie 添加过多供应商时不方便寻找): a router's models (Magpie, OpenRouter,
// an OpenAI-compatible gateway, Copilot) come from many vendors, and one
// list of a few hundred of them was hard to find anything in. Such a
// provider's models are grouped by the vendor they come from, the
// "openai/…" prefix of their id or, without one, the family their name
// says (gpt-, claude-, gemini-…). And with many providers or models the
// picker shows each group as one row whose models open beside it, a
// cascading submenu, instead of every model in one long list.

import (
	"sort"
	"strings"

	"github.com/yetone/alma/desktop-native/internal/api"
)

// cmpCascade says the picker lists its groups as rows that open their
// models beside them: many providers, or many models. Four providers or a
// couple of dozen models were already a long scroll to pick from
// (Discord: xiaoyumuxi).
func cmpCascade(providers, models int) bool {
	return providers >= 4 || models > 24
}

// cmpVendorMeta is a vendor's name and its brand icon (provBrandData).
type cmpVendorMeta struct{ name, brand string }

// cmpVendors is the vendors by their canonical key; cmpVendorAlias maps the
// prefixes routers use for them onto it.
var cmpVendors = map[string]cmpVendorMeta{
	"openai":     {"OpenAI", "OpenAI"},
	"anthropic":  {"Anthropic", "Anthropic"},
	"google":     {"Google", "Gemini"},
	"x-ai":       {"xAI", "XAI"},
	"deepseek":   {"DeepSeek", "DeepSeek"},
	"qwen":       {"Qwen", "Qwen"},
	"moonshotai": {"Moonshot AI", "Kimi"},
	"z-ai":       {"Z.ai", "ZAI"},
	"meta":       {"Meta", "Meta"},
	"mistral":    {"Mistral", "Mistral"},
	"minimax":    {"MiniMax", "Minimax"},
	"bytedance":  {"ByteDance", "ByteDance"},
	"baidu":      {"Baidu", "Baidu"},
	"tencent":    {"Tencent", "Hunyuan"},
	"cohere":     {"Cohere", "Cohere"},
	"perplexity": {"Perplexity", "Perplexity"},
	"amazon":     {"Amazon", "Aws"},
	"microsoft":  {"Microsoft", "Microsoft"},
	"nvidia":     {"NVIDIA", "Nvidia"},
	"stepfun":    {"StepFun", "Stepfun"},
	"01-ai":      {"01.AI", "ZeroOne"},
	"nous":       {"Nous Research", "NousResearch"},
	"ai21":       {"AI21", "Ai21"},
	"inflection": {"Inflection", "Inflection"},
	"liquid":     {"Liquid", "Liquid"},
	"ibm":        {"IBM", "IBM"},
	"openrouter": {"OpenRouter", "OpenRouter"},

	"trustedrouter": {"TrustedRouter", ""},
}

var cmpVendorAlias = map[string]string{
	"xai": "x-ai", "grok": "x-ai",
	"deepseek-ai": "deepseek",
	"alibaba":     "qwen", "qwen-ai": "qwen", "aliyun": "qwen", "dashscope": "qwen",
	"moonshot": "moonshotai", "kimi": "moonshotai",
	"zai": "z-ai", "zai-org": "z-ai", "thudm": "z-ai", "zhipu": "z-ai", "zhipuai": "z-ai", "glm": "z-ai",
	"meta-llama": "meta", "llama": "meta", "facebook": "meta",
	"mistralai":      "mistral",
	"minimaxai":      "minimax",
	"bytedance-seed": "bytedance", "doubao": "bytedance", "volcengine": "bytedance",
	"stepfun-ai":   "stepfun",
	"nousresearch": "nous",
	"ibm-granite":  "ibm",
	"aws":          "amazon",
	"gemini":       "google", "vertex": "google",
	"claude": "anthropic",
}

// cmpFamilies is the vendor a model's name says, by the start of its id
// (after any vendor prefix), longest first where they overlap.
var cmpFamilies = []struct{ prefix, vendor string }{
	{"gpt-", "openai"}, {"gpt4", "openai"}, {"gpt5", "openai"}, {"chatgpt", "openai"}, {"codex", "openai"},
	{"o1", "openai"}, {"o3", "openai"}, {"o4", "openai"}, {"dall-e", "openai"}, {"text-embedding", "openai"},
	{"whisper", "openai"}, {"tts-", "openai"}, {"gpt-oss", "openai"},
	{"claude", "anthropic"},
	{"gemini", "google"}, {"gemma", "google"}, {"imagen", "google"}, {"veo", "google"},
	{"grok", "x-ai"},
	{"deepseek", "deepseek"},
	{"qwen", "qwen"}, {"qwq", "qwen"}, {"qvq", "qwen"},
	{"kimi", "moonshotai"}, {"moonshot", "moonshotai"},
	{"glm", "z-ai"}, {"chatglm", "z-ai"},
	{"llama", "meta"}, {"meta-llama", "meta"},
	{"mistral", "mistral"}, {"mixtral", "mistral"}, {"codestral", "mistral"}, {"devstral", "mistral"},
	{"magistral", "mistral"}, {"ministral", "mistral"}, {"pixtral", "mistral"},
	{"minimax", "minimax"}, {"abab", "minimax"},
	{"doubao", "bytedance"}, {"seed-", "bytedance"},
	{"ernie", "baidu"},
	{"hunyuan", "tencent"},
	{"command", "cohere"},
	{"sonar", "perplexity"},
	{"nova-", "amazon"},
	{"phi-", "microsoft"},
	{"step-", "stepfun"},
	{"yi-", "01-ai"},
}

// cmpVendor is the vendor a model id comes from: its canonical key, name
// and brand icon. "" key: none known (no prefix, no family).
func cmpVendor(id string) (key, name, brand string) {
	s := strings.ToLower(strings.TrimSpace(id))
	rest := s
	if i := strings.Index(s, "/"); i > 0 {
		pre := s[:i]
		rest = s[i+1:]
		if k := cmpVendorKey(pre); k != "" {
			m := cmpVendors[k]
			return k, m.name, m.brand
		}
		if k := cmpFamily(rest); k != "" {
			m := cmpVendors[k]
			return k, m.name, m.brand
		}
		// A prefix no one knows is still the vendor the router names.
		orig := strings.TrimSpace(id)[:i]
		return pre, orig, ""
	}
	if k := cmpFamily(rest); k != "" {
		m := cmpVendors[k]
		return k, m.name, m.brand
	}
	return "", "", ""
}

func cmpVendorKey(pre string) string {
	if _, ok := cmpVendors[pre]; ok {
		return pre
	}
	return cmpVendorAlias[pre]
}

func cmpFamily(rest string) string {
	best, n := "", 0
	for _, f := range cmpFamilies {
		if strings.HasPrefix(rest, f.prefix) && len(f.prefix) > n {
			best, n = f.vendor, len(f.prefix)
		}
	}
	return best
}

// cmpVendorGroup is one vendor's models in a router provider.
type cmpVendorGroup struct {
	key, name, brand string // key "" is Other: the models no vendor is known for
	models           []*api.CmpModel
}

// cmpVendorGroups splits a provider's models by vendor when it is a router:
// enough models from at least two known vendors. Otherwise nil. The groups
// go by name, Other last; the models keep their order.
func cmpVendorGroups(ms []*api.CmpModel) []cmpVendorGroup {
	if len(ms) < 8 {
		return nil
	}
	idx := map[string]int{}
	var out []cmpVendorGroup
	known := 0
	for _, m := range ms {
		k, name, brand := cmpVendor(m.ID)
		i, ok := idx[k]
		if !ok {
			i = len(out)
			idx[k] = i
			out = append(out, cmpVendorGroup{key: k, name: name, brand: brand})
			if k != "" {
				known++
			}
		}
		out[i].models = append(out[i].models, m)
	}
	if known < 2 {
		return nil
	}
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].key == "") != (out[j].key == "") {
			return out[j].key == ""
		}
		return strings.ToLower(out[i].name) < strings.ToLower(out[j].name)
	})
	return out
}
