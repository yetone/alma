package herdr

import (
	"encoding/hex"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// The two defaults a local shell can query with OSC 10 and 11. Only
// forward the colors we recognize, never arbitrary terminal.run options.
type terminalDisplay struct{ fg, bg string }

func parseDisplay(v any) terminalDisplay {
	fg, _ := ccGet(v, "fg").(string)
	bg, _ := ccGet(v, "bg").(string)
	for _, s := range []string{fg, bg} {
		if len(s) != 7 || s[0] != '#' {
			return terminalDisplay{}
		}
		if _, err := hex.DecodeString(s[1:]); err != nil {
			return terminalDisplay{}
		}
	}
	return terminalDisplay{fg, bg}
}

func (d terminalDisplay) object() *jsonx.Object {
	return obj("fg", d.fg, "bg", d.bg)
}

func (d terminalDisplay) addTo(p *jsonx.Object) {
	if d.fg != "" {
		p.Set("display", d.object())
	}
}
