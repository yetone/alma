package herdr

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

type renameHC struct {
	*ccallHC
	failLabel bool
}

func (h *renameHC) Call(method string, params any, timeout time.Duration) (any, error) {
	if method != "terminal.label" {
		return h.ccallHC.Call(method, params, timeout)
	}
	if h.failLabel {
		return nil, errors.New("remote machine is offline")
	}
	p := paramMap(params)
	t := h.find(p["terminal"])
	if t == nil {
		return nil, &RPCError{Code: "not_found", Message: "no terminal"}
	}
	labels := objOf(t.Val("labels"))
	for k, v := range paramMap(p["labels"]) {
		if v == "" {
			labels.Delete(k)
		} else {
			labels.Set(k, v)
		}
	}
	return obj(), nil
}

func TestRenameRemoteAndLocalCoreTabs(t *testing.T) {
	layout := obj("spaces", []any{
		obj("id", "local", "folder", "/work/local", "name", "Local", "tabs", []any{
			obj("id", "tb-local", "name", "", "root", obj("content", obj("terminal", "t1"))),
		}),
		obj("id", "remote", "folder", "/home/u/app", "name", "Remote", "tabs", []any{}),
	})
	h := &renameHC{ccallHC: &ccallHC{
		doc: obj("value", layout, "version", 1.0),
		terminals: []any{
			obj("address", "t1", "state", "live", "labels", obj(SpaceLabel, "local")),
			obj("address", "labpc/t1", "state", "live", "labels", obj(SpaceLabel, "remote")),
			obj("address", "labpc/t2", "state", "live", "labels", obj(SpaceLabel, "remote")),
			obj("address", "labpc/t3", "state", "live", "labels", obj(SpaceLabel, "only-terminals", TabLabel, "shared")),
			obj("address", "labpc/t4", "state", "live", "labels", obj(SpaceLabel, "only-terminals", TabLabel, "shared")),
		},
	}}
	src := NewCoreSource(h, CoreSourceOptions{Home: t.TempDir()})
	rename := func(id, label string) error {
		_, err := src.Call("tab.rename", obj("tab_id", id, "label", label), time.Second)
		return err
	}
	tabs := func() map[string]string {
		snap := CoreSnapshot(h.terminals, h.doc.Val("value"), func(*jsonx.Object, string) any { return nil }, "/home/u", nil, nil)
		out := map[string]string{}
		for _, v := range snap.Tabs {
			o := objOf(v)
			out[jsonx.ToString(o.Val("tab_id"))] = jsonx.ToString(o.Val("label"))
		}
		return out
	}
	check := func(want map[string]string) {
		t.Helper()
		if got := tabs(); !reflect.DeepEqual(got, want) {
			t.Fatalf("tabs = %v, want %v", got, want)
		}
	}
	want := map[string]string{
		"hc:tb-local":     "",
		"hc:new-labpc/t1": "",
		"hc:new-labpc/t2": "",
		"hc:shared":       "",
	}
	check(want)

	for _, c := range [][2]string{
		{"hc:tb-local", "Local name"},
		{"hc:new-labpc/t1", "远程标签"},
		{"hc:shared", "Shared name"},
	} {
		if err := rename(c[0], c[1]); err != nil {
			t.Fatalf("rename %s: %v", c[0], err)
		}
		want[c[0]] = c[1]
	}
	check(want)
	if got, _ := labelOf(h.find("labpc/t1"), SpaceLabel); got != "remote" {
		t.Fatalf("remote terminal lost its space: %q", got)
	}

	// Closing the first pane of a shared tab keeps the name on the rest.
	h.find("labpc/t3").Set("state", "exited")
	check(want)

	h.failLabel = true
	if err := rename("hc:new-labpc/t1", "Not saved"); err == nil {
		t.Fatal("rename succeeded although the remote terminal could not be labeled")
	}
	h.failLabel = false
	check(want)

	if err := rename("hc:new-labpc/t1", ""); err != nil {
		t.Fatal(err)
	}
	want["hc:new-labpc/t1"] = ""
	check(want)

	if err := rename("hc:missing", "x"); err == nil {
		t.Fatal("renaming a missing tab succeeded")
	} else if e, ok := asRPCError(err); !ok || e.Code != "tab_not_found" {
		t.Fatalf("missing tab error = %v", err)
	}
}
