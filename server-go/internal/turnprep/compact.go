package turnprep

// G7 step 4.2d: the turn's autoCompactSettings (shared/lib/autoCompactDefaults.ts
// resolveAutoCompactSettings over the settings row) and contextWindow
// (prepareTurnRequest: with compaction on, resolveModelCapabilities'
// contextWindow for a database provider, clamped by contextLimits.ts
// effectiveContextWindow's observed rejections in
// <userData>/context-limits.json). Compared with turn_run's and adopted when
// they agree.

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strconv"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/nodebridge"
)

func finiteNumber(v any) (float64, bool) {
	f, ok := v.(float64)
	return f, ok && !math.IsNaN(f) && !math.IsInf(f, 0)
}

// AutoCompact is resolveAutoCompactSettings of the parsed settings (nil: no
// row), in its key order, as the turn_run frame and the prepare answer carry
// it (go-turn-bridge.ts toWire: an undefined summaryModel crosses as null).
func AutoCompact(settings *jsonx.Object) *jsonx.Object {
	o := jsonx.NewObject()
	var raw *jsonx.Object
	if settings != nil {
		if chat, ok := jsonx.AsObject(settings.Val("chat")); ok {
			raw, _ = jsonx.AsObject(chat.Val("autoCompact"))
		}
	}
	if raw == nil {
		o.Set("enabled", true)
		o.Set("threshold", 80.0)
		o.Set("keepRecentMessages", 4.0)
		o.Set("summaryModel", nil)
		return o
	}
	if b, ok := raw.Val("enabled").(bool); ok {
		o.Set("enabled", b)
	} else {
		o.Set("enabled", true)
	}
	if f, ok := finiteNumber(raw.Val("threshold")); ok {
		o.Set("threshold", f)
	} else {
		o.Set("threshold", 80.0)
	}
	if f, ok := finiteNumber(raw.Val("keepRecentMessages")); ok {
		o.Set("keepRecentMessages", f)
	} else {
		o.Set("keepRecentMessages", 4.0)
	}
	if s, ok := raw.Val("summaryModel").(string); ok {
		o.Set("summaryModel", s)
	} else {
		o.Set("summaryModel", nil)
	}
	return o
}

// ObservedLimits reads <dataDir>/context-limits.json as initContextLimits
// does (entries whose rejectedAt or acceptedAt is a number); a missing or
// unreadable file is an empty store.
func ObservedLimits(dataDir string) map[string]*jsonx.Object {
	out := map[string]*jsonx.Object{}
	b, err := os.ReadFile(filepath.Join(dataDir, "context-limits.json"))
	if err != nil {
		return out
	}
	v, err := jsonx.Parse(b)
	o, ok := jsonx.AsObject(v)
	if err != nil || !ok {
		return out
	}
	for _, k := range o.Keys() {
		if e, ok := jsonx.AsObject(o.Val(k)); ok && limitEntry(e) {
			out[k] = e
		}
	}
	return out
}

// limitEntry: initContextLimits keeps an entry whose rejectedAt or
// acceptedAt is a number.
func limitEntry(e *jsonx.Object) bool {
	_, rej := e.Val("rejectedAt").(float64)
	_, acc := e.Val("acceptedAt").(float64)
	return rej || acc
}

// EffectiveContextWindow is contextLimits.ts effectiveContextWindow (fallback
// 128k); ok false: an observed entry JavaScript would read otherwise.
// outputReserve is the maxOutputTokens a request sends explicitly (0 when the
// model's capability is not sent): the provider counts it against the window,
// so the effective input budget is the window less that reserve.
func EffectiveContextWindow(observed map[string]*jsonx.Object, modelKey string, declared, outputReserve float64) (float64, bool) {
	window := 128_000.0
	if declared > 0 {
		window = declared
	}
	if window > 16_000_000 { // contextLimits.ts IMPLAUSIBLE_WINDOW
		window = 128_000
	}
	guessed := !(declared > 0 && declared <= 16_000_000)
	if e := observed[modelKey]; e != nil {
		floor := 0.0
		switch a := e.Val("acceptedAt").(type) {
		case nil:
		case float64:
			floor = a
		default:
			return 0, false
		}
		if rej, ok := e.Val("rejectedAt").(float64); ok {
			window = math.Min(window, math.Max(math.Floor(rej*0.85), floor))
		}
		// A window nothing declares grows to what the provider took; a
		// declared one (the user's own above all) is never raised.
		if guessed {
			window = math.Max(window, floor)
		}
	}
	if math.IsNaN(outputReserve) || math.IsInf(outputReserve, 0) || outputReserve < 0 {
		outputReserve = 0
	}
	return math.Max(8_000, window-math.Floor(outputReserve)), true
}

// Compact is what Go built: the settings, and the window (nil: none, as
// with compaction off), or why.
type Compact struct {
	Settings    *jsonx.Object
	SettingsWhy string
	Window      *float64
	WindowWhy   string
	// OutputLimit (G7 (d) step 1) is the capabilities' maxOutputTokens
	// prepare keeps as autoCompactMaxOutputTokens (compactOutputLimit):
	// nil with auto-compact off or a model with none. Known when WindowWhy
	// and OutputWhy are "".
	OutputLimit *float64
	OutputWhy   string
	// OutputExplicit is whether the turn sends that maxOutputTokens as
	// max_tokens (the provider requires it, or the user overrode it): the
	// provider then counts it against the window, so compaction reserves
	// the whole value instead of the 32k default.
	OutputExplicit bool
}

func checkAutoCompact(q *Request, p *nodebridge.TurnPrepareResponse) []Outcome {
	o := Outcome{Part: "auto compact"}
	w := Outcome{Part: "context window"}
	c := q.Compact
	if c == nil {
		o.Why, w.Why = "no history section", "no history section"
		return []Outcome{o, w}
	}
	if c.SettingsWhy != "" {
		o.Why = c.SettingsWhy
	} else if a, b := jsonx.Marshal(c.Settings), []byte(p.AutoCompactSettings); !bytes.Equal(a, b) {
		o.Diff = firstDiff(a, b)
	} else {
		o.Agrees = true
		p.AutoCompactSettings = json.RawMessage(a) // adopted
	}
	if c.WindowWhy != "" {
		w.Why = c.WindowWhy
		return []Outcome{o, w}
	}
	num := func(f *float64) []byte {
		if f == nil {
			return []byte("null")
		}
		return []byte(strconv.FormatFloat(*f, 'f', -1, 64))
	}
	if a, b := num(c.Window), num(p.ContextWindow); !bytes.Equal(a, b) {
		w.Diff = firstDiff(a, b)
		return []Outcome{o, w}
	}
	w.Agrees = true
	if c.Window == nil {
		p.ContextWindow = nil
	} else {
		v := *c.Window
		p.ContextWindow = &v // adopted
	}
	return []Outcome{o, w}
}
