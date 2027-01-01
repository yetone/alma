package app

import (
	"slices"
	"syscall/js"
	"testing"
)

func TestWebQuotaChoices(t *testing.T) {
	store := js.Global().Get("localStorage")
	if !store.Truthy() {
		t.Skip("requires browser storage")
	}
	key := webPrefKey("quota.json")
	old := store.Call("getItem", key)
	t.Cleanup(func() {
		if old.Type() == js.TypeString {
			store.Call("setItem", key, old)
		} else {
			store.Call("removeItem", key)
		}
	})
	store.Call("setItem", key, "invalid")
	g := &quotaGlance{}
	if len(g.pinned()) != 0 || len(g.windows()) != 0 {
		t.Fatal("malformed preferences should leave automatic selection in place")
	}
	other := &quotaGlance{}
	other.load()
	g.toggleWindow("a", "group|week")
	other.togglePin("b") // a second tab loaded before the first edit
	if store.Call("getItem", key).String() == "invalid" {
		t.Fatal("selection did not reach browser storage")
	}
	g = &quotaGlance{}
	if !slices.Equal(g.pinned(), []string{"a", "b"}) || !slices.Equal(g.windows()["a"], []string{"group|week"}) {
		t.Fatalf("after reload: pins %v, windows %v", g.pins, g.wins)
	}
	g.togglePin("a")
	other.togglePin("b") // a second tab loaded before the first edit
	g = &quotaGlance{}
	if len(g.pinned()) != 0 || len(g.windows()) != 0 {
		t.Fatal("cleared selections returned after reload")
	}
}
