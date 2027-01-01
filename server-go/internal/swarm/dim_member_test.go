package swarm

import (
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// A Dim is a member like the others, and so is the helper it adds
// (X: @T_t__biu).
func TestAddDimMember(t *testing.T) {
	r := newRig(t)
	last := func(title string) {
		t.Helper()
		all := r.herdr.startsCopy()
		if s := all[len(all)-1]; s.Val("agent") != "dim" || s.Val("title") != title {
			t.Fatal(jsonx.MarshalString(s))
		}
	}
	r.add("pane", "w1:p1", "name", "seed", "brief", "b")
	res := r.add("pane", "w1:p1", "name", "scout", "brief", "Look around.", "agent", "dim")
	last("scout")
	r.add("pane", res.Added[0].Pane, "name", "helper", "brief", "Help scout.")
	last("helper")
}
