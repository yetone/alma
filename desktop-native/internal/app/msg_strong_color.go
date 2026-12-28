package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
)

// Settings → User Interface → Advanced → Bold Text Color (ui.strongColor;
// Discord: WuSix): the ink of a reply's bold words, a hex colour. Unset,
// they keep the theme's foreground (msgProseTheme).
const msgStrongPath = "ui.strongColor"

// Keep the six settings independent so a reset or a sync of one level
// leaves the others alone.
func msgHeadingKeys() [6]string {
	return [6]string{"h1Color", "h2Color", "h3Color", "h4Color", "h5Color", "h6Color"}
}

type msgTextColors struct {
	strong   string
	headings [6]string
}

func (a *App) msgTextColors() msgTextColors {
	settings, _ := a.polSetting("ui").(map[string]any)
	var colors msgTextColors
	colors.strong, _ = settings["strongColor"].(string)
	for i, key := range msgHeadingKeys() {
		colors.headings[i], _ = settings[key].(string)
	}
	return colors
}

// Unset or invalid overrides leave the current theme's ink in place.
func msgTextColor(v any) (ui.Color, bool) {
	s, _ := v.(string)
	s = strings.TrimSpace(s)
	if !tcHexInputRe.MatchString(s) {
		return ui.Color{}, false
	}
	return ui.Hex(tcExpandHex(s)), true
}

// msgHex is c as #rrggbb, the picker's value for the theme's own ink.
func msgHex(c ui.Color) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }
