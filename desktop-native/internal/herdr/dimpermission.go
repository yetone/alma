package herdr

import "strings"

// applyDimPermission is flags with Dim's permission preset of mode, as the
// server writes it (server-go/internal/herdr/dimpermission.go): the session
// keeps its preset, so a chat asked to ask says so; a read-only one stays so.
func applyDimPermission(flags []string, mode string) []string {
	preset, had := "workspace-write", ""
	if mode == PermissionModeBypass {
		preset = "full-access"
	}
	rest := make([]string, 0, len(flags))
	for i := 0; i < len(flags); i++ {
		if flags[i] == "--" {
			rest = append(rest, flags[i:]...)
			break
		}
		if v, ok := strings.CutPrefix(flags[i], "--permission="); ok {
			had = v
		} else if flags[i] == "--permission" && i+1 < len(flags) {
			i++
			had = flags[i]
		} else {
			rest = append(rest, flags[i])
		}
	}
	if mode == PermissionModeAsk && had == "read-only" {
		return append([]string(nil), flags...)
	}
	return append([]string{"--permission", preset}, rest...)
}
