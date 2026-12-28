package turns

// go-bridge(turns): the local half of prepareStepCompaction's decision. With
// the previous step's usage known, prepareStepCompaction answers `none`
// without the messages whenever the usage-anchored estimate stays under the
// trigger and the previous request did not overflow — pure arithmetic over
// numbers Go has (the provider's usage, the last step's tool results, the
// context window, the threshold and the output limit prepare resolved). Go
// makes that call itself instead of asking Node on every step.
//
// What stays Node's: a step without usage (the full heuristic estimate),
// anything near the trigger (a small margin absorbs estimator drift), a
// compaction, and the fixed-overhead bookkeeping: prepareStepCompaction
// remembers the system prompt + active tools overhead for the context gauge,
// so a step whose active tool set differs from the one Node last saw still
// goes to Node.

import (
	"encoding/json"
	"math"
	"strings"
	"unicode/utf16"

	"github.com/yetone/alma/server-go/ai"
	"github.com/yetone/alma/server-go/internal/compaction"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

// outputTokenMax is token-counter's OUTPUT_TOKEN_MAX.
const outputTokenMax = 32_000

// nativeImageTokenEstimate is context-compactor's NATIVE_IMAGE_TOKEN_ESTIMATE.
const nativeImageTokenEstimate = compaction.NativeImageTokenEstimate

// localGateMargin: Go answers `none` itself only while the estimate stays
// this far under the trigger; closer than that, Node decides.
const localGateMargin = 0.95

func isCJKRune(r rune) bool {
	return r >= 0x4e00 && r <= 0x9fff || r >= 0x3400 && r <= 0x4dbf || r >= 0x3040 && r <= 0x309f || r >= 0x30a0 && r <= 0x30ff || r >= 0xac00 && r <= 0xd7af
}

// estimateTextTokens is estimateTokensFromText.
func estimateTextTokens(s string) int {
	return compaction.EstimateTokensFromText(s)
}

// jsLength is a JS string's length (UTF-16 units).
func jsLength(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// errEstimate: a value Node's estimator would treat in a way not ported
// here (it would throw, or String() an object); Node decides.
type errEstimate struct{}

func (errEstimate) Error() string { return "compact gate: node" }

var inlineBinaryValueKeys = map[string]bool{"image_base64": true, "audio_base64": true, "file_base64": true, "blob": true, "binary": true, "data": true}

func isInlineBinaryString(key, v string) bool {
	return inlineBinaryValueKeys[key] && jsLength(v) > 4_000 && compaction.LooksBase64(v)
}

var imageTokenPlaceholder = compaction.ImageTokenPlaceholder

// stringifyWithBinaryPlaceholders is token-counter's; Go values are JSON
// values, so JSON.stringify never yields undefined here.
func stringifyWithBinaryPlaceholders(v any) string {
	return compaction.StringifyWithBinaryPlaceholders(v)
}

// estimateInlineBinaryTokens is context-compactor's (array items inherit the key).
func estimateInlineBinaryTokens(v any, key string) int {
	switch x := v.(type) {
	case string:
		if isInlineBinaryString(key, x) {
			return jsLength(x)
		}
		return 0
	case []any:
		t := 0
		for _, e := range x {
			t += estimateInlineBinaryTokens(e, key)
		}
		return t
	case *jsonx.Object:
		t := 0
		for _, k := range x.Keys() {
			t += estimateInlineBinaryTokens(x.Val(k), k)
		}
		return t
	}
	return 0
}

// stringifyToolPayload is context-compactor's.
func stringifyToolPayload(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	}
	return jsonx.MarshalString(v)
}

func contentOutput(p any) ([]any, bool) {
	o, ok := jsonx.AsObject(p)
	if !ok || o.Val("type") != "content" {
		return nil, false
	}
	vals, ok := o.Val("value").([]any)
	return vals, ok
}

func isPromotedToolResultImage(item any) (bool, error) {
	o, ok := jsonx.AsObject(item)
	if !ok {
		return false, nil
	}
	t := o.Val("type")
	if t == "image" || t == "image-data" || t == "image-url" || t == "image_url" || t == "input_image" {
		return true, nil
	}
	if t != "file" && t != "file-data" && t != "media" {
		return false, nil
	}
	mt, err := jsString(orUndefined(o, "mediaType", "mimeType"))
	if err != nil {
		return false, err
	}
	if mt == "image" || strings.HasPrefix(mt, "image/") {
		return true, nil
	}
	if u, ok := o.Val("url").(string); ok && compaction.IsImageDataURLPrefix(u) {
		return true, nil
	}
	if d, ok := o.Val("data").(string); ok && compaction.IsImageDataURLPrefix(d) {
		return true, nil
	}
	return false, nil
}

// jsString is String(v ?? ”) for the values it is safe to port.
func jsString(v any) (string, error) {
	switch x := v.(type) {
	case nil:
		return "", nil
	case string:
		return x, nil
	case bool, float64:
		return jsonx.ToString(x), nil
	}
	return "", errEstimate{}
}

// orUndefined is `a ?? b` over a JSON object's keys.
func orUndefined(o *jsonx.Object, a, b string) any {
	if v := o.Val(a); v != nil {
		return v
	}
	return o.Val(b)
}

// textOr is `x || ”` handed to estimateTokensFromText.
func textOr(v any) (string, error) {
	if !jsonx.Truthy(v) {
		return "", nil
	}
	s, ok := v.(string)
	if !ok {
		return "", errEstimate{} // estimateTokensFromText(non-string) throws in Node
	}
	return s, nil
}

// estimateModelMessageTokens is context-compactor's, over the message as
// JSON (what Node parses from the bridge request).
func estimateModelMessageTokens(m any, wireSafe bool) (int, error) {
	mo, ok := jsonx.AsObject(m)
	if !ok {
		return 0, errEstimate{}
	}
	switch c := mo.Val("content").(type) {
	case string:
		return estimateTextTokens(c) + 10, nil
	case []any:
		total := 10
		for _, part := range c {
			if !jsonx.Truthy(part) {
				continue
			}
			p, ok := jsonx.AsObject(part)
			if !ok {
				if _, isArr := part.([]any); isArr {
					return 0, errEstimate{}
				}
				if s, ok := part.(string); ok {
					total += estimateTextTokens(compaction.SanitizeStringForTokenEstimate(s))
				} else {
					total += estimateTextTokens(stringifyWithBinaryPlaceholders(part))
				}
				continue
			}
			switch p.Val("type") {
			case "text", "reasoning":
				s, err := textOr(p.Val("text"))
				if err != nil {
					return 0, err
				}
				total += estimateTextTokens(s)
			case "tool-call":
				in := orUndefined(p, "input", "args")
				inText := ""
				switch x := in.(type) {
				case nil:
				case string:
					inText = compaction.SanitizeStringForTokenEstimate(x)
				default:
					inText = stringifyWithBinaryPlaceholders(x)
				}
				total += estimateTextTokens(inText) + 8
			case "tool-result":
				payload := orUndefined(p, "output", "result")
				switch {
				case wireSafe:
					rest, images := payload, 0
					if vals, ok := contentOutput(payload); ok {
						kept := make([]any, 0, len(vals))
						for _, it := range vals {
							promoted, err := isPromotedToolResultImage(it)
							if err != nil {
								return 0, err
							}
							if promoted {
								images++
							} else {
								kept = append(kept, it)
							}
						}
						if images > 0 {
							ro := payload.(*jsonx.Object).Clone()
							ro.Set("value", kept)
							rest = ro
						}
					}
					total += images * nativeImageTokenEstimate
					if rest == nil {
						total += estimateTextTokens(stringifyWithBinaryPlaceholders(""))
					} else if s, ok := rest.(string); ok {
						total += estimateTextTokens(compaction.SanitizeStringForTokenEstimate(s))
					} else {
						total += estimateTextTokens(stringifyWithBinaryPlaceholders(rest))
					}
					total += estimateInlineBinaryTokens(rest, "")
				default:
					if vals, ok := contentOutput(payload); ok {
						for _, it := range vals {
							io, _ := jsonx.AsObject(it)
							var typ, mt, mime string
							var dataURL, urlStr string
							if io != nil {
								var err error
								if typ, err = jsString(io.Val("type")); err != nil {
									return 0, err
								}
								if mt, err = jsString(io.Val("mediaType")); err != nil {
									return 0, err
								}
								if mime, err = jsString(io.Val("mimeType")); err != nil {
									return 0, err
								}
								dataURL, _ = io.Val("data").(string)
								urlStr, _ = io.Val("url").(string)
							}
							switch {
							case io != nil && io.Val("type") == "text":
								s, err := textOr(io.Val("text"))
								if err != nil {
									return 0, err
								}
								total += estimateTextTokens(s)
							case strings.Contains(typ, "image") || strings.HasPrefix(mt, "image/") || strings.HasPrefix(mime, "image/") ||
								compaction.IsImageDataURLPrefix(dataURL) || compaction.IsImageDataURLPrefix(urlStr):
								total += nativeImageTokenEstimate
							default:
								if it == nil {
									it = ""
								}
								total += estimateTextTokens(stringifyWithBinaryPlaceholders(it))
							}
						}
					} else if s, ok := payload.(string); ok {
						total += estimateTextTokens(compaction.SanitizeStringForTokenEstimate(s))
					} else {
						if payload == nil {
							payload = ""
						}
						total += estimateTextTokens(stringifyWithBinaryPlaceholders(payload))
					}
				}
				total += 8
			case "image", "image_url", "input_image", "file":
				data := ""
				if s, ok := p.Val("image").(string); ok {
					data = s
				} else if s, ok := p.Val("data").(string); ok {
					data = s
				}
				urlStr, _ := p.Val("url").(string)
				mt, err := jsString(orUndefined(p, "mediaType", "mimeType"))
				if err != nil {
					return 0, err
				}
				pt := p.Val("type")
				isImage := pt == "image" || pt == "image_url" || pt == "input_image" ||
					mt == "image" || strings.HasPrefix(mt, "image/") ||
					compaction.IsImageDataURLPrefix(data) || compaction.IsImageDataURLPrefix(urlStr)
				n := jsLength(data)
				switch {
				case wireSafe && !isImage:
					if n == 0 {
						n = 100
					}
					total += n
				case isImage:
					total += nativeImageTokenEstimate
				default:
					if t := (n + 3) / 4; t > 0 {
						total += t
					} else {
						total += 100
					}
				}
			default:
				total += estimateTextTokens(stringifyWithBinaryPlaceholders(p))
			}
		}
		return total, nil
	}
	return 10, nil
}

// estimateToolMessagesTokens is estimateModelMessagesTokens over the
// messages as the bridge request carries them (tool results or a whole step).
func estimateToolMessagesTokens(msgs []ai.ModelMessage, wireSafe bool) (int, error) {
	raw, err := json.Marshal(msgs)
	if err != nil {
		return 0, errEstimate{}
	}
	v, err := jsonx.Parse(raw)
	if err != nil {
		return 0, errEstimate{}
	}
	list, _ := v.([]any)
	total := 0
	for _, m := range list {
		t, err := estimateModelMessageTokens(m, wireSafe)
		if err != nil {
			return 0, err
		}
		total += t
	}
	return total, nil
}

// compactGate holds what the local decision needs from prepare.
type compactGate struct {
	contextWindow  float64
	threshold      float64  // autoCompactSettings.threshold || 80
	outputLimit    *float64 // nil = undefined
	outputExplicit bool     // outputLimit is sent as max_tokens
	// reserveDeducted: contextWindow is already the input budget (the
	// explicit max_tokens was taken out before it was sent), so no further
	// output reserve is subtracted.
	reserveDeducted bool
	wireSafe        bool
}

// gateVerdict is the local decision: local true means Go answered `none`.
type gateVerdict struct {
	// known: the usage-anchored arithmetic ran (usage known, tools priced).
	known bool
	// compact: prepareStepCompaction would go on to compact (the trigger
	// fired or the previous request overflowed).
	compact            bool
	local              bool
	measured, current  float64
	trigger            float64
	in, out, cacheRead float64
}

// decide is prepareStepCompaction's usage-anchored check up to its first
// `none` (the caller has already applied the spacing gate).
func (g *compactGate) decide(u ai.Usage, lastStepTools []ai.ModelMessage) gateVerdict {
	if g == nil || u.InputTokens == nil || *u.InputTokens == 0 {
		return gateVerdict{}
	}
	in := float64(*u.InputTokens)
	out := 0.0
	if u.OutputTokens != nil {
		out = float64(*u.OutputTokens)
	}
	cache := 0.0
	if c := u.InputTokenDetails.CacheReadTokens; c != nil {
		cache = float64(*c)
	}
	toolTokens, err := estimateToolMessagesTokens(lastStepTools, g.wireSafe)
	if err != nil {
		return gateVerdict{}
	}
	measured := computeTotalContextTokens(in, out, cache)
	current := measured + float64(toolTokens) + 50
	reserve := g.reserve()
	trigger := g.trigger()
	// isOverflow: its reserve also falls back on a zero limit.
	ovReserve := reserve
	if !g.reserveDeducted && (ovReserve == 0 || math.IsNaN(ovReserve)) {
		ovReserve = outputTokenMax
	}
	overflowed := g.contextWindow != 0 && measured > g.contextWindow-ovReserve
	v := gateVerdict{known: true, measured: measured, current: current, trigger: trigger, in: in, out: out, cacheRead: cache}
	v.compact = current >= trigger || overflowed
	v.local = !overflowed && current < trigger*localGateMargin
	return v
}

// reserve is the output tokens a request reserves out of the window: the
// whole explicit max_tokens when the turn sends one, else the 32k default
// capped by the model's output limit.
func (g *compactGate) reserve() float64 {
	if g.reserveDeducted {
		return 0
	}
	limit := float64(outputTokenMax)
	if g.outputLimit != nil {
		limit = *g.outputLimit
	}
	if g.outputExplicit && limit > 0 {
		return math.Floor(limit)
	}
	return math.Min(limit, outputTokenMax)
}

// inputBudget is the window left for input once an explicit max_tokens is
// reserved; the model's full window otherwise.
func (g *compactGate) inputBudget() float64 {
	if g.reserveDeducted {
		return g.contextWindow
	}
	if g.outputExplicit && g.outputLimit != nil && *g.outputLimit > 0 {
		return math.Max(8_000, g.contextWindow-math.Floor(*g.outputLimit))
	}
	return g.contextWindow
}

// trigger is prepareStepCompaction's thresholdTokens.
func (g *compactGate) trigger() float64 {
	reserve := g.reserve()
	pct := math.Max(1, math.Min(g.threshold, 95))
	return math.Floor(math.Max(1, math.Min(g.contextWindow*(pct/100), g.contextWindow-reserve)))
}

// decideFull is prepareStepCompaction's whole decision, overhead included:
// with usage, the usage-anchored estimate and isOverflow; without it, the
// heuristic estimate of the step's messages plus the fixed overhead. ok
// false: a value Go cannot price as Node would (Node then decides).
func (g *compactGate) decideFull(u ai.Usage, lastStepTools, messages []ai.ModelMessage, overhead float64) (gateVerdict, bool) {
	if g == nil {
		return gateVerdict{}, false
	}
	if v := g.decide(u, lastStepTools); v.known {
		return v, true
	}
	if u.InputTokens != nil && *u.InputTokens != 0 {
		return gateVerdict{}, false // usage known but its tool results not priceable
	}
	est, err := estimateToolMessagesTokens(messages, g.wireSafe)
	if err != nil {
		return gateVerdict{}, false
	}
	v := gateVerdict{current: float64(est) + overhead + 50, trigger: g.trigger()}
	v.compact = v.current >= v.trigger
	return v, true
}

// computeTotalContextTokens is token-counter's.
func computeTotalContextTokens(in, out, cache float64) float64 {
	if cache > 0 && cache > in {
		return in + cache + out
	}
	return in + out
}

// newCompactGate reads prepare's settings; nil when a field is not the
// plain value the local decision assumes (Node then decides every step).
func newCompactGate(settings json.RawMessage, contextWindow *float64, outputLimit *float64, outputExplicit bool, wireSafe bool) *compactGate {
	if contextWindow == nil || *contextWindow <= 0 {
		return nil
	}
	v, err := jsonx.Parse(settings)
	if err != nil {
		return nil
	}
	o, ok := jsonx.AsObject(v)
	if !ok {
		return nil
	}
	th := 80.0
	switch t := o.Val("threshold").(type) {
	case float64:
		if t != 0 && !math.IsNaN(t) {
			th = t
		}
	case nil:
	default:
		if jsonx.Truthy(t) {
			return nil
		}
	}
	return &compactGate{contextWindow: *contextWindow, threshold: th, outputLimit: outputLimit, outputExplicit: outputExplicit, wireSafe: wireSafe}
}

// sameToolSet reports whether two activeToolNames lists name the same set
// (nil and empty are both "undefined" on the wire: omitempty).
func sameToolSet(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return len(a) == len(b)
	}
	in := make(map[string]bool, len(a))
	for _, n := range a {
		in[n] = true
	}
	seen := make(map[string]bool, len(b))
	for _, n := range b {
		if !in[n] {
			return false
		}
		seen[n] = true
	}
	return len(seen) == len(in)
}

// overheadModel is compactOverheadForWire's view of prepareStepCompaction's
// fixed overhead: estimateTokensFromText(systemPrompt) +
// estimateTokensFromText(JSON.stringify(the active selectedTools)).
type overheadModel struct {
	systemTokens float64
	hasTools     bool // selectedTools defined
	tools        []overheadTool
}

type overheadTool struct {
	name       string
	units, cjk int // of `"name":<JSON>`; units -1: left out by JSON.stringify
}

// newOverheadModel reads prepare's compactOverhead; nil when absent or
// not the shape Node sends.
func newOverheadModel(o *nodebridge.CompactOverhead) *overheadModel {
	if o == nil {
		return nil
	}
	m := &overheadModel{systemTokens: o.SystemPromptTokens}
	if o.Tools == nil {
		return m
	}
	m.hasTools = true
	for _, t := range *o.Tools {
		if len(t) != 3 {
			return nil
		}
		name, ok1 := t[0].(string)
		units, ok2 := t[1].(float64)
		cjk, ok3 := t[2].(float64)
		if !ok1 || !ok2 || !ok3 || units != math.Trunc(units) || cjk != math.Trunc(cjk) || cjk < 0 || units < -1 {
			return nil
		}
		m.tools = append(m.tools, overheadTool{name: name, units: int(units), cjk: int(cjk)})
	}
	return m
}

// tokens prices the overhead for an active tool set as the bridge carries
// it (empty = undefined = every selected tool).
func (m *overheadModel) tokens(active []string) float64 {
	if !m.hasTools {
		return m.systemTokens
	}
	var in map[string]bool
	if len(active) > 0 {
		in = make(map[string]bool, len(active))
		for _, n := range active {
			in[n] = true
		}
	}
	units, cjk, n := 2, 0, 0 // the braces
	for _, t := range m.tools {
		if t.units < 0 || (in != nil && !in[t.name]) {
			continue
		}
		if n > 0 {
			units++ // the comma
		}
		units += t.units
		cjk += t.cjk
		n++
	}
	return m.systemTokens + float64((cjk+1)/2+(units-cjk+3)/4)
}
