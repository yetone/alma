package app

import (
	"slices"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

func TestHdsPickSpan(t *testing.T) {
	k := func(p string) hdsPickKey { return hdsPickKey{host: "local", pane: p} }
	rows := []hdsPickKey{k("a"), k("b"), k("c"), k("d")}
	for _, c := range []struct {
		from, to string
		want     []hdsPickKey
	}{
		{"b", "d", rows[1:4]},
		{"d", "b", rows[1:4]}, // upwards too
		{"c", "c", rows[2:3]},
		{"gone", "b", nil}, // the row it began at has closed
	} {
		if got := hdsPickSpan(rows, k(c.from), k(c.to)); !slices.Equal(got, c.want) {
			t.Errorf("%s to %s: %v, want %v", c.from, c.to, got, c.want)
		}
	}
}

func TestHdsPickRuns(t *testing.T) {
	for _, c := range []struct {
		pn   herdr.Pane
		want bool
	}{
		{herdr.Pane{Agent: "claude", AgentStatus: herdr.StatusWorking}, true},
		{herdr.Pane{Agent: "claude", AgentStatus: herdr.StatusBlocked}, true},
		{herdr.Pane{Agent: "claude", AgentStatus: herdr.StatusIdle}, false},
		{herdr.Pane{Agent: "claude", AgentStatus: herdr.StatusWorking, Sleeping: true}, false},
		{herdr.Pane{AgentStatus: herdr.StatusWorking}, false}, // a plain terminal
	} {
		if got := hdsPickRuns(c.pn); got != c.want {
			t.Errorf("%+v: %v, want %v", c.pn, got, c.want)
		}
	}
}
