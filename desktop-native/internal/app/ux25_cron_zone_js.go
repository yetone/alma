//go:build js

package app

import "syscall/js"

// Go's wasm time.Local only knows today's offset. Give the scheduler
// the browser's IANA zone so 09:00 stays 09:00 across clock changes.
func cronFormZone(_ bool) string {
	intl := js.Global().Get("Intl")
	if intl.Truthy() && intl.Get("DateTimeFormat").Type() == js.TypeFunction {
		zone := intl.Call("DateTimeFormat").Call("resolvedOptions").Get("timeZone")
		if zone.Type() == js.TypeString {
			return zone.String()
		}
	}
	return "" // use the scheduler's default
}
