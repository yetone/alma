package herdr

import (
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// The person edits the layout after the board read it but before doc.set.
type tabEdit struct{ *ccallHC }

func (h tabEdit) Call(method string, params any, timeout time.Duration) (any, error) {
	if method == "doc.set" && h.conflicts > 0 {
		_, tab := tabHolding(spacesOf(h.doc), "t1")
		tab.Set("name", "Mine")
	}
	return h.ccallHC.Call(method, params, timeout)
}

func TestStartTitleChecksTheLayoutOnRetry(t *testing.T) {
	h, _, _ := newLostSource(t, false)
	src := NewCoreSource(tabEdit{h}, CoreSourceOptions{Home: t.TempDir()})
	rename := func(pane, old, next string, want bool) {
		t.Helper()
		got, err := src.Call("tab.rename", obj("pane_id", pane, "tab_id", "hc:a", "if_label", old, "label", next), time.Second)
		if err != nil || got != want {
			t.Fatal(got, err)
		}
	}
	rename("hc:t1", "", "already named", false)
	rename("hc:t2", "tab a", "wrong pane", false)
	rename("hc:t1", "tab a", "B", true)
	h.conflicts = 1
	rename("hc:t1", "B", "C", false)
	_, tab := tabHolding(spacesOf(h.doc), "t1")
	if val(tab, "name") != "Mine" || h.doc.Val("version") != 2.0 {
		t.Fatal("unexpected layout write", js(h.doc))
	}
}

func TestStartTitleOnOldHerdr(t *testing.T) {
	tab := obj("tab_id", "t", "label", "A")
	snap := obj("tabs", []any{tab}, "panes", []any{obj("workspace_id", "w", "pane_id", "p", "tab_id", "t")})
	writes := 0
	r := CallRouter{Old: func(method string, params any, _ time.Duration) (any, error) {
		if method == "session.snapshot" {
			return obj("snapshot", snap), nil
		}
		if method != "tab.rename" || jsonx.MarshalString(params) != `{"tab_id":"t","label":"B"}` {
			t.Fatal(method, js(params))
		}
		writes++
		return okResult(), nil
	}}
	p := obj("pane_id", "p", "tab_id", "t", "if_label", "A", "label", "B")
	for _, name := range []string{"A", "Mine", ""} {
		tab.Set("label", name)
		if got, err := r.CallDirect("tab.rename", p, time.Second); err != nil || got != (name == "A") {
			t.Fatal(name, got, err)
		}
	}
	if writes != 1 {
		t.Fatal(writes)
	}
}
