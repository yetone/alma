package app

import (
	"testing"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

// The agents' side is named after what runs there.
func TestHdsName(t *testing.T) {
	for _, c := range []struct{ snap, want string }{
		{`{}`, "Herdr"},
		{`{"backends":["rex"]}`, "Rex"},
		{`{"backends":["herdr","rex"]}`, "Herdr · Rex"},
	} {
		if got := hdsNameOf(herdr.ParseSnapshotJSON([]byte(c.snap))); got != c.want {
			t.Errorf("%s: %q, want %q", c.snap, got, c.want)
		}
	}
	for _, c := range []struct{ text, name, want string }{
		{"herdr isn't running", "Herdr", "herdr isn't running"},
		{"herdr isn't running", "Rex", "Rex isn't running"},
		{"仅 Herdr", "Rex", "仅 Rex"},
		{"Alma and Herdr", "Herdr · Rex", "Alma and Herdr/Rex"},
		{"Herdr Core or the herdr TUI", "Rex", "Herdr Core or the herdr TUI"},
	} {
		if got := hdsNamed(c.text, c.name); got != c.want {
			t.Errorf("%q as %s: %q, want %q", c.text, c.name, got, c.want)
		}
	}
	if hdsPaneName("rx:block:1") != "Rex" || hdsPaneName("hc:p1") != "Herdr" ||
		hdsOwnerName("hd:local:rx:block:1") != "Rex" || hdsOwnerName("hd:local:hc:p1") != "Herdr" ||
		hdsAlertName(herdr.PaneRoute("local", "rx:block:1")) != "Rex" {
		t.Error("a chat's own multiplexer")
	}
}
