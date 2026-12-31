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

// bashInput is bashInput.ts's: Bash's input with cross-harness timeout aliases
// (`timeout`, `timeoutSeconds`, `timeout_seconds`) normalized to `timeout_ms`.
//   - `timeout` says no unit: under 1000 is seconds (clamped to 600000), rest ms.
//   - `timeoutSeconds` / `timeout_seconds` explicitly name seconds: positive
//     numbers convert to ms via Math.round(n*1000) and let schema bounds reject
//     out-of-range values loudly.
func bashInput(v any) any {
	in, ok := v.(*jsjson.Object)
	if !ok || in == nil {
		return v
	}
	hasTimeout := in.Has("timeout")
	hasTimeoutSec := in.Has("timeoutSeconds")
	hasTimeoutSecSnake := in.Has("timeout_seconds")
	if !hasTimeout && !hasTimeoutSec && !hasTimeoutSecSnake {
		return v
	}
	out := jsjson.NewObject()
	for _, k := range in.Keys() {
		if k != "timeout" && k != "timeoutSeconds" && k != "timeout_seconds" {
			x, _ := in.Get(k)
			out.Set(k, x)
		}
	}
	if out.Has("timeout_ms") {
		return out
	}
	if hasTimeoutSec || hasTimeoutSecSnake {
		var raw any
		if hasTimeoutSec {
			v, _ := in.Get("timeoutSeconds")
			if v != nil && !jsjson.IsUndefined(v) {
				raw = v
			}
		}
		if raw == nil && hasTimeoutSecSnake {
			v, _ := in.Get("timeout_seconds")
			if v != nil && !jsjson.IsUndefined(v) {
				raw = v
			}
		}
		if raw != nil {
			if s, ok := raw.(string); ok && bashTimeoutDigits.MatchString(s) {
				if n, err := strconv.ParseFloat(s, 64); err == nil {
					raw = n
				}
			}
			if n, ok := raw.(float64); ok && !math.IsNaN(n) && !math.IsInf(n, 0) && n > 0 {
				raw = math.Floor(n*1000 + 0.5)
			}
			out.Set("timeout_ms", raw)
			return out
		}
	}
	if !hasTimeout {
		return out
	}
	timeout, _ := in.Get("timeout")
	if timeout == nil || jsjson.IsUndefined(timeout) {
		return out
	}
	if s, ok := timeout.(string); ok && bashTimeoutDigits.MatchString(s) {
		if n, err := strconv.ParseFloat(s, 64); err == nil {
			timeout = n
		}
	}
	if n, ok := timeout.(float64); ok && n > 0 && n < 1000 {
		// Math.round, for a number above zero.
		timeout = math.Min(math.Floor(n*1000+0.5), 600_000)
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
