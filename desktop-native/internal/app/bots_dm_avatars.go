package app

import "strings"

// A bot's 1:1 DM bubble stream can show the bot's avatar beside the first
// reply of each consecutive group (ui.botDMAvatars) and the user's own
// avatar beside the first message of each consecutive group
// (ui.botDMUserAvatar), both default off (preserving the legacy layout).
// The user's avatar token (geometric face, custom emoji, or picture id saved
// via /api/bots/pictures) and color live in ui.* preferences.
// Switched in Settings → User Interface → Advanced.
const (
	botDMAvatarsKey        = "botDMAvatars"
	botDMAvatarsPath       = "ui." + botDMAvatarsKey
	botDMUserAvatarKey     = "botDMUserAvatar"
	botDMUserAvatarPath    = "ui." + botDMUserAvatarKey
	botUserAvatarKey       = "botUserAvatar"
	botUserAvatarPath      = "ui." + botUserAvatarKey
	botUserAvatarColorKey  = "botUserAvatarColor"
	botUserAvatarColorPath = "ui." + botUserAvatarColorKey
	botUserAvatarSeed      = "user"
)

// botDMAvatars reports whether bot DMs show the bot's avatar in bubble view.
// The choice is this window's, for a remote computer's DMs too.
func (a *App) botDMAvatars() bool {
	return truthy(a.rcRoot().settingAt(botDMAvatarsPath))
}

func (a *App) botDMSetAvatars(on bool) {
	r := a.rcRoot()
	r.sbSaveLocalUI(map[string]any{botDMAvatarsKey: on})
	if r.win != nil {
		r.win.Invalidate()
	}
}

// botDMUserAvatar reports whether bot DMs show the user's avatar in bubble view.
// The choice is this window's, for a remote computer's DMs too.
func (a *App) botDMUserAvatar() bool {
	return truthy(a.rcRoot().settingAt(botDMUserAvatarPath))
}

func (a *App) botDMSetUserAvatar(on bool) {
	r := a.rcRoot()
	r.sbSaveLocalUI(map[string]any{botDMUserAvatarKey: on})
	if r.win != nil {
		r.win.Invalidate()
	}
}

// botUserAvatar returns the user's chosen avatar token (or nil for the
// default geometric face) and color hex (defaulting to botAvatarDefaultColor).
func (a *App) botUserAvatar() (avatar *string, colorHex string) {
	r := a.rcRoot()
	if raw, _ := r.settingAt(botUserAvatarPath).(string); strings.TrimSpace(raw) != "" {
		s := strings.TrimSpace(raw)
		avatar = &s
	}
	if raw, _ := r.settingAt(botUserAvatarColorPath).(string); strings.TrimSpace(raw) != "" {
		colorHex = strings.TrimSpace(raw)
	} else {
		colorHex = botAvatarDefaultColor
	}
	return avatar, colorHex
}

func (a *App) botSetUserAvatar(avatar, colorHex string) {
	r := a.rcRoot()
	r.sbSaveLocalUI(map[string]any{
		botUserAvatarKey:      avatar,
		botUserAvatarColorKey: colorHex,
	})
	if r.win != nil {
		r.win.Invalidate()
	}
}
