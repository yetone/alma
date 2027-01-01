//go:build !js

package app

// Bot routines use the local zone. Ordinary desktop tasks keep the
// scheduler's configured default.
func cronFormZone(bot bool) string {
	if bot {
		return ianaZone()
	}
	return ""
}
