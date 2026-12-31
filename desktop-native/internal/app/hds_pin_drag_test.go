package app

import (
	"slices"
	"testing"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

func TestHdsMovePins(t *testing.T) {
	is := func(ids ...string) func(string) bool { return func(id string) bool { return slices.Contains(ids, id) } }
	pins := []string{"a", "g1", "gone", "g2", "b"}
	for _, c := range []struct {
		name           string
		moving, anchor func(string) bool
		after          bool
		want           []string
	}{
		{"up", is("b"), is("a"), false, []string{"b", "a", "g1", "gone", "g2"}},
		{"down", is("a"), is("b"), true, []string{"g1", "gone", "g2", "b", "a"}},
		{"a group moves whole", is("g1", "g2"), is("b"), true, []string{"a", "gone", "b", "g1", "g2"}},
		{"right after a group", is("b"), is("g1", "g2"), true, []string{"a", "g1", "b", "gone", "g2"}},
		{"where it is", is("a"), is("g1", "g2"), false, nil},
		{"no anchor", is("a"), is("x"), false, nil},
	} {
		if got := hdsMovePins(pins, c.moving, c.anchor, c.after); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestHdsPinDrag(t *testing.T) {
	r := newHdsTreeRig(t, false)
	a, tt := r.a, r.tt
	const plan, queue, price, mock = "Plan the release", "Move the queue to SQLite", "Rewrite the pricing page", "Compare the two mock-ups"
	g := herdr.ThreadGroup{ID: "grp_x", Name: "Project X"}
	a.hdsSaveLocalGroups("local", map[string]herdr.ThreadGroup{"t2": g, "t5": g})
	a.hdsSaveLocalPins("local", []string{"t1", "t2", "t5", "t6"})
	tt.Invalidate()
	r.settle()

	drag := func(src, dst string, below bool) {
		t.Helper()
		from, ok := tt.Find(src)
		to, ok2 := tt.Find(dst)
		if !ok || !ok2 {
			t.Fatalf("missing %q or %q: %q", src, dst, tt.Texts())
		}
		y := to.Y + 2
		if below {
			y = to.Y + to.H - 2
		}
		tt.Press(120, from.Y+from.H/2)
		tt.Move(122, from.Y+from.H/2+6)
		tt.Move(122, y)
		tt.Release(122, y)
		r.settle()
		if a.hds.pinDrag != nil || a.hds.split != nil {
			t.Fatal("the drag did not end")
		}
	}
	check := func(pins []string, rows ...string) {
		t.Helper()
		if got := a.hdsPinnedTabs("local"); !slices.Equal(got, pins) {
			t.Fatalf("pins %q, want %q", got, pins)
		}
		last := float32(-1)
		for _, text := range rows {
			b, ok := tt.Find(text)
			if !ok || b.Y <= last {
				t.Fatalf("%q is not in its place of %q: %q", text, rows, tt.Texts())
			}
			last = b.Y
		}
	}
	check([]string{"t1", "t2", "t5", "t6"}, plan, g.Name, queue, price, mock)

	drag(mock, plan, false) // a chat, above another
	check([]string{"t6", "t1", "t2", "t5"}, mock, plan, g.Name, queue, price)

	drag(g.Name, mock, false) // a group, by its header
	check([]string{"t2", "t5", "t6", "t1"}, g.Name, queue, price, mock, plan)
	if a.hdsGroupCollapsed("local", g.ID) {
		t.Fatal("dragging a group's header folded it")
	}

	drag(plan, g.Name, false) // a chat, above a group
	check([]string{"t1", "t2", "t5", "t6"}, plan, g.Name, queue, price, mock)

	// Let go away from the pins, nothing moves.
	from, _ := tt.Find(mock)
	over, _ := tt.Find(plan)
	tt.Press(120, from.Y+from.H/2)
	tt.Move(120, over.Y+2)
	tt.Release(120, 690)
	r.settle()
	check([]string{"t1", "t2", "t5", "t6"}, plan, g.Name, queue, price, mock)

	// A press that does not move still folds the group.
	a.hds.dragged = a.hds.dragged.AddDate(-1, 0, 0)
	if err := tt.Click(g.Name); err != nil {
		t.Fatal(err)
	}
	r.settle()
	if !a.hdsGroupCollapsed("local", g.ID) {
		t.Fatal("a click no longer folds the group")
	}
}
