package herdr

import "strings"

// Dim's permission presets (`--permission PRESET`): read-only refuses every
// change without a word, workspace-write asks, auto-review lets a model decide
// and full-access asks for nothing.
const (
	dimReadOnly   = "read-only"
	dimWrite      = "workspace-write"
	dimAutoReview = "auto-review"
	dimFull       = "full-access"
)

// dimPreset is the preset args start Dim with, "" for none.
func dimPreset(args []string) string {
	preset := ""
	for i := 0; i < len(args) && args[i] != "--"; i++ {
		if args[i] == "--permission" && i+1 < len(args) {
			i++
			preset = args[i]
		} else if v, ok := strings.CutPrefix(args[i], "--permission="); ok {
			preset = v
		}
	}
	return preset
}

// dimPermissionMode is Alma's name for a preset. A new chat starts on
// workspace-write.
func dimPermissionMode(preset string) string {
	switch preset {
	case dimFull:
		return PermissionModeBypass
	case dimAutoReview:
		return PermissionModeAuto
	}
	return PermissionModeAsk
}

// applyDimPermission is flags with the preset of mode. Dim keeps the preset
// in the session, so one opened again to ask is told so: without the flag it
// would stay on full access. A read-only chat asked to ask stays read-only.
func applyDimPermission(flags []string, mode string) []string {
	preset := dimWrite
	if mode == PermissionModeBypass {
		preset = dimFull
	} else if dimPreset(flags) == dimReadOnly {
		return flags
	}
	out := []string{"--permission", preset}
	for i := 0; i < len(flags); i++ {
		if flags[i] == "--" {
			return append(out, flags[i:]...)
		}
		if flags[i] == "--permission" {
			i++
			continue
		}
		if !strings.HasPrefix(flags[i], "--permission=") {
			out = append(out, flags[i])
		}
	}
	return out
}
