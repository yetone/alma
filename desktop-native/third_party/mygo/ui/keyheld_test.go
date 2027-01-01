package ui

import "testing"

func TestKeyHeld(t *testing.T) {
	var got []bool
	tt := NewTester(func(c *Context) {
		if c.Shortcut(0, KeyE) {
			got = append(got, c.KeyHeld())
		}
	}, 100, 100)
	tt.Frame()
	for _, held := range []bool{false, true, true, false} {
		tt.rt.keyDown(0, KeyE, held)
		tt.Frame()
	}
	if len(got) != 4 || got[0] || !got[1] || !got[2] || got[3] {
		t.Fatalf("held: %v", got)
	}
}
