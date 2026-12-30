package app

import (
	"testing"

	"github.com/yetone/alma/desktop-native/internal/herdr"
)

func TestHdsSplitSharedGroups(t *testing.T) {
	part := func(host string, tabs ...string) hdsHostUnits {
		out := hdsHostUnits{sel: hdsSel{Host: &herdr.Host{ID: host}}, activeTab: host + "-open"}
		for _, id := range tabs {
			out.units = append(out.units, hdsUnit{Lead: herdr.Conversation{Tab: herdr.Tab{ID: id}}})
		}
		return out
	}
	g := func(id, name string) herdr.ThreadGroup { return herdr.ThreadGroup{ID: id, Name: name} }
	// The computers share tab ids, as real ones do.
	groups := map[string]map[string]herdr.ThreadGroup{
		"a": {"t1": g("own", "Same name"), "t2": g("both", "Project"), "t4": g("both", "Project")},
		"b": {"t1": g("both", "Renamed here"), "t2": g("other", "Same name")},
	}
	groupsOf := func(host string) map[string]herdr.ThreadGroup { return groups[host] }
	ids := func(units []hdsUnit) (out string) {
		for _, u := range units {
			out += u.Lead.Tab.ID + " "
		}
		return out
	}

	shared, rest := hdsSplitShared([]hdsHostUnits{part("a", "t1", "t2", "t3", "t4"), part("b", "t1", "t2")}, groupsOf)
	if len(shared) != 1 || shared[0].Group != g("both", "Project") || len(shared[0].Parts) != 2 {
		t.Fatalf("shared = %+v", shared)
	}
	pa, pb := shared[0].Parts[0], shared[0].Parts[1]
	if pa.host() != "a" || ids(pa.units) != "t2 t4 " || pa.activeTab != "a-open" || pb.host() != "b" || ids(pb.units) != "t1 " || pb.activeTab != "b-open" {
		t.Fatalf("parts = %+v", shared[0].Parts)
	}
	// Groups that only share a name stay apart, with their computer.
	if len(rest) != 2 || ids(rest[0].units) != "t1 t3 " || ids(rest[1].units) != "t2 " {
		t.Fatalf("rest = %+v", rest)
	}

	// On one computer alone, a group is that computer's as before.
	shared, rest = hdsSplitShared([]hdsHostUnits{part("a", "t2", "t4"), part("b", "t2")}, groupsOf)
	if len(shared) != 0 || ids(rest[0].units) != "t2 t4 " || ids(rest[1].units) != "t2 " {
		t.Fatalf("shared = %+v, rest = %+v", shared, rest)
	}
}
