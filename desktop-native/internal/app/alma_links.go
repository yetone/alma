package app

// alma:// links in text: a conversation, a message, a file, a new chat, a
// settings page. They open in this window. A reply's own chips and links
// did already (src_refs.go); in an agent's chat and a bot's bubble the click
// handed the link to the system or dropped it, and the menu's Open Link gave
// the system even a chip's inner mark, so both did nothing (GitHub: #1675,
// bitmanzzz).

import (
	"encoding/json"
	"net/url"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/i18n"
)

// almaLinkOf is the alma:// link dest carries, without the marks the
// Markdown view's texts put before one (mzOccScheme, srcPlainScheme); ""
// when dest is no alma:// link.
func almaLinkOf(dest string) string {
	_, u := mzOccSplit(strings.TrimSpace(dest))
	u = strings.TrimPrefix(u, srcPlainScheme)
	if !strings.HasPrefix(strings.ToLower(u), "alma://") {
		return ""
	}
	return u
}

// almaLinkOpen opens the alma:// link dest carries, reporting whether it
// was one: a new chat, a draft or a settings page, a conversation or a
// message, a file in the dock, any other reference where it reads, and the
// pages the system's own links reach (almaRoute).
func (a *App) almaLinkOpen(dest string) bool {
	uri := almaLinkOf(dest)
	if uri == "" {
		return false
	}
	if card := a.srcAlmaCard(uri, ""); card != nil {
		card.open()
		return true
	}
	if a.sessionLinkOpen(uri) {
		return true
	}
	if ref, ok := srcParseRef(uri); ok {
		if ref.kind == "file" || a.artS().hd { // an agent chat's dock has no Mentions
			a.pjOpenReference(uri, a.current)
		} else {
			a.artMentionOpenEphemeral(&artMentionToken{URI: uri, Kind: ref.kind})
		}
		return true
	}
	if u, err := url.Parse(uri); err != nil || !a.almaRoute(u) {
		a.showError(i18n.T("chat.linkMenu.unknownAlma", "This link doesn't lead anywhere in Alma"))
	}
	return true
}

// almaLinkClick is next, a text's link handler, with its alma:// links
// opened here: for a text with no LinkElement that reads them.
func (a *App) almaLinkClick(next func(string, ui.Modifiers) bool) func(string, ui.Modifiers) bool {
	return func(dest string, mods ui.Modifiers) bool {
		if a.almaLinkOpen(dest) {
			return true
		}
		return next != nil && next(dest, mods)
	}
}

// almaRefFile opens a file reference's file where the chat in front opens
// one by its path, for a dock with no workspace to find it in; false when it
// names none, or is a folder.
func (a *App) almaRefFile(payload json.RawMessage) bool {
	var pl struct {
		AbsolutePath string `json:"absolutePath"`
		IsDirectory  bool   `json:"isDirectory"`
	}
	_ = json.Unmarshal(payload, &pl)
	if pl.AbsolutePath == "" || pl.IsDirectory {
		return false
	}
	if a.artS().hd {
		return a.hdcOpenFileLink(pl.AbsolutePath, 0) // hdc_filelinks.go
	}
	a.tsOpenFileRef(pl.AbsolutePath)
	return true
}
