package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestHdncSplitShortcut(t *testing.T) {
	mods, key := hdncSplitBinding()
	if mods != ui.Cmd || key != ui.KeyEnter {
		t.Fatal("Cmd+Enter should open the selected new chat in a split")
	}
}
