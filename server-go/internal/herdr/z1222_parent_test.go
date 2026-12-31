package herdr

import (
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// parentHC is ccallHC that keeps each terminal.run's params, and refuses
// a parent while refuseParent is set (an hc that has none of that pane).
type parentHC struct {
	*ccallHC
	runs         []map[string]any
	refuseParent bool
	runError     error
}

func (h *parentHC) Call(method string, params any, timeout time.Duration) (any, error) {
	if method == "terminal.run" {
		p := paramMap(params)
		h.runs = append(h.runs, p)
		if h.runError != nil {
			return nil, h.runError
		}
		if h.refuseParent && p["parent"] != nil {
			return nil, &RPCError{Code: "not_found", Message: "no terminal " + ccStr(p["parent"])}
		}
	}
	return h.ccallHC.Call(method, params, timeout)
}

func newParentSource(t *testing.T) (*parentHC, *CoreSource) {
	h := &parentHC{ccallHC: &ccallHC{
		doc:       obj("value", obj("spaces", []any{}), "version", 1.0),
		terminals: []any{},
		machines:  []any{},
	}}
	src := NewCoreSource(h, CoreSourceOptions{
		Home:       t.TempDir(),
		AppRunning: func() bool { return true },
		Now:        func() float64 { return 1_000 },
		Hex:        func() string { return "0102" },
	})
	return h, src
}

// A lead's thread opened in Herdr Core is its lead's child terminal there
// (bot@telestargate: a Mac viewing a Mac mini listed a lead's threads flat
// beside it, the snapshot had no parent_pane_id for them): it outlives its
// lead, and Herdr Core types no notes into the lead about it.
func TestCoreShellUnderParentPane(t *testing.T) {
	h, src := newParentSource(t)
	dir := t.TempDir()
	ws, err := src.Call("workspace.create", obj("label", "proj", "cwd", dir, CoreParentParam, "hc:t7"), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	run := h.runs[len(h.runs)-1]
	if run["parent"] != "t7" || run["outlive_parent"] != true || run["no_notify"] != true {
		t.Fatalf("workspace.create's terminal.run = %v, want parent t7, outlive_parent, no_notify", run)
	}
	wsID := ccStr(ccGet(ccGet(ws, "workspace"), "workspace_id"))
	if wsID == "" {
		wsID = ccStr(ccGet(ws, "workspace_id"))
	}
	if !isCoreID(wsID) {
		t.Fatalf("workspace id %q from %s", wsID, jsonx.MarshalString(ws))
	}
	if _, err := src.Call("tab.create", obj("workspace_id", wsID, "cwd", dir, CoreParentParam, "hc:t7"), 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if run := h.runs[len(h.runs)-1]; run["parent"] != "t7" {
		t.Fatalf("tab.create's terminal.run = %v, want parent t7", run)
	}
	// No parent pane: a plain shell, as before.
	if _, err := src.Call("tab.create", obj("workspace_id", wsID, "cwd", dir), 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if run := h.runs[len(h.runs)-1]; run["parent"] != nil || run["outlive_parent"] != nil || run["no_notify"] != nil {
		t.Fatalf("a shell without a parent pane got %v", run)
	}
}

// An hc that refuses the parent (it has no such pane) still opens the
// thread, without one.
func TestCoreShellParentRefusedFallsBack(t *testing.T) {
	h, src := newParentSource(t)
	h.refuseParent = true
	if _, err := src.Call("workspace.create", obj("label", "proj", "cwd", t.TempDir(), CoreParentParam, "hc:t7"), 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if len(h.runs) != 2 || h.runs[0]["parent"] != "t7" || h.runs[1]["parent"] != nil {
		t.Fatalf("runs = %v, want one with the parent, then one without", h.runs)
	}
}

// The old herdr has no parent_pane: CallRouter strips it before a call
// goes there.
func TestRouterStripsParentPaneForOldHerdr(t *testing.T) {
	var got *jsonx.Object
	r := &CallRouter{Old: func(method string, p any, _ time.Duration) (any, error) {
		got = objOf(p)
		return obj(), nil
	}}
	if _, err := r.CallDirect("tab.create", obj("workspace_id", "w1", CoreParentParam, "hc:t7"), time.Second); err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Has(CoreParentParam) {
		t.Fatalf("the old herdr got %v", got)
	}
}

func TestTerminalName(t *testing.T) {
	h, src := newParentSource(t)
	h.refuseParent = true
	p := obj("parent_pane", "hc:t7", "terminal_name", "review")
	if _, err := src.Call("workspace.create", p, time.Second); err != nil {
		t.Fatal(err)
	}
	if len(h.runs) != 2 || h.runs[0]["name"] != "review" || h.runs[1]["name"] != "review" || h.runs[1]["parent"] != nil {
		t.Fatalf("parent fallback changed the name: %v", h.runs)
	}
}

func TestTerminalNameOnOtherMachines(t *testing.T) {
	h, src := newMachinesSource(t, farHome(t))
	res, err := src.Call("workspace.create", obj(MachineParam, "box", "terminal_name", "build"), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	id := ccGet(ccGet(res, "workspace"), "workspace_id")
	if _, err := src.Call("tab.create", obj("workspace_id", id, "terminal_name", "review"), time.Second); err != nil {
		t.Fatal(err)
	}
	if len(h.runs) != 2 || h.runs[0]["name"] != "build" || h.runs[1]["name"] != "review" || h.runs[1]["on"] != "box" {
		t.Fatalf("remote runs: %v", h.runs)
	}
}

func TestTerminalNameInWSL(t *testing.T) {
	h, src := newParentSource(t)
	src.opts.Windows = true
	h.addMachine = true
	p := obj("cwd", wslUnc("Sample", "/"), "terminal_name", "review", "parent_pane", "hc:t7")
	if _, err := src.Call("workspace.create", p, time.Second); err != nil {
		t.Fatal(err)
	}
	if len(h.runs) != 1 || h.runs[0]["name"] != "review" || h.runs[0]["on"] != "wsl-sample" || h.runs[0]["parent"] != nil {
		t.Fatalf("WSL runs: %v", h.runs)
	}
}

func TestTerminalNameRefusal(t *testing.T) {
	for _, code := range []string{"invalid_params", "name_taken"} {
		h, src := newParentSource(t)
		h.runError = &RPCError{Code: code, Message: "name rejected"}
		_, err := src.Call("workspace.create", obj("terminal_name", "review", "parent_pane", "hc:t7"), time.Second)
		if err != h.runError || len(h.runs) != 1 || h.runs[0]["name"] != "review" {
			t.Fatalf("expected one rejected run: %v, %v", h.runs, err)
		}
	}
}

func TestTerminalNameNeedsCore(t *testing.T) {
	r := &CallRouter{Old: func(string, any, time.Duration) (any, error) {
		t.Fatal("sent a named request to legacy herdr")
		return nil, nil
	}}
	if _, err := r.CallDirect("tab.create", obj("workspace_id", "w1", "terminal_name", "review"), time.Second); err == nil {
		t.Fatal("expected an error")
	}
}
