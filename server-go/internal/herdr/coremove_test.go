package herdr

import (
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// tab.move with a workspace_id takes the tab to the end of that workspace,
// its terminals as they are; one left empty stays listed, and a workspace of
// another computer is refused.
func TestTabMoveToWorkspace(t *testing.T) {
	rig := func() (*ccallHC, *CoreSource) {
		dir := t.TempDir()
		label := func(id string) *jsonx.Object { return obj(SpaceLabel, id) }
		h := &ccallHC{
			machines: []any{obj("name", "mini", "target", "me@mini")},
			terminals: []any{
				obj("address", "t1", "state", "live", "cwd", dir, "labels", label("s1")),
				obj("address", "t2", "state", "live", "cwd", dir, "labels", label("s1")),
				obj("address", "t3", "state", "live", "cwd", dir, "labels", label("s2")),
				obj("address", "mini/t4", "state", "live", "cwd", "/srv/app", "labels", label("s3")),
				obj("address", "t5", "state", "live", "cwd", dir, "labels", label("s4")), // no window entry
			},
			doc: obj("version", 1.0, "value", obj("spaces", []any{
				obj("id", "s1", "folder", dir, "name", "one", "tabs", []any{lostTab("a", "t1"), lostTab("b", "t2")}),
				obj("id", "s2", "folder", dir, "name", "two", "tabs", []any{lostTab("c", "t3")}),
				obj("id", "s3", "folder", nil, "name", "far", "tabs", []any{lostTab("d", "mini/t4")}),
			})),
		}
		return h, NewCoreSource(h, CoreSourceOptions{Home: "/home/me", AppRunning: func() bool { return false }, Now: func() float64 { return 1_000 }})
	}
	move := func(src *CoreSource, tab, ws string) error {
		_, err := src.Call("tab.move", obj("tab_id", "hc:"+tab, "workspace_id", "hc:"+ws), time.Second)
		return err
	}
	// where is each tab's workspace, in the snapshot's order; the fake keeps
	// the labels as they were, as hc does until terminal.label lands.
	where := func(src *CoreSource) string {
		t.Helper()
		snap, err := src.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		out := ""
		for _, v := range asList(snap.Val("tabs")) {
			out += ccStr(ccGet(v, "workspace_id"))[3:] + "/" + ccStr(ccGet(v, "tab_id"))[3:] + " "
		}
		return out
	}
	is := func(src *CoreSource, want string) {
		t.Helper()
		if got := where(src); got != want {
			t.Fatalf("tabs %q, want %q", got, want)
		}
	}

	h, src := rig()
	is(src, "s1/a s1/b s2/c s3/d s4/new-t5 ")
	if err := move(src, "a", "s2"); err != nil {
		t.Fatal(err)
	}
	is(src, "s1/b s2/c s2/a s3/d s4/new-t5 ")
	if len(h.closed) != 0 {
		t.Fatalf("a terminal was closed: %v", h.closed)
	}
	// The last one out leaves its workspace listed, with its name.
	if err := move(src, "b", "s2"); err != nil {
		t.Fatal(err)
	}
	is(src, "s2/c s2/a s2/b s3/d s4/new-t5 ")
	if one := keptLabels(t, src)["hc:s1"]; ccGet(one, "label") != "one" || ccGet(one, "tab_count") != 0.0 {
		t.Fatalf("s1: %s", js(one))
	}
	// And back into the emptied one.
	if err := move(src, "b", "s1"); err != nil {
		t.Fatal(err)
	}
	is(src, "s1/b s2/c s2/a s3/d s4/new-t5 ")
	// Into a workspace only its terminal's label names.
	if err := move(src, "c", "s4"); err != nil {
		t.Fatal(err)
	}
	is(src, "s1/b s2/a s3/d s4/c s4/new-t5 ")

	// Where it is already, nothing changes.
	version := ccNum(h.doc.Val("version"))
	if err := move(src, "b", "s1"); err != nil || ccNum(h.doc.Val("version")) != version {
		t.Fatalf("a move to its own workspace: %v", err)
	}
	for _, c := range [][3]string{{"b", "s3", "other_machine"}, {"d", "s1", "other_machine"}, {"b", "nope", "workspace_not_found"}, {"nope", "s1", "tab_not_found"}} {
		e, ok := asRPCError(move(src, c[0], c[1]))
		if !ok || e.Code != c[2] {
			t.Errorf("%s to %s: %v, want %s", c[0], c[1], e, c[2])
		}
	}
	is(src, "s1/b s2/a s3/d s4/c s4/new-t5 ")
}

// A tab with no window entry moves by its terminals' labels alone.
func TestTabMoveToWorkspaceByLabel(t *testing.T) {
	h := &ccallHC{
		machines: []any{},
		terminals: []any{
			obj("address", "t1", "state", "live", "cwd", "/a", "labels", obj(SpaceLabel, "s1")),
			obj("address", "t2", "state", "live", "cwd", "/b", "labels", obj(SpaceLabel, "s2")),
		},
		doc: obj("version", 1.0, "value", obj("spaces", []any{obj("id", "s2", "folder", "/b", "name", "two", "tabs", []any{})})),
	}
	src := NewCoreSource(h, CoreSourceOptions{Home: "/home/me", AppRunning: func() bool { return false }, Now: func() float64 { return 1_000 }})
	if _, err := src.Call("tab.move", obj("tab_id", "hc:new-t1", "workspace_id", "hc:s2"), time.Second); err != nil {
		t.Fatal(err)
	}
	labelled := false
	for _, l := range h.calls {
		labelled = labelled || js(l) == `["label",3000,"t1",{"herdr.space":"s2"}]`
	}
	if !labelled {
		t.Fatalf("not labelled: %s", js(h.calls))
	}
}
