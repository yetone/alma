package app

// App.tsx's onboarding order: the Permissions step (macOS, not yet
// dismissed) follows the cinematic or stands alone for a returning user,
// and only handlePermissionsComplete marks hasLaunchedBefore and starts
// the reveal. Before, cvOnbComplete revealed the main window and the
// permissions gate hid it again a frame later, and a returning user was
// marked launched before seeing the step.

// c3OnbPermFollows reports whether the Permissions step comes next, and
// if so shows it (hideAllImmediately, as loadOnboardingState does).
func (a *App) c3OnbPermFollows() bool {
	if a.easytierMode {
		return false
	}
	if a.settingsTree == nil || !pjPermAuto() || pjPermGOOS != "darwin" {
		return false
	}
	o, _ := a.settingsTree["onboarding"].(map[string]any)
	if truthy(o["permissionsDismissed"]) {
		return false
	}
	s := &a.pj().perm
	s.decided, s.shown = true, true
	a.cgRevealHide()
	return true
}
