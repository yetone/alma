package herdrtranscript

import "testing"

func TestPaneInRex(t *testing.T) {
	if p, ok := ParseCodexCommand("codex resume TERM=x REX_BLOCK=block:01a1 HOME=/u"); !ok || p.PaneID != "rx:block:01a1" {
		t.Fatalf("%+v %v", p, ok)
	}
	if p, _ := ParseCodexCommand("codex REX_BLOCK=block:01a1 HERDR_PANE_ID=w1:p2"); p.PaneID != "w1:p2" {
		t.Fatalf("herdr's pane comes first: %+v", p)
	}
	if p := AgyPaneOf("agy REX_BLOCK=block:01a1"); p != "rx:block:01a1" {
		t.Fatal(p)
	}
	if _, ok := ParseCodexCommand("codex HOME=/u"); ok {
		t.Fatal("no pane")
	}
}
