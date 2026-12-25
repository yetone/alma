package ui

import "testing"

// ReplaceText is an edit of its own: undo takes it back and keeps what was
// typed before it, for an input bound to a string and to a TextBuffer, from
// a key and from the view, and what is typed before the next frame follows.
func TestReplaceTextIsItsOwnUndoStep(t *testing.T) {
	for _, bound := range []string{"string", "buffer"} {
		for _, from := range []string{"key", "view"} {
			t.Run(bound+" from "+from, func(t *testing.T) {
				var s string
				buf := NewTextBuffer("")
				cut := false
				tt := NewTester(func(c *Context) {
					var in Element
					if bound == "string" {
						in = TextAreaBase(c, &s)
					} else {
						in = TextAreaBufferBase(c, buf)
					}
					in.Width(300).AutoFocus().OnTextKey(func(k TextKey) bool {
						if k.Key != KeyF2 {
							return false
						}
						k.ReplaceText(1, 3, "")
						k.Select(0, 1)
						return true
					})
					if cut {
						cut = false
						in.ReplaceText(1, 3, "").SetTextSelection(0, 1)
					}
				}, 400, 200)
				text := func() string {
					if bound == "string" {
						return s
					}
					return buf.String()
				}
				want := func(w string) {
					t.Helper()
					if got := text(); got != w {
						t.Fatalf("text %q, want %q", got, w)
					}
				}
				tt.Type("a")
				tt.Type("bcd")
				want("abcd")
				tt.SetPaced(true)
				if from == "key" {
					tt.Key(0, KeyF2)
				} else {
					cut = true
					tt.Frame()
					want("ad")
				}
				tt.Type("X")
				tt.SetPaced(false)
				tt.Frame()
				want("Xd")
				tt.Command("undo")
				want("ad")
				tt.Command("undo")
				want("abcd")
			})
		}
	}
}
