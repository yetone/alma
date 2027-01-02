package app

import (
	"regexp"
	"slices"
	"strings"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// What the agents' side is called: the multiplexers that run there. It is
// Herdr where there is no Rex, Rex where that is the only one.

// hdsNameOf names the side by its host's snapshot.
func hdsNameOf(s herdr.Snapshot) string {
	switch {
	case !slices.Contains(s.Backends, "rex"):
		return "Herdr"
	case slices.Contains(s.Backends, "herdr"):
		return "Herdr · Rex"
	}
	return "Rex"
}

// hdsPaneName is the multiplexer a pane is in.
func hdsPaneName(pane string) string {
	if strings.HasPrefix(pane, "rx:") {
		return "Rex"
	}
	return "Herdr"
}

// hdsOwnerName is the one a dock's owner ("hd:host:pane") is in.
func hdsOwnerName(owner string) string {
	if strings.Contains(owner, ":rx:") {
		return "Rex"
	}
	return "Herdr"
}

// hdsAlertName is the one the chat at path is in.
func hdsAlertName(path string) string {
	_, pane, _ := herdr.AgentsRoute(path)
	return hdsPaneName(pane)
}

// hdsName is hdsNameOf the computer shown.
func (a *App) hdsName() string { return hdsNameOf(a.rcRoot().hdsSelected().State.Snapshot) }

var hdsNameWord = regexp.MustCompile(`[Hh]erdr(?: Core| TUI)?`)

// hdsNamed is a translated text about Herdr, said of name instead. Herdr
// Core and the herdr TUI keep theirs: those are the programs themselves.
func hdsNamed(text, name string) string {
	if name == "Herdr" {
		return text
	}
	name = strings.ReplaceAll(name, " · ", "/")
	return hdsNameWord.ReplaceAllStringFunc(text, func(w string) string {
		if len(w) > len("Herdr") {
			return w
		}
		return name
	})
}
