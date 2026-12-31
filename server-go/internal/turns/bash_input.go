package turns

import (
	"math"
	"strconv"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/internal/lazyre"
)

const (
	bashMinTimeoutMs      = 1000
	bashMinTimeoutMessage = "Too small: timeout_ms is in milliseconds and at least 1000 (one second); 120 seconds is 120000"
)

var bashTimeoutDigits = lazyre.New(`^[0-9]+(\.[0-9]+)?$`)

// bashInput is bashInput.ts's: Bash's input with a `timeout`, the limit's old
// name, read as the `timeout_ms` it is now. That name says no unit, so its
// size does: under 1000 is seconds (at most the ten minutes a command may
// have), the rest is milliseconds (postmortem 491).
func bashInput(v any) any {
	in, ok := v.(*jsjson.Object)
	if !ok || in == nil || (!in.Has("timeout") && !in.Has("timeoutSeconds") && !in.Has("timeout_seconds")) {
		return v
	}
	out := jsjson.NewObject()
	for _, k := range in.Keys() {
		if k != "timeout" && k != "timeoutSeconds" && k != "timeout_seconds" {
			x, _ := in.Get(k)
			out.Set(k, x)
		}
	}
	var timeout any
	explicit := false
	for _, k := range []string{"timeoutSeconds", "timeout_seconds", "timeout"} {
		if val, ok := in.Get(k); ok && val != nil && !jsjson.IsUndefined(val) {
			timeout, explicit = val, k != "timeout"
			break
		}
	}
	if out.Has("timeout_ms") || timeout == nil || jsjson.IsUndefined(timeout) {
		return out
	}
	if s, ok := timeout.(string); ok && bashTimeoutDigits.MatchString(s) {
		if n, err := strconv.ParseFloat(s, 64); err == nil {
			timeout = n
		}
	}
	if n, ok := timeout.(float64); ok && !math.IsNaN(n) && !math.IsInf(n, 0) && n > 0 {
		if explicit {
			timeout = math.Floor(n*1000 + 0.5)
		} else if n < 1000 {
			timeout = math.Min(math.Floor(n*1000+0.5), 600_000)
		}
	}
	out.Set("timeout_ms", timeout)
	return out
}

// nativeInput is the schema's z.preprocess, for the tools that have one.
func nativeInput(kind string, v any) any {
	if kind == "Bash" {
		return bashInput(v)
	}
	return v
}
