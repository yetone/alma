package app

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
	"github.com/yetone/alma/desktop-native/internal/theme"
)

const accountMaskPrefKey = "alma-mask-accounts"

// maskAccountEmail obscures the middle of an email address (or identifier) so
// screenshots and screen shares do not leak full personal addresses.
// Example: "alex.rivera@example.com" -> "al***a@example.com".
func maskAccountEmail(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	local, domain, isEmail := strings.Cut(s, "@")
	if isEmail && domain != "" {
		r := []rune(local)
		switch len(r) {
		case 0:
			return s
		case 1:
			return "*@" + domain
		case 2:
			return string(r[0]) + "***@" + domain
		case 3:
			return string(r[0]) + "***" + string(r[2]) + "@" + domain
		default:
			return string(r[:2]) + "***" + string(r[len(r)-1]) + "@" + domain
		}
	}
	r := []rune(s)
	if len(r) <= 3 {
		return s
	}
	return string(r[:2]) + "***" + string(r[len(r)-1])
}

// accountEmailsMasked reports whether account emails should be masked in UI.
// Defaults to true for privacy until the user explicitly toggles reveal.
func (a *App) accountEmailsMasked() bool {
	g := &a.sb.quota
	if !g.maskRead {
		g.maskRead = true
		g.mask = true
		if raw, ok := cvLocalGet(accountMaskPrefKey); ok {
			g.mask = raw != "0" && raw != "false"
		}
	}
	return g.mask
}

func (a *App) toggleAccountEmailsMasked() {
	g := &a.sb.quota
	next := !a.accountEmailsMasked()
	g.mask = next
	g.maskRead = true
	if next {
		cvLocalSet(accountMaskPrefKey, "1")
	} else {
		cvLocalSet(accountMaskPrefKey, "0")
	}
}

func (a *App) displayAccountEmail(email string) string {
	if a.accountEmailsMasked() {
		return maskAccountEmail(email)
	}
	return strings.TrimSpace(email)
}

// accountMaskButton draws the compact eye/eye-off privacy toggle button.
func (a *App) accountMaskButton(c *ui.Context, p *theme.Palette, key string) {
	masked := a.accountEmailsMasked()
	icon := artFIEye
	label := i18n.T("sidebar.quota.maskEmails", "Mask account emails")
	if masked {
		icon = artFIEyeOff
		label = i18n.T("sidebar.quota.showEmails", "Show full emails")
	}
	b := ui.ButtonBase(c.Key(key)).Size(22.75, 22.75).Shrink(0).Radius(radiusSm).
		Justify(ui.Center).AlignItems(ui.Center).Label(label).Tooltip(label)
	if b.Hovered() {
		b.Background(p.Muted)
	}
	b.Children(func() {
		ui.Icon(c, icon).Size(12, 12).TextColor(p.MutedForeground)
	})
	if b.Clicked() {
		a.toggleAccountEmailsMasked()
	}
}
