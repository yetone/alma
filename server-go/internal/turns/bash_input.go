package turns

import (
	"math"
	"slices"
	"strconv"

	"github.com/yetone/alma/server-go/ai/jsjson"
	"github.com/yetone/alma/server-go/internal/lazyre"
)

const (
	bashMinTimeoutMs      = 1000
	bashMinTimeoutMessage = "Too small: timeout_ms is in milliseconds and at least 1000 (one second); 120 seconds is 120000"
)

var bashTimeoutDigits = lazyre.New(`^[0-9]+(\.[0-9]+)?$`)

// bashTimeoutNames is BASH_TIMEOUT_NAMES: the other names a limit comes
// under, the ones that say their unit first.
var bashTimeoutNames = []string{"timeoutSeconds", "timeout_seconds", "timeout"}

// hasBashTimeoutAlias: the limit is written under one of bashTimeoutNames.
func hasBashTimeoutAlias(in *jsjson.Object) bool {
	return slices.ContainsFunc(bashTimeoutNames, in.Has)
}

// bashInput is bashInput.ts's: Bash's input with a `timeout`, the limit's old
// name, read as the `timeout_ms` it is now. That name says no unit, so its
// size does: under 1000 is seconds (at most the ten minutes a command may
// have), the rest is milliseconds (postmortem 491). `timeoutSeconds` and
// `timeout_seconds`, other harnesses' names (#1629), are seconds whatever
// their size. An explicit `timeout_ms` wins.
func bashInput(v any) any {
	in, ok := v.(*jsjson.Object)
	if !ok || in == nil || !hasBashTimeoutAlias(in) {
		return v
	}
	out := jsjson.NewObject()
	for _, k := range in.Keys() {
		if !slices.Contains(bashTimeoutNames, k) {
			x, _ := in.Get(k)
			out.Set(k, x)
		}
	}
	var name string
	var timeout any
	for _, k := range bashTimeoutNames {
		if x, _ := in.Get(k); x != nil && !jsjson.IsUndefined(x) {
			name, timeout = k, x
			break
		}
	}
	if out.Has("timeout_ms") || name == "" {
		return out
	}
	if s, ok := timeout.(string); ok && bashTimeoutDigits.MatchString(s) {
		if n, err := strconv.ParseFloat(s, 64); err == nil {
			timeout = n
		}
	}
	if n, ok := timeout.(float64); ok && n > 0 && (name != "timeout" || n < 1000) {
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
